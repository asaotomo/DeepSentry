package executor

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	"ai-edr/internal/config"
)

func consolePipe(t *testing.T, auth ConsoleAuthPrompt) (*ConsoleExecutor, net.Conn) {
	t.Helper()
	client, device := net.Pipe()
	s := &TelnetExecutor{rawTransport: true, conn: client, reader: bufio.NewReader(client), deviceType: "huawei", prompt: "<Switch>", loginTimeout: time.Second, commandTimeout: time.Second}
	c := &ConsoleExecutor{cfg: config.Config{ConsoleDeviceType: "huawei"}, session: s, auth: auth}
	c.active.Store(s)
	t.Cleanup(func() { c.Close(); device.Close() })
	return c, device
}

func TestConsoleExecutesDeviceCLIAndRetainsChangingPrompt(t *testing.T) {
	c, device := consolePipe(t, nil)
	done := make(chan error, 1)
	go func() {
		reader := bufio.NewReader(device)
		for _, item := range []struct{ command, response string }{{"system-view", "system-view\r\n[Switch]"}, {"display interface brief", "display interface brief\r\nGE0/0/1 UP\r\n---- More ----"}} {
			cmd, err := reader.ReadString('\r')
			if err != nil {
				done <- err
				return
			}
			if cmd != item.command+"\r" {
				done <- errors.New("command was wrapped or sent to the wrong target")
				return
			}
			if _, err = io.WriteString(device, item.response); err != nil {
				done <- err
				return
			}
		}
		if key, err := reader.ReadByte(); err != nil || key != ' ' {
			done <- errors.New("pager did not advance")
			return
		}
		_, err := io.WriteString(device, "\r\nGE0/0/2 DOWN\r\n[Switch]")
		done <- err
	}()
	if _, err := c.Run("system-view"); err != nil {
		t.Fatal(err)
	}
	out, err := c.Run("display interface brief")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "GE0/0/1 UP") || !strings.Contains(out, "GE0/0/2 DOWN") || c.NetworkDeviceInfo().Prompt != "[Switch]" {
		t.Fatalf("lost device state/output: %q", out)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if !c.IsRemote() || c.Mode() != "console" {
		t.Fatal("serial device was classified as controller")
	}
}

func TestConsoleReauthenticationUsesPrivateInputWithoutReplayingCommand(t *testing.T) {
	var asked []bool
	c, device := consolePipe(t, func(_ string, secret bool, _ <-chan struct{}) (string, error) {
		asked = append(asked, secret)
		if secret {
			return "fixture-secret", nil
		}
		return "fixture-user", nil
	})
	done := make(chan error, 1)
	go func() {
		reader := bufio.NewReader(device)
		for _, step := range []struct{ input, output string }{{"display version\r", "Username:"}, {"fixture-user\r", "Password:"}, {"fixture-secret\r", "\r\n<Switch>"}, {"display clock\r", "display clock\r\n12:34:56 fixture-secret\r\n<Switch>"}} {
			line, err := reader.ReadString('\r')
			if err != nil {
				done <- err
				return
			}
			if line != step.input {
				done <- errors.New("unexpected input or replayed command")
				return
			}
			if _, err := io.WriteString(device, step.output); err != nil {
				done <- err
				return
			}
		}
		done <- nil
	}()
	out, err := c.Run("display version")
	if err == nil || !strings.Contains(err.Error(), "未自动重发") {
		t.Fatalf("unknown completion was treated as success: %s %v", out, err)
	}
	if len(asked) != 2 || asked[0] || !asked[1] {
		t.Fatalf("missing username/password challenge: %v", asked)
	}
	if strings.Contains(out+err.Error()+c.NetworkDeviceInfo().Banner, "fixture-user") || strings.Contains(out+err.Error()+c.NetworkDeviceInfo().Banner, "fixture-secret") {
		t.Fatal("credential entered model-visible output")
	}
	var streamed strings.Builder
	if out, err := c.RunWithStreaming("display clock", func(line string) { streamed.WriteString(line) }); err != nil || !strings.Contains(out, "12:34:56") || strings.Contains(out+streamed.String(), "fixture-secret") {
		t.Fatalf("continuing after authentication: %s %v", out, err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestConsoleAuthenticationFailureScrubsEchoedCredentials(t *testing.T) {
	c, device := consolePipe(t, nil)
	s := c.session
	s.credentialPrompt = func(_ string, secret bool) (string, error) {
		if secret {
			return "echoed-user-password", nil
		}
		return "echoed-user", nil
	}
	go func() {
		reader := bufio.NewReader(device)
		io.WriteString(device, "Username:")
		reader.ReadString('\r')
		io.WriteString(device, "Password:")
		reader.ReadString('\r')
		io.WriteString(device, "\r\nechoed-user echoed-user-password\r\nAuthentication failed\r\n")
	}()
	err := s.login("", "")
	if err == nil {
		t.Fatal("accepted rejected login")
	}
	if strings.Contains(err.Error(), "echoed-user") || strings.Contains(err.Error(), "-password") {
		t.Fatal("login failure leaked credentials")
	}
}

func TestConsoleLoginTimeoutExcludesTimeSpentEnteringCredentials(t *testing.T) {
	c, device := consolePipe(t, nil)
	s := c.session
	s.loginTimeout = 50 * time.Millisecond
	s.credentialPrompt = func(_ string, secret bool) (string, error) {
		time.Sleep(80 * time.Millisecond)
		if secret {
			return "fixture-pass", nil
		}
		return "fixture-user", nil
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		reader := bufio.NewReader(device)
		io.WriteString(device, "Username:")
		reader.ReadString('\r')
		io.WriteString(device, "Password:")
		reader.ReadString('\r')
		io.WriteString(device, "\r\n<Switch>")
	}()
	if err := s.login("", ""); err != nil {
		t.Fatalf("user input consumed device response timeout: %v", err)
	}
	<-done
}

func TestConsoleStoppedCommandClosesTransportAndDoesNotDispatchNewInput(t *testing.T) {
	c, device := consolePipe(t, nil)
	stop := make(chan struct{})
	received := make(chan struct{})
	go func() { bufio.NewReader(device).ReadString('\r'); close(received) }()
	done := make(chan error, 1)
	go func() { _, err := c.RunWithStreamingAndStop("display clock", nil, stop); done <- err }()
	<-received
	close(stop)
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("stop reported success")
		}
	case <-time.After(time.Second):
		t.Fatal("stop did not unblock read")
	}
	if _, err := c.RunWithStreamingAndStop("display version", nil, stop); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled command dispatched: %v", err)
	}
}

func TestConsoleRawTransportDoesNotNegotiateTelnetBytes(t *testing.T) {
	c, device := consolePipe(t, nil)
	go func() { device.Write([]byte{255, 251, 1, 'X'}) }()
	for _, want := range []byte{255, 251, 1, 'X'} {
		got, err := c.session.readDataByte()
		if err != nil || got != want {
			t.Fatalf("serial data interpreted as telnet: %d %v", got, err)
		}
	}
}

type emptyConsolePort struct{}

func (emptyConsolePort) Read([]byte) (int, error)           { time.Sleep(time.Millisecond); return 0, nil }
func (emptyConsolePort) Write(p []byte) (int, error)        { return min(len(p), 2), nil }
func (emptyConsolePort) Close() error                       { return nil }
func (emptyConsolePort) SetReadTimeout(time.Duration) error { return nil }
func TestConsolePortReadHonorsDeadlineAndWriteHandlesPartialWrites(t *testing.T) {
	c := &consoleConn{port: emptyConsolePort{}}
	c.SetReadDeadline(time.Now().Add(10 * time.Millisecond))
	if _, err := c.Read(make([]byte, 16)); !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("empty serial read lost timeout: %v", err)
	}
	if n, err := c.Write([]byte("a command\r")); err != nil || n != 10 {
		t.Fatalf("short write: %d %v", n, err)
	}
}

func TestCancelledConsoleReconfigurePreservesWorkingSession(t *testing.T) {
	c, _ := consolePipe(t, nil)
	previous := c.session
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	rollback, err := c.ReconfigureWithRollback(ctx, config.Config{ConsoleBaud: 9600}, nil)
	if !errors.Is(err, context.Canceled) || rollback != nil || c.session != previous || c.closed.Load() {
		t.Fatal("cancelled reconfigure changed the working serial session")
	}
}

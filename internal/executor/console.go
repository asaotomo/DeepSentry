package executor

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"regexp"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"ai-edr/internal/config"
	"ai-edr/internal/serialconsole"
)

// ConsoleAuthPrompt is a private UI channel. Values go directly to the device,
// never through the model, task history, result text or saved configuration.
type ConsoleAuthPrompt func(prompt string, secret bool, stop <-chan struct{}) (string, error)

type ConsoleExecutor struct {
	mu            sync.Mutex
	cfg           config.Config
	session       *TelnetExecutor
	active        atomic.Pointer[TelnetExecutor]
	closed        atomic.Bool
	authMu        sync.RWMutex
	auth          ConsoleAuthPrompt
	portName      string
	baud          int
	privateValues []string // Session-only: scrub device echoes before model/log output.
}

func newConsoleExecutorWithAuth(cfg config.Config, auth ConsoleAuthPrompt) (*ConsoleExecutor, error) {
	if err := serialconsole.ValidateSettings(cfg.ConsolePort, cfg.ConsoleBaud); err != nil {
		return nil, err
	}
	if cfg.ConsolePort == "" {
		ports, err := serialconsole.List()
		if err != nil {
			return nil, err
		}
		cfg.ConsolePort, err = serialconsole.Select(ports)
		if err != nil {
			return nil, err
		}
	}
	c := &ConsoleExecutor{cfg: cfg, auth: auth, portName: cfg.ConsolePort}
	if err := c.connect(nil); err != nil {
		c.Close()
		return nil, err
	}
	return c, nil
}

func (c *ConsoleExecutor) SetAuthPrompt(auth ConsoleAuthPrompt) {
	c.authMu.Lock()
	c.auth = auth
	c.authMu.Unlock()
}

func (c *ConsoleExecutor) askCredential(prompt string, secret bool, stop <-chan struct{}) (string, error) {
	c.authMu.RLock()
	auth := c.auth
	c.authMu.RUnlock()
	if auth == nil {
		return "", errors.New("设备需要交互登录，请在交互式终端中输入账号或密码后继续")
	}
	value, err := auth(prompt, secret, stop)
	if err == nil && !secret && strings.TrimSpace(value) == "" {
		return "", errors.New("设备要求登录账号，但本次没有填写账号；认证未继续")
	}
	if err == nil && value != "" {
		c.privateValues = append(c.privateValues, value)
	}
	return value, err
}

func (c *ConsoleExecutor) redactPrivate(text string) string {
	return redactConsoleValues(text, c.privateValues)
}

func redactConsoleValues(text string, credentials []string) string {
	values := append([]string(nil), credentials...)
	sort.Slice(values, func(i, j int) bool { return len(values[i]) > len(values[j]) })
	for _, value := range values {
		if value != "" {
			text = strings.ReplaceAll(text, value, "[登录信息已隐藏]")
		}
	}
	return text
}

func (c *ConsoleExecutor) connect(stop <-chan struct{}) error {
	if c.closed.Load() {
		return net.ErrClosed
	}
	if stopped(stop) {
		return context.Canceled
	}
	initial := c.cfg.ConsoleBaud
	if initial == 0 {
		initial = 9600
	}
	port, err := serialconsole.Open(c.portName, initial)
	if err != nil {
		return fmt.Errorf("打开 Console %s 失败: %w", c.portName, err)
	}
	conn := &consoleConn{port: port, name: c.portName}
	s := &TelnetExecutor{rawTransport: true, wakePrompt: true, conn: conn, reader: bufio.NewReader(conn),
		deviceType:     normalizeDeviceType(c.cfg.ConsoleDeviceType),
		loginTimeout:   secondsOrDefault(c.cfg.ConsoleLoginTimeoutSec, 20),
		commandTimeout: secondsOrDefault(c.cfg.ConsoleCommandTimeoutSec, 90)}
	c.active.Store(s)
	cleanup := true
	defer func() {
		if cleanup {
			s.Close()
		}
	}()
	finished, watcher := watchConsoleStop(stop, s.Close)
	defer func() { close(finished); <-watcher }()
	if c.closed.Load() {
		return net.ErrClosed
	}
	if c.cfg.ConsolePrompt != "" {
		s.promptRE, err = compilePromptSpec(c.cfg.ConsolePrompt)
		if err != nil {
			return fmt.Errorf("console_prompt 无效: %w", err)
		}
	}
	if c.cfg.ConsoleAuthPromptRegex != "" {
		s.authPromptRE, err = regexp.Compile("(?i)" + c.cfg.ConsoleAuthPromptRegex)
		if err != nil {
			return fmt.Errorf("console_auth_prompt_regex 无效: %w", err)
		}
	}
	if c.cfg.ConsoleBaud == 0 {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		baud, sample, probeErr := serialconsole.Probe(ctx, port, 750*time.Millisecond)
		cancel()
		if probeErr != nil {
			return fmt.Errorf("Console 波特率未匹配: %w；静默设备请设置 console_baud（如设备指定的 9600/115200）", probeErr)
		}
		c.baud = baud
		// Probe has already consumed this banner, including a possible login prompt.
		s.reader = bufio.NewReader(io.MultiReader(strings.NewReader(string(sample)), conn))
	} else {
		c.baud = initial
	}
	s.credentialPrompt = func(prompt string, secret bool) (string, error) { return c.askCredential(prompt, secret, stop) }
	if err := s.login("", ""); err != nil {
		return fmt.Errorf("Console 登录失败: %w", err)
	}
	s.deviceType = detectTelnetDeviceType(s.deviceType, s.banner, s.prompt)
	// Session paging changes do not enter device configuration mode.
	s.disablePaging()
	if stopped(stop) {
		return context.Canceled
	}
	c.session = s
	cleanup = false
	return nil
}

func stopped(stop <-chan struct{}) bool {
	select {
	case <-stop:
		return true
	default:
		return false
	}
}

func watchConsoleStop(stop <-chan struct{}, closePort func()) (chan struct{}, chan struct{}) {
	finished, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		select {
		case <-stop:
			closePort()
		case <-finished:
		}
	}()
	return finished, done
}

func (c *ConsoleExecutor) Run(command string) (string, error) {
	return c.RunWithStreamingAndStop(command, nil, nil)
}
func (c *ConsoleExecutor) RunWithStreaming(command string, onLine func(string)) (string, error) {
	return c.RunWithStreamingAndStop(command, onLine, nil)
}
func (c *ConsoleExecutor) RunWithStreamingAndStop(command string, onLine func(string), stop <-chan struct{}) (output string, resultErr error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	defer func() {
		output = c.redactPrivate(output)
		if resultErr != nil {
			if clean := c.redactPrivate(resultErr.Error()); clean != resultErr.Error() {
				resultErr = errors.New(clean)
			}
		}
	}()
	if c.closed.Load() {
		return "", net.ErrClosed
	}
	if stopped(stop) {
		return "", context.Canceled
	}
	command = strings.TrimSpace(command)
	if command == "" {
		return "(空命令)", nil
	}
	if strings.HasPrefix(command, "local_run ") {
		return (&LocalExecutor{}).RunWithStreamingAndStop(strings.TrimPrefix(command, "local_run "), onLine, stop)
	}
	if strings.ContainsAny(command, "\r\n") {
		return "", errors.New("Console 每次执行一条设备命令，按返回的提示符继续下一条")
	}
	if c.session == nil {
		if err := c.connect(stop); err != nil {
			return "", err
		}
	}
	s := c.session
	s.credentialPrompt = func(prompt string, secret bool) (string, error) { return c.askCredential(prompt, secret, stop) }
	finished, watcher := watchConsoleStop(stop, s.Close)
	defer func() { close(finished); <-watcher }()
	var stream func(string)
	if onLine != nil {
		stream = func(line string) { onLine(c.redactPrivate(line)) }
	}
	out, err := s.runCLICommand(command, stream, s.commandTimeout)
	if stopped(stop) {
		err = errors.New("Console 命令已中止；已发送的输入无法撤销，请核验设备状态")
	}
	var challenge *consoleLoginChallenge
	if errors.As(err, &challenge) && !stopped(stop) {
		// The device may have expired its login. Authenticate in place, but never
		// replay a command whose completion is unknown.
		s.reader = bufio.NewReader(io.MultiReader(strings.NewReader(challenge.text), s.reader))
		if authErr := s.login("", ""); authErr != nil {
			err = authErr
		} else {
			s.deviceType = detectTelnetDeviceType(s.deviceType, s.banner, s.prompt)
			err = errors.New("Console 已重新登录；上一条命令结果未确认，请先核验状态，未自动重发命令")
			return out, err
		}
	}
	if err != nil {
		s.Close()
		c.session = nil
	}
	return out, err
}

func (c *ConsoleExecutor) Reconnect(baud int) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := serialconsole.ValidateSettings(c.portName, baud); err != nil {
		return err
	}
	if c.session != nil {
		c.session.Close()
		c.session = nil
	}
	c.cfg.ConsoleBaud = baud
	return c.connect(nil)
}

func (c *ConsoleExecutor) PortName() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.portName
}

// Reconfigure releases an exclusive serial port before reopening it. If the
// new settings fail, restore the previous serial settings and report whether
// that recovery succeeded; never claim an unavailable connection still works.
func (c *ConsoleExecutor) Reconfigure(cfg config.Config, auth ConsoleAuthPrompt) error {
	_, err := c.ReconfigureWithRollback(context.Background(), cfg, auth)
	return err
}

func (c *ConsoleExecutor) ReconfigureWithRollback(ctx context.Context, cfg config.Config, auth ConsoleAuthPrompt) (func() error, error) {
	if err := serialconsole.ValidateSettings(cfg.ConsolePort, cfg.ConsoleBaud); err != nil {
		return nil, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	previous, previousPort := c.cfg, c.portName
	c.authMu.Lock()
	previousAuth := c.auth
	c.auth = auth
	c.authMu.Unlock()
	if c.session != nil {
		c.session.Close()
		c.session = nil
	}
	if cfg.ConsolePort == "" {
		cfg.ConsolePort = previousPort
	}
	c.cfg, c.portName = cfg, cfg.ConsolePort
	if err := c.connect(ctx.Done()); err != nil {
		c.cfg, c.portName = previous, previousPort
		c.authMu.Lock()
		c.auth = previousAuth
		c.authMu.Unlock()
		if recovery := c.connect(nil); recovery != nil {
			return nil, fmt.Errorf("新串口设置失败，原连接恢复也失败：%w；恢复错误：%v", err, recovery)
		}
		return nil, fmt.Errorf("新串口设置失败，已恢复原连接：%w", err)
	}
	return func() error { return c.Reconfigure(previous, previousAuth) }, nil
}

func ReconnectActiveConsole(baud int) (string, error) {
	c, ok := Active().(*ConsoleExecutor)
	if !ok {
		return "", errors.New("当前会话没有由 Agent 管理的 Console 连接，请用 Console 配置启动程序")
	}
	if err := c.Reconnect(baud); err != nil {
		return "", err
	}
	return c.ConnectionInfo(), nil
}

func (c *ConsoleExecutor) ReadTargetFile(path string) ([]byte, error) {
	if c.NetworkDeviceInfo().Vendor != "linux" {
		return nil, errors.New("Console 设备请用厂商 display/show 命令读取配置和日志")
	}
	out, err := c.Run("cat " + shellQuotePath(path))
	return []byte(out), err
}
func (c *ConsoleExecutor) ListTargetDir(path string) ([]string, error) {
	if c.NetworkDeviceInfo().Vendor != "linux" {
		return nil, errors.New("Console 网络设备不支持通用目录枚举")
	}
	out, err := c.Run("ls -1 " + shellQuotePath(path))
	if err != nil {
		return nil, err
	}
	var names []string
	for _, line := range strings.Split(out, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			names = append(names, line)
		}
	}
	return names, nil
}
func (c *ConsoleExecutor) NetworkDeviceInfo() NetworkDeviceInfo {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.session == nil {
		return NetworkDeviceInfo{Vendor: normalizeDeviceType(c.cfg.ConsoleDeviceType)}
	}
	info := c.session.NetworkDeviceInfo()
	info.Banner = c.redactPrivate(info.Banner)
	info.Prompt = c.redactPrivate(info.Prompt)
	return info
}
func (c *ConsoleExecutor) ConnectionInfo() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	prompt := "未连接"
	if c.session != nil {
		prompt = c.session.prompt
	}
	return c.redactPrivate(fmt.Sprintf("Console -> %s @ %d · prompt %s（Agent 执行设备命令）", c.portName, c.baud, prompt))
}
func (c *ConsoleExecutor) IsRemote() bool { return true }
func (c *ConsoleExecutor) Mode() string   { return "console" }
func (c *ConsoleExecutor) Close() {
	c.closed.Store(true)
	if s := c.active.Load(); s != nil {
		s.Close()
	}
}

type consoleLoginChallenge struct{ text string }

func (e *consoleLoginChallenge) Error() string { return "Console 设备要求重新登录" }

type consolePort interface {
	io.ReadWriteCloser
	SetReadTimeout(time.Duration) error
}
type consoleConn struct {
	port                        consolePort
	name                        string
	mu                          sync.Mutex
	readDeadline, writeDeadline time.Time
	closed                      atomic.Bool
	closeOnce                   sync.Once
}

func (c *consoleConn) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	for {
		if c.closed.Load() {
			return 0, net.ErrClosed
		}
		c.mu.Lock()
		deadline := c.readDeadline
		c.mu.Unlock()
		wait := 100 * time.Millisecond
		if !deadline.IsZero() {
			if time.Until(deadline) <= 0 {
				return 0, os.ErrDeadlineExceeded
			}
			wait = min(wait, time.Until(deadline))
		}
		if err := c.port.SetReadTimeout(max(time.Millisecond, wait)); err != nil {
			return 0, err
		}
		n, err := c.port.Read(p)
		if n > 0 || err != nil {
			return n, err
		}
	}
}
func (c *consoleConn) Write(p []byte) (int, error) {
	if c.closed.Load() {
		return 0, net.ErrClosed
	}
	c.mu.Lock()
	deadline := c.writeDeadline
	c.mu.Unlock()
	if !deadline.IsZero() && time.Until(deadline) <= 0 {
		return 0, os.ErrDeadlineExceeded
	}
	var timer *time.Timer
	if !deadline.IsZero() {
		timer = time.AfterFunc(time.Until(deadline), func() { _ = c.Close() })
		defer timer.Stop()
	}
	total := 0
	for total < len(p) {
		n, err := c.port.Write(p[total:])
		total += n
		if err != nil {
			return total, err
		}
		if n == 0 {
			return total, io.ErrShortWrite
		}
	}
	return total, nil
}
func (c *consoleConn) Close() error {
	var err error
	c.closeOnce.Do(func() { c.closed.Store(true); err = c.port.Close() })
	return err
}
func (c *consoleConn) LocalAddr() net.Addr  { return consoleAddress(c.name) }
func (c *consoleConn) RemoteAddr() net.Addr { return consoleAddress(c.name) }
func (c *consoleConn) SetReadDeadline(t time.Time) error {
	c.mu.Lock()
	c.readDeadline = t
	c.mu.Unlock()
	return nil
}
func (c *consoleConn) SetWriteDeadline(t time.Time) error {
	c.mu.Lock()
	c.writeDeadline = t
	c.mu.Unlock()
	return nil
}
func (c *consoleConn) SetDeadline(t time.Time) error {
	c.mu.Lock()
	c.readDeadline = t
	c.writeDeadline = t
	c.mu.Unlock()
	return nil
}

type consoleAddress string

func (consoleAddress) Network() string  { return "serial" }
func (a consoleAddress) String() string { return string(a) }

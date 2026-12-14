//go:build darwin && cgo && deepsentry_macos

package desktop

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLinkedDesktopStatusWithoutHelper(t *testing.T) {
	// This invokes the Swift entry in a real child but never captures the
	// screen, asks for permissions, or sends keyboard or mouse input.
	t.Setenv("DEEPSENTRY_COMPUTER_HELPER", "/this/must/not/be/executed")
	t.Setenv("DEEPSENTRY_COMPUTER_USE_DISABLED", "")
	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	defer cancel()
	probe, err := DriverStatus(ctx)
	if err != nil || probe.Driver != "macos-coregraphics" || probe.Foreground != "" || probe.AppID != "" || probe.WindowID != "" {
		t.Fatalf("permission-only status failed or returned window metadata: %v", err)
	}
	state, err := (nativeBackend{}).Status(ctx)
	if err != nil || state.Driver != "macos-coregraphics" {
		t.Fatalf("internal status failed: %v", err)
	}
	if !state.Ready && state.Reason == "" {
		t.Fatal("missing permission explanation")
	}
	cancel()
	if _, err := (nativeBackend{}).Status(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel: %v", err)
	}
}

func TestDesktopWorkerRejectsDirectStdin(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), exe, desktopWorkerArg)
	cmd.Stdin = strings.NewReader(`{"action":"status"}`)
	output, err := cmd.CombinedOutput()
	if err == nil || !bytes.Contains(output, []byte("private parent channel")) {
		t.Fatalf("unexpected direct worker result: %v", err)
	}
}

// Only exercise the private protocol here. No test input reaches Swift.
func roundTripWorkerFrame(t *testing.T, input string) ([]byte, error) {
	t.Helper()
	reader, writer := net.Pipe()
	defer reader.Close()
	defer writer.Close()
	if err := reader.SetDeadline(time.Now().Add(2 * time.Second)); err != nil {
		t.Fatal(err)
	}
	sent := make(chan error, 1)
	go func() { sent <- sendWorkerFrame(writer, []byte(input)) }()
	output, err := readWorkerFrame(reader)
	reader.Close()
	if sendErr := <-sent; sendErr != nil && err == nil {
		t.Fatal(sendErr)
	}
	return output, err
}

func TestDesktopWorkerTypedProtocol(t *testing.T) {
	req := Request{Action: "type", Text: "含空格、引号 \"\n🙂", ExpectAppID: "fixture:pid:3"}
	raw, _ := json.Marshal(req)
	out, err := roundTripWorkerFrame(t, string(raw))
	if err != nil || !bytes.Equal(raw, out) {
		t.Fatalf("lost Unicode fields: %v", err)
	}
	for _, invalid := range []string{"", `{}`, `{"action":"type","text":"x"}`, `{"action":"status","unknown":1}`, `{"action":"status"}{}`, `{"action":"capture","path":"/tmp/not-a-reservation"}`, `{"action":"bogus"}`} {
		if _, err := roundTripWorkerFrame(t, invalid); err == nil {
			t.Fatalf("accepted %q", invalid)
		}
	}
	path := filepath.Join(t.TempDir(), "screen-fixture.png")
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	capture, _ := json.Marshal(Request{Action: "capture", Path: path})
	if _, err := roundTripWorkerFrame(t, string(capture)); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("existing"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := roundTripWorkerFrame(t, string(capture)); err == nil {
		t.Fatal("accepted nonempty output file")
	}
}

func TestDesktopWorkerRejectsBadChallengeAndOversizedFrame(t *testing.T) {
	for _, badNonce := range []bool{true, false} {
		reader, writer := net.Pipe()
		if err := reader.SetDeadline(time.Now().Add(2 * time.Second)); err != nil {
			t.Fatal(err)
		}
		done := make(chan error, 1)
		go func() {
			var header [desktopNonceSize + 4]byte
			if _, err := io.ReadFull(writer, header[:desktopNonceSize]); err != nil {
				done <- err
				return
			}
			if badNonce {
				header[0] ^= 1
				binary.BigEndian.PutUint32(header[desktopNonceSize:], 1)
			} else {
				binary.BigEndian.PutUint32(header[desktopNonceSize:], maxDesktopRequest+1)
			}
			_, err := writer.Write(header[:])
			done <- err
		}()
		_, err := readWorkerFrame(reader)
		reader.Close()
		writer.Close()
		if e := <-done; e != nil {
			t.Fatal(e)
		}
		if err == nil || err.Error() != "invalid desktop frame" {
			t.Fatalf("expected early rejection: %v", err)
		}
	}
}

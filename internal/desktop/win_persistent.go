package desktop

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"time"
)

// errWinHelperUnavailable permits a single-shot fallback. Once an input may
// have reached the helper we must never return this error for that input.
var errWinHelperUnavailable = errors.New("windows desktop helper unavailable")

func windowsPowerShell() string {
	root := os.Getenv("SystemRoot")
	if root == "" {
		root = `C:\Windows`
	}
	return filepath.Join(root, `System32\WindowsPowerShell\v1.0\powershell.exe`)
}

func windowsHelperArgs(persistent bool) []string {
	// UTF-16 + Base64 pushes this script beyond CreateProcessW's 32767
	// character limit. Pass the fixed script as a single argument directly
	// to PowerShell. Request data always travels separately over stdin.
	mode := "$script:serveDesktop = $false\n"
	if persistent {
		mode = "$script:serveDesktop = $true\n"
	}
	return []string{"-NoLogo", "-NoProfile", "-NonInteractive", "-Command", mode + windowsScript}
}

// newWinHelperCmd builds the persistent PowerShell command. A background context
// keeps it valid for configureDesktopCommand's Cancel hook without ever
// auto-killing the process; teardown is manual. It is a package variable so
// tests can substitute a cross-platform stub.
var newWinHelperCmd = func() *exec.Cmd {
	return exec.CommandContext(context.Background(), windowsPowerShell(), windowsHelperArgs(true)...)
}

// winHelper keeps one PowerShell process alive so Add-Type and DPI setup run
// once instead of on every action. Calls are serialized; any transport fault
// tears the process down so the next call starts a clean one (or falls back).
type winHelper struct {
	mu    sync.Mutex
	cmd   *exec.Cmd
	stdin io.WriteCloser
	lines *bufio.Scanner
}

var winPersistent = &winHelper{}

func (h *winHelper) startLocked() error {
	cmd := newWinHelperCmd()
	configureDesktopCommand(cmd)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		return err
	}
	cmd.Stderr = io.Discard
	if err := cmd.Start(); err != nil {
		return err
	}
	lines := bufio.NewScanner(stdout)
	lines.Buffer(make([]byte, 0, 64*1024), 1<<20)
	h.cmd = cmd
	h.stdin = stdin
	h.lines = lines
	return nil
}

func (h *winHelper) stopLocked() {
	if h.stdin != nil {
		_ = h.stdin.Close()
	}
	if h.cmd != nil {
		if h.cmd.Process != nil {
			_ = h.cmd.Process.Kill()
		}
		_ = h.cmd.Wait()
	}
	h.cmd = nil
	h.stdin = nil
	h.lines = nil
}

// call sends one request to the persistent helper and returns the raw data
// payload. idempotent marks read-only or repeatable actions (status, capture,
// elements); only those are allowed to report errWinHelperUnavailable after the
// request was written, because re-running them cannot double-apply an input.
func (h *winHelper) call(ctx context.Context, input []byte, idempotent bool) ([]byte, error) {
	if os.Getenv("DEEPSENTRY_COMPUTER_USE_PERSISTENT") == "0" {
		return nil, errWinHelperUnavailable
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if h.cmd == nil {
		if err := h.startLocked(); err != nil {
			h.stopLocked()
			return nil, errWinHelperUnavailable
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	// Bound both directions. In particular, a large Unicode request can
	// block on a full stdin pipe before we even start waiting for a reply.
	callCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	process := h.cmd.Process
	stopKill := context.AfterFunc(callCtx, func() { _ = process.Kill() })
	n, raw, err := h.exchange(input)
	if !stopKill() {
		err = callCtx.Err()
	}
	if err != nil {
		h.stopLocked()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if idempotent || n == 0 {
			return nil, errWinHelperUnavailable
		}
		return nil, fmt.Errorf("windows desktop helper lost input receipt: %w", err)
	}
	var resp struct {
		OK    *bool           `json:"ok"`
		Error string          `json:"error"`
		Data  json.RawMessage `json:"data"`
	}
	if json.Unmarshal(raw, &resp) != nil || resp.OK == nil {
		h.stopLocked()
		if idempotent {
			return nil, errWinHelperUnavailable
		}
		return nil, errors.New("windows desktop helper returned an invalid input receipt")
	}
	if !*resp.OK {
		if resp.Error == "" {
			resp.Error = "windows desktop helper error"
		}
		return nil, errors.New(resp.Error)
	}
	if string(resp.Data) == "null" {
		return nil, nil
	}
	return resp.Data, nil
}

func (h *winHelper) exchange(input []byte) (int, []byte, error) {
	line := append(bytes.TrimRight(input, "\r\n"), '\n')
	n, err := h.stdin.Write(line)
	if err != nil {
		return n, nil, err
	}
	if n != len(line) {
		return n, nil, io.ErrShortWrite
	}
	for h.lines.Scan() {
		if raw := bytes.TrimSpace(h.lines.Bytes()); len(raw) != 0 {
			return n, raw, nil
		}
	}
	if err := h.lines.Err(); err != nil {
		return n, nil, err
	}
	return n, nil, io.ErrUnexpectedEOF
}

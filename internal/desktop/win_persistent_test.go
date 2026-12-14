package desktop

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
	"unicode/utf16"
)

func TestWindowsHelperCommandLineFitsCreateProcess(t *testing.T) {
	for _, serve := range []bool{true, false} {
		cmd := exec.CommandContext(context.Background(), windowsPowerShell(), windowsHelperArgs(serve)...)
		// Overestimate Windows quoting with space and quotes around every
		// argument and an extra escape for each backslash and double quote.
		units := 1
		for _, arg := range cmd.Args {
			units += 3 + len(utf16.Encode([]rune(arg))) + strings.Count(arg, "\\") + strings.Count(arg, `"`)
		}
		if units > 32767 {
			t.Fatalf("persistent=%t command could exceed CreateProcessW limit (%d UTF-16 units)", serve, units)
		}
	}
}

// Use our test binary as a protocol peer on all three platforms. No desktop
// session, shell, PowerShell installation or accessibility grant is needed.
func TestWinHelperPeer(t *testing.T) {
	mode := os.Getenv("DEEPSENTRY_TEST_WIN_PEER")
	if mode == "" {
		t.Skip("subprocess only")
	}
	if mode == "hang" {
		time.Sleep(10 * time.Second)
		os.Exit(0)
	}
	reader := bufio.NewScanner(os.Stdin)
	for reader.Scan() {
		switch mode {
		case "status":
			fmt.Println(`{"ok":true,"data":{"driver":"test","ready":true,"width":100,"height":100}}`)
		case "blocked":
			fmt.Println(`{"ok":false,"error":"UIPI blocked"}`)
		case "eof":
			os.Exit(0)
		case "invalid":
			fmt.Println(`{"ok":`)
		case "missing":
			fmt.Println(`{}`)
		}
	}
	os.Exit(0)
}

func testWinHelper(t *testing.T, mode string) *winHelper {
	t.Helper()
	t.Setenv("DEEPSENTRY_COMPUTER_USE_PERSISTENT", "1")
	orig := newWinHelperCmd
	h := &winHelper{}
	t.Cleanup(func() { newWinHelperCmd = orig; h.stopLocked() })
	newWinHelperCmd = func() *exec.Cmd {
		cmd := exec.CommandContext(context.Background(), os.Args[0], "-test.run=^TestWinHelperPeer$")
		cmd.Env = append(os.Environ(), "DEEPSENTRY_TEST_WIN_PEER="+mode)
		return cmd
	}
	return h
}

func TestWinHelperReusesProcessAndReturnsData(t *testing.T) {
	h := testWinHelper(t, "status")
	var first *exec.Cmd
	for i := 0; i < 3; i++ {
		out, err := h.call(context.Background(), []byte(`{"action":"status"}`), true)
		if err != nil {
			t.Fatalf("call %d: %v", i, err)
		}
		var st State
		if err := json.Unmarshal(out, &st); err != nil {
			t.Fatalf("call %d bad payload %q: %v", i, out, err)
		}
		if st.Width != 100 || !st.Ready {
			t.Fatalf("call %d unexpected state %+v", i, st)
		}
		if i == 0 {
			first = h.cmd
		} else if first != h.cmd {
			t.Fatal("persistent helper restarted")
		}
	}
}

func TestWinHelperActionErrorDoesNotFallBack(t *testing.T) {
	h := testWinHelper(t, "blocked")

	_, err := h.call(context.Background(), []byte(`{"action":"click","x":1,"y":1}`), false)
	if err == nil || errors.Is(err, errWinHelperUnavailable) {
		t.Fatalf("action error must surface, got %v", err)
	}
	if err.Error() != "UIPI blocked" {
		t.Fatalf("unexpected error %q", err)
	}
}

func TestWinHelperBrokenStreamOnlyRetriesReads(t *testing.T) {
	for _, mode := range []string{"eof", "invalid", "missing"} {
		t.Run(mode, func(t *testing.T) {
			h := testWinHelper(t, mode)
			_, err := h.call(context.Background(), []byte(`{"action":"click"}`), false)
			if err == nil || errors.Is(err, errWinHelperUnavailable) || h.cmd != nil {
				t.Fatalf("lost receipt must tear down helper without allowing input replay: %v", err)
			}
			_, err = h.call(context.Background(), []byte(`{"action":"status"}`), true)
			if !errors.Is(err, errWinHelperUnavailable) || h.cmd != nil {
				t.Fatalf("status may fall back to a fresh helper: %v", err)
			}
		})
	}
}

func TestWinHelperCancellationDuringBlockedWrite(t *testing.T) {
	h := testWinHelper(t, "hang")
	ctx, cancel := context.WithTimeout(context.Background(), 250*time.Millisecond)
	defer cancel()
	started := time.Now()
	_, err := h.call(ctx, []byte(strings.Repeat("中", 1<<20)), false)
	if !errors.Is(err, context.DeadlineExceeded) || h.cmd != nil || time.Since(started) >= 5*time.Second {
		t.Fatalf("blocked write was not interrupted: err=%v elapsed=%s", err, time.Since(started))
	}
}

func TestWinHelperDisabledByEnv(t *testing.T) {
	t.Setenv("DEEPSENTRY_COMPUTER_USE_PERSISTENT", "0")
	h := &winHelper{}
	if _, err := h.call(context.Background(), []byte(`{"action":"status"}`), true); !errors.Is(err, errWinHelperUnavailable) {
		t.Fatalf("opt-out should disable the persistent helper, got %v", err)
	}
}

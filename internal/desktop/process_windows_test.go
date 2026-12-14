//go:build windows

package desktop

import (
	"context"
	"encoding/json"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func TestHelperDoesNotOpenConsole(t *testing.T) {
	cmd := exec.CommandContext(context.Background(), "powershell.exe")
	configureDesktopCommand(cmd)
	if cmd.SysProcAttr == nil || !cmd.SysProcAttr.HideWindow || cmd.SysProcAttr.CreationFlags&0x08000000 == 0 {
		t.Fatal("helper may steal foreground with a console window")
	}
}

func TestWindowsHelperStartsAndRoundTripsUnicode(t *testing.T) {
	// Exercise real PowerShell quoting, Add-Type and both redirected pipe
	// protocols, with no desktop reads or input events.
	const entry = "function Invoke-Desktop($r) {"
	if !strings.Contains(windowsScript, entry) {
		t.Fatal("desktop helper entry point changed")
	}
	original := windowsScript
	t.Cleanup(func() { windowsScript = original })
	windowsScript = strings.Replace(original, entry, entry+"\n return @{text=$r.text}\n", 1)
	const text = "引号 \"🙂\"\n第二行 $HOME"
	input, err := json.Marshal(Request{Action: "roundtrip", Text: text})
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("DEEPSENTRY_COMPUTER_USE_PERSISTENT", "1")
	h := &winHelper{}
	t.Cleanup(h.stopLocked)
	for _, serve := range []bool{false, true} {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		var raw []byte
		if serve {
			raw, err = h.call(ctx, input, true)
		} else {
			raw, err = command(ctx, input, windowsPowerShell(), windowsHelperArgs(false)...)
		}
		cancel()
		if err != nil {
			t.Fatalf("persistent=%t: %v", serve, err)
		}
		var got Request
		if err := json.Unmarshal(raw, &got); err != nil || got.Text != text {
			t.Fatalf("persistent=%t: bad Unicode reply %q (%v)", serve, raw, err)
		}
	}
}

//go:build !windows

package desktop

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestX11FocusChecksUseWindowAndProcessWithoutReadingTitles(t *testing.T) {
	dir := t.TempDir()
	script := "#!/bin/sh\ncase $1 in\ngetactivewindow) echo \"$TEST_WINDOW\";;\ngetwindowpid) [ -n \"$TEST_PID\" ] || exit 1; echo \"$TEST_PID\";;\n*) exit 2;;\nesac\n"
	if err := os.WriteFile(filepath.Join(dir, "xdotool"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	t.Setenv("TEST_WINDOW", "502")
	t.Setenv("TEST_PID", "2147483640")
	r := Request{ExpectWindowID: "502", ExpectAppID: ":pid:2147483640"}
	if err := verifyX11Focus(t.Context(), r); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TEST_PID", "2147483641")
	if verifyX11Focus(t.Context(), r) == nil {
		t.Fatal("window reused by another process")
	}
	t.Setenv("TEST_PID", "")
	if verifyX11Focus(t.Context(), r) == nil {
		t.Fatal("lost known process identity")
	}
	r.ExpectAppID = ""
	if err := verifyX11Focus(t.Context(), r); err != nil {
		t.Fatal("optional PID should permit a stable window", err)
	}
	for _, bad := range []string{"", "0", "503", "-2", "502 503"} {
		t.Setenv("TEST_WINDOW", bad)
		if verifyX11Focus(t.Context(), r) == nil {
			t.Fatalf("accepted %q", bad)
		}
	}
	if desktopInputAllowed(State{Driver: "x11-xdotool", AppID: "gnome-terminal-server:pid:5"}, "type") == nil {
		t.Fatal("terminal allowed desktop typing")
	}
}

func TestCommandCancellationClosesInheritedPipes(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := command(ctx, nil, "/bin/sh", "-c", "sleep 20 & wait")
	if err == nil {
		t.Fatal("cancelled command succeeded")
	}
	if time.Since(start) > 3*time.Second {
		t.Fatal("descendant pipes blocked cancellation")
	}
}

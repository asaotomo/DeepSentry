//go:build windows

package executor

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

func localShellCommand(ctx context.Context, command string) *exec.Cmd {
	if _, _, ok := splitPowerShellLauncher(command); ok {
		shell, script := parsePowerShellCommand(command)
		if strings.HasPrefix(strings.ToLower(script), "-encodedcommand ") {
			return exec.CommandContext(ctx, shell, "-NoProfile", "-NonInteractive", "-EncodedCommand", strings.TrimSpace(script[len("-encodedcommand "):]))
		}
		return exec.CommandContext(ctx, shell, "-NoProfile", "-NonInteractive", "-Command", script)
	}
	root := os.Getenv("SystemRoot")
	if root == "" {
		root = `C:\Windows`
	}
	cmd := exec.CommandContext(ctx, filepath.Join(root, "System32", "cmd.exe"))
	// cmd.exe does not use CommandLineToArgvW escaping. /s /c removes one
	// outer pair of quotes, leaving the user's inner quotes and paths intact.
	cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: `cmd.exe /d /s /c "` + command + `"`}
	return cmd
}

func configureCommandProcessGroup(_ *exec.Cmd) {}

func killCommandProcessGroup(cmd *exec.Cmd) {
	if cmd != nil && cmd.Process != nil {
		// Stop the shell and its interpreter together; killing only PowerShell
		// leaves the Python script running after the timeout.
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = exec.CommandContext(ctx, "taskkill.exe", "/T", "/F", "/PID", strconv.Itoa(cmd.Process.Pid)).Run()
		_ = cmd.Process.Kill()
	}
}

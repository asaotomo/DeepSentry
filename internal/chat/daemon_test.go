package chat

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"ai-edr/internal/config"
)

const daemonTestChildEnv = "DEEPSENTRY_CHAT_TEST_CHILD"

func TestMain(m *testing.M) {
	// StartOwnedChat invokes the executable with --chat rather than -test.run.
	// Handle helper children before the testing package parses those flags.
	switch os.Getenv(daemonTestChildEnv) {
	case "wait":
		time.Sleep(30 * time.Second)
		os.Exit(0)
	case "fail":
		fmt.Fprintln(os.Stderr, `[ERR] 配置文件加载失败: 配置文件读取错误: Unsupported Config Type ""`)
		os.Exit(23)
	case "silent":
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func TestProcessAliveSelfAndBogusPID(t *testing.T) {
	if !processAlive(os.Getpid()) {
		t.Fatal("current process should be alive")
	}
	if processAlive(1 << 30) {
		t.Fatal("bogus pid should not look alive")
	}
}

func TestWatchParentStopsWhenParentGone(t *testing.T) {
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(executable)
	cmd.Env = append(os.Environ(), daemonTestChildEnv+"=wait")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Setenv(parentPIDEnv, strconv.Itoa(cmd.Process.Pid))
	stopped := make(chan struct{})
	watchParent(func() { close(stopped) })
	_ = cmd.Process.Kill()
	_ = cmd.Wait()
	select {
	case <-stopped:
	case <-time.After(3 * time.Second):
		t.Fatal("parent watch did not stop after parent exited")
	}
}

func TestStartOwnedChatRejectsInvalidConfigPath(t *testing.T) {
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	for _, path := range []string{"", dir, filepath.Join(dir, "missing.yaml")} {
		t.Run(path, func(t *testing.T) {
			cfg := config.ChatConfig{Store: filepath.Join(t.TempDir(), "jobs.json")}
			if cmd, err := StartOwnedChat(cfg, Handoff{Executable: executable, ConfigPath: path}); err == nil || cmd != nil {
				t.Fatalf("invalid config path accepted: %q, %v", path, err)
			}
			if _, err := os.Stat(daemonLogPath(cfg)); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("invalid config path should be rejected before opening the daemon log")
			}
		})
	}
}

func TestStartOwnedChatReportsEarlyExit(t *testing.T) {
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"fail", "silent"} {
		t.Run(mode, func(t *testing.T) {
			t.Setenv(daemonTestChildEnv, mode)
			dir := filepath.Join(t.TempDir(), "中文 配置")
			if err := os.MkdirAll(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(dir, "config.yaml")
			if err := os.WriteFile(path, []byte("{}\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			cfg := config.ChatConfig{Store: filepath.Join(dir, "jobs.json")}
			logPath := daemonLogPath(cfg)
			if err := os.WriteFile(logPath, []byte("stale startup failure\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			started := time.Now()
			cmd, err := StartOwnedChat(cfg, Handoff{Executable: executable, ConfigPath: path})
			if cmd != nil || err == nil {
				t.Fatalf("exited child was reported ready: %v", err)
			}
			if elapsed := time.Since(started); elapsed >= 5*time.Second {
				t.Fatalf("early exit was not reported promptly: %v", elapsed)
			}
			if !strings.Contains(err.Error(), "启动失败") || strings.Contains(err.Error(), "超时") || !strings.Contains(err.Error(), logPath) {
				t.Fatalf("expected immediate failure with the configured log path, got %v", err)
			}
			if strings.Contains(err.Error(), "stale startup failure") {
				t.Fatal("error included diagnostics from an earlier startup attempt")
			}
			if mode == "fail" {
				var exitError *exec.ExitError
				if !errors.As(err, &exitError) || exitError.ExitCode() != 23 || !strings.Contains(err.Error(), `Unsupported Config Type ""`) {
					t.Fatalf("child failure diagnostics were lost: %v", err)
				}
				data, readErr := os.ReadFile(logPath)
				if readErr != nil || !strings.Contains(string(data), `Unsupported Config Type ""`) {
					t.Fatalf("child diagnostics missing from log: %v", readErr)
				}
			}
		})
	}
}

func TestOwnerStopIgnoresMissingDaemon(t *testing.T) {
	owner := &Owner{}
	if err := owner.Stop(config.ChatConfig{Store: t.TempDir() + "/jobs.json"}); err != nil {
		t.Fatalf("missing daemon should be ignored: %v", err)
	}
}

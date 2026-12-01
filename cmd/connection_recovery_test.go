package main

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"ai-edr/internal/config"
	"ai-edr/internal/executor"
	"github.com/spf13/viper"
)

func TestLocalSessionRecoveryPreservesSavedConsoleAndModel(t *testing.T) {
	viper.Reset()
	previous, previousExecutor := config.GlobalConfig, executor.Current
	t.Cleanup(func() { config.GlobalConfig = previous; executor.Current = previousExecutor; viper.Reset() })
	path := filepath.Join(t.TempDir(), "config.yaml")
	port := "/dev/ttyS0"
	if runtime.GOOS == "darwin" {
		port = "/dev/cu.fixture-console"
	} else if runtime.GOOS == "windows" {
		port = "COM9"
	}
	original := []byte("provider: deepseek\napi_url: https://api.deepseek.com\napi_key: fixture\nmodel_name: fixture-model\ntarget_protocol: console\nconsole_port: " + port + "\nconsole_baud: 9600\n")
	if err := os.WriteFile(path, original, 0600); err != nil {
		t.Fatal(err)
	}
	if err := config.InitConfig(path); err != nil {
		t.Fatal(err)
	}
	saved := config.GlobalConfig
	saved.SSHHost, saved.TelnetHost, saved.FTPHost = "stale-ssh", "stale-telnet", "stale-ftp"
	saved.SSHPassword, saved.SSHKeyPassphrase, saved.TelnetPassword, saved.FTPPassword = "ssh-secret", "key-secret", "telnet-secret", "ftp-secret"
	saved.Targets = []config.TargetConfig{{Protocol: "ssh", Host: "fleet-host"}}
	saved.DeepSeekTools.Enabled = true
	active := localSessionConfig(saved)
	if active.DeepSeekTools.Enabled != saved.DeepSeekTools.Enabled {
		t.Fatal("local recovery disabled extensions")
	}
	active = config.OperatorRuntimeSnapshot(active)
	if active.IsConsoleProfile() || active.TargetProtocol != "local" || active.ConsolePort != "" || active.SSHHost != "" || active.TelnetHost != "" || active.FTPHost != "" || len(active.Targets) != 0 {
		t.Fatal("local session still has a remote target")
	}
	if active.SSHPassword != "" || active.SSHKeyPassphrase != "" || active.TelnetPassword != "" || active.FTPPassword != "" {
		t.Fatal("local session retained remote credentials")
	}
	if active.Provider != saved.Provider || active.ApiKey != saved.ApiKey || active.ModelName != saved.ModelName {
		t.Fatal("local recovery changed model configuration")
	}
	if !saved.IsConsoleProfile() || saved.ConsolePort == "" || len(saved.Targets) != 1 {
		t.Fatal("local recovery mutated original configuration")
	}
	if err := executor.Init(active); err != nil {
		t.Fatal(err)
	}
	if executor.CurrentMode() != "local" || executor.Current.IsRemote() {
		t.Fatal("executor did not select local mode")
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != string(original) || viper.GetString("target_protocol") != "console" || viper.GetString("console_port") != saved.ConsolePort {
		t.Fatal("local recovery overwrote the saved serial profile")
	}
}

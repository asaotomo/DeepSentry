package executor

import (
	"fmt"
	"strings"
	"sync"

	"ai-edr/internal/config"
)

var currentMu sync.RWMutex

// Active snapshots the current executor. In-flight calls retain their original
// executor; a failed candidate never replaces or closes the working connection.
func Active() Executor {
	currentMu.RLock()
	defer currentMu.RUnlock()
	return Current
}

func SwapActive(next Executor) Executor {
	currentMu.Lock()
	defer currentMu.Unlock()
	previous := Current
	Current = next
	return previous
}

func NewConfigured(cfg config.Config, auth ConsoleAuthPrompt) (Executor, error) {
	mode := strings.ToLower(strings.TrimSpace(cfg.TargetProtocol))
	if mode == "" {
		switch {
		case cfg.SSHHost != "":
			mode = "ssh"
		case cfg.TelnetHost != "":
			mode = "telnet"
		case cfg.FTPHost != "":
			mode = "ftp"
		default:
			mode = "local"
		}
	}
	switch mode {
	case "local":
		return &LocalExecutor{}, nil
	case "ssh":
		return newSSHExecutor(cfg)
	case "sftp":
		return newSFTPExecutor(cfg)
	case "telnet":
		return newTelnetExecutor(cfg)
	case "ftp":
		return newFTPExecutor(cfg)
	case "console":
		return newConsoleExecutorWithAuth(cfg, auth)
	default:
		return nil, fmt.Errorf("不支持的连接协议：%s", mode)
	}
}

func ConnectionInfo(cfg config.Config, ex Executor) string {
	if console, ok := ex.(*ConsoleExecutor); ok {
		return console.ConnectionInfo()
	}
	mode := "local"
	if reporter, ok := ex.(ModeReporter); ok {
		mode = reporter.Mode()
	}
	if mode == "local" {
		return config.OperatorTargetMode(cfg)
	}
	host := cfg.SSHHost
	switch mode {
	case "telnet":
		host = cfg.TelnetHost
	case "ftp":
		host = cfg.FTPHost
	}
	text := strings.ToUpper(mode) + " -> " + host
	if reporter, ok := ex.(NetworkDeviceReporter); ok {
		info := reporter.NetworkDeviceInfo()
		text += " · " + info.Vendor + " · prompt " + info.Prompt
	}
	return text
}

package main

import "ai-edr/internal/config"

// localSessionConfig changes only the active session. The saved connection and
// Viper values remain available for the next launch or configuration edit.
func localSessionConfig(cfg config.Config) config.Config {
	cfg.TargetProtocol = "local"
	cfg.ConsolePort = ""
	cfg.SSHHost, cfg.SSHUser, cfg.SSHPassword = "", "", ""
	cfg.SSHKeyPath, cfg.SSHKeyPassphrase, cfg.SSHEnablePassword = "", "", ""
	cfg.SSHDeviceType, cfg.SSHPrompt = "", ""
	cfg.TelnetHost, cfg.TelnetUser, cfg.TelnetPassword = "", "", ""
	cfg.TelnetDeviceType, cfg.TelnetPrompt, cfg.TelnetAuthPromptRegex, cfg.TelnetEnablePassword = "", "", "", ""
	cfg.FTPHost, cfg.FTPUser, cfg.FTPPassword = "", "", ""
	cfg.Targets = nil
	return cfg
}

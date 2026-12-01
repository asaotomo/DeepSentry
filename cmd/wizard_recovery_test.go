package main

import (
	"strings"
	"testing"

	"ai-edr/internal/config"
	"github.com/AlecAivazis/survey/v2"
	"github.com/AlecAivazis/survey/v2/core"
	"github.com/spf13/viper"
)

func replayWizardFlow(flow func() error, script []wizardAnswer) error {
	return runWizardNavigation(func() error {
		activeWizard.answers = script
		activeWizard.replayTo = len(script)
		return flow()
	})
}

func scriptedWizardInput(name, message, value string, password bool) wizardAnswer {
	var prompt survey.Prompt = &survey.Input{Message: message}
	if password {
		prompt = &survey.Password{Message: message}
	}
	return wizardAnswer{wizardPromptID(survey.Question{Name: name, Prompt: prompt}), value}
}

func scriptedWizardSelect(name, message string, options []string, index int) wizardAnswer {
	return wizardAnswer{wizardPromptID(survey.Question{Name: name, Prompt: &survey.Select{Message: message, Options: options}}), core.OptionAnswer{Index: index, Value: options[index]}}
}

func sshRecoveryScript(prompt string) []wizardAnswer {
	return []wizardAnswer{
		scriptedWizardInput("", "SSH 主机 (IP:Port):", "127.0.0.1:2222", false),
		scriptedWizardInput("", "SSH 用户名:", "operator", false),
		scriptedWizardSelect("", "认证方式:", []string{"Password", "Private Key"}, 1),
		scriptedWizardInput("", "私钥路径:", "/tmp/fixture-key", false),
		scriptedWizardInput("", "私钥口令（未加密留空；同一私钥回车沿用）:", "private-fixture-passphrase", true),
		scriptedWizardSelect("", "SSH 目标类型（选择正确的系统或设备命令）:", []string{"auto", "linux", "huawei", "h3c", "ruijie", "cisco", "generic"}, 0),
		scriptedWizardInput("", "网络设备命令 Prompt（可空自动探测）:", prompt, false),
		scriptedWizardInput("", "特权密码（华为/H3C super，Cisco/锐捷 enable；留空保持原值）:", "", true),
	}
}

func TestSSHRecoveryKeepsSFTPAndLoadsEncryptedKeyPassphrase(t *testing.T) {
	path, _ := setupWizardSaveTest(t)
	config.GlobalConfig.TargetProtocol = "sftp"
	if err := replayWizardFlow(func() error { return runSSHWizardPages(false) }, sshRecoveryScript("")); err != nil {
		t.Fatal(err)
	}
	if config.GlobalConfig.TargetProtocol != "sftp" || config.GlobalConfig.SSHKeyPassphrase != "private-fixture-passphrase" {
		t.Fatal("SSH correction changed SFTP mode or failed to activate the key passphrase")
	}
	if err := config.InitConfig(path); err != nil {
		t.Fatal(err)
	}
	if config.GlobalConfig.TargetProtocol != "sftp" || config.GlobalConfig.SSHKeyPassphrase != "private-fixture-passphrase" {
		t.Fatal("corrected SFTP/key settings did not survive reload")
	}
}

func TestSSHRecoveryValidationOrWriteFailureDoesNotActivateDraft(t *testing.T) {
	for _, writeFailure := range []bool{false, true} {
		t.Run(map[bool]string{false: "invalid prompt", true: "write failure"}[writeFailure], func(t *testing.T) {
			path, original := setupWizardSaveTest(t)
			before := config.GlobalConfig
			prompt := "regex:["
			if writeFailure {
				prompt = ""
				viper.SetConfigFile(t.TempDir())
			}
			if err := replayWizardFlow(func() error { return runSSHWizardPages(false) }, sshRecoveryScript(prompt)); err == nil {
				t.Fatal("invalid or unwritable SSH correction succeeded")
			}
			assertWizardSaveUnchanged(t, path, original, before)
		})
	}
}

func TestTelnetRecoveryRejectsInvalidAuthenticationRegex(t *testing.T) {
	path, original := setupWizardSaveTest(t)
	before := config.GlobalConfig
	script := []wizardAnswer{
		scriptedWizardInput("host", "主机 (IP[:Port]):", "127.0.0.1:2323", false),
		scriptedWizardInput("user", "用户名:", "operator", false),
		scriptedWizardSelect("device_type", "设备类型:", []string{"auto", "huawei", "h3c", "ruijie", "cisco", "linux", "generic"}, 0),
		scriptedWizardInput("", "Telnet 密码（留空会清除旧密码）:", "fixture-password", true),
		scriptedWizardInput("", "命令 Prompt（可空自动探测）:", "", false),
		scriptedWizardInput("", "认证 Prompt 正则（可空）:", "[", false),
		scriptedWizardInput("", "特权密码（华为/H3C super，Cisco/锐捷 enable；留空保持原值）:", "", true),
	}
	err := replayWizardFlow(runTelnetWizardPages, script)
	if err == nil || !strings.Contains(err.Error(), "telnet_auth_prompt_regex") {
		t.Fatalf("invalid Telnet correction result: %v", err)
	}
	assertWizardSaveUnchanged(t, path, original, before)
}

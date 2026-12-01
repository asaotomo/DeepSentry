package operatorcli

import (
	"regexp"
	"strings"
	"testing"

	"ai-edr/internal/config"
	"ai-edr/internal/modelservice"
)

func TestRemoteSettingsUtteranceHidesAndRestoresSecrets(t *testing.T) {
	useTemporaryPrivacyHome(t)
	if err := modelservice.SavePrivacyPreference(true); err != nil {
		t.Fatal(err)
	}
	const ip, account, password, key = "10.1.2.3", "ops-admin", "S3cret!", "sk-proj-abcdefghijklmnopqrstuvwxyz"
	utterance := "记住主机 " + ip + " 的账号：" + account + " 密码：" + password + " 和密钥 " + key
	cfg := config.Config{Provider: "deepseek", APIProtocol: config.ProtocolOpenAIChat, ApiURL: "https://api.deepseek.com", ModelName: "deepseek-flash", ApiKey: "config-secret-should-not-matter"}
	masked, redactor, err := MaskSettingsUtterance(cfg, utterance)
	if err != nil || redactor == nil {
		t.Fatalf("mask error: %v", err)
	}
	for _, secret := range []string{ip, account, password, key} {
		if strings.Contains(masked, secret) {
			t.Fatalf("remote settings request still contains %q\n%s", secret, masked)
		}
	}
	roundTrip, err := redactor.Restore(masked)
	if err != nil || roundTrip != utterance {
		t.Fatalf("text restoration = %q, error = %v", roundTrip, err)
	}
	aliases := regexp.MustCompile(`\[\[DS_[^\]]+\]\]`).FindAllString(masked, -1)
	if len(aliases) < 2 {
		t.Fatalf("expected distinct placeholders, got %q", masked)
	}
	reply := `{"action":"remember_alias","source":"` + aliases[0] + `","alias":"` + aliases[1] + `"}`
	restored, err := RestoreSettingsReply(reply, redactor)
	if err != nil {
		t.Fatal(err)
	}
	for _, alias := range aliases[:2] {
		if strings.Contains(restored, alias) {
			t.Fatalf("placeholder survived restoration: %s", restored)
		}
	}
	decision, err := DecodeSettingsDecision(restored, utterance)
	if err != nil || decision.Action != "remember_alias" || decision.Source == "" || decision.Alias == "" || !strings.Contains(utterance, decision.Source) || !strings.Contains(utterance, decision.Alias) {
		t.Fatalf("restored decision = %+v, reply = %s, error = %v", decision, restored, err)
	}
}

func TestSettingsPrivacyStaysOffForLocalModelsAndDisabledPreference(t *testing.T) {
	useTemporaryPrivacyHome(t)
	utterance := "账号：ops-admin 密码：S3cret! 主机 10.1.2.3"
	remote := config.Config{Provider: "deepseek", ApiURL: "https://api.deepseek.com", ModelName: "deepseek-flash"}
	if masked, redactor, err := MaskSettingsUtterance(remote, utterance); err != nil || redactor != nil || masked != utterance {
		t.Fatalf("disabled privacy changed the utterance: %q %v", masked, err)
	}
	if err := modelservice.SavePrivacyPreference(true); err != nil {
		t.Fatal(err)
	}
	local := config.Config{Provider: "lmstudio", ApiURL: "http://127.0.0.1:1234/v1", ModelName: "local"}
	if masked, redactor, err := MaskSettingsUtterance(local, utterance); err != nil || redactor != nil || masked != utterance {
		t.Fatalf("local model was redacted: %q %v", masked, err)
	}
}

func TestSettingsModelSeesExistingCustomRuleWithoutLeakingItsValues(t *testing.T) {
	useTemporaryPrivacyHome(t)
	if err := modelservice.SavePrivacyPreference(true); err != nil {
		t.Fatal(err)
	}
	if _, err := modelservice.SavePatternRule(modelservice.StoredPatternRule{Name: "设备标签", Pattern: `EDGE-[0-9]{4}`, Label: "192.0.2.44"}, false); err != nil {
		t.Fatal(err)
	}
	if _, err := modelservice.SaveAliasRule(modelservice.AliasRule{Source: "192.0.2.77", Alias: "198.51.100.31"}, false); err != nil {
		t.Fatal(err)
	}
	const request = "把设备标签的替代标签改为 设备记录"
	cfg := config.Config{Provider: "deepseek", ApiURL: "https://api.deepseek.com", ModelName: "fixture"}
	instruction, masked, redactor, err := prepareSettingsInput(cfg, request)
	if err != nil || redactor == nil {
		t.Fatalf("settings input preparation failed: %v", err)
	}
	if !strings.Contains(instruction, "custom_patterns") || !strings.Contains(instruction, "设备标签") || masked != request {
		t.Fatal("existing rule identity missing from model input")
	}
	for _, secret := range []string{"192.0.2.44", "192.0.2.77", "198.51.100.31"} {
		if strings.Contains(instruction, secret) {
			t.Fatal("stored sensitive data leaked into remote settings context")
		}
	}
}

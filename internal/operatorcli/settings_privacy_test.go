package operatorcli

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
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
	question := `{"action":"clarify","question":"确认覆盖 ` + aliases[0] + ` 吗？"}`
	if got, err := RestoreSettingsReply(question, redactor); err != nil || got != question {
		t.Fatal("clarification expanded protected data")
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

func TestNaturalSettingsAndIntegrationValuesRoundTrip(t *testing.T) {
	useTemporaryPrivacyHome(t)
	if err := modelservice.SavePrivacyPreference(true); err != nil {
		t.Fatal(err)
	}
	cfg := config.Config{Provider: "deepseek", ApiURL: "https://api.deepseek.com", ModelName: "fixture",
		MCPServerConfigs: []config.MCPServerConfig{{Headers: map[string]string{"Authorization": "Bearer example-opaque-value"}, Env: map[string]string{"APP_SECRET": "example-extra-value"}}},
		Models:           []config.ModelConfig{{BalanceQuery: &config.BalanceQueryConfig{Headers: map[string]string{"X-Billing": "example-billing-value"}}}},
	}
	for _, text := range []string{
		"把 API Key 换成 example-opaque-new，保留当前模型",
		"把密码改为 example-pass，保留当前模型",
		"密码设置为 \"example-two words\"，保留当前模型",
		"example-opaque-value example-extra-value example-billing-value，保留当前模型",
	} {
		masked, r, err := MaskSettingsUtterance(cfg, text)
		if err != nil || r == nil || strings.Contains(masked, "example-") || strings.Contains(masked, "words") || !strings.Contains(masked, "保留当前模型") {
			t.Fatalf("invalid mask or request scope, err=%v", err)
		}
		if got, err := r.Restore(masked); err != nil || got != text {
			t.Fatalf("settings round-trip lost text, err=%v", err)
		}
	}
}

type settingsRequestTransport func(*http.Request) (*http.Response, error)

func (f settingsRequestTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestStandaloneModelSettingsProtectsInputs(t *testing.T) {
	useTemporaryPrivacyHome(t)
	if err := modelservice.SavePrivacyPreference(true); err != nil {
		t.Fatal(err)
	}
	old := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = old })
	called := false
	http.DefaultTransport = settingsRequestTransport(func(req *http.Request) (*http.Response, error) {
		called = true
		var msg struct{ Messages []struct{ Content string } }
		if err := json.NewDecoder(req.Body).Decode(&msg); err != nil || len(msg.Messages) != 2 {
			t.Fatal("malformed model request")
		}
		_ = req.Body.Close()
		prompt := msg.Messages[1].Content
		if strings.Contains(prompt, "192.0.2.14") || strings.Contains(prompt, "example-cli-value") || !strings.Contains(prompt, "[[DS_") {
			t.Fatal("standalone settings did not use the configured privacy boundary")
		}
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"choices":[{"message":{"content":"{\"action\":\"unsupported\"}"}}]}`))}, nil
	})
	t.Setenv("DEEPSEEK_API_KEY", "fixture-key")
	path := filepath.Join(t.TempDir(), "input.txt")
	if err := os.WriteFile(path, []byte("为 192.0.2.14 的密码改为 example-cli-value"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := runSettingsRequest(t.Context(), "deepseek", "", "", "fixture", path); err != nil || !called {
		t.Fatal("settings CLI failed", err)
	}
}

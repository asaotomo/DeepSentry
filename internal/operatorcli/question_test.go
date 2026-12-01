package operatorcli

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"ai-edr/internal/config"
	"ai-edr/internal/modelservice"
)

func TestPrimaryQuestionMasksBeforeSendingAndRestoresLocally(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	if err := modelservice.SavePrivacyPreference(true); err != nil {
		t.Fatal(err)
	}
	const key = "qa-only-primary-credential"
	const extension = "qa-only-extension-credential"
	const identity = "qa-model-identity"
	const notifier = "qa-notifier-credential"
	const backup = "qa-backup-credential"
	const input = `{"ip":"192.168.1.200","password":"fixture-password-2431","note":"` + key + ` / ` + extension + ` / ` + identity + ` / ` + notifier + ` / ` + backup + `"}`
	if _, err := modelservice.SaveAliasRule(modelservice.AliasRule{Source: "192.168.1.200", Alias: "198.51.100.40"}, false); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Model    string
			Messages []struct{ Role, Content string }
			Tools    []json.RawMessage
			User     string
			UserID   string `json:"user_id"`
		}
		if r.Header.Get("Authorization") != "Bearer "+key || json.NewDecoder(r.Body).Decode(&body) != nil || body.Model != "deepseek-v4-flash" || len(body.Messages) != 2 || len(body.Tools) != 0 || body.User != "" || body.UserID != "" {
			t.Error("expected an isolated request using the primary model and its authorization")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		question, instruction := body.Messages[1].Content, body.Messages[0].Content
		for _, secret := range []string{"192.168.1.200", "fixture-password-2431", key, extension, identity, notifier, backup} {
			if strings.Contains(question, secret) || strings.Contains(instruction, secret) {
				t.Error("plaintext was sent in the model messages")
			}
		}
		if !json.Valid([]byte(question)) || !strings.Contains(question, "198.51.100.40") || !strings.Contains(instruction, "198.51.100.40") {
			t.Error("expected valid masked JSON and the chosen replacement")
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": question}}}})
	}))
	t.Cleanup(server.Close)
	cfg := config.Config{Provider: "deepseek", APIProtocol: "openai_chat", ApiURL: server.URL, ModelName: "deepseek-v4-flash", ApiKey: key,
		UserID: identity, FeishuSecret: notifier, DeepSeekTools: config.DeepSeekToolsConfig{APIKey: extension},
		Models: []config.ModelConfig{{ID: "primary", Role: "primary"}, {ID: "standby", Role: "fallback", APIKey: backup}}}
	result, err := RunPrimaryQuestion(t.Context(), cfg, input)
	notice, restored, ok := strings.Cut(result, "\n\n")
	if err != nil || !ok || restored != input {
		t.Fatalf("expected a privacy notice and complete local restoration, error: %v", err)
	}
	if !strings.Contains(notice, "智能脱敏") || !strings.Contains(notice, "已做智能映射") {
		t.Fatalf("missing privacy notice: %s", notice)
	}
	for _, secret := range []string{"192.168.1.200", "fixture-password-2431", key, extension, identity, notifier, backup} {
		if strings.Contains(notice, secret) {
			t.Fatalf("privacy notice leaked %q: %s", secret, notice)
		}
	}
}

package analyzer

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"ai-edr/internal/config"
)

func TestSettingsRequestHonorsSelectedThinkingMode(t *testing.T) {
	for _, mode := range []string{"enabled", "disabled"} {
		t.Run(mode, func(t *testing.T) {
			calls := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls++
				var body struct {
					Thinking struct{ Type string } `json:"thinking"`
				}
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Error(err)
				}
				if body.Thinking.Type != mode {
					t.Errorf("settings silently changed thinking mode: %q want %q", body.Thinking.Type, mode)
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": `{"action":"privacy_status"}`}}}})
			}))
			defer server.Close()
			cfg := config.Config{Provider: "deepseek", ApiURL: server.URL, ModelName: "deepseek-flash", APIProtocol: config.ProtocolOpenAIChat, ThinkingMode: mode, ReasoningEffort: "low", LLMTimeoutSec: 5, ReservedOutputTokens: 8192}
			if _, err := InterpretOperatorSetting(t.Context(), cfg, "Return JSON", "查看脱敏状态", nil); err != nil || calls != 1 {
				t.Fatalf("settings call failed: calls=%d err=%v", calls, err)
			}
		})
	}
}

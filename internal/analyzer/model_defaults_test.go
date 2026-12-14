package analyzer

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"ai-edr/internal/config"
)

func TestCurrentClaudeRequests(t *testing.T) {
	for id, effort := range map[string]string{"claude-opus-5-5": "medium", "claude-haiku-5-5": "medium", "claude-sonnet-5-5": "high", "claude-fable-5-2": "high"} {
		t.Run(id, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body anthropicRequest
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Error(err)
				}
				if r.URL.Path != "/v1/messages" || body.Model != id || body.MaxTokens != 65536 || body.OutputConfig == nil || body.OutputConfig.Effort != effort || body.Temperature != nil {
					t.Errorf("unexpected request to %s for %s, effort %v", r.URL.Path, body.Model, body.OutputConfig)
				}
				fmt.Fprint(w, `{"content":[{"type":"text","text":"ok"}]}`)
			}))
			defer server.Close()
			cfg := config.Config{Provider: "anthropic", ModelName: id, ApiURL: server.URL + "/v1"}
			config.ApplyProviderDefaults(&cfg)
			if _, err := callLLMOnce(t.Context(), cfg, []Message{{Role: "user", Content: "test"}}, false, nil); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestExplicitChatRequestUsesGatewayPathWithQuery(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/gateway/v1/chat/completions" || r.URL.RawQuery != "api-version=2026-01-01" {
			t.Errorf("got %s", r.URL)
		}
		fmt.Fprint(w, `{"choices":[{"message":{"content":"ok"}}]}`)
	}))
	defer server.Close()
	cfg := config.Config{Provider: "custom", APIProtocol: config.ProtocolOpenAIChat, ModelName: "served-id", ApiURL: server.URL + "/gateway/v1/responses?api-version=2026-01-01"}
	if _, err := callLLMOnce(t.Context(), cfg, []Message{{Role: "user", Content: "test"}}, false, nil); err != nil {
		t.Fatal(err)
	}
}

package analyzer

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"ai-edr/internal/config"
)

func TestGeminiSignatureIsBoundToTheOriginalChatRoute(t *testing.T) {
	requests := make(chan string, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		requests <- string(body)
		fmt.Fprint(w, `{"choices":[{"message":{"content":"ok"}}]}`)
	}))
	defer server.Close()
	origin := config.Config{Provider: "google", ModelName: "gemini-3.8-flash", ApiURL: server.URL + "/v1"}
	extra := map[string]json.RawMessage{"extra_content": json.RawMessage(`{"google":{"thought_signature":"opaque+=="}}`)}
	captured := chatToolCall(origin, "id", "tool_catalog", "{}", extra)
	call := ToolCall{ID: captured.ID, Type: "function", Gemini: captured.Gemini, Extra: captured.Extra}
	call.Function.Name, call.Function.Arguments = captured.Name, captured.Arguments
	history := []Message{{Role: "assistant", ToolCalls: []ToolCall{call}}, {Role: "tool", ToolCallID: call.ID, Content: "ok"}}
	for _, test := range []struct {
		name string
		edit func(*config.Config)
	}{
		{"model", func(c *config.Config) { c.ModelName = "gemini-4-hydrogen" }},
		{"provider", func(c *config.Config) { c.Provider = "custom" }},
		{"endpoint", func(c *config.Config) { c.ApiURL = server.URL + "/other" }},
		{"unrelated model", func(c *config.Config) { c.Provider, c.ModelName = "custom", "other" }},
		{"original after failover", nil},
	} {
		t.Run(test.name, func(t *testing.T) {
			cfg := origin
			if test.edit != nil {
				test.edit(&cfg)
			}
			if _, err := callOpenAICompatible(t.Context(), cfg, history, false, nil); err != nil {
				t.Fatal(err)
			}
			body := <-requests
			if strings.Contains(body, "_gemini") || strings.Contains(body, "opaque+==") != (test.edit == nil) ||
				strings.Contains(body, "extra_content") != (test.edit == nil) {
				t.Fatal("unexpected signature metadata for selected route")
			}
		})
	}
	// An old checkpoint may contain a raw field without any source binding.
	unscoped := call
	unscoped.Gemini, unscoped.Extra = nil, extra
	history[0].ToolCalls = append(history[0].ToolCalls, unscoped)
	input, err := buildOpenAIResponsesInput(history)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(input)
	if err != nil || strings.Contains(string(raw), "opaque") || strings.Contains(string(raw), "_gemini") {
		t.Fatal("signature leaked to Responses protocol")
	}
	if _, err := callOpenAICompatible(t.Context(), origin, history, false, nil); err != nil {
		t.Fatal(err)
	}
	if strings.Count(<-requests, "opaque+==") != 1 {
		t.Fatal("unscoped metadata was treated as a signature")
	}
}

func TestGeminiMissingOrMalformedSignatureIsNotReplaced(t *testing.T) {
	cfg := config.Config{Provider: "custom", ModelName: "google/gemini-4-hydrogen", ApiURL: "https://gateway.invalid/v1"}
	for _, raw := range []string{`null`, `{}`, `{"google":{"thought_signature":null}}`, `{"google":{"thought_signature":" "}}`, `{"google":{"thought_signature":1}}`} {
		call := chatToolCall(cfg, "id", "tool_catalog", "{}", map[string]json.RawMessage{
			"extra_content": json.RawMessage(raw), "arbitrary": json.RawMessage(`true`),
		})
		if call.Gemini != nil || len(call.Extra) != 0 {
			t.Fatal("malformed signature produced replayable metadata")
		}
	}
}

func TestGeminiSignatureDoesNotFollowRedirects(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/other" {
			t.Error("request was replayed at a different endpoint")
			return
		}
		http.Redirect(w, r, "/other", http.StatusTemporaryRedirect)
	}))
	defer server.Close()
	cfg := config.Config{Provider: "google", ModelName: "gemini-4-hydrogen", ApiURL: server.URL}
	call := ToolCall{ID: "one", Gemini: &GeminiToolSignature{Source: geminiChatScope(cfg), Signature: "opaque"}}
	for _, stream := range []func(string){nil, func(string) {}} {
		if _, err := callOpenAICompatible(t.Context(), cfg, []Message{{Role: "assistant", ToolCalls: []ToolCall{call}}}, false, stream); err == nil {
			t.Fatal("redirect should not complete a signed request")
		}
	}
}

package modelservice

import (
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAskProviderMasksAndRestoresAcrossProtocols(t *testing.T) {
	const prompt = "Please summarize device 192.168.1.200 with password=example-value."
	tests := []struct {
		provider, path, header, key string
		extract                     func(*testing.T, map[string]json.RawMessage) string
		reply                       func(string) any
	}{
		{
			provider: "gemini", path: "/v1beta/models/sample:generateContent", header: "x-goog-api-key", key: "fixture",
			extract: func(t *testing.T, body map[string]json.RawMessage) string {
				var contents []struct{ Parts []struct{ Text string } }
				if err := json.Unmarshal(body["contents"], &contents); err != nil || len(contents) != 1 || len(contents[0].Parts) != 1 || !strings.Contains(string(body["systemInstruction"]), "opaque placeholders") {
					t.Error("expected masked Gemini user turn and system instruction")
					return ""
				}
				return contents[0].Parts[0].Text
			},
			reply: func(text string) any {
				return map[string]any{"candidates": []any{map[string]any{"content": map[string]any{"parts": []any{
					map[string]any{"thought": true, "text": "reasoning"}, map[string]any{"text": text},
				}}}}}
			},
		},
		{
			provider: "anthropic", path: "/v1beta/messages", header: "x-api-key", key: "fixture",
			extract: func(t *testing.T, body map[string]json.RawMessage) string {
				var turns []struct{ Role, Content string }
				if err := json.Unmarshal(body["messages"], &turns); err != nil || len(turns) != 1 || turns[0].Role != "user" || len(body["max_tokens"]) == 0 || !strings.Contains(string(body["system"]), "opaque placeholders") {
					t.Error("expected masked Claude user turn and system instruction")
					return ""
				}
				return turns[0].Content
			},
			reply: func(text string) any {
				return map[string]any{"content": []any{map[string]string{"type": "thinking", "thinking": "reasoning"}, map[string]string{"type": "text", "text": text}}}
			},
		},
		{
			provider: "openrouter", path: "/v1beta/chat/completions", header: "Authorization", key: "Bearer fixture",
			extract: chatPrompt,
			reply:   chatFixtureReply,
		},
		{
			provider: "xai", path: "/v1beta/chat/completions", header: "Authorization", key: "Bearer fixture",
			extract: chatPrompt,
			reply:   chatFixtureReply,
		},
		{
			provider: "compatible", path: "/v1beta/chat/completions",
			extract: chatPrompt,
			reply:   chatFixtureReply,
		},
		{
			provider: "ollama", path: "/v1beta/api/chat",
			extract: func(t *testing.T, body map[string]json.RawMessage) string {
				if string(body["stream"]) != "false" {
					t.Error("expected a single JSON response")
				}
				return chatPrompt(t, body)
			},
			reply: func(text string) any {
				return map[string]any{"done": true, "message": map[string]string{"content": text, "thinking": "reasoning"}}
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.provider, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				if req.Method != http.MethodPost || req.URL.Path != tc.path || req.Header.Get(tc.header) != tc.key {
					t.Error("unexpected endpoint, method, or authorization")
				}
				if tc.header == "" && req.Header.Get("Authorization") != "" {
					t.Error("unauthenticated compatible request sent an authorization header")
				}
				if tc.provider == "anthropic" && req.Header.Get("anthropic-version") != "2026-10-21" {
					t.Error("missing Claude API version")
				}
				var body map[string]json.RawMessage
				if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
					t.Errorf("request JSON: %v", err)
					return
				}
				if body["tools"] != nil || body["thinking"] != nil {
					t.Error("unexpected tool or provider-specific thinking field")
				}
				masked := tc.extract(t, body)
				if strings.Contains(masked, "192.168.1.200") || strings.Contains(masked, "example-value") || strings.Count(masked, "[[DS_") != 2 {
					t.Error("request did not mask both sensitive values")
				}
				_ = json.NewEncoder(w).Encode(tc.reply(masked))
			}))
			defer server.Close()
			redactor, err := NewRedactor(nil)
			if err != nil {
				t.Fatal(err)
			}
			key := "fixture"
			if tc.header == "" {
				key = ""
			}
			answer, err := AskProvider(t.Context(), tc.provider, server.URL+"/v1beta", key, AskOptions{Model: "sample", Prompt: prompt, Redactor: redactor})
			if err != nil || answer != prompt {
				t.Fatalf("response = %q, error = %v", answer, err)
			}
		})
	}
}

func TestAskProviderRejectsMissingModelAndReportsTruncatedAnswer(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		fmt.Fprint(w, `{"candidates":[{"finishReason":"MAX_TOKENS","content":{"parts":[{"text":"partial"}]}}]}`)
	}))
	t.Cleanup(server.Close)
	opt := AskOptions{Prompt: "Summarize this."}
	if got, err := AskProvider(t.Context(), "gemini", server.URL, "fixture", opt); got != "" || err == nil || !strings.Contains(err.Error(), "--model") {
		t.Fatalf("empty model = %q, error = %v", got, err)
	}
	opt.Model = "models/sample"
	if got, err := AskProvider(t.Context(), "gemini", server.URL, "fixture", opt); got != "partial" || err == nil || !strings.Contains(err.Error(), "不完整") {
		t.Fatalf("truncated answer = %q, error = %v", got, err)
	}
}

func TestXAIImageQuestion(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		var body struct {
			Messages []struct {
				Content []struct {
					Type     string
					Text     string
					ImageURL struct{ URL string } `json:"image_url"`
				}
			}
		}
		if err := json.NewDecoder(req.Body).Decode(&body); err != nil || req.URL.Path != "/v1/chat/completions" || len(body.Messages) != 1 {
			t.Error("unexpected xAI image request")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		parts := body.Messages[0].Content
		if len(parts) != 2 || parts[0].Text != "Read this image" || parts[1].Type != "image_url" ||
			!strings.HasPrefix(parts[1].ImageURL.URL, "data:image/png;base64,") {
			t.Error("expected text and inline PNG in a single user turn")
		}
		_ = json.NewEncoder(w).Encode(chatFixtureReply("read"))
	}))
	t.Cleanup(server.Close)
	dir := t.TempDir()
	file, err := os.Create(filepath.Join(dir, "pixel.png"))
	if err != nil {
		t.Fatal(err)
	}
	encodeErr := png.Encode(file, image.NewRGBA(image.Rect(0, 0, 1, 1)))
	if err := file.Close(); err != nil || encodeErr != nil {
		t.Fatalf("write fixture: %v, %v", encodeErr, err)
	}
	opt := AskOptions{Model: "grok-fixture", Prompt: "Read this image", Image: file.Name()}
	if answer, err := AskProvider(t.Context(), "xai", server.URL+"/v1", "fixture", opt); answer != "read" || err != nil {
		t.Fatalf("image answer = %q, error = %v", answer, err)
	}
	opt.Image = filepath.Join(dir, "unsupported.gif")
	if err := os.WriteFile(opt.Image, []byte("GIF89a"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := AskProvider(t.Context(), "xai", server.URL+"/v1", "fixture", opt); err == nil || !strings.Contains(err.Error(), "PNG 或 JPEG") {
		t.Fatalf("GIF error = %v", err)
	}
}

func chatPrompt(t *testing.T, body map[string]json.RawMessage) string {
	t.Helper()
	var turns []struct{ Role, Content string }
	if err := json.Unmarshal(body["messages"], &turns); err != nil || len(turns) != 2 || turns[0].Role != "system" || turns[1].Role != "user" {
		t.Error("expected system instruction and masked user turn")
		return ""
	}
	return turns[1].Content
}

func chatFixtureReply(text string) any {
	return map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": text}}}}
}

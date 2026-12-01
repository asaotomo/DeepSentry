package operatorcli

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"ai-edr/internal/config"
)

func TestMediaTranscriptSummarySendsOnlyTextToConfiguredPrimary(t *testing.T) {
	useTemporaryPrivacyHome(t)
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		var payload struct {
			Model    string          `json:"model"`
			Messages json.RawMessage `json:"messages"`
			Tools    json.RawMessage `json:"tools"`
		}
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Errorf("invalid primary model request: %v", err)
		}
		if r.Header.Get("Authorization") != "Bearer primary-key" || payload.Model != "primary-fixture" || len(payload.Tools) != 0 {
			t.Error("expected the configured primary model without executable tools")
		}
		messages := string(payload.Messages)
		if !strings.Contains(messages, "Jordan") || !strings.Contains(messages, "整理纪要") || strings.Contains(messages, "asr-123") {
			t.Error("expected the original request and transcript without ASR response metadata")
		}
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"Jordan 周四检查备份。"}}]}`))
	}))
	t.Cleanup(server.Close)
	primary := config.Config{Provider: "custom", APIProtocol: "openai_chat", ModelName: "primary-fixture", ApiKey: "primary-key", ApiURL: server.URL}
	input := operatorInput{sent: "整理纪要"}
	result, err := summarizeMediaTranscript(t.Context(), primary, input, json.RawMessage(`{"request_id":"asr-123","text":"Jordan will verify backups on Thursday.","duration_ms":3000}`), true)
	if err != nil || !strings.Contains(result.display, "录音纪要 · 主模型 primary-fixture") || result.narration != "Jordan 周四检查备份。" {
		t.Fatalf("unexpected transcript summary %+v, %v", result, err)
	}
	if _, err := summarizeMediaTranscript(t.Context(), primary, input, json.RawMessage(`{"text":"   "}`), false); err == nil {
		t.Fatal("accepted an empty transcript")
	}
	if n := requests.Load(); n != 1 {
		t.Errorf("expected one primary request for the nonempty transcript, got %d", n)
	}
}

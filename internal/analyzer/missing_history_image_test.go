package analyzer

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"ai-edr/internal/config"
	"ai-edr/internal/modelservice"
)

func TestMissingOldImageDoesNotBlockTextFollowup(t *testing.T) {
	for _, protocol := range []string{config.ProtocolOpenAIChat, config.ProtocolOpenAIResponses, config.ProtocolAnthropicMessages} {
		t.Run(protocol, func(t *testing.T) {
			before := config.GlobalConfig
			t.Cleanup(func() { config.GlobalConfig = before })
			message := imageMessage(t)
			message.Synthetic = true
			if err := os.Remove(message.Attachments[0].Path); err != nil {
				t.Fatal(err)
			}
			var hits atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				hits.Add(1)
				var body map[string]any
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Error(err)
				}
				encoded, _ := json.Marshal(body)
				if !strings.Contains(string(encoded), "图片附件已不可用") || strings.Contains(string(encoded), "data:image/") {
					t.Errorf("missing image must be represented honestly as text: %s", encoded)
				}
				switch protocol {
				case config.ProtocolOpenAIResponses:
					_, _ = w.Write([]byte(`{"output_text":"hello","status":"completed"}`))
				case config.ProtocolAnthropicMessages:
					_, _ = w.Write([]byte(`{"content":[{"type":"text","text":"hello"}]}`))
				default:
					_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"hello"}}]}`))
				}
			}))
			defer server.Close()
			disabled := false
			config.GlobalConfig = config.Config{Provider: "custom", APIProtocol: protocol, ApiURL: server.URL, ModelName: "text-only", VisionMode: "disabled", Privacy: modelservice.PrivacyRuntimeConfig{Enabled: &disabled}}
			history := []Message{{Role: "user", Content: "此前的任务"}, message, {Role: "user", Content: "你好"}}
			result, err := CallLLMWithRetryContext(context.Background(), history, false, nil)
			if err != nil || result.Content != "hello" || hits.Load() != 1 {
				t.Fatalf("text followup was blocked by the old image: result=%q hits=%d err=%v", result.Content, hits.Load(), err)
			}
			if len(history[1].Attachments) != 1 {
				t.Fatal("request conversion modified its caller's history")
			}
		})
	}
}

func TestMissingCurrentImageIsNotRetriedOrSilentlyRemoved(t *testing.T) {
	before := config.GlobalConfig
	t.Cleanup(func() { config.GlobalConfig = before })
	disabled := false
	config.GlobalConfig = config.Config{Provider: "custom", ApiURL: "http://127.0.0.1:1", ModelName: "vision-test", VisionMode: "enabled", LLMRetries: 3, Privacy: modelservice.PrivacyRuntimeConfig{Enabled: &disabled}}
	missing := ImageAttachment{Path: filepath.Join(t.TempDir(), "screen-d775503.png")}
	history := []Message{{Role: "user", Content: "分析这张图片", Attachments: []ImageAttachment{missing}}}
	_, err := CallLLMWithRetryContext(context.Background(), history, false, nil)
	var inputError *imageInputError
	if !errors.As(err, &inputError) || !errors.Is(err, os.ErrNotExist) || isRetryable(err) {
		t.Fatalf("missing current input must fail as a local image error, not an HTTP 503: %v", err)
	}
	if strings.Contains(err.Error(), "总尝试") || len(history[0].Attachments) != 1 {
		t.Fatalf("current input was retried or dropped: %v", err)
	}
}

func TestPruneMissingHistoryImagesPreservesValidAndChangedFiles(t *testing.T) {
	missing := imageMessage(t).Attachments[0]
	if err := os.Remove(missing.Path); err != nil {
		t.Fatal(err)
	}
	valid := imageMessage(t).Attachments[0]
	changed := imageMessage(t).Attachments[0]
	if err := os.WriteFile(changed.Path, []byte("changed image"), 0o600); err != nil {
		t.Fatal(err)
	}
	history := []Message{{Role: "user", Content: "old", Attachments: []ImageAttachment{missing, valid, missing, changed}}, {Role: "user", Content: "followup"}}
	next := pruneUnavailableHistoryImages(history)
	if len(next[0].Attachments) != 2 || next[0].Attachments[0].Path != valid.Path || next[0].Attachments[1].Path != changed.Path || len(history[0].Attachments) != 4 {
		t.Fatalf("pruning did not preserve valid/changed input and original history: %#v", next)
	}
	again := pruneUnavailableHistoryImages(next)
	if again[0].Content != next[0].Content {
		t.Fatal("repeated cleanup appended duplicate notices")
	}
}

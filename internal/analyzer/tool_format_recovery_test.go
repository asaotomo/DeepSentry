package analyzer

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"ai-edr/internal/config"
	"ai-edr/internal/modelservice"
)

func TestMalformedToolArgumentsRegenerateOnceWithProtectedInput(t *testing.T) {
	for _, stream := range []bool{false, true} {
		t.Run(fmt.Sprint("stream=", stream), func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			t.Setenv("USERPROFILE", home)
			if err := modelservice.SavePrivacyPreference(true); err != nil {
				t.Fatal(err)
			}
			previous := config.GlobalConfig
			t.Cleanup(func() { config.GlobalConfig = previous })
			var requests atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				body, _ := io.ReadAll(req.Body)
				if strings.Contains(string(body), "192.0.2.77") || strings.Contains(string(body), "fixture-private-password") {
					t.Error("format recovery exposed original sensitive input")
				}
				n := requests.Add(1)
				if n == 2 && (!strings.Contains(string(body), "所有工具均未执行") || strings.Contains(string(body), "broken-candidate")) {
					t.Error("recovery replayed malformed model output or lost its execution boundary")
				}
				arguments := `{"name":"ping"}`
				if n == 1 {
					arguments = `{"broken-candidate":`
				}
				if stream {
					w.Header().Set("Content-Type", "text/event-stream")
					data, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"tool_calls": []any{map[string]any{"index": 0, "id": "call_fixture", "function": map[string]string{"name": "tool_catalog", "arguments": arguments}}}}, "finish_reason": "tool_calls"}}, "usage": map[string]int{"total_tokens": 9}})
					fmt.Fprintf(w, "data: %s\n\ndata: [DONE]\n\n", data)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"tool_calls": []any{map[string]any{"id": "call_fixture", "function": map[string]string{"name": "tool_catalog", "arguments": arguments}}}}, "finish_reason": "tool_calls"}}, "usage": map[string]int{"total_tokens": 9}})
			}))
			defer server.Close()
			config.GlobalConfig = config.Config{Provider: "custom", ApiURL: server.URL, ApiKey: "none", ModelName: "fixture", APIProtocol: config.ProtocolOpenAIChat, LLMRetries: 0}
			var onStream func(string)
			if stream {
				onStream = func(string) {}
			}
			usage := 0
			result, err := callLLMWithUsageContext(t.Context(), []Message{{Role: "user", Content: "主机 192.0.2.77，密码：fixture-private-password"}}, true, onStream, func(u TokenUsage) { usage += u.TotalTokens })
			if err != nil || requests.Load() != 2 || result.Attempts != 2 || result.ToolCallArgs != `{"name":"ping"}` || usage != 18 {
				t.Fatalf("recovery result=%+v requests=%d usage=%d err=%v", result, requests.Load(), usage, err)
			}
		})
	}
}

func TestToolFormatRecoveryIsBoundedAndDoesNotRetryLengthFailures(t *testing.T) {
	for _, reason := range []string{"tool_calls", "length"} {
		t.Run(reason, func(t *testing.T) {
			previous := config.GlobalConfig
			t.Cleanup(func() { config.GlobalConfig = previous })
			var requests atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				requests.Add(1)
				w.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"id\":\"call_bad\",\"function\":{\"name\":\"document_create\",\"arguments\":\"{\\\"spec\\\":\"}}]},\"finish_reason\":%q}]}\n\ndata: [DONE]\n\n", reason)
			}))
			defer server.Close()
			config.GlobalConfig = config.Config{Provider: "custom", ApiURL: server.URL, ApiKey: "none", ModelName: "fixture", APIProtocol: config.ProtocolOpenAIChat, LLMRetries: 0}
			result, err := CallLLMWithRetryContext(t.Context(), []Message{{Role: "user", Content: "生成文档"}}, true, func(string) {})
			want := int32(2)
			if reason == "length" {
				want = 1
			}
			if err == nil || requests.Load() != want || len(result.ToolCalls) != 0 {
				t.Fatalf("partial actions escaped or retry was unbounded: result=%+v requests=%d err=%v", result, requests.Load(), err)
			}
			var invalid *invalidToolArgumentsError
			if errors.As(err, &invalid) != (reason == "tool_calls") {
				t.Fatalf("wrong failure classification: %v", err)
			}
		})
	}
}

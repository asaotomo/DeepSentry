package harness

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"ai-edr/internal/analyzer"
	"ai-edr/internal/config"
	"ai-edr/internal/modelservice"
	"ai-edr/internal/security"
)

func TestGeminiToolHistoryAcrossStepsAndParallelStream(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	if err := modelservice.SavePrivacyPreference(true); err != nil {
		t.Fatal(err)
	}
	// The opaque signature must not be treated as user text by the redactor.
	if _, err := modelservice.SaveAliasRule(modelservice.AliasRule{Source: "192.0.2.77", Alias: "198.51.100.40"}, false); err != nil {
		t.Fatal(err)
	}
	var step atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := step.Add(1)
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			return
		}
		var req struct {
			Stream   bool `json:"stream"`
			Messages []struct {
				Role  string `json:"role"`
				Calls []struct {
					ID    string          `json:"id"`
					Extra json.RawMessage `json:"extra_content"`
				} `json:"tool_calls"`
			} `json:"messages"`
		}
		if err := json.Unmarshal(body, &req); err != nil {
			t.Error(err)
			return
		}
		if req.Stream != (n == 2) || strings.Contains(string(body), "_gemini") || strings.Contains(string(body), "untrusted") ||
			strings.Count(string(body), "thought_signature") != int(n)-1 || strings.Count(string(body), "opaque/") != int(n)-1 {
			t.Errorf("step %d leaked metadata, or lost or duplicated a signature", n)
		}
		var ids []string
		for _, message := range req.Messages {
			for _, call := range message.Calls {
				ids = append(ids, call.ID)
				want := map[string]string{
					"one": `{"google":{"thought_signature":"opaque/192.0.2.77+=="}}`,
					"two": `{"google":{"thought_signature":"opaque/delayed+=="}}`,
				}
				if message.Role != "assistant" || string(call.Extra) != want[call.ID] {
					t.Errorf("step %d sent invalid signature metadata on %s", n, call.ID)
				}
			}
		}
		if strings.Join(ids, ",") != map[int32]string{1: "", 2: "one", 3: "one,two,three"}[n] {
			t.Errorf("step %d sent tool sequence %v", n, ids)
		}
		w.Header().Set("Content-Type", "application/json")
		switch n {
		case 1:
			fmt.Fprint(w, `{"choices":[{"message":{"tool_calls":[{"id":"one","type":"function","function":{"name":"tool_catalog","arguments":"{}"},"provider_data":"untrusted","extra_content":{"google":{"thought_signature":"opaque/192.0.2.77+==","other":"untrusted"},"more":"untrusted"}}]}}]}`)
		case 2:
			w.Header().Set("Content-Type", "text/event-stream")
			for _, delta := range []string{
				`{"index":1,"id":"three","function":{"name":"tool_catalog","arguments":"{}"},"other":"untrusted"}`,
				`{"index":0,"id":"two","function":{"name":"tool_catalog","arguments":"{"}}`,
				`{"index":0,"function":{"arguments":"}"}}`,
				`{"index":0,"extra_content":{"google":{"thought_signature":"opaque/delayed+==","other":"untrusted"}}}`,
				`{"index":0,"extra_content":null}`,
			} {
				fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{\"tool_calls\":[%s]}}]}\n\n", delta)
			}
			fmt.Fprint(w, "data: [DONE]\n\n")
		default:
			fmt.Fprint(w, `{"choices":[{"message":{"content":"done"}}]}`)
		}
	}))
	defer server.Close()
	before := config.GlobalConfig
	t.Cleanup(func() { config.GlobalConfig = before })
	config.GlobalConfig = config.Config{Provider: "google", ModelName: "gemini-4-hydrogen", ApiURL: server.URL, APIProtocol: config.ProtocolOpenAIChat}
	history := []analyzer.Message{{Role: "user", Content: "Show the available tools."}}
	for i := 0; i < 2; i++ {
		opts := analyzer.StepOptions{Context: t.Context(), History: &history, UseNativeTools: true}
		if i == 1 {
			opts.OnStream = func(string) { t.Error("tool metadata entered visible output") }
		}
		res, err := analyzer.RunAgentStepWithOptions(opts)
		if err != nil {
			t.Fatal(err)
		}
		action := ParseAction(res)
		visible := RedactedAction(action)
		if visible.NativeCallGemini != nil || len(visible.ToolCalls) > 0 && visible.ToolCalls[0].Gemini != nil {
			t.Fatal("signature exposed to UI")
		}
		result := &ActionResult{Output: "ok"}
		for _, call := range action.ToolCalls {
			result.ToolResults = append(result.ToolResults, ToolCallResult{ID: call.ID, Name: call.Name, Output: "ok"})
		}
		appendActionResultHistory(&history, action, result)
		raw, err := security.RedactJSON(history)
		if err != nil {
			t.Fatal(err)
		}
		history = nil
		if err := json.Unmarshal(raw, &history); err != nil {
			t.Fatal(err)
		}
	}
	result, err := analyzer.CallLLMWithRetryContext(t.Context(), history, true, nil)
	if err != nil || result.Content != "done" || step.Load() != 3 {
		t.Fatalf("round trip failed after %d requests: %v", step.Load(), err)
	}
}

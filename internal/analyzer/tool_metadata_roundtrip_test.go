package analyzer

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"ai-edr/internal/config"
)

func TestToolCallExtraSurvivesMergeCheckpointAndModelSwitch(t *testing.T) {
	merged := mergeToolCallExtras(map[string]json.RawMessage{
		"provider_data": json.RawMessage(`{"state":"keep","turn":1}`),
	}, map[string]json.RawMessage{
		"provider_data": json.RawMessage(`null`),
	})
	merged = mergeToolCallExtras(merged, map[string]json.RawMessage{
		"provider_data": json.RawMessage(`{"turn":2}`),
	})
	var provider map[string]any
	if err := json.Unmarshal(merged["provider_data"], &provider); err != nil || provider["state"] != "keep" || provider["turn"] != float64(2) {
		t.Fatalf("null chunk wiped or failed to merge nested metadata: %s", merged["provider_data"])
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"id\":\"call_meta\",\"type\":\"function\",\"function\":{\"name\":\"ping\",\"arguments\":\"{\\\"host\\\":\\\"\"},\"provider_data\":{\"state\":\"keep\",\"turn\":1}}]}}]}\n\n"))
		_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"function\":{\"arguments\":\"10.0.0.8\\\"}\"},\"provider_data\":null}]}}]}\n\n"))
		_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"provider_data\":{\"turn\":2}}]}}]}\n\n"))
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
	}))
	defer server.Close()
	result, err := callOpenAICompatible(context.Background(), config.Config{ApiURL: server.URL, ModelName: "test", ApiKey: "none"}, []Message{{Role: "user", Content: "ping"}}, true, func(string) {})
	if err != nil || len(result.ToolCalls) != 1 || result.ToolCalls[0].Arguments != `{"host":"10.0.0.8"}` {
		t.Fatalf("stream result=%#v err=%v", result, err)
	}
	if err := json.Unmarshal(result.ToolCalls[0].Extra["provider_data"], &provider); err != nil || provider["state"] != "keep" || provider["turn"] != float64(2) {
		t.Fatalf("stream extra=%s err=%v", result.ToolCalls[0].Extra["provider_data"], err)
	}

	call := ToolCall{ID: result.ToolCalls[0].ID, Type: "function", Extra: result.ToolCalls[0].Extra}
	call.Function.Name = result.ToolCalls[0].Name
	call.Function.Arguments = result.ToolCalls[0].Arguments
	raw, err := json.Marshal([]Message{{Role: "assistant", ToolCalls: []ToolCall{call}}})
	if err != nil {
		t.Fatal(err)
	}
	var restored []Message
	if err := json.Unmarshal(raw, &restored); err != nil {
		t.Fatal(err)
	}
	if string(restored[0].ToolCalls[0].Extra["provider_data"]) != string(call.Extra["provider_data"]) {
		t.Fatalf("checkpoint JSON lost extra: %s", raw)
	}

	chat, err := buildOpenAIChatMessages(restored)
	if err != nil {
		t.Fatal(err)
	}
	chatRaw, err := json.Marshal(chat)
	if err != nil || !strings.Contains(string(chatRaw), `"state":"keep"`) {
		t.Fatalf("chat replay lost extra: %s", chatRaw)
	}
	responses, err := buildOpenAIResponsesInput(restored)
	if err != nil {
		t.Fatal(err)
	}
	responsesRaw, err := json.Marshal(responses)
	if err != nil || !strings.Contains(string(responsesRaw), `"state":"keep"`) {
		t.Fatalf("responses replay lost extra: %s", responsesRaw)
	}

	var parsed responsesResponse
	payload := `{"status":"completed","output":[{"type":"function_call","id":"fc_1","call_id":"call_meta","name":"ping","arguments":"{\"host\":\"10.0.0.8\"}","provider_data":{"state":"keep","turn":2}}]}`
	if err := json.Unmarshal([]byte(payload), &parsed); err != nil || string(parsed.Output[0].Extra["provider_data"]) == "" {
		t.Fatalf("responses output dropped extra: %#v err=%v", parsed.Output, err)
	}
}

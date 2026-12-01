package analyzer

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"ai-edr/internal/config"
	"ai-edr/internal/modelservice"
)

func TestSettingsToolAvailableWithoutLexicalIntentAndWithActionSchema(t *testing.T) {
	for _, text := range []string{"以后最多等三分钟", "把界面调亮一点", "后续回答最多2048个token", "识别 DEV- 加六位数字这一类设备标签", "你好"} {
		found := false
		for _, def := range AgentToolDefinitionsForContextWithPinned(1, text, nil) {
			if def.Function.Name != "settings_apply" {
				continue
			}
			found = true
			raw, _ := json.Marshal(def.Function.Parameters)
			for _, field := range []string{"remember_pattern", "set_llm_timeout", "set_context", "pattern_rule", "additionalProperties"} {
				if !strings.Contains(string(raw), field) {
					t.Fatalf("settings schema missing %q", field)
				}
			}
		}
		if !found {
			t.Fatalf("model could not interpret settings semantically: %q", text)
		}
	}
}

func TestAgentRestoresPrivateSettingsLocallyBeforeExecution(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	if err := modelservice.SavePrivacyPreference(true); err != nil {
		t.Fatal(err)
	}
	const request = "以后把 192.0.2.77 显示为 运维节点甲"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct{ Messages []struct{ Content string } }
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
			w.WriteHeader(400)
			return
		}
		text := body.Messages[len(body.Messages)-1].Content
		if strings.Contains(text, "192.0.2.77") {
			t.Error("settings original leaked to model")
		}
		alias := regexp.MustCompile(`\[\[DS_[^\]]+\]\]`).FindString(text)
		if alias == "" {
			t.Error("missing private placeholder")
			w.WriteHeader(400)
			return
		}
		args, _ := json.Marshal(map[string]any{"request": text, "decision": map[string]string{"action": "remember_alias", "source": alias, "alias": "运维节点甲"}})
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"tool_calls": []any{map[string]any{"id": "call_settings", "type": "function", "function": map[string]string{"name": "settings_apply", "arguments": string(args)}}}}}}})
	}))
	defer server.Close()
	old := config.GlobalConfig
	t.Cleanup(func() { config.GlobalConfig = old })
	config.GlobalConfig = config.Config{Provider: "deepseek", ApiURL: server.URL, ModelName: "fixture", UseNativeTools: true}
	history := []Message{{Role: "user", Content: request}}
	result, err := RunAgentStepWithOptions(StepOptions{Context: t.Context(), History: &history, UseNativeTools: true})
	if err != nil || result.ToolName != "settings_apply" || result.ToolArgs["request"] != request || !strings.Contains(result.ToolArgs["decision"], "192.0.2.77") {
		t.Fatalf("private settings blocked or corrupted: %+v %v", result, err)
	}
	if history[0].Content != request {
		t.Fatal("local user history mutated")
	}
}

func TestLocalRestorationResolvesBothSettingsAndOtherToolArguments(t *testing.T) {
	r, err := modelservice.NewRedactor(nil)
	if err != nil {
		t.Fatal(err)
	}
	masked, err := r.Mask("192.0.2.77")
	if err != nil {
		t.Fatal(err)
	}
	settings, _ := json.Marshal(map[string]string{"request": "记住 " + masked})
	unsafe, _ := json.Marshal(map[string]string{"host": masked})
	response := AgentResponse{Action: "tool_batch", NativeToolCalls: []NativeToolCall{{Name: "settings_apply", Arguments: string(settings)}, {Name: "http_probe", Arguments: string(unsafe)}}}
	if err := restoreLocalAgentAction(&response, r); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(response.NativeToolCalls[0].Arguments, "192.0.2.77") || !strings.Contains(response.NativeToolCalls[1].Arguments, "192.0.2.77") {
		t.Fatal("known values did not reach normal local tool validation")
	}
}

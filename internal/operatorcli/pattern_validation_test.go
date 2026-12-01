package operatorcli

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"ai-edr/internal/config"
	"ai-edr/internal/modelservice"
)

func TestBadGeneratedCounterexampleDoesNotOverwriteSavedRule(t *testing.T) {
	useTemporaryPrivacyHome(t)
	const original = `\bTEST-[0-9]{4}\b`
	if _, err := modelservice.SavePatternRule(modelservice.StoredPatternRule{Name: "测试号", Pattern: original}, false); err != nil {
		t.Fatal(err)
	}
	rule := &settingsPatternRule{Name: "测试号", Pattern: `TEST-[0-9]{4}`, Sample: "TEST-1234", Scope: "TEST- 加四位数字", Samples: []string{"TEST-1234", "TEST-5678"}, NonMatches: []string{"TEST-12345", "普通文本"}}
	if _, _, err := ApplyPrivacySetting(SettingsDecision{Action: "remember_pattern", PatternRule: rule}); err == nil {
		t.Fatal("accepted a partial match inside an invalid longer value")
	}
	rules, err := modelservice.LoadPatternRules()
	if err != nil || len(rules) != 1 || rules[0].Pattern != original {
		t.Fatal("validation failure changed the saved rule")
	}
}

func TestSettingsModelRepairsInvalidRuleBeforeSaving(t *testing.T) {
	useTemporaryPrivacyHome(t)
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		var body struct{ Messages []struct{ Content string } }
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		if calls == 2 && !strings.Contains(body.Messages[0].Content, "误匹配反例") {
			t.Error("model did not receive actual validation failure")
		}
		pattern := `TEST-[0-9]{4}`
		if calls == 2 {
			pattern = `\bTEST-[0-9]{4}\b`
		}
		decision := SettingsDecision{Action: "remember_pattern", PatternRule: &settingsPatternRule{Name: "测试号", Pattern: pattern, Sample: "TEST-1234", Scope: "TEST- 加四位数字", Samples: []string{"TEST-1234", "TEST-5678"}, NonMatches: []string{"TEST-12345", "普通文本"}}}
		encoded, _ := json.Marshal(decision)
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": string(encoded)}}}})
	}))
	defer server.Close()
	cfg := config.Config{Provider: "deepseek", ApiURL: server.URL, ModelName: "fixture", APIProtocol: config.ProtocolOpenAIChat}
	d, err := InterpretSettings(t.Context(), cfg, "增加一个测试号规则：TEST- 加四位数字")
	if err != nil || calls != 2 {
		t.Fatalf("model repair failed: calls=%d err=%v", calls, err)
	}
	text, _, err := ApplyPrivacySetting(d)
	if err != nil || !strings.Contains(text, "生成来源：当前主模型") || !strings.Contains(text, "反例 2/2") {
		t.Fatalf("missing model evidence: %s, %v", text, err)
	}
}

func TestClarificationUsesTheModelsSpecificQuestion(t *testing.T) {
	d, err := DecodeSettingsDecision(`{"action":"clarify","question":"这种内部编号的前缀和长度是什么？可以提供一个虚构示例吗？"}`, "添加内部编号规则")
	if err != nil {
		t.Fatal(err)
	}
	text, handled, err := ApplyPrivacySetting(d)
	if err != nil || !handled || !strings.Contains(text, "前缀和长度") || !strings.Contains(text, "未写入") {
		t.Fatal("specific model question was discarded")
	}
}

func TestProtectedSettingsValidationFailureStillReturnsError(t *testing.T) {
	useTemporaryPrivacyHome(t)
	if err := modelservice.SavePrivacyPreference(true); err != nil {
		t.Fatal(err)
	}
	calls := 0
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": `{"action":"remember_pattern","pattern_rule":{"name":"测试号","pattern":"TEST-[0-9]{4}","sample":"TEST-1234"}}`}}}})
	}))
	defer proxy.Close()
	old := config.GlobalConfig
	t.Cleanup(func() { config.GlobalConfig = old })
	config.GlobalConfig.ControllerProxy = proxy.URL
	cfg := config.Config{Provider: "deepseek", ApiURL: "http://model.fixture.invalid/v1", ModelName: "fixture", APIProtocol: config.ProtocolOpenAIChat}
	d, err := InterpretSettings(t.Context(), cfg, "增加一个 TEST- 加四位数字的测试号脱敏规则")
	if err == nil || d.Action != "" || calls != 4 {
		t.Fatalf("failed protected validation became a success: calls=%d action=%s err=%v", calls, d.Action, err)
	}
	rules, loadErr := modelservice.LoadPatternRules()
	if loadErr != nil || len(rules) != 0 {
		t.Fatal("failed candidate was persisted")
	}
}

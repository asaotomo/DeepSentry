package operatorcli

import (
	"strings"
	"testing"

	"ai-edr/internal/config"
	"ai-edr/internal/modelservice"
)

func TestAgentDecisionAddsANamedFormatWithoutALocalRule(t *testing.T) {
	useTemporaryPrivacyHome(t)
	const utterance = "帮我增加一个车牌号的脱敏规则"
	decisionJSON := `{"action":"remember_pattern","pattern_rule":{"name":"车牌号","pattern":"[京津沪渝冀豫云辽黑湘皖鲁新苏浙赣鄂桂甘晋蒙陕吉闽贵粤青藏川宁琼使领][A-Z][A-HJ-NP-Z0-9]{5}","sample":"京A12345","scope":"测试普通七位车牌格式","samples":["京A12345","沪B67890"],"non_matches":["ABC12345","普通文本"]}}`
	text, err := ExecuteSettings(t.Context(), config.Config{}, utterance, decisionJSON)
	if err != nil || !strings.Contains(text, "车牌号") {
		t.Fatalf("agent decision was not applied: %q %v", text, err)
	}
	stored, err := modelservice.LoadPatternRules()
	if err != nil || len(stored) != 1 || stored[0].Name != "车牌号" || strings.Contains(stored[0].Pattern, "京A12345") {
		t.Fatalf("format rule was not stored from the model decision: %+v %v", stored, err)
	}
	redactor, err := modelRedactor("")
	if err != nil {
		t.Fatal(err)
	}
	masked, err := redactor.Mask("车辆 京B67890 在门口")
	if err != nil || strings.Contains(masked, "京B67890") || !strings.Contains(masked, "在门口") {
		t.Fatalf("the model-supplied format was not applied: %q %v", masked, err)
	}
}

func TestBroadModelPatternIsNotStored(t *testing.T) {
	const utterance = "帮我增加一个车牌号的脱敏规则"
	_, err := DecodeSettingsDecision(`{"action":"remember_pattern","pattern_rule":{"name":"车牌号","pattern":"[0-9]+","sample":"123456"}}`, utterance)
	if err == nil {
		t.Fatal("accepted a pattern that matches ordinary numbers")
	}
}

func TestNewFormatDoesNotDependOnLocalCommandWordsAndUpdateKeepsLabel(t *testing.T) {
	useTemporaryPrivacyHome(t)
	const utterance = "今后 EDGE- 加四位数字这种设备标签也遮住，标成 边缘设备"
	first := `{"action":"remember_pattern","pattern_rule":{"name":"设备标签","pattern":"\\bEDGE-[0-9]{4}\\b","sample":"EDGE-4826","scope":"EDGE- 加四位数字","samples":["EDGE-4826","EDGE-1234"],"non_matches":["EDGE-12345","普通文本"],"label":"边缘设备"}}`
	if _, err := ExecuteSettings(t.Context(), config.Config{}, utterance, first); err != nil {
		t.Fatal(err)
	}
	second := `{"action":"remember_pattern","pattern_rule":{"name":"设备标签","pattern":"\\bEDGE-[0-9]{4,6}\\b","sample":"EDGE-482632","scope":"EDGE- 加四到六位数字","samples":["EDGE-482632","EDGE-1234"],"non_matches":["EDGE-1234567","普通文本"]}}`
	if _, err := ExecuteSettings(t.Context(), config.Config{}, "设备标签也兼容六位数字", second); err != nil {
		t.Fatal(err)
	}
	rules, err := modelservice.LoadPatternRules()
	if err != nil || len(rules) != 1 || rules[0].Label != "边缘设备" || !strings.Contains(rules[0].Pattern, "{4,6}") {
		t.Fatalf("rule update lost settings: %+v %v", rules, err)
	}
}

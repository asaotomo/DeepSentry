package operatorcli

import (
	"strings"
	"testing"

	"ai-edr/internal/modelservice"
)

func TestNaturalPrimarySettingsRejectImplicitAndInvalidParameters(t *testing.T) {
	const selection = "以后换成 org/model.2 。"
	if d, err := DecodeSettingsDecision(`{"action":"set_model","model_id":"org/model.2"}`, selection); err != nil || d.ModelID != "org/model.2" {
		t.Fatalf("could not select the explicit model: %v", err)
	}
	if d, err := DecodeSettingsDecision(`{"action":"set_context","context_tokens":0}`, "让服务端决定上下文大小"); err != nil || d.Context == nil || *d.Context != 0 {
		t.Fatalf("automatic context must be an explicit value: %v", err)
	}
	if d, err := DecodeSettingsDecision(`{"action":"set_output_budget","output_tokens":4096}`, "以后答案最多四千零九十六个 token"); err != nil || d.Output == nil || *d.Output != 4096 || d.Context != nil {
		t.Fatalf("output budget was not decoded independently of the context window: %v", err)
	}
	for _, invalid := range []string{
		`{"action":"set_model","model_id":"org/model"}`,
		`{"action":"set_model","model_id":"org/model.2","api_url":"https://other.example"}`,
		`{"action":"set_context","context_tokens":-1}`,
		`{"action":"set_context"}`,
		`{"action":"set_output_budget","output_tokens":400}`,
		`{"action":"set_output_budget","context_tokens":4096,"output_tokens":4096}`,
		`{"action":"set_output_budget"}`,
		`{"action":"model_status","vision":"enabled"}`,
	} {
		if _, err := DecodeSettingsDecision(invalid, selection); err == nil {
			t.Errorf("accepted an invalid model setting %s", invalid)
		}
	}
}

func TestBalanceIntervalRequiresAValueInRange(t *testing.T) {
	decision, err := DecodeSettingsDecision(`{"action":"set_balance_interval","balance_interval_seconds":90}`, "每一分半刷新一次余额")
	if err != nil || decision.BalanceInterval == nil || *decision.BalanceInterval != 90 {
		t.Fatalf("could not decode the balance interval: %v", err)
	}
	for _, payload := range []string{
		`{"action":"set_balance_interval"}`,
		`{"action":"set_balance_interval","balance_interval_seconds":29}`,
		`{"action":"set_balance_interval","balance_interval_seconds":3601}`,
		`{"action":"balance_status","balance_interval_seconds":90}`,
	} {
		if _, err := DecodeSettingsDecision(payload, "余额设置"); err == nil {
			t.Errorf("accepted an invalid balance setting %s", payload)
		}
	}
}

func TestNaturalModelTimeoutRequiresAValidDuration(t *testing.T) {
	decision, err := DecodeSettingsDecision(`{"action":"set_llm_timeout","llm_timeout_seconds":180}`, "以后等主模型三分钟")
	if err != nil || decision.LLMTimeout == nil || *decision.LLMTimeout != 180 {
		t.Fatalf("could not decode the model timeout: %v", err)
	}
	for _, payload := range []string{
		`{"action":"set_llm_timeout"}`,
		`{"action":"set_llm_timeout","llm_timeout_seconds":-1}`,
		`{"action":"set_llm_timeout","llm_timeout_seconds":10000000000}`,
		`{"action":"set_llm_timeout","llm_timeout_seconds":180,"thinking":"max"}`,
		`{"action":"llm_timeout_status","llm_timeout_seconds":1}`,
	} {
		if _, err := DecodeSettingsDecision(payload, "模型等待时间"); err == nil {
			t.Errorf("accepted an invalid model timeout response %s", payload)
		}
	}
}

func TestModelDecisionCanRememberAnAliasAcrossRequests(t *testing.T) {
	useTemporaryPrivacyHome(t)
	const source, alias = "192.168.1.200", "111.111.22.33"
	utterance := "以后提到“" + source + "”，就给它用“" + alias + "”这个称呼。"
	raw := `{"action":"remember_alias","source":"` + source + `","alias":"` + alias + `"}`
	decision, err := DecodeSettingsDecision(raw, utterance)
	if err != nil {
		t.Fatal(err)
	}
	if _, handled, err := ApplyPrivacySetting(decision); err != nil || !handled {
		t.Fatalf("handled = %v, error = %v", handled, err)
	}
	if status := PrivacyStatus(); !strings.Contains(status, "已关闭 · 1 条规则") || strings.Contains(status, source) {
		t.Fatalf("status = %q", status)
	}
	if err := modelservice.SavePrivacyPreference(true); err != nil {
		t.Fatal(err)
	}
	rules, err := modelservice.LoadPrivacyRules()
	if err != nil {
		t.Fatal(err)
	}
	r, err := modelservice.NewRedactor(nil, rules...)
	if err != nil {
		t.Fatal(err)
	}
	masked, err := r.Mask(`{"host":"` + source + `"}`)
	if err != nil || masked != `{"host":"`+alias+`"}` {
		t.Fatalf("exact replacement = %q, error = %v", masked, err)
	}
	answer, err := r.Restore("设备是 " + alias + "，相邻地址是 " + alias + "9。")
	if err != nil || !strings.Contains(answer, source+"，") || !strings.Contains(answer, alias+"9。") {
		t.Fatalf("restoration = %q, error = %v", answer, err)
	}
	if _, handled, err := ApplyPrivacySetting(SettingsDecision{Action: "forget_alias", Source: source}); err != nil || !handled {
		t.Fatalf("handled = %v, error = %v", handled, err)
	}
	if rules, err := modelservice.LoadPrivacyRules(); err != nil || len(rules) != 0 {
		t.Fatalf("rule was not removed: count = %d, error = %v", len(rules), err)
	}
}

func TestAliasCanBeManagedByItsDisplayedValue(t *testing.T) {
	useTemporaryPrivacyHome(t)
	original := modelservice.AliasRule{Source: "192.0.2.42", Alias: "198.51.100.31"}
	other := modelservice.AliasRule{Source: "192.0.2.44", Alias: "198.51.100.68"}
	for _, rule := range []modelservice.AliasRule{original, other} {
		if _, err := modelservice.SaveAliasRule(rule, false); err != nil {
			t.Fatal(err)
		}
	}
	text := "把固定替代值 198.51.100.31 改成 198.51.100.39。"
	const update = `{"action":"set_alias_value","alias":"198.51.100.31","replacement":"198.51.100.39"}`
	for _, invalid := range []string{
		strings.Replace(update, "198.51.100.39", "198.51.100.80", 1),
		strings.Replace(update, `"replacement":`, `"source":"192.0.2.42","replacement":`, 1),
		`{"action":"forget_alias_value","alias":"198.51.100.31","replacement":"198.51.100.39"}`,
	} {
		if _, err := DecodeSettingsDecision(invalid, text); err == nil {
			t.Fatal("accepted invalid alias changes")
		}
	}
	if _, err := DecodeSettingsDecision(update, "把固定替代值 198.51.100.319 改成 198.51.100.39。"); err == nil {
		t.Fatal("accepted a rule selected by a partial address")
	}
	decision, err := DecodeSettingsDecision(update, text)
	if err != nil || !decision.ChangesPrivacyRule() || decision.Source != "" {
		t.Fatalf("alias change = %+v, error = %v", decision, err)
	}
	if status, handled, err := ApplyPrivacySetting(decision); err != nil || !handled || strings.Contains(status, original.Source) {
		t.Fatalf("alias change result = %q, handled = %t, error = %v", status, handled, err)
	}
	if _, err := modelservice.ChangeAliasByValue(decision.Replacement, other.Alias, false); err == nil {
		t.Fatal("expected a conflicting alias error")
	}
	rules, err := modelservice.LoadPrivacyRules()
	if err != nil || len(rules) != 2 || rules[0] != (modelservice.AliasRule{Source: original.Source, Alias: decision.Replacement}) || rules[1] != other {
		t.Fatal("alias update changed the source or failed to preserve existing rules")
	}
	r, err := modelservice.NewRedactor(nil, rules...)
	if err != nil {
		t.Fatal(err)
	}
	masked, maskErr := r.Mask("host=" + original.Source)
	restored, restoreErr := r.Restore(masked)
	if maskErr != nil || restoreErr != nil || masked != "host="+decision.Replacement || restored != "host="+original.Source {
		t.Fatal("updated alias failed the local round trip")
	}
	remove, err := DecodeSettingsDecision(`{"action":"forget_alias_value","alias":"198.51.100.39"}`, "删掉替代值设为 198.51.100.39 的那条固定规则。")
	if err != nil {
		t.Fatal(err)
	}
	if _, handled, err := ApplyPrivacySetting(remove); err != nil || !handled {
		t.Fatalf("alias removal handled = %t, error = %v", handled, err)
	}
	if remaining, err := modelservice.LoadPrivacyRules(); err != nil || len(remaining) != 1 || remaining[0] != other {
		t.Fatal("removing the selected alias affected other rules")
	}
}

func TestModelDecisionRejectsInventedValuesAndOtherSettings(t *testing.T) {
	for _, payload := range []string{
		`{"action":"remember_alias","source":"not-in-input","alias":"alias"}`,
		`{"action":"set_theme","theme":"some shell command"}`,
		`{"action":"set_any_config","key":"disabled_tools","value":[]}`,
		`{"action":"privacy_on","command":"other"}`,
		`{"action":"console_open_saved","port":"/dev/cu.generated","command":"example"}`,
		`{"action":"privacy_on","thinking":"off"}`,
		`{"action":"deepseek_tools_on","api_key":"fixture-key"}`,
		`{"action":"thinking_status","thinking":"off"}`,
		`{"action":"set_thinking","thinking":"balanced"}`,
		`{"action":"set_thinking"}`,
		`{"action":"privacy_on"}{"action":"privacy_off"}`,
	} {
		if _, err := DecodeSettingsDecision(payload, "把测试原文替换成 alias"); err == nil {
			t.Fatalf("invalid decision was accepted: %s", payload)
		}
	}
}

func TestModelDecisionSeparatesThinkingQueryAndChange(t *testing.T) {
	status, err := DecodeSettingsDecision(`{"action":"thinking_status"}`, "当前主模型会先推理吗？")
	if err != nil || status.Action != "thinking_status" || status.Thinking != "" {
		t.Fatalf("could not decode a query: %+v, %v", status, err)
	}
	change, err := DecodeSettingsDecision(`{"action":"set_thinking","thinking":"off"}`, "以后直接给我最终答复，跳过推理阶段")
	if err != nil || change.Action != "set_thinking" || change.Thinking != "off" {
		t.Fatalf("could not decode a semantic change: %+v, %v", change, err)
	}
}

func TestModelDecisionRemembersPatternWithoutPersistingExample(t *testing.T) {
	useTemporaryPrivacyHome(t)
	utterance := "请记住并遮蔽工单号，例如 OPS-3476。"
	reply := `{"action":"remember_pattern","pattern_rule":{"name":"工单号","pattern":"\\bOPS-[0-9]{4}\\b","sample":"OPS-3476","scope":"OPS- 加四位数字","samples":["OPS-3476","OPS-1234"],"non_matches":["OPS-12345","普通文本"]}}`
	decision, err := DecodeSettingsDecision(reply, utterance)
	if err != nil {
		t.Fatal(err)
	}
	if _, handled, err := ApplyPrivacySetting(decision); err != nil || !handled {
		t.Fatalf("handled = %v, error = %v", handled, err)
	}
	stored, err := modelservice.LoadPatternRules()
	if err != nil || len(stored) != 1 || strings.Contains(stored[0].Pattern, "3476") {
		t.Fatalf("pattern did not persist as a format rule: %v", err)
	}
	r, err := modelRedactor("")
	if err != nil {
		t.Fatal(err)
	}
	const source = "工单 OPS-8473 已处理，交接说明保留。"
	masked, err := r.Mask(source)
	if err != nil || strings.Contains(masked, "OPS-8473") || !strings.Contains(masked, "交接说明保留") {
		t.Fatalf("new instance of the format leaked or surrounding text changed: %q, %v", masked, err)
	}
	if restored, err := r.Restore(masked); err != nil || restored != source {
		t.Fatalf("restore failed: %q, %v", restored, err)
	}
	forget, err := DecodeSettingsDecision(`{"action":"forget_pattern","pattern_rule":{"name":"工单号"}}`, "请删除工单号的格式脱敏规则。")
	if err != nil {
		t.Fatal(err)
	}
	if _, handled, err := ApplyPrivacySetting(forget); err != nil || !handled || !strings.Contains(PrivacyStatus(), "0 条规则") {
		t.Fatalf("did not delete the named rule: %v", err)
	}
}

func TestPatternRuleMustCoverAnExampleFromTheUser(t *testing.T) {
	const utterance = "请记住工单号格式，例如 OPS-3476。"
	for _, payload := range []string{
		`{"action":"remember_pattern","pattern_rule":{"name":"工单号","pattern":"\\bOPS-3476\\b","sample":"OPS-3476"}}`,
		`{"action":"remember_pattern","pattern_rule":{"name":"工单号","pattern":"[0-9]+","sample":"OPS-3476"}}`,
		`{"action":"remember_pattern","pattern_rule":{"name":"工单号","pattern":"(OPS-)([0-9]+)","sample":"OPS-3476"}}`,
		`{"action":"remember_pattern","pattern_rule":{"name":"工单号","pattern":".*","sample":"OPS-3476"}}`,
		`{"action":"forget_pattern","pattern_rule":{"name":"工单号","pattern":"OPS-[0-9]+"}}`,
	} {
		if _, err := DecodeSettingsDecision(payload, utterance); err == nil {
			t.Errorf("unexpected format rule accepted: %s", payload)
		}
	}
}

func TestSettingsCanRememberAnExplicitFormatLabel(t *testing.T) {
	useTemporaryPrivacyHome(t)
	const request = "把工单号隐藏起来，例如 OPS-3476，用「服务记录」作为标签。"
	const response = `{"action":"remember_pattern","pattern_rule":{"name":"工单号","pattern":"\\bOPS-[0-9]{4}\\b","sample":"OPS-3476","scope":"OPS- 加四位数字","samples":["OPS-3476","OPS-1234"],"non_matches":["OPS-12345","普通文本"],"label":"服务记录"}}`
	decision, err := DecodeSettingsDecision(response, request)
	if err != nil {
		t.Fatal(err)
	}
	if _, handled, err := ApplyPrivacySetting(decision); !handled || err != nil {
		t.Fatalf("format rule was not saved: %v", err)
	}
	saved, err := modelservice.LoadPatternRules()
	if err != nil || len(saved) != 1 || saved[0].Label != "服务记录" || strings.Contains(saved[0].Pattern, "3476") {
		t.Fatalf("format label was not stored independently of the example: %v", err)
	}
	if _, err := DecodeSettingsDecision(strings.Replace(response, "服务记录", "未指定标签", 1), request); err == nil {
		t.Fatal("an invented format label was accepted")
	}
	if _, err := DecodeSettingsDecision(strings.Replace(response, "服务记录", "OPS-3476", 1), request); err == nil {
		t.Fatal("a label equal to the sensitive example was accepted")
	}
}

func TestSettingsListsRulesAndRenamesOnlyTheLabel(t *testing.T) {
	useTemporaryPrivacyHome(t)
	const expression = `\bXYZ-[0-9]{4}\b`
	if _, err := modelservice.SavePatternRule(modelservice.StoredPatternRule{Name: "工单", Pattern: expression, Label: "旧标签"}, false); err != nil {
		t.Fatal(err)
	}
	if _, err := modelservice.SaveAliasRule(modelservice.AliasRule{Source: "ORIGINAL-FIXTURE", Alias: "替代服务器"}, false); err != nil {
		t.Fatal(err)
	}
	const input = "只把已有工单规则的标签换成「新标签」。"
	const result = `{"action":"set_pattern_label","pattern_rule":{"name":"工单","label":"新标签"}}`
	relabel, err := DecodeSettingsDecision(result, input)
	if err != nil {
		t.Fatal(err)
	}
	if _, handled, err := ApplyPrivacySetting(relabel); !handled || err != nil {
		t.Fatalf("could not relabel rule: %v", err)
	}
	listDecision, err := DecodeSettingsDecision(`{"action":"privacy_rules_list"}`, "有哪些自定义脱敏规则？")
	if err != nil {
		t.Fatal(err)
	}
	list, handled, err := ApplyPrivacySetting(listDecision)
	if !handled || err != nil || !strings.Contains(list, `格式规则 · 工单 · 替代标签 "新标签"`) || !strings.Contains(list, "替代服务器") || strings.Contains(list, "ORIGINAL-FIXTURE") || strings.Contains(list, "XYZ-") {
		t.Fatalf("unexpected local rule list: %q, %v", list, err)
	}
	loaded, err := modelservice.LoadPatternRules()
	if err != nil || len(loaded) != 1 || loaded[0].Pattern != expression || loaded[0].Label != "新标签" {
		t.Fatal("changing the label also changed the existing rule")
	}
	if _, err := DecodeSettingsDecision(strings.Replace(result, "新标签", "未指定标签", 1), input); err == nil {
		t.Fatal("accepted a label absent from the instruction")
	}
	if _, err := DecodeSettingsDecision(strings.Replace(result, `"label":`, `"pattern":".*","label":`, 1), input); err == nil {
		t.Fatal("accepted a pattern change in a label-only request")
	}
	clear, err := DecodeSettingsDecision(`{"action":"clear_pattern_label","pattern_rule":{"name":"工单"}}`, "保留工单规则，恢复自动占位符。")
	if err != nil {
		t.Fatal(err)
	}
	if _, handled, err := ApplyPrivacySetting(clear); !handled || err != nil {
		t.Fatalf("could not clear label: %v", err)
	}
	loaded, err = modelservice.LoadPatternRules()
	if err != nil || len(loaded) != 1 || loaded[0].Pattern != expression || loaded[0].Label != "" {
		t.Fatal("restoring automatic placeholders did not preserve the rule")
	}
}

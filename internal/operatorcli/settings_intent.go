package operatorcli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"unicode"

	"ai-edr/internal/config"
	"ai-edr/internal/modelservice"
	"ai-edr/internal/serialconsole"
	"ai-edr/internal/settingsprotocol"
)

const SettingsIntentPrompt = settingsprotocol.SettingsIntentPrompt
const SettingsIntentSchema = settingsprotocol.SettingsIntentSchema

type SettingsDecision struct {
	Action          string               `json:"action"`
	Question        string               `json:"question,omitempty"`
	Changes         map[string]any       `json:"changes,omitempty"`
	Paths           []string             `json:"paths,omitempty"`
	Activate        *bool                `json:"activate,omitempty"`
	Source          string               `json:"source,omitempty"`
	Alias           string               `json:"alias,omitempty"`
	Replacement     string               `json:"replacement,omitempty"`
	Theme           string               `json:"theme,omitempty"`
	BalanceInterval *int                 `json:"balance_interval_seconds,omitempty"`
	Thinking        string               `json:"thinking,omitempty"`
	LLMTimeout      *int                 `json:"llm_timeout_seconds,omitempty"`
	ConsoleBaud     *int                 `json:"console_baud,omitempty"`
	ModelID         string               `json:"model_id,omitempty"`
	Context         *int                 `json:"context_tokens,omitempty"`
	Output          *int                 `json:"output_tokens,omitempty"`
	Vision          string               `json:"vision,omitempty"`
	RuleID          string               `json:"rule_id,omitempty"`
	Category        string               `json:"category,omitempty"`
	Label           string               `json:"label,omitempty"`
	PatternRule     *settingsPatternRule `json:"pattern_rule,omitempty"`
}

func (d SettingsDecision) ChangesPrivacyRule() bool {
	switch d.Action {
	case "remember_alias", "forget_alias", "set_alias_value", "forget_alias_value", "remember_pattern", "forget_pattern", "set_pattern_label", "clear_pattern_label":
		return true
	default:
		return false
	}
}

func (d SettingsDecision) ReloadsConnection() bool {
	if d.ReadOnlyConfig() {
		return false
	}
	if d.Activate != nil && !*d.Activate {
		return false
	}
	if d.Action == "set_console_baud" || d.Action == "console_open_saved" {
		return true
	}
	for key := range d.Changes {
		if config.IsConnectionSetting(key) {
			return true
		}
	}
	return false
}

func (d SettingsDecision) ReadOnlyConfig() bool {
	return d.Action == "config_get" || d.Action == "config_preview" || d.Action == "preview_model"
}

// Only the explicit flag takes the local path. Never infer a value or a
// writable field from keywords in a request.
func LocalSettingsQuery(text string) (SettingsDecision, bool) {
	parts := strings.FieldsFunc(text, func(r rune) bool {
		return unicode.IsSpace(r) || r == ',' || r == '，'
	})
	if len(parts) == 0 || parts[0] != "--get" {
		return SettingsDecision{}, false
	}
	return SettingsDecision{Action: "config_get", Paths: parts[1:]}, true
}

// A request for a preview may only narrow the model's authority. Apply this
// after schema validation, including to retries and agent-provided decisions.
func limitSettingsWrite(d SettingsDecision, utterance string) SettingsDecision {
	text := strings.ToLower(strings.TrimSpace(utterance))
	preview := strings.HasPrefix(text, "--preview") || strings.HasPrefix(text, "preview ")
	for _, phrase := range []string{"只读查询", "只看不改", "只查不改", "预览", "先别保存", "先别落盘", "不要保存", "不要落盘", "不要写入", "不要修改配置", "不要修改设置", "dry run", "dry-run", "do not save", "don't save"} {
		if strings.Contains(text, phrase) {
			preview = true
			break
		}
	}
	if !preview {
		return d
	}
	switch d.Action {
	case "config_get", "config_preview", "privacy_rules_list", "clarify", "unsupported":
		return d
	case "config_patch":
		return SettingsDecision{Action: "config_preview", Changes: d.Changes}
	case "set_model":
		return SettingsDecision{Action: "preview_model", ModelID: d.ModelID}
	case "set_llm_timeout":
		return SettingsDecision{Action: "config_preview", Changes: map[string]any{"llm_timeout_sec": *d.LLMTimeout}}
	case "set_theme":
		return SettingsDecision{Action: "config_preview", Changes: map[string]any{"terminal_theme": d.Theme}}
	default:
		if strings.HasSuffix(d.Action, "_status") {
			return d
		}
		return SettingsDecision{Action: "unsupported"}
	}
}

type settingsPatternRule struct {
	Name       string   `json:"name"`
	Pattern    string   `json:"pattern,omitempty"`
	Sample     string   `json:"sample,omitempty"`
	Label      string   `json:"label,omitempty"`
	Scope      string   `json:"scope,omitempty"`
	Samples    []string `json:"samples,omitempty"`
	NonMatches []string `json:"non_matches,omitempty"`
	Notes      string   `json:"notes,omitempty"`
}

func DecodeSettingsDecision(raw, utterance string) (SettingsDecision, error) {
	invalid := errors.New("模型未返回可识别的设置决定，本次没有写入设置")
	if len(raw) > 64*1024 {
		return SettingsDecision{}, invalid
	}
	raw = strings.TrimSpace(raw)
	if body, ok := strings.CutPrefix(raw, "```json\n"); ok {
		if body, ok := strings.CutSuffix(body, "\n```"); ok {
			raw = body
		}
	}
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.UseNumber()
	decoder.DisallowUnknownFields()
	var result SettingsDecision
	decodeErr := decoder.Decode(&result)
	if result.Action == "set_model" {
		invalid = errInvalidModelSelection
	}
	if decodeErr != nil {
		return SettingsDecision{}, invalid
	}
	if err := decoder.Decode(new(json.RawMessage)); err != io.EOF {
		return SettingsDecision{}, invalid
	}
	if result.PatternRule != nil {
		switch result.Action {
		case "remember_pattern", "forget_pattern", "set_pattern_label", "clear_pattern_label", "set_builtin_pattern":
		default:
			return SettingsDecision{}, invalid
		}
	}
	if result.Question != "" && (result.Action != "clarify" || len(result.Question) > 1024) {
		return SettingsDecision{}, invalid
	}
	if result.Changes != nil && result.Action != "config_patch" && result.Action != "config_preview" {
		return SettingsDecision{}, invalid
	}
	if result.Paths != nil && result.Action != "config_get" {
		return SettingsDecision{}, invalid
	}
	if result.Label != "" && result.Action != "set_builtin_label" {
		return SettingsDecision{}, invalid
	}
	if result.RuleID != "" {
		switch result.Action {
		case "enable_builtin_rule", "disable_builtin_rule", "delete_builtin_rule", "set_builtin_label", "set_builtin_pattern":
		default:
			return SettingsDecision{}, invalid
		}
	}
	if result.Category != "" && result.Action != "enable_builtin_category" && result.Action != "disable_builtin_category" {
		return SettingsDecision{}, invalid
	}
	if result.Thinking != "" && result.Action != "set_thinking" {
		return SettingsDecision{}, invalid
	}
	if result.Replacement != "" && result.Action != "set_alias_value" {
		return SettingsDecision{}, invalid
	}
	if (result.LLMTimeout != nil && result.Action != "set_llm_timeout") ||
		(result.ConsoleBaud != nil && result.Action != "set_console_baud") {
		return SettingsDecision{}, invalid
	}
	if result.BalanceInterval != nil && result.Action != "set_balance_interval" {
		return SettingsDecision{}, invalid
	}
	if (result.ModelID != "" && result.Action != "set_model") ||
		(result.Context != nil && result.Action != "set_context") ||
		(result.Output != nil && result.Action != "set_output_budget") ||
		(result.Vision != "" && result.Action != "set_vision") {
		return SettingsDecision{}, invalid
	}
	switch result.Action {
	case "config_get":
		if len(result.Paths) == 0 || len(result.Paths) > 32 || result.Activate != nil || result.Source != "" || result.Alias != "" || result.Theme != "" {
			return SettingsDecision{}, invalid
		}
	case "config_patch", "config_preview":
		if len(result.Changes) == 0 || len(result.Changes) > 64 || result.Source != "" || result.Alias != "" || result.Theme != "" || (result.Action == "config_preview" && result.Activate != nil && *result.Activate) {
			return SettingsDecision{}, invalid
		}
	case "privacy_on", "privacy_off", "privacy_status", "privacy_rules_list", "install_common_rules", "theme_status", "balance_status", "balance_on", "balance_off", "deepseek_tools_on", "deepseek_tools_off", "deepseek_tools_status", "thinking_status", "llm_timeout_status", "model_status", "refresh_model_catalog", "mcp_status", "console_status", "console_profile_status", "console_open_saved", "clarify", "unsupported":
		if result.Source != "" || result.Alias != "" || result.Theme != "" {
			return SettingsDecision{}, invalid
		}
	case "remember_alias", "forget_alias":
		if strings.TrimSpace(result.Source) == "" || !strings.Contains(utterance, result.Source) || result.Theme != "" {
			return SettingsDecision{}, invalid
		}
		if result.Action == "remember_alias" {
			if result.Alias == "" || !strings.Contains(utterance, result.Alias) {
				return SettingsDecision{}, invalid
			}
			if err := modelservice.ValidateAliasRules([]modelservice.AliasRule{{Source: result.Source, Alias: result.Alias}}); err != nil {
				return SettingsDecision{}, err
			}
		} else if result.Alias != "" {
			return SettingsDecision{}, invalid
		}
	case "set_alias_value", "forget_alias_value":
		if result.Source != "" || result.Theme != "" || !modelservice.ContainsAliasValue(utterance, result.Alias) {
			return SettingsDecision{}, invalid
		}
		if result.Action == "set_alias_value" && !modelservice.ContainsAliasValue(utterance, result.Replacement) {
			return SettingsDecision{}, invalid
		}
	case "remember_pattern", "forget_pattern", "set_pattern_label", "clear_pattern_label":
		rule := result.PatternRule
		if rule == nil || result.Source != "" || result.Alias != "" || result.Theme != "" || !modelservice.ValidPatternRuleName(rule.Name) {
			return SettingsDecision{}, invalid
		}
		switch result.Action {
		case "forget_pattern", "clear_pattern_label":
			if rule.Pattern != "" || rule.Sample != "" || rule.Label != "" {
				return SettingsDecision{}, invalid
			}
		case "set_pattern_label":
			if rule.Pattern != "" || rule.Sample != "" || rule.Label == "" || !strings.Contains(utterance, rule.Label) {
				return SettingsDecision{}, invalid
			}
		case "remember_pattern":
			if _, err := modelservice.CompilePrivacyPattern(rule.Pattern); err != nil {
				return SettingsDecision{}, fmt.Errorf("模型正则未通过 Go/RE2 校验：%w；如需边界，边界分组用 (?:...)，最多一个捕获组且必须只捕获敏感值本身", err)
			}
			if !validPatternExample(*rule, utterance) {
				return SettingsDecision{}, errors.New("格式规则的 sample 必须是纯敏感值并完整命中，不能把 sample 原文写入正则；若有唯一捕获组，它必须捕获整个 sample 而非边界")
			}
			if rule.Label != "" {
				if !strings.Contains(utterance, rule.Label) {
					return SettingsDecision{}, invalid
				}
				if _, err := modelservice.CompilePrivacyPatternRule(modelservice.PrivacyPatternRule{Pattern: rule.Pattern, Label: rule.Label}); err != nil {
					return SettingsDecision{}, err
				}
			}
		}
	case "enable_builtin_rule", "disable_builtin_rule", "delete_builtin_rule", "set_builtin_label", "set_builtin_pattern", "enable_builtin_category", "disable_builtin_category":
		if err := validateBuiltinPrivacyDecision(result, utterance); err != nil {
			return SettingsDecision{}, err
		}
	case "set_theme":
		if result.Source != "" || result.Alias != "" || (result.Theme != "auto" && result.Theme != "dark" && result.Theme != "light") {
			return SettingsDecision{}, invalid
		}
	case "set_balance_interval":
		if result.Source != "" || result.Alias != "" || result.Theme != "" || result.BalanceInterval == nil {
			return SettingsDecision{}, invalid
		}
		if n := *result.BalanceInterval; n != 0 && (n < 30 || n > 3600) {
			return SettingsDecision{}, errors.New("余额后台刷新间隔须为 30–3600 秒，或者恢复为默认值")
		}
	case "set_thinking":
		if result.Source != "" || result.Alias != "" || result.Theme != "" {
			return SettingsDecision{}, invalid
		}
		switch result.Thinking {
		case "auto", "on", "off", "low", "high", "max":
		default:
			return SettingsDecision{}, invalid
		}
	case "set_llm_timeout":
		if result.Source != "" || result.Alias != "" || result.Theme != "" || result.LLMTimeout == nil {
			return SettingsDecision{}, invalid
		}
		if n := *result.LLMTimeout; n < 0 || int64(n) > config.MaxLLMTimeoutSeconds {
			return SettingsDecision{}, errors.New("模型请求超时须为正整数秒，恢复默认时用 0")
		}
	case "set_console_baud":
		if result.Source != "" || result.Alias != "" || result.Theme != "" || result.ConsoleBaud == nil {
			return SettingsDecision{}, invalid
		}
		if err := serialconsole.ValidateSettings("", *result.ConsoleBaud); err != nil {
			return SettingsDecision{}, err
		}
	case "set_model", "set_context", "set_output_budget", "set_vision":
		if result.Source != "" || result.Alias != "" || result.Theme != "" {
			return SettingsDecision{}, invalid
		}
		switch result.Action {
		case "set_model":
			id, ok := requestedModelID(utterance, result.ModelID)
			if !ok {
				return SettingsDecision{}, invalid
			}
			result.ModelID = id
		case "set_context":
			if result.Context == nil || (*result.Context != 0 && (*result.Context < 4096 || *result.Context > 4_194_304)) {
				return SettingsDecision{}, invalid
			}
		case "set_output_budget":
			if result.Output == nil || (*result.Output != 0 && (*result.Output < 512 || *result.Output > 1_048_576)) {
				return SettingsDecision{}, invalid
			}
		case "set_vision":
			if result.Vision != "auto" && result.Vision != "enabled" && result.Vision != "disabled" {
				return SettingsDecision{}, invalid
			}
		}
	default:
		return SettingsDecision{}, invalid
	}
	return limitSettingsWrite(result, utterance), nil
}

func PrivacyStatus() string {
	pref, err := modelservice.LoadPrivacyPreference()
	if err != nil {
		return "智能脱敏 · 设置读取失败"
	}
	state := "已关闭"
	if pref.Enabled {
		state = "已开启"
	}
	patterns, rules, err := modelservice.LoadActiveRedactionRules()
	if err != nil {
		return "智能脱敏 · " + state + " · 规则读取失败"
	}
	engine := "正则映射"
	if modelservice.CurrentPrivacyRuntimeConfig().Engine == "local_ai" {
		engine = "本地 AI + 正则"
	}
	return fmt.Sprintf("智能脱敏 · %s · %d 条规则 · %s", state, len(rules)+len(patterns), engine)
}

func ApplyPrivacySetting(decision SettingsDecision) (string, bool, error) {
	if text, handled, err := applyBuiltinPrivacyAction(decision); handled {
		return text, true, err
	}
	switch decision.Action {
	case "privacy_on", "privacy_off":
		on := decision.Action == "privacy_on"
		if err := modelservice.SavePrivacyPreference(on); err != nil {
			return "", true, err
		}
		text := "脱敏 · " + PrivacyStatus()
		if on {
			created, err := modelservice.EnsureBuiltinPrivacyFile()
			if err != nil {
				return "", true, err
			}
			if created {
				path, err := modelservice.BuiltinPrivacyFilePath()
				if err != nil {
					return "", true, err
				}
				text += "\n已生成本机脱敏规则文件。可直接修改、删除，或按编号和分类开关。\n" + path
			}
		}
		return text, true, nil
	case "privacy_status":
		return "脱敏 · " + PrivacyStatus(), true, nil
	case "privacy_rules_list":
		text, err := savedPrivacyRuleList()
		return text, true, err
	case "remember_alias", "forget_alias":
		remove := decision.Action == "forget_alias"
		updated, err := modelservice.SaveAliasRule(modelservice.AliasRule{Source: decision.Source, Alias: decision.Alias}, remove)
		if err != nil {
			return "", true, err
		}
		if !updated {
			return "未找到这条本机脱敏规则。", true, nil
		}
		if remove {
			return "已删除这条本机脱敏规则。", true, nil
		}
		return "已记住这条规则。启用智能脱敏后会自动应用。", true, nil
	case "set_alias_value", "forget_alias_value":
		updated, err := modelservice.ChangeAliasByValue(decision.Alias, decision.Replacement, decision.Action == "forget_alias_value")
		if err != nil {
			return "", true, err
		}
		if !updated {
			return "未找到使用这个替代值的本机固定规则。", true, nil
		}
		if decision.Action == "forget_alias_value" {
			return "已删除这条本机脱敏规则。", true, nil
		}
		return "已更新本机固定替代值。", true, nil
	case "remember_pattern", "forget_pattern":
		rule := decision.PatternRule
		if rule == nil {
			return "", true, errors.New("缺少格式规则")
		}
		remove := decision.Action == "forget_pattern"
		if !remove {
			if err := validateGeneratedPatternTests(*rule); err != nil {
				return "", true, err
			}
		}
		updated, err := modelservice.SavePatternRule(modelservice.StoredPatternRule{Name: rule.Name, Pattern: rule.Pattern, Label: rule.Label}, remove)
		if err != nil {
			return "", true, err
		}
		if !updated {
			return "未找到这条本机格式规则。", true, nil
		}
		if remove {
			return "已删除格式规则 · " + rule.Name, true, nil
		}
		return formatGeneratedPatternResult(*rule), true, nil
	case "set_pattern_label", "clear_pattern_label":
		rule := decision.PatternRule
		if rule == nil {
			return "", true, errors.New("缺少格式规则名称")
		}
		updated, err := modelservice.SetPatternLabel(rule.Name, rule.Label)
		if err != nil {
			return "", true, err
		}
		if !updated {
			return "找不到格式规则 · " + rule.Name, true, nil
		}
		if rule.Label == "" {
			return "已恢复自动占位符 · " + rule.Name, true, nil
		}
		return "已更新格式标签 · " + rule.Name, true, nil
	case "clarify":
		if strings.TrimSpace(decision.Question) != "" {
			return decision.Question + "\n本次未写入设置。", true, nil
		}
		return "请描述一项想查或想改的设置。切换主模型时，请写出完整型号，例如 /settings 把主模型换成 deepseek-flash。", true, nil
	default:
		return "", false, nil
	}
}

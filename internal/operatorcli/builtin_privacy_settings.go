package operatorcli

import (
	"fmt"
	"strings"

	"ai-edr/internal/modelservice"
	"ai-edr/internal/settingsprotocol"
)

func BuiltinPrivacyActionsPrompt() string { return settingsprotocol.BuiltinPrivacyActionsPrompt() }

func validateBuiltinPrivacyDecision(result SettingsDecision, utterance string) error {
	invalid := fmt.Errorf("模型未返回可识别的设置决定，本次没有写入设置")
	if result.Source != "" || result.Alias != "" || result.Replacement != "" || result.Theme != "" {
		return invalid
	}
	switch result.Action {
	case "enable_builtin_category", "disable_builtin_category":
		if result.RuleID != "" || result.Label != "" || result.PatternRule != nil || !modelservice.KnownBuiltinCategory(result.Category) || !modelservice.BuiltinCategoryMentioned(utterance, result.Category) {
			return invalid
		}
		return nil
	case "enable_builtin_rule", "disable_builtin_rule", "delete_builtin_rule":
		ok, err := builtinRuleSelectable(utterance, result.RuleID)
		if err != nil || !ok || result.Category != "" || result.Label != "" || result.PatternRule != nil {
			if err != nil {
				return err
			}
			return invalid
		}
		return nil
	case "set_builtin_label":
		ok, err := builtinRuleSelectable(utterance, result.RuleID)
		if err != nil {
			return err
		}
		if !ok || result.Category != "" || result.PatternRule != nil || result.Label == "" || !strings.Contains(utterance, result.Label) {
			return invalid
		}
		_, pattern, _, found, err := modelservice.BuiltinRuleIdentity(result.RuleID)
		if err != nil {
			return err
		}
		if !found {
			return invalid
		}
		_, err = modelservice.CompilePrivacyPatternRule(modelservice.PrivacyPatternRule{Pattern: pattern, Label: result.Label})
		return err
	case "set_builtin_pattern":
		rule := result.PatternRule
		ok, err := builtinRuleSelectable(utterance, result.RuleID)
		if err != nil {
			return err
		}
		if !ok || result.Category != "" || result.Label != "" || rule == nil || rule.Label != "" || rule.Pattern == "" || !validPatternExample(*rule, utterance) {
			return invalid
		}
		name, _, _, found, err := modelservice.BuiltinRuleIdentity(result.RuleID)
		if err != nil {
			return err
		}
		if !found || (rule.Name != name && rule.Name != result.RuleID) {
			return invalid
		}
		_, err = modelservice.CompilePrivacyPattern(rule.Pattern)
		return err
	default:
		return invalid
	}
}

func builtinRuleSelectable(utterance, id string) (bool, error) {
	if id == "" || !modelservice.BuiltinRuleMentioned(utterance, id) {
		return false, nil
	}
	_, _, _, ok, err := modelservice.BuiltinRuleIdentity(id)
	return ok, err
}

func applyBuiltinPrivacyAction(decision SettingsDecision) (string, bool, error) {
	switch decision.Action {
	case "install_common_rules":
		added, enabled, path, err := modelservice.InstallCommonPrivacyRules()
		if err != nil {
			return "", true, err
		}
		text := fmt.Sprintf("已补上 %d 条内置脱敏规则，当前启用 %d 条。", added, enabled)
		if added == 0 {
			text = fmt.Sprintf("常用脱敏规则已在本机，当前启用 %d 条。", enabled)
		}
		return text + "\n可在规则文件里修改、删除或改 enabled，也可用自然语言按编号或分类开关。\n" + path + "\n" + builtinApplyNote(), true, nil
	case "enable_builtin_rule", "disable_builtin_rule":
		on := decision.Action == "enable_builtin_rule"
		name, found, err := modelservice.SetBuiltinRuleEnabled(decision.RuleID, on)
		if err != nil || !found {
			if err != nil {
				return "", true, err
			}
			return "规则文件里没有 " + decision.RuleID + "。可以说「补上常用脱敏规则」。", true, nil
		}
		verb := "已关闭"
		if on {
			verb = "已启用"
		}
		return verb + " · " + name + "（" + decision.RuleID + "）", true, nil
	case "enable_builtin_category", "disable_builtin_category":
		on := decision.Action == "enable_builtin_category"
		found, changed, err := modelservice.SetBuiltinCategoryEnabled(decision.Category, on)
		if err != nil {
			return "", true, err
		}
		title := modelservice.BuiltinCategoryTitle(decision.Category)
		if found == 0 {
			return "规则文件里没有" + title + "这一类。可以说「补上常用脱敏规则」。", true, nil
		}
		state := "关闭"
		if on {
			state = "启用"
		}
		if changed == 0 {
			return title + "这一类已经全部" + state + "。", true, nil
		}
		return fmt.Sprintf("已%s%s类规则，更新 %d 条。", state, title, changed), true, nil
	case "delete_builtin_rule":
		name, found, err := modelservice.DeleteBuiltinRule(decision.RuleID)
		if err != nil || !found {
			if err != nil {
				return "", true, err
			}
			return "规则文件里没有 " + decision.RuleID + "。", true, nil
		}
		return "已从规则文件删除 · " + name + "（" + decision.RuleID + "）", true, nil
	case "set_builtin_label":
		name, found, err := modelservice.SetBuiltinRuleLabel(decision.RuleID, decision.Label)
		if err != nil || !found {
			if err != nil {
				return "", true, err
			}
			return "规则文件里没有 " + decision.RuleID + "。", true, nil
		}
		return "已更新标签 · " + name + "（" + decision.RuleID + "）", true, nil
	case "set_builtin_pattern":
		name, found, err := modelservice.SetBuiltinRulePattern(decision.RuleID, decision.PatternRule.Pattern)
		if err != nil || !found {
			if err != nil {
				return "", true, err
			}
			return "规则文件里没有 " + decision.RuleID + "。", true, nil
		}
		return "已更新规则表达式 · " + name + "（" + decision.RuleID + "）", true, nil
	default:
		return "", false, nil
	}
}

func builtinApplyNote() string {
	pref, err := modelservice.LoadPrivacyPreference()
	if err == nil && pref.Enabled {
		return "智能脱敏已开启，发送前会按文件中的开关应用。"
	}
	return "启用智能脱敏后会按文件中的开关应用。"
}

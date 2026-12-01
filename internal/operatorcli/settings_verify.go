package operatorcli

import (
	"errors"
	"strings"

	"ai-edr/internal/config"
	"ai-edr/internal/modelservice"
)

// VerifySettingsExecution is shared by the TUI and Agent tool. Specialized
// decisions are compatibility operations, not natural-language intent filters.
func VerifySettingsExecution(decision SettingsDecision, result string) (string, error) {
	var paths []string
	switch decision.Action {
	case "config_patch": // The transaction already performed the full check.
		return result, nil
	case "set_theme":
		paths = []string{"terminal_theme"}
	case "set_llm_timeout":
		paths = []string{"llm_timeout_sec"}
	case "set_console_baud":
		paths = []string{"console_baud"}
	case "set_model":
		paths = []string{"primary.model_name"}
	case "set_context":
		paths = []string{"primary.context_window_tokens"}
	case "set_output_budget":
		paths = []string{"primary.reserved_output_tokens"}
	case "set_vision":
		paths = []string{"primary.vision_mode"}
	case "set_thinking":
		paths = []string{"thinking_mode", "reasoning_effort"}
	case "balance_on", "balance_off", "set_balance_interval":
		paths = []string{"primary.balance_query"}
	case "deepseek_tools_on", "deepseek_tools_off":
		paths = []string{"deepseek_tools.enabled"}
	case "privacy_on", "privacy_off":
		pref, err := modelservice.LoadPrivacyPreference()
		if err != nil {
			return "", err
		}
		if pref.Enabled != (decision.Action == "privacy_on") {
			return "", errors.New("脱敏偏好回读与目标不一致")
		}
		return result + "\n检查结果：已回读核对脱敏开关，后续请求采用此设置，无需重启。", nil
	case "remember_pattern":
		rules, err := modelservice.LoadPatternRules()
		if err != nil {
			return "", err
		}
		if decision.PatternRule != nil {
			for _, rule := range rules {
				if rule.Name == decision.PatternRule.Name && rule.Pattern == decision.PatternRule.Pattern {
					return result + "\n检查结果：规则已回读一致；智能脱敏开启时，后续请求自动读取，无需重启。", nil
				}
			}
		}
		return "", errors.New("格式规则保存后回读与目标不一致")
	default:
		return result, nil
	}
	verification, err := config.VerifyOperatorSettings(paths...)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(result) + verification, nil
}

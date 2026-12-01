package builtin

import (
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"ai-edr/internal/modelservice"
)

// PrivacyRedact applies the same local rules used before a model call.
// mask returns only the redacted text and a count. It never returns the original secrets.
func PrivacyRedact(action, text string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(action)) {
	case "", "mask":
		return privacyRedactText(text)
	case "status":
		return privacyRedactStatus()
	default:
		return "", errors.New("action 只能是 mask 或 status")
	}
}

func privacyRedactText(text string) (string, error) {
	if strings.TrimSpace(text) == "" || len(text) > modelservice.MaxTextBytes || !utf8.ValidString(text) {
		return "", errors.New("请提供最多 256 KiB 的非空 UTF-8 文本")
	}
	patterns, aliases, err := modelservice.LoadActiveRedactionRules()
	if err != nil {
		return "", err
	}
	redactor, err := modelservice.NewRedactorWithPatternRules(nil, patterns, aliases...)
	if err != nil {
		return "", err
	}
	masked, err := redactor.Mask(text)
	if err != nil {
		return "", err
	}
	summary := redactor.ShareSummary()
	if summary == "" {
		summary = "智能脱敏 · 这段文本没有识别到敏感信息。"
	}
	return summary + "\n\n" + masked, nil
}

func privacyRedactStatus() (string, error) {
	pref, err := modelservice.LoadPrivacyPreference()
	if err != nil {
		return "", err
	}
	patterns, aliases, err := modelservice.LoadActiveRedactionRules()
	if err != nil {
		return "", err
	}
	builtin, err := modelservice.LoadEnabledBuiltinPatterns()
	if err != nil {
		return "", err
	}
	custom := len(patterns) - len(builtin)
	if custom < 0 {
		custom = 0
	}
	state := "未开启"
	if pref.Enabled {
		state = "已开启"
	}
	path, err := modelservice.BuiltinPrivacyFilePath()
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("智能脱敏自动开关：%s。常用规则 %d 条，自定义规则 %d 条，固定替换 %d 条。规则文件：%s。发给模型前会自动脱敏；需要对一段文本单独脱敏时使用 action=mask。", state, len(builtin), custom, len(aliases), path), nil
}

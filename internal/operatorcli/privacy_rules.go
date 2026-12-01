package operatorcli

import (
	"fmt"
	"regexp"
	"strings"

	"ai-edr/internal/modelservice"
)

func validPatternExample(rule settingsPatternRule, utterance string) bool {
	sample := rule.Sample
	if sample == "" || len(sample) > 1024 || strings.TrimSpace(sample) != sample {
		return false
	}
	userGaveSample := strings.Contains(utterance, sample)
	// The model decides whether this is an edit and whether an example was
	// supplied. Validate the proposed expression, not Chinese command keywords.
	if strings.Contains(rule.Pattern, sample) || strings.Contains(rule.Pattern, regexp.QuoteMeta(sample)) {
		return false
	}
	pattern, err := modelservice.CompilePrivacyPattern(rule.Pattern)
	if err != nil {
		return false
	}
	match := pattern.FindStringSubmatchIndex(sample)
	if pattern.NumSubexp() == 1 && len(match) == 4 {
		match = match[2:]
	}
	if len(match) != 2 || match[0] != 0 || match[1] != len(sample) {
		return false
	}
	if userGaveSample {
		return true
	}
	if len(sample) < 4 || pattern.MatchString(rule.Name) {
		return false
	}
	for _, probe := range []string{"000000", "123456", "abcdef", "项目进度", "今天开会讨论项目进度和版本发布计划，请把结论写进纪要。"} {
		if probe != sample && pattern.MatchString(probe) {
			return false
		}
	}
	return true
}

func savedPrivacyRuleList() (string, error) {
	fixed, err := modelservice.LoadPrivacyRules()
	if err != nil {
		return "", err
	}
	patterns, err := modelservice.LoadPatternRules()
	if err != nil {
		return "", err
	}
	if len(fixed)+len(patterns) == 0 {
		builtin, err := modelservice.FormatBuiltinPrivacyRules()
		if err != nil {
			return "", err
		}
		return "本机还没有自定义脱敏规则。\n" + builtin, nil
	}
	var list strings.Builder
	fmt.Fprintf(&list, "本机自定义脱敏规则 · 固定替换 %d 条 · 格式规则 %d 条", len(fixed), len(patterns))
	for _, rule := range fixed {
		fmt.Fprintf(&list, "\n固定替换 · 替代值 %q", rule.Alias)
	}
	for _, rule := range patterns {
		if rule.Label == "" {
			fmt.Fprintf(&list, "\n格式规则 · %s · 自动占位符", rule.Name)
		} else {
			fmt.Fprintf(&list, "\n格式规则 · %s · 替代标签 %q", rule.Name, rule.Label)
		}
	}
	builtin, err := modelservice.FormatBuiltinPrivacyRules()
	if err != nil {
		return "", err
	}
	return list.String() + "\n" + builtin, nil
}

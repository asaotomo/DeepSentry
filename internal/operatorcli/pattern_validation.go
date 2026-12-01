package operatorcli

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"ai-edr/internal/modelservice"
)

func validateGeneratedPatternTests(rule settingsPatternRule) error {
	invalid := errors.New("模型生成的格式规则未通过本机验证，本次未保存。需要明确适用范围、至少两个不同正例和两个不同反例，且实际匹配结果全部正确")
	if strings.TrimSpace(rule.Scope) == "" || len(rule.Scope) > 1024 || len(rule.Notes) > 2048 || len(rule.Samples) < 2 || len(rule.Samples) > 12 || len(rule.NonMatches) < 2 || len(rule.NonMatches) > 12 {
		return invalid
	}
	pattern, err := modelservice.CompilePrivacyPattern(rule.Pattern)
	if err != nil {
		return invalid
	}
	seen := make(map[string]bool)
	hasSample := false
	for i, sample := range rule.Samples {
		if sample == "" || len(sample) > 1024 || seen[sample] {
			return invalid
		}
		seen[sample] = true
		hasSample = hasSample || sample == rule.Sample
		match := pattern.FindStringSubmatchIndex(sample)
		if pattern.NumSubexp() == 1 && len(match) == 4 {
			match = match[2:]
		}
		if len(match) != 2 || match[0] != 0 || match[1] != len(sample) {
			matched := 0
			if len(match) == 2 && match[0] >= 0 && match[1] >= match[0] {
				matched = utf8.RuneCountInString(sample[match[0]:match[1]])
			}
			return fmt.Errorf("正例 %d 未完整命中：应匹配 %d 个字符，实际匹配 %d 个字符；Go 正则按分支顺序取首个匹配，不自动选最长。请把有共同前缀的长分支置于短分支之前，并核对该正例对应的长度和捕获范围；不能重复错误表达式或删除失败用例。samples 每项仅放纯敏感值，本次未保存", i+1, utf8.RuneCountInString(sample), matched)
		}
		context := "前文：" + sample + "，后文"
		span := pattern.FindStringSubmatchIndex(context)
		if pattern.NumSubexp() == 1 && len(span) == 4 {
			span = span[2:]
		}
		start := len("前文：")
		if len(span) != 2 || span[0] != start || span[1] != start+len(sample) {
			return fmt.Errorf("正例 %d 放入普通上下文后未准确提取敏感值；不能吞掉边界标点，边界用非捕获组，唯一捕获组只框住敏感值", i+1)
		}
	}
	if !hasSample {
		return invalid
	}
	for i, sample := range rule.NonMatches {
		if sample == "" || len(sample) > 1024 || seen[sample] {
			return invalid
		}
		if pattern.MatchString(sample) {
			return fmt.Errorf("模型生成的规则误匹配反例 %d（包括部分命中），本次未保存", i+1)
		}
		seen[sample] = true
	}
	return nil
}

func formatGeneratedPatternResult(rule settingsPatternRule) string {
	var out strings.Builder
	fmt.Fprintf(&out, "已保存格式规则 · %s\n\n生成来源：当前主模型\n适用范围：%s\n本机验证：正例 %d/%d，反例 %d/%d 通过；前后文与标点保留验证通过。\n\n", rule.Name, rule.Scope, len(rule.Samples), len(rule.Samples), len(rule.NonMatches), len(rule.NonMatches))
	out.WriteString("| 示例 | 预期 | 本机结果 |\n|---|---|---|\n")
	cell := func(value string) string { return strings.ReplaceAll(strconv.Quote(value), "|", `\u007c`) }
	for _, sample := range rule.Samples {
		fmt.Fprintf(&out, "| %s | 完整命中 | 通过 |\n", cell(sample))
	}
	for _, sample := range rule.NonMatches {
		fmt.Fprintf(&out, "| %s | 不命中 | 通过 |\n", cell(sample))
	}
	fmt.Fprintf(&out, "\n生成的 Go 正则：\n```regex\n%s\n```\n", rule.Pattern)
	if rule.Label == "" {
		out.WriteString("\n替换方式：每个敏感值使用独立占位符，回复在本机还原。")
	} else {
		fmt.Fprintf(&out, "\n替换标签：%s；每个值仍使用独立占位符。", rule.Label)
	}
	if strings.TrimSpace(rule.Notes) != "" {
		fmt.Fprintf(&out, "\n适用限制：%s", rule.Notes)
	}
	out.WriteString("\n验证结论仅覆盖上述样例；智能脱敏开启后应用此规则。")
	return out.String()
}

// PatternSettingSummary keeps the outcome visible in a small terminal; the
// complete expression and test results remain available in expandable details.
func PatternSettingSummary(decision SettingsDecision) string {
	rule := decision.PatternRule
	if rule == nil {
		return ""
	}
	scope := strings.Join(strings.Fields(rule.Scope), " ")
	runes := []rune(scope)
	if len(runes) > 120 {
		scope = string(runes[:120]) + "…（完整范围见详情）"
	}
	return fmt.Sprintf("已保存格式规则 · %s\n由当前主模型生成\n适用范围：%s\n本机验证：正例 %d/%d、反例 %d/%d，前后文保留通过。\n无需重启；智能脱敏开启后应用。正则与逐项样例见展开详情。", rule.Name, scope, len(rule.Samples), len(rule.Samples), len(rule.NonMatches), len(rule.NonMatches))
}

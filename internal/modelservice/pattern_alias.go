package modelservice

import (
	"encoding/json"
	"errors"
	"regexp"
	"strings"
)

type PrivacyPatternRule struct {
	Pattern  string
	Label    string
	Category string
}

type labeledPrivacyPattern struct {
	pattern *regexp.Regexp
	label   string
}

// CompilePrivacyPatternRule validates a format and its optional visible label.
func CompilePrivacyPatternRule(rule PrivacyPatternRule) (*regexp.Regexp, error) {
	pattern, err := CompilePrivacyPattern(rule.Pattern)
	if err != nil || rule.Label == "" {
		return pattern, err
	}
	if err := validateAliasText(rule.Label); err != nil {
		return nil, err
	}
	if pattern.MatchString(rule.Label) {
		return nil, errors.New("格式标签与敏感格式相匹配，请换一个标签")
	}
	return pattern, nil
}

func patternAliasLabel(secret string, rules []labeledPrivacyPattern) string {
	if len(rules) == 0 {
		return ""
	}
	var decoded string
	if strings.Contains(secret, `\`) {
		// JSON strings can spell the same value using escapes. Only the
		// label is selected by the decoded value; restoration uses the raw value.
		_ = json.Unmarshal([]byte(`"`+secret+`"`), &decoded)
	}
	var label string
	for _, rule := range rules {
		if !matchesEntireValue(rule.pattern, secret) && (decoded == "" || !matchesEntireValue(rule.pattern, decoded)) {
			continue
		}
		if label != "" && label != rule.label {
			return ""
		}
		label = rule.label
	}
	return label
}

func matchesEntireValue(pattern *regexp.Regexp, value string) bool {
	match := pattern.FindStringIndex(value)
	return len(match) == 2 && match[0] == 0 && match[1] == len(value)
}

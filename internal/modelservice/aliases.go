package modelservice

import (
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"
)

type AliasRule struct {
	Source string `json:"source"`
	Alias  string `json:"alias"`
}

func ValidateAliasRules(rules []AliasRule) error {
	if len(rules) > 64 {
		return errors.New("最多记住 64 条固定替换规则")
	}
	sources, aliases := make(map[string]bool, len(rules)), make(map[string]bool, len(rules))
	for _, rule := range rules {
		if rule.Source == "" || len(rule.Source) > 1024 || !utf8.ValidString(rule.Source) || strings.IndexFunc(rule.Source, unicode.IsControl) >= 0 || strings.TrimSpace(rule.Source) == "" {
			return errors.New("规则原文须为非空的单行文本，最多 1024 字节")
		}
		if err := validateAliasText(rule.Alias); err != nil {
			return err
		}
		if sources[rule.Source] || aliases[rule.Alias] {
			return errors.New("每条规则需要独立的原文和替代值")
		}
		sources[rule.Source], aliases[rule.Alias] = true, true
	}
	for _, rule := range rules {
		for source := range sources {
			if strings.Contains(rule.Alias, source) {
				return errors.New("替代值包含已知的敏感原文，请换一个替代值")
			}
		}
		for alias := range aliases {
			if alias != rule.Alias && strings.Contains(rule.Alias, alias) {
				return errors.New("替代值互相包含，请使用清晰区分的替代值")
			}
		}
	}
	return nil
}

func validateAliasText(value string) error {
	if value == "" || len(value) > 256 || strings.TrimSpace(value) != value || strings.IndexFunc(value, invalidAliasRune) >= 0 {
		return errors.New("替代值可使用文字、数字、空格、点、冒号、连字符、下划线或百分号")
	}
	return nil
}

func aliasContainsSecret(alias string, secrets map[string]struct{}) bool {
	for secret := range secrets {
		if strings.Contains(alias, secret) {
			return true
		}
	}
	return false
}

func invalidAliasRune(r rune) bool {
	return !unicode.IsLetter(r) && !unicode.IsNumber(r) && !strings.ContainsRune(" _-.:%", r)
}

// ContainsAliasValue checks that a proposed alias occurs as a literal value.
func ContainsAliasValue(text, alias string) bool {
	if validateAliasText(alias) != nil {
		return false
	}
	for offset := 0; offset < len(text); {
		n := strings.Index(text[offset:], alias)
		if n < 0 {
			return false
		}
		start := offset + n
		if fixedAliasBoundary(text, alias, start, start+len(alias)) {
			return true
		}
		offset = start + 1
	}
	return false
}

func canUseFixedAlias(text, source, alias string) bool {
	if strings.Contains(text, alias) {
		return false
	}
	for offset := 0; offset < len(text); {
		n := strings.Index(text[offset:], source)
		if n < 0 {
			break
		}
		start := offset + n
		offset = start + len(source)
		if !fixedAliasBoundary(text, alias, start, offset) {
			return false
		}
	}
	return true
}

func fixedAliasBoundary(text, token string, start, end int) bool {
	// ASCII names and IP-like tokens should never replace text inside a longer
	// identifier. CJK aliases can be embedded in ordinary Chinese sentences.
	word := func(b byte) bool {
		return b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9' || b == '_'
	}
	if start > 0 && word(token[0]) && word(text[start-1]) || end < len(text) && word(token[len(token)-1]) && word(text[end]) {
		return false
	}
	if strings.Contains(token, ".") {
		if start >= 2 && text[start-1] == '.' && word(text[start-2]) || end+1 < len(text) && text[end] == '.' && word(text[end+1]) {
			return false
		}
	}
	return true
}

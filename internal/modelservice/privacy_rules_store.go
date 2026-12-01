package modelservice

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"
)

var privacyRulesMu sync.Mutex

const privacyAliasesFilename = "operator-privacy-rules.json"
const privacyPatternsFilename = "operator-privacy-patterns.json"

type StoredPatternRule struct {
	Name    string `json:"name"`
	Pattern string `json:"pattern"`
	Label   string `json:"label,omitempty"`
}

func ValidPatternRuleName(name string) bool {
	return name != "" && len(name) <= 80 && utf8.ValidString(name) && strings.TrimSpace(name) == name &&
		strings.IndexFunc(name, func(r rune) bool { return !unicode.IsPrint(r) }) == -1
}

func validatePatternRules(rules []StoredPatternRule) error {
	if len(rules) > 64 {
		return errors.New("本机格式脱敏规则最多 64 条")
	}
	names := make(map[string]bool, len(rules))
	for _, rule := range rules {
		if !ValidPatternRuleName(rule.Name) || names[rule.Name] {
			return errors.New("本机格式脱敏规则名称为空、无效或重复")
		}
		if _, err := CompilePrivacyPatternRule(PrivacyPatternRule{Pattern: rule.Pattern, Label: rule.Label}); err != nil {
			return err
		}
		names[rule.Name] = true
	}
	return nil
}

func LoadPatternRules() ([]StoredPatternRule, error) {
	rules, err := loadPrivacyRuleFile[StoredPatternRule](privacyPatternsFilename)
	if err != nil {
		return nil, err
	}
	return rules, validatePatternRules(rules)
}

func SavePatternRule(rule StoredPatternRule, remove bool) (bool, error) {
	privacyRulesMu.Lock()
	defer privacyRulesMu.Unlock()
	rules, err := LoadPatternRules()
	if err != nil {
		return false, err
	}
	index := slices.IndexFunc(rules, func(saved StoredPatternRule) bool { return saved.Name == rule.Name })
	switch {
	case remove && index < 0:
		return false, nil
	case remove:
		rules = slices.Delete(rules, index, index+1)
	case index >= 0:
		// Updating the expression does not implicitly clear its display label.
		// Explicit clearing is handled by SetPatternLabel(name, "").
		if rule.Label == "" {
			rule.Label = rules[index].Label
		}
		rules[index] = rule
	default:
		rules = append(rules, rule)
	}
	return true, writePatternRules(rules)
}

func SetPatternLabel(name, label string) (bool, error) {
	privacyRulesMu.Lock()
	defer privacyRulesMu.Unlock()
	rules, err := LoadPatternRules()
	if err != nil {
		return false, err
	}
	for i := range rules {
		if rules[i].Name != name {
			continue
		}
		if rules[i].Label == label {
			return true, nil
		}
		rules[i].Label = label
		return true, writePatternRules(rules)
	}
	return false, nil
}

func writePatternRules(rules []StoredPatternRule) error {
	if err := validatePatternRules(rules); err != nil {
		return err
	}
	path, err := privacyRulesPath(privacyPatternsFilename)
	if err != nil {
		return err
	}
	return savePrivacyJSON(path, rules)
}

func LoadStoredRedactionRules() ([]PrivacyPatternRule, []AliasRule, error) {
	fixed, err := LoadPrivacyRules()
	if err != nil {
		return nil, nil, err
	}
	stored, err := LoadPatternRules()
	if err != nil {
		return nil, nil, err
	}
	patterns := make([]PrivacyPatternRule, 0, len(stored))
	for _, rule := range stored {
		patterns = append(patterns, PrivacyPatternRule{Pattern: rule.Pattern, Label: rule.Label})
	}
	return patterns, fixed, nil
}

// LoadActiveRedactionRules returns saved custom rules plus enabled built-in rules.
func LoadActiveRedactionRules() ([]PrivacyPatternRule, []AliasRule, error) {
	patterns, fixed, err := LoadStoredRedactionRules()
	if err != nil {
		return nil, nil, err
	}
	builtin, err := LoadEnabledBuiltinPatterns()
	if err != nil {
		return nil, nil, err
	}
	return append(patterns, builtin...), fixed, nil
}

func privacyRulesPath(name string) (string, error) {
	path, err := privacyPreferencePath()
	if err != nil {
		return "", err
	}
	return filepath.Join(filepath.Dir(path), name), nil
}

func loadPrivacyRuleFile[T any](name string) ([]T, error) {
	const limit = 512 << 10
	path, err := privacyRulesPath(name)
	if err != nil {
		return nil, err
	}
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	invalid := errors.New("本机脱敏规则文件格式无效")
	if !info.Mode().IsRegular() || info.Size() > limit {
		return nil, invalid
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	var rules []T
	if len(data) > limit || json.Unmarshal(data, &rules) != nil || rules == nil {
		return nil, invalid
	}
	return rules, nil
}

func LoadPrivacyRules() ([]AliasRule, error) {
	rules, err := loadPrivacyRuleFile[AliasRule](privacyAliasesFilename)
	if err != nil {
		return nil, err
	}
	return rules, ValidateAliasRules(rules)
}

func SaveAliasRule(rule AliasRule, remove bool) (bool, error) {
	privacyRulesMu.Lock()
	defer privacyRulesMu.Unlock()
	rules, err := LoadPrivacyRules()
	if err != nil {
		return false, err
	}
	index := slices.IndexFunc(rules, func(saved AliasRule) bool { return saved.Source == rule.Source })
	switch {
	case remove && index < 0:
		return false, nil
	case remove:
		rules = slices.Delete(rules, index, index+1)
	case index >= 0:
		rules[index] = rule
	default:
		rules = append(rules, rule)
	}
	return true, writeAliasRules(rules)
}

// ChangeAliasByValue resolves the displayed alias locally and keeps its source private.
func ChangeAliasByValue(alias, replacement string, remove bool) (bool, error) {
	privacyRulesMu.Lock()
	defer privacyRulesMu.Unlock()
	rules, err := LoadPrivacyRules()
	if err != nil {
		return false, err
	}
	index := slices.IndexFunc(rules, func(saved AliasRule) bool { return saved.Alias == alias })
	if index < 0 {
		return false, nil
	}
	if remove {
		rules = slices.Delete(rules, index, index+1)
	} else {
		rules[index].Alias = replacement
	}
	return true, writeAliasRules(rules)
}

func writeAliasRules(rules []AliasRule) error {
	if err := ValidateAliasRules(rules); err != nil {
		return err
	}
	path, err := privacyRulesPath(privacyAliasesFilename)
	if err != nil {
		return err
	}
	return savePrivacyJSON(path, rules)
}

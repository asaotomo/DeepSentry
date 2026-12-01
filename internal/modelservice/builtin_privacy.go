package modelservice

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

const builtinPrivacyFilename = "operator-privacy-builtin.json"

// BuiltinPrivacyRule is one Hx0 数据卫士 rule ported to Go's regular expressions.
// Patterns already covered by the always-on redactor are not repeated here, so
// disabling a listed rule actually stops that mask. Noisy rules start disabled.
type BuiltinPrivacyRule struct {
	ID       string
	Category string
	Name     string
	Pattern  string
	Label    string
	Aliases  []string
	Enabled  bool
	Sample   string
}

type storedBuiltinRule struct {
	ID       string `json:"id"`
	Category string `json:"category"`
	Name     string `json:"name"`
	Pattern  string `json:"pattern"`
	Label    string `json:"label,omitempty"`
	Enabled  *bool  `json:"enabled"`
}

func (r storedBuiltinRule) enabled() bool {
	return r.Enabled == nil || *r.Enabled
}

var (
	builtinCatalogOnce sync.Once
	builtinCatalog     []BuiltinPrivacyRule
	builtinCatalogByID map[string]BuiltinPrivacyRule
)

// #nosec G101 -- These are display labels for rule categories, not credentials.
var builtinCategoryNames = map[string]string{
	"pii":        "个人信息",
	"credential": "凭据密钥",
	"network":    "网络标识",
	"api":        "Webhook 与接口",
}

var builtinCategoryAliases = map[string][]string{
	"pii":        {"pii", "个人信息", "个人敏感", "身份信息"},
	"credential": {"credential", "凭据", "密钥", "令牌"},
	"network":    {"network", "网络标识", "网络地址"},
	"api":        {"api", "Webhook", "webhook", "接口"},
}

// BuiltinPrivacyCatalog returns the built-in rules in file order.
func BuiltinPrivacyCatalog() []BuiltinPrivacyRule {
	loadBuiltinCatalog()
	out := make([]BuiltinPrivacyRule, len(builtinCatalog))
	copy(out, builtinCatalog)
	return out
}

func loadBuiltinCatalog() {
	builtinCatalogOnce.Do(func() {
		wecom := "https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=693a91f6-7abc-4def-9012-3456789abcde"
		ding := "https://oapi.dingtalk.com/robot/send?access_token=" + strings.Repeat("a", 64)
		builtinCatalog = []BuiltinPrivacyRule{
			{ID: "pii-cn-id", Category: "pii", Name: "身份证号", Enabled: true, Label: "身份证号", Aliases: []string{"身份证"}, Sample: "110101199003074518",
				Pattern: `\b[1-9]\d{5}(?:18|19|20)\d{2}(?:0[1-9]|1[0-2])(?:0[1-9]|[12]\d|3[01])\d{3}[\dXx]\b`},
			{ID: "pii-cn-phone", Category: "pii", Name: "手机号", Enabled: true, Label: "手机号", Aliases: []string{"手机号码"}, Sample: "13800138000",
				Pattern: `\b1(?:3\d|4[0-9]|5[0-35-9]|6[2567]|7[0-8]|8\d|9[0-35-9])\d{8}\b`},
			{ID: "pii-cn-bank-card", Category: "pii", Name: "银行卡号", Enabled: true, Label: "银行卡号", Aliases: []string{"银行卡", "银联"}, Sample: "6222021234567890123",
				Pattern: `\b(?:62|81|60|52|53|54|55)\d{14,17}\b`},
			{ID: "pii-cn-uscc", Category: "pii", Name: "统一社会信用代码", Enabled: true, Label: "统一社会信用代码", Aliases: []string{"信用代码"}, Sample: "91110000MA01234567",
				Pattern: `(?i)\b[159Y][1239]\d{6}[0-9A-HJ-NPQRTUWXY]{10}\b`},
			{ID: "pii-cn-passport", Category: "pii", Name: "护照号", Enabled: false, Label: "护照号", Aliases: []string{"护照"}, Sample: "E12345678",
				Pattern: `\b(?:E[0-9A-Z]\d{7}|[GPSD]\d{8}|SE\d{7}|PE\d{7})\b`},
			{ID: "pii-cn-landline", Category: "pii", Name: "固定电话", Enabled: false, Label: "固定电话", Aliases: []string{"座机"}, Sample: "010-12345678",
				Pattern: `\b0\d{2,3}-?\d{7,8}\b`},
			{ID: "pii-mac-address", Category: "network", Name: "MAC 地址", Enabled: false, Label: "网卡地址", Aliases: []string{"MAC", "mac地址", "物理地址"}, Sample: "aa:bb:cc:dd:ee:ff",
				Pattern: `\b(?:[0-9A-Fa-f]{2}[:-]){5}[0-9A-Fa-f]{2}\b`},
			{ID: "api-wechat-work-webhook", Category: "api", Name: "企业微信 Webhook", Enabled: true, Label: "企业微信Webhook", Aliases: []string{"企业微信"}, Sample: wecom,
				Pattern: `https://qyapi\.weixin\.qq\.com/cgi-bin/webhook/send\?key=[A-Za-z0-9-]{25,50}`},
			{ID: "api-dingtalk-webhook", Category: "api", Name: "钉钉 Webhook", Enabled: true, Label: "钉钉Webhook", Aliases: []string{"钉钉"}, Sample: ding,
				Pattern: `https://oapi\.dingtalk\.com/robot/send\?access_token=[a-z0-9]{50,80}`},
			{ID: "cred-jdcloud-ak", Category: "credential", Name: "京东云 AccessKey", Enabled: true, Label: "京东云AccessKey", Aliases: []string{"京东云"}, Sample: "JDC_" + strings.Repeat("A", 25),
				Pattern: `\bJDC_[0-9A-Z]{25,40}\b`},
			{ID: "cred-huggingface", Category: "credential", Name: "Hugging Face 令牌", Enabled: true, Label: "HuggingFace令牌", Aliases: []string{"Hugging Face", "huggingface"}, Sample: "hf_" + strings.Repeat("a", 34),
				Pattern: `\bhf_[A-Za-z0-9]{34,}\b`},
			{ID: "cred-telegram-bot", Category: "credential", Name: "Telegram 令牌", Enabled: false, Label: "Telegram令牌", Aliases: []string{"Telegram", "telegram"}, Sample: "12345678:" + strings.Repeat("A", 35),
				Pattern: `\b\d{8,10}:[A-Za-z0-9_-]{35}\b`},
			{ID: "cred-sendgrid", Category: "credential", Name: "SendGrid 密钥", Enabled: false, Label: "SendGrid密钥", Aliases: []string{"SendGrid", "sendgrid"}, Sample: "SG." + strings.Repeat("a", 16) + "." + strings.Repeat("b", 16),
				Pattern: `\bSG\.[A-Za-z0-9_-]{16,}\.[A-Za-z0-9_-]{16,}\b`},
		}
		builtinCatalogByID = make(map[string]BuiltinPrivacyRule, len(builtinCatalog))
		for _, rule := range builtinCatalog {
			builtinCatalogByID[rule.ID] = rule
		}
	})
}

func BuiltinPrivacyFilePath() (string, error) {
	return privacyRulesPath(builtinPrivacyFilename)
}

// EnsureBuiltinPrivacyFile writes the catalog the first time privacy is enabled.
// An existing file is left untouched, including rules the operator deleted or edited.
func EnsureBuiltinPrivacyFile() (bool, error) {
	privacyRulesMu.Lock()
	defer privacyRulesMu.Unlock()
	if _, err := loadBuiltinRulesLocked(); err == nil {
		return false, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return false, err
	}
	return true, writeBuiltinRulesLocked(catalogStored())
}

// InstallCommonPrivacyRules creates the file or appends catalog rules that are missing.
// Rules already in the file keep the operator's pattern, label and enabled flag.
func InstallCommonPrivacyRules() (added, enabled int, path string, err error) {
	privacyRulesMu.Lock()
	defer privacyRulesMu.Unlock()
	path, err = BuiltinPrivacyFilePath()
	if err != nil {
		return 0, 0, "", err
	}
	rules, err := loadBuiltinRulesLocked()
	if errors.Is(err, os.ErrNotExist) {
		rules = catalogStored()
		if err := writeBuiltinRulesLocked(rules); err != nil {
			return 0, 0, "", err
		}
		return len(rules), countEnabled(rules), path, nil
	}
	if err != nil {
		return 0, 0, "", err
	}
	have := make(map[string]bool, len(rules))
	for _, rule := range rules {
		have[rule.ID] = true
	}
	for _, rule := range catalogStored() {
		if have[rule.ID] {
			continue
		}
		rules = append(rules, rule)
		added++
	}
	if added > 0 {
		if err := writeBuiltinRulesLocked(rules); err != nil {
			return 0, 0, "", err
		}
	}
	return added, countEnabled(rules), path, nil
}

// SetBuiltinRuleEnabled turns one rule on or off. A missing file is created from the catalog first.
func SetBuiltinRuleEnabled(id string, enabled bool) (string, bool, error) {
	return updateBuiltinRule(id, true, func(rule *storedBuiltinRule) {
		rule.Enabled = boolPtr(enabled)
	})
}

// SetBuiltinCategoryEnabled turns every saved rule in one category on or off.
// found is how many rules belong to the category. changed is how many flags flipped.
func SetBuiltinCategoryEnabled(category string, enabled bool) (found, changed int, err error) {
	privacyRulesMu.Lock()
	defer privacyRulesMu.Unlock()
	rules, err := loadBuiltinRulesLocked()
	missing := errors.Is(err, os.ErrNotExist)
	if missing {
		rules = catalogStored()
	} else if err != nil {
		return 0, 0, err
	}
	for i := range rules {
		if rules[i].Category != category {
			continue
		}
		found++
		if rules[i].enabled() == enabled {
			continue
		}
		rules[i].Enabled = boolPtr(enabled)
		changed++
	}
	if found == 0 || (changed == 0 && !missing) {
		return found, changed, nil
	}
	return found, changed, writeBuiltinRulesLocked(rules)
}

// DeleteBuiltinRule removes one rule from the file. The catalog copy can be restored later.
func DeleteBuiltinRule(id string) (string, bool, error) {
	privacyRulesMu.Lock()
	defer privacyRulesMu.Unlock()
	rules, err := loadBuiltinRulesLocked()
	if errors.Is(err, os.ErrNotExist) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	for i, rule := range rules {
		if rule.ID != id {
			continue
		}
		rules = append(rules[:i], rules[i+1:]...)
		return rule.Name, true, writeBuiltinRulesLocked(rules)
	}
	return "", false, nil
}

// SetBuiltinRuleLabel replaces the visible label of one saved rule.
func SetBuiltinRuleLabel(id, label string) (string, bool, error) {
	return updateBuiltinRule(id, true, func(rule *storedBuiltinRule) {
		rule.Label = label
	})
}

// SetBuiltinRulePattern replaces the expression of one saved rule and checks it still compiles.
func SetBuiltinRulePattern(id, pattern string) (string, bool, error) {
	return updateBuiltinRule(id, true, func(rule *storedBuiltinRule) {
		rule.Pattern = pattern
	})
}

func updateBuiltinRule(id string, create bool, change func(*storedBuiltinRule)) (string, bool, error) {
	privacyRulesMu.Lock()
	defer privacyRulesMu.Unlock()
	var rules []storedBuiltinRule
	var err error
	if create {
		rules, err = loadOrCatalogLocked()
	} else {
		rules, err = loadBuiltinRulesLocked()
	}
	if errors.Is(err, os.ErrNotExist) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	for i := range rules {
		if rules[i].ID != id {
			continue
		}
		change(&rules[i])
		if err := validateBuiltinRule(rules[i]); err != nil {
			return "", false, err
		}
		return rules[i].Name, true, writeBuiltinRulesLocked(rules)
	}
	if !create {
		return "", false, nil
	}
	loadBuiltinCatalog()
	catalogRule, ok := builtinCatalogByID[id]
	if !ok {
		return "", false, nil
	}
	added := storedBuiltinRule{
		ID: catalogRule.ID, Category: catalogRule.Category, Name: catalogRule.Name,
		Pattern: catalogRule.Pattern, Label: catalogRule.Label, Enabled: boolPtr(catalogRule.Enabled),
	}
	change(&added)
	if err := validateBuiltinRule(added); err != nil {
		return "", false, err
	}
	rules = append(rules, added)
	return added.Name, true, writeBuiltinRulesLocked(rules)
}

// BuiltinRuleIdentity resolves a rule from the file, then the catalog.
func BuiltinRuleIdentity(id string) (name, pattern, label string, ok bool, err error) {
	privacyRulesMu.Lock()
	defer privacyRulesMu.Unlock()
	rules, err := loadBuiltinRulesLocked()
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", "", "", false, err
	}
	for _, rule := range rules {
		if rule.ID == id {
			return rule.Name, rule.Pattern, rule.Label, true, nil
		}
	}
	loadBuiltinCatalog()
	if rule, found := builtinCatalogByID[id]; found {
		return rule.Name, rule.Pattern, rule.Label, true, nil
	}
	return "", "", "", false, nil
}

// BuiltinRuleMentioned reports whether the utterance names this rule by id, title or alias.
func BuiltinRuleMentioned(utterance, id string) bool {
	loadBuiltinCatalog()
	if rule, ok := builtinCatalogByID[id]; ok {
		if mentionTerm(utterance, rule.ID) || mentionTerm(utterance, rule.Name) {
			return true
		}
		for _, alias := range rule.Aliases {
			if mentionTerm(utterance, alias) {
				return true
			}
		}
		return false
	}
	return mentionTerm(utterance, id)
}

// BuiltinCategoryMentioned reports whether the utterance names a known category.
func BuiltinCategoryMentioned(utterance, category string) bool {
	for _, alias := range builtinCategoryAliases[category] {
		if mentionTerm(utterance, alias) {
			return true
		}
	}
	return false
}

func mentionTerm(utterance, term string) bool {
	if term == "" || !strings.Contains(utterance, term) {
		return false
	}
	for _, r := range term {
		if r > 127 {
			return true
		}
	}
	rest := utterance
	for {
		i := strings.Index(rest, term)
		if i < 0 {
			return false
		}
		before := i == 0 || !asciiWord(rest[i-1])
		end := i + len(term)
		after := end == len(rest) || !asciiWord(rest[end])
		if before && after {
			return true
		}
		rest = rest[i+1:]
	}
}

func asciiWord(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9')
}

// KnownBuiltinCategory reports whether category is one of the catalog groups.
func KnownBuiltinCategory(category string) bool {
	_, ok := builtinCategoryNames[category]
	return ok
}

func BuiltinCategoryTitle(category string) string {
	if name := builtinCategoryNames[category]; name != "" {
		return name
	}
	return category
}

func LoadEnabledBuiltinPatterns() ([]PrivacyPatternRule, error) {
	privacyRulesMu.Lock()
	defer privacyRulesMu.Unlock()
	rules, err := loadBuiltinRulesLocked()
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	out := make([]PrivacyPatternRule, 0, len(rules))
	for _, rule := range rules {
		if !rule.enabled() {
			continue
		}
		out = append(out, PrivacyPatternRule{Pattern: rule.Pattern, Label: rule.Label, Category: rule.Category})
	}
	return out, nil
}

func FormatBuiltinPrivacyRules() (string, error) {
	path, err := BuiltinPrivacyFilePath()
	if err != nil {
		return "", err
	}
	privacyRulesMu.Lock()
	defer privacyRulesMu.Unlock()
	rules, err := loadBuiltinRulesLocked()
	if errors.Is(err, os.ErrNotExist) {
		return "还没有内置脱敏规则文件。开启智能脱敏，或说「帮我增加常用脱敏规则」，会生成 " + path + "。之后可改这个文件，或按编号、分类启用、关闭和删除。", nil
	}
	if err != nil {
		return "", err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "内置脱敏规则 · 启用 %d · 共 %d 条\n规则文件 · %s", countEnabled(rules), len(rules), path)
	for _, rule := range rules {
		state := "关闭"
		if rule.enabled() {
			state = "启用"
		}
		fmt.Fprintf(&b, "\n%s · %s · %s · %s", rule.ID, BuiltinCategoryTitle(rule.Category), rule.Name, state)
		if rule.Label != "" {
			fmt.Fprintf(&b, " · 标签 %q", rule.Label)
		}
	}
	return b.String(), nil
}

func loadOrCatalogLocked() ([]storedBuiltinRule, error) {
	rules, err := loadBuiltinRulesLocked()
	if errors.Is(err, os.ErrNotExist) {
		return catalogStored(), nil
	}
	return rules, err
}

func loadBuiltinRulesLocked() ([]storedBuiltinRule, error) {
	rules, err := loadPrivacyRuleFile[storedBuiltinRule](builtinPrivacyFilename)
	if err != nil {
		return nil, err
	}
	if rules == nil {
		return nil, os.ErrNotExist
	}
	seen := make(map[string]bool, len(rules))
	for _, rule := range rules {
		if seen[rule.ID] {
			return nil, fmt.Errorf("内置脱敏规则 %s 重复", rule.ID)
		}
		seen[rule.ID] = true
		if err := validateBuiltinRule(rule); err != nil {
			return nil, err
		}
	}
	return rules, nil
}

func validateBuiltinRule(rule storedBuiltinRule) error {
	if !validBuiltinID(rule.ID) || !ValidPatternRuleName(rule.Name) || strings.TrimSpace(rule.Category) == "" || len(rule.Category) > 32 {
		return fmt.Errorf("内置脱敏规则 %s 的编号、名称或分类无效", rule.ID)
	}
	if _, err := CompilePrivacyPatternRule(PrivacyPatternRule{Pattern: rule.Pattern, Label: rule.Label}); err != nil {
		return fmt.Errorf("内置脱敏规则 %s：%w", rule.ID, err)
	}
	return nil
}

func validBuiltinID(id string) bool {
	if id == "" || len(id) > 64 {
		return false
	}
	for _, r := range id {
		if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '-' {
			return false
		}
	}
	return true
}

func catalogStored() []storedBuiltinRule {
	loadBuiltinCatalog()
	rules := make([]storedBuiltinRule, len(builtinCatalog))
	for i, rule := range builtinCatalog {
		rules[i] = storedBuiltinRule{
			ID: rule.ID, Category: rule.Category, Name: rule.Name,
			Pattern: rule.Pattern, Label: rule.Label, Enabled: boolPtr(rule.Enabled),
		}
	}
	return rules
}

func writeBuiltinRulesLocked(rules []storedBuiltinRule) error {
	for _, rule := range rules {
		if err := validateBuiltinRule(rule); err != nil {
			return err
		}
	}
	path, err := privacyRulesPath(builtinPrivacyFilename)
	if err != nil {
		return err
	}
	data, err := json.MarshalIndent(rules, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".operator-privacy-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err := f.Write(data); err != nil {
		return errors.Join(err, f.Close())
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

func countEnabled(rules []storedBuiltinRule) int {
	n := 0
	for _, rule := range rules {
		if rule.enabled() {
			n++
		}
	}
	return n
}

func boolPtr(v bool) *bool {
	return &v
}

package modelservice

import (
	"os"
	"strings"
	"testing"
)

func TestBuiltinCatalogMatchesSamplesAndRejectsNeighbors(t *testing.T) {
	for _, rule := range BuiltinPrivacyCatalog() {
		pattern, err := CompilePrivacyPatternRule(PrivacyPatternRule{Pattern: rule.Pattern, Label: rule.Label})
		if err != nil {
			t.Fatalf("%s: %v", rule.ID, err)
		}
		if pattern.FindString(rule.Sample) != rule.Sample {
			t.Fatalf("%s did not match its sample %q", rule.ID, rule.Sample)
		}
	}
	phone, err := CompilePrivacyPattern(`\b1(?:3\d|4[0-9]|5[0-35-9]|6[2567]|7[0-8]|8\d|9[0-35-9])\d{8}\b`)
	if err != nil {
		t.Fatal(err)
	}
	if phone.MatchString("138001380001") || phone.MatchString("A13800138000") {
		t.Fatal("phone rule crossed a digit or letter boundary")
	}
	if BuiltinRuleMentioned("关闭 HMAC 校验", "pii-mac-address") {
		t.Fatal("MAC alias matched inside HMAC")
	}
	if !BuiltinRuleMentioned("关闭 MAC 地址", "pii-mac-address") || !BuiltinCategoryMentioned("关闭个人信息这一类", "pii") {
		t.Fatal("explicit rule and category names were missed")
	}
}

func TestBuiltinFileKeepsEditsAndOnlyEnablesChosenRules(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	added, enabled, path, err := InstallCommonPrivacyRules()
	if err != nil || added == 0 || enabled == 0 || path == "" {
		t.Fatalf("install = %d, %d, %q, %v", added, enabled, path, err)
	}
	if _, found, err := SetBuiltinRuleEnabled("pii-cn-phone", false); err != nil || !found {
		t.Fatalf("disable phone: found=%v %v", found, err)
	}
	if _, found, err := SetBuiltinRulePattern("pii-cn-id", `\bID-[0-9]{4}\b`); err != nil || !found {
		t.Fatalf("edit id pattern: found=%v %v", found, err)
	}
	again, _, _, err := InstallCommonPrivacyRules()
	if err != nil || again != 0 {
		t.Fatalf("second install rewrote existing rules: added=%d %v", again, err)
	}
	name, pattern, _, ok, err := BuiltinRuleIdentity("pii-cn-id")
	if err != nil || !ok || name != "身份证号" || pattern != `\bID-[0-9]{4}\b` {
		t.Fatalf("edited pattern was not kept: %s %s %v %v", name, pattern, ok, err)
	}
	patterns, err := LoadEnabledBuiltinPatterns()
	if err != nil {
		t.Fatal(err)
	}
	redactor, err := NewRedactorWithPatternRules(nil, patterns)
	if err != nil {
		t.Fatal(err)
	}
	masked, err := redactor.Mask("手机 13800138000 ，证件 ID-3481 ，云 JDC_" + strings.Repeat("A", 25))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(masked, "ID-3481") || strings.Contains(masked, "JDC_") || !strings.Contains(masked, "13800138000") {
		t.Fatalf("enabled flags were not honored: %s", masked)
	}
	found, changed, err := SetBuiltinCategoryEnabled("pii", false)
	if err != nil || found == 0 || changed == 0 {
		t.Fatalf("category disable: found=%d changed=%d %v", found, changed, err)
	}
	if _, found, err := DeleteBuiltinRule("pii-cn-landline"); err != nil || !found {
		t.Fatalf("delete landline: %v %v", found, err)
	}
	raw, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(raw), `"enabled": false`) || strings.Contains(string(raw), "pii-cn-landline") {
		t.Fatalf("rule file did not keep the edit: %v\n%s", err, raw)
	}
}

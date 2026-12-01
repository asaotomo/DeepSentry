package operatorcli

import (
	"strings"
	"testing"

	"ai-edr/internal/modelservice"
)

func TestCommonPrivacyRequestInstallsTheCatalog(t *testing.T) {
	useTemporaryPrivacyHome(t)
	const utterance = "帮我增加一个常用脱敏规则"
	decision, err := DecodeSettingsDecision(`{"action":"install_common_rules"}`, utterance)
	if err != nil {
		t.Fatal(err)
	}
	text, handled, err := ApplyPrivacySetting(decision)
	if err != nil || !handled || !strings.Contains(text, "已补上") || !strings.Contains(text, "operator-privacy-builtin.json") {
		t.Fatalf("install result: %q %v", text, err)
	}
	if !strings.Contains(text, "启用智能脱敏后") {
		t.Fatal("install did not say when the rules start applying")
	}
	list, _, err := ApplyPrivacySetting(SettingsDecision{Action: "privacy_rules_list"})
	if err != nil || !strings.Contains(list, "pii-cn-id") || !strings.Contains(list, "启用") || !strings.Contains(list, "护照号") {
		t.Fatalf("rule list: %q %v", list, err)
	}
}

func TestBuiltinRuleCommandsFollowTheUtterance(t *testing.T) {
	useTemporaryPrivacyHome(t)
	if _, _, _, err := modelservice.InstallCommonPrivacyRules(); err != nil {
		t.Fatal(err)
	}
	if _, err := DecodeSettingsDecision(`{"action":"disable_builtin_rule","rule_id":"pii-cn-phone"}`, "把身份证先关掉"); err == nil {
		t.Fatal("accepted a rule the utterance did not name")
	}
	off, err := DecodeSettingsDecision(`{"action":"disable_builtin_category","category":"pii"}`, "关闭个人信息这一类脱敏规则")
	if err != nil {
		t.Fatal(err)
	}
	text, handled, err := ApplyPrivacySetting(off)
	if err != nil || !handled || !strings.Contains(text, "个人信息") {
		t.Fatalf("category result: %q %v", text, err)
	}
	patterns, err := modelservice.LoadEnabledBuiltinPatterns()
	if err != nil {
		t.Fatal(err)
	}
	for _, pattern := range patterns {
		if strings.Contains(pattern.Pattern, `1(?:3\d`) {
			t.Fatal("phone rule stayed enabled after the category was closed")
		}
	}
	relabel, err := DecodeSettingsDecision(`{"action":"set_builtin_label","rule_id":"pii-cn-id","label":"证件"}`, "把身份证号的标签改成证件")
	if err != nil {
		t.Fatal(err)
	}
	if text, _, err := ApplyPrivacySetting(relabel); err != nil || !strings.Contains(text, "已更新标签") {
		t.Fatalf("label result: %q %v", text, err)
	}
	_, _, label, ok, err := modelservice.BuiltinRuleIdentity("pii-cn-id")
	if err != nil || !ok || label != "证件" {
		t.Fatalf("label = %q ok=%v %v", label, ok, err)
	}

}

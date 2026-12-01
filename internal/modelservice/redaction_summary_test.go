package modelservice

import (
	"strings"
	"testing"
)

func TestRedactorSummaryCountsKindsWithoutRevealingSecrets(t *testing.T) {
	redactor, err := NewRedactorWithPatternRules(nil, []PrivacyPatternRule{{
		Pattern:  `\b13800138000\b`,
		Label:    "手机号",
		Category: "pii",
	}}, AliasRule{Source: "内部项目甲", Alias: "项目甲"})
	if err != nil {
		t.Fatal(err)
	}
	const phone = "13800138000"
	const secret = "hunter2secret"
	const email = "test@example.com"
	const ip = "192.168.1.10"
	const project = "内部项目甲"
	input := "联系 " + phone + " 和 " + phone + "，邮箱 " + email + "，密码: " + secret + "，地址 " + ip + "，代号" + project
	masked, err := redactor.Mask(input)
	if err != nil {
		t.Fatal(err)
	}
	summary := redactor.Summary()
	for _, secretText := range []string{phone, secret, email, ip, project} {
		if strings.Contains(summary, secretText) || strings.Contains(masked, secretText) {
			t.Fatalf("masked output or summary still contains %q\nsummary: %s\nmasked: %s", secretText, summary, masked)
		}
	}
	for _, want := range []string{"识别 4 类", "已脱敏 6 处，对应 5 个敏感值", "个人信息 3", "凭据密钥 1", "网络标识 1", "固定替换 1", "已做智能映射"} {
		if !strings.Contains(summary, want) {
			t.Fatalf("summary missing %q: %s", want, summary)
		}
	}
	restored, err := redactor.Restore(masked)
	if err != nil {
		t.Fatal(err)
	}
	if restored != input {
		t.Fatalf("mapping did not restore the original\n got: %s\nwant: %s", restored, input)
	}
}

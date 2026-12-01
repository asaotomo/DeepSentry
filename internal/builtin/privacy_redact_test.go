package builtin

import (
	"strings"
	"testing"
)

func TestPrivacyRedactMasksAndCountsWithoutSecrets(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	out, err := PrivacyRedact("mask", "联系邮箱 test@example.com，地址 192.168.1.10")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "test@example.com") || strings.Contains(out, "192.168.1.10") {
		t.Fatalf("redacted result leaked a secret:\n%s", out)
	}
	for _, want := range []string{"识别 2 类", "已脱敏 2 处", "个人信息", "网络标识", "原文不会返回"} {
		if !strings.Contains(out, want) {
			t.Fatalf("result missing %q:\n%s", want, out)
		}
	}
}

func TestPrivacyRedactStatusHasNoSecrets(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	out, err := PrivacyRedact("status", "")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "智能脱敏自动开关") || !strings.Contains(out, "action=mask") {
		t.Fatalf("status missing the shared-rule summary:\n%s", out)
	}
}

func TestPrivacyRedactRejectsEmptyText(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	if _, err := PrivacyRedact("", "   "); err == nil {
		t.Fatal("expected empty text to be rejected")
	}
}

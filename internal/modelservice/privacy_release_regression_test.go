package modelservice

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestPrivacyQuotedCredentialNotesAndChineseSeparators(t *testing.T) {
	const password = "fixture-quote\"line\\尾段63-Z!"
	quoted, _ := json.Marshal(password)
	for _, input := range []string{
		"账号：release-operator-63，密码（以下 JSON 字符串解码后的值）：" + string(quoted) + "。仅保存。",
		"username=release-operator-63; password (JSON value): " + string(quoted),
	} {
		r, _ := NewRedactor(nil)
		masked, err := r.Mask(input)
		if err != nil {
			t.Fatal(err)
		}
		for _, part := range []string{"release-operator-63", "fixture-quote", "尾段63-Z!"} {
			if strings.Contains(masked, part) {
				t.Fatal("quoted credential or account fragment remained in outbound text")
			}
		}
		restored, err := r.Restore(masked)
		if err != nil || restored != input {
			t.Fatal("text roundtrip changed original escaping")
		}
		action, _ := json.Marshal(map[string]string{"request": masked})
		local, err := r.RestoreLocalActionJSON(action)
		var actual map[string]string
		if err != nil || json.Unmarshal(local, &actual) != nil || actual["request"] != input {
			t.Fatal("embedded JSON credential was decoded inside a natural-language request")
		}
	}
}

func TestPrivacyJSONCredentialRestoresDecodedValueAtExecutionBoundary(t *testing.T) {
	const password = "fixture-quote\"line\\尾段63-Z!"
	input, _ := json.Marshal(map[string]any{"password": password, "port": 2222})
	r, _ := NewRedactor(nil)
	masked, err := r.Mask(string(input))
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	if err := json.Unmarshal([]byte(masked), &fields); err != nil {
		t.Fatal(err)
	}
	// The model copies a placeholder into a different JSON structure.
	action, _ := json.Marshal(map[string]any{"tool_args": map[string]any{"password": fields["password"], "port": fields["port"]}})
	local, err := r.RestoreLocalActionJSON(action)
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Args struct {
			Password string `json:"password"`
			Port     int    `json:"port"`
		} `json:"tool_args"`
	}
	if err := json.Unmarshal(local, &got); err != nil || got.Args.Password != password || got.Args.Port != 2222 {
		t.Fatal("execution got escaped source bytes instead of the decoded credential")
	}
	if restored, err := r.Restore(masked); err != nil || restored != string(input) {
		t.Fatal("execution restoration changed byte-exact public text restoration")
	}
}

func TestPrivacyReusedRedactorProtectsSettingsFeedbackWithoutChangingSchemaKeys(t *testing.T) {
	r, _ := NewRedactor(nil)
	if _, err := r.Mask("用户名：root，账号：release-operator-63"); err != nil {
		t.Fatal(err)
	}
	masked, err := r.Mask(`{"previous_decision":{"changes":{"ssh":{"user":"release-operator-63"},"ssh_user":"root"}},"media_root":"/tmp/public"}`)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(masked, "release-operator-63") || strings.Contains(masked, `"root"`) {
		t.Fatal("a previously protected account leaked through retry feedback")
	}
	if !strings.Contains(masked, `"media_root"`) || !json.Valid([]byte(masked)) {
		t.Fatal("protecting the account rewrote a public schema key")
	}
}

func TestPrivacySettingsAccountWithoutColonAndFreshRetry(t *testing.T) {
	for _, input := range []string{
		"主机 10.83.94.125:2222，账号 release-operator-63，密码为给定值。仅保存。",
		"username release-operator-63; password: fixture-password",
		"account is release-operator-63; only save",
		`{"previous_decision":{"changes":{"ssh":{"user":"release-operator-63"},"ssh_user":"release-operator-63"}}}`,
	} {
		r, _ := NewRedactor(nil)
		masked, err := r.Mask(input)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(masked, "release-operator-63") {
			t.Fatal("an account leaked when a fresh settings retry used a different spelling")
		}
		if restored, err := r.Restore(masked); err != nil || restored != input {
			t.Fatal("account protection changed local text restoration")
		}
	}
}

func TestPrivacyPriorRequestProtectsDecodedCredential(t *testing.T) {
	const password = "fixture-quote\"line\\尾段63-Z!"
	input, _ := json.Marshal(map[string]string{"password": password})
	prior, _ := NewRedactor(nil)
	if _, err := prior.Mask(string(input)); err != nil {
		t.Fatal(err)
	}
	next, _ := NewRedactor(nil)
	masked, err := next.MaskWithPriorSecrets("result: "+password, prior)
	if err != nil || strings.Contains(masked, "尾段63-Z!") {
		t.Fatal("a decoded credential leaked when moving to a related request")
	}
}

func TestPrivacyRephrasedEscapedCredentialInAgentHistory(t *testing.T) {
	const password = "fixture-quote\"line\\尾段63-Z!"
	quoted, _ := json.Marshal(password)
	spelling := string(quoted[1 : len(quoted)-1])
	fields := []string{"密码：" + string(quoted), "只保存，密码为 " + spelling + "。不要连接。", "copied value: " + spelling}
	fresh, _ := NewRedactor(nil)
	if masked, err := fresh.Mask(fields[1]); err != nil || strings.Contains(masked, "尾段63-Z!") {
		t.Fatal("a fresh request missed an unquoted escaped credential")
	}
	r, _ := NewRedactor(nil)
	masked, err := r.MaskAgentText(fields, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	for i, text := range masked {
		if strings.Contains(text, "尾段63-Z!") {
			t.Fatalf("escaped credential leaked from history field %d", i)
		}
		if restored, err := r.Restore(text); err != nil || restored != fields[i] {
			t.Fatal("protecting an escaped copy changed the local source")
		}
	}
}

func TestPrivacyAccountRuleIgnoresOrdinaryWords(t *testing.T) {
	input := "The user explicitly gives preferences. A user writes Preferences and the account preferences. The user root directory stays. GitLab account used glpat-fixtureToken012345."
	r, err := NewRedactor(nil)
	if err != nil {
		t.Fatal(err)
	}
	masked, err := r.Mask(input)
	if err != nil {
		t.Fatal(err)
	}
	for _, word := range []string{"explicitly", "gives", "preferences", "Preferences", "writes", "root", "used"} {
		if !strings.Contains(masked, word) {
			t.Fatalf("ordinary word %q was treated as a credential: %s", word, masked)
		}
	}
	if strings.Contains(masked, "glpat-fixtureToken012345") {
		t.Fatal("a real token survived")
	}
	if restored, err := r.Restore(masked); err != nil || restored != input {
		t.Fatal("restoration changed the prose")
	}
}

func TestPrivacyKeepsLoginEventMeaning(t *testing.T) {
	r, _ := NewRedactor(nil)
	masked, err := r.Mask("Failed login from 10.83.94.125\nAccepted login from 10.83.94.125")
	if err != nil || !strings.Contains(masked, "Failed login from ") || !strings.Contains(masked, "Accepted login from ") {
		t.Fatal("account rules concealed public login event context")
	}
	if strings.Contains(masked, "10.83.94.125") {
		t.Fatal("event context preservation exposed the source address")
	}
}

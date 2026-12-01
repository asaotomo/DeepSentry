package modelservice

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestRedactorPreservesJSONShapeAndRestoresEscapedValues(t *testing.T) {
	input := `{
	"dbPass\u0077ord": {"value":"nested-password", "source":"env"},
	"credentials": ["nested-array-secret", {"value":"inner-secret"}],
	"account": {"pin": 4958, "password": "two\u0020words", "Token": null},
	"message": "keep: 192\u002e168.1.200 and two words failed on 443",
	"headers": {"Authorization": "Custom opaque-header", "Cookie": "sid=private-session"},
	"hosts": {"192.168.1.200": {"up":true}},
	"test": "\ud83d\ude80",
	"test": "keep duplicate key"
}`
	r, err := NewRedactor([]string{`🚀`})
	if err != nil {
		t.Fatal(err)
	}
	masked := maskFixture(t, r, input)
	if !json.Valid([]byte(masked)) || !strings.Contains(masked, " and ") || !strings.Contains(masked, `"Token": null`) || !strings.Contains(masked, "keep duplicate key") {
		t.Fatalf("lost JSON layout or public context: %q", masked)
	}
	for _, sensitive := range []string{"nested-password", "nested-array-secret", "inner-secret", "4958", `two\u0020words`, "two words", `192\u002e168.1.200`, "192.168.1.200", "opaque-header", "private-session", `\ud83d\ude80`} {
		if strings.Contains(masked, sensitive) {
			t.Errorf("leaked %q", sensitive)
		}
	}
	if got := strings.Count(masked, "[[DS_"); got != 10 {
		t.Fatalf("redacted %d spans, want 10", got)
	}
}

func TestRedactorHandlesJSONLinesAndMarkdown(t *testing.T) {
	input := "Diagnostic log\r\n" +
		`2026-11-26 info {"access_token": ["log-secret"], "state":"online"}` + "\r\n" +
		`{"auth": {"secret":"jsonl-secret"}, "state":"online"}` + "\r\n" +
		"```json\r\n{\"ticket\": \"OPS-99\", \"credentials\": [\"fenced-secret\"]}\r\n```\r\n" +
		"Check ticket OPS-99 and preserve this line."
	r, err := NewRedactor([]string{`"ticket"\s*:\s*"(OPS-[0-9]+)"`})
	if err != nil {
		t.Fatal(err)
	}
	masked := maskFixture(t, r, input)
	for _, value := range []string{"log-secret", "jsonl-secret", "fenced-secret", "OPS-99"} {
		if strings.Contains(masked, value) {
			t.Errorf("leaked %q", value)
		}
	}
	if !strings.Contains(masked, "Check ticket ") || !strings.Contains(masked, `"state":"online"`) || !strings.Contains(masked, "```json\r\n") {
		t.Fatalf("lost diagnostic context: %q", masked)
	}
}

func TestRedactorRejectsBrokenExplicitJSONBlocks(t *testing.T) {
	r, err := NewRedactor(nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, input := range []string{"```json\n{\"credentials\":[\"unfinished\"]}\n", "~~~json\n{\"credentials\":[\"unfinished\"}\n~~~\n"} {
		if got, err := r.Mask(input); got != "" || err == nil {
			t.Fatalf("explicit JSON block should fail closed: %v", err)
		}
	}
}

func TestAskMasksStructuredCredentialsOnTheWire(t *testing.T) {
	const key = "fixture-raw-api-key"
	input := `{"credentials":{"private_key":"wire-only-test-value"},"current_ip":"192\u002e168.1.200","status":"needs review","comment":"copied ` + key + ` from setup","webhook":"https:\/\/open.feishu.cn\/open-apis\/bot\/v2\/hook\/wire-feishu-secret?status=ready","agent":"https://download.example.test/?mode=read\u0026X-Amz-Signature=wire-signing-secret"}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Header.Get("Authorization") != "Bearer "+key {
			t.Error("HTTP authentication header changed")
		}
		var body struct {
			Messages []struct{ Role, Content string }
		}
		if err := json.NewDecoder(req.Body).Decode(&body); err != nil || len(body.Messages) != 2 || body.Messages[1].Role != "user" {
			t.Error("expected decoded model messages")
			http.Error(w, "invalid test request", http.StatusBadRequest)
			return
		}
		prompt := body.Messages[1].Content
		if !json.Valid([]byte(prompt)) || !strings.Contains(prompt, "needs review") || !strings.Contains(prompt, "mode=read") || !strings.Contains(prompt, "status=ready") {
			t.Error("request did not preserve JSON and conceal structured credentials")
		}
		for _, raw := range []string{"wire-only-test-value", "168.1.200", key, "wire-feishu-secret", "wire-signing-secret"} {
			if strings.Contains(prompt, raw) {
				t.Error("model request contained a raw sensitive value")
			}
		}
		fmt.Fprintf(w, `{"choices":[{"message":{"content":%q}}]}`, prompt)
	}))
	t.Cleanup(server.Close)
	r, err := NewRedactor(nil)
	if err != nil {
		t.Fatal(err)
	}
	answer, err := AskProvider(t.Context(), "compatible", server.URL, key, AskOptions{Model: "test-fixture", Prompt: input, Redactor: r})
	if err != nil || answer != input {
		t.Fatalf("no byte-for-byte restoration: %q, error = %v", answer, err)
	}
}

func TestRedactorMasksOperationCredentialsAndKeepsContext(t *testing.T) {
	input := `APP_DB_PASSWORD='fixture-db-password'
endpoint.auth_key: fixture-auth-key
snmp-server community fixture-cisco-community ro
snmp-agent community read cipher fixture-huawei-community
dsn=operator:fixture-go-dsn@tcp(database.example.test:3306)/inventory
db=mysql://operator:fixture-uri-dsn@database.example.test/inventory
Copied credentials fixture-uri-dsn and fixture-auth-key in troubleshooting notes.
https://downloads.example.test/file?X-Amz-Credential=fixture%2Fcredential&X-Amz-Signature=fixture-signature&download=1
https://downloads.example.test/file?%58-Amz%2dSignature=fixture-encoded-signature&download=2
https://storage.example.test/container?sv=1&amp;sig=fixture-sas%2Btoken%3D
https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=fixture-wecom-secret
https://oapi.dingtalk.com/robot/send?access_token=fixture-dingtalk-secret
https://hooks.slack.com/services/team/channel/fixture-slack-secret
https://discord.com/api/v10/webhooks/123456/fixture-discord-secret
Copied fixture-discord-secret for the incident. https://example.test/help?search=signature
GitLab account used glpat-fixtureToken01234. Stripe public key pk_test_fixtureKey0123456789.`
	r, err := NewRedactor(nil)
	if err != nil {
		t.Fatal(err)
	}
	masked := maskFixture(t, r, input)
	for _, raw := range []string{
		"fixture-db-password", "fixture-auth-key", "fixture-cisco-community", "fixture-huawei-community", "fixture-go-dsn", "fixture-uri-dsn",
		"fixture%2Fcredential", "fixture-signature", "fixture-encoded-signature", "fixture-sas%2Btoken%3D", "fixture-wecom-secret", "fixture-dingtalk-secret",
		"fixture-slack-secret", "fixture-discord-secret", "glpat-fixtureToken01234",
	} {
		if strings.Contains(masked, raw) {
			t.Errorf("credential %q remained visible", raw)
		}
	}
	for _, fragment := range []string{"snmp-server community ", " ro\n", "database.example.test:3306)/inventory", "download=1", "sv=1&amp;sig=", "?search=signature", "pk_test_fixtureKey0123456789"} {
		if !strings.Contains(masked, fragment) {
			t.Errorf("lost troubleshooting context %q", fragment)
		}
	}
}

func TestRedactorMasksSensitiveValuesHiddenInEscapedLinks(t *testing.T) {
	const knownKey = "opaque-sample-credential"
	const encodedIP = "https://example.test/?note=192%2E168%2E100%2E200"
	const encodedKey = "https://example.test/check/%6Fpaque-sample-credential"
	const publicLink = "https://example.test/check/release%20notes"
	input := strings.Join([]string{encodedIP, encodedKey, publicLink}, "\n")
	r, err := NewRedactor(nil)
	if err != nil {
		t.Fatal(err)
	}
	masked, err := r.MaskWithSecrets(input, knownKey)
	if err != nil || masked != strings.TrimSpace(masked) || strings.Contains(masked, encodedIP) || strings.Contains(masked, encodedKey) || !strings.Contains(masked, publicLink) {
		t.Fatalf("unexpected URL masking, err = %v", err)
	}
	if restored, err := r.Restore(masked); err != nil || restored != input {
		t.Fatalf("escaped URL did not round trip: %v", err)
	}
}

func TestRestoreJSONPreservesEscapingAndPublicResultText(t *testing.T) {
	const original = `fixture "private" text`
	r, err := NewRedactor(nil, AliasRule{Source: "TEST_INTERNAL_LABEL", Alias: "DeepSeek"})
	if err != nil {
		t.Fatal(err)
	}
	masked, err := r.MaskWithSecrets(original+"\nTEST_INTERNAL_LABEL", original)
	if err != nil {
		t.Fatal(err)
	}
	marker, label, _ := strings.Cut(masked, "\n")
	if !strings.HasPrefix(marker, "[[DS_") || label != "DeepSeek" {
		t.Fatal("fixture did not produce both kinds of alias")
	}
	input := fmt.Sprintf(`{"results":[{"text":%q,"public":"DeepSeek"}],%q:12345678901234567890}`, marker, marker)
	result, err := r.RestoreJSON(json.RawMessage(input))
	if err != nil || !json.Valid(result) || !strings.Contains(string(result), `"text":"fixture \"private\" text"`) || !strings.Contains(string(result), `"public":"DeepSeek"`) || !strings.Contains(string(result), fmt.Sprintf(`%q:12345678901234567890`, marker)) {
		t.Fatalf("restoration changed JSON or public result text: %s, %v", result, err)
	}
}

func maskFixture(t *testing.T, redactor *Redactor, input string) string {
	t.Helper()
	masked, err := redactor.Mask(input)
	if err != nil {
		t.Fatal(err)
	}
	restored, err := redactor.Restore(masked)
	if err != nil || restored != input {
		t.Fatalf("restored = %q, error = %v", restored, err)
	}
	return masked
}

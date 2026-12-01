package modelservice

import (
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestRedactorMasksYAMLBlockCredentials(t *testing.T) {
	input := "\ufeff" + strings.Join([]string{
		`"dbPass\u0077ord": |+2 # keep the operator comment`,
		`  fixture-secret-first-line`,
		`  {"unlabelled":"fixture-secret-inside-json"}`,
		`  ` + "```json",
		``,
		`    fixture-secret-after-blank`,
		`check: copied fixture-secret-first-line while testing`,
		`devices:`,
		`  - name: staging`,
		`    'private-key': &config_key !!str >-`,
		`      fixture-secret-folded`,
		`      fixture-secret-final`,
		`    status: ready`,
		`public_note: |`,
		`  keep this ordinary note`,
	}, "\r\n")
	r, err := NewRedactor(nil)
	if err != nil {
		t.Fatal(err)
	}
	masked := maskFixture(t, r, input)
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(masked), &doc); err != nil {
		t.Fatalf("masked configuration lost YAML structure: %v", err)
	}
	if strings.Contains(masked, "fixture-secret-") || strings.Contains(masked, "```json") {
		t.Fatal("a raw block value survived masking")
	}
	for _, context := range []string{
		"|+2 # keep the operator comment", "check: copied ", " while testing", "&config_key !!str >-", "status: ready", "keep this ordinary note",
	} {
		if !strings.Contains(masked, context) {
			t.Errorf("public YAML context missing: %q", context)
		}
	}
}

func TestRedactorMasksCompactYAMLSequenceAndKeepsAdjacentJSON(t *testing.T) {
	input := "Device excerpt:\n```yaml\n" +
		"- password: >2-\n    fixture-folded-line\n  status: online\n" +
		"```\n" + `{"headers":{"Authorization":"fixture-opaque-header"},"status":"ready"}`
	r, err := NewRedactor(nil)
	if err != nil {
		t.Fatal(err)
	}
	masked := maskFixture(t, r, input)
	if strings.Contains(masked, "fixture-") || !strings.Contains(masked, "status: online") || !strings.Contains(masked, `"status":"ready"`) {
		t.Fatal("mixed YAML and JSON missed a redaction or lost public context")
	}
}

func TestRedactorMasksYAMLCredentialGroupsAndTheirCopies(t *testing.T) {
	input := strings.Join([]string{
		`credentials: &device_login # keep the field comment`,
		`  operator: fixture-login-577`,
		`  recovery:`,
		`    value: "fixture\u0020phrase-577"`,
		`notice: "Copied fixture phrase-577 when testing"`,
		`peer: "https://[fe80::77%25en0]:8443/status?note=fixture%20phrase-577&mode=read"`,
		`client_secret: {`,
		`  remark: "fixture-bracket-]", # ignore a comment bracket }`,
		`  generated: 'fixture''quote'`,
		`} # keep the closing comment`,
		`authorization:`,
		`-`,
		`  custom: fixture-indentless`,
		`- fixture-second-item`,
		`status: ready`,
	}, "\r\n")
	r, err := NewRedactor(nil)
	if err != nil {
		t.Fatal(err)
	}
	masked := maskFixture(t, r, input)
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(masked), &doc); err != nil {
		t.Fatalf("masked credentials lost YAML structure: %v", err)
	}
	if strings.Contains(masked, "fixture") || strings.Contains(masked, "fe80::77") || strings.Contains(masked, "%25en0") {
		t.Fatal("a credential, a repeated spelling, or the IPv6 address survived")
	}
	for _, public := range []string{"&device_login # keep the field comment", " # keep the closing comment", "]:8443/status?note=", "&mode=read", "status: ready"} {
		if !strings.Contains(masked, public) {
			t.Errorf("missing public YAML or connection context %q", public)
		}
	}
}

func TestRedactorRejectsIncompleteOrUnresolvableYAMLCredentials(t *testing.T) {
	for _, input := range []string{
		"credentials: {token: unfinished\nstatus: ready\n",
		"credentials: *outside\n",
		"credentials:\n  provider: *outside\n",
	} {
		r, err := NewRedactor(nil)
		if err != nil {
			t.Fatal(err)
		}
		if masked, err := r.Mask(input); err == nil || masked != "" {
			t.Error("ambiguous credential group was accepted")
		}
	}
}

func TestYAMLCredentialDetectionKeepsJSONPrecedence(t *testing.T) {
	const doc = `{
  "credentials": ["fixture-opaque-credentials"],
  "other": {
    "\u0070assword": "fixture-escaped-key-secret"
  },
  "status": "ready"
}`
	for _, input := range []string{doc, "Inspect this configuration:\n```json\n" + doc + "\n```\n"} {
		r, err := NewRedactor(nil)
		if err != nil {
			t.Fatal(err)
		}
		masked := maskFixture(t, r, input)
		if strings.Contains(masked, "fixture-") || !strings.Contains(masked, `"status": "ready"`) {
			t.Fatal("JSON structure or sensitive nested value was missed")
		}
	}
}

func TestRedactorMasksConsoleConfigurationCredentials(t *testing.T) {
	input := strings.Join([]string{
		"Lab(config)# enable secret level 15 9 $9$fixture-cisco",
		"username lab privilege 15 secret 5 $5$fixture-user",
		"  password 7 fixture-vty",
		"enable password fixture with spaces   ",
		"[Lab-aaa] local-user operator password irreversible-cipher %^%#fixture-vrp]}%,%^%#",
		" <Lab> set authentication password cipher fixture-console",
		"  encrypted-password \"$6$fixture-junos\"; ## SECRET-DATA",
		"user@lab# set system root-authentication encrypted-password $6$fixture-root",
		"log excerpt repeated: $5$fixture-user",
		" authentication-mode password",
		"interface Ethernet1/0/1",
	}, "\r\n")
	r, err := NewRedactor(nil)
	if err != nil {
		t.Fatal(err)
	}
	masked := maskFixture(t, r, input)
	if strings.Contains(masked, "fixture") || strings.Contains(masked, "username lab ") ||
		!strings.Contains(masked, "username ") || !strings.Contains(masked, " privilege 15 secret 5 ") ||
		!strings.Contains(masked, "## SECRET-DATA") || !strings.Contains(masked, "authentication-mode password\r\ninterface Ethernet1/0/1") {
		t.Fatal("a console credential survived masking or adjacent configuration was lost")
	}
}

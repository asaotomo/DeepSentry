package modelservice

import (
	"strings"
	"testing"
)

func TestFixedAliasFallsBackWhenReplacementCouldBeAmbiguous(t *testing.T) {
	const source, alias = "private-server", "test-target"
	for _, input := range []string{
		"Use " + source + " but leave " + alias + " alone",
		`{"some_value":"private-server","label":"test\u002dtarget"}`,
		"Existing identifier=" + source + "01",
	} {
		r, err := NewRedactor(nil, AliasRule{Source: source, Alias: alias})
		if err != nil {
			t.Fatal(err)
		}
		masked := maskFixture(t, r, input)
		if strings.Contains(masked, source) || !strings.Contains(masked, "[[DS_") || len(r.usedAliases) != 0 {
			t.Fatalf("ambiguous fixed replacement: %q", masked)
		}
	}
}

func TestPatternLabelKeepsDistinctAndRepeatedValuesReversible(t *testing.T) {
	r, err := NewRedactorWithPatternRules(nil, []PrivacyPatternRule{{Pattern: `\bTKT-[0-9]{4}\b`, Label: "服务记录"}})
	if err != nil {
		t.Fatal(err)
	}
	const input = "服务记录 TKT-2001 TKT-2002 TKT-2001"
	masked, err := r.Mask(input)
	if err != nil {
		t.Fatal(err)
	}
	parts := strings.Fields(masked)
	if len(parts) != 4 || parts[0] != "服务记录" || parts[1] != parts[3] || parts[2] == parts[1] || !strings.HasSuffix(parts[1], ":服务记录]]") || !strings.HasSuffix(parts[2], ":服务记录]]") || strings.Contains(masked, "TKT-") {
		t.Fatalf("incorrect labeled aliases: %q", masked)
	}
	if got, err := r.Restore(masked); err != nil || got != input {
		t.Fatalf("restoration = %q, %v", got, err)
	}
	if got, err := r.RestoreJSON([]byte(`{"values":["` + parts[1] + `","` + parts[2] + `","服务记录"]}`)); err != nil || string(got) != `{"values":["TKT-2001","TKT-2002","服务记录"]}` {
		t.Fatalf("JSON restoration = %s, %v", got, err)
	}
}

func TestAliasLabelsCannotReintroduceProtectedValues(t *testing.T) {
	r, err := NewRedactorWithPatternRules(nil, []PrivacyPatternRule{
		{Pattern: `\bTKT-[0-9]{4}\b`, Label: "服务记录"},
		{Pattern: `\bRPT-[0-9]{4}\b`, Label: "报告-192.0.2.20"},
	}, AliasRule{Source: "INTERNAL", Alias: "known-api-key"})
	if err != nil {
		t.Fatal(err)
	}
	const input = `{"ticket":"TKT-\u0032001","address":"192.0.\u0032.20","report":"RPT-2002","note":"INTERNAL"}`
	masked, err := r.MaskWithSecrets(input, "known-api-key")
	if err != nil || !strings.Contains(masked, ":服务记录]]") || strings.Contains(masked, "报告-") || strings.Contains(masked, "known-api-key") || strings.Contains(masked, "TKT-") {
		t.Fatalf("alias exposed a protected value or missed its label: %q, %v", masked, err)
	}
	if got, err := r.Restore(masked); err != nil || got != input {
		t.Fatalf("raw restoration = %q, %v", got, err)
	}
}

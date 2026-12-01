package modelservice

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestLocalActionRejectsUnknownMarkersAndOpaqueEvidence(t *testing.T) {
	r, err := NewRedactor(nil)
	if err != nil {
		t.Fatal(err)
	}
	masked, err := r.MaskAgentText([]string{"```json\n{\"password\": \"fixture-secret\""}, nil, nil)
	if err != nil || len(masked) != 1 {
		t.Fatal(err)
	}
	for _, value := range []string{masked[0], "[[DS_0123456789abcdef01234567_999]]"} {
		encoded, _ := json.Marshal(map[string]string{"command": value})
		if _, err := r.RestoreLocalActionJSON(encoded); err == nil {
			t.Fatal("unresolvable or whole-log marker became an executable parameter")
		}
	}
}

func TestPublicFixedAliasRemainsMaskedWhileLocalTargetRestores(t *testing.T) {
	r, _ := NewRedactor(nil, AliasRule{Source: "192.0.2.77", Alias: "198.51.100.40"})
	masked, err := r.Mask("192.0.2.77")
	if err != nil {
		t.Fatal(err)
	}
	input, _ := json.Marshal(map[string]string{"host": masked})
	public, _ := r.RestoreJSON(input)
	local, err := r.RestoreLocalActionJSON(input)
	if err != nil || !strings.Contains(string(local), "192.0.2.77") || strings.Contains(string(public), "192.0.2.77") {
		t.Fatal("public sharing and local execution did not retain separate boundaries")
	}
}

package modelservice

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestLocalMappingsUseActualAliasesAndSnapshotOccurrenceCounts(t *testing.T) {
	r, err := NewRedactorWithPatternRules(nil, []PrivacyPatternRule{{Pattern: `\b13800138000\b`, Label: "手机号", Category: "pii"}}, AliasRule{Source: "内部项目甲", Alias: "项目代号A"})
	if err != nil {
		t.Fatal(err)
	}
	input := "13800138000 13800138000 192.0.2.77 内部项目甲"
	masked, err := r.Mask(input)
	if err != nil {
		t.Fatal(err)
	}
	rows := r.LocalMappings()
	if len(rows) != 3 {
		t.Fatalf("expected 3 unique mappings, got %d", len(rows))
	}
	for _, row := range rows {
		if strings.Contains(masked, row.Original) || !strings.Contains(masked, row.Replacement) {
			t.Fatal("mapping differs from actual outbound text")
		}
		if row.Original == "13800138000" && (row.Category != "个人信息" || row.Occurrences != 2) {
			t.Fatal("phone category/count lost")
		}
		if row.Original == "内部项目甲" && row.Replacement != "项目代号A" {
			t.Fatal("fixed alias replaced with a synthetic example")
		}
	}
	_, _ = r.Mask("13800138000")
	for _, row := range rows {
		if row.Original == "13800138000" && row.Occurrences != 2 {
			t.Fatal("historical snapshot mutated")
		}
	}
	encoded, _ := json.Marshal(rows)
	for _, row := range rows {
		if strings.Contains(string(encoded), row.Original) || strings.Contains(string(encoded), row.Replacement) {
			t.Fatal("local originals serialized")
		}
	}
}

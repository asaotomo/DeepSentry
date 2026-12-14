package config

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/viper"
)

func operatorJSONFixture(t *testing.T) string {
	t.Helper()
	previous := GlobalConfig
	viper.Reset()
	t.Cleanup(func() { GlobalConfig = previous; viper.Reset() })
	path := filepath.Join(t.TempDir(), "config.json")
	const original = `{
		"provider":"deepseek", "api_key":"primary-fixture-secret",
		"model_name":"deepseek-flash", "terminal_theme":"dark",
		"Models":[{"id":"first","role":"primary","Model_Name":"deepseek-flash","api_key":"chain-fixture-secret"}],
		"balance_query":{"Enabled":true,"interval_sec":60,"headers":{"X-Token":"header-fixture-secret"}},
		"targets":[{"name":"one","protocol":"ssh","host":"192.0.2.1:22"},{"name":"two","protocol":"ssh","host":"192.0.2.2:22"}],
		"metadata":{"large":9876543210987654321098765,"list":[null,false,"true",1.2500e-7,{},[]]}
	}`
	if err := os.WriteFile(path, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := InitConfig(path); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestOperatorPatchJSONMultiFieldRoundTrip(t *testing.T) {
	path := operatorJSONFixture(t)
	changes := map[string]any{
		"models.0.model_name": "deepseek-v4-pro",
		"balance_query":       map[string]any{"enabled": false},
		"targets.0":           nil,
		"targets.1.host":      "192.0.2.3:2222",
		"llm_timeout_sec":     90,
		"terminal_theme":      "light",
		"temperature":         0.25,
	}
	result, err := ApplyOperatorConfigPatch(changes)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(result, "fixture-secret") || GlobalConfig.TerminalTheme != "dark" {
		t.Fatal("patch leaked a credential or changed the running configuration")
	}
	body, err := os.ReadFile(path)
	if err != nil || !json.Valid(body) {
		t.Fatalf("patch must produce a readable JSON document: %v", err)
	}
	var compact bytes.Buffer
	if err := json.Compact(&compact, body); err != nil {
		t.Fatal(err)
	}
	for _, retained := range []string{`"large":9876543210987654321098765`, `"list":[null,false,"true",1.2500e-7,{},[]]`, `"X-Token":"header-fixture-secret"`, `"Enabled":false`, `"Models":[`, `"Model_Name":"deepseek-v4-pro"`} {
		if !strings.Contains(compact.String(), retained) {
			t.Fatal("a JSON key, value, or unmodified nested record did not survive the patch")
		}
	}
	if err := InitConfig(path); err != nil {
		t.Fatal(err)
	}
	cfg := GlobalConfig
	if cfg.LLMTimeoutSec != 90 || cfg.TerminalTheme != "light" || cfg.Temperature != 0.25 ||
		len(cfg.Models) != 1 || cfg.Models[0].ModelName != "deepseek-v4-pro" || cfg.Models[0].APIKey != "chain-fixture-secret" ||
		cfg.BalanceQuery.Enabled == nil || *cfg.BalanceQuery.Enabled || cfg.BalanceQuery.IntervalSec != 60 ||
		len(cfg.Targets) != 1 || cfg.Targets[0].Name != "two" || cfg.Targets[0].Host != "192.0.2.3:2222" {
		t.Fatal("reloading the JSON profile lost nested settings")
	}
}

func TestOperatorPatchJSONRejectsInvalidInputAndPreviewDoesNotWrite(t *testing.T) {
	path := operatorJSONFixture(t)
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := PreviewOperatorConfigPatch(map[string]any{"terminal_theme": "light", "llm_timeout_sec": 90}); err != nil {
		t.Fatal(err)
	}
	if _, err := ApplyOperatorConfigPatch(map[string]any{"terminal_theme": "light", "execution_budget.max_steps": -1}); err == nil {
		t.Fatal("accepted invalid patch")
	}
	if body, err := os.ReadFile(path); err != nil || !bytes.Equal(before, body) {
		t.Fatal("preview or invalid patch changed configuration")
	}
	for _, invalid := range []string{`{"provider":"deepseek",}`, "provider: deepseek\n", `{}` + "\n" + `{}`, ""} {
		if err := os.WriteFile(path, []byte(invalid), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := ApplyOperatorConfigPatch(map[string]any{"terminal_theme": "light"}); err == nil {
			t.Fatal("invalid JSON profile was accepted")
		}
		if body, err := os.ReadFile(path); err != nil || string(body) != invalid {
			t.Fatal("invalid JSON profile was overwritten")
		}
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(path), ".deepsentry_backups")); !os.IsNotExist(err) {
		t.Fatal("preview or invalid input should not create backups")
	}
}

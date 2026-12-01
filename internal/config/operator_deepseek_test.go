package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/viper"
)

func TestOperatorDeepSeekThinkingPreservesJSONProfile(t *testing.T) {
	viper.Reset()
	previous := GlobalConfig
	t.Cleanup(func() { GlobalConfig = previous; viper.Reset() })
	path := filepath.Join(t.TempDir(), "config.json")
	const original = `{"provider":"deepseek","api_key":"primary-fixture-key","model_name":"deepseek-v4-flash","Thinking_Mode":"auto","unrelated_number":9876543210987654321098765}`
	if err := os.WriteFile(path, []byte(original), 0600); err != nil {
		t.Fatal(err)
	}
	if err := InitConfig(path); err != nil {
		t.Fatal(err)
	}
	if _, err := SetOperatorDeepSeekThinking("enabled", "low"); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var saved map[string]json.RawMessage
	if err := json.Unmarshal(data, &saved); err != nil {
		t.Fatal(err)
	}
	if string(saved["Thinking_Mode"]) != `"enabled"` || saved["thinking_mode"] != nil || string(saved["unrelated_number"]) != "9876543210987654321098765" {
		t.Fatal("the update changed the key casing or unrelated JSON data")
	}
	if GlobalConfig.EffectiveThinkingMode() != "enabled" || GlobalConfig.EffectiveReasoningEffort() != "low" || GlobalConfig.ApiKey != "primary-fixture-key" {
		t.Fatal("the active configuration did not pick up the selected thinking mode")
	}
	if _, err := SetOperatorDeepSeekThinking("enabled", "invalid"); err == nil {
		t.Fatal("accepted an invalid reasoning effort")
	}
	if current, err := os.ReadFile(path); err != nil || string(current) != string(data) {
		t.Fatal("an invalid setting changed the profile")
	}
}

func TestOperatorDeepSeekExtensionUpdatesOnlyAuthorization(t *testing.T) {
	for _, fixture := range []struct {
		name string
		raw  string
		keep string
	}{
		{"config.yaml", "# retain operator comment\nprovider: deepseek\napi_key: primary-fixture-key\nmodel_name: deepseek-v4-flash\nDeepSeek_Tools:\n  Enabled: false\n  api_key: extension-fixture-key\n", "# retain operator comment"},
		{"config.json", `{"provider":"deepseek","api_key":"primary-fixture-key","model_name":"deepseek-v4-flash","deepseek_tools":{"enabled":false,"api_key":"extension-fixture-key"},"custom_numeric_metadata":9876543210987654321098765}`, "9876543210987654321098765"},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			viper.Reset()
			previous := GlobalConfig
			t.Cleanup(func() { GlobalConfig = previous; viper.Reset() })
			path := filepath.Join(t.TempDir(), fixture.name)
			if err := os.WriteFile(path, []byte(fixture.raw), 0600); err != nil {
				t.Fatal(err)
			}
			if err := InitConfig(path); err != nil {
				t.Fatal(err)
			}
			for _, enabled := range []bool{true, false} {
				settings, err := SetOperatorDeepSeekToolsEnabled(enabled)
				if err != nil || settings.Enabled != enabled || settings.APIKey != "extension-fixture-key" {
					t.Fatalf("unexpected operator update, enabled = %v, err = %v", enabled, err)
				}
				data, err := os.ReadFile(path)
				if err != nil || !strings.Contains(string(data), fixture.keep) {
					t.Fatalf("unrelated config changed, err = %v", err)
				}
				if err := InitConfig(path); err != nil {
					t.Fatal(err)
				}
				if GlobalConfig.DeepSeekTools != settings || GlobalConfig.ApiKey != "primary-fixture-key" || GlobalConfig.ModelName != "deepseek-v4-flash" {
					t.Fatal("persisted model or extension configuration changed unexpectedly")
				}
			}
		})
	}
}

func TestOperatorDeepSeekExtensionRequiresItsOwnSavedKey(t *testing.T) {
	path := selfConfigFixture(t)
	original, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = SetOperatorDeepSeekToolsEnabled(true); err == nil || !strings.Contains(err.Error(), "扩展 API Key") {
		t.Fatal("enabled the extension without a dedicated API key")
	}
	if current, err := os.ReadFile(path); err != nil || string(current) != string(original) {
		t.Fatal("config mutated after enable request without an extension key")
	}
}

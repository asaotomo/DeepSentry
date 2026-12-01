package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/viper"
)

func TestOperatorPrimarySettingsPreserveChainAndLiveSnapshot(t *testing.T) {
	for _, fixture := range []struct{ name, contents, retained string }{
		{"config.yaml", "# keep this comment\nprovider: deepseek\napi_key: primary-fixture-key\nmodel_name: unused-top-level\ncontext_window_tokens: 65536\nreserved_output_tokens: 8192\nmodels:\n  - id: standby\n    role: fallback\n    model_name: standby-fixture\n  - id: active\n    model_name: deepseek-v4-flash\n", "# keep this comment"},
		{"config.json", `{"provider":"deepseek","api_key":"primary-fixture-key","model_name":"unused-top-level","context_window_tokens":65536,"reserved_output_tokens":8192,"Models":[{"id":"standby","role":"fallback","model_name":"standby-fixture","metadata":9876543210987654321098765},{"id":"active","Model_Name":"deepseek-v4-flash"}]}`, "9876543210987654321098765"},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			viper.Reset()
			previous := GlobalConfig
			t.Cleanup(func() { GlobalConfig = previous; viper.Reset() })
			path := filepath.Join(t.TempDir(), fixture.name)
			if err := os.WriteFile(path, []byte(fixture.contents), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := InitConfig(path); err != nil {
				t.Fatal(err)
			}
			for _, change := range []struct{ key, value string }{{"model_name", "deepseek-flash"}, {"context_window_tokens", "0"}, {"vision_mode", "disabled"}, {"reserved_output_tokens", "4096"}, {"reserved_output_tokens", "0"}} {
				if err := SaveOperatorPrimarySetting(GlobalConfig, change.key, change.value); err != nil {
					t.Fatal(err)
				}
			}
			if current := GlobalConfig.EffectiveModels()[0]; current.ModelName != "deepseek-v4-flash" || current.ContextWindowTokens != 65_536 || current.ReservedOutputTokens != 8_192 || current.VisionMode != "auto" {
				t.Fatal("saving settings changed the current runtime")
			}
			body, err := os.ReadFile(path)
			if err != nil || !strings.Contains(string(body), fixture.retained) || (fixture.name == "config.json" && !json.Valid(body)) {
				t.Fatalf("config format or unrelated content was lost: %v", err)
			}
			if err := InitConfig(path); err != nil {
				t.Fatal(err)
			}
			models := GlobalConfig.EffectiveModels()
			if models[0].ModelName != "deepseek-flash" || models[0].ContextWindowTokens > 0 || models[0].ReservedOutputTokens > 0 || models[0].VisionMode != "disabled" {
				t.Fatal("the effective primary did not load the updated options")
			}
			if models[1].ModelName != "standby-fixture" || models[1].ContextWindowTokens != 65_536 || models[1].ReservedOutputTokens != 8_192 || GlobalConfig.ModelName != "unused-top-level" || GlobalConfig.ApiKey != "primary-fixture-key" {
				t.Fatal("other model profile options were changed")
			}
		})
	}
}

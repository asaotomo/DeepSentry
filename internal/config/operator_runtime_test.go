package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/spf13/viper"
)

func TestOperatorSnapshotAppliesLivePreferencesWithoutReplacingRunningModel(t *testing.T) {
	old := GlobalConfig
	viper.Reset()
	t.Cleanup(func() { GlobalConfig = old; viper.Reset() })
	path := filepath.Join(t.TempDir(), "config.yaml")
	const body = "provider: deepseek\napi_key: fixture-key\napi_url: https://fixture.invalid\nmodel_name: fixture\ncontext_window_tokens: 65536\nllm_timeout_sec: 60\nterminal_theme: dark\ndeepseek_tools:\n  enabled: false\n  api_key: extension-key\nmodels:\n  - id: primary\n    role: primary\n    model_name: fixture\n    balance_query:\n      enabled: true\n      interval_sec: 60\n"
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	if err := InitConfig(path); err != nil {
		t.Fatal(err)
	}
	active := GlobalConfig
	if err := SaveOperatorLLMTimeout(180); err != nil {
		t.Fatal(err)
	}
	if err := SaveOperatorTerminalTheme("light"); err != nil {
		t.Fatal(err)
	}
	if _, err := SetOperatorDeepSeekToolsEnabled(true); err != nil {
		t.Fatal(err)
	}
	if _, err := SaveOperatorBalanceSetting(active, "enabled", "false"); err != nil {
		t.Fatal(err)
	}
	if err := SaveOperatorPrimarySetting(active, "model_name", "future-fixture"); err != nil {
		t.Fatal(err)
	}
	snapshot := OperatorRuntimeSnapshot(active)
	primary := snapshot.ConfigForModel(snapshot.EffectiveModels()[0])
	if snapshot.LLMTimeoutSec != 180 || snapshot.TerminalTheme != "light" || !snapshot.DeepSeekTools.Enabled || primary.BalanceQuery.Enabled == nil || *primary.BalanceQuery.Enabled {
		t.Fatalf("saved preferences did not reach next request: %+v", snapshot)
	}
	if primary.ModelName != "fixture" || primary.ApiKey != "fixture-key" || primary.ContextWindowTokens != 65536 {
		t.Fatal("reading live preferences replaced model/credentials/context")
	}
	if GlobalConfig.LLMTimeoutSec != 60 || !*GlobalConfig.Models[0].BalanceQuery.Enabled {
		t.Fatal("snapshot mutated shared runtime config")
	}
	other := active
	other.ApiURL = "https://other.invalid"
	if got := OperatorRuntimeSnapshot(other); got.LLMTimeoutSec != 60 {
		t.Fatal("preferences crossed active profile boundary")
	}
}

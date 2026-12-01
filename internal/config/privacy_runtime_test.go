package config

import (
	"ai-edr/internal/modelservice"
	"github.com/spf13/viper"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPrivacyHotSnapshotPreservesEnvKeyAndMainModel(t *testing.T) {
	old := GlobalConfig
	viper.Reset()
	t.Cleanup(func() { GlobalConfig = old; viper.Reset() })
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", t.TempDir())
	t.Setenv("DEEPSENTRY_PRIVACY_LOCAL_AI_API_KEY", "independent-env-key")
	t.Setenv("DEEPSENTRY_DEEPSEEK_TOOLS_API_KEY", "extension-env-key")
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte("provider: deepseek\napi_key: fixture-main-key\nmodel_name: fixture\ntarget_protocol: local\nprivacy:\n  enabled: false\n  engine: rules\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := InitConfig(path); err != nil {
		t.Fatal(err)
	}
	if GlobalConfig.Privacy.LocalAI.APIKey != "independent-env-key" || GlobalConfig.DeepSeekTools.APIKey != "extension-env-key" {
		t.Fatal("nested environment key was not loaded")
	}
	out, err := ApplyOperatorConfigPatch(map[string]any{"privacy.enabled": true, "privacy.engine": "local_ai", "privacy.local_ai.provider": "ollama", "privacy.local_ai.model_name": "fixture-local-model", "privacy.local_ai.api_key": "file-key"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "file-key") || !strings.Contains(out, "无需重启") {
		t.Fatal("unsafe or cold privacy activation report")
	}
	snapshot := OperatorRuntimeSnapshot(GlobalConfig)
	if snapshot.Privacy.Engine != "local_ai" || snapshot.Privacy.LocalAI.ModelName != "fixture-local-model" || snapshot.Privacy.LocalAI.APIKey != "independent-env-key" {
		t.Fatal("privacy hot snapshot is stale or lost environment override")
	}
	if snapshot.ModelName != GlobalConfig.ModelName || snapshot.ApiKey != "fixture-main-key" {
		t.Fatal("privacy detector replaced main model")
	}
	pref, err := modelservice.LoadPrivacyPreference()
	if err != nil || !pref.Enabled {
		t.Fatal("YAML privacy enablement ignored", err)
	}
	if err := modelservice.SavePrivacyPreference(false); err != nil {
		t.Fatal(err)
	}
	pref, err = modelservice.LoadPrivacyPreference()
	if err != nil || pref.Enabled {
		t.Fatal("privacy toggle disagrees with YAML", err)
	}
}

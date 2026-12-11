package main

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"ai-edr/internal/config"

	"github.com/spf13/viper"
)

func TestWizardSaveValidatesBeforeWritingOrPreparingPrivacy(t *testing.T) {
	path, original := setupWizardSaveTest(t)
	before := config.GlobalConfig
	viper.Set("api_url", "file:///invalid-model")
	viper.Set("privacy.enabled", true)
	prepared := false
	if err := saveWizardConfig(func() error { prepared = true; return nil }); err == nil {
		t.Fatal("invalid model address was accepted")
	}
	if prepared {
		t.Fatal("privacy preparation ran before configuration validation")
	}
	assertWizardSaveUnchanged(t, path, original, before)
}

func TestWizardSavePreparationFailurePreservesSavedAndRunningConfig(t *testing.T) {
	path, original := setupWizardSaveTest(t)
	before := config.GlobalConfig
	viper.Set("model_name", "draft-model")
	viper.Set("privacy.enabled", true)
	want := errors.New("privacy rules unavailable")
	if err := saveWizardConfig(func() error { return want }); !errors.Is(err, want) {
		t.Fatalf("save error = %v, want preparation failure", err)
	}
	assertWizardSaveUnchanged(t, path, original, before)
}

func TestWizardSaveWriteFailureDoesNotActivateDraft(t *testing.T) {
	path, original := setupWizardSaveTest(t)
	before := config.GlobalConfig
	viper.Set("model_name", "draft-model")
	viper.Set("privacy.enabled", true)
	// A directory is unwritable as a config file even when tests run as root.
	viper.SetConfigFile(t.TempDir())
	if err := saveWizardConfig(nil); err == nil {
		t.Fatal("saving to a directory succeeded")
	}
	assertWizardSaveUnchanged(t, path, original, before)
}

func TestWizardSaveActivatesAndPersistsTheSamePrivacyChoice(t *testing.T) {
	path, _ := setupWizardSaveTest(t)
	viper.Set("model_name", "new-model")
	viper.Set("privacy.enabled", true)
	if err := saveWizardConfig(nil); err != nil {
		t.Fatal(err)
	}
	if config.GlobalConfig.ModelName != "new-model" || config.GlobalConfig.Privacy.Enabled == nil || !*config.GlobalConfig.Privacy.Enabled {
		t.Fatal("saved draft was not activated")
	}
	if err := config.InitConfig(path); err != nil {
		t.Fatal(err)
	}
	if config.GlobalConfig.ModelName != "new-model" || config.GlobalConfig.Privacy.Enabled == nil || !*config.GlobalConfig.Privacy.Enabled {
		t.Fatal("reload did not preserve the saved draft")
	}
}

func TestFirstWizardSaveRecordsConfigPathForChatChild(t *testing.T) {
	before := config.GlobalConfig
	viper.Reset()
	t.Cleanup(func() { viper.Reset(); config.GlobalConfig = before })
	t.Chdir(t.TempDir())
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", t.TempDir())
	var notFound viper.ConfigFileNotFoundError
	if err := config.InitConfig(""); !errors.As(err, &notFound) {
		t.Fatalf("first run should enter the wizard, got %v", err)
	}
	viper.Set("provider", "custom")
	viper.Set("api_protocol", "openai_chat")
	viper.Set("api_url", "http://127.0.0.1:11434/v1")
	viper.Set("model_name", "first-run-model")
	if err := saveWizardConfig(nil); err != nil {
		t.Fatal(err)
	}
	path := viper.ConfigFileUsed()
	if path == "" {
		t.Fatal("saved config path is empty; /connect would pass the working directory to --chat -c")
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		t.Fatalf("saved config path must be a regular file: %q, %v", path, err)
	}
	// A chat child starts with a fresh Viper and must load the saved file via -c.
	viper.Reset()
	if err := config.InitConfig(path); err != nil {
		t.Fatalf("chat child could not load the first-run config: %v", err)
	}
	if config.GlobalConfig.ModelName != "first-run-model" {
		t.Fatal("chat child loaded a different model configuration")
	}
}

func setupWizardSaveTest(t *testing.T) (string, []byte) {
	t.Helper()
	before := config.GlobalConfig
	viper.Reset()
	t.Cleanup(func() { viper.Reset(); config.GlobalConfig = before })
	path := filepath.Join(t.TempDir(), "config.yaml")
	original := []byte("provider: custom\napi_protocol: openai_chat\napi_url: http://127.0.0.1:11434/v1\nmodel_name: saved-model\nprivacy:\n  enabled: false\n")
	if err := os.WriteFile(path, original, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := config.InitConfig(path); err != nil {
		t.Fatal(err)
	}
	return path, original
}

func assertWizardSaveUnchanged(t *testing.T, path string, original []byte, before config.Config) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil || string(data) != string(original) {
		t.Fatal("failed save changed the original file")
	}
	if !reflect.DeepEqual(config.GlobalConfig, before) {
		t.Fatal("failed save activated the draft configuration")
	}
}

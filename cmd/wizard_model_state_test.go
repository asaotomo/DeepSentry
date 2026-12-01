package main

import (
	"errors"
	"reflect"
	"testing"

	"ai-edr/internal/config"
	"github.com/spf13/viper"
)

func TestWizardModelListUpdatesActualPrimaryAndPreservesFallbackInheritance(t *testing.T) {
	for _, role := range []string{"primary", ""} {
		t.Run("role="+role, func(t *testing.T) {
			path, _ := setupWizardSaveTest(t)
			viper.Set("context_window_tokens", 65536)
			viper.Set("api_key", "fallback-inherited-key")
			viper.Set("models", []config.ModelConfig{
				{ID: "standby", Role: "fallback", ModelName: "standby-model"},
				{ID: "active", Role: role, Provider: "lmstudio", APIURL: "http://127.0.0.1:1234/v1", APIKey: "old-primary-key", ModelName: "old-primary"},
			})
			var saved config.Config
			if err := viper.Unmarshal(&saved); err != nil {
				t.Fatal(err)
			}
			beforeFallback := saved.EffectiveModels()[1]
			beforeFallback.APIURL = saved.ConfigForModel(beforeFallback).ApiURL
			if wizardProviderID(wizardDefaultProvider(saved.EffectiveModels()[0].Provider)) != "lmstudio" {
				t.Fatal("wizard default ignored the actual primary provider")
			}
			for key, value := range map[string]any{"provider": "custom", "api_protocol": "openai_chat", "api_url": "http://127.0.0.1:2345/v1", "api_key": "new-primary-key", "model_name": "new-primary", "context_window_tokens": 0, "model_profile": "balanced", "vision_mode": "disabled"} {
				wizardSet(key, value)
			}
			if err := stageWizardModelSelection(saved); err != nil {
				t.Fatal(err)
			}
			if err := saveWizardConfig(nil); err != nil {
				t.Fatal(err)
			}
			if err := config.InitConfig(path); err != nil {
				t.Fatal(err)
			}
			models := config.GlobalConfig.EffectiveModels()
			primary := models[0]
			if primary.ID != "active" || primary.Provider != "custom" || primary.APIKey != "new-primary-key" || primary.ModelName != "new-primary" || primary.ContextWindowTokens > 0 || primary.ModelProfile != "balanced" || primary.VisionMode != "disabled" {
				t.Fatal("saved selections did not reach the effective primary")
			}
			if !reflect.DeepEqual(models[1], beforeFallback) || config.GlobalConfig.Models[0].ID != "standby" {
				t.Fatal("editing the primary changed a fallback or reordered the model list")
			}
			if config.GlobalConfig.ApiKey != saved.ApiKey || config.GlobalConfig.ContextWindowTokens != saved.ContextWindowTokens {
				t.Fatal("editing the primary changed shared inheritance defaults")
			}
		})
	}
}

func TestCancelModelListDraftRestoresRootAndList(t *testing.T) {
	path, original := setupWizardSaveTest(t)
	models := []config.ModelConfig{{ID: "active", Role: "primary", ModelName: "original-primary"}}
	viper.Set("models", models)
	var saved config.Config
	if err := viper.Unmarshal(&saved); err != nil {
		t.Fatal(err)
	}
	before := config.GlobalConfig
	err := runWizardNavigation(func() error {
		wizardSet("model_name", "draft-primary")
		wizardSet("api_key", "draft-key")
		if err := stageWizardModelSelection(saved); err != nil {
			return err
		}
		return errWizardExit
	})
	if !errors.Is(err, errWizardExit) {
		t.Fatal(err)
	}
	var after config.Config
	if err := viper.Unmarshal(&after); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(saved, after) {
		t.Fatal("canceled model-list edit changed the staged configuration")
	}
	assertWizardSaveUnchanged(t, path, original, before)
}

func TestLegacySSHProfileDefaultsToRemoteInWizard(t *testing.T) {
	viper.Reset()
	t.Cleanup(viper.Reset)
	viper.Set("ssh_host", "192.0.2.7:22")
	if wizardDefaultMode() != "single" {
		t.Fatal("legacy SSH profile defaulted to local and would clear its target")
	}
	viper.Set("target_protocol", "local")
	if wizardDefaultMode() != "local" {
		t.Fatal("explicit local mode was overridden by stale SSH fields")
	}
}

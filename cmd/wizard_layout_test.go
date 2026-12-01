package main

import (
	"strings"
	"testing"

	"github.com/spf13/viper"
)

func TestWizardMenuOrderDoesNotChangeSavedOptionValues(t *testing.T) {
	for _, options := range [][]wizardOption{wizardModes, wizardProtocols, wizardAPIProtocols, wizardThemes, wizardThinkingModes} {
		reordered := append([]wizardOption(nil), options...)
		for i, j := 0, len(reordered)-1; i < j; i, j = i+1, j-1 {
			reordered[i], reordered[j] = reordered[j], reordered[i]
		}
		seen := map[string]bool{}
		for _, option := range options {
			if option.Value == "" || option.Note == "" || seen[option.Value] {
				t.Fatal("wizard choice lacks identity or explanation")
			}
			seen[option.Value] = true
			value, ok := wizardOptionValue(reordered, option.label())
			if !ok || value != option.Value || strings.Contains(value, "（") {
				t.Fatalf("reordered label changed config value for %s", option.Value)
			}
		}
	}
}

func TestWizardDefaultsPreserveTheExistingManagementModeAndProvider(t *testing.T) {
	viper.Reset()
	t.Cleanup(viper.Reset)
	if wizardDefaultMode() != "local" {
		t.Fatal("new profile default is not local")
	}
	viper.Set("target_protocol", "console")
	if wizardDefaultMode() != "single" {
		t.Fatal("saved console profile lost its management mode")
	}
	viper.Set("targets", []map[string]string{{"name": "host-a", "host": "192.0.2.7"}})
	if wizardDefaultMode() != "fleet" {
		t.Fatal("saved fleet profile lost its management mode")
	}
	viper.Set("provider", "lmstudio")
	if wizardProviderID(wizardDefaultProvider(viper.GetString("provider"))) != "lmstudio" {
		t.Fatal("initialization would silently change the saved provider")
	}
	viper.Set("provider", "custom")
	if wizardProviderID(wizardDefaultProvider(viper.GetString("provider"))) != "custom" {
		t.Fatal("custom provider did not remain selected")
	}
}

func TestWizardSummaryDoesNotPrintCredentials(t *testing.T) {
	viper.Reset()
	t.Cleanup(viper.Reset)
	viper.Set("provider", "deepseek")
	viper.Set("model_name", "fixture")
	viper.Set("api_key", "private-main-key")
	viper.Set("deepseek_tools.api_key", "private-extension-key")
	viper.Set("search.enabled", true)
	viper.Set("deepseek_tools.enabled", false)
	output := captureStdout(func() { showWizardSummary("local") })
	for _, secret := range []string{"private-main-key", "private-extension-key"} {
		if strings.Contains(output, secret) {
			t.Fatal("summary exposed credentials")
		}
	}
	if !strings.Contains(output, "联网搜索：开启") || !strings.Contains(output, "DeepSeek 扩展：关闭") {
		t.Fatal("summary did not reflect feature choices")
	}
}

func TestWizardTargetCountRejectsInvalidValuesInsteadOfClamping(t *testing.T) {
	for _, value := range []string{"0", "101", "abc", "-1"} {
		if validateWizardTargetCount(value) == nil {
			t.Fatalf("invalid target count accepted: %s", value)
		}
	}
	for _, value := range []string{"1", "100"} {
		if err := validateWizardTargetCount(value); err != nil {
			t.Fatal(err)
		}
	}
}

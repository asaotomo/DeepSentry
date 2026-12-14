package config

import (
	"slices"
	"strings"
	"testing"

	"github.com/spf13/viper"
)

func TestPartialProfileUsesSelectedProvider(t *testing.T) {
	for _, tc := range []struct{ provider, model, url string }{
		{"openai", "gpt-6.3-astra", "https://api.openai.com/v1/responses"},
		{"anthropic", "claude-opus-5-5", "https://api.anthropic.com/v1/messages"},
		{"google", "gemini-4-hydrogen", "https://generativelanguage.googleapis.com/v1beta/openai/chat/completions"},
		{"tencent_hy", "hy4", "https://tokenhub.tencentmaas.com/v1/chat/completions"},
		{"", "deepseek-flash", "https://api.deepseek.com/chat/completions"},
	} {
		reader := viper.New()
		setReaderDefaults(reader)
		if tc.provider != "" {
			reader.Set("provider", tc.provider)
		}
		var cfg Config
		if err := reader.Unmarshal(&cfg); err != nil {
			t.Fatal(err)
		}
		ApplyProviderDefaults(&cfg)
		if cfg.ModelName != tc.model || cfg.ApiURL != tc.url {
			t.Errorf("%s defaults: %s %s", tc.provider, cfg.ModelName, cfg.ApiURL)
		}
	}
}

func TestOfflineModelSuggestionsAreCurrentAndDistinct(t *testing.T) {
	for _, p := range AllProviders {
		provider := string(p.ID)
		ids := ProviderModelSuggestions(provider)
		if IsLocalProvider(provider) || p.ID == ProviderOpenRouter {
			if len(ids) != 0 || p.Model != "" {
				t.Errorf("guessed model for %s: %v", provider, ids)
			}
			continue
		}
		if len(ids) == 0 || ids[0] != p.Model || !slices.Equal(ids, ProviderModelSuggestions(CanonicalProviderID(provider))) {
			t.Fatalf("default and suggestions differ for %s: %v", provider, ids)
		}
		for i, id := range ids {
			if id == "" || slices.Contains(ids[:i], id) || strings.Contains(id, "expires-on") || id == "hy4-preview" {
				t.Fatalf("invalid entry for %s: %v", provider, ids)
			}
			if i > 0 {
				if _, ok := FindModelPreset(provider, id); !ok {
					t.Errorf("no metadata for %s", id)
				}
			}
		}
	}
}

func TestNewModelCapabilitiesAndPinnedDeployments(t *testing.T) {
	for _, tc := range []struct {
		provider, name    string
		window, maxOutput int
	}{
		{"openai", "gpt-6.3-astra", 1_050_000, 128_000},
		{"anthropic", "claude-haiku-5-5", 1_000_000, 128_000},
		{"anthropic", "claude-sonnet-5-5", 1_000_000, 128_000},
		{"anthropic", "claude-fable-5-2", 1_000_000, 128_000},
		{"google", "gemini-4-carbon", 1_048_576, 65_536},
		{"google", "gemini-4-neon", 1_048_576, 65_536},
		{"google", "gemini-4-hydrogen", 1_048_576, 65_536},
		{"minimax", "MiniMax-M4", 1_000_000, 0},
		{"minimax", "MiniMax-M3.1-Flash", 1_000_000, 0},
		{"glm", "glm-5.4", 1_000_000, 128_000},
		{"tencent_hy", "hy4-flash", 1_000_000, 64_000},
		{"qwen", "qwen4-max", 1_000_000, 131_072},
	} {
		caps := (Config{Provider: tc.provider, ModelName: tc.name}).EffectiveModelCapabilities()
		if !caps.SupportsVision || caps.ContextWindowTokens != tc.window || tc.maxOutput != 0 && caps.MaxOutputTokens != tc.maxOutput {
			t.Errorf("%s capabilities: %+v", tc.name, caps)
		}
	}
	for _, provider := range []string{"custom", "deepseek", "ollama"} {
		cfg := Config{Provider: provider, ApiURL: "https://proxy.example/v1", ModelName: "DeepSeek-V4.1-Flash"}
		ApplyProviderDefaults(&cfg)
		if cfg.ModelName != "DeepSeek-V4.1-Flash" {
			t.Errorf("renamed %s deployment to %s", provider, cfg.ModelName)
		}
	}
}

func TestModelChainUsesProviderDefaultsAndIsolatesKeys(t *testing.T) {
	cfg := Config{Provider: "openai", ApiKey: "fixture", Models: []ModelConfig{
		{Role: "primary", ModelName: "pinned"},
		{Role: "fallback", Provider: "anthropic"},
		{Role: "fallback", Provider: "qwen", APIKey: "own-key"},
		{Role: "fallback", APIURL: "https://gateway.example/v1", ModelName: "backup"},
		{Role: "fallback", APIURL: "https://api.openai.com/alternative/v1", ModelName: "alternate"},
	}}
	ApplyProviderDefaults(&cfg)
	models := cfg.EffectiveModels()
	if models[0].ModelName != "pinned" || models[0].APIKey != "fixture" || models[4].APIKey != "fixture" {
		t.Fatal("same-origin inheritance failed")
	}
	other := cfg.ConfigForModel(models[1])
	if other.APIProtocol != ProtocolAnthropicMessages || other.ApiURL != "https://api.anthropic.com/v1/messages" || other.ModelName != "claude-opus-5-5" || other.ApiKey != "" {
		t.Fatal("cross-provider fallback inherited the primary connection")
	}
	if models[2].APIKey != "own-key" || models[2].ModelName != "qwen4-max" || models[3].APIKey != "" {
		t.Fatal("unexpected cross-origin key reuse or model override")
	}
}

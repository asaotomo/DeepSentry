package config

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"ai-edr/internal/modelservice"
)

func TestLiveCatalogComplementsOnlyAutomaticPrimarySettings(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.Method != http.MethodGet || r.URL.Path != "/account/v1/models" || r.Header.Get("Authorization") != "Bearer primary-fixture-key" {
			t.Error("catalog must use the configured primary origin, route and credential")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		_, _ = w.Write([]byte(`{"data":[{"id":"deployment-vision","max_input_tokens":98304,"max_output_tokens":4096,"input_modalities":["text"]}]}`))
	}))
	t.Cleanup(server.Close)
	cfg := Config{
		Provider: "custom", ModelName: "old-top-level",
		Models: []ModelConfig{
			{Role: "primary", Provider: "custom", APIURL: server.URL + "/account/v1", APIKey: "primary-fixture-key", ModelName: "deployment-vision"},
			{Role: "fallback", Provider: "custom", APIURL: server.URL + "/account/v1", APIKey: "fallback-fixture-key", ModelName: "deployment-vision"},
		},
	}
	if err := cfg.RefreshPrimaryCatalog(t.Context()); err != nil {
		t.Fatal(err)
	}
	primary := cfg.EffectiveModelCapabilities()
	if primary.ContextWindowTokens != 98_304 || primary.DetectionSource != "live-catalog" || primary.SupportsVision || primary.VisionSource != "live-catalog" {
		t.Fatalf("automatic settings did not use the live metadata: %+v", primary)
	}
	if primary.MaxInputTokens != 98_304 || primary.MaxOutputTokens != 4_096 || primary.ReservedOutputTokens != 4_096 {
		t.Fatalf("token limits were not applied: %+v", primary)
	}
	if got := cfg.ModelDisplayInfo(); !strings.Contains(got, "deployment-vision · ctx≈98.3K[实时模型目录]") {
		t.Fatalf("wrong primary in the model display: %q", got)
	}
	fallback := cfg.ConfigForModel(cfg.EffectiveModels()[1]).EffectiveModelCapabilities()
	if fallback.DetectionSource == "live-catalog" || fallback.VisionSource == "live-catalog" || fallback.MaxInputTokens != 0 || fallback.MaxOutputTokens != 0 || cfg.Models[0].ContextWindowTokens != 0 || cfg.Models[0].VisionMode != "" {
		t.Fatal("the fetched metadata escaped its endpoint or changed a saved preference")
	}
	cfg.Models[0].ContextWindowTokens = 32_768
	cfg.Models[0].VisionMode = "enabled"
	if err := cfg.RefreshPrimaryCatalog(t.Context()); err != nil {
		t.Fatal(err)
	}
	primary = cfg.EffectiveModelCapabilities()
	if requests.Load() != 1 || primary.ContextWindowTokens != 32_768 || primary.DetectionSource != "config" || !primary.SupportsVision || primary.VisionSource != "config" {
		t.Fatalf("explicit settings were overridden or fetched again: %+v", primary)
	}
}

func TestPrimaryObservationUpdatesHardLimitsWithManualWindowAndVision(t *testing.T) {
	cfg := Config{
		Provider: "openai", ModelName: "gpt-6.2-sol", ApiURL: "https://api.openai.com/v1",
		ContextWindowTokens: 131_072, ContextUtilization: 0.9, ReservedOutputTokens: 16_384, VisionMode: "disabled",
	}
	observed := cfg
	observed.ApplyPrimaryCatalogModel(modelservice.Model{
		ID: cfg.ModelName, ContextWindow: 262_144, MaxInputTokens: 30_000, MaxOutputTokens: 2_048,
		InputModalities: []string{"text", "image"},
	})
	updated, ok := cfg.WithPrimaryCatalogObservation(observed)
	caps := updated.EffectiveModelCapabilities()
	if !ok || caps.ContextWindowTokens != 131_072 || caps.SupportsVision || caps.ReservedOutputTokens != 2_048 {
		t.Fatalf("catalog limits did not complement explicit settings: %+v", caps)
	}
	if got := caps.HistoryBudgetTokens(1_000); got != 29_000 {
		t.Fatalf("budget used %d input tokens after accounting for overhead", got)
	}
	if cfg.ReservedOutputTokens != 16_384 || updated.ReservedOutputTokens != 16_384 {
		t.Fatal("catalog observation changed the stored output budget")
	}
}

func TestLlamaCPPUsesSelectedRuntimeContextAndVision(t *testing.T) {
	var propsRequests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer local-catalog-fixture" {
			t.Error("the configured server credential was not used")
		}
		switch r.URL.Path {
		case "/runtime/v1/models":
			_, _ = w.Write([]byte(`{"data":[{"id":"served/text","aliases":["local-instance"],"meta":{"n_ctx_train":131072},"architecture":{"input_modalities":["text","image"]}}]}`))
		case "/runtime/props":
			propsRequests.Add(1)
			if r.Method != http.MethodGet || r.URL.Query().Get("model") != "served/text" || r.URL.Query().Get("autoload") != "false" {
				t.Error("runtime lookup must use the exact catalog model without autoloading")
			}
			_, _ = w.Write([]byte(`{"default_generation_settings":{"n_ctx":12288},"modalities":{"vision":false}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	cfg := Config{Provider: "llamacpp", ApiURL: server.URL + "/runtime/v1", ApiKey: "local-catalog-fixture", ModelName: "local-instance"}
	if err := cfg.RefreshPrimaryCatalog(t.Context()); err != nil {
		t.Fatal(err)
	}
	if caps := cfg.EffectiveModelCapabilities(); caps.ContextWindowTokens != 12_288 || caps.SupportsVision || caps.VisionSource != "local-runtime" || propsRequests.Load() != 1 {
		t.Fatalf("runtime context or modality was not applied: %+v", caps)
	}
	cfg.ContextWindowTokens, cfg.VisionMode = 32_768, "enabled"
	if caps := cfg.EffectiveModelCapabilities(); caps.ContextWindowTokens != 32_768 || !caps.SupportsVision {
		t.Fatalf("runtime metadata overrode explicit settings: %+v", caps)
	}
}

func TestPrimaryObservationUsesCurrentEndpointAndLoadedContext(t *testing.T) {
	base := Config{Provider: "lmstudio", ApiURL: "http://127.0.0.1:1234/v1", ApiKey: "primary-account", ModelName: "current"}
	observed := base
	observed.ApplyPrimaryCatalogModel(modelservice.Model{ID: "current", ContextWindow: 131072, ConfiguredContext: 16384, InputModalities: []string{"text", "image"}})
	updated, ok := base.WithPrimaryCatalogObservation(observed)
	if caps := updated.EffectiveModelCapabilities(); !ok || caps.ContextWindowTokens != 16384 || !caps.SupportsVision || caps.DetectionSource != "local-runtime" {
		t.Fatalf("no matching runtime metadata: %+v", caps)
	}
	manual := base
	manual.ContextWindowTokens, manual.VisionMode = 32768, "disabled"
	updated, ok = manual.WithPrimaryCatalogObservation(observed)
	if caps := updated.EffectiveModelCapabilities(); !ok || caps.ContextWindowTokens != 32768 || caps.SupportsVision {
		t.Fatalf("metadata overrode manual settings: %+v", caps)
	}
	other := base
	other.ApiKey = "different-account"
	if _, ok := other.WithPrimaryCatalogObservation(observed); ok {
		t.Fatal("metadata from a different account was accepted")
	}
}

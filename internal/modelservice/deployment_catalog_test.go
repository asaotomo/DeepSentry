package modelservice

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestWizardCatalogAddressPreservesConfiguredOrigin(t *testing.T) {
	for _, tc := range []struct{ provider, protocol, input, kind, base string }{
		{"deepseek", "auto", "https://api.deepseek.com/chat/completions", "deepseek", "https://api.deepseek.com"},
		{"deepseek", "anthropic_messages", "https://api.deepseek.com/anthropic/v1/messages", "deepseek", "https://api.deepseek.com"},
		{"google", "auto", "https://generativelanguage.googleapis.com/v1beta/openai/chat/completions", "gemini", "https://generativelanguage.googleapis.com/v1beta"},
		{"xai", "auto", "https://us.api.x.ai/v1/responses", "xai", "https://us.api.x.ai/v1"},
		{"grok", "auto", "https://api.x.ai/v1/chat/completions", "xai", "https://api.x.ai/v1"},
		{"grok", "openai_chat", "https://proxy.example.test/app/v1/chat/completions", "compatible", "https://proxy.example.test/app/v1"},
		{"custom", "openai_responses", "https://us.api.x.ai/v1/responses", "xai", "https://us.api.x.ai/v1"},
		{"openrouter", "auto", "https://openrouter.ai/api/v1/chat/completions", "openrouter", "https://openrouter.ai/api/v1"},
		{"custom", "openai_responses", "https://eu.openrouter.ai/api/v1/responses", "openrouter", "https://eu.openrouter.ai/api/v1"},
		{"openrouter", "openai_chat", "https://proxy.example.test/app/v1/chat/completions", "compatible", "https://proxy.example.test/app/v1"},
		{"anthropic", "auto", "https://api.anthropic.com/v1/messages", "anthropic", "https://api.anthropic.com/v1"},
		{"google", "openai_chat", "https://models.example.test/company/v1/chat/completions", "compatible", "https://models.example.test/company/v1"},
	} {
		kind, base, err := deploymentCatalogAddress(tc.provider, tc.protocol, tc.input)
		if err != nil || kind != tc.kind || base != tc.base {
			t.Errorf("%s got %q %q %v", tc.input, kind, base, err)
		}
	}
	for _, endpoint := range []string{"https://a:b@models.example.test/v1", "https://models.example.test/v1?key=fixture"} {
		if _, _, err := deploymentCatalogAddress("custom", "auto", endpoint); err == nil || strings.Contains(err.Error(), "fixture") {
			t.Fatalf("expected safe validation failure: %v", err)
		}
	}
}

type catalogExchange func(*http.Request) (*http.Response, error)

func (f catalogExchange) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestOpenRouterCatalogUsesConfiguredRegionAndAccount(t *testing.T) {
	for _, tc := range []struct {
		name, key, path string
		status          int
	}{
		{"account directory", "catalog-fixture", "/api/v1/models/user", http.StatusOK},
		{"public directory", "", "/api/v1/models", http.StatusOK},
		{"rejected credential", "catalog-fixture", "/api/v1/models/user", http.StatusUnauthorized},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			transport := catalogExchange(func(r *http.Request) (*http.Response, error) {
				calls++
				var authorization string
				if tc.key != "" {
					authorization = "Bearer " + tc.key
				}
				if r.Method != http.MethodGet || r.URL.Scheme != "https" || r.URL.Host != "eu.openrouter.ai" || r.URL.Path != tc.path || r.Header.Get("Authorization") != authorization {
					t.Fatal("expected a GET to the selected regional catalog with its account credential")
				}
				w := httptest.NewRecorder()
				w.WriteHeader(tc.status)
				fmt.Fprint(w, `{"data":[{"id":"maker/vision","context_length":131072,"architecture":{"input_modalities":["text","image"],"output_modalities":["text"]},"top_provider":{"max_completion_tokens":8192}}]}`)
				return w.Result(), nil
			})
			models, err := ListDeploymentModels(t.Context(), "openrouter", "openai_chat", "https://eu.openrouter.ai/api/v1/chat/completions", tc.key, transport)
			if calls != 1 {
				t.Fatalf("got %d directory calls, want one", calls)
			}
			if tc.status != http.StatusOK {
				if err == nil || len(models) != 0 || strings.Contains(err.Error(), tc.key) {
					t.Fatal("authentication failures must not return an unfiltered catalog or expose the key")
				}
				return
			}
			if err != nil || len(models) != 1 || models[0].ID != "maker/vision" || models[0].ContextWindow != 131_072 || models[0].MaxOutputTokens != 8_192 || CatalogVisionMode(models[0]) != "enabled" {
				t.Fatalf("unexpected OpenRouter catalog = %#v, error = %v", models, err)
			}
		})
	}
}

func TestXAICatalogEnrichesLegacyProviderWithinItsRegion(t *testing.T) {
	transport := catalogExchange(func(r *http.Request) (*http.Response, error) {
		if r.Method != http.MethodGet || r.URL.Scheme != "https" || r.URL.Host != "us.api.x.ai" || r.Header.Get("Authorization") != "Bearer xai-fixture" {
			return nil, fmt.Errorf("unexpected xAI catalog destination or authentication")
		}
		w := httptest.NewRecorder()
		switch r.URL.Path {
		case "/v1/language-models":
			fmt.Fprint(w, `{"models":[{"id":"grok-region","input_modalities":["text","image"]}]}`)
		case "/v1/models":
			fmt.Fprint(w, `{"data":[{"id":"grok-region-revision","aliases":["grok-region"],"context_length":500000}]}`)
		default:
			return nil, fmt.Errorf("unexpected xAI catalog path")
		}
		return w.Result(), nil
	})
	models, err := ListDeploymentModels(t.Context(), "grok", "openai_chat", "https://us.api.x.ai/v1/chat/completions", "xai-fixture", transport)
	if err != nil || len(models) != 1 || models[0].ID != "grok-region" || models[0].ContextWindow != 500_000 || CatalogVisionMode(models[0]) != "enabled" {
		t.Fatalf("regional Grok catalog = %#v, error = %v", models, err)
	}
}

func TestWizardCatalogReadsAccountIDsAndDoesNotInventCapabilities(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/workspace/v1/models" || r.Header.Get("Authorization") != "Bearer fixture" {
			t.Error("expected a read-only query to the configured endpoint using its credential")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		fmt.Fprint(w, `{"data":[{"id":"current-vision","context_window":131072,"input_modalities":["text","image"],"output_modalities":["text"]},{"id":"private-id"},{"id":"private-id"},{"id":"bad\u001b[0m"}]}`)
	}))
	t.Cleanup(server.Close)
	models, err := ListDeploymentModels(t.Context(), "custom", "openai_chat", server.URL+"/workspace/v1/chat/completions", "fixture", nil)
	if err != nil || len(models) != 2 || models[0].ID != "current-vision" || models[1].ID != "private-id" {
		t.Fatalf("catalog = %#v, err = %v", models, err)
	}
	if got := CatalogSummary(models[0]); !strings.Contains(got, "上下文 131072 tokens") || !strings.Contains(got, "输入 text, image") || CatalogVisionMode(models[0]) != "enabled" {
		t.Errorf("selected model metadata = %q", got)
	}
	if got := CatalogSummary(models[1]); !strings.Contains(got, "上下文未报告") || CatalogVisionMode(models[1]) != "auto" {
		t.Errorf("unknown metadata = %q", got)
	}
	if got := CatalogVisionMode(Model{InputModalities: []string{"text"}}); got != "disabled" {
		t.Errorf("text-only metadata = %q", got)
	}
}

func TestFindCatalogModelDistinguishesIDsFromAmbiguousAliases(t *testing.T) {
	models := []Model{
		{ID: "original", Aliases: []string{"migration", "specific"}},
		{ID: "specific", Aliases: []string{"migration"}},
	}
	if model, ok := FindCatalogModel(models, "specific"); !ok || model.ID != "specific" {
		t.Fatalf("exact ID must win over the alias, got %#v (%v)", model, ok)
	}
	if model, ok := FindCatalogModel(models, "migration"); ok || model.ID != "" {
		t.Fatalf("ambiguous alias returned metadata: %#v (%v)", model, ok)
	}
}

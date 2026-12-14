package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"

	"ai-edr/internal/config"
	"ai-edr/internal/modelservice"
)

func wizardCatalogFixture(t *testing.T, provider string, status int, body string) config.Config {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := "/v1/models"
		if provider == "lmstudio" {
			path = "/api/v1/models"
		}
		if r.Method != http.MethodGet || r.URL.Path != path || r.Header.Get("Authorization") != "" {
			t.Errorf("unexpected request to model catalog: %s %s", r.Method, r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		fmt.Fprint(w, body)
	}))
	t.Cleanup(server.Close)
	return config.Config{Provider: provider, ApiURL: server.URL + "/v1"}
}

func TestWizardModelPromptKeepsUnlistedDeployment(t *testing.T) {
	for _, provider := range []string{"custom", "openai", "ollama"} {
		t.Run(provider, func(t *testing.T) {
			request := wizardCatalogFixture(t, provider, 200, `{"data":[{"id":"only-listed"}]}`)
			prompt, _, hint := wizardModelPrompt(t.Context(), request, "preset", "my/deployment:12b")
			if prompt.Default != "my/deployment:12b" || !strings.Contains(hint, "回车保留") {
				t.Fatalf("saved deployment lost: %q %q", prompt.Default, hint)
			}
			if got := prompt.Suggest(""); !slices.Equal(got, []string{"only-listed"}) {
				t.Fatalf("non-catalog IDs shown as available: %v", got)
			}
			fresh, _, _ := wizardModelPrompt(t.Context(), request, "preset", "")
			if fresh.Default != "only-listed" {
				t.Fatalf("fresh setup should offer the only listed ID: %q", fresh.Default)
			}
		})
	}
}

func TestWizardModelPromptRanksListedIDsAndResolvesSavedAlias(t *testing.T) {
	recommended := config.ProviderModelSuggestions("openai")
	if len(recommended) < 2 {
		t.Fatal("test requires two built-in suggestions")
	}
	body := fmt.Sprintf(`{"data":[{"id":"Other"},{"id":%q},{"id":"other"},{"id":%q},{"id":"deployed","aliases":["my-alias"],"context_length":65536}]}`, recommended[1], recommended[0])
	request := wizardCatalogFixture(t, "openai", 200, body)
	prompt, catalog, hint := wizardModelPrompt(t.Context(), request, recommended[0], "my-alias")
	if prompt.Default != "my-alias" || strings.Contains(hint, "未在目录") {
		t.Fatalf("alias not recognized: %q %q", prompt.Default, hint)
	}
	if model, ok := modelservice.FindCatalogModel(catalog, prompt.Default); !ok || model.ContextWindow != 65536 {
		t.Fatal("saved alias lost catalog metadata")
	}
	want := []string{"deployed", recommended[0], recommended[1], "Other", "other"}
	if got := prompt.Suggest(""); !slices.Equal(got, want) {
		t.Fatalf("ranked IDs %v, want %v", got, want)
	}
	if got := prompt.Suggest("  OTHER "); !slices.Equal(got, []string{"Other", "other"}) {
		t.Fatalf("case-sensitive IDs should remain distinct: %v", got)
	}
	fresh, _, _ := wizardModelPrompt(t.Context(), request, "not-listed", "")
	if fresh.Default != "" {
		t.Fatalf("multiple choices should require selection when preset is absent: %q", fresh.Default)
	}
}

func TestWizardModelPromptCatalogFallback(t *testing.T) {
	recommended := config.ProviderModelSuggestions("openai")
	request := wizardCatalogFixture(t, "openai", http.StatusUnauthorized, "untrusted response")
	prompt, _, hint := wizardModelPrompt(t.Context(), request, recommended[0], "my-deployment")
	if prompt.Default != "my-deployment" || !slices.Equal(prompt.Suggest(""), recommended) {
		t.Fatal("offline recommendations displaced the saved ID or lost the built-in list")
	}
	if !strings.Contains(hint, "内置候选") || !strings.Contains(hint, "401") || strings.Contains(hint, "untrusted") {
		t.Fatalf("misleading failure hint: %q", hint)
	}
	for _, provider := range []string{"custom", "ollama", "lmstudio"} {
		t.Run(provider, func(t *testing.T) {
			request := wizardCatalogFixture(t, provider, 200, `{"data":[],"models":[]}`)
			preset := ""
			if config.IsLocalProvider(provider) {
				preset = "not-installed"
			}
			prompt, _, hint := wizardModelPrompt(t.Context(), request, preset, "")
			if prompt.Default != "" || prompt.Suggest != nil || !strings.Contains(hint, "手动填写") {
				t.Fatalf("empty catalog should allow manual entry without invented defaults: %q %q", prompt.Default, hint)
			}
		})
	}
}

func TestWizardModelPromptPrivateEndpointAndManualInput(t *testing.T) {
	err := &url.Error{Op: "Get", URL: "http://private-endpoint", Err: context.Canceled}
	if strings.Contains(wizardModelCatalogHint(err), "private-endpoint") {
		t.Fatal("failed request exposed the local endpoint")
	}
	for _, id := range []string{"", "  ", "x\ny", "x\x1b[1my"} {
		if validateWizardModelID(id) == nil {
			t.Errorf("accepted invalid ID %q", id)
		}
	}
	if err := validateWizardModelID("  custom/项目 A:14b  "); err != nil {
		t.Fatal(err)
	}
}

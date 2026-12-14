package modelservice

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCatalogVersionedCompatibleRoute(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.RequestURI() != "/gateway/v1/models?api-version=2025-04-01-preview" ||
			r.Header.Get("Authorization") != "Bearer fixture" {
			t.Error("expected a versioned models request with the credential only in the header")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		fmt.Fprint(w, `{"data":[{"id":"served-model"}]}`)
	}))
	t.Cleanup(server.Close)
	base := server.URL + "/gateway/v1/chat/completions/?api-version=2025-04-01-preview"
	models, err := ListModels(t.Context(), "compatible", base, "fixture")
	if err != nil || len(models) != 1 || models[0].ID != "served-model" {
		t.Fatalf("CLI catalog: models=%v err=%v", models, err)
	}
	models, err = ListDeploymentModels(t.Context(), "custom", "openai_chat", base, "fixture", nil)
	if err != nil || len(models) != 1 || models[0].ID != "served-model" {
		t.Fatalf("deployment catalog: models=%v err=%v", models, err)
	}
}

func TestCatalogKeepsVersionDuringPagination(t *testing.T) {
	calls := 0
	transport := catalogExchange(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.Host != "example.test" || r.URL.Path != "/proxy/v1/models" || r.URL.Query().Get("api-version") != "v1" ||
			r.Header.Get("x-api-key") != "fixture" || r.Header.Get("Authorization") != "" {
			t.Fatal("unexpected destination, version or authentication for model pagination")
		}
		w := httptest.NewRecorder()
		switch calls {
		case 1:
			fmt.Fprint(w, `{"data":[{"id":"first"}],"has_more":true,"last_id":"cursor"}`)
		case 2:
			if r.URL.Query().Get("after_id") != "cursor" {
				t.Fatal("missing pagination cursor")
			}
			fmt.Fprint(w, `{"data":[{"id":"second"}]}`)
		default:
			t.Fatal("the API version must not be interpreted as a new page")
		}
		return w.Result(), nil
	})
	models, err := ListDeploymentModels(t.Context(), "custom", "anthropic_messages", "https://example.test/proxy/v1/messages?api-version=v1", "fixture", transport)
	if err != nil || len(models) != 2 || calls != 2 {
		t.Fatalf("models=%v err=%v calls=%d", models, err, calls)
	}
}

func TestCatalogRejectsSensitiveOrAmbiguousParameters(t *testing.T) {
	transport := catalogExchange(func(*http.Request) (*http.Response, error) {
		t.Fatal("invalid query must not trigger a request")
		return nil, nil
	})
	for _, query := range []string{
		"?api-version=2025-04-01-preview&api-key=fixture", "?api-version=v1&api-version=v2",
		"?api-version=v1%26token%3Dfixture", "?api-version=fixture", "?api-version=", "?api-version=v1#fixture",
		"?token=fixture", "?key=fixture", "?",
	} {
		_, err := ListDeploymentModels(t.Context(), "custom", "openai_responses", "https://example.test/v1/responses"+query, "fixture", transport)
		if err == nil || strings.Contains(err.Error(), "fixture") {
			t.Error("expected a generic validation error without credentials")
		}
	}
}

package modelservice

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestLMStudioCatalogDistinguishesModelAndLoadedInstance(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/proxy/api/v1/models" || r.Header.Get("Authorization") != "Bearer fixture" {
			t.Errorf("unexpected native model catalog request: %s %s", r.Method, r.URL.Path)
		}
		fmt.Fprint(w, `{"models":[{"type":"llm","key":"publisher/model","max_context_length":131072,"capabilities":{"vision":true},"loaded_instances":[{"id":"custom-small","config":{"context_length":8192}},{"id":"custom-large","config":{"context_length":65536}}]},{"type":"llm","key":"unloaded"},{"type":"embedding","key":"encoder"}]}`)
	}))
	t.Cleanup(server.Close)
	models, err := ListDeploymentModels(t.Context(), "lmstudio", "openai_chat", server.URL+"/proxy/v1/chat/completions", "fixture", nil)
	if err != nil || len(models) != 4 {
		t.Fatalf("catalog size %d, error = %v", len(models), err)
	}
	for id, want := range map[string]int{"publisher/model": 8192, "custom-small": 8192, "custom-large": 65536} {
		model, ok := FindCatalogModel(models, id)
		if !ok || model.ContextWindow != 131072 || model.ConfiguredContext != want || CatalogVisionMode(model) != "enabled" {
			t.Errorf("wrong metadata for %s: %+v", id, model)
		}
	}
	if model, _ := FindCatalogModel(models, "unloaded"); model.ConfiguredContext != 0 || CatalogVisionMode(model) != "auto" {
		t.Fatalf("unloaded model gained inferred settings: %+v", model)
	}
}

func TestLMStudioCatalogFallsBackForMissingNativeEndpoint(t *testing.T) {
	for _, status := range []int{http.StatusNotFound, http.StatusUnauthorized} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/proxy/api/v1/models":
				w.WriteHeader(status)
			case "/proxy/v1/models":
				if status != http.StatusNotFound {
					t.Error("authentication failure should not trigger a fallback")
				}
				fmt.Fprint(w, `{"data":[{"id":"older-model"}]}`)
			default:
				t.Errorf("unexpected route %s", r.URL.Path)
			}
		}))
		models, err := ListModels(t.Context(), "lmstudio", server.URL+"/proxy/v1", "fixture")
		server.Close()
		if status == http.StatusUnauthorized {
			if err == nil || !strings.Contains(err.Error(), "401") {
				t.Fatalf("authentication failure missing: %v", err)
			}
		} else if err != nil || len(models) != 1 || CatalogVisionMode(models[0]) != "auto" {
			t.Fatalf("fallback models = %+v, error = %v", models, err)
		}
	}
}

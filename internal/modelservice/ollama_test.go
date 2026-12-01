package modelservice

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
)

func TestOllamaCatalogUsesReportedContextAndModalities(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		switch req.Method + " " + req.URL.Path {
		case "GET /api/tags":
			fmt.Fprint(w, `{"models":[{"model":"visual:current","name":"visual:current"},{"name":"text-only:local"},{"model":"visual:current"}]}`)
		case "POST /api/show":
			var body struct{ Model string }
			if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
				t.Error(err)
				return
			}
			switch body.Model {
			case "visual:current":
				fmt.Fprint(w, `{"model_info":{"general.architecture":"sample","sample.context_length":32768,"other.context_length":2048},"parameters":"num_ctx    8192\nstop  \"stop\"","capabilities":["completion","vision"]}`)
			case "text-only:local":
				fmt.Fprint(w, `{"capabilities":["completion"]}`)
			default:
				t.Errorf("unexpected model %q", body.Model)
				http.NotFound(w, req)
			}
		default:
			t.Errorf("unexpected request %s %s", req.Method, req.URL.Path)
			http.NotFound(w, req)
		}
	}))
	t.Cleanup(server.Close)
	models, err := ListModels(t.Context(), "ollama", server.URL, "")
	if err != nil || len(models) != 2 {
		t.Fatalf("models = %v, error = %v", models, err)
	}
	visual, text := models[0], models[1]
	if visual.ID != "visual:current" || visual.ContextWindow != 32768 || visual.ConfiguredContext != 8192 || visual.ImageInput == nil || !*visual.ImageInput || !slices.Equal(visual.InputModalities, []string{"text", "image"}) {
		t.Fatalf("visual metadata = %+v", visual)
	}
	if text.ID != "text-only:local" || text.ContextWindow != 0 || text.ImageInput == nil || *text.ImageInput {
		t.Fatalf("text metadata = %+v", text)
	}
}

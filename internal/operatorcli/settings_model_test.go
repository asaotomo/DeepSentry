package operatorcli

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"ai-edr/internal/modelservice"
)

func TestSettingsModelSpellingRequiresFullUserIDAndUniqueCatalogMatch(t *testing.T) {
	models := []modelservice.Model{
		{ID: "claude-sonnet-5-5"}, {ID: "gpt-6.3-astra"}, {ID: "MiniMax-M4"}, {ID: "hy4"}, {ID: "glm-5.4"},
		{ID: "Custom", Aliases: []string{"Custom-Latest", "shared"}},
		{ID: "custom", Aliases: []string{"shared"}},
	}
	for _, tc := range []struct{ raw, candidate, want string }{
		{"Claude Sonnet 5.5", "claude-sonnet-5-5", "claude-sonnet-5-5"},
		{"GPT 6.3 Astra", "gpt-6.3-astra", "gpt-6.3-astra"},
		{"GPT6.3 Astra", "GPT6.3 Astra", "gpt-6.3-astra"},
		{"minimax-m4", "MiniMax-M4", "MiniMax-M4"},
		{"MiniMax M4", "MiniMax M4", "MiniMax-M4"},
		{"HY4", "hy4", "hy4"},
		{"GLM 5.4", "glm-5.4", "glm-5.4"},
		{"GLM5.4", "GLM5.4", "glm-5.4"},
		{"Custom", "custom", "Custom"},
		{"Custom-Latest", "Custom-Latest", "Custom-Latest"},
		{"custom latest", "custom-latest", "Custom-Latest"},
		{"CUSTOM", "Custom", ""}, // Case-sensitive IDs collide.
		{"shared", "shared", ""}, // Aliased by two different models.
		{"hy4-flash", "hy4", ""},
		{"org/glm-5.4", "GLM-5.4", ""},
		{"glm-54", "glm-5.4", ""},
		{"GPT 6.3", "gpt-6.3-astra", ""},
		{"gpt-6.3-astra-v2", "gpt-6.3-astra", ""},
		{"glm-5.4", "hy4", ""},
		{"GLM-5.4", "glm-5.4\n", ""},
	} {
		t.Run(tc.raw, func(t *testing.T) {
			reply, _ := json.Marshal(SettingsDecision{Action: "set_model", ModelID: tc.candidate})
			d, err := DecodeSettingsDecision(string(reply), "把主模型切换为"+tc.raw+"。")
			var got string
			if err == nil {
				got, err = resolveSettingsModelID(models, d.ModelID)
			}
			if got != tc.want || (err == nil) != (tc.want != "") {
				t.Fatalf("selection %q from %q: got %q, err=%v, want %q", tc.candidate, tc.raw, got, err, tc.want)
			}
		})
	}
}

func TestSettingsModelCatalogAndPreview(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" || r.Header.Get("Authorization") != "Bearer fixture-key" {
			t.Errorf("unexpected account or request path %s", r.URL.Path)
		}
		fmt.Fprint(w, `{"data":[{"id":"MiniMax-M4"}]}`)
	}))
	defer server.Close()
	cfg, path := settingsRetryFixture(t, server.URL+"/v1")
	const decision = `{"action":"set_model","model_id":"minimax-m4"}`
	const request = "切换主模型为 MiniMax M4"
	result, err := ExecuteSettings(t.Context(), cfg, request, decision)
	if err != nil || !strings.Contains(result, "MiniMax-M4") {
		t.Fatalf("catalog spelling not applied: %s, %v", result, err)
	}
	before, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(before), "model_name: MiniMax-M4") {
		t.Fatalf("catalog spelling not persisted: %v", err)
	}
	server.Close() // Preview must work without the model catalog.
	result, err = ExecuteSettings(t.Context(), cfg, "--preview 切换主模型为 HY4", `{"action":"set_model","model_id":"hy4"}`)
	if err != nil || !strings.Contains(result, "未保存") || !strings.Contains(result, "HY4") {
		t.Fatalf("preview failed: %s, %v", result, err)
	}
	after, err := os.ReadFile(path)
	if err != nil || string(before) != string(after) {
		t.Fatal("preview changed the saved profile")
	}
}

func TestRejectedModelSelectionNeverRetriesAsConfigPatch(t *testing.T) {
	for _, tc := range []struct{ name, candidate string }{
		{"unavailable", "hy4"},
		{"missing", "hy4"},
		{"invented", "hy4-preview"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/v1/models" && tc.name != "invented" {
					if tc.name == "unavailable" {
						http.Error(w, "no catalog", http.StatusNotFound)
						return
					}
					fmt.Fprint(w, `{"data":[{"id":"hy4-flash"}]}`)
					return
				}
				t.Errorf("unexpected retry or lookup at %s", r.URL.Path)
				fmt.Fprint(w, `{"choices":[{"message":{"content":"{\"action\":\"config_patch\",\"changes\":{\"model_name\":\"hy4\"}}"}}]}`)
			}))
			defer server.Close()
			cfg, path := settingsRetryFixture(t, server.URL+"/v1")
			before, _ := os.ReadFile(path)
			reply, _ := json.Marshal(SettingsDecision{Action: "set_model", ModelID: tc.candidate})
			if _, err := ExecuteSettings(t.Context(), cfg, "换成 hy4", string(reply)); err == nil {
				t.Fatal("unverified model selection accepted")
			}
			after, err := os.ReadFile(path)
			if err != nil || string(before) != string(after) {
				t.Fatal("rejected selection changed the saved profile")
			}
		})
	}
}

func TestInvalidInterpretedModelCannotEscalateToPatch(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if calls == 1 && r.URL.Path == "/v1/chat/completions" {
			fmt.Fprint(w, `{"choices":[{"message":{"content":"{\"action\":\"set_model\",\"model_id\":\"hy4\"}"}}]}`)
			return
		}
		t.Errorf("unexpected request after a truncated ID: %s", r.URL.Path)
		fmt.Fprint(w, `{"choices":[{"message":{"content":"{\"action\":\"config_patch\",\"changes\":{\"model_name\":\"hy4\"}}"}}]}`)
	}))
	defer server.Close()
	cfg, path := settingsRetryFixture(t, server.URL+"/v1")
	before, _ := os.ReadFile(path)
	if _, err := ExecuteSettings(t.Context(), cfg, "主模型换成 hy4-flash", ""); err == nil {
		t.Fatal("accepted an incomplete ID")
	}
	after, err := os.ReadFile(path)
	if err != nil || string(before) != string(after) || calls != 1 {
		t.Fatal("rejected model changed the profile or retried")
	}
	result, err := ExecuteSettings(t.Context(), cfg, "model_name 改为 deployment-custom", `{"action":"config_patch","changes":{"model_name":"deployment-custom"}}`)
	if err != nil || !strings.Contains(result, "deployment-custom") {
		t.Fatalf("independent config_patch failed: %s, %v", result, err)
	}
}

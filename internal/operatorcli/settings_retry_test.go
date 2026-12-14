package operatorcli

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"ai-edr/internal/config"
	"github.com/spf13/viper"
)

func settingsRetryFixture(t *testing.T, apiURL string) (config.Config, string) {
	t.Helper()
	useTemporaryPrivacyHome(t)
	viper.Reset()
	previous := config.GlobalConfig
	t.Cleanup(func() { config.GlobalConfig = previous; viper.Reset() })
	path := filepath.Join(t.TempDir(), "config.yaml")
	data := "provider: deepseek\napi_url: " + apiURL + "\napi_key: fixture-key\napi_protocol: openai_chat\nmodel_name: fixture\nterminal_theme: dark\n"
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	if err := config.InitConfig(path); err != nil {
		t.Fatal(err)
	}
	return config.GlobalConfig, path
}

func TestSettingsExecutionFailureIsReturnedToModelAndRepaired(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		var request struct{ Messages []struct{ Content string } }
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Error(err)
		}
		if len(request.Messages) != 2 || !strings.Contains(request.Messages[0].Content, "execution_failure") || !strings.Contains(request.Messages[0].Content, "未知配置路径") {
			t.Error("execution error did not reach the current model")
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": `{"action":"config_patch","changes":{"terminal_theme":"light"}}`}}}})
	}))
	defer server.Close()
	cfg, path := settingsRetryFixture(t, server.URL)
	result, err := ExecuteSettings(t.Context(), cfg, "以后界面用浅色", `{"action":"config_patch","changes":{"unknown_feature":true}}`)
	if err != nil || calls != 1 || !strings.Contains(result, "是否需要重启：无需重启") {
		t.Fatalf("execution repair or activation verification missing: calls=%d result=%s err=%v", calls, result, err)
	}
	data, _ := os.ReadFile(path)
	if !strings.Contains(string(data), "terminal_theme: light") {
		t.Fatal("repaired operation was not saved")
	}
}

func TestSettingsExecutionRetriesAreBoundedAndKeepTheOriginalOnIOFailure(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": `{"action":"config_patch","changes":{"terminal_theme":"light"}}`}}}})
	}))
	defer server.Close()
	cfg, path := settingsRetryFixture(t, server.URL)
	before, _ := os.ReadFile(path)
	if err := os.WriteFile(filepath.Join(filepath.Dir(path), ".deepsentry_backups"), []byte("fixture blocks directory creation"), 0600); err != nil {
		t.Fatal(err)
	}
	_, err := ExecuteSettings(t.Context(), cfg, "以后界面用浅色", "")
	if err == nil || calls != MaxSettingsExecutionAttempts || !strings.Contains(err.Error(), "3 轮") {
		t.Fatalf("settings stopped too early or retried forever: calls=%d error=%v", calls, err)
	}
	after, _ := os.ReadFile(path)
	if string(before) != string(after) {
		t.Fatal("failed backup or repeated attempts changed the configuration")
	}
}

func TestSettingsPreviewOverridesErroneousModelWrite(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reply := `{"action":"config_patch","activate":true,"changes":{"terminal_theme":"light"}}`
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": reply}}}})
	}))
	defer server.Close()
	cfg, path := settingsRetryFixture(t, server.URL)
	before, _ := os.ReadFile(path)
	result, err := ExecuteSettings(t.Context(), cfg, "--preview 设为浅色", "")
	if err != nil || !strings.Contains(result, "未保存") || !strings.Contains(result, "light") {
		t.Fatalf("preview=%q err=%v", result, err)
	}
	after, _ := os.ReadFile(path)
	if string(after) != string(before) {
		t.Fatal("model overwrote profile in preview mode")
	}
}

func TestUnknownReadPathCanBeRepairedWithoutEscalatingToWrite(t *testing.T) {
	replies := []string{
		`{"action":"config_get","paths":["chat.qq.enabled"]}`,
		`{"action":"config_patch","changes":{"terminal_theme":"light"}}`,
		`{"action":"config_get","paths":["chat.max_concurrent"]}`,
	}
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if requests >= len(replies) {
			t.Error("unbounded settings repair")
			w.WriteHeader(400)
			return
		}
		reply := replies[requests]
		requests++
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": reply}}}})
	}))
	defer server.Close()
	cfg, path := settingsRetryFixture(t, server.URL)
	before, _ := os.ReadFile(path)
	result, err := ExecuteSettings(t.Context(), cfg, "现在手机任务并发是多少？", "")
	if err != nil || !strings.Contains(result, "chat.max_concurrent") || requests != 3 {
		t.Fatalf("read=%q requests=%d err=%v", result, requests, err)
	}
	after, _ := os.ReadFile(path)
	if string(after) != string(before) {
		t.Fatal("model overwrote profile when correcting a read-only query")
	}
}

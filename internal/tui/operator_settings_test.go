package tui

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"ai-edr/internal/config"
	"ai-edr/internal/modelservice"
	"ai-edr/internal/operatorcli"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/spf13/viper"
)

func TestSettingsCommandAsksModelBeforeApplyingNaturalLanguage(t *testing.T) {
	home := "HOME"
	if runtime.GOOS == "windows" {
		home = "USERPROFILE"
	}
	t.Setenv(home, t.TempDir())
	if err := modelservice.SavePrivacyPreference(true); err != nil {
		t.Fatal(err)
	}
	const utterance = "我不希望人工问答继续沿用之前选择开启的脱敏设置。"
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		var body struct {
			Messages []struct{ Role, Content string }
			Tools    []json.RawMessage
			Format   struct{ Type string } `json:"response_format"`
		}
		if err := json.NewDecoder(req.Body).Decode(&body); err != nil || len(body.Messages) != 2 || body.Messages[1].Content != utterance || body.Tools != nil {
			t.Error("expected the original utterance and settings prompt, without tools")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if !strings.Contains(body.Messages[0].Content, "理解用户整句话") {
			t.Error("missing semantic settings instruction")
		}
		if body.Format.Type != "json_object" {
			t.Error("DeepSeek settings intent should request a JSON object")
		}
		fmt.Fprint(w, `{"choices":[{"message":{"content":"{\"action\":\"privacy_off\"}"}}]}`)
	}))
	t.Cleanup(model.Close)
	previous := config.GlobalConfig
	t.Cleanup(func() { config.GlobalConfig = previous })
	config.GlobalConfig = config.Config{Provider: "deepseek", APIProtocol: config.ProtocolOpenAIChat, ApiURL: model.URL, ModelName: "fixture", UseNativeTools: true}

	m := NewAgentModel(nil, "fixture", "local", 30, true, false, StartupInfo{Version: "2.0.7", PrivacySummary: operatorcli.PrivacyStatus()})
	m.width = 150
	m.input.SetValue("/settings " + utterance)
	next, cmd := m.Update(filteredInputKey(tea.KeyMsg{Type: tea.KeyEnter}))
	m = next.(AgentModel)
	if cmd == nil {
		t.Fatal("settings request did not use a model")
	}
	pref, err := modelservice.LoadPrivacyPreference()
	if err != nil || !pref.Enabled {
		t.Fatal("a setting changed before the model replied")
	}
	next, _ = m.Update(cmd())
	m = next.(AgentModel)
	pref, err = modelservice.LoadPrivacyPreference()
	if err != nil || pref.Enabled || !strings.Contains(stripANSI(m.renderHeader(150)), "智能脱敏 已关闭") || !strings.Contains(stripANSI(renderWelcomeBanner(m.startupInfo, 150)), "智能脱敏 · 已关闭") {
		t.Fatalf("model decision or right-side display did not update: %+v, error = %v", pref, err)
	}
	if len(m.inputHistory) != 0 || !strings.Contains(m.viewportPlain, "/settings "+utterance) {
		t.Fatal("settings input was lost from the local transcript or leaked into recall history")
	}
	if len(m.inputUndo) != 0 || m.running {
		t.Fatal("settings command retained the draft or started a task")
	}
}

func TestSettingsCommandDoesNotOverrideModelClarification(t *testing.T) {
	home := "HOME"
	if runtime.GOOS == "windows" {
		home = "USERPROFILE"
	}
	t.Setenv(home, t.TempDir())
	const utterance = "帮我增加一个常用脱敏规则"
	var seen bool
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		var body struct {
			Messages []struct{ Role, Content string }
		}
		if err := json.NewDecoder(req.Body).Decode(&body); err != nil || len(body.Messages) != 2 || body.Messages[1].Content != utterance {
			t.Errorf("settings request was not sent to the model")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if !strings.Contains(body.Messages[0].Content, "install_common_rules") || !strings.Contains(body.Messages[0].Content, "pii-cn-id") {
			t.Error("model was not told about the built-in rule catalog")
		}
		seen = true
		fmt.Fprint(w, `{"choices":[{"message":{"content":"{\"action\":\"clarify\"}"}}]}`)
	}))
	t.Cleanup(model.Close)
	previous := config.GlobalConfig
	t.Cleanup(func() { config.GlobalConfig = previous })
	config.GlobalConfig = config.Config{Provider: "deepseek", APIProtocol: config.ProtocolOpenAIChat, ApiURL: model.URL, ModelName: "fixture"}

	m := NewAgentModel(nil, "fixture", "local", 30, true, false, StartupInfo{Version: "2.0.7"})
	m.width = 150
	m.input.SetValue("/settings " + utterance)
	next, cmd := m.Update(filteredInputKey(tea.KeyMsg{Type: tea.KeyEnter}))
	m = next.(AgentModel)
	if cmd == nil {
		t.Fatal("settings request did not use a model")
	}
	next, _ = m.Update(cmd())
	m = next.(AgentModel)
	if !seen || strings.Contains(m.viewportPlain, "已补上") {
		t.Fatalf("model decision was not applied: %s", m.viewportPlain)
	}
	if _, err := os.Stat(filepath.Join(os.Getenv(home), ".deepsentry", "operator-privacy-builtin.json")); !os.IsNotExist(err) {
		t.Fatal(err)
	}
}

func TestSettingsCommandHelpStaysLocal(t *testing.T) {
	m := NewAgentModel(nil, "fixture", "local", 30, true, false, StartupInfo{Version: "2.0.7"})
	m.width, m.height = 150, 50
	m.input.SetValue("/settings")
	next, cmd := m.Update(filteredInputKey(tea.KeyMsg{Type: tea.KeyEnter}))
	m = next.(AgentModel)
	if cmd != nil || m.settingsCancel != nil || m.currentInputValue() != "" || m.running {
		t.Fatal("bare /settings should only show local help")
	}
	if !strings.Contains(m.viewportPlain, "/settings 开启智能脱敏") || !strings.Contains(m.viewportPlain, "设置语句会发送给当前模型") {
		t.Fatalf("missing settings usage or provider notice: %q", m.viewportPlain)
	}
}

func TestNaturalModelChangeUsesTheActiveProviderCatalog(t *testing.T) {
	viper.Reset()
	previous := config.GlobalConfig
	t.Cleanup(func() { config.GlobalConfig = previous; viper.Reset() })
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Header.Get("Authorization") != "Bearer primary-fixture-key" {
			t.Error("model decision and directory must use the current provider credentials")
		}
		switch req.URL.Path {
		case "/v1/chat/completions":
			fmt.Fprint(w, `{"choices":[{"message":{"content":"{\"action\":\"set_model\",\"model_id\":\"other-fixture\"}"}}]}`)
		case "/v1/models":
			fmt.Fprint(w, `{"data":[{"id":"other-fixture"}]}`)
		default:
			t.Errorf("unexpected provider route %s", req.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(model.Close)
	profile := filepath.Join(t.TempDir(), "config.json")
	body, err := json.Marshal(map[string]string{"provider": "deepseek", "api_key": "primary-fixture-key", "api_url": model.URL + "/v1", "api_protocol": "openai_chat", "model_name": "current-fixture"})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(profile, body, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := config.InitConfig(profile); err != nil {
		t.Fatal(err)
	}
	m := NewAgentModel(nil, "fixture", "local", 30, true, false, StartupInfo{Version: "2.0.7"})
	m.width = 160
	cmd := m.requestOperatorSetting("以后用 other-fixture 作为主模型。")
	if cmd == nil {
		t.Fatal("settings request did not ask the configured model")
	}
	decision := cmd().(operatorSettingsMsg)
	if decision.err != nil {
		t.Fatal(decision.err)
	}
	m.applyOperatorSetting(decision)
	if !strings.Contains(m.viewportPlain, "已保存主模型 · other-fixture") || config.GlobalConfig.ModelName != "current-fixture" {
		t.Fatalf("unexpected setting result: %s", m.viewportPlain)
	}
	if err := config.InitConfig(profile); err != nil {
		t.Fatal(err)
	}
	if config.GlobalConfig.ModelName != "other-fixture" || config.GlobalConfig.ApiKey != "primary-fixture-key" {
		t.Fatal("the saved setting did not apply after reloading the profile")
	}
}

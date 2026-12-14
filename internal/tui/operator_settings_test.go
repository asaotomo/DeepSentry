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
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	viper.Reset()
	previous := config.GlobalConfig
	t.Cleanup(func() { config.GlobalConfig = previous; viper.Reset() })
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Header.Get("Authorization") != "Bearer primary-fixture-key" {
			t.Error("model decision and directory must use the current provider credentials")
		}
		switch req.URL.Path {
		case "/v1/chat/completions":
			var request struct{ Messages []struct{ Content string } }
			if err := json.NewDecoder(req.Body).Decode(&request); err != nil || len(request.Messages) < 2 {
				t.Error("missing model selection request")
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			id := "other-fixture"
			if strings.Contains(request.Messages[1].Content, "MiniMax M4") {
				id = "minimax-m4"
			} else if strings.Contains(request.Messages[1].Content, "hy4") {
				id = "hy4"
			}
			fmt.Fprintf(w, `{"choices":[{"message":{"content":"{\"action\":\"set_model\",\"model_id\":\"%s\"}"}}]}`, id)
		case "/v1/models":
			fmt.Fprint(w, `{"data":[{"id":"other-fixture"},{"id":"MiniMax-M4"}]}`)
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
	cmd = m.requestOperatorSetting("换成 MiniMax M4")
	decision = cmd().(operatorSettingsMsg)
	if decision.err != nil || decision.decision.ModelID != "MiniMax-M4" {
		t.Fatalf("expected the spelling returned by the catalog, got %q, %v", decision.decision.ModelID, decision.err)
	}
	m.applyOperatorSetting(decision)
	before, err := os.ReadFile(profile)
	if err != nil || !strings.Contains(string(before), "MiniMax-M4") || !json.Valid(before) {
		t.Fatal("the catalog spelling was not saved in the JSON profile")
	}
	cmd = m.requestOperatorSetting("换成 hy4")
	decision = cmd().(operatorSettingsMsg)
	if decision.err == nil || m.applyOperatorSetting(decision) != nil {
		t.Fatal("a missing model was accepted or retried through another action")
	}
	after, err := os.ReadFile(profile)
	if err != nil || string(before) != string(after) {
		t.Fatal("the failed model selection changed the saved profile")
	}
}

func TestSettingsClarificationAndLocalQuery(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	viper.Reset()
	previous := config.GlobalConfig
	t.Cleanup(func() { config.GlobalConfig = previous; viper.Reset() })
	const first, supplement, question = "把超时调长点", "模型等四分钟，子 Agent 并发三个", "指哪一种超时？"
	calls := make(chan string, 16)
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		var body struct {
			Messages []struct{ Role, Content string }
		}
		if err := json.NewDecoder(req.Body).Decode(&body); err != nil || len(body.Messages) != 2 {
			t.Error("bad settings request")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		text := body.Messages[1].Content
		calls <- text
		reply := `{"action":"clarify","question":"` + question + `"}`
		if text != first {
			reply = `{"action":"config_patch","changes":{"llm_timeout_sec":240,"execution_budget.subagent_concurrency":3}}`
		}
		fmt.Fprintf(w, `{"choices":[{"message":{"content":%q}}]}`, reply)
	}))
	t.Cleanup(model.Close)
	path := filepath.Join(t.TempDir(), "config.yaml")
	original := "provider: deepseek\napi_key: fixture\napi_protocol: openai_chat\nmodel_name: fixture\napi_url: " + model.URL + "/v1\nllm_timeout_sec: 60\n"
	if err := os.WriteFile(path, []byte(original), 0600); err != nil {
		t.Fatal(err)
	}
	if err := config.InitConfig(path); err != nil {
		t.Fatal(err)
	}
	m := NewAgentModel(nil, "fixture", "local", 30, true, false, StartupInfo{})
	m.width, m.height = 130, 30
	m.recalcLayout()
	submit := func(input string) {
		t.Helper()
		cmd := submitStatusTestInput(&m, input)
		if cmd == nil {
			t.Fatalf("missing request for %q: %s", input, m.viewportPlain)
		}
		next, _ := m.Update(cmd())
		m = next.(AgentModel)
	}
	submit("/设置　" + first)
	if !m.settingsClarifying || !strings.Contains(m.viewportPlain, question) || !strings.Contains(m.inputHintText(), "补充设置") {
		t.Fatal(m.viewportPlain)
	}
	submit(supplement)
	if m.settingsClarifying || m.settingsRequest != "" || len(m.inputHistory) != 0 || m.running || len(calls) != 2 {
		t.Fatalf("settings did not finish privately: %s", m.viewportPlain)
	}
	if <-calls != first {
		t.Fatal("alias or Unicode whitespace damaged the initial request")
	}
	if text := <-calls; !strings.Contains(text, first) || !strings.Contains(text, supplement) || strings.Contains(text, question) {
		t.Fatal("expected exactly the user's original and supplemental instructions")
	}
	saved, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(saved), "llm_timeout_sec: 240") || !strings.Contains(string(saved), "subagent_concurrency: 3") {
		t.Fatal(m.viewportPlain)
	}
	m.running = true
	if cmd := submitStatusTestInput(&m, "/setting --get llm_timeout_sec，execution_budget.subagent_concurrency"); cmd != nil || len(calls) != 0 || !strings.Contains(m.viewportPlain, "只读") || !m.running {
		t.Fatal("local query submitted a model request or did not display values")
	}
	m.running = false
	submit("/settings " + first)
	next, _ := m.Update(filteredInputKey(tea.KeyMsg{Type: tea.KeyEsc}))
	m = next.(AgentModel)
	if m.settingsClarifying || m.settingsRequest != "" || m.running {
		t.Fatal("Esc did not clear pending settings")
	}
}

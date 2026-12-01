package tui

import (
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"ai-edr/internal/analyzer"
	"ai-edr/internal/config"
	"ai-edr/internal/executor"
	"ai-edr/internal/harness"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/spf13/viper"
)

type modeFixtureExecutor struct {
	once   sync.Once
	closed chan struct{}
}

func (e *modeFixtureExecutor) Run(string) (string, error)             { return "fixture", nil }
func (e *modeFixtureExecutor) ReadTargetFile(string) ([]byte, error)  { return nil, nil }
func (e *modeFixtureExecutor) ListTargetDir(string) ([]string, error) { return nil, nil }
func (e *modeFixtureExecutor) IsRemote() bool                         { return false }
func (e *modeFixtureExecutor) Mode() string                           { return "local" }
func (e *modeFixtureExecutor) Close()                                 { e.once.Do(func() { close(e.closed) }) }

func modeFixture(t *testing.T, apiURL, extra string) (AgentModel, string, *modeFixtureExecutor) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", t.TempDir())
	previousConfig, previousExecutor := config.GlobalConfig, executor.Active()
	viper.Reset()
	path := filepath.Join(t.TempDir(), "config.yaml")
	data := "provider: deepseek\napi_url: " + apiURL + "\napi_key: fixture-key\nmodel_name: fixture\napi_protocol: openai_chat\nskills_disabled: true\nscheduler_enabled: false\ntarget_protocol: local\n" + extra
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	if err := config.InitConfig(path); err != nil {
		t.Fatal(err)
	}
	old := &modeFixtureExecutor{closed: make(chan struct{})}
	executor.SwapActive(old)
	t.Cleanup(func() {
		if ex := executor.SwapActive(previousExecutor); ex != nil && ex != previousExecutor {
			ex.Close()
		}
		config.ResetActiveConnection()
		config.GlobalConfig = previousConfig
		viper.Reset()
	})
	m := NewAgentModel(nil, "fixture", "本地模式", 30, true, false, StartupInfo{})
	m.width, m.height = 100, 30
	m.recalcLayout()
	return m, path, old
}

func TestManualModeSwitchIsHotAndDoesNotRewriteDefaults(t *testing.T) {
	m, path, old := modeFixture(t, "http://model.invalid", "targets:\n - name: one\n   protocol: ssh\n   host: 192.0.2.77:22\n")
	before, _ := os.ReadFile(path)
	cmd := m.requestMode("local")
	if cmd == nil {
		t.Fatal("manual mode did not prepare a candidate")
	}
	m.finishModeSwitch(cmd().(modeSwitchedMsg))
	if config.OperatorTargetMode(config.CurrentConfig()) != "本地模式" || !strings.Contains(m.viewportPlain, "无需重启") {
		t.Fatal("local mode was not activated")
	}
	if len(config.GlobalConfig.Targets) != 1 {
		t.Fatal("hot switch mutated shared startup configuration")
	}
	after, _ := os.ReadFile(path)
	if string(before) != string(after) {
		t.Fatal("manual switch rewrote saved defaults")
	}
	select {
	case <-old.closed:
	case <-time.After(time.Second):
		t.Fatal("old transport was not closed after activation")
	}
}

func TestFailedModeCandidateKeepsTheWorkingExecutor(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().String()
	listener.Close()
	m, _, old := modeFixture(t, "http://model.invalid", "ssh_host: "+address+"\nssh_user: fixture\nssh_password: fixture-password\nssh_connect_timeout_sec: 1\n")
	cmd := m.requestMode("ssh")
	message := cmd().(modeSwitchedMsg)
	if message.err == nil {
		t.Fatal("unexpected SSH connection to closed loopback port")
	}
	m.finishModeSwitch(message)
	if executor.Active() != old {
		t.Fatal("failed candidate replaced the working executor")
	}
	select {
	case <-old.closed:
		t.Fatal("failed candidate closed the old connection")
	default:
	}
}

func TestSettingsConnectionFailureReturnsToModelAndHotActivatesRepair(t *testing.T) {
	listener, _ := net.Listen("tcp", "127.0.0.1:0")
	address := listener.Addr().String()
	listener.Close()
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		var request struct{ Messages []struct{ Content string } }
		_ = json.NewDecoder(r.Body).Decode(&request)
		var decision string
		if calls == 1 {
			decision = `{"action":"config_patch","activate":true,"changes":{"target_protocol":"ssh"}}`
		} else {
			if len(request.Messages) < 2 || !strings.Contains(request.Messages[0].Content, "新连接未能激活") {
				t.Error("connection failure did not return to the model")
			}
			decision = `{"action":"config_patch","activate":true,"changes":{"target_protocol":"local","targets":[]}}`
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": decision}}}})
	}))
	defer server.Close()
	m, path, old := modeFixture(t, server.URL, "ssh_host: "+address+"\nssh_user: fixture\nssh_password: fixture-password\nssh_connect_timeout_sec: 1\n")
	history := []analyzer.Message{}
	m.ctrl = newSessionController(SessionConfig{Agent: &harness.DeepAgent{State: harness.NewAgentState("")}, History: &history, MaxSteps: 5})
	defer m.ctrl.Sink().Close()
	cmd := m.requestOperatorSetting("先尝试 SSH，连接失败则改为本地模式")
	message := cmd().(operatorSettingsMsg)
	connect := m.applyOperatorSetting(message)
	if connect == nil {
		t.Fatal("connection configuration was saved without attempting activation")
	}
	failed := connect().(modeSwitchedMsg)
	retry := m.finishModeSwitch(failed)
	if retry == nil || executor.Active() != old {
		t.Fatal("failed activation did not retry with the working transport preserved")
	}
	repaired := retry().(operatorSettingsMsg)
	activate := m.applyOperatorSetting(repaired)
	if activate != nil {
		m.finishModeSwitch(activate().(modeSwitchedMsg))
	}
	data, _ := os.ReadFile(path)
	if calls != 2 || !strings.Contains(string(data), "target_protocol: local") || !strings.Contains(m.viewportPlain, "无需重启") {
		t.Fatalf("repair did not complete: calls=%d", calls)
	}
}

func TestCancelledQueuedModeDoesNotActivateAfterTaskCompletes(t *testing.T) {
	m, _, old := modeFixture(t, "http://model.invalid", "")
	m.running = true
	if cmd := m.requestMode("local"); cmd != nil || m.pendingMode == nil {
		t.Fatal("mode was not queued")
	}
	next, _ := m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	m = next.(AgentModel)
	if m.pendingMode != nil || executor.Active() != old {
		t.Fatal("cancelled queued switch could still activate")
	}
}

func TestLateCancelledModeNeverClosesActiveConsoleAndRunsRollback(t *testing.T) {
	_, _, old := modeFixture(t, "http://model.invalid", "")
	if cmd := cleanupModeCandidate(modeSwitchedMsg{ex: old}); cmd != nil {
		t.Fatal("active connection cleanup should be a no-op")
	}
	select {
	case <-old.closed:
		t.Fatal("late cancelled result closed the active connection")
	default:
	}
	restored := false
	cmd := cleanupModeCandidate(modeSwitchedMsg{ex: old, rollback: func() error { restored = true; return nil }})
	if cmd == nil {
		t.Fatal("missing serial rollback")
	}
	if msg := cmd().(modeRecoveryMsg); msg.err != nil || !restored {
		t.Fatal("late serial rollback did not execute")
	}
}

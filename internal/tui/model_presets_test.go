package tui

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"ai-edr/internal/analyzer"
	"ai-edr/internal/config"
	"github.com/spf13/viper"
)

func TestModelPresetsStayLocalAndPreserveImages(t *testing.T) {
	m := NewAgentModel(nil, "fixture", "local", 30, true, false, StartupInfo{})
	m.width, m.height = 110, 30
	const command = "/model presets openai"
	m.input.SetValue(command)
	m.draftImages = []analyzer.ImageAttachment{{}}
	m.handleSlashCommand(command)
	if len(m.draftImages) != 1 || m.input.Value() != command {
		t.Fatal("image draft was discarded")
	}
	m.draftImages = nil
	m.running = true
	if cmd := m.handleSlashCommand(command); cmd != nil || m.modelCatalogBusy || !strings.Contains(m.viewportPlain, "gpt-6.3-astra") || m.input.Value() != "" {
		t.Fatalf("preset lookup was not local or not visible: %s", m.viewportPlain)
	}
}

func TestModelUseNeedsOnlyTheAccountCatalog(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	viper.Reset()
	old := config.GlobalConfig
	t.Cleanup(func() { config.GlobalConfig = old; viper.Reset() })
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.Path != "/v1/models" || r.Header.Get("Authorization") != "Bearer fixture" {
			t.Errorf("model switch unexpectedly called %s %s", r.Method, r.URL.Path)
			http.Error(w, "old model is unavailable", http.StatusGone)
			return
		}
		fmt.Fprint(w, `{"data":[{"id":"gpt-6.3-astra"}]}`)
	}))
	defer server.Close()
	path := filepath.Join(home, "config.yaml")
	initial := "provider: custom\napi_url: " + server.URL + "/v1\napi_key: fixture\nmodel_name: retired\n"
	if err := os.WriteFile(path, []byte(initial), 0600); err != nil {
		t.Fatal(err)
	}
	if err := config.InitConfig(path); err != nil {
		t.Fatal(err)
	}
	m := NewAgentModel(nil, "retired", "local", 30, true, false, StartupInfo{})
	m.width, m.height = 112, 31
	submit := func(name string) operatorSettingsMsg {
		command := "/model use " + name
		m.input.SetValue(command)
		cmd := m.handleSlashCommand(command)
		if cmd == nil {
			t.Fatal("no catalog request")
		}
		msg := cmd().(operatorSettingsMsg)
		if retry := m.applyOperatorSetting(msg); retry != nil {
			t.Fatal("direct switch attempted a retry")
		}
		return msg
	}
	if msg := submit("unknown"); msg.err == nil {
		t.Fatal("accepted a missing model")
	}
	if body, err := os.ReadFile(path); err != nil || string(body) != initial {
		t.Fatal("mismatch changed the profile")
	}
	if msg := submit("GPT 6.3 Astra"); msg.err != nil {
		t.Fatal(msg.err)
	}
	if config.GlobalConfig.ModelName != "retired" {
		t.Fatal("changed a running session without a restart")
	}
	if err := config.InitConfig(path); err != nil || config.GlobalConfig.ModelName != "gpt-6.3-astra" {
		t.Fatalf("model was not saved: %v", err)
	}
}

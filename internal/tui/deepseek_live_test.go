package tui

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"ai-edr/internal/config"
	"ai-edr/internal/modelservice"
	"ai-edr/internal/testutil"
	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"
	"github.com/spf13/viper"
)

func TestDeepSeekLiveLegacyTUISlashConversation(t *testing.T) {
	cfg := testutil.DeepSeekLiveConfig(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	old := config.GlobalConfig
	viper.Reset()
	t.Cleanup(func() { config.GlobalConfig = old; viper.Reset() })
	profile := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(profile, []byte("provider: deepseek\napi_url: https://api.deepseek.com\napi_protocol: openai_chat\napi_key: none\nmodel_name: "+cfg.ModelName+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := config.InitConfig(profile); err != nil {
		t.Fatal(err)
	}
	config.GlobalConfig = cfg
	t.Setenv("DEEPSENTRY_LEGACY_CONSOLE", "1")
	t.Setenv("DEEPSENTRY_FANCY", "")
	t.Setenv("DEEPSENTRY_COLOR", "1")
	oldProfile := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.ANSI)
	ConfigureTerminalPreferences("dark")
	t.Cleanup(func() { lipgloss.SetColorProfile(oldProfile); applyTerminalPalette(darkTerminalPalette()) })
	m := NewAgentModel(nil, cfg.ModelName, "local", 30, true, false, StartupInfo{})
	m.width, m.height = 80, 25
	m.recalcLayout()
	for _, input := range []string{"/settings 今后 NOC- 加五位数字这种事件标签也遮住", "/ask 用两句话解释智能脱敏，结论部分加粗"} {
		m.input.SetValue(input)
		cmd := m.handleSlashCommand(input)
		if cmd == nil {
			t.Fatal("slash request never reached model")
		}
		next, _ := m.Update(cmd())
		m = next.(AgentModel)
		if !strings.Contains(m.viewportPlain, input) {
			t.Fatal("submitted input was not retained")
		}
		for _, line := range m.lines {
			if line.kind == "error" {
				t.Fatalf("TUI live request failed: %s", line.content)
			}
		}
	}
	rules, err := modelservice.LoadPatternRules()
	if err != nil || len(rules) != 1 || !regexp.MustCompile(rules[0].Pattern).MatchString("NOC-48260") {
		t.Fatal("TUI settings action did not persist the model rule")
	}
	if !strings.Contains(m.viewportPlain, "模型回复") || !strings.Contains(m.viewportPlain, "设置结果") {
		t.Fatal("conversation sections missing")
	}
	_, frame := stripFrameMarkers([]byte(m.View()))
	for _, line := range strings.Split(string(frame), "\n") {
		if displayWidth(line) > 80 {
			t.Fatal("legacy 80-column frame overflow")
		}
	}
	t.Log("real /settings and /ask completed in the 80x25 legacy renderer")
}

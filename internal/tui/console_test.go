package tui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func TestConsoleCommandQueuesHotSwitchUntilTaskStops(t *testing.T) {
	m := NewAgentModel(nil, "fixture", "local", 30, true, false, StartupInfo{Version: "2.0.7"})
	m.width, m.height = 150, 50
	m.running = true
	m.input.SetValue("/console COM3 115200")
	next, cmd := m.Update(filteredInputKey(tea.KeyMsg{Type: tea.KeyEnter}))
	m = next.(AgentModel)
	if cmd != nil || !m.running || len(m.inputHistory) != 0 {
		t.Fatal("console command interrupted the running task or entered task history")
	}
	if m.pendingMode == nil || !strings.Contains(m.viewportPlain, "待执行器释放后切换模式") {
		t.Fatal("missing local console status")
	}
}

func TestParseConsoleAddress(t *testing.T) {
	for _, tc := range []struct {
		arg, port string
		baud      int
	}{
		{"", "", 0},
		{"115200", "", 115200},
		{"COM3", "COM3", 0},
		{"COM3 115200", "COM3", 115200},
		{`"/dev/cu.test device" 9600`, "/dev/cu.test device", 9600},
	} {
		port, baud := parseConsoleAddress(tc.arg)
		if port != tc.port || baud != tc.baud {
			t.Errorf("parseConsoleAddress(%q) = (%q, %d), want (%q, %d)", tc.arg, port, baud, tc.port, tc.baud)
		}
	}
}

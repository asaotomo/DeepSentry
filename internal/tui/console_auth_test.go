package tui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
)

func TestConsolePasswordEditorNeverEntersTranscriptOrTaskHistory(t *testing.T) {
	m := NewAgentModel(nil, "fixture", "Console", 30, true, false, StartupInfo{})
	m.width, m.height = 80, 25
	m.input.SetValue("原来的任务草稿")
	response := make(chan consoleAuthResponse, 1)
	next, _ := m.Update(consoleAuthRequestMsg{prompt: "设备请求密码", secret: true, response: response})
	m = next.(AgentModel)
	next, _ = m.Update(filteredInputKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("private-password")}))
	m = next.(AgentModel)
	if m.consoleAuth.input.EchoMode != textinput.EchoPassword {
		t.Fatal("password is not masked")
	}
	if strings.Contains(m.View(), "private-password") || strings.Contains(m.viewportPlain, "private-password") || m.input.Value() != "原来的任务草稿" || len(m.inputHistory) != 0 || len(m.inputUndo) != 0 {
		t.Fatal("secret escaped the private input editor")
	}
	next, _ = m.Update(filteredInputKey(tea.KeyMsg{Type: tea.KeyEnter}))
	m = next.(AgentModel)
	got := <-response
	if got.value != "private-password" || got.err != nil || m.consoleAuth != nil {
		t.Fatal("private value not delivered to device channel")
	}
	if strings.Contains(m.View(), got.value) || len(m.inputHistory) != 0 {
		t.Fatal("submitting password created a user turn")
	}
}

func TestConsoleAuthenticationCanBeCancelled(t *testing.T) {
	m := NewAgentModel(nil, "fixture", "Console", 30, true, false, StartupInfo{})
	response := make(chan consoleAuthResponse, 1)
	m.startConsoleAuthentication(consoleAuthRequestMsg{prompt: "账号", response: response})
	next, _ := m.Update(filteredInputKey(tea.KeyMsg{Type: tea.KeyEsc}))
	m = next.(AgentModel)
	got := <-response
	if got.err == nil || got.value != "" || m.consoleAuth != nil {
		t.Fatal("cancel submitted authentication data")
	}
}

package tui

import (
	"encoding/json"
	"strings"
	"testing"

	"ai-edr/internal/harness"
	"ai-edr/internal/modelservice"
	tea "github.com/charmbracelet/bubbletea"
)

func TestPrivacyMappingCollapsesByDefaultAndERevealsLocalSnapshot(t *testing.T) {
	m := NewAgentModel(nil, "fixture", "local", 30, true, false, StartupInfo{})
	m.width, m.height = 80, 25
	m.recalcLayout()
	m.appendLine("settings_result", "earlier settings summary", strings.Repeat("earlier setting detail\n", 80))
	m.lines[len(m.lines)-1].collapsed = true
	rows := []modelservice.LocalRedactionMapping{{Category: "个人信息", Original: "13800138000", Replacement: "[[DS_fixture_1:手机号]]", Occurrences: 2}}
	sink := NewChannelSink(1)
	defer sink.Close()
	sink.EmitLocalPrivacy(harness.UIEvent{Kind: harness.EventInfo, Message: "智能脱敏 · 个人信息 2"}, rows)
	event := <-sink.Events()
	rows[0].Original = "mutated"
	encoded, _ := json.Marshal(event)
	if strings.Contains(string(encoded), "13800138000") || strings.Contains(string(encoded), "DS_fixture") {
		t.Fatal("serialized UI event contains mapping")
	}
	m.applyEvent(event)
	m.appendLine("result", "phone echoed", "phone echoed")
	m.refreshViewport()
	if strings.Contains(m.viewportPlain, "13800138000") || !strings.Contains(m.viewportPlain, "展开脱敏映射") {
		t.Fatal("mapping visible before expansion or hint missing")
	}
	next, _ := m.Update(tea.KeyMsg{Type: tea.KeyTab})
	m = next.(AgentModel)
	if m.inputFocused() {
		t.Fatal("Tab did not switch from input to log browsing")
	}
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'e'}})
	m = next.(AgentModel)
	if !strings.Contains(m.viewportPlain, "13800138000") || !strings.Contains(m.viewportPlain, "DS_fixture_1") || !strings.Contains(m.viewportPlain, "2 处") {
		t.Fatal("e did not show the original-to-placeholder snapshot")
	}
	if !strings.Contains(stripANSIForTest(m.viewport.View()), "13800138000") {
		t.Fatal("opening older details moved the current mapping out of view")
	}
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'e'}})
	m = next.(AgentModel)
	if strings.Contains(m.viewportPlain, "13800138000") {
		t.Fatal("second e did not collapse mapping")
	}
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyTab})
	m = next.(AgentModel)
	if !m.inputFocused() || m.input.Value() != "" {
		t.Fatal("Tab did not return to unchanged input")
	}
}

func TestPrivacyMappingLayoutFitsAndQuotesTerminalControls(t *testing.T) {
	line := logLine{kind: "privacy", content: "智能脱敏", privacyDetails: []modelservice.LocalRedactionMapping{{Category: "凭据密钥", Original: "secret\x1b[31m\nvalue|**", Replacement: "[[DS_fixture_1]]", Occurrences: 1}}}
	for _, width := range []int{24, 40, 60, 80, 120, 160} {
		out := renderPrivacyDetails(line, "[12:00:00] ", width)
		plain := stripANSIForTest(out)
		if !strings.Contains(strings.ReplaceAll(plain, "\n", ""), `\x1b[31m\nvalue|**`) {
			t.Fatalf("width=%d: literal data interpreted or lost", width)
		}
		for _, row := range strings.Split(out, "\n") {
			if displayWidth(row) > width {
				t.Fatalf("mapping overflows %d columns", width)
			}
		}
	}
}

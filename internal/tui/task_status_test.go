package tui

import (
	"strings"
	"testing"
	"time"

	"ai-edr/internal/analyzer"
	"ai-edr/internal/harness"
	tea "github.com/charmbracelet/bubbletea"
)

func submitStatusTestInput(m *AgentModel, text string) tea.Cmd {
	m.input.SetValue(text)
	next, cmd := m.Update(filteredInputKey(tea.KeyMsg{Type: tea.KeyEnter}))
	*m = next.(AgentModel)
	return cmd
}

func TestLocalSlashWhileRunningKeepsAgentAlive(t *testing.T) {
	var history []analyzer.Message
	ctrl := newSessionController(SessionConfig{History: &history})
	ctrl.running = true
	m := NewAgentModel(ctrl, "fixture", "local", 30, false, false, StartupInfo{})
	m.running, m.width, m.height = true, 90, 26
	m.input.Focus()
	m.recalcLayout()
	m.taskStatus.started = time.Now().Add(-time.Minute)
	m.applyEvent(harness.UIEvent{Kind: harness.EventStepStart, Step: 4, MaxSteps: 30})
	m.applyEvent(harness.UIEvent{Kind: harness.EventContextUsage, ContextUsage: &analyzer.ContextUsage{HistoryBudgetTokens: 8000, HistoryTokens: 6000, WindowTokens: 32000}})
	for range 3 {
		m.applyEvent(harness.UIEvent{Kind: harness.EventSubAgentStart, Message: "worker"})
	}
	for _, status := range []string{"incomplete", "done"} {
		m.applyEvent(harness.UIEvent{Kind: harness.EventSubAgentResult, Message: "worker", Status: status})
	}
	for _, item := range []struct{ command, expect string }{
		{"/status", "子任务已返回 2/3 · 未完成 1"},
		{"/context", "历史预算已用 75.0% · 余量约 2000"},
		{"/config", "fixture"},
		{"/cost", "上下文估算"},
		{"/model", "fixture"},
		{"/compact", "已折叠"},
		{"/help", "可用命令"},
	} {
		if cmd := submitStatusTestInput(&m, item.command); cmd != nil || !strings.Contains(m.viewportPlain, item.expect) {
			t.Fatalf("%s did not return the local view: %s", item.command, m.viewportPlain)
		}
		if !m.running || m.stopping || ctrl.stopped || len(ctrl.pendingInterrupts) != 0 || len(history) != 0 || len(m.inputHistory) != 0 || m.input.Value() != "" {
			t.Fatalf("%s disturbed the running task", item.command)
		}
	}
	if got := m.taskStatusText(time.Now()); !strings.Contains(got, "步骤 4/30") || !strings.Contains(got, "已运行 1m") || !strings.Contains(got, "当前步骤") {
		t.Fatal(got)
	}
	m.running = false
	if got := m.taskStatusText(time.Now()); !strings.Contains(got, "未返回 1") || strings.Contains(got, "已运行") {
		t.Fatal(got)
	}
}

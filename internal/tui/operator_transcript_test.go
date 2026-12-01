package tui

import (
	"strings"
	"testing"

	"ai-edr/internal/analyzer"
	"ai-edr/internal/config"
	tea "github.com/charmbracelet/bubbletea"
)

func TestSlashCommandsKeepInputBeforeTheirOutput(t *testing.T) {
	old := config.GlobalConfig
	t.Cleanup(func() { config.GlobalConfig = old })
	config.GlobalConfig = config.Config{Provider: "custom", ModelName: "fixture"}
	for _, command := range []string{"/help", "/status", "/cost", "/model", "/model list", "/context", "/thinking status", "/search status", "/settings", "/settings 以后等模型三分钟", "/ask 你叫什么", "/media 整理今天的排查记录", "/clear", "/unknown"} {
		t.Run(command, func(t *testing.T) {
			m := NewAgentModel(nil, "fixture", "local", 30, true, false, StartupInfo{})
			m.width, m.height = 100, 35
			m.appendLine("info", "earlier output", "earlier output")
			m.input.SetValue(command)
			// Use the production handler here too, so asynchronous replies are
			// not required to prove that the input is visible immediately.
			m.handleSlashCommand(command)
			count, inputIndex := 0, -1
			for i, line := range m.lines {
				if line.kind == "user" && line.raw == command {
					count++
					inputIndex = i
				}
			}
			if count != 1 || !strings.Contains(m.viewportPlain, command) {
				t.Fatalf("missing or duplicated input (%d): %s", count, m.viewportPlain)
			}
			if inputIndex+1 < len(m.lines) && m.lines[inputIndex+1].kind == "user" {
				t.Fatal("input was duplicated")
			}
			if m.settingsCancel != nil {
				m.settingsCancel()
			}
			if m.operatorWorkCancel != nil {
				m.operatorWorkCancel()
			}
		})
	}
}

func TestBusySlashRequestPreservesDraftWithoutDuplicatingTranscript(t *testing.T) {
	m := NewAgentModel(nil, "fixture", "local", 30, true, false, StartupInfo{})
	m.running = true
	for _, command := range []string{"/ask later", "/settings 开启智能脱敏"} {
		m.input.SetValue(command)
		m.handleSlashCommand(command)
		if m.currentInputValue() != command {
			t.Fatal("busy command lost its draft")
		}
		for _, line := range m.lines {
			if line.kind == "user" {
				t.Fatal("unaccepted command was logged as submitted")
			}
		}
	}
}

func TestTaskLifecyclePreservesUnsubmittedDraftAndAttachments(t *testing.T) {
	for _, notification := range []tea.Msg{agentStartMsg{}, agentDoneMsg{}} {
		m := NewAgentModel(nil, "fixture", "local", 30, true, false, StartupInfo{})
		m.width, m.height = 80, 25
		m.input.SetValue("/settings 以后等模型三分钟")
		m.draftParts = []inputDraftPart{{text: "待提交的补充资料", pasted: true}}
		m.draftImages = []analyzer.ImageAttachment{{Path: "/tmp/unsubmitted.png", Name: "unsubmitted.png"}}
		before := m.currentInputValue()
		next, _ := m.Update(notification)
		m = next.(AgentModel)
		if m.currentInputValue() != before || len(m.draftParts) != 1 || len(m.draftImages) != 1 {
			t.Fatalf("%T discarded the user's unsubmitted draft", notification)
		}
		for _, line := range m.lines {
			if line.kind == "user" {
				t.Fatal("lifecycle notification submitted a draft without Enter")
			}
		}
	}
}

func TestOperatorRepliesRenderMarkdownAndKeepConversation(t *testing.T) {
	const body = "## 结论\n\n**服务正常**，建议先核对 `/var/log/app.log`。\n\n| 项目 | 状态 |\n|---|---|\n| SSH | 正常 |"
	for _, width := range []int{24, 48, 100} {
		m := NewAgentModel(nil, "fixture", "local", 30, true, false, StartupInfo{})
		m.width, m.height = width, 35
		m.recalcLayout()
		m.appendLine("user", "You: /ask 帮我解读", "/ask 帮我解读")
		m.operatorWorkCancel = func() {}
		m.operatorWorkID, m.operatorWorkLabel = 7, "人工问答"
		m.finishOperatorWork(operatorWorkMsg{id: 7, result: body})
		if !strings.Contains(m.viewportPlain, "模型回复") || strings.Contains(m.viewportPlain, "**服务正常**") || strings.Contains(m.viewportPlain, "|---|") {
			t.Fatalf("reply was not laid out: %s", m.viewportPlain)
		}
		for _, line := range strings.Split(renderOperatorReply(body, "模型回复", "[12:00:00]", width), "\n") {
			if displayWidth(line) > width {
				t.Fatalf("reply overflows %d columns: %q", width, line)
			}
		}
		if !preserveConversationLine(m.lines[len(m.lines)-1].kind) {
			t.Fatal("reply could be trimmed as tool noise")
		}
	}
}

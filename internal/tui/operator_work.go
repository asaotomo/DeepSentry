package tui

import (
	"context"
	"strings"
	"time"

	"ai-edr/internal/analyzer"
	"ai-edr/internal/operatorcli"

	tea "github.com/charmbracelet/bubbletea"
)

type operatorWorkMsg struct {
	id     uint64
	result string
	err    error
}

func (m *AgentModel) requestOperatorWork(command, utterance string) tea.Cmd {
	if command == "media" && m.ctrl != nil && strings.TrimSpace(utterance) != "" && len(m.draftImages) == 0 {
		return m.startMediaAgent(utterance)
	}
	return m.startOperatorWork(command, utterance, nil)
}

func (m *AgentModel) startMediaAgent(utterance string) tea.Cmd {
	if m.running || m.pendingAsk != nil || m.settingsCancel != nil || m.operatorWorkCancel != nil || m.consoleConnecting {
		m.appendLine("info", "当前请求仍在处理，媒体需求已保留。", "media pending")
		m.refreshViewport()
		return nil
	}
	followUp := !m.awaitGoal && (m.sessionLive || m.done)
	var started bool
	if followUp {
		started = m.ctrl.PrepareFollowUp(utterance)
	} else {
		m.ctrl.SetInitialGoal(utterance)
		started = m.ctrl.beginRun()
	}
	if !started {
		return nil
	}
	m.clearInputDraft()
	m.resetInputUndo()
	m.input.Blur()
	m.awaitGoal, m.done, m.sessionLive = false, false, true
	m.appendLine("info", "已交给主模型理解并规划需求，按需读取资料、整理或创作，再调用媒体工具。", "media agent")
	m.returnToLiveTail()
	m.recalcLayout()
	m.refreshViewport()
	return agentStartCmd(followUp)
}

func (m *AgentModel) startOperatorWork(command, utterance string, media *operatorcli.PreparedMediaRequest) tea.Cmd {
	label, example := "媒体请求", "/media 把今天的排查记录生成一个播客"
	if command == "ask" {
		label, example = "人工问答", "/ask 帮我解读下面这段日志"
	}
	m.returnToLiveTail()
	defer func() {
		m.recalcLayout()
		m.refreshViewport()
		m.scheduleInputCursorAnchor()
	}()
	if m.hasPasteBlocks() {
		// A long paste belongs to a slash request when the command was
		// already present in the typed draft before the data was pasted.
		prefix := m.draftParts[0]
		text := strings.TrimSpace(prefix.text)
		typedCommand, _ := splitSlashCommand(text)
		if prefix.pasted || !strings.HasPrefix(text, "/") || typedCommand != command {
			m.appendLine("info", "请先输入 /"+command+"，再粘贴要处理的内容。", label)
			return nil
		}
	}
	if command == "ask" && len(m.draftImages) > 0 {
		m.appendLine("info", "请用 /media 分析附加图片，或移除图片后提交 /ask 文本问答。", label)
		return nil
	}
	if len(m.draftImages) > 1 {
		m.appendLine("info", "每次 /media 支持一张附加图片，请保留要处理的那张。", label)
		return nil
	}
	switch {
	case utterance == "" && len(m.draftImages) == 0:
		m.clearInputDraft()
		m.resetInputUndo()
		m.historyIdx = -1
		m.appendLine("info", "在 /"+command+" 后描述需求，例如 "+example+"。", label)
	case m.running || m.pendingAsk != nil || m.consoleConnecting:
		m.appendLine("info", "请完成或停止当前任务后再提交"+label+"。", label)
	case m.operatorWorkCancel != nil:
		m.appendLine("info", "上一条人工请求仍在处理。", label)
	default:
		images := append([]analyzer.ImageAttachment(nil), m.draftImages...)
		m.clearInputDraft()
		m.resetInputUndo()
		m.historyIdx = -1
		parent := m.balanceCtx
		if parent == nil {
			parent = context.Background()
		}
		cfg := m.operatorConfig()
		wait := time.Duration(cfg.EffectiveLLMTimeout()) * time.Second
		if command == "media" && wait < 4*time.Minute {
			wait = 4 * time.Minute
		}
		ctx, cancel := context.WithTimeout(parent, wait)
		m.operatorWorkCancel = cancel
		m.operatorWorkLabel = label
		m.operatorWorkID++
		id, now := m.operatorWorkID, time.Now()
		return func() tea.Msg {
			defer cancel()
			if media != nil {
				result, err := media.Run(ctx, cfg, now, images...)
				return operatorWorkMsg{id: id, result: result, err: err}
			}
			if command == "ask" {
				result, err := operatorcli.RunPrimaryQuestion(ctx, cfg, utterance)
				return operatorWorkMsg{id: id, result: result, err: err}
			}
			result, err := operatorcli.RunMediaRequest(ctx, cfg, utterance, now, images...)
			return operatorWorkMsg{id: id, result: result, err: err}
		}
	}
	return nil
}

func (m *AgentModel) finishOperatorWork(msg operatorWorkMsg) {
	if m.quitting || m.operatorWorkCancel == nil || m.operatorWorkID != msg.id {
		return
	}
	m.operatorWorkCancel = nil
	label := m.operatorWorkLabel
	m.operatorWorkLabel = ""
	if msg.err != nil {
		m.appendLine("error", msg.err.Error(), label)
	} else {
		kind := "media_result"
		if label == "人工问答" {
			kind = "answer"
		}
		m.appendLine(kind, msg.result, msg.result)
	}
	m.returnToLiveTail()
	m.recalcLayout()
	m.refreshViewport()
	m.scheduleInputCursorAnchor()
}

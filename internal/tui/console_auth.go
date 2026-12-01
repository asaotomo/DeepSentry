package tui

import (
	"context"
	"errors"
	"strings"

	"ai-edr/internal/executor"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
)

type consoleAuthResponse struct {
	value string
	err   error
}
type consoleAuthRequestMsg struct {
	prompt   string
	secret   bool
	response chan consoleAuthResponse
}
type consoleAuthCancelledMsg struct{ response chan consoleAuthResponse }
type consoleAuthState struct {
	request consoleAuthRequestMsg
	input   textinput.Model
}

func consoleAuthenticationPrompt(p *tea.Program, done <-chan struct{}) executor.ConsoleAuthPrompt {
	return func(prompt string, secret bool, stop <-chan struct{}) (string, error) {
		response := make(chan consoleAuthResponse, 1)
		select {
		case <-stop:
			return "", context.Canceled
		case <-done:
			return "", context.Canceled
		default:
		}
		p.Send(consoleAuthRequestMsg{prompt: prompt, secret: secret, response: response})
		select {
		case result := <-response:
			return result.value, result.err
		case <-stop:
			p.Send(consoleAuthCancelledMsg{response: response})
			return "", context.Canceled
		case <-done:
			return "", context.Canceled
		}
	}
}

func (m *AgentModel) startConsoleAuthentication(request consoleAuthRequestMsg) tea.Cmd {
	if m.consoleAuth != nil {
		request.response <- consoleAuthResponse{err: errors.New("已有串口认证正在等待输入")}
		return nil
	}
	input := textinput.New()
	input.CharLimit = 4096
	input.Prompt = ""
	input.Width = max(1, ChromeContentWidth(m.width)-2)
	if request.secret {
		input.EchoMode = textinput.EchoPassword
		input.EchoCharacter = '*'
	}
	m.consoleAuth = &consoleAuthState{request: request, input: input}
	m.appendLine("info", request.prompt+"。请在下方输入，Enter 提交，Esc 取消；仅发送给设备，不交给模型或保存。", "Console authentication required")
	m.cursorAnchor.release()
	m.refreshViewport()
	m.recalcLayout()
	return m.consoleAuth.input.Focus()
}

func (m *AgentModel) finishConsoleAuthentication(value string, err error) {
	if m.consoleAuth == nil {
		return
	}
	request := m.consoleAuth.request
	m.consoleAuth.input.SetValue("")
	m.consoleAuth = nil
	select {
	case request.response <- consoleAuthResponse{value: value, err: err}:
	default:
	}
	m.recalcLayout()
	m.refreshViewport()
	m.scheduleInputCursorAnchor()
}

func (m *AgentModel) updateConsoleAuthentication(msg tea.Msg) (bool, tea.Cmd) {
	if m.consoleAuth == nil {
		return false, nil
	}
	switch event := msg.(type) {
	case tea.KeyMsg:
		switch event.Type {
		case tea.KeyEnter:
			value := m.consoleAuth.input.Value()
			if !m.consoleAuth.request.secret && strings.TrimSpace(value) == "" {
				return true, nil
			}
			if strings.ContainsAny(value, "\r\n\x00") {
				return true, nil
			}
			m.finishConsoleAuthentication(value, nil)
			return true, nil
		case tea.KeyEsc, tea.KeyCtrlC:
			if m.ctrl != nil && m.running {
				m.ctrl.RequestStop()
				m.stopping = true
			}
			m.finishConsoleAuthentication("", context.Canceled)
			return true, nil
		}
	case consoleAuthCancelledMsg:
		if event.response == m.consoleAuth.request.response {
			m.finishConsoleAuthentication("", context.Canceled)
		}
		return true, nil
	case agentDoneMsg:
		m.finishConsoleAuthentication("", context.Canceled)
		return false, nil
	case consoleAuthRequestMsg, tea.WindowSizeMsg, uiEventMsg, balancePulseMsg, balanceResultMsg, commandOutputRefreshMsg, streamRefreshMsg:
		return false, nil
	case macosCmdVMsg:
		return true, textinput.Paste
	}
	// Keep password keystrokes, paste results and cursor events in this private
	// editor. They never enter the ordinary task editor, undo stack or history.
	var cmd tea.Cmd
	m.consoleAuth.input, cmd = m.consoleAuth.input.Update(msg)
	return true, cmd
}

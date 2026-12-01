package tui

import (
	"fmt"
	"strconv"
	"strings"

	"ai-edr/internal/serialconsole"

	tea "github.com/charmbracelet/bubbletea"
)

func (m *AgentModel) requestConsole(arg string) tea.Cmd {
	if arg == "--list" {
		m.clearInputDraft()
		listed, err := consolePortList()
		if err != nil {
			m.appendLine("error", err.Error(), "console")
		} else {
			m.appendLine("result", listed, listed)
		}
		m.refreshViewport()
		return nil
	}
	return m.requestMode("console " + strings.TrimSpace(arg))
}

func consolePortList() (string, error) {
	ports, err := serialconsole.List()
	if err != nil {
		return "", fmt.Errorf("读取本机串口失败 · %w", err)
	}
	if len(ports) == 0 {
		return "未发现本机串口。", nil
	}
	lines := make([]string, 0, len(ports))
	for _, port := range ports {
		lines = append(lines, port.Description(" · "))
	}
	return strings.Join(lines, "\n"), nil
}

func parseConsoleAddress(arg string) (string, int) {
	port := strings.TrimSpace(arg)
	if baud, err := strconv.Atoi(port); err == nil {
		return "", baud
	}
	baud := 0
	if at := strings.LastIndexAny(port, " \t"); at >= 0 {
		if selected, err := strconv.Atoi(port[at+1:]); err == nil {
			port = strings.TrimSpace(port[:at])
			baud = selected
		}
	}
	port = strings.Trim(port, `"'`)
	return port, baud
}

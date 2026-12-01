package tui

import (
	"context"
	"fmt"
	"os"

	"ai-edr/internal/analyzer"
	"ai-edr/internal/collector"
	"ai-edr/internal/config"
	"ai-edr/internal/executor"
	"ai-edr/internal/harness"
	"ai-edr/internal/logger"
	"ai-edr/internal/operatorcli"
	"ai-edr/internal/ui"

	tea "github.com/charmbracelet/bubbletea"
)

// SessionConfig TUI 会话参数
type SessionConfig struct {
	Agent            *harness.DeepAgent
	SysCtx           collector.SystemContext
	History          *[]analyzer.Message
	Reporter         *logger.Reporter
	ReportPath       string
	BatchMode        bool
	MaxSteps         int
	SubAgentMaxSteps int
	ConnInfo         string
	ModelInfo        string
	Startup          StartupInfo
	AwaitGoal        bool
	MultiTurn        bool // Claude Code 式多轮追问（默认开启）
	PlanMode         bool
	CompetitionMode  bool
}

// Run 启动全屏 Agent TUI（支持多轮 follow-up）
func Run(cfg SessionConfig) error {
	config.EnableConnectionHotReload(true)
	defer config.EnableConnectionHotReload(false)
	restoreConsole := prepareConsoleDisplay()
	defer restoreConsole()
	if err := prepareSessionConfig(&cfg); err != nil {
		return err
	}
	ctrl := newSessionController(cfg)
	defer ui.ResetTerminalState()
	defer cancelInputCursorAnchor()
	defer ctrl.Sink().Close()

	title := cfg.ModelInfo
	if title == "" {
		title = config.GlobalConfig.ModelName
	}
	status := cfg.ConnInfo
	if status == "" {
		status = "本地模式"
	}

	cfg.Startup.PrivacySummary = operatorcli.PrivacyStatus()
	m := NewAgentModel(ctrl, title, status, cfg.MaxSteps, cfg.AwaitGoal, !cfg.AwaitGoal && len(*cfg.History) > 0, cfg.Startup)
	balanceCtx, cancelBalance := context.WithCancel(context.Background())
	m.balanceCtx = balanceCtx
	defer cancelBalance()
	defer m.stopOwnedChat()
	defer m.cursorAnchor.release()
	if note := m.startConfiguredChatIfNeeded(); note != "" {
		m.appendLine("info", note, "chat autostart")
	}
	m.restoreConversationHistory(*cfg.History)
	m.refreshViewport()
	// Drag selection and wheel scrolling only need button-held motion. Avoid
	// generating a render for every idle pointer movement on slow consoles.
	options := []tea.ProgramOption{tea.WithAltScreen(), tea.WithMouseCellMotion(), tea.WithOutput(newInputCursorOutput(os.Stdout, m.cursorAnchor))}
	if ui.LegacyConsole() {
		options = append(options, tea.WithFPS(30))
	}
	p := tea.NewProgram(m, options...)
	authDone := make(chan struct{})
	defer close(authDone)
	ctrl.connectionAuth = consoleAuthenticationPrompt(p, authDone)
	if console, ok := executor.Active().(*executor.ConsoleExecutor); ok {
		console.SetAuthPrompt(ctrl.connectionAuth)
		defer console.SetAuthPrompt(nil)
	}
	defer startConsoleResizeWatcher(p)()
	ctrl.SetProgram(p)
	defer startMacOSCmdVWatcher(p)()
	defer startWindowsCtrlVWatcher(p)()

	go ctrl.pumpEvents()

	_, err := p.Run()
	return err
}

func prepareSessionConfig(cfg *SessionConfig) error {
	if cfg == nil {
		return fmt.Errorf("TUI 会话配置不能为空")
	}
	if cfg.Agent == nil {
		return fmt.Errorf("TUI 会话缺少 Agent")
	}
	if cfg.History == nil {
		history := []analyzer.Message{}
		cfg.History = &history
	}
	if cfg.MaxSteps <= 0 {
		cfg.MaxSteps = 30
	}
	return nil
}

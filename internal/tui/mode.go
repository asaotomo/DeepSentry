package tui

import (
	"context"
	"fmt"
	"strings"
	"time"

	"ai-edr/internal/collector"
	"ai-edr/internal/config"
	"ai-edr/internal/executor"
	"ai-edr/internal/operatorcli"
	"ai-edr/internal/security"
	tea "github.com/charmbracelet/bubbletea"
)

type modeRequest struct {
	argument     string
	settings     *operatorSettingsMsg
	result       string
	continueTask string
}

type modeChoiceMsg struct{ choice string }
type modeSwitchedMsg struct {
	id       uint64
	request  modeRequest
	cfg      config.Config
	ex       executor.Executor
	system   collector.SystemContext
	err      error
	rollback func() error
}

type modeRecoveryMsg struct{ err error }

func cleanupModeCandidate(msg modeSwitchedMsg) tea.Cmd {
	if msg.rollback != nil {
		return func() tea.Msg { return modeRecoveryMsg{err: msg.rollback()} }
	}
	if msg.ex != nil && msg.ex != executor.Active() {
		msg.ex.Close()
	}
	return nil
}

func (m *AgentModel) requestMode(argument string) tea.Cmd {
	argument = strings.TrimSpace(argument)
	if argument == "status" {
		m.clearInputDraft()
		text := "当前连接：" + m.statusLine + "\n/mode 可选择模式；/mode reload 热加载已保存的连接。手动切换仅影响本次运行，/settings 修改默认配置。"
		m.appendLine("settings_result", text, text)
		m.refreshViewport()
		return nil
	}
	if m.settingsCancel != nil || m.operatorWorkCancel != nil || m.consoleConnecting || m.pendingAsk != nil {
		m.appendLine("info", "请完成或取消当前请求后切换模式，输入已保留。", "mode busy")
		m.refreshViewport()
		return nil
	}
	m.clearInputDraft()
	m.resetInputUndo()
	request := modeRequest{argument: argument}
	if m.running {
		m.pendingMode = &request
		m.stopping = true
		if m.ctrl != nil {
			m.ctrl.RequestStop()
		}
		m.appendLine("info", "已请求停止当前任务，待执行器释放后切换模式；后续命令不会继续发给旧目标。", "mode queued")
		m.refreshViewport()
		return nil
	}
	return m.beginModeSwitch(request)
}

func (m *AgentModel) beginModeSwitch(request modeRequest) tea.Cmd {
	if request.settings == nil && request.argument != "" {
		config.TakeConnectionReload()
	}
	if request.argument == "" {
		options := []string{"local 本地（操作当前电脑）", "ssh 远程命令", "sftp 文件传输", "telnet 网络设备", "ftp 文件传输", "fleet 多目标", "console 串口设备", "reload 热加载已保存连接"}
		response := make(chan string, 1)
		m.pendingAsk = &askState{prompt: "切换连接模式（无需重启；输入编号或模式名，Esc 取消）", options: options, respCh: response}
		m.appendAskLine(m.pendingAsk.prompt, options)
		m.input.Focus()
		m.recalcLayout()
		m.refreshViewport()
		return func() tea.Msg {
			choice := <-response
			for _, label := range options {
				if choice == label {
					choice = strings.Fields(label)[0]
					break
				}
			}
			return modeChoiceMsg{choice: choice}
		}
	}
	parent := m.balanceCtx
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithCancel(parent)
	m.modeID++
	id := m.modeID
	m.modeCancel = cancel
	m.consoleConnecting = true
	if request.settings != nil {
		m.settingsCancel = cancel
	}
	var auth executor.ConsoleAuthPrompt
	if m.ctrl != nil {
		auth = m.ctrl.connectionAuth
	}
	m.appendLine("info", "正在准备新连接并验证登录；成功后切换，失败保留原连接。Esc 取消。", "mode connecting")
	m.refreshViewport()
	return func() tea.Msg {
		candidate, err := prepareModeConfig(ctx, request.argument, auth)
		if err != nil {
			return modeSwitchedMsg{id: id, request: request, err: err}
		}
		privateAuth := func(prompt string, secret bool, stop <-chan struct{}) (string, error) {
			if auth == nil {
				return "", fmt.Errorf("当前终端无法交互输入认证信息")
			}
			if err := ctx.Err(); err != nil {
				return "", err
			}
			authCtx, authCancel := context.WithCancel(ctx)
			defer authCancel()
			go func() {
				select {
				case <-stop:
					authCancel()
				case <-authCtx.Done():
				}
			}()
			return auth(prompt, secret, authCtx.Done())
		}
		var next executor.Executor
		var rollback func() error
		if console, ok := executor.Active().(*executor.ConsoleExecutor); ok && candidate.IsConsoleProfile() && (candidate.ConsolePort == "" || candidate.ConsolePort == console.PortName()) {
			rollback, err = console.ReconfigureWithRollback(ctx, candidate, privateAuth)
			if err == nil {
				next = console
			}
		} else {
			next, err = executor.NewConfigured(candidate, privateAuth)
		}
		if err == nil && ctx.Err() != nil {
			if rollback != nil {
				if recovery := rollback(); recovery != nil {
					return modeSwitchedMsg{id: id, request: request, err: recovery}
				}
			} else {
				next.Close()
			}
			return modeSwitchedMsg{id: id, request: request, err: ctx.Err()}
		}
		if err != nil {
			return modeSwitchedMsg{id: id, request: request, err: err}
		}
		system := collector.GetSystemContextWithExecutor(next)
		if ctx.Err() != nil {
			if rollback != nil {
				if recovery := rollback(); recovery != nil {
					return modeSwitchedMsg{id: id, request: request, err: recovery}
				}
			} else {
				next.Close()
			}
			return modeSwitchedMsg{id: id, request: request, err: ctx.Err()}
		}
		return modeSwitchedMsg{id: id, request: request, cfg: candidate, ex: next, system: system, rollback: rollback}
	}
}

func prepareModeConfig(ctx context.Context, argument string, auth executor.ConsoleAuthPrompt) (config.Config, error) {
	cfg, err := config.SavedConnectionConfig()
	if err != nil {
		return cfg, err
	}
	mode, selector, _ := strings.Cut(strings.TrimSpace(argument), " ")
	mode = strings.ToLower(mode)
	if mode == "reload" || mode == "saved" {
		mode = cfg.TargetProtocol
		if mode == "" {
			switch {
			case cfg.SSHHost != "":
				mode = "ssh"
			case cfg.TelnetHost != "":
				mode = "telnet"
			case cfg.FTPHost != "":
				mode = "ftp"
			default:
				mode = "local"
			}
		}
	} else if mode == "local" {
		cfg.Targets = nil
	}
	if mode == "conosle" { // Manual spelling alias, not natural-language intent routing.
		mode = "console"
	}
	if mode == "fleet" {
		if len(cfg.Targets) == 0 {
			return cfg, fmt.Errorf("尚未保存 Fleet 目标，请先用 /settings 描述要添加的服务器")
		}
		cfg.TargetProtocol = "local"
		return cfg, nil
	}
	if mode != "local" && mode != "ssh" && mode != "sftp" && mode != "telnet" && mode != "ftp" && mode != "console" {
		return cfg, fmt.Errorf("模式可选 local、ssh、sftp、telnet、ftp、fleet、console；/mode 打开选择菜单")
	}
	cfg.TargetProtocol = mode
	if mode == "local" {
		return cfg, nil
	}
	if mode == "console" {
		if strings.TrimSpace(selector) != "" {
			cfg.ConsolePort, cfg.ConsoleBaud = parseConsoleAddress(selector)
		}
		return cfg, nil
	}
	var target *config.TargetConfig
	if selector != "" {
		for _, entry := range cfg.Targets {
			if strings.EqualFold(entry.Name, selector) {
				copy := entry
				target = &copy
				break
			}
		}
	}
	var host, user, password *string
	switch mode {
	case "ssh", "sftp":
		host, user, password = &cfg.SSHHost, &cfg.SSHUser, &cfg.SSHPassword
	case "telnet":
		host, user, password = &cfg.TelnetHost, &cfg.TelnetUser, &cfg.TelnetPassword
	case "ftp":
		host, user, password = &cfg.FTPHost, &cfg.FTPUser, &cfg.FTPPassword
	}
	if target == nil && selector == "" && *host == "" {
		var matches []config.TargetConfig
		for _, entry := range cfg.Targets {
			if entry.Protocol == mode || (mode == "sftp" && entry.Protocol == "ssh") {
				matches = append(matches, entry)
			}
		}
		if len(matches) == 1 {
			target = &matches[0]
		}
	}
	if target != nil {
		if target.Protocol != mode && !(mode == "sftp" && target.Protocol == "ssh") {
			return cfg, fmt.Errorf("目标协议为 %s，请选择对应模式", target.Protocol)
		}
		*host, *user, *password = target.Host, target.User, target.Password
		cfg.SSHKeyPath, cfg.SSHKeyPassphrase = target.KeyPath, target.KeyPassphrase
		cfg.SSHDeviceType, cfg.SSHPrompt, cfg.SSHEnablePassword = target.DeviceType, target.Prompt, target.EnablePassword
		cfg.TelnetDeviceType, cfg.TelnetPrompt, cfg.TelnetAuthPromptRegex, cfg.TelnetEnablePassword = target.DeviceType, target.Prompt, target.AuthPromptRegex, target.EnablePassword
		cfg.FTPTLSMode, cfg.FTPTLSServerName, cfg.FTPTLSCAFile = target.FTPTLSMode, target.FTPTLSServerName, target.FTPTLSCAFile
		cfg.FTPTLSInsecureSkipVerify, cfg.FTPDataMode, cfg.FTPActiveAddress = target.FTPTLSInsecureSkipVerify, target.FTPDataMode, target.FTPActiveAddress
	} else if selector != "" && *host != selector {
		*host, *password = selector, ""
		cfg.SSHKeyPath, cfg.SSHKeyPassphrase = "", ""
	}
	ask := func(prompt string, secret bool) (string, error) {
		if auth == nil {
			return "", fmt.Errorf("缺少连接参数，请用 /settings 配置，或在交互终端用 /mode 输入")
		}
		return auth(prompt, secret, ctx.Done())
	}
	if *host == "" {
		*host, err = ask(strings.ToUpper(mode)+" 地址（可包含端口）", false)
		if err != nil {
			return cfg, err
		}
	}
	if *user == "" {
		*user, err = ask(strings.ToUpper(mode)+" 登录账号", false)
		if err != nil {
			return cfg, err
		}
	}
	keyAuth := (mode == "ssh" || mode == "sftp") && cfg.SSHKeyPath != ""
	if *password == "" && !keyAuth && !(mode == "ftp" && strings.EqualFold(*user, "anonymous")) {
		*password, err = ask(strings.ToUpper(mode)+" 登录密码（仅本次连接，不保存）", true)
	}
	return cfg, err
}

func (m *AgentModel) finishModeSwitch(msg modeSwitchedMsg) tea.Cmd {
	if msg.id != m.modeID || m.quitting {
		return cleanupModeCandidate(msg)
	}
	connectionCancel := m.modeCancel
	m.modeCancel = nil
	m.consoleConnecting = false
	m.settingsCancel = nil
	if msg.err != nil {
		if connectionCancel != nil {
			connectionCancel()
		}
		if msg.request.settings != nil {
			if retry := m.retryOperatorSetting(*msg.request.settings, fmt.Errorf("配置已保存，但新连接未能激活，当前目标未切换：%w", msg.err)); retry != nil {
				return retry
			}
		}
		m.appendLine("error", "热切换未完成，当前目标未变："+security.RedactSensitiveText(msg.err.Error()), "mode failed")
		m.refreshViewport()
		return nil
	}
	previous, previousCfg := executor.Active(), config.CurrentConfig()
	config.ActivateConnection(msg.cfg)
	executor.SwapActive(msg.ex)
	if m.ctrl != nil {
		sessionID, _, err := m.ctrl.StartNewSession("")
		if err != nil {
			executor.SwapActive(previous)
			config.ActivateConnection(previousCfg)
			if connectionCancel != nil {
				connectionCancel()
			}
			m.appendLine("error", "新设备会话初始化失败，已保留原连接："+err.Error(), "mode rollback")
			m.refreshViewport()
			return cleanupModeCandidate(msg)
		}
		m.ctrl.mu.Lock()
		m.ctrl.cfg.SysCtx = msg.system
		m.ctrl.mu.Unlock()
		m.startupInfo.SessionID = sessionID
	}
	previousCancel := m.activeConnectionCancel
	m.activeConnectionCancel = connectionCancel
	go func() {
		if previous != nil && previous != msg.ex {
			previous.Close()
		}
		if previousCancel != nil {
			previousCancel()
		}
	}()
	m.statusLine = executor.ConnectionInfo(msg.cfg, msg.ex)
	m.startupInfo.ConnInfo, m.startupInfo.TargetCount = m.statusLine, len(msg.cfg.Targets)
	m.startupInfo.OS, m.startupInfo.Arch, m.startupInfo.Hostname, m.startupInfo.Username = msg.system.OS, msg.system.Arch, msg.system.Hostname, msg.system.Username
	m.startupInfo.StartedAt = time.Now().Format("2006-01-02 15:04:05")
	m.bannerCache = ""
	m.done, m.awaitGoal, m.sessionLive = false, true, false
	m.currentTarget = ""
	m.currentStep = 0
	m.tokenUsage = tokenStats{}
	if msg.request.settings != nil {
		result := msg.request.result
		if prefix, _, found := strings.Cut(result, "\n检查结果："); found {
			result = prefix
		}
		verified, err := operatorcli.VerifySettingsExecution(msg.request.settings.decision, result)
		if msg.request.settings.decision.Action == "config_patch" {
			var keys []string
			for key := range msg.request.settings.decision.Changes {
				keys = append(keys, key)
			}
			check, checkErr := config.VerifyOperatorSettings(keys...)
			verified, err = result+check, checkErr
		}
		if err == nil {
			m.appendLine("settings_result", compactSettingsResult(verified), verified)
			m.lines[len(m.lines)-1].collapsed = compactSettingsResult(verified) != verified
		}
	}
	m.appendLine("info", "已热切换并验证连接："+m.statusLine+"。无需重启；已建立独立目标上下文，旧记录可继续滚动查看。", "mode activated")
	m.input.Focus()
	m.returnToLiveTail()
	m.recalcLayout()
	m.refreshViewport()
	m.scheduleInputCursorAnchor()
	if msg.request.continueTask != "" && m.ctrl != nil {
		m.ctrl.SetInitialGoal("连接已热切换并验证，无需再次保存或切换。继续完成用户原任务的其余事项：" + msg.request.continueTask)
		if m.ctrl.beginRun() {
			m.awaitGoal, m.sessionLive = false, true
			return agentStartCmd(false)
		}
	}
	return nil
}

func settingsNeedConnection(decision operatorcli.SettingsDecision) bool {
	return decision.ReloadsConnection() && (decision.Action != "config_patch" || config.ConnectionChangesPending(decision.Changes))
}

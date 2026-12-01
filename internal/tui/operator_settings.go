package tui

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"ai-edr/internal/config"
	"ai-edr/internal/mcp"
	"ai-edr/internal/modelservice"
	"ai-edr/internal/operatorcli"

	tea "github.com/charmbracelet/bubbletea"
)

type operatorSettingsMsg struct {
	id       uint64
	decision operatorcli.SettingsDecision
	profile  config.Config
	err      error
}

func (m *AgentModel) refreshOperatorStatus() bool {
	theme, validTheme := NormalizeTerminalTheme(m.operatorConfig().TerminalTheme)
	themeChanged := validTheme && theme != selectedTerminalTheme
	if themeChanged {
		ConfigureTerminalPreferences(theme)
	}
	status := operatorcli.PrivacyStatus()
	if status == m.startupInfo.PrivacySummary && !themeChanged {
		return false
	}
	m.startupInfo.PrivacySummary = status
	m.bannerCache = ""
	m.bannerCacheW = 0
	return true
}

func (m *AgentModel) cancelOperatorSetting() {
	m.settingsCancel()
	m.settingsCancel = nil
	m.settingsRequest = ""
	m.settingsAttempts = 0
	m.settingsID++
	m.appendLine("info", "已取消设置请求。", "operator settings")
	m.returnToLiveTail()
	m.recalcLayout()
	m.refreshViewport()
	m.scheduleInputCursorAnchor()
}

func (m *AgentModel) requestOperatorSetting(text string) tea.Cmd {
	if m.running || m.pendingAsk != nil || m.operatorWorkCancel != nil || m.settingsCancel != nil || m.consoleConnecting {
		m.appendLine("info", "请完成或停止当前请求后再调整设置，输入已保留。", "operator settings")
		m.refreshViewport()
		return nil
	}
	if len(text) > 8192 || len(m.draftImages) > 0 {
		m.appendLine("info", "设置请求请使用 8 KiB 以内的纯文本。", "operator settings")
		m.refreshViewport()
		return nil
	}
	m.clearInputDraft()
	m.resetInputUndo()
	m.historyIdx = -1
	m.returnToLiveTail()
	defer func() { m.recalcLayout(); m.refreshViewport(); m.scheduleInputCursorAnchor() }()
	if text == "" {
		m.appendLine("info", "直接描述要查询或调整的设置，例如 /settings 开启智能脱敏。\n设置语句会发送给当前模型，由模型理解整句话，再由 Agent 校验并执行。普通输入也支持修改设置。", "operator settings")
		return nil
	}
	m.settingsRequest, m.settingsAttempts = text, 0
	return m.requestSettingsAttempt(nil)
}

func (m *AgentModel) requestSettingsAttempt(failure *operatorcli.SettingsFailure) tea.Cmd {
	parent := m.balanceCtx
	if parent == nil {
		parent = context.Background()
	}
	cfg := m.operatorConfig()
	m.settingsAttempts++
	text := m.settingsRequest
	if failure == nil {
		m.appendLine("info", "正在交给主模型 "+cfg.ModelDisplayInfo()+" 理解设置 → 生成配置操作 → 执行 → 回读验证与生效检查。", "settings model request")
	} else {
		m.appendLine("info", fmt.Sprintf("设置操作未完成，已将失败原因和最新配置交回主模型自动修正（%d/%d）。", m.settingsAttempts, operatorcli.MaxSettingsExecutionAttempts), "settings retry")
	}
	m.returnToLiveTail()
	m.recalcLayout()
	m.refreshViewport()
	// Keep the recovery path usable after an accidentally short timeout.
	cfg.LLMTimeoutSec = max(45, cfg.EffectiveLLMTimeout())
	ctx, cancel := context.WithTimeout(parent, time.Duration(cfg.LLMTimeoutSec)*time.Second)
	m.settingsCancel = cancel
	m.settingsID++
	id := m.settingsID
	return func() tea.Msg {
		defer cancel()
		decision, err := operatorcli.InterpretSettingsWithFailure(ctx, cfg, text, failure)
		if err == nil && decision.Action == "set_model" {
			primary := cfg.ConfigForModel(cfg.EffectiveModels()[0])
			models, catalogErr := primary.ListModelCatalog(ctx)
			if catalogErr != nil {
				err = errors.New("无法读取当前服务商的模型目录，本次未保存模型切换")
			} else if _, found := modelservice.FindCatalogModel(models, decision.ModelID); !found {
				err = errors.New("当前服务商的模型目录未列出该型号，请用 /model list 核对完整 ID")
			}
		}
		if err == nil {
			err = ctx.Err()
		}
		return operatorSettingsMsg{id: id, decision: decision, profile: cfg, err: err}
	}
}

func (m *AgentModel) applyOperatorSetting(msg operatorSettingsMsg) tea.Cmd {
	if m.quitting || m.settingsCancel == nil || msg.id != m.settingsID {
		return nil
	}
	m.settingsCancel = nil
	if msg.err == nil && msg.decision.Action == "refresh_model_catalog" {
		return m.requestModelCatalog()
	}
	var cmd tea.Cmd
	if msg.err != nil {
		if retry := m.retryOperatorSetting(msg, msg.err); retry != nil {
			return retry
		}
		m.appendLine("error", msg.err.Error(), "operator settings")
	} else {
		text, err := m.saveOperatorSetting(msg.decision, msg.profile)
		if err == nil {
			text, err = operatorcli.VerifySettingsExecution(msg.decision, text)
		}
		if err == nil && m.ctrl != nil && settingsNeedConnection(msg.decision) {
			return m.beginModeSwitch(modeRequest{argument: "reload", settings: &msg, result: text})
		}
		if err != nil {
			if retry := m.retryOperatorSetting(msg, err); retry != nil {
				return retry
			}
			m.appendLine("error", err.Error(), "operator settings")
		} else {
			if msg.decision.Action == "remember_pattern" {
				m.appendLine("settings_result", operatorcli.PatternSettingSummary(msg.decision), text)
				m.lines[len(m.lines)-1].collapsed = true
			} else {
				summary := compactSettingsResult(text)
				m.appendLine("settings_result", summary, text)
				m.lines[len(m.lines)-1].collapsed = summary != text
			}
			switch msg.decision.Action {
			case "balance_on", "balance_off", "set_balance_interval":
				cmd = m.refreshBalance(time.Now(), false)
			}
		}
	}
	m.refreshOperatorStatus()
	m.returnToLiveTail()
	m.recalcLayout()
	m.refreshViewport()
	m.scheduleInputCursorAnchor()
	return cmd
}

func compactSettingsResult(text string) string {
	if strings.Count(text, "\n") <= 14 {
		return text
	}
	var lines []string
	changes := 0
	for _, line := range strings.Split(text, "\n") {
		switch {
		case len(lines) == 0:
			lines = append(lines, line)
		case strings.HasPrefix(line, "- `") && changes < 4:
			lines = append(lines, line)
			changes++
		case strings.HasPrefix(line, "检查结果："), strings.HasPrefix(line, "是否需要重启："), strings.HasPrefix(line, "当前会话："):
			lines = append(lines, line)
		}
	}
	return strings.Join(lines, "\n") + "\n完整变更、生效检查和备份位置见展开详情。"
}

func (m *AgentModel) retryOperatorSetting(msg operatorSettingsMsg, err error) tea.Cmd {
	if m.settingsRequest == "" || m.settingsAttempts >= operatorcli.MaxSettingsExecutionAttempts || errors.Is(err, context.Canceled) {
		return nil
	}
	return m.requestSettingsAttempt(&operatorcli.SettingsFailure{Decision: msg.decision, Reason: err.Error()})
}

func (m *AgentModel) saveOperatorSetting(decision operatorcli.SettingsDecision, profile config.Config) (string, error) {
	if decision.Action == "config_patch" {
		return config.ApplyOperatorConfigPatch(decision.Changes)
	}
	if text, handled, err := operatorcli.ApplyPrivacySetting(decision); handled {
		return text, err
	}
	switch decision.Action {
	case "deepseek_tools_on", "deepseek_tools_off":
		enabled := decision.Action == "deepseek_tools_on"
		tools, err := config.SetOperatorDeepSeekToolsEnabled(enabled)
		if err != nil {
			return "", err
		}
		return deepSeekToolsStatus(tools), nil
	case "deepseek_tools_status":
		return deepSeekToolsStatus(m.operatorConfig().DeepSeekTools), nil
	case "thinking_status", "set_thinking":
		return m.applyThinkingSetting(decision)
	case "llm_timeout_status", "set_llm_timeout":
		if decision.Action == "set_llm_timeout" {
			if err := config.SaveOperatorLLMTimeout(*decision.LLMTimeout); err != nil {
				return "", err
			}
		}
		cfg := m.operatorConfig()
		text := fmt.Sprintf("模型请求超时 · %d 秒", cfg.EffectiveLLMTimeout())
		if cfg.LLMTimeoutSec == 0 {
			text += "（默认）"
		}
		if decision.Action == "set_llm_timeout" {
			text = "已保存" + text
		}
		return text, nil
	case "mcp_status":
		return mcp.FormatServerStatus(), nil
	case "console_status":
		return consolePortList()
	case "console_profile_status", "set_console_baud":
		cfg := m.operatorConfig()
		if !cfg.IsConsoleProfile() {
			return "当前配置未保存 Console 连接。", nil
		}
		prefix := "已保存的 Console 波特率"
		if decision.Action == "set_console_baud" {
			if err := config.SaveOperatorConsoleBaud(*decision.ConsoleBaud); err != nil {
				return "", err
			}
			cfg.ConsoleBaud = *decision.ConsoleBaud
			prefix = "已更新 Console 波特率"
		}
		baud := "自动匹配"
		if cfg.ConsoleBaud != 0 {
			baud = strconv.Itoa(cfg.ConsoleBaud)
		}
		text := prefix + " · " + baud
		if decision.Action == "console_profile_status" && strings.TrimSpace(cfg.ConsolePort) != "" {
			text += " · " + strings.TrimSpace(cfg.ConsolePort)
		}
		return text, nil
	case "console_open_saved":
		return "应用已保存的 Console 连接。", nil
	case "balance_status":
		return m.balanceSettingsText(), nil
	case "balance_on", "balance_off", "set_balance_interval":
		field, value := "enabled", strconv.FormatBool(decision.Action == "balance_on")
		if decision.Action == "set_balance_interval" {
			field, value = "interval_sec", strconv.Itoa(*decision.BalanceInterval)
		}
		_, err := config.SaveOperatorBalanceSetting(profile, field, value)
		if err != nil {
			return "", err
		}
		return m.balanceSettingsText(), nil
	case "model_status":
		cfg := m.operatorConfig()
		primary := cfg.ConfigForModel(cfg.EffectiveModels()[0])
		caps := primary.EffectiveModelCapabilities()
		vision := "主模型仅支持文字输入"
		switch {
		case strings.EqualFold(primary.VisionMode, "disabled"):
			vision = "图像输入已关闭"
		case strings.EqualFold(primary.VisionMode, "enabled"):
			vision = "图像输入已手动开启"
		case caps.SupportsVision:
			vision = "支持图像输入"
		case caps.VisionSource == "safe-default":
			vision = "图像输入尚未确认"
		}
		return fmt.Sprintf("当前主模型 · %s · %s · 输出预算 %d tokens", cfg.ModelDisplayInfo(), vision, caps.ReservedOutputTokens), nil
	case "set_model", "set_context", "set_output_budget", "set_vision":
		return savePrimarySetting(profile, decision)
	case "theme_status":
		return "终端主题 · " + selectedTerminalTheme, nil
	case "set_theme":
		if err := config.SaveOperatorTerminalTheme(decision.Theme); err != nil {
			return "", fmt.Errorf("保存终端主题失败: %w", err)
		}
		ConfigureTerminalPreferences(decision.Theme)
		m.bannerCache = ""
		return "已保存终端主题 · " + decision.Theme, nil
	default:
		return "本次没有修改设置。配置文件各项均可用 /settings 加自然语言调整；请说明要修改的配置和目标值，缺少信息时模型会具体询问。", nil
	}
}

func savePrimarySetting(profile config.Config, decision operatorcli.SettingsDecision) (string, error) {
	var key, value, label string
	switch decision.Action {
	case "set_model":
		key, value, label = "model_name", decision.ModelID, "主模型 · "+decision.ModelID
	case "set_context":
		key, value = "context_window_tokens", strconv.Itoa(*decision.Context)
		label = "主模型上下文 · " + value + " tokens"
		if *decision.Context == 0 {
			label = "主模型上下文 · 自动读取"
		}
	case "set_output_budget":
		key, value = "reserved_output_tokens", strconv.Itoa(*decision.Output)
		label = "主模型输出预算 · " + value + " tokens"
		if *decision.Output == 0 {
			label = "主模型输出预算 · 自动"
		}
	case "set_vision":
		key, value = "vision_mode", decision.Vision
		display := map[string]string{"auto": "自动识别", "enabled": "开启", "disabled": "关闭"}
		label = "主模型图像输入 · " + display[value]
	}
	if err := config.SaveOperatorPrimarySetting(profile, key, value); err != nil {
		return "", err
	}
	return "已保存" + label + "。重新启动可应用此设置。", nil
}

func (m *AgentModel) applyThinkingSetting(decision operatorcli.SettingsDecision) (string, error) {
	if !primaryModelConfig().IsDeepSeek() {
		return "思考模式设置适用于 DeepSeek 主模型。", nil
	}
	if decision.Action == "thinking_status" {
		return thinkingStatusText(config.GlobalConfig), nil
	}
	mode, effort := "enabled", "auto"
	switch decision.Thinking {
	case "auto":
		mode = "auto"
	case "on":
	case "off":
		mode = "disabled"
	case "low", "high", "max":
		effort = decision.Thinking
	default:
		return "", fmt.Errorf("当前设置请求未给出可用的思考模式")
	}
	if _, err := m.persistThinkingMode(mode, effort); err != nil {
		return "", err
	}
	return "已更新 DeepSeek 思考模式。\n" + thinkingStatusText(config.GlobalConfig), nil
}

func (m *AgentModel) operatorConfig() config.Config {
	cfg := config.OperatorRuntimeSnapshot(config.GlobalConfig)
	if m.operatorCatalog != nil {
		cfg, _ = cfg.WithPrimaryCatalogObservation(*m.operatorCatalog)
	}
	return cfg
}

func deepSeekToolsStatus(tools config.DeepSeekToolsConfig) string {
	if tools.Enabled && tools.HasKey() {
		return "DeepSeek 扩展已开启，供后续 /media 请求使用。"
	}
	if !tools.HasKey() {
		return "DeepSeek 扩展已关闭，尚未录入扩展 API Key。"
	}
	return "DeepSeek 扩展已关闭。"
}

func operatorPrivacyHeader(summary string) string {
	if _, state, ok := strings.Cut(summary, " · "); ok {
		value, _, _ := strings.Cut(state, " · ")
		return "智能脱敏 " + value
	}
	return ""
}

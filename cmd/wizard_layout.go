package main

import (
	"fmt"
	"strconv"
	"strings"

	"ai-edr/internal/config"
	"ai-edr/internal/modelservice"
	"ai-edr/internal/tui"
	"ai-edr/internal/ui"
	"github.com/AlecAivazis/survey/v2"
	"github.com/spf13/viper"
)

type wizardOption struct{ Value, Title, Note string }

func (o wizardOption) label() string { return o.Title + "（" + o.Note + "）" }
func wizardOptionLabels(options []wizardOption) []string {
	labels := make([]string, 0, len(options))
	for _, option := range options {
		labels = append(labels, option.label())
	}
	return labels
}
func wizardOptionLabel(options []wizardOption, value string) string {
	for _, option := range options {
		if option.Value == value {
			return option.label()
		}
	}
	return options[0].label()
}
func wizardOptionValue(options []wizardOption, label string) (string, bool) {
	for _, option := range options {
		if label == option.label() || label == option.Value {
			return option.Value, true
		}
	}
	return "", false
}

var wizardModes = []wizardOption{
	{"local", "本地任务", "操作当前电脑，默认"},
	{"single", "管理 1 台设备", "远程连接或 Console 串口"},
	{"fleet", "管理多台服务器", "集中选择目标、批量执行"},
}
var wizardProtocols = []wizardOption{
	{"ssh", "SSH", "加密远程终端，推荐"},
	{"sftp", "SFTP", "仅文件管理，不执行命令"},
	{"console", "Console", "AI 通过串口执行设备命令"},
	{"telnet", "Telnet", "旧设备远程终端"},
	{"ftp", "FTP", "文件传输，可配置 TLS"},
}
var wizardAPIProtocols = []wizardOption{
	{"auto", "自动选择", "按服务商适配，推荐"},
	{"openai_chat", "Chat Completions", "通用兼容接口"},
	{"openai_responses", "Responses", "OpenAI 响应接口"},
	{"anthropic_messages", "Anthropic Messages", "Claude 消息接口"},
}

var wizardThemes = []wizardOption{
	{"auto", "自动适应终端背景", "推荐，跟随终端明暗"},
	{"dark", "深色主题", "固定深色，适合夜间"},
	{"light", "日间主题", "固定浅色，适合明亮环境"},
}
var wizardThinkingModes = []wizardOption{
	{"auto", "自动思考", "默认开启，兼顾速度与效果"},
	{"off", "关闭思考", "直接回答，适合简单任务"},
	{"max", "深度思考 max", "耗时较长，适合复杂分析"},
}

func validateWizardTargetCount(value interface{}) error {
	n, err := strconv.Atoi(strings.TrimSpace(fmt.Sprint(value)))
	if err != nil || n < 1 || n > 100 {
		return fmt.Errorf("请输入 1–100 的整数")
	}
	return nil
}

func wizardRemoteProtocols() []wizardOption {
	options := make([]wizardOption, 0, len(wizardProtocols)-1)
	for _, option := range wizardProtocols {
		if option.Value != "console" {
			options = append(options, option)
		}
	}
	return options
}

func wizardDefaultProvider(saved string) string {
	saved = config.CanonicalProviderID(saved)
	if preset, ok := config.FindProvider(saved); ok {
		return wizardProviderLabel(string(preset.ID))
	}
	if saved == "custom" {
		return wizardProviderOptions[len(wizardProviderOptions)-1]
	}
	return wizardRecommendedProvider
}

func wizardToggleLabel(name string, enabled bool, purpose string) string {
	state := "默认关闭"
	if enabled {
		state = "默认开启"
	}
	return name + "（" + state + "；" + purpose + "）？"
}
func wizardSection(number int, title, note string) {
	if activeWizard != nil && activeWizard.replaying() {
		return
	}
	fmt.Printf("\n%s\n", ui.TerminalText(fmt.Sprintf("[%d/5] %s（%s）", number, title, note)))
}
func wizardDefaultMode() string {
	if targets := viper.Get("targets"); targets != nil {
		var entries []map[string]interface{}
		if err := viper.UnmarshalKey("targets", &entries); err == nil && len(entries) > 0 {
			return "fleet"
		}
	}
	protocol := strings.ToLower(strings.TrimSpace(viper.GetString("target_protocol")))
	if protocol == "" && strings.TrimSpace(viper.GetString("ssh_host")) != "" {
		return "single"
	}
	if protocol != "" && protocol != "local" {
		return "single"
	}
	return "local"
}

// Choices remain in memory until the final save, including privacy settings.
func configureWizardPreferences() (func() error, error) {
	wizardSection(3, "常用设置", "终端外观与隐私保护")
	var choice string
	if err := askOne(&survey.Select{Message: "终端主题（调整背景与文字对比度）:", Options: wizardThemeOptions, Default: wizardThemeDefault(viper.GetString("terminal_theme")), Help: "自动跟随终端明暗；也可固定深色或浅色。"}, &choice); err != nil {
		return nil, err
	}
	theme := wizardTerminalTheme(choice)
	wizardSet("terminal_theme", theme)
	tui.ConfigureTerminalPreferences(theme)
	privacy, err := modelservice.LoadPrivacyPreference()
	if err != nil {
		return nil, err
	}
	if activeWizard == nil || !activeWizard.replaying() {
		fmt.Println("智能脱敏：推荐关闭，请按任务需要自行选择。")
		fmt.Println("  关闭：保留完整任务信息，设备定位和工具执行更直接；文本中的真实地址、账号或凭据可能发送给所选模型。")
		fmt.Println("  开启：敏感值在本机替换和还原，工具按原有权限继续执行；模型看不到真实地址，地址段推理可能受影响，原图和音频需本机提取或另行授权。")
	}
	enabled := privacy.Enabled
	if err := askOne(&survey.Confirm{Message: "智能脱敏（推荐关闭，自行选择）:", Default: enabled, Help: "沿用已有选择。开启后模型接收替换值，工具参数在本机还原并按原权限执行；地址段推理及原图、音频处理可能受影响。关闭时任务文本按原文发送。"}, &enabled); err != nil {
		return nil, err
	}
	wizardSet("privacy.enabled", enabled)
	if enabled {
		if err := configureWizardPrivacyEngine(); err != nil {
			return nil, err
		}
	}
	return func() error {
		// privacy.enabled is saved with the rest of the draft. Updating the
		// separate preference here could change an existing profile before
		// saveCurrentConfig succeeds.
		if enabled {
			_, err := modelservice.EnsureBuiltinPrivacyFile()
			return err
		}
		return nil
	}, nil
}

func showWizardSummary(mode string) {
	wizardSection(5, "保存配置", "核对已选择的功能，不显示密钥")
	fmt.Println("管理方式：" + wizardOptionLabel(wizardModes, mode))
	fmt.Printf("主模型：%s / %s\n", viper.GetString("provider"), viper.GetString("model_name"))
	fmt.Println("终端主题：" + wizardThemeDefault(viper.GetString("terminal_theme")))
	fmt.Println("联网搜索：" + wizardOnOff(viper.GetBool("search.enabled")))
	fmt.Println("DeepSeek 扩展：" + wizardOnOff(viper.GetBool("deepseek_tools.enabled")))
	fmt.Println("智能脱敏：" + wizardOnOff(viper.GetBool("privacy.enabled")))
	if viper.GetBool("privacy.enabled") {
		fmt.Println("脱敏方式：" + wizardOptionLabel(wizardPrivacyEngines, viper.GetString("privacy.engine")))
		if viper.GetString("privacy.engine") == "local_ai" {
			fmt.Printf("脱敏模型：%s / %s\n", viper.GetString("privacy.local_ai.provider"), viper.GetString("privacy.local_ai.model_name"))
		}
	}
}
func wizardOnOff(enabled bool) string {
	if enabled {
		return "开启"
	}
	return "关闭"
}

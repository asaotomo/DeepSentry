package main

import (
	"fmt"
	"os"
	"strconv"
	"strings"

	"ai-edr/internal/config"
	"ai-edr/internal/executor"
	"ai-edr/internal/serialconsole"

	"github.com/AlecAivazis/survey/v2"
	"github.com/spf13/viper"
	"golang.org/x/term"
)

func promptConsoleCredential(prompt string, secret bool, stop <-chan struct{}) (string, error) {
	select {
	case <-stop:
		return "", fmt.Errorf("Console 登录已取消")
	default:
	}
	if !term.IsTerminal(int(os.Stdin.Fd())) || !term.IsTerminal(int(os.Stderr.Fd())) {
		return "", fmt.Errorf("设备要求登录，请在交互式终端输入账号和密码")
	}
	var value string
	var question survey.Prompt = &survey.Input{Message: prompt + "（仅发送给设备，不交给模型）:"}
	if secret {
		question = &survey.Password{Message: prompt + "（隐藏输入，仅发送给设备）:"}
	}
	// Executor startup output can be captured for the TUI banner. Credentials
	// must use the real terminal, outside that capture and the audit reporter.
	err := askOne(question, &value, survey.WithStdio(os.Stdin, os.Stderr, os.Stderr))
	return value, err
}

var _ executor.ConsoleAuthPrompt = promptConsoleCredential

func configureConsole() error {
	return runWizardNavigation(configureConsolePages)
}

func configureConsolePages() error {
	const autoPort = "自动识别本机串口（只有一个明确设备时使用）"
	const manualPort = "手动填写串口（指定 COM 号或设备路径）"
	port := strings.TrimSpace(viper.GetString("console_port"))
	options := []string{autoPort}
	defaultChoice := autoPort
	foundDefault := port == ""
	ports, err := serialconsole.List()
	if err != nil {
		fmt.Println("无法列出本机串口，可以手动指定端口。")
	}
	for _, candidate := range ports {
		options = append(options, candidate.Name)
		if candidate.Name == port {
			defaultChoice = candidate.Name
			foundDefault = true
		}
	}
	options = append(options, manualPort)
	if !foundDefault {
		defaultChoice = manualPort
	}
	var choice string
	if err := askOne(&survey.Select{
		Message: "Console 串口（连接交换机等设备的串口线）:", Options: options, Default: defaultChoice,
		Help: "只有一个明确的设备时才会自动连接。多个设备或虚拟串口请手动指定。",
	}, &choice); err != nil {
		return err
	}
	switch choice {
	case autoPort:
		port = ""
	case manualPort:
		if err := askOne(&survey.Input{
			Message: "串口设备路径:", Default: port,
			Help: "例如 /dev/cu.usbserial-1410、/dev/ttyUSB0 或 COM3。",
		}, &port, survey.WithValidator(survey.Required), survey.WithValidator(func(input interface{}) error {
			return serialconsole.ValidateSettings(strings.TrimSpace(fmt.Sprint(input)), 0)
		})); err != nil {
			return err
		}
	default:
		port = choice
	}
	baudText := strconv.Itoa(viper.GetInt("console_baud"))
	if err := askOne(&survey.Input{
		Message: "Console 波特率（0 自动，静默设备需指定速率）:", Default: baudText,
		Help: "自动模式只监听设备输出。设备静默时请填设备手册指定的速率，例如 9600 或 115200。",
	}, &baudText, survey.WithValidator(func(input interface{}) error {
		baud, err := strconv.Atoi(strings.TrimSpace(fmt.Sprint(input)))
		if err != nil {
			return fmt.Errorf("请输入数字，0 表示自动识别")
		}
		return serialconsole.ValidateSettings("", baud)
	})); err != nil {
		return err
	}
	baud, _ := strconv.Atoi(strings.TrimSpace(baudText))
	deviceType := viper.GetString("console_device_type")
	if deviceType == "" {
		deviceType = "auto"
	}
	if err := askOne(&survey.Select{Message: "设备类型（AI 按设备语法排查，通常选自动）:", Options: []string{"auto", "huawei", "h3c", "ruijie", "cisco", "juniper", "fortinet", "linux", "generic"}, Default: deviceType}, &deviceType); err != nil {
		return err
	}
	prompt := viper.GetString("console_prompt")
	if err := askOne(&survey.Input{Message: "设备提示符（可空自动识别，如 <Switch> 或 Router#）:", Default: prompt}, &prompt); err != nil {
		return err
	}
	fmt.Println("设备要求登录时会请你输入账号或密码；登录信息只发送给串口设备，不保存、不交给模型。")
	clearSingleTargetConfig()
	wizardSet("targets", []config.TargetConfig(nil))
	wizardSet("target_protocol", "console")
	wizardSet("console_port", strings.TrimSpace(port))
	wizardSet("console_baud", baud)
	wizardSet("console_device_type", deviceType)
	wizardSet("console_prompt", strings.TrimSpace(prompt))
	return nil
}

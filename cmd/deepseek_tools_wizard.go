package main

import (
	"fmt"
	"strings"

	"ai-edr/internal/ui"

	"github.com/AlecAivazis/survey/v2"
	"github.com/spf13/viper"
)

func configureDeepSeekTools() error {
	enabled := viper.GetBool("deepseek_tools.enabled")
	if err := askOne(&survey.Confirm{
		Message: wizardToggleLabel("DeepSeek 媒体扩展", enabled, "补充 OCR、转写与语音"),
		Default: enabled,
		Help:    "开启后，可调用 DeepSeek 网页、OCR、录音转写和语音合成。关闭后，主模型已有能力与本地工具照常可用。扩展调用按服务商规则计费。",
	}, &enabled); err != nil {
		return err
	}
	if !enabled {
		wizardSet("deepseek_tools.enabled", false)
		return nil
	}
	primaryKey := strings.TrimSpace(viper.GetString("api_key"))
	if strings.EqualFold(primaryKey, "none") {
		primaryKey = ""
	}
	if strings.EqualFold(strings.TrimSpace(viper.GetString("provider")), "deepseek") && primaryKey != "" {
		wizardSet("deepseek_tools.api_key", primaryKey)
		wizardSet("deepseek_tools.enabled", true)
		fmt.Println(ui.Prefix("✅", "[OK]") + "DeepSeek 扩展能力沿用当前主模型 API Key")
		return nil
	}
	oldKey := strings.TrimSpace(viper.GetString("deepseek_tools.api_key"))
	if strings.EqualFold(oldKey, "none") {
		oldKey = ""
	}
	message := "DeepSeek 扩展能力 API Key（必填）:"
	if oldKey != "" {
		message = "DeepSeek 扩展能力 API Key（回车沿用已保存密钥）:"
	}
	var key string
	if err := askOne(&survey.Password{Message: message}, &key, survey.WithValidator(func(value interface{}) error {
		entered := strings.TrimSpace(fmt.Sprint(value))
		if entered == "" && oldKey == "" || strings.EqualFold(entered, "none") {
			return fmt.Errorf("请输入可用的 DeepSeek API Key")
		}
		return nil
	})); err != nil {
		return err
	}
	if key = strings.TrimSpace(key); key == "" {
		key = oldKey
	}
	wizardSet("deepseek_tools.api_key", key)
	wizardSet("deepseek_tools.enabled", true)
	return nil
}

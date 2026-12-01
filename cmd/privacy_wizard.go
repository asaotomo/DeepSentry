package main

import (
	"context"
	"fmt"
	"strings"
	"time"

	"ai-edr/internal/modelservice"
	"github.com/AlecAivazis/survey/v2"
	"github.com/spf13/viper"
)

var wizardPrivacyEngines = []wizardOption{
	{"rules", "正则映射", "速度快，按内置及自定义规则替换，本机还原"},
	{"local_ai", "本地小模型 + 正则", "增加语义识别，需要本地服务，耗时随模型变化"},
}
var wizardPrivacyProviders = []wizardOption{
	{"lmstudio", "LM Studio", "本机已加载模型，默认端口 1234"},
	{"ollama", "Ollama", "本机已安装模型，默认端口 11434"},
	{"vllm", "vLLM", "使用已部署的推理服务，默认端口 8000"},
	{"custom", "自定义 AI 接口", "OpenAI Chat 兼容地址，文本会发送到该地址"},
}
var wizardPrivacyFailures = []wizardOption{
	{"rules", "回退正则并继续", "推荐，显示提示，语义识别范围可能减少"},
	{"pause", "暂停本次请求", "本地模型不可用或超时时先停止，不发送本轮内容"},
}

func configureWizardPrivacyEngine() error {
	var choice string
	if err := askOne(&survey.Select{Message: "脱敏方式（替换及还原均在本机完成）:", Options: wizardOptionLabels(wizardPrivacyEngines), Default: wizardOptionLabel(wizardPrivacyEngines, viper.GetString("privacy.engine"))}, &choice); err != nil {
		return err
	}
	engine, _ := wizardOptionValue(wizardPrivacyEngines, choice)
	wizardSet("privacy.engine", engine)
	if engine != "local_ai" {
		return nil
	}
	if activeWizard == nil || !activeWizard.replaying() {
		fmt.Println("小模型可能漏识别或误判，也会增加等待时间；先用真实任务验证效果。映射只留在本机内存，主模型仍使用原有配置。")
	}
	if err := askOne(&survey.Select{Message: "本地脱敏服务（单独选择服务商）:", Options: wizardOptionLabels(wizardPrivacyProviders), Default: wizardOptionLabel(wizardPrivacyProviders, viper.GetString("privacy.local_ai.provider"))}, &choice); err != nil {
		return err
	}
	provider, _ := wizardOptionValue(wizardPrivacyProviders, choice)
	savedProvider := viper.GetString("privacy.local_ai.provider")
	local := modelservice.LocalPrivacyDefaults(modelservice.LocalPrivacyConfig{Provider: provider})
	if savedProvider == provider {
		local.APIURL = viper.GetString("privacy.local_ai.api_url")
		local.APIKey = viper.GetString("privacy.local_ai.api_key")
		local.ModelName = viper.GetString("privacy.local_ai.model_name")
		local = modelservice.LocalPrivacyDefaults(local)
	}
	if provider == "custom" && savedProvider != provider {
		local.APIURL = ""
	}
	var address, key string
	if err := askOne(&survey.Input{Message: "脱敏接口地址（本机或你信任的私有服务）:", Default: local.APIURL, Help: "回环地址只访问本机；若填远端地址，待识别资料会发到该地址。不要填写线上主模型地址。"}, &address, survey.WithValidator(func(value interface{}) error {
		check := local
		check.APIURL = strings.TrimSpace(fmt.Sprint(value))
		return modelservice.ValidatePrivacyRuntimeConfig(modelservice.PrivacyRuntimeConfig{LocalAI: check})
	})); err != nil {
		return err
	}
	if err := askOne(&survey.Password{Message: "脱敏接口 API Key（可空，输入隐藏）:", Help: "同一地址回车沿用已保存密钥；未开启认证可留空。"}, &key); err != nil {
		return err
	}
	address, key = strings.TrimSpace(address), strings.TrimSpace(key)
	if key == "" && strings.TrimRight(address, "/") == strings.TrimRight(local.APIURL, "/") {
		key = local.APIKey
	}
	local.APIURL, local.APIKey = address, key
	var ids []string
	if activeWizard == nil || !activeWizard.replaying() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		ids, _ = modelservice.LocalPrivacyModels(ctx, local)
		cancel()
		if len(ids) == 0 {
			fmt.Println("暂未读取到模型目录，可以手动填写已安装模型的 ID；不会自动下载模型。")
		}
	}
	if err := askOne(&survey.Input{Message: "脱敏小模型 ID（选服务实际加载的模型）:", Default: local.ModelName, Suggest: wizardModelSuggestions(provider, ids...), Help: "按 Tab 查看候选；小模型仅识别实体，命令规划仍交给主模型。"}, &local.ModelName, survey.WithValidator(survey.Required)); err != nil {
		return err
	}
	if err := askOne(&survey.Select{Message: "本地模型失败时（超时、离线或响应无效）:", Options: wizardOptionLabels(wizardPrivacyFailures), Default: wizardOptionLabel(wizardPrivacyFailures, viper.GetString("privacy.local_ai.on_failure"))}, &choice); err != nil {
		return err
	}
	local.OnFailure, _ = wizardOptionValue(wizardPrivacyFailures, choice)
	if err := modelservice.ValidatePrivacyRuntimeConfig(modelservice.PrivacyRuntimeConfig{Engine: engine, LocalAI: local}); err != nil {
		return err
	}
	for name, value := range map[string]any{"provider": provider, "api_url": local.APIURL, "api_key": local.APIKey, "model_name": strings.TrimSpace(local.ModelName), "on_failure": local.OnFailure} {
		wizardSet("privacy.local_ai."+name, value)
	}
	return nil
}

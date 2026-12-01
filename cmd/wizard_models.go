package main

import (
	"context"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"ai-edr/internal/config"
	"ai-edr/internal/modelservice"
	"ai-edr/internal/ui"

	"github.com/AlecAivazis/survey/v2"
	"github.com/spf13/viper"
)

type wizardModelAnswers struct {
	ApiURL          string `survey:"api_url"`
	Protocol        string `survey:"api_protocol"`
	ModelName       string `survey:"model_name"`
	ApiKey          string `survey:"api_key"`
	ModelParameterB string `survey:"model_parameter_b"`
	ContextChoice   string `survey:"context_window_choice"`
	sameModel       bool
}

func askWizardModelConfig(provider, defaultURL, defaultModel, urlHelp string, local bool, saved config.Config) (wizardModelAnswers, modelservice.Model, error) {
	var answers wizardModelAnswers
	sameProvider := strings.EqualFold(saved.Provider, provider)
	savedURL := strings.TrimRight(strings.TrimSpace(saved.ApiURL), "/")
	savedKey := strings.TrimSpace(saved.ApiKey)
	savedModel := strings.TrimSpace(saved.ModelName)
	if sameProvider && savedURL != "" {
		defaultURL = savedURL
	}
	keyHelp := "填写此地址的 API Key。本地或未开启鉴权的服务可留空。"
	if sameProvider && savedKey != "" && !strings.EqualFold(savedKey, "none") {
		keyHelp += " 地址相同时，回车沿用已保存的密钥。"
	}
	protocols := []string{"auto", config.ProtocolOpenAIChat, config.ProtocolAnthropicMessages, config.ProtocolOpenAIResponses}
	protocolDefault := "auto"
	if sameProvider && slices.Contains(protocols, saved.APIProtocol) {
		protocolDefault = saved.APIProtocol
	}
	if err := ask([]*survey.Question{
		{Name: "api_url", Prompt: &survey.Input{
			Message: ui.Prefix("🌐", "[URL]") + "API 地址（模型服务入口）:", Default: defaultURL, Help: urlHelp,
		}, Validate: survey.Required},
		{Name: "api_key", Prompt: &survey.Password{
			Message: ui.Prefix("🔑", "[KEY]") + "API Key（身份验证，输入隐藏）:", Help: keyHelp,
		}},
		{Name: "api_protocol", Prompt: &survey.Select{
			Message: ui.Prefix("🔌", "[API]") + "API 协议（通常选自动，中转按实际接口选择）:", Options: wizardOptionLabels(wizardAPIProtocols), Default: wizardOptionLabel(wizardAPIProtocols, protocolDefault),
		}},
	}, &answers); err != nil {
		return answers, modelservice.Model{}, err
	}
	protocol, ok := wizardOptionValue(wizardAPIProtocols, answers.Protocol)
	if !ok {
		return answers, modelservice.Model{}, fmt.Errorf("未知 API 协议选项")
	}
	answers.Protocol = protocol
	answers.ApiURL = strings.TrimSpace(answers.ApiURL)
	answers.ApiKey = strings.TrimSpace(answers.ApiKey)
	sameConnection := sameProvider && strings.TrimRight(answers.ApiURL, "/") == savedURL
	if sameConnection && answers.ApiKey == "" && !strings.EqualFold(savedKey, "none") {
		answers.ApiKey = savedKey
	}
	if local {
		defaultModel = ""
	}
	if sameConnection && savedModel != "" && (!local || viper.InConfig("model_name") || viper.InConfig("models")) {
		defaultModel = savedModel
	}
	keyForCatalog := answers.ApiKey
	if strings.EqualFold(keyForCatalog, "none") {
		keyForCatalog = ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	var ids []string
	var catalog []modelservice.Model
	var catalogErr error
	request := config.Config{Provider: provider, APIProtocol: answers.Protocol, ApiURL: answers.ApiURL, ApiKey: keyForCatalog, ControllerProxy: config.GlobalConfig.ControllerProxy}
	if local && provider != "lmstudio" && provider != "llamacpp" {
		ids, catalogErr = config.DiscoverLocalModels(ctx, answers.ApiURL, keyForCatalog)
	} else {
		catalog, catalogErr = request.ListModelCatalog(ctx)
		for _, model := range catalog {
			ids = append(ids, model.ID)
		}
	}
	cancel()
	if len(ids) > 0 {
		fmt.Printf("%s服务端返回 %d 个可用模型。选择时按 Tab 查看。\n", ui.Prefix("✅", "[OK]"), len(ids))
		_, listed := modelservice.FindCatalogModel(catalog, defaultModel)
		if !listed && !slices.Contains(ids, defaultModel) {
			defaultModel = ""
			if len(ids) == 1 {
				defaultModel = ids[0]
			}
		}
	} else if catalogErr != nil {
		fmt.Printf("%s暂时无法读取模型目录（%v）。可以手动填写 Model ID。\n", ui.Prefix("⚠️", "[WARN]"), catalogErr)
	} else {
		fmt.Printf("%s该地址未列出可用于对话的模型。可以手动填写 Model ID。\n", ui.Prefix("ℹ️", "[INFO]"))
	}
	if err := askOne(&survey.Input{
		Message: ui.Prefix("🧠", "[MODEL]") + "模型名称（选择账号实际可用型号）:",
		Default: defaultModel,
		Suggest: wizardModelSuggestions(provider, ids...),
		Help:    "按 Tab 查看候选，也可以填写服务商控制台给出的 Model ID。",
	}, &answers.ModelName, survey.WithValidator(survey.Required)); err != nil {
		return answers, modelservice.Model{}, err
	}
	answers.ModelName = strings.TrimSpace(answers.ModelName)
	answers.sameModel = sameConnection && answers.ModelName == savedModel
	selected, found := modelservice.FindCatalogModel(catalog, answers.ModelName)
	if found {
		selected = request.DescribeCatalogModel(context.Background(), selected)
		fmt.Printf("%s模型目录 · %s\n", ui.Prefix("ℹ️", "[INFO]"), modelservice.CatalogSummary(selected))
	}
	contextDefault := contextWindowAutoChoice
	if answers.sameModel {
		contextDefault = contextWindowDefaultChoice(saved.ContextWindowTokens)
	}
	if err := askOne(&survey.Select{
		Message: ui.Prefix("📏", "[CTX]") + "模型上下文（一次能处理的资料量）:",
		Options: contextWindowChoices, Default: contextDefault,
		Help: "自动优先采用服务端报告的上下文或本地运行值。也可以指定精确长度。",
	}, &answers.ContextChoice); err != nil {
		return answers, selected, err
	}
	if local {
		parameterDefault := "0"
		if answers.sameModel {
			parameterDefault = strconv.FormatFloat(saved.ModelParameterB, 'f', -1, 64)
		}
		if err := askOne(&survey.Input{
			Message: ui.Prefix("🧠", "[MODEL]") + "模型参数量（B，用于指令密度适配）:", Default: parameterDefault,
			Help: "模型名已含 14b/20b/30b/70b 时可留 0 自动识别。",
		}, &answers.ModelParameterB, survey.WithValidator(func(value interface{}) error {
			n, err := strconv.ParseFloat(strings.TrimSpace(fmt.Sprint(value)), 64)
			if err != nil || math.IsNaN(n) || n < 0 || n > 1000 {
				return fmt.Errorf("请输入 0-1000 的数字")
			}
			return nil
		})); err != nil {
			return answers, selected, err
		}
	}
	return answers, selected, nil
}

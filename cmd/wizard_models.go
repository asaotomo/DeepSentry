package main

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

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
		keyHelp += " 地址相同时，回车沿用已保存的密钥，输入 none 清除。"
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
	if sameConnection && answers.ApiKey == "" {
		answers.ApiKey = savedKey
	}
	if strings.EqualFold(answers.ApiKey, "none") {
		answers.ApiKey = ""
	}
	// A fresh profile has provider defaults too. Only an explicitly
	// configured model at the same endpoint should survive a catalog mismatch.
	retain := ""
	if sameConnection && (viper.InConfig("model_name") || viper.InConfig("models")) {
		retain = savedModel
	}
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	request := config.Config{Provider: provider, APIProtocol: answers.Protocol, ApiURL: answers.ApiURL, ApiKey: answers.ApiKey, ControllerProxy: config.GlobalConfig.ControllerProxy}
	prompt, catalog, hint := wizardModelPrompt(ctx, request, defaultModel, retain)
	cancel()
	if activeWizard == nil || !activeWizard.replaying() {
		fmt.Println(hint)
	}
	if err := askOne(prompt, &answers.ModelName, survey.WithValidator(validateWizardModelID)); err != nil {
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

func wizardModelPrompt(ctx context.Context, request config.Config, preset, saved string) (*survey.Input, []modelservice.Model, string) {
	provider := request.Provider
	local := config.IsLocalProvider(provider)
	if local {
		preset = "" // Only this installation knows which models are loaded.
	}
	var ids []string
	var catalog []modelservice.Model
	var err error
	if local && provider != "lmstudio" && provider != "llamacpp" {
		ids, err = config.DiscoverLocalModels(ctx, request.ApiURL, request.ApiKey)
	} else {
		catalog, err = request.ListModelCatalog(ctx)
		for _, model := range catalog {
			ids = append(ids, model.ID)
		}
	}
	prompt := &survey.Input{
		Message: ui.Prefix("🧠", "[MODEL]") + "模型名称（Model ID）:",
		Default: firstNonEmptyString(saved, preset),
		Help:    "可直接输入完整的模型 ID，包括自定义部署名或别名。",
	}
	recommended := config.ProviderModelSuggestions(provider)
	if len(ids) == 0 {
		hint := wizardModelCatalogHint(err)
		if len(recommended) > 0 && !local {
			prompt.Suggest = wizardModelSuggestions(provider, recommended...)
			hint += "按 Tab 查看内置候选（未验证账号权限），也可手动填写。"
		} else {
			hint += "请手动填写模型 ID。"
		}
		return prompt, catalog, hint
	}

	hint := fmt.Sprintf("%s服务端列出 %d 个模型，按 Tab 查看或输入关键词后按 Tab 筛选。", ui.Prefix("ℹ️", "[INFO]"), len(ids))
	listedID := prompt.Default
	if model, ok := modelservice.FindCatalogModel(catalog, listedID); ok {
		listedID = model.ID // Keep the user's alias in the actual request.
	}
	if !slices.Contains(ids, listedID) {
		switch {
		case saved != "":
			hint += "已保存的 ID 未在目录中列出，回车保留。"
		case len(ids) == 1:
			prompt.Default = ids[0]
		default:
			prompt.Default = ""
		}
	}
	// The server list is authoritative for Tab. Rank exact matches first and
	// keep the remaining order, including case-sensitive deployment names.
	rank := make(map[string]int, len(recommended)+1)
	for i, id := range recommended {
		rank[id] = len(recommended) - i
	}
	rank[listedID] = len(recommended) + 1
	slices.SortStableFunc(ids, func(a, b string) int { return rank[b] - rank[a] })
	prompt.Suggest = wizardModelSuggestions(provider, ids...)
	return prompt, catalog, hint
}

func wizardModelCatalogHint(err error) string {
	if err == nil {
		return ui.Prefix("ℹ️", "[INFO]") + "服务端未列出对话模型。"
	}
	// A failed local request can contain a private endpoint in its URL.
	var requestErr *url.Error
	reason := err.Error()
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		reason = "请求超时"
	case errors.As(err, &requestErr):
		reason = "请检查服务地址和网络连接"
	case strings.Contains(reason, "HTTP 401"), strings.Contains(reason, "HTTP 403"):
		reason += "，请检查密钥和目录权限"
	}
	return ui.Prefix("⚠️", "[WARN]") + "无法读取模型目录（" + reason + "）。"
}

func validateWizardModelID(value interface{}) error {
	id, ok := value.(string)
	if !ok || strings.TrimSpace(id) == "" || strings.IndexFunc(id, unicode.IsControl) >= 0 {
		return fmt.Errorf("请填写非空的模型 ID，不能含换行或控制字符")
	}
	return nil
}

package modelservice

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode"
)

// A deployment's version also applies to its model list. Never copy arbitrary
// chat parameters (credentials, signatures, etc.) to a second endpoint.
var catalogVersionQuery = regexp.MustCompile(`^api-version=([0-9]{4}-[0-9]{2}-[0-9]{2}(-preview)?|v?[0-9]{1,4}(\.[0-9]{1,4})?|preview)$`)

func isOpenRouterHost(host string) bool {
	switch strings.ToLower(host) {
	case "openrouter.ai", "us.openrouter.ai", "eu.openrouter.ai":
		return true
	default:
		return false
	}
}

func deploymentCatalogAddress(provider, protocol, raw string) (string, string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Hostname() == "" || u.User != nil || u.ForceQuery || u.Fragment != "" || u.RawPath != "" ||
		(u.RawQuery != "" && !catalogVersionQuery.MatchString(u.RawQuery)) {
		return "", "", errors.New("模型地址无法用于目录查询")
	}
	path := strings.TrimRight(u.Path, "/")
	for _, suffix := range []string{"/chat/completions", "/responses", "/messages", "/language-models", "/models"} {
		if strings.HasSuffix(path, suffix) {
			path = strings.TrimSuffix(path, suffix)
			break
		}
	}
	kind := "compatible"
	host := strings.ToLower(u.Hostname())
	switch {
	case provider == "lmstudio":
		kind = "lmstudio"
	case provider == "llamacpp":
		kind = "llamacpp"
		if !strings.HasSuffix(path, "/v1") {
			path += "/v1"
		}
	case provider == "ollama":
		kind = "ollama"
		path = strings.TrimSuffix(path, "/v1")
	case host == "api.deepseek.com":
		kind = "deepseek"
		if path == "/anthropic" || path == "/anthropic/v1" {
			path = ""
		}
	case host == "generativelanguage.googleapis.com" && provider == "google":
		kind = "gemini"
		path = strings.TrimSuffix(path, "/openai")
		if path == "" {
			path = "/v1beta"
		}
	case host == "api.x.ai" || host == "us.api.x.ai":
		kind = "xai"
		if path == "" {
			path = "/v1"
		}
	case isOpenRouterHost(host):
		kind = "openrouter"
		if path == "" {
			path = "/api/v1"
		}
	case protocol == "anthropic_messages" || (provider == "anthropic" && (protocol == "auto" || protocol == "")):
		kind = "anthropic"
		if host == "api.anthropic.com" && path == "" {
			path = "/v1"
		}
	}
	u.Path = path
	return kind, u.String(), nil
}

// ListDeploymentModels reads the catalog at the configured chat endpoint's
// origin, with the same account credential and no redirect or failover.
func ListDeploymentModels(ctx context.Context, provider, protocol, endpoint, key string, transport http.RoundTripper) ([]Model, error) {
	kind, base, err := deploymentCatalogAddress(provider, protocol, endpoint)
	if err != nil {
		return nil, err
	}
	key = strings.TrimSpace(key)
	if strings.EqualFold(key, "none") {
		key = ""
	}
	models, err := listModels(ctx, kind, base, key, transport)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	available := models[:0]
	for _, model := range models {
		id := model.ID
		if strings.TrimSpace(id) != id || len(id) > 256 || strings.IndexFunc(id, unicode.IsControl) >= 0 || seen[id] {
			continue
		}
		if kind == "gemini" && len(model.Methods) > 0 && !slices.Contains(model.Methods, "generateContent") {
			continue
		}
		if kind == "deepseek" && id == DefaultDeepSeekModel {
			// DeepSeek documents these legacy request IDs as aliases of its
			// listed Flash model, even when /models omits the aliases.
			for _, alias := range []string{"deepseek-v4-flash", "deepseek-v4-flash-vision-exp"} {
				if !slices.Contains(model.Aliases, alias) {
					model.Aliases = append(model.Aliases, alias)
				}
			}
		}
		seen[id] = true
		available = append(available, model)
	}
	return available, nil
}

// FindCatalogModel prefers an exact model ID and accepts an unambiguous alias.
func FindCatalogModel(models []Model, id string) (Model, bool) {
	var alias Model
	aliasMatches := 0
	for _, model := range models {
		if model.ID == id {
			return model, true
		}
		if slices.Contains(model.Aliases, id) {
			alias = model
			aliasMatches++
		}
	}
	if aliasMatches == 1 {
		return alias, true
	}
	return Model{}, false
}

func CatalogVisionMode(model Model) string {
	if model.ImageInput != nil {
		if *model.ImageInput {
			return "enabled"
		}
		return "disabled"
	}
	if len(model.InputModalities) == 0 {
		return "auto"
	}
	for _, modality := range model.InputModalities {
		if strings.EqualFold(strings.TrimSpace(modality), "image") {
			return "enabled"
		}
	}
	return "disabled"
}

func CatalogSummary(model Model) string {
	parts := []string{model.ID}
	if model.ContextWindow > 0 {
		parts = append(parts, fmt.Sprintf("上下文 %d tokens", model.ContextWindow))
	} else if model.ConfiguredContext <= 0 && model.TrainingContext <= 0 {
		parts = append(parts, "上下文未报告")
	}
	if model.ConfiguredContext > 0 {
		parts = append(parts, fmt.Sprintf("配置上下文 %d tokens", model.ConfiguredContext))
	}
	if model.TrainingContext > 0 {
		parts = append(parts, fmt.Sprintf("训练上下文 %d tokens", model.TrainingContext))
	}
	if model.MaxInputTokens > 0 {
		parts = append(parts, fmt.Sprintf("最大输入 %d tokens", model.MaxInputTokens))
	}
	if model.MaxOutputTokens > 0 {
		parts = append(parts, fmt.Sprintf("最大输出 %d tokens", model.MaxOutputTokens))
	}
	type catalogField struct {
		title  string
		values []string
	}
	fields := []catalogField{
		{title: "输入", values: model.InputModalities},
		{title: "输出", values: model.OutputModalities},
	}
	if model.Effort != nil {
		fields = append(fields,
			catalogField{title: "思考档位", values: model.Effort.Levels},
			catalogField{title: "默认思考", values: []string{model.Effort.Default}},
		)
	}
	for _, field := range fields {
		var labels []string
		for _, value := range field.values {
			if len(value) <= 48 && value != "" && strings.IndexFunc(value, unicode.IsControl) < 0 {
				labels = append(labels, value)
			}
		}
		if len(labels) > 0 {
			parts = append(parts, field.title+" "+strings.Join(labels, ", "))
		}
	}
	switch CatalogVisionMode(model) {
	case "enabled":
		parts = append(parts, "支持图像输入")
	case "disabled":
		parts = append(parts, "不支持图像输入")
	default:
		parts = append(parts, "图像能力未报告")
	}
	if model.PDFInput != nil {
		if *model.PDFInput {
			parts = append(parts, "支持 PDF 输入")
		} else {
			parts = append(parts, "不支持 PDF 输入")
		}
	}
	return strings.Join(parts, " · ")
}

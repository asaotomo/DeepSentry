package modelservice

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type CatalogEndpoint struct {
	Base   string
	KeyEnv string
}

// CatalogPreset describes read-only model enumeration and its authentication.
func CatalogPreset(provider string) (CatalogEndpoint, bool) {
	var preset CatalogEndpoint
	switch provider {
	case "deepseek":
		preset = CatalogEndpoint{deepSeekURL, "DEEPSEEK_API_KEY"}
	case "gemini":
		preset = CatalogEndpoint{"https://generativelanguage.googleapis.com/v1beta", "GEMINI_API_KEY"}
	case "anthropic":
		preset = CatalogEndpoint{"https://api.anthropic.com/v1", "ANTHROPIC_API_KEY"}
	case "openai":
		preset = CatalogEndpoint{"https://api.openai.com/v1", "OPENAI_API_KEY"}
	case "openrouter":
		preset = CatalogEndpoint{"https://openrouter.ai/api/v1", "OPENROUTER_API_KEY"}
	case "xai":
		preset = CatalogEndpoint{"https://api.x.ai/v1", "XAI_API_KEY"}
	case "ollama":
		preset = CatalogEndpoint{Base: "http://127.0.0.1:11434"}
	case "lmstudio":
		preset = CatalogEndpoint{Base: "http://127.0.0.1:1234"}
	case "llamacpp":
		preset = CatalogEndpoint{Base: "http://127.0.0.1:8080/v1"}
	case "compatible":
		preset = CatalogEndpoint{}
	default:
		return preset, false
	}
	return preset, true
}

type Effort struct {
	Levels  []string `json:"supported_levels,omitempty"`
	Default string   `json:"default_level,omitempty"`
}

// The model list may omit capability metadata. An omitted field is unknown.
type Model struct {
	ID                string   `json:"id"`
	Name              string   `json:"name,omitempty"`
	Aliases           []string `json:"aliases,omitempty"`
	ContextWindow     int      `json:"context_window,omitempty"`
	ConfiguredContext int      `json:"configured_context,omitempty"`
	TrainingContext   int      `json:"training_context,omitempty"`
	MaxInputTokens    int      `json:"max_input_tokens,omitempty"`
	MaxOutputTokens   int      `json:"max_output_tokens,omitempty"`
	InputModalities   []string `json:"input_modalities,omitempty"`
	OutputModalities  []string `json:"output_modalities,omitempty"`
	ImageInput        *bool    `json:"image_input,omitempty"`
	TrainedForToolUse *bool    `json:"trained_for_tool_use,omitempty"`
	PDFInput          *bool    `json:"pdf_input,omitempty"`
	Effort            *Effort  `json:"effort,omitempty"`
	Methods           []string `json:"methods,omitempty"`
	Capabilities      []string `json:"capabilities,omitempty"`
	Lifecycle         string   `json:"lifecycle,omitempty"`
}

func ListModels(ctx context.Context, provider, base, key string) ([]Model, error) {
	if provider == "compatible" && base != "" {
		_, normalized, err := deploymentCatalogAddress(provider, "", base)
		if err != nil {
			return nil, err
		}
		base = normalized
	}
	return listModels(ctx, provider, base, key, nil)
}

func listModels(ctx context.Context, provider, base, key string, transport http.RoundTripper) ([]Model, error) {
	preset, ok := CatalogPreset(provider)
	if !ok {
		return nil, errors.New("未知模型目录服务商")
	}
	if base == "" {
		base = preset.Base
	}
	if provider == "llamacpp" {
		_, normalized, err := deploymentCatalogAddress(provider, "", base)
		if err != nil {
			return nil, err
		}
		base = normalized
	}
	base, rawQuery, hasQuery := strings.Cut(base, "?")
	if hasQuery && (!catalogVersionQuery.MatchString(rawQuery) || provider == "ollama" || provider == "lmstudio" || provider == "llamacpp" || provider == "xai") {
		return nil, errors.New("模型地址无法用于目录查询")
	}
	c, err := newClient(provider, base, key)
	if err != nil {
		return nil, err
	}
	c.http.Transport = transport
	switch provider {
	case "ollama":
		return c.listOllama(ctx)
	case "lmstudio":
		return c.listLMStudio(ctx)
	case "xai":
		return c.listXAILanguageModels(ctx)
	}
	models := make([]Model, 0)
	seen := make(map[string]bool)
	var query url.Values
	path := "/models"
	if provider == "openrouter" && c.key != "" && isOpenRouterHost(c.base.Hostname()) {
		// The authenticated catalog reflects account provider preferences and guardrails.
		path = "/models/user"
	}
	for range 100 {
		if hasQuery {
			if query == nil {
				query = make(url.Values)
			}
			query.Set("api-version", strings.TrimPrefix(rawQuery, "api-version="))
		}
		data, err := c.catalogJSON(ctx, path, query)
		if err != nil {
			return nil, err
		}
		var page []Model
		switch provider {
		case "gemini":
			page, query, err = geminiPage(data)
		case "anthropic":
			page, query, err = anthropicPage(data)
		default:
			page, err = compatibleModels(provider, data)
			query = nil
		}
		if err != nil {
			return nil, err
		}
		for _, m := range page {
			if m.ID == "" {
				return nil, errors.New("模型目录返回缺少 ID 的模型")
			}
			models = append(models, m)
		}
		if len(query) == 0 {
			return models, nil
		}
		cursor := query.Encode()
		if seen[cursor] {
			return nil, errors.New("模型目录返回了重复的分页标记")
		}
		seen[cursor] = true
	}
	return nil, errors.New("模型目录超过 100 页")
}

func (c *client) catalogJSON(ctx context.Context, path string, query url.Values) ([]byte, error) {
	data, _, err := c.request(ctx, http.MethodGet, path, query, "", nil, 0)
	if err != nil {
		return nil, err
	}
	return jsonResponse(data)
}

func geminiPage(data []byte) ([]Model, url.Values, error) {
	var page struct {
		Models []struct {
			Name, DisplayName                 string
			InputTokenLimit, OutputTokenLimit int
			SupportedGenerationMethods        []string
		}
		NextPageToken string
	}
	if err := json.Unmarshal(data, &page); err != nil || page.Models == nil {
		return nil, nil, errors.New("Gemini 模型目录格式无效")
	}
	models := make([]Model, 0, len(page.Models))
	for _, m := range page.Models {
		models = append(models, Model{
			ID: strings.TrimPrefix(m.Name, "models/"), Name: m.DisplayName, MaxInputTokens: m.InputTokenLimit,
			MaxOutputTokens: m.OutputTokenLimit, Methods: m.SupportedGenerationMethods,
		})
	}
	if page.NextPageToken == "" {
		return models, nil, nil
	}
	return models, url.Values{"pageToken": {page.NextPageToken}}, nil
}

func anthropicPage(data []byte) ([]Model, url.Values, error) {
	type support struct{ Supported *bool }
	var page struct {
		Data []struct {
			ID, Lifecycle string
			DisplayName   string `json:"display_name"`
			MaxInput      int    `json:"max_input_tokens"`
			MaxOutput     int    `json:"max_tokens"`
			Capabilities  struct {
				Image support `json:"image_input"`
				PDF   support `json:"pdf_input"`
			}
		}
		HasMore bool   `json:"has_more"`
		LastID  string `json:"last_id"`
	}
	if err := json.Unmarshal(data, &page); err != nil || page.Data == nil || (page.HasMore && page.LastID == "") {
		return nil, nil, errors.New("Anthropic 模型目录格式无效")
	}
	models := make([]Model, 0, len(page.Data))
	for _, m := range page.Data {
		models = append(models, Model{ID: m.ID, Name: m.DisplayName, MaxInputTokens: m.MaxInput, MaxOutputTokens: m.MaxOutput,
			Lifecycle: m.Lifecycle, ImageInput: m.Capabilities.Image.Supported, PDFInput: m.Capabilities.PDF.Supported})
	}
	if !page.HasMore {
		return models, nil, nil
	}
	return models, url.Values{"after_id": {page.LastID}}, nil
}

func (c *client) listXAILanguageModels(ctx context.Context) ([]Model, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	// The general listing may also contain image generation models. Use it
	// only to fill context lengths for models in the chat/vision directory.
	inventory := make(chan []Model, 1)
	go func() {
		ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
		defer cancel()
		data, err := c.catalogJSON(ctx, "/models", nil)
		var models []Model
		if err == nil {
			models, _ = compatibleModels("xai", data)
		}
		inventory <- models
	}()
	data, err := c.catalogJSON(ctx, "/language-models", nil)
	if err != nil {
		return nil, err
	}
	models, err := xaiModels(data)
	if err != nil {
		return nil, err
	}
	select {
	case available := <-inventory:
		for i := range models {
			if models[i].ContextWindow == 0 {
				if entry, found := FindCatalogModel(available, models[i].ID); found {
					models[i].ContextWindow = entry.ContextWindow
				}
			}
		}
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	return models, nil
}

func xaiModels(data []byte) ([]Model, error) {
	var catalog struct {
		Models []struct {
			Model
			ContextLength int `json:"context_length"`
			Capabilities  struct {
				Effort  []string `json:"reasoning_effort"`
				Default string   `json:"default_reasoning_effort"`
			} `json:"capabilities"`
		} `json:"models"`
	}
	if err := json.Unmarshal(data, &catalog); err != nil || catalog.Models == nil {
		return nil, errors.New("xAI 模型目录格式无效")
	}
	models := make([]Model, 0, len(catalog.Models))
	for _, entry := range catalog.Models {
		m := entry.Model
		if m.ID == "" {
			return nil, errors.New("模型目录返回缺少 ID 的模型")
		}
		if m.ContextWindow == 0 {
			m.ContextWindow = entry.ContextLength
		}
		if len(entry.Capabilities.Effort) > 0 || entry.Capabilities.Default != "" {
			m.Effort = &Effort{Levels: entry.Capabilities.Effort, Default: entry.Capabilities.Default}
		}
		models = append(models, m)
	}
	return models, nil
}

func compatibleModels(provider string, data []byte) ([]Model, error) {
	var list struct {
		Data []struct {
			Model
			ContextLength int `json:"context_length"`
			Meta          struct {
				TrainingContext int `json:"n_ctx_train"`
			} `json:"meta"`
			Architecture struct {
				Input  []string `json:"input_modalities"`
				Output []string `json:"output_modalities"`
			}
			TopProvider struct {
				MaxCompletion int `json:"max_completion_tokens"`
			} `json:"top_provider"`
		}
	}
	if err := json.Unmarshal(data, &list); err != nil || list.Data == nil {
		return nil, errors.New("兼容模型目录格式无效")
	}
	models := make([]Model, 0, len(list.Data))
	for _, entry := range list.Data {
		m := entry.Model
		if m.ContextWindow == 0 {
			m.ContextWindow = entry.ContextLength
		}
		if provider == "llamacpp" && m.TrainingContext == 0 {
			m.TrainingContext = entry.Meta.TrainingContext
		}
		if m.MaxOutputTokens == 0 {
			m.MaxOutputTokens = entry.TopProvider.MaxCompletion
		}
		if len(m.InputModalities) == 0 {
			m.InputModalities = entry.Architecture.Input
		}
		if len(m.OutputModalities) == 0 {
			m.OutputModalities = entry.Architecture.Output
		}
		models = append(models, m)
	}
	return models, nil
}

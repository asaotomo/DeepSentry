package modelservice

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
)

func (c *client) listLMStudio(ctx context.Context) ([]Model, error) {
	base := *c.base
	base.Path = strings.TrimSuffix(strings.TrimRight(base.Path, "/"), "/v1")
	native := *c
	native.base = &base
	data, _, err := native.request(ctx, http.MethodGet, "/api/v1/models", nil, "", nil, 0)
	if err != nil {
		var status *modelHTTPStatus
		if errors.As(err, &status) && (status.code == http.StatusNotFound || status.code == http.StatusMethodNotAllowed || status.code == http.StatusNotImplemented) {
			return listModels(ctx, "compatible", base.JoinPath("v1").String(), c.key, c.http.Transport)
		}
		return nil, err
	}
	data, err = jsonResponse(data)
	if err != nil {
		return nil, err
	}
	return lmstudioModels(data)
}

func lmstudioModels(data []byte) ([]Model, error) {
	var catalog struct {
		Models []struct {
			Type             string
			Key              string
			DisplayName      string `json:"display_name"`
			MaxContextLength int    `json:"max_context_length"`
			Capabilities     struct {
				Vision            *bool `json:"vision"`
				TrainedForToolUse *bool `json:"trained_for_tool_use"`
			}
			Loaded []struct {
				ID     string
				Config struct {
					ContextLength int `json:"context_length"`
				}
			} `json:"loaded_instances"`
		}
	}
	if err := json.Unmarshal(data, &catalog); err != nil || catalog.Models == nil {
		return nil, errors.New("LM Studio 模型目录格式无效")
	}
	models := make([]Model, 0, len(catalog.Models))
	for _, entry := range catalog.Models {
		if entry.Key == "" || (entry.Type != "" && entry.Type != "llm") {
			continue
		}
		model := Model{ID: entry.Key, Name: entry.DisplayName, ContextWindow: entry.MaxContextLength,
			ImageInput: entry.Capabilities.Vision, TrainedForToolUse: entry.Capabilities.TrainedForToolUse}
		for _, loaded := range entry.Loaded {
			length := loaded.Config.ContextLength
			if length > 0 && (model.ConfiguredContext == 0 || length < model.ConfiguredContext) {
				model.ConfiguredContext = length
			}
			if loaded.ID != "" && loaded.ID != entry.Key {
				instance := model
				instance.ID = loaded.ID
				instance.ConfiguredContext = length
				models = append(models, instance)
			}
		}
		models = append(models, model)
	}
	return models, nil
}

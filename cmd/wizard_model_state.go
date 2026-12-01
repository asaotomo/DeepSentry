package main

import (
	"fmt"
	"strings"

	"ai-edr/internal/config"
	"github.com/spf13/viper"
)

// The form stages a model in the top-level fields. For profiles with a model
// list, commit those choices to its actual primary, then restore the original
// inheritance defaults so fallback models keep their existing connection.
func stageWizardModelSelection(saved config.Config) error {
	if len(saved.Models) == 0 {
		return nil
	}
	var draft config.Config
	if err := viper.Unmarshal(&draft); err != nil {
		return fmt.Errorf("读取模型草稿: %w", err)
	}
	models := append([]config.ModelConfig(nil), saved.Models...)
	index := -1
	for i, model := range models {
		if strings.TrimSpace(model.Role) == "" || strings.EqualFold(model.Role, "primary") {
			index = i
			break
		}
	}
	if index < 0 {
		return fmt.Errorf("无法定位已有主模型")
	}
	primary := &models[index]
	primary.Provider, primary.APIProtocol = draft.Provider, draft.APIProtocol
	primary.APIURL, primary.APIKey = draft.ApiURL, draft.ApiKey
	primary.ModelName, primary.ModelProfile = draft.ModelName, draft.ModelProfile
	primary.ContextWindowTokens, primary.VisionMode = draft.ContextWindowTokens, draft.VisionMode
	if primary.ContextWindowTokens == 0 {
		// Zero inherits the restored top-level window; -1 explicitly means auto.
		primary.ContextWindowTokens = -1
	}
	wizardSet("models", models)
	for key, value := range map[string]any{
		"provider": saved.Provider, "api_protocol": saved.APIProtocol,
		"api_url": saved.ApiURL, "api_key": saved.ApiKey,
		"model_name": saved.ModelName, "model_profile": saved.ModelProfile,
		"context_window_tokens": saved.ContextWindowTokens, "vision_mode": saved.VisionMode,
	} {
		wizardSet(key, value)
	}
	return nil
}

package operatorcli

import (
	"context"
	"fmt"
	"strings"
	"time"

	"ai-edr/internal/config"
	"ai-edr/internal/modelservice"
)

// loadPrimaryCatalog queries the already selected model's service. It also
// serves capability verification for a primary model lacking authoritative
// vision metadata.
func loadPrimaryCatalog(ctx context.Context, primary config.Config) ([]modelservice.Model, error) {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	return primary.ListModelCatalog(ctx)
}

type CatalogReport struct {
	Summary string
	Details string
}

// ModelPresets is shared by the terminal and the config-free CLI. A preset
// is not evidence that a particular account can use that model.
func ModelPresets(provider string) (string, error) {
	provider = config.CanonicalProviderID(provider)
	if provider == "gemini" {
		provider = string(config.ProviderGoogle)
	}
	var out strings.Builder
	if provider == "" {
		out.WriteString("内置模型 · 每行首项为默认值，账号权限以服务端为准")
		for _, preset := range config.AllProviders {
			id := string(preset.ID)
			if id != config.CanonicalProviderID(id) || preset.Model == "" {
				continue
			}
			fmt.Fprintf(&out, "\n%s  %s", id, strings.Join(config.ProviderModelSuggestions(id), "  "))
		}
		out.WriteString("\n本地服务、OpenRouter 和自定义网关请使用实际部署的 ID。")
		return out.String(), nil
	}
	preset, known := config.FindProvider(provider)
	if !known && provider != "custom" && provider != "compatible" {
		return "", fmt.Errorf("未找到该服务商。省略服务商名称可查看全部内置模型")
	}
	ids := config.ProviderModelSuggestions(provider)
	if len(ids) == 0 {
		return "此服务使用实际部署的模型 ID。请在服务控制台或当前连接的 /model list 中查看。", nil
	}
	fmt.Fprintf(&out, "%s · 内置候选，未验证账号权限", preset.DisplayName)
	for i, id := range ids {
		fmt.Fprintf(&out, "\n%s", id)
		if i == 0 {
			out.WriteString(" · 默认")
		}
		if m, ok := config.FindModelPreset(provider, id); ok {
			fmt.Fprintf(&out, " · 上下文 %d", m.ContextWindowTokens)
			if m.SupportsVision {
				out.WriteString(" · 支持图片")
			} else {
				out.WriteString(" · 仅文本")
			}
		}
	}
	return out.String(), nil
}

// PrimaryCatalog returns the catalog and a profile copy with matching live metadata.
func PrimaryCatalog(ctx context.Context, cfg config.Config) (CatalogReport, config.Config, error) {
	primary := cfg.ConfigForModel(cfg.EffectiveModels()[0])
	models, err := loadPrimaryCatalog(ctx, primary)
	if err != nil {
		return CatalogReport{}, cfg, fmt.Errorf("无法读取主模型账号的目录 · %w\n可用 /model presets 查看内置候选，当前配置未更改。", err)
	}
	current, found := modelservice.FindCatalogModel(models, primary.ModelName)
	if !found && primary.Provider == string(config.ProviderOllama) && strings.LastIndex(primary.ModelName, ":") <= strings.LastIndex(primary.ModelName, "/") {
		current, found = modelservice.FindCatalogModel(models, primary.ModelName+":latest")
	}
	if found {
		current = primary.DescribeCatalogModel(ctx, current)
	}
	if primary.Provider == string(config.ProviderOllama) {
		// /api/show can return a configured value for an unloaded model. The
		// runtime lookup uses the actual window of the running instance.
		observed := cfg
		if info, err := config.ApplyLocalRuntimeContext(ctx, &observed); err == nil {
			current.ConfiguredContext = info.ContextWindowTokens
			cfg = observed
		}
	} else {
		cfg.ApplyPrimaryCatalogModel(current)
	}
	return formatPrimaryCatalog(primary, models, current, found), cfg, nil
}

func primaryCatalogText(ctx context.Context, primary config.Config, modelID string) (string, error) {
	if modelID == "" {
		report, _, err := PrimaryCatalog(ctx, primary)
		return report.Details, err
	}
	models, err := loadPrimaryCatalog(ctx, primary)
	if err != nil {
		return "", fmt.Errorf("无法读取主模型账号的目录 · %w", err)
	}
	model, found := modelservice.FindCatalogModel(models, modelID)
	if !found {
		return "", fmt.Errorf("%s 的实时目录中没有型号 %q", primary.Provider, modelID)
	}
	model = primary.DescribeCatalogModel(ctx, model)
	return fmt.Sprintf("模型实时能力 · %s / %s\n%s", primary.Provider, modelID, modelservice.CatalogSummary(model)), nil
}

func formatPrimaryCatalog(primary config.Config, models []modelservice.Model, current modelservice.Model, known bool) CatalogReport {
	summary := fmt.Sprintf("主模型实时目录 · %s / %s · %d 个模型", primary.Provider, primary.ModelName, len(models))
	if known {
		summary += "\n当前 · " + modelservice.CatalogSummary(current)
	} else {
		summary += "\n目录未列出当前 ID，已保留配置。请核对账号权限或部署别名。"
	}
	var out strings.Builder
	out.WriteString(summary)
	for _, model := range models {
		if !known || model.ID != current.ID {
			fmt.Fprintf(&out, "\n%s", modelservice.CatalogSummary(model))
		}
	}
	return CatalogReport{Summary: summary, Details: out.String()}
}

func confirmPrimaryVision(ctx context.Context, primary config.Config) config.Config {
	switch primary.EffectiveModelCapabilities().VisionSource {
	case "config", "local-runtime", "live-catalog", "model-catalog":
		return primary
	}
	models, err := loadPrimaryCatalog(ctx, primary)
	if err == nil {
		if model, found := modelservice.FindCatalogModel(models, primary.ModelName); found {
			model = primary.DescribeCatalogModel(ctx, model)
			if mode := modelservice.CatalogVisionMode(model); mode != "auto" {
				primary.VisionMode = mode
			}
		}
	}
	return primary
}

package operatorcli

import (
	"context"
	"errors"
	"regexp"
	"strings"

	"ai-edr/internal/config"
	"ai-edr/internal/modelservice"
)

var errInvalidModelSelection = errors.New("切换主模型需写出完整型号，请用 /model list 核对。本次未保存")

// A display name can use spaces in place of hyphens, or join a version
// number to the preceding word. Keep namespaces, tags and decimal points.
var (
	modelWord       = regexp.MustCompile(`[a-zA-Z0-9_.:/@+\-]+`)
	modelNumber     = regexp.MustCompile(`([a-zA-Z])([0-9])`)
	modelWordSpaces = regexp.MustCompile(`[ \x{3000}]+`)
)

// Claude display names use a decimal release while API IDs use a hyphen.
var claudeVersion = regexp.MustCompile(`^(claude-(opus|sonnet|haiku|fable)-[0-9]+)\.([0-9]+)$`)

func settingModelKey(id string) string {
	id = modelWordSpaces.ReplaceAllString(id, "-")
	id = strings.ToLower(modelNumber.ReplaceAllString(id, "$1-$2"))
	return claudeVersion.ReplaceAllString(id, "$1-$3")
}

// Preserve the spelling in the user's request. In particular, a model's
// capitalization guess cannot break a tie between case-sensitive deployments.
func requestedModelID(utterance, candidate string) (string, bool) {
	if explicitModelID(utterance, candidate) {
		return candidate, true
	}
	if !validModelID(candidate) {
		return "", false
	}
	key := settingModelKey(candidate)
	words := modelWord.FindAllStringIndex(utterance, -1)
	var match string
	for i, first := range words {
		for j := i; j < len(words); j++ {
			if j > i && strings.Trim(utterance[words[j-1][1]:words[j][0]], " \u3000") != "" {
				break
			}
			raw := utterance[first[0]:words[j][1]]
			if len(raw) > 256 {
				break
			}
			normalized := settingModelKey(raw)
			if normalized == key {
				if match != "" && match != raw {
					return "", false
				}
				match = raw
				break
			}
			if !strings.HasPrefix(key, normalized+"-") {
				break
			}
		}
	}
	return match, match != ""
}

// ResolveSettingsModel checks the active account, even for built-in presets.
// Keep a requested alias (e.g. a rolling release) rather than pinning its target.
func ResolveSettingsModel(ctx context.Context, profile config.Config, requested string) (string, error) {
	if !validModelID(requested) {
		return "", errInvalidModelSelection
	}
	primary := profile.ConfigForModel(profile.EffectiveModels()[0])
	models, err := loadPrimaryCatalog(ctx, primary)
	if err != nil {
		return "", errors.New("无法读取当前服务商的模型目录，本次未保存模型切换")
	}
	return resolveSettingsModelID(models, requested)
}

func resolveSettingsModelID(models []modelservice.Model, requested string) (string, error) {
	if _, ok := modelservice.FindCatalogModel(models, requested); ok {
		return requested, nil
	}
	key := settingModelKey(requested)
	var match string
	ambiguous := errors.New("模型名称对应多个目录项，请用 /model list 核对大小写和完整 ID")
	for _, model := range models {
		for _, name := range append([]string{model.ID}, model.Aliases...) {
			if !validModelID(name) || settingModelKey(name) != key {
				continue
			}
			if match != "" && match != name {
				return "", ambiguous
			}
			match = name
		}
	}
	if match == "" {
		return "", errors.New("当前服务商的模型目录未列出该型号，请用 /model list 核对完整 ID")
	}
	if _, ok := modelservice.FindCatalogModel(models, match); !ok {
		return "", ambiguous
	}
	return match, nil
}

package config

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"ai-edr/internal/serialconsole"

	"gopkg.in/yaml.v3"
)

// SaveOperatorLLMTimeout updates the shared timeout in the active profile.
// The caller can apply the new value to future requests in its own session.
func SaveOperatorLLMTimeout(seconds int) error {
	if seconds < 0 || int64(seconds) > MaxLLMTimeoutSeconds {
		return errors.New("模型请求超时须为正整数秒，恢复默认时用 0")
	}
	return saveOperatorRootSetting("llm_timeout_sec", intNode(seconds))
}

// SaveOperatorConsoleBaud updates the saved serial profile without opening it.
func SaveOperatorConsoleBaud(baud int) error {
	if err := serialconsole.ValidateSettings("", baud); err != nil {
		return err
	}
	return saveOperatorRootSetting("console_baud", intNode(baud))
}

func saveOperatorRootSetting(key string, node *yaml.Node) error {
	envKey := "DEEPSENTRY_" + strings.ToUpper(key)
	if os.Getenv(envKey) != "" {
		return errors.New("该设置由环境变量 " + envKey + " 覆盖")
	}
	manageConfigMu.Lock()
	defer manageConfigMu.Unlock()
	path := resolveConfigPath("")
	doc, exists, err := loadConfigNode(path)
	if err != nil {
		return err
	}
	if !exists {
		return errors.New("当前配置文件不存在")
	}
	if key == "console_baud" {
		cfg, err := decodeConfigNode(doc)
		if err != nil {
			return err
		}
		if !cfg.IsConsoleProfile() {
			return errors.New("当前配置未保存 Console 连接，可在初始化时选择 Console")
		}
	}
	root := ensureConfigRoot(doc)
	key = originalConfigKey(root, key)
	if old := findMapValue(root, key); old != nil && old.Tag == node.Tag && old.Value == node.Value {
		return nil
	}
	if err := setConfigNodeAt(root, key, node); err != nil {
		return err
	}
	if err := validateConfigNode(doc); err != nil {
		return err
	}
	return writeOperatorSetting(path, doc, "", -1, key, node)
}

// SaveOperatorPrimarySetting updates the saved profile for the next launch.
// Running agent, chat, and scheduler sessions keep their runtime configuration.
func SaveOperatorPrimarySetting(active Config, key, value string) error {
	switch key {
	case "model_name", "context_window_tokens", "reserved_output_tokens":
	case "vision_mode":
		if value != "auto" && value != "enabled" && value != "disabled" {
			return errors.New("图像输入设置须为 auto、enabled 或 disabled")
		}
	default:
		return errors.New("不支持该主模型设置")
	}
	node, err := managedValueNode(key, value)
	if err != nil {
		return err
	}
	manageConfigMu.Lock()
	defer manageConfigMu.Unlock()
	path := resolveConfigPath("")
	doc, exists, err := loadConfigNode(path)
	if err != nil {
		return err
	}
	if !exists {
		return errors.New("当前配置文件不存在")
	}
	saved, err := decodeConfigNode(doc)
	if err != nil {
		return err
	}
	configured := saved.ConfigForModel(saved.EffectiveModels()[0])
	current := active.ConfigForModel(active.EffectiveModels()[0])
	if configured.Provider != current.Provider || configured.EffectiveAPIProtocol() != current.EffectiveAPIProtocol() || configured.ApiURL != current.ApiURL {
		return errors.New("已保存的模型服务与当前会话不同，请重新启动后再调整")
	}
	root := ensureConfigRoot(doc)
	modelsKey := originalConfigKey(root, "models")
	target, index, err := primarySettingsNode(root, modelsKey)
	if err != nil {
		return err
	}
	if index == -1 && os.Getenv("DEEPSENTRY_"+strings.ToUpper(key)) != "" {
		return errors.New("该设置由环境变量覆盖，请先清除覆盖再保存")
	}
	autoInherits := key == "context_window_tokens" && (saved.ContextWindowTokens > 0 || active.ContextWindowTokens > 0) ||
		key == "reserved_output_tokens" && (saved.ReservedOutputTokens > 0 || active.ReservedOutputTokens > 0)
	if node.Value == "0" && index >= 0 && autoInherits {
		// A zero model-chain value inherits the top-level limit. A negative
		// value already means automatic detection without inheriting it.
		node.Value = "-1"
	}
	key = originalConfigKey(target, key)
	if old := findMapValue(target, key); old != nil && old.Tag == node.Tag && old.Value == node.Value {
		return nil
	}
	if err := setConfigNodeAt(target, key, node); err != nil {
		return err
	}
	if err := validateConfigNode(doc); err != nil {
		return err
	}
	return writeOperatorSetting(path, doc, modelsKey, index, key, node)
}

// writeOperatorSetting is called under manageConfigMu after validation.
func writeOperatorSetting(path string, doc *yaml.Node, modelsKey string, index int, key string, node *yaml.Node) error {
	var data []byte
	var err error
	if strings.EqualFold(filepath.Ext(path), ".json") {
		data, err = patchPrimarySettingsJSON(path, modelsKey, index, key, node)
	} else {
		data, err = encodeConfigNode(doc)
	}
	if err != nil {
		return err
	}
	if _, err := backupConfig(path); err != nil {
		return err
	}
	return writeManagedBytes(path, data)
}

func primarySettingsNode(root *yaml.Node, modelsKey string) (*yaml.Node, int, error) {
	models := findMapValue(root, modelsKey)
	if models == nil || models.Tag == "!!null" || (models.Kind == yaml.SequenceNode && len(models.Content) == 0) {
		return root, -1, nil
	}
	if models.Kind == yaml.SequenceNode {
		for index, model := range models.Content {
			if model.Kind != yaml.MappingNode {
				break
			}
			role := readScalar(model, originalConfigKey(model, "role"))
			if strings.TrimSpace(role) == "" || strings.EqualFold(role, "primary") {
				return model, index, nil
			}
		}
	}
	return nil, -1, errors.New("无法在配置文件中定位主模型")
}

func patchPrimarySettingsJSON(path, modelsKey string, index int, key string, node *yaml.Node) ([]byte, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var root map[string]json.RawMessage
	if err := json.Unmarshal(data, &root); err != nil || root == nil {
		return nil, errors.New("无法读取 JSON 模型配置")
	}
	var scalar any
	if err := node.Decode(&scalar); err != nil {
		return nil, err
	}
	value, err := json.Marshal(scalar)
	if err != nil {
		return nil, err
	}
	target := root
	var models []map[string]json.RawMessage
	if index >= 0 {
		if err := json.Unmarshal(root[modelsKey], &models); err != nil || len(models) <= index || models[index] == nil {
			return nil, errors.New("无法读取 JSON 中的主模型")
		}
		target = models[index]
	}
	if sectionKey, field, nested := strings.Cut(key, "."); nested {
		section := make(map[string]json.RawMessage)
		if raw, exists := target[sectionKey]; exists {
			if err := json.Unmarshal(raw, &section); err != nil {
				return nil, errors.New("无法读取 JSON 中的设置分组")
			}
			if section == nil {
				section = make(map[string]json.RawMessage)
			}
		}
		section[field] = value
		target[sectionKey], err = json.Marshal(section)
		if err != nil {
			return nil, err
		}
	} else {
		target[key] = value
	}
	if index >= 0 {
		root[modelsKey], err = json.Marshal(models)
		if err != nil {
			return nil, err
		}
	}
	return json.MarshalIndent(root, "", "  ")
}

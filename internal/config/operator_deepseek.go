package config

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

func (c DeepSeekToolsConfig) HasKey() bool {
	key := strings.TrimSpace(c.APIKey)
	return key != "" && !strings.EqualFold(key, "none")
}

// SetOperatorDeepSeekThinking persists the existing pair of thinking settings
// without changing the format of the active profile.
func SetOperatorDeepSeekThinking(mode, effort string) (string, error) {
	changes := []struct{ key, value string }{
		{key: "thinking_mode", value: mode},
		{key: "reasoning_effort", value: effort},
	}
	manageConfigMu.Lock()
	defer manageConfigMu.Unlock()
	path := resolveConfigPath("")
	doc, exists, err := loadConfigNode(path)
	if err != nil {
		return "", err
	}
	if !exists {
		return "", errors.New("当前配置文件不存在")
	}
	root := ensureConfigRoot(doc)
	for i := range changes {
		change := &changes[i]
		node, err := managedValueNode(change.key, change.value)
		if err != nil {
			return "", err
		}
		change.key = originalConfigKey(root, change.key)
		if err := setConfigNodeAt(root, change.key, node); err != nil {
			return "", err
		}
	}
	const change = "已更新 DeepSeek 思考模式"
	if !strings.EqualFold(filepath.Ext(path), ".json") {
		return commitManagedConfig(path, doc, true, change)
	}
	if err := validateConfigNode(doc); err != nil {
		return "", err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	var raw map[string]json.RawMessage
	if json.Unmarshal(data, &raw) != nil || raw == nil {
		return "", errors.New("无法读取 JSON 配置的 DeepSeek 思考设置")
	}
	for _, change := range changes {
		raw[change.key], _ = json.Marshal(change.value)
	}
	data, err = json.MarshalIndent(raw, "", "  ")
	if err != nil {
		return "", err
	}
	return commitManagedConfigData(path, doc, true, change, data)
}

// SetOperatorDeepSeekToolsEnabled updates the active profile for the operator.
// It is not part of the Agent's generic configuration tools. Return a snapshot
// for the terminal's later requests without reloading unrelated runtime state.
func SetOperatorDeepSeekToolsEnabled(enabled bool) (DeepSeekToolsConfig, error) {
	manageConfigMu.Lock()
	defer manageConfigMu.Unlock()
	path := resolveConfigPath("")
	doc, exists, err := loadConfigNode(path)
	if err != nil {
		return DeepSeekToolsConfig{}, err
	}
	if !exists {
		return DeepSeekToolsConfig{}, errors.New("当前配置文件不存在")
	}
	cfg, err := decodeConfigNode(doc)
	if err != nil {
		return DeepSeekToolsConfig{}, err
	}
	tools := cfg.DeepSeekTools
	if enabled && !tools.HasKey() {
		return DeepSeekToolsConfig{}, errors.New("请通过 deepsentry --init 录入 DeepSeek 扩展 API Key，再开启扩展能力")
	}
	if tools.Enabled == enabled {
		return tools, nil
	}
	root := ensureConfigRoot(doc)
	sectionKey := originalConfigKey(root, "deepseek_tools")
	enabledKey := originalConfigKey(findMapValue(root, sectionKey), "enabled")
	var data []byte
	if strings.EqualFold(filepath.Ext(path), ".json") {
		// JSON flows can contain numbers or values whose literal encoding
		// shouldn't change in a single-field update.
		data, err = patchOperatorDeepSeekJSON(path, sectionKey, enabledKey, enabled)
	} else {
		if err = setConfigNodeAt(root, sectionKey+"."+enabledKey, boolNode(enabled)); err == nil {
			data, err = encodeConfigNode(doc)
		}
	}
	if err != nil {
		return DeepSeekToolsConfig{}, err
	}
	if _, err = backupConfig(path); err != nil {
		return DeepSeekToolsConfig{}, err
	}
	if err = writeManagedBytes(path, data); err != nil {
		return DeepSeekToolsConfig{}, err
	}
	tools.Enabled = enabled
	return tools, nil
}

func originalConfigKey(root *yaml.Node, key string) string {
	if root != nil && root.Kind == yaml.MappingNode {
		for i := 0; i+1 < len(root.Content); i += 2 {
			if current := root.Content[i].Value; strings.EqualFold(current, key) {
				return current
			}
		}
	}
	return key
}

func patchOperatorDeepSeekJSON(path, sectionKey, enabledKey string, enabled bool) ([]byte, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var root, section map[string]json.RawMessage
	if json.Unmarshal(data, &root) != nil || json.Unmarshal(root[sectionKey], &section) != nil || section == nil {
		return nil, errors.New("无法读取 JSON 配置的 DeepSeek 扩展设置")
	}
	section[enabledKey] = json.RawMessage(mapBool(enabled, "true", "false"))
	root[sectionKey], err = json.Marshal(section)
	if err != nil {
		return nil, err
	}
	return json.MarshalIndent(root, "", "  ")
}

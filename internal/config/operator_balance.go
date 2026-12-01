package config

import (
	"errors"

	"gopkg.in/yaml.v3"
)

// SaveOperatorBalanceSetting preserves the active account's query options and
// returns its updated configuration for the terminal's balance display.
func SaveOperatorBalanceSetting(active Config, field, value string) (BalanceQueryConfig, error) {
	if field != "enabled" && field != "interval_sec" {
		return BalanceQueryConfig{}, errors.New("不支持该余额显示设置")
	}
	node, err := managedValueNode("balance_query."+field, value)
	if err != nil {
		return BalanceQueryConfig{}, err
	}
	manageConfigMu.Lock()
	defer manageConfigMu.Unlock()
	path := resolveConfigPath("")
	doc, exists, err := loadConfigNode(path)
	if err != nil {
		return BalanceQueryConfig{}, err
	}
	if !exists {
		return BalanceQueryConfig{}, errors.New("当前配置文件不存在")
	}
	root := ensureConfigRoot(doc)
	modelsKey := originalConfigKey(root, "models")
	target, index, err := primarySettingsNode(root, modelsKey)
	if err != nil {
		return BalanceQueryConfig{}, err
	}
	group := originalConfigKey(target, "balance_query")
	if section := findMapValue(target, group); index >= 0 && (section == nil || section.Tag == "!!null") {
		// A primary without a balance query block inherits the top-level settings.
		target, index = root, -1
		group = originalConfigKey(root, "balance_query")
	}
	section := findMapValue(target, group)
	field = originalConfigKey(section, field)
	old := findMapValue(section, field)
	unchanged := old != nil && old.Tag == node.Tag && old.Value == node.Value
	if section != nil && section.Tag == "!!null" {
		section.Kind, section.Tag, section.Value = yaml.MappingNode, "!!map", ""
	}
	key := group + "." + field
	if err := setConfigNodeAt(target, key, node); err != nil {
		return BalanceQueryConfig{}, err
	}
	saved, err := decodeConfigNode(doc)
	if err != nil {
		return BalanceQueryConfig{}, err
	}
	account := saved.ConfigForModel(saved.EffectiveModels()[0])
	current := active.ConfigForModel(active.EffectiveModels()[0])
	if account.Provider != current.Provider || account.ApiURL != current.ApiURL {
		return BalanceQueryConfig{}, errors.New("已保存的主模型账户与当前会话不同，请重新启动后再调整")
	}
	if unchanged {
		return account.BalanceQuery, nil
	}
	if err := writeOperatorSetting(path, doc, modelsKey, index, key, node); err != nil {
		return BalanceQueryConfig{}, err
	}
	return account.BalanceQuery, nil
}

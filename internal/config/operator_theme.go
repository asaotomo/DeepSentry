package config

import "errors"

func SaveOperatorTerminalTheme(value string) error {
	switch value {
	case "auto", "dark", "light":
	default:
		return errors.New("终端主题须为 auto、dark 或 light")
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
	root := ensureConfigRoot(doc)
	key := originalConfigKey(root, "terminal_theme")
	node := scalarNode(value)
	if old := findMapValue(root, key); old != nil && old.Tag == node.Tag && old.Value == value {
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

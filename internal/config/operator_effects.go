package config

import (
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"sort"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// VerifyOperatorSettings checks the file and the same preference snapshot used
// by subsequent requests. It does not treat saving a connection as a successful
// network login, nor change the active transport or initialized model.
func VerifyOperatorSettings(paths ...string) (string, error) {
	manageConfigMu.Lock()
	defer manageConfigMu.Unlock()
	doc, exists, err := loadConfigNode(resolveConfigPath(""))
	if err != nil {
		return "", err
	}
	if !exists {
		return "", fmt.Errorf("配置回读失败：文件不存在")
	}
	return operatorEffectsReport(doc, paths)
}

func operatorConfigValue(cfg Config, path string) any {
	value := reflect.ValueOf(cfg)
	for _, part := range strings.Split(path, ".") {
		for value.IsValid() && (value.Kind() == reflect.Pointer || value.Kind() == reflect.Interface) {
			value = value.Elem()
		}
		if !value.IsValid() {
			return nil
		}
		switch value.Kind() {
		case reflect.Struct:
			var child reflect.Value
			for i := 0; i < value.NumField(); i++ {
				if strings.Split(value.Type().Field(i).Tag.Get("mapstructure"), ",")[0] == part {
					child = value.Field(i)
					break
				}
			}
			value = child
		case reflect.Slice:
			i, err := strconv.Atoi(part)
			if err != nil || i < 0 || i >= value.Len() {
				return nil
			}
			value = value.Index(i)
		case reflect.Map:
			value = value.MapIndex(reflect.ValueOf(part))
		default:
			return nil
		}
	}
	if !value.IsValid() || !value.CanInterface() {
		return nil
	}
	return value.Interface()
}

func sameOperatorValue(a, b any) bool {
	va, vb := reflect.ValueOf(a), reflect.ValueOf(b)
	if va.IsValid() && vb.IsValid() && va.Type() == vb.Type() && (va.Kind() == reflect.Slice || va.Kind() == reflect.Map) && va.Len() == 0 && vb.Len() == 0 {
		return true
	}
	if va.IsValid() && vb.IsValid() && va.Type() == vb.Type() {
		return reflect.DeepEqual(a, b)
	}
	x, ex := json.Marshal(a)
	y, ey := json.Marshal(b)
	return ex == nil && ey == nil && string(x) == string(y)
}

func operatorEffectsReport(doc *yaml.Node, paths []string) (string, error) {
	saved, err := decodeConfigNode(doc)
	if err != nil {
		return "", fmt.Errorf("保存后配置校验失败：%w", err)
	}
	next := operatorRuntimeSnapshotFromSaved(CurrentConfig(), saved)
	var rows []string
	restart, overridden, reconnect := false, false, false
	for _, rawPath := range paths {
		path := rawPath
		if key, primary := strings.CutPrefix(path, "primary."); primary {
			path = key
			if len(saved.Models) > 0 {
				index := 0
				for i, model := range saved.Models {
					if model.Role == "" || strings.EqualFold(model.Role, "primary") {
						index = i
						break
					}
				}
				path = fmt.Sprintf("models.%d.%s", index, key)
			}
		}
		env := operatorOverrideEnv(path)
		var status string
		if env != "" {
			status = "已保存；环境变量 " + env + " 优先，需调整覆盖项后再核对"
			overridden = true
		} else if sameOperatorValue(operatorConfigValue(CurrentConfig(), path), operatorConfigValue(saved, path)) {
			status = "运行配置快照已一致，无需为此项重启"
		} else if operatorLivePreference(path) && sameOperatorValue(operatorConfigValue(next, path), operatorConfigValue(saved, path)) {
			status = "已核对后续请求快照，自动读取，无需重启"
		} else if IsConnectionSetting(path) {
			status = "已保存，连接尚未加载；TUI 会热切换并验证，无需重启"
			reconnect = true
		} else {
			status = "已保存，当前会话未应用；重新启动程序后生效"
			restart = true
		}
		rows = append(rows, fmt.Sprintf("- `%s`：%s", path, status))
	}
	verdict := "无需重启"
	if restart {
		verdict = "需要退出并重新启动程序，以应用标记为待启动的项目"
	}
	if reconnect {
		verdict += "；连接项需完成热切换验证"
	}
	if overridden {
		verdict += "；环境覆盖项需先调整，单纯重启不会改变覆盖优先级"
	}
	return "\n检查结果：配置文件已回读并通过整体验证。\n" + strings.Join(rows, "\n") + "\n是否需要重启：" + verdict + "。" + operatorActivationNotice(doc), nil
}

func operatorOverrideEnv(path string) string {
	prefix := "DEEPSENTRY_" + strings.ToUpper(strings.ReplaceAll(path, ".", "_"))
	var names []string
	for _, entry := range os.Environ() {
		name, value, _ := strings.Cut(entry, "=")
		if value != "" && (name == prefix || strings.HasPrefix(name, prefix+"_")) {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	return strings.Join(names, "、")
}

func operatorLivePreference(path string) bool {
	return path == "terminal_theme" || path == "llm_timeout_sec" || path == "deepseek_tools.enabled" || path == "balance_query" || strings.HasPrefix(path, "balance_query.") || path == "privacy" || strings.HasPrefix(path, "privacy.")
}

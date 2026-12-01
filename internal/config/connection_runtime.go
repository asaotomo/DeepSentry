package config

import (
	"fmt"
	"os"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
)

type activeConnectionConfig struct{ cfg Config }

var activeConnection atomic.Pointer[activeConnectionConfig]

var connectionFieldIndexes = sync.OnceValue(func() []int {
	var fields []int
	t := reflect.TypeOf(Config{})
	for i := 0; i < t.NumField(); i++ {
		if IsConnectionSetting(strings.Split(t.Field(i).Tag.Get("mapstructure"), ",")[0]) {
			fields = append(fields, i)
		}
	}
	return fields
})

type ConnectionReloadRequest struct{ Request, Decision string }

var connectionHotReload atomic.Bool
var pendingConnectionReload atomic.Pointer[ConnectionReloadRequest]

func EnableConnectionHotReload(enabled bool) {
	connectionHotReload.Store(enabled)
	if !enabled {
		pendingConnectionReload.Store(nil)
	}
}
func QueueConnectionReload(request, decision string) {
	if connectionHotReload.Load() {
		pendingConnectionReload.Store(&ConnectionReloadRequest{Request: request, Decision: decision})
	}
}
func HasConnectionReload() bool                      { return pendingConnectionReload.Load() != nil }
func TakeConnectionReload() *ConnectionReloadRequest { return pendingConnectionReload.Swap(nil) }

func IsConnectionSetting(path string) bool {
	root, _, _ := strings.Cut(path, ".")
	return root == "targets" || root == "target_protocol" || root == "controller_proxy" || strings.HasPrefix(root, "ssh_") || strings.HasPrefix(root, "telnet_") || strings.HasPrefix(root, "ftp_") || strings.HasPrefix(root, "console_")
}

func copyConnectionSettings(base, source Config) Config {
	out, from := reflect.ValueOf(&base).Elem(), reflect.ValueOf(source)
	for _, i := range connectionFieldIndexes() {
		out.Field(i).Set(from.Field(i))
	}
	return base
}

// CurrentConfig overlays an immutable connection snapshot, leaving the running
// model and background readers' GlobalConfig untouched during a hot switch.
func CurrentConfig() Config { return ConnectionRuntimeSnapshot(GlobalConfig) }

func ConnectionRuntimeSnapshot(base Config) Config {
	if state := activeConnection.Load(); state != nil {
		return copyConnectionSettings(base, state.cfg)
	}
	return base
}

func ActivateConnection(cfg Config) {
	cfg = copyConnectionSettings(Config{}, cfg)
	cfg.Targets = append([]TargetConfig(nil), cfg.Targets...)
	activeConnection.Store(&activeConnectionConfig{cfg: cfg})
}

func ResetActiveConnection() { activeConnection.Store(nil) }

func ConnectionChangesPending(changes map[string]any) bool {
	saved, err := SavedConnectionConfig()
	if err != nil {
		return true
	}
	active := CurrentConfig()
	for path := range changes {
		if IsConnectionSetting(path) && !sameOperatorValue(operatorConfigValue(active, path), operatorConfigValue(saved, path)) {
			return true
		}
	}
	return false
}

// SavedConnectionConfig returns saved connection fields with startup environment
// overrides retained. Model/provider settings remain the active session's.
func SavedConnectionConfig() (Config, error) {
	manageConfigMu.Lock()
	defer manageConfigMu.Unlock()
	doc, exists, err := loadConfigNode(resolveConfigPath(""))
	if err != nil {
		return Config{}, err
	}
	if !exists {
		return Config{}, fmt.Errorf("当前配置文件不存在")
	}
	saved, err := decodeConfigNode(doc)
	if err != nil {
		return Config{}, err
	}
	candidate := copyConnectionSettings(CurrentConfig(), saved)
	value, startup := reflect.ValueOf(&candidate).Elem(), reflect.ValueOf(GlobalConfig)
	for i := 0; i < value.NumField(); i++ {
		key := strings.Split(value.Type().Field(i).Tag.Get("mapstructure"), ",")[0]
		if IsConnectionSetting(key) && os.Getenv("DEEPSENTRY_"+strings.ToUpper(key)) != "" {
			value.Field(i).Set(startup.Field(i))
		}
	}
	return candidate, nil
}

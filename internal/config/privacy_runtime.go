package config

import (
	"ai-edr/internal/modelservice"
	"os"
	"reflect"
	"strings"
)

func privacyRuntimeSnapshot(active, saved modelservice.PrivacyRuntimeConfig) modelservice.PrivacyRuntimeConfig {
	var overlay func(reflect.Value, reflect.Value, string)
	overlay = func(dst, src reflect.Value, prefix string) {
		for i := 0; i < dst.NumField(); i++ {
			name := dst.Type().Field(i).Tag.Get("mapstructure")
			path := prefix + "_" + strings.ToUpper(name)
			if dst.Field(i).Kind() == reflect.Struct {
				overlay(dst.Field(i), src.Field(i), path)
			} else if os.Getenv(path) != "" {
				dst.Field(i).Set(src.Field(i))
			}
		}
	}
	overlay(reflect.ValueOf(&saved).Elem(), reflect.ValueOf(active), "DEEPSENTRY_PRIVACY")
	return saved
}

func init() {
	modelservice.PrivacyRuntimeConfigProvider = func() modelservice.PrivacyRuntimeConfig {
		return OperatorRuntimeSnapshot(GlobalConfig).Privacy
	}
	modelservice.PrivacyPreferenceWriter = func(enabled bool) error {
		_, err := ApplyOperatorConfigPatch(map[string]any{"privacy.enabled": enabled})
		return err
	}
}

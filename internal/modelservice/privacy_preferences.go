package modelservice

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

var ErrInvalidPrivacyPreference = errors.New("脱敏配置无效，请用 model setup --redact=true 或 --redact=false 重新设置")

type PrivacyPreference struct {
	Enabled    bool
	Configured bool
}

func privacyPreferencePath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("无法定位本机脱敏配置: %w", err)
	}
	return filepath.Join(home, ".deepsentry", "operator-privacy.json"), nil
}

func LoadPrivacyPreference() (PrivacyPreference, error) {
	if cfg := CurrentPrivacyRuntimeConfig(); cfg.Enabled != nil {
		return PrivacyPreference{Enabled: *cfg.Enabled, Configured: true}, nil
	}
	path, err := privacyPreferencePath()
	if err != nil {
		return PrivacyPreference{}, err
	}
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return PrivacyPreference{}, nil
	}
	if err != nil {
		return PrivacyPreference{}, err
	}
	if !info.Mode().IsRegular() || info.Size() > 4096 {
		return PrivacyPreference{}, ErrInvalidPrivacyPreference
	}
	f, err := os.Open(path)
	if err != nil {
		return PrivacyPreference{}, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, 4097))
	if err != nil {
		return PrivacyPreference{}, err
	}
	var saved struct {
		Redact *bool `json:"redact"`
	}
	if len(data) > 4096 || json.Unmarshal(data, &saved) != nil || saved.Redact == nil {
		return PrivacyPreference{}, ErrInvalidPrivacyPreference
	}
	return PrivacyPreference{Enabled: *saved.Redact, Configured: true}, nil
}

func SavePrivacyPreference(enabled bool) error {
	if cfg := CurrentPrivacyRuntimeConfig(); cfg.Enabled != nil && PrivacyPreferenceWriter != nil {
		return PrivacyPreferenceWriter(enabled)
	}
	path, err := privacyPreferencePath()
	if err != nil {
		return err
	}
	return savePrivacyJSON(path, map[string]bool{"redact": enabled})
}

func savePrivacyJSON(path string, value any) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".operator-privacy-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	writeErr := json.NewEncoder(f).Encode(value)
	if err := errors.Join(writeErr, f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/spf13/viper"
)

func TestWriteConfigAsPrivateTightensExistingFileMode(t *testing.T) {
	viper.Reset()
	t.Cleanup(viper.Reset)
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte("old: value\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	viper.Set("api_key", "secret")
	if err := WriteConfigAsPrivate(path); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != 0o600 {
		t.Fatalf("config mode=%o want 600", got)
	}
}

func TestWriteConfigAsPrivatePreservesConfigWhenEncodingFails(t *testing.T) {
	viper.Reset()
	t.Cleanup(viper.Reset)
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	original := []byte(`{"provider":"lmstudio"}`)
	if err := os.WriteFile(path, original, 0o600); err != nil {
		t.Fatal(err)
	}
	previousPath := filepath.Join(dir, "previous.yaml")
	viper.SetConfigFile(previousPath)

	viper.Set("api_key", make(chan string))
	if err := WriteConfigAsPrivate(path); err == nil {
		t.Fatal("expected an error encoding the config")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != string(original) {
		t.Fatal("existing config changed after encoding failed")
	}
	if got := viper.ConfigFileUsed(); got != previousPath {
		t.Fatalf("failed save changed the active config path: %q", got)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "config.json" {
		t.Fatal("temporary config remained after encoding failed")
	}

	viper.Set("api_key", "fixture-key")
	if err := WriteConfigAsPrivate(path); err != nil {
		t.Fatal(err)
	}
	data, err = os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var saved map[string]string
	if err := json.Unmarshal(data, &saved); err != nil || saved["api_key"] != "fixture-key" {
		t.Fatal("config was not saved using the destination format")
	}
	if got := viper.ConfigFileUsed(); got != path {
		t.Fatalf("successful save did not register its config path: %q", got)
	}
}

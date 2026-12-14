package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestOperatorPatchSupportsCredentialsNestedObjectsAndArraysWithoutChangingActiveSession(t *testing.T) {
	path := selfConfigFixture(t)
	active := GlobalConfig
	out, err := ApplyOperatorConfigPatch(map[string]any{
		"target_protocol": "ssh", "ssh_host": "192.0.2.77:2222", "ssh_user": "root", "ssh_password": "new-fixture-password",
		"deepseek_tools.api_key": "new-extension-key",
		"targets":                []any{map[string]any{"name": "server-one", "protocol": "ssh", "host": "192.0.2.88:22", "user": "ops", "password": "target-fixture-password"}},
		"enabled_tools":          []any{"ping", "http_fetch"},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"new-fixture-password", "new-extension-key", "target-fixture-password", "private-fixture-secret"} {
		if strings.Contains(out, secret) {
			t.Fatal("settings result exposed credential")
		}
	}
	doc, _, err := loadConfigNode(path)
	if err != nil {
		t.Fatal(err)
	}
	saved, err := decodeConfigNode(doc)
	if err != nil || saved.SSHHost != "192.0.2.77:2222" || saved.SSHPassword != "new-fixture-password" || saved.DeepSeekTools.APIKey != "new-extension-key" || len(saved.Targets) != 1 {
		t.Fatal("full settings patch did not preserve typed fields")
	}
	if GlobalConfig.SSHHost != active.SSHHost || GlobalConfig.ApiKey != active.ApiKey {
		t.Fatal("saving configuration changed the live connection/model")
	}
	if _, err := ApplyOperatorConfigPatch(map[string]any{"targets.0.host": "192.0.2.99:2222"}); err != nil {
		t.Fatal(err)
	}
	doc, _, _ = loadConfigNode(path)
	saved, _ = decodeConfigNode(doc)
	if saved.Targets[0].Password != "target-fixture-password" {
		t.Fatal("leaf patch lost target credentials")
	}
	backups, err := filepath.Glob(filepath.Join(filepath.Dir(path), ".deepsentry_backups", "*.yaml"))
	if err != nil || len(backups) != 2 {
		t.Fatal("config transactions not backed up")
	}
	data, _ := os.ReadFile(path)
	if !strings.Contains(string(data), "# preserve this comment") {
		t.Fatal("patch lost YAML comments")
	}
}

func TestOperatorPatchValidationAndPreviewLeaveConfigUntouched(t *testing.T) {
	path := selfConfigFixture(t)
	before, _ := os.ReadFile(path)
	for _, changes := range []map[string]any{
		{"unknown_feature": true}, {"ssh_host": 23}, {"targets": []any{map[string]any{"unknown": true}}},
		{"search": map[string]any{"enabled": true}, "search.enabled": false},
		{"targets.7.host": "192.0.2.1:22"}, {"execution_budget.max_steps": -123},
		{"chat.max_concurrent": 6}, {"chat": map[string]any{"max_concurrent": -1}},
		{"execution_budget.subagent_concurrency": 13},
	} {
		if _, err := ApplyOperatorConfigPatch(changes); err == nil {
			t.Fatalf("accepted invalid configuration keys: %v", changes)
		}
	}
	if _, err := PreviewOperatorConfigPatch(map[string]any{"ssh_host": "192.0.2.55:2222", "ssh_password": "fixture-password"}); err != nil {
		t.Fatal(err)
	}
	after, _ := os.ReadFile(path)
	if string(before) != string(after) {
		t.Fatal("invalid/preview patch modified configuration")
	}
	backups, _ := filepath.Glob(filepath.Join(filepath.Dir(path), ".deepsentry_backups", "*.yaml"))
	if len(backups) != 0 {
		t.Fatal("invalid/preview patch created backups")
	}
}

func TestOperatorConfigModelContextHasFullSchemaWithoutCredentials(t *testing.T) {
	selfConfigFixture(t)
	text, err := OperatorConfigContext()
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"private-fixture-secret", "header-fixture-secret"} {
		if strings.Contains(text, secret) {
			t.Fatal("model context exposed credential")
		}
	}
	for _, key := range []string{"ssh_password", "targets", "chat", "mcp_servers", "deepseek_tools", "model_routing"} {
		if !strings.Contains(text, key) {
			t.Fatalf("schema omitted config capability %s", key)
		}
	}
}

func TestOperatorPatchMergesObjectsAndDeletesOriginalArrayIndices(t *testing.T) {
	path := selfConfigFixture(t)
	if _, err := ApplyOperatorConfigPatch(map[string]any{"balance_query": map[string]any{"enabled": false}, "targets": []any{
		map[string]any{"name": "one", "protocol": "ssh", "host": "192.0.2.1:22"},
		map[string]any{"name": "two", "protocol": "ssh", "host": "192.0.2.2:22"},
		map[string]any{"name": "three", "protocol": "ssh", "host": "192.0.2.3:22"},
	}}); err != nil {
		t.Fatal(err)
	}
	if _, err := ApplyOperatorConfigPatch(map[string]any{"targets.0": nil, "targets.1": nil, "targets.2.host": "192.0.2.33:2222"}); err != nil {
		t.Fatal(err)
	}
	doc, _, err := loadConfigNode(path)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := decodeConfigNode(doc)
	if err != nil || len(cfg.Targets) != 1 || cfg.Targets[0].Name != "three" || cfg.Targets[0].Host != "192.0.2.33:2222" {
		t.Fatal("array deletion shifted another requested target")
	}
	headers := operatorNodeAt(ensureConfigRoot(doc), []string{"balance_query", "headers"})
	if readScalar(headers, "X-Credential") != "header-fixture-secret" || cfg.BalanceQuery.IntervalSec != 60 {
		t.Fatal("object patch removed an unspecified credential or preference")
	}
}

func TestOperatorPatchAppendsArrayIndicesInNumericOrder(t *testing.T) {
	path := selfConfigFixture(t)
	changes := map[string]any{}
	for i := 0; i < 12; i++ {
		changes[fmt.Sprintf("targets.%d", i)] = map[string]any{"name": fmt.Sprintf("server-%d", i), "protocol": "ssh", "host": fmt.Sprintf("192.0.2.%d:22", i+1)}
	}
	if _, err := ApplyOperatorConfigPatch(changes); err != nil {
		t.Fatal(err)
	}
	doc, _, _ := loadConfigNode(path)
	cfg, err := decodeConfigNode(doc)
	if err != nil || len(cfg.Targets) != 12 || cfg.Targets[10].Name != "server-10" {
		t.Fatal("array indices were sorted as strings")
	}
}

func TestOperatorPatchDoesNotEchoOpaqueHeadersOrURLCredentials(t *testing.T) {
	selfConfigFixture(t)
	out, err := ApplyOperatorConfigPatch(map[string]any{"balance_query.headers.X-Custom": "opaque-header-fixture", "api_url": "https://user:url-fixture-secret@api.example.invalid/v1?credential=query-fixture-secret"})
	if err != nil {
		t.Fatal(err)
	}
	state, err := OperatorConfigContext()
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"opaque-header-fixture", "url-fixture-secret", "query-fixture-secret"} {
		if strings.Contains(out, secret) || strings.Contains(state, secret) {
			t.Fatal("config summary/context exposed opaque credentials")
		}
	}
}

func TestOperatorLocalModeSaveAndRepeatExplainPendingFleetSession(t *testing.T) {
	path := selfConfigFixture(t)
	previous := GlobalConfig
	t.Cleanup(func() { GlobalConfig = previous })
	GlobalConfig.TargetProtocol = "local"
	GlobalConfig.Targets = []TargetConfig{{Name: "fixture", Host: "192.0.2.77:22", Protocol: "ssh"}}
	for i := 0; i < 2; i++ {
		result, err := ApplyOperatorConfigPatch(map[string]any{"target_protocol": "local", "targets": []any{}})
		if err != nil || !strings.Contains(result, "当前会话：Fleet") || !strings.Contains(result, "待热切换：本地模式") || !strings.Contains(result, "/restart 只新建对话") {
			t.Fatalf("saved-vs-running state was unclear: %s, %v", result, err)
		}
	}
	doc, _, _ := loadConfigNode(path)
	saved, err := decodeConfigNode(doc)
	if err != nil || saved.TargetProtocol != "local" || len(saved.Targets) != 0 || len(GlobalConfig.Targets) != 1 {
		t.Fatal("local mode save lost its meaning or silently switched an active session")
	}
}

func TestReadOperatorConfigFieldsNoCredentialsOrChanges(t *testing.T) {
	path := selfConfigFixture(t)
	before, _ := os.ReadFile(path)
	text, err := ReadOperatorConfigFields([]string{"api_key", "balance_query.headers.X-Credential", "history_budget_tokens", "scheduler_timezone"})
	if err != nil || strings.Contains(text, "fixture-secret") || !strings.Contains(text, "24000") || !strings.Contains(text, "未配置") {
		t.Fatalf("unexpected read-only result %q err=%v", text, err)
	}
	if _, err := ReadOperatorConfigFields([]string{"chat.qq.enabled"}); err == nil {
		t.Fatal("unknown setting accepted")
	}
	after, _ := os.ReadFile(path)
	if string(before) != string(after) {
		t.Fatal("query changed YAML")
	}
}

func TestSettingsContextDoesNotExpandCredentialAliases(t *testing.T) {
	path := selfConfigFixture(t)
	if err := os.WriteFile(path, []byte("api_key: &access hidden-aliased-example\nuser_id: *access\n"), 0600); err != nil {
		t.Fatal(err)
	}
	state, err := OperatorConfigContext()
	if err != nil || strings.Contains(state, "hidden-aliased-example") {
		t.Fatalf("configuration alias leaked or context failed: %v", err)
	}
}

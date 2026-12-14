package security

import (
	"encoding/json"
	"strings"
	"testing"

	"ai-edr/internal/config"
)

func TestAuditRedactionRemovesWholeEscapedCredentials(t *testing.T) {
	const secret = "fixture-quote\"line\\尾段63-Z!"
	encoded, _ := json.Marshal(secret)
	for _, input := range []string{`{"password":` + string(encoded) + `,"keep":"safe"}`, "password=" + string(encoded), "密码：" + string(encoded), "密码为 " + string(encoded[1:len(encoded)-1]) + "。不要连接。", "密码 " + string(encoded[1:len(encoded)-1]) + "。不要连接。", "password " + string(encoded[1:len(encoded)-1]) + ", keep"} {
		out := RedactSensitiveText(input)
		if strings.Contains(out, "fixture-quote") || strings.Contains(out, "尾段63-Z!") {
			t.Fatal("credential fragment remained in audit output")
		}
		if json.Valid([]byte(input)) && !json.Valid([]byte(out)) {
			t.Fatal("audit redaction corrupted structured output")
		}
	}
}

func TestAuditJSONRemovesSpokenPasswordBeforeItIsConfigured(t *testing.T) {
	const value = `fixture-quote\"line\\尾段63-Z!`
	out, err := RedactJSON(map[string]any{"tool_args": map[string]string{"request": "只保存主机 example.test，密码 " + value + "。不要连接。"}})
	if err != nil || !json.Valid(out) {
		t.Fatalf("invalid event: %v", err)
	}
	if strings.Contains(string(out), "fixture-quote") || strings.Contains(string(out), "尾段63-Z!") {
		t.Fatal("new credential leaked before saving settings")
	}
	if !strings.Contains(string(out), "example.test") || !strings.Contains(string(out), "不要连接") {
		t.Fatal("unrelated request context was lost")
	}
}

func TestAuditRedactionRemovesUnlabelledEscapedConfiguredCredential(t *testing.T) {
	const secret = "fixture-quote\"line\\尾段63-Z!"
	encoded, _ := json.Marshal(secret)
	out := redactSensitiveTextWithSecrets("copied: "+string(encoded[1:len(encoded)-1]), []string{secret})
	if strings.Contains(out, "尾段63-Z!") {
		t.Fatal("escaped configured secret remained in audit output")
	}
}

func TestAuditRedactionIncludesNestedConfiguredCredentials(t *testing.T) {
	previous := config.GlobalConfig
	t.Cleanup(func() { config.GlobalConfig = previous })
	config.GlobalConfig = config.Config{
		SSHKeyPassphrase: "fixture-private-key-passphrase",
		DeepSeekTools:    config.DeepSeekToolsConfig{APIKey: "fixture-media-key"},
		Search:           config.SearchConfig{APIKey: "fixture-search-key"},
		Models:           []config.ModelConfig{{APIKey: "fixture-fallback-key"}},
		Targets:          []config.TargetConfig{{KeyPassphrase: "fixture-fleet-key-passphrase"}},
	}
	for _, secret := range []string{"fixture-private-key-passphrase", "fixture-media-key", "fixture-search-key", "fixture-fallback-key", "fixture-fleet-key-passphrase"} {
		if strings.Contains(RedactSensitiveText("unlabelled output: "+secret), secret) {
			t.Fatal("configured credential was absent from the audit guard")
		}
	}
}

func TestAuditRedactionProtectsSettingsAndIntegrationValues(t *testing.T) {
	previous := config.GlobalConfig
	t.Cleanup(func() { config.GlobalConfig = previous })
	config.GlobalConfig = config.Config{
		BalanceQuery:     config.BalanceQueryConfig{Headers: map[string]string{"X-Billing": "demo-billing", "Content-Type": "application/json"}},
		MCPServerConfigs: []config.MCPServerConfig{{Headers: map[string]string{"Authorization": "Bearer demo-integration"}}},
		Chat:             config.ChatConfig{Channels: []config.ChatChannel{{AppSecret: "demo-bot"}}},
	}
	for _, input := range []string{"把 API Key 换为 demo-new-value", "密码改成 demo-future", "使用 sk-" + strings.Repeat("z", 25), "demo-billing demo-integration demo-bot"} {
		out := RedactSensitiveText(input + "，保留 application/json")
		if strings.Contains(out, "demo-") || strings.Contains(out, "zzzz") || !strings.Contains(out, "保留 application/json") {
			t.Fatal("displayed a secret or removed ordinary text")
		}
	}
}

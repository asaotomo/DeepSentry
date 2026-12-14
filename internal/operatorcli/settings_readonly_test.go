package operatorcli

import (
	"testing"

	"ai-edr/internal/config"
)

func TestExplicitSettingsReadOnlyBoundary(t *testing.T) {
	for _, tc := range []struct{ request, candidate, want string }{
		{"--preview 切换目标", `{"action":"config_patch","activate":true,"changes":{"ssh_host":"example.invalid:22"}}`, "config_preview"},
		{"帮我预览，先别保存", `{"action":"set_llm_timeout","llm_timeout_seconds":90}`, "config_preview"},
		{"换成深色主题，不要写入配置", `{"action":"set_theme","theme":"dark"}`, "config_preview"},
		{"只看不改", `{"action":"privacy_off"}`, "unsupported"},
		{"只读查询", `{"action":"privacy_status"}`, "privacy_status"},
		{"--preview 模型等待", `{"action":"clarify","question":"等多久？"}`, "clarify"},
	} {
		d, err := DecodeSettingsDecision(tc.candidate, tc.request)
		if err != nil || d.Action != tc.want || d.ReloadsConnection() || d.Activate != nil {
			t.Fatalf("%s: %+v, %v", tc.request, d, err)
		}
	}
	for _, raw := range []string{
		`{"action":"config_get","paths":["api_key"],"activate":true}`,
		`{"action":"config_get","paths":["max_steps"],"changes":{"max_steps":80}}`,
		`{"action":"config_preview","changes":{"max_steps":80},"activate":true}`,
	} {
		if _, err := DecodeSettingsDecision(raw, "查看配置"); err == nil {
			t.Errorf("mixed decision accepted: %s", raw)
		}
	}
	d, err := InterpretSettings(t.Context(), config.Config{}, "--get llm_timeout_sec, chat.max_concurrent")
	if err != nil || d.Action != "config_get" || len(d.Paths) != 2 {
		t.Fatalf("offline --get: %+v, %v", d, err)
	}
}

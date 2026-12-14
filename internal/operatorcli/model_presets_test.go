package operatorcli

import (
	"strings"
	"testing"
)

func TestModelPresetsOffline(t *testing.T) {
	all, err := ModelPresets("")
	if err != nil || strings.Count(all, "hy4-flash") != 1 || strings.Contains(all, "hy4-preview") || strings.Contains(all, "local-model") || strings.Contains(all, "gpt-6.2-astra") {
		t.Fatalf("unexpected offline catalog: %s, %v", all, err)
	}
	for provider, want := range map[string]string{" openAI ": "gpt-6.3-astra · 默认", "gemini": "gemini-4-hydrogen", "CTYUN": "GLM-5.2", "tencent_hy": "hy4 · 默认", "ollama": "实际部署", "custom": "实际部署", "deepseek": "deepseek-v4-pro · 上下文 1048576 · 仅文本"} {
		report, err := ModelPresets(provider)
		if err != nil || !strings.Contains(report, want) {
			t.Errorf("%s offline: %s, %v", provider, report, err)
		}
	}
	if _, err := ModelPresets("bad-provider"); err == nil {
		t.Fatal("unknown provider accepted")
	}
}

func TestModelServiceSharedDefaultsAndCredentialScope(t *testing.T) {
	for _, tc := range []struct{ op, provider, adapter, model, base, key string }{
		{"ask", "openai", "compatible", "gpt-6.3-astra", "https://api.openai.com/v1", "OPENAI_API_KEY"},
		{"list", "openai", "openai", "", "", ""},
		{"ask", "Google", "gemini", "gemini-4-hydrogen", "", ""},
		{"settings", "gemini", "gemini", "gemini-4-hydrogen", "", ""},
		{"ask", "grok", "xai", "grok-4.7", "", ""},
		{"ask", "qwen", "compatible", "qwen4-max", "https://dashscope.aliyuncs.com/compatible-mode/v1", "DASHSCOPE_API_KEY"},
		{"ask", "lmstudio", "compatible", "", "http://localhost:1234/v1", ""},
		{"list", "vllm", "compatible", "", "http://localhost:8000/v1", ""},
		{"list", "tencent_hy", "compatible", "", "https://tokenhub.tencentmaas.com/v1", "HUNYUAN_API_KEY"},
	} {
		got, err := resolveModelService(tc.op, modelServiceOptions{provider: tc.provider})
		if err != nil || got != (modelServiceOptions{tc.adapter, tc.base, tc.key, tc.model}) {
			t.Errorf("%s %s: %+v, %v", tc.op, tc.provider, got, err)
		}
	}
	for _, id := range []string{"qwen", "openai", "deepseek", "google", "grok", "tencent_hy"} {
		if _, err := resolveModelService("ask", modelServiceOptions{provider: id, base: "https://unrelated.example/v1"}); err == nil {
			t.Fatalf("%s paired a vendor key with an override", id)
		}
	}
	pinned, err := resolveModelService("ask", modelServiceOptions{provider: "openai", model: "my-deployment"})
	if err != nil || pinned.model != "my-deployment" {
		t.Fatal("explicit model was lost")
	}
}

// Package testutil contains opt-in integration fixtures, never production keys.
package testutil

import (
	"os"
	"strings"
	"testing"

	"ai-edr/internal/config"
)

func DeepSeekLiveConfig(t *testing.T) config.Config {
	t.Helper()
	if os.Getenv("DEEPSENTRY_LIVE_DEEPSEEK") != "1" {
		t.Skip("real DeepSeek integration is opt-in")
	}
	key := strings.TrimSpace(os.Getenv("DEEPSENTRY_DEEPSEEK_TEST_KEY"))
	if key == "" {
		t.Skip("DEEPSENTRY_DEEPSEEK_TEST_KEY is not set")
	}
	model := strings.TrimSpace(os.Getenv("DEEPSENTRY_DEEPSEEK_TEST_MODEL"))
	if model == "" {
		model = "deepseek-flash"
	}
	return config.Config{Provider: "deepseek", ApiURL: "https://api.deepseek.com", ApiKey: key,
		APIProtocol: config.ProtocolOpenAIChat, ModelName: model, ThinkingMode: "disabled",
		LLMTimeoutSec: 90, ReservedOutputTokens: 4096, UseNativeTools: true, NativeToolLimit: 2}
}

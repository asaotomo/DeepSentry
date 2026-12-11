package tui

import (
	"strings"
	"testing"

	"github.com/spf13/viper"
)

func TestEnsureOwnedChatRejectsMissingSavedConfig(t *testing.T) {
	viper.Reset()
	t.Cleanup(viper.Reset)
	m := AgentModel{}
	if err := m.ensureOwnedChat(); err == nil || !strings.Contains(err.Error(), "配置文件") {
		t.Fatalf("missing saved config should be rejected before resolving an empty path: %v", err)
	}
}

package config

import (
	"os"
	"strings"
)

// OperatorRuntimeSnapshot reads the small set of preferences that may change
// between requests. It never replaces the running model, credentials, targets,
// or transport, and never mutates GlobalConfig while another request uses it.
func OperatorRuntimeSnapshot(active Config) Config {
	active = ConnectionRuntimeSnapshot(active)
	manageConfigMu.Lock()
	defer manageConfigMu.Unlock()
	doc, exists, err := loadConfigNode(resolveConfigPath(""))
	if err != nil || !exists {
		return active
	}
	saved, err := decodeConfigNode(doc)
	if err != nil {
		return active
	}
	return operatorRuntimeSnapshotFromSaved(active, saved)
}

func operatorRuntimeSnapshotFromSaved(active, saved Config) Config {
	active.Privacy = privacyRuntimeSnapshot(active.Privacy, saved.Privacy)
	current := active.ConfigForModel(active.EffectiveModels()[0])
	next := saved.ConfigForModel(saved.EffectiveModels()[0])
	if current.Provider != next.Provider || current.ApiURL != next.ApiURL || current.EffectiveAPIProtocol() != next.EffectiveAPIProtocol() {
		return active
	}
	if os.Getenv("DEEPSENTRY_LLM_TIMEOUT_SEC") == "" {
		active.LLMTimeoutSec = saved.LLMTimeoutSec
	}
	if os.Getenv("DEEPSENTRY_CONSOLE_BAUD") == "" {
		active.ConsoleBaud = saved.ConsoleBaud
	}
	if os.Getenv("DEEPSENTRY_TERMINAL_THEME") == "" {
		active.TerminalTheme = saved.TerminalTheme
	}
	active.DeepSeekTools.Enabled = saved.DeepSeekTools.Enabled
	active.BalanceQuery = next.BalanceQuery
	active.Models = append([]ModelConfig(nil), active.Models...)
	for i, model := range active.Models {
		if strings.TrimSpace(model.Role) == "" || strings.EqualFold(model.Role, "primary") {
			query := next.BalanceQuery
			active.Models[i].BalanceQuery = &query
			break
		}
	}
	return active
}

package operatorcli

import (
	"context"
	"encoding/json"
	"strings"

	"ai-edr/internal/analyzer"
	"ai-edr/internal/config"
	"ai-edr/internal/modelservice"
)

// MaskSettingsUtterance hides built-in sensitive matches before a remote model
// reads a /settings sentence. Local models keep the operator's original text.
func MaskSettingsUtterance(cfg config.Config, utterance string, contexts ...context.Context) (string, *modelservice.Redactor, error) {
	pref, err := modelservice.LoadPrivacyPreference()
	if err != nil || !pref.Enabled {
		return utterance, nil, err
	}
	primary := cfg.ConfigForModel(cfg.EffectiveModels()[0])
	if primary.IsLocalModelEndpoint() {
		return utterance, nil, nil
	}
	redactor, err := modelRedactor("")
	if err != nil {
		return "", nil, err
	}
	if len(contexts) > 0 {
		redactor.WithContext(contexts[0])
	}
	masked, err := redactor.MaskWithSecrets(utterance, analyzer.ModelTextSecrets(cfg)...)
	if err != nil {
		return "", nil, err
	}
	return masked, redactor, nil
}

// RestoreSettingsReply restores values needed for a local action. A question
// is display text and must not expand echoed placeholders into credentials.
func RestoreSettingsReply(raw string, redactor *modelservice.Redactor) (string, error) {
	if redactor == nil {
		return raw, nil
	}
	body := strings.TrimSpace(raw)
	prefix, suffix := "", ""
	if cut, ok := strings.CutPrefix(body, "```json\n"); ok {
		if cut, ok = strings.CutSuffix(cut, "\n```"); ok {
			prefix, body, suffix = "```json\n", strings.TrimSpace(cut), "\n```"
		}
	}
	if json.Valid([]byte(body)) {
		var envelope struct{ Action string }
		if json.Unmarshal([]byte(body), &envelope) == nil && envelope.Action == "clarify" {
			return raw, nil
		}
		restored, err := redactor.RestoreLocalActionJSON(json.RawMessage(body))
		if err != nil {
			return "", err
		}
		return prefix + string(restored) + suffix, nil
	}
	return redactor.Restore(raw)
}

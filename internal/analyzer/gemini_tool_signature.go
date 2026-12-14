package analyzer

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"ai-edr/internal/config"
)

// GeminiToolSignature is opaque protocol state for one function call. Keep
// it out of action JSON, text redaction and provider-neutral tool metadata.
// Only checkpoint history carries the source fingerprint, never the URL.
type GeminiToolSignature struct {
	Source    string `json:"source"`
	Signature string `json:"signature"`
}

type geminiExtraContent struct {
	Google struct {
		Signature string `json:"thought_signature"`
	} `json:"google"`
}

func geminiChatScope(cfg config.Config) string {
	provider := strings.ToLower(strings.TrimSpace(cfg.Provider))
	model := strings.ToLower(cfg.ModelName)
	// OpenAI-compatible gateways may use a namespaced ID such as google/gemini-...
	if provider != string(config.ProviderGoogle) && !strings.HasPrefix(model[strings.LastIndexByte(model, '/')+1:], "gemini-") {
		return ""
	}
	endpoint := config.NormalizeAPIURL(cfg.ApiURL, config.ProtocolOpenAIChat)
	if cfg.ModelName == "" || endpoint == "" {
		return ""
	}
	return fmt.Sprintf("%x", sha256.Sum256([]byte(provider+"\x00"+cfg.ModelName+"\x00"+endpoint)))
}

func bindGeminiChatEndpoint(client *http.Client, cfg config.Config) {
	if geminiChatScope(cfg) != "" {
		// A 307/308 would forward the same body (including signatures) to a
		// different endpoint, or bind its response to the wrong deployment.
		client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	}
}

func hasGoogleMetadata(raw json.RawMessage) bool {
	var metadata struct {
		Google json.RawMessage `json:"google"`
	}
	return len(raw) > 0 && json.Unmarshal(raw, &metadata) == nil && len(metadata.Google) > 0
}

// Use after assembling all SSE deltas for a call index. In a parallel batch
// only the first call usually carries a signature. Never synthesize others.
func chatToolCall(cfg config.Config, id, name, arguments string, extra map[string]json.RawMessage) LLMToolCall {
	call := LLMToolCall{ID: id, Name: name, Arguments: arguments}
	raw := extra["extra_content"]
	if source := geminiChatScope(cfg); source != "" {
		var content geminiExtraContent
		if json.Unmarshal(raw, &content) == nil && strings.TrimSpace(content.Google.Signature) != "" {
			call.Gemini = &GeminiToolSignature{Source: source, Signature: content.Google.Signature}
		}
	} else if !hasGoogleMetadata(raw) {
		call.Extra = extra
	}
	return call
}

// Replay only the documented signature on assistant calls to its original
// deployment. A prior checkpoint's unscoped Google metadata cannot be trusted.
func prepareChatToolMetadata(cfg config.Config, messages []openAIChatMessage) {
	source := geminiChatScope(cfg)
	for i := range messages {
		message := &messages[i]
		// The chat adapter shares tool slices with local history. A failed
		// route must not erase signatures needed when the original route retries.
		copied := false
		for j, call := range message.ToolCalls {
			if call.Gemini == nil && source == "" && !hasGoogleMetadata(call.Extra["extra_content"]) {
				continue
			}
			if !copied {
				message.ToolCalls = slices.Clone(message.ToolCalls)
				copied = true
			}
			sig := call.Gemini
			call.Extra, call.Gemini = nil, nil
			if message.Role == "assistant" && source != "" && sig != nil && sig.Source == source && sig.Signature != "" {
				var content geminiExtraContent
				content.Google.Signature = sig.Signature
				raw, _ := json.Marshal(content) // string-only schema
				call.Extra = map[string]json.RawMessage{"extra_content": raw}
			}
			message.ToolCalls[j] = call
		}
	}
}

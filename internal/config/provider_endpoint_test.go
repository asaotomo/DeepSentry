package config

import "testing"

func TestNormalizeAPIURLPreservesGatewayParameters(t *testing.T) {
	for _, tc := range []struct{ protocol, input, want string }{
		{ProtocolOpenAIChat, "https://example.test/v1/?api-version=2025-04-01-preview", "https://example.test/v1/chat/completions?api-version=2025-04-01-preview"},
		{ProtocolOpenAIChat, "https://example.test/v1/responses/?x=1&x=2", "https://example.test/v1/chat/completions?x=1&x=2"},
		{ProtocolOpenAIChat, "https://api.anthropic.com/v1/messages?x=1", "https://api.anthropic.com/v1/chat/completions?x=1"},
		{ProtocolOpenAIResponses, "https://example.test/a%2Fb/v1/chat/completions?tenant=x%2Fy&path=/", "https://example.test/a%2Fb/v1/responses?tenant=x%2Fy&path=/"},
		{ProtocolAnthropicMessages, "https://example.test/messages-proxy/v1/responses?x=1", "https://example.test/messages-proxy/v1/messages?x=1"},
		{ProtocolAnthropicMessages, "https://api.deepseek.com:8443/v1/chat/completions?x=1", "https://api.deepseek.com:8443/anthropic/v1/messages?x=1"},
		{ProtocolOpenAIChat, "https://api.deepseek.com/anthropic/v1/messages?x=1", "https://api.deepseek.com/chat/completions?x=1"},
		{ProtocolAuto, "https://api.anthropic.com?x=1", "https://api.anthropic.com/v1/messages?x=1"},
		{ProtocolAuto, "https://example.test/v1?next=/responses#anthropic.com", "https://example.test/v1/chat/completions?next=/responses#anthropic.com"},
		{ProtocolAuto, "https://example.test/v1/messages/?x=1", "https://example.test/v1/messages?x=1"},
		{ProtocolAuto, "https://example.test/v1/responses?x=1", "https://example.test/v1/responses?x=1"},
	} {
		got := NormalizeAPIURL(tc.input, tc.protocol)
		if got != tc.want {
			t.Errorf("NormalizeAPIURL(%q, %q) = %q, want %q", tc.input, tc.protocol, got, tc.want)
		}
		if again := NormalizeAPIURL(got, tc.protocol); again != got {
			t.Errorf("repeated normalization changed %q to %q", got, again)
		}
		if legacy := NormalizeChatURL(got); legacy != got {
			t.Errorf("NormalizeChatURL changed the chosen route %q to %q", got, legacy)
		}
	}
}

func TestEffectiveProtocolRespectsExplicitSelectionAndRoute(t *testing.T) {
	for _, tc := range []struct{ provider, protocol, url, want string }{
		{"anthropic", " OPENAI_CHAT ", "https://api.anthropic.com/v1/messages", ProtocolOpenAIChat},
		{"anthropic", ProtocolOpenAIResponses, "https://api.anthropic.com/v1/messages", ProtocolOpenAIResponses},
		{"custom", ProtocolAnthropicMessages, "https://example.test/v1/responses", ProtocolAnthropicMessages},
		{"custom", ProtocolAuto, "https://example.test/v1/messages/?x=1", ProtocolAnthropicMessages},
		{"custom", "", "https://example.test/v1/responses?x=1", ProtocolOpenAIResponses},
		{"custom", ProtocolAuto, "https://api.anthropic.com.other.test/v1?next=/responses", ProtocolOpenAIChat},
		{"custom", ProtocolAuto, "https://example.test/responses-gateway/v1#anthropic.com", ProtocolOpenAIChat},
		{"custom", ProtocolAuto, "https://api.anthropic.com/v1/chat/completions?x=/responses", ProtocolOpenAIChat},
		{"custom", ProtocolAuto, "https://api.anthropic.com/v1", ProtocolAnthropicMessages},
	} {
		cfg := Config{Provider: tc.provider, APIProtocol: tc.protocol, ApiURL: tc.url}
		if cfg.EffectiveAPIProtocol() != tc.want ||
			cfg.IsOpenAICompatible() != (tc.want == ProtocolOpenAIChat) ||
			cfg.IsAnthropic() != (tc.want == ProtocolAnthropicMessages) ||
			cfg.IsOpenAIResponses() != (tc.want == ProtocolOpenAIResponses) {
			t.Errorf("protocol selection disagrees for %q, %q, want %q", tc.protocol, tc.url, tc.want)
		}
		ApplyProviderDefaults(&cfg)
		if cfg.EffectiveAPIProtocol() != tc.want || cfg.ApiURL != NormalizeAPIURL(tc.url, tc.want) {
			t.Errorf("ApplyProviderDefaults selected %q, %q for %q, want %q", cfg.EffectiveAPIProtocol(), cfg.ApiURL, tc.url, tc.want)
		}
	}
}

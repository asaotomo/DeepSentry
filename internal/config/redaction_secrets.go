package config

import "strings"

// AdditionalRedactionSecrets covers authentication values in optional integrations.
// Only inspect values already present in the snapshot, never resolve environment
// references, and avoid treating ordinary HTTP content types as credentials.
func (c Config) AdditionalRedactionSecrets() []string {
	var values []string
	headers := func(fields map[string]string) {
		for k, v := range fields {
			switch strings.ToLower(k) {
			case "accept", "content-type", "user-agent", "accept-encoding", "accept-language":
				continue
			}
			values = append(values, v)
			if scheme, token, found := strings.Cut(v, " "); found && (strings.EqualFold(scheme, "Bearer") || strings.EqualFold(scheme, "Basic")) {
				values = append(values, strings.TrimSpace(token))
			}
		}
	}
	headers(c.BalanceQuery.Headers)
	for _, m := range c.Models {
		if m.BalanceQuery != nil {
			headers(m.BalanceQuery.Headers)
		}
	}
	for _, server := range c.MCPServerConfigs {
		headers(server.Headers)
		for key, value := range server.Env {
			lower := strings.ToLower(key)
			if strings.Contains(lower, "key") || strings.Contains(lower, "token") || strings.Contains(lower, "secret") || strings.Contains(lower, "password") {
				values = append(values, value)
			}
		}
	}
	for _, channel := range c.Chat.Channels {
		values = append(values, channel.AppSecret, channel.PairCode)
	}
	return values
}

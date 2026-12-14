package security

import (
	"ai-edr/internal/config"
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"
)

// #nosec G101 -- Regex syntax for matching credential values; contains no credential.
const auditCredentialValue = `("(?:\\.|[^"\\\r\n])*"|'(?:\\.|[^'\\\r\n])*'|[^\s,}\]，；。]+)`

var (
	bareKeyPattern          = regexp.MustCompile(`\b(?:sk-|ghp_|github_pat_|glpat-|xox[baprs]-|sk_(?:live|test)_|npm_)[A-Za-z0-9_-]{12,}\b`)
	credentialKVPattern     = regexp.MustCompile(`(?i)(["']?(?:password|passwd|pwd|passphrase|token|secret|api[ _-]?key|authorization|access[_-]?key|private[_-]?key|密码|口令|密钥)["']?(?:[\t ]*[（(][^（）()\r\n]{1,96}[）)])?(?:\s*(?:改成|改为|换成|换为|设为|设置为|更新为|[:：=是为])\s*|[\t ]+is[\t ]+))` + auditCredentialValue)
	credentialFlagPattern   = regexp.MustCompile(`(?i)((?:--?(?:password|passwd|pass|token|secret|api-key)|sshpass\s+-p)\s+)` + auditCredentialValue)
	credentialSpokenPattern = regexp.MustCompile(`(?i)((?:password|passwd|pwd|passphrase|密码|口令)[\t ]+)` + auditCredentialValue)
	bearerPattern           = regexp.MustCompile(`(?i)(bearer\s+)[A-Za-z0-9._~+/=-]{8,}`)
	credentialURLPattern    = regexp.MustCompile(`(?i)([a-z][a-z0-9+.-]*://[^:/\s]+:)([^@\s/]+)(@)`)
	privateKeyPattern       = regexp.MustCompile(`(?s)-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----.*?-----END [A-Z0-9 ]*PRIVATE KEY-----`)
	sensitiveJSONKey        = regexp.MustCompile(`(?i)(password|passwd|pwd|passphrase|token|secret|api[ _-]?key|authorization|access[_-]?key|private[_-]?key|密码|口令|密钥)`)
)

// RedactSensitiveText is the final egress guard for model history, reports,
// checkpoints and UI details. Tool-specific redaction is still useful, but no
// tool is allowed to rely on remembering it.
func RedactSensitiveText(text string) string {
	if text == "" {
		return text
	}
	return redactSensitiveTextWithSecrets(text, configuredSecrets())
}

func redactSensitiveTextWithSecrets(text string, secrets []string) string {
	if text == "" {
		return text
	}
	trimmed := strings.TrimSpace(text)
	if len(trimmed) > 1 && (trimmed[0] == '{' || trimmed[0] == '[') && json.Valid([]byte(trimmed)) {
		decoder := json.NewDecoder(strings.NewReader(trimmed))
		decoder.UseNumber()
		var value any
		if decoder.Decode(&value) == nil {
			if data, err := json.Marshal(redactJSONValue(value, "", secrets)); err == nil {
				return string(data)
			}
		}
	}
	for _, secret := range secrets {
		// A copied JSON value may retain its escaped spelling in ordinary
		// text. Remove the longer spelling first, including nested copies.
		variants := []string{secret}
		for range 2 {
			encoded, _ := json.Marshal(variants[len(variants)-1])
			escaped := string(encoded[1 : len(encoded)-1])
			if escaped == variants[len(variants)-1] {
				break
			}
			variants = append(variants, escaped)
		}
		for i := len(variants) - 1; i >= 0; i-- {
			text = strings.ReplaceAll(text, variants[i], "***")
		}
	}
	// Most checkpoint/tool-output strings contain no credential syntax. Avoid
	// scanning every such string with five regular expressions.
	text = bareKeyPattern.ReplaceAllString(text, "***")
	lower := strings.ToLower(text)
	if !strings.Contains(lower, "pass") && !strings.Contains(lower, "pwd") &&
		!strings.Contains(lower, "token") && !strings.Contains(lower, "secret") &&
		!strings.Contains(lower, "key") && !strings.Contains(lower, "author") &&
		!strings.Contains(lower, "bearer") && !strings.Contains(lower, "://") &&
		!strings.Contains(lower, "密码") && !strings.Contains(lower, "口令") && !strings.Contains(lower, "密钥") {
		return text
	}
	text = privateKeyPattern.ReplaceAllString(text, "[PRIVATE KEY REDACTED]")
	text = bearerPattern.ReplaceAllString(text, `${1}***`)
	text = redactCredentialMatches(credentialKVPattern, text)
	text = redactCredentialMatches(credentialFlagPattern, text)
	text = redactCredentialMatches(credentialSpokenPattern, text)
	text = credentialURLPattern.ReplaceAllString(text, `${1}***${3}`)
	return text
}

func redactCredentialMatches(pattern *regexp.Regexp, text string) string {
	return pattern.ReplaceAllStringFunc(text, func(match string) string {
		parts := pattern.FindStringSubmatch(match)
		value := parts[2]
		if len(value) >= 2 && (value[0] == '"' || value[0] == '\'') && value[len(value)-1] == value[0] {
			return parts[1] + value[:1] + "***" + value[:1]
		}
		return parts[1] + "***"
	})
}

// RedactJSON redacts decoded values before serializing them again. Applying
// text regexes to an already serialized JSON document can consume quote or
// backslash delimiters and produce an invalid checkpoint.
func RedactJSON(value any) ([]byte, error) {
	raw, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var decoded any
	if err := decoder.Decode(&decoded); err != nil {
		return nil, fmt.Errorf("decode JSON for redaction: %w", err)
	}
	redacted := redactJSONValue(decoded, "", configuredSecrets())
	out, err := json.MarshalIndent(redacted, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("encode redacted JSON: %w", err)
	}
	return out, nil
}

func redactJSONValue(value any, key string, secrets []string) any {
	switch typed := value.(type) {
	case map[string]any:
		out := make(map[string]any, len(typed))
		for childKey, child := range typed {
			out[childKey] = redactJSONValue(child, childKey, secrets)
		}
		return out
	case []any:
		out := make([]any, len(typed))
		for i, child := range typed {
			out[i] = redactJSONValue(child, key, secrets)
		}
		return out
	case string:
		if sensitiveJSONKey.MatchString(key) && typed != "" {
			return "***"
		}
		return redactSensitiveTextWithSecrets(typed, secrets)
	default:
		return value
	}
}

func configuredSecrets() []string {
	cfg := config.CurrentConfig()
	values := []string{
		cfg.ApiKey,
		cfg.DeepSeekTools.APIKey,
		cfg.Search.APIKey,
		cfg.Privacy.LocalAI.APIKey,
		cfg.SSHPassword,
		cfg.SSHKeyPassphrase,
		cfg.SSHEnablePassword,
		cfg.TelnetPassword,
		cfg.TelnetEnablePassword,
		cfg.FTPPassword,
		cfg.DingTalkWebhook,
		cfg.DingTalkSecret,
		cfg.FeishuWebhook,
		cfg.FeishuSecret,
		cfg.EmailGatewayToken,
	}
	for _, target := range cfg.Targets {
		values = append(values, target.Password, target.KeyPassphrase, target.EnablePassword)
	}
	for _, model := range cfg.Models {
		values = append(values, model.APIKey)
	}
	values = append(values, cfg.AdditionalRedactionSecrets()...)
	if proxy, err := config.ParseControllerProxy(cfg.ControllerProxy); err == nil && proxy.User != nil {
		if password, ok := proxy.User.Password(); ok {
			values = append(values, password)
		}
	}
	seen := map[string]bool{}
	out := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if len(value) < 4 || value == "none" || value == "***" || seen[value] {
			continue
		}
		seen[value] = true
		out = append(out, value)
	}
	// Replace longer secrets first when values share a prefix.
	sort.Slice(out, func(i, j int) bool { return len(out[i]) > len(out[j]) })
	return out
}

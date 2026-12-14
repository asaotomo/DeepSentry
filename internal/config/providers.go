package config

import (
	"math"
	"net/url"
	"strings"
	"time"
)

// Provider 预设 LLM 厂商
type Provider string

const (
	ProviderOpenAI     Provider = "openai"
	ProviderAnthropic  Provider = "anthropic"
	ProviderGoogle     Provider = "google"
	ProviderDeepSeek   Provider = "deepseek"
	ProviderQwen       Provider = "qwen"
	ProviderQianfan    Provider = "qianfan"
	ProviderVolcengine Provider = "volcengine"
	ProviderMiniMax    Provider = "minimax"
	ProviderMimo       Provider = "mimo"
	ProviderGLM        Provider = "glm"
	ProviderHunyuan    Provider = "hunyuan"
	ProviderTencentHY  Provider = "tencent_hy"
	ProviderTeleAI     Provider = "teleai"
	ProviderCTYun      Provider = "ctyun"
	ProviderOllama     Provider = "ollama"
	ProviderLMStudio   Provider = "lmstudio"
	ProviderVLLM       Provider = "vllm"
	ProviderLlamaCPP   Provider = "llamacpp"
	ProviderSGLang     Provider = "sglang"
	ProviderLocalAI    Provider = "localai"
	ProviderXAI        Provider = "xai"
	ProviderGrok       Provider = "grok"
	ProviderOpenRouter Provider = "openrouter"
	ProviderCustom     Provider = "custom"
)

const (
	ProtocolAuto              = "auto"
	ProtocolOpenAIChat        = "openai_chat"
	ProtocolAnthropicMessages = "anthropic_messages"
	ProtocolOpenAIResponses   = "openai_responses"
)

// ProviderPreset 厂商默认 endpoint 与模型
type ProviderPreset struct {
	ID          Provider
	DisplayName string
	APIURL      string
	Model       string
	AuthStyle   string // bearer | x-api-key
	Protocol    string
	NativeTools bool
}

// ModelPreset is a deliberately small capability catalog for vendor model IDs
// whose context and image support are documented. Exact IDs are preferred over
// fuzzy name matching so MCP screenshots are never sent to a known text-only
// model by accident. Unknown/custom models still use vision_mode and the legacy
// conservative heuristics.
type ModelPreset struct {
	Provider            Provider
	ID                  string
	ContextWindowTokens int
	MaxInputTokens      int
	MaxOutputTokens     int
	SupportsVision      bool
	Alternative         bool // offer alongside the provider default when offline
}

// AllProviders contains convenience API/model presets. They are compatibility
// defaults rather than a promise that a provider still labels them "latest";
// operators can always override endpoint and model in config.
var AllProviders = []ProviderPreset{
	{
		ID: ProviderOpenAI, DisplayName: "OpenAI",
		APIURL: "https://api.openai.com/v1", Model: "gpt-6.3-astra",
		AuthStyle: "bearer", Protocol: ProtocolOpenAIResponses, NativeTools: false,
	},
	{
		ID: ProviderAnthropic, DisplayName: "Anthropic Claude",
		APIURL: "https://api.anthropic.com/v1", Model: "claude-opus-5-5",
		AuthStyle: "x-api-key", Protocol: ProtocolAnthropicMessages, NativeTools: false,
	},
	{
		ID: ProviderGoogle, DisplayName: "Google Gemini",
		APIURL: "https://generativelanguage.googleapis.com/v1beta/openai", Model: "gemini-4-hydrogen",
		AuthStyle: "bearer", Protocol: ProtocolOpenAIChat, NativeTools: true,
	},
	{
		ID: ProviderDeepSeek, DisplayName: "DeepSeek",
		APIURL: "https://api.deepseek.com", Model: "deepseek-flash",
		AuthStyle: "bearer", Protocol: ProtocolOpenAIChat, NativeTools: true,
	},
	{
		ID: ProviderQwen, DisplayName: "Alibaba Qwen / DashScope",
		APIURL: "https://dashscope.aliyuncs.com/compatible-mode/v1", Model: "qwen4-max",
		AuthStyle: "bearer", Protocol: ProtocolOpenAIChat, NativeTools: true,
	},
	{
		ID: ProviderQianfan, DisplayName: "百度千帆 Coding Plan",
		APIURL: "https://qianfan.baidubce.com/v2/coding", Model: "qianfan-code-latest",
		AuthStyle: "bearer", Protocol: ProtocolOpenAIChat, NativeTools: true,
	},
	{
		ID: ProviderVolcengine, DisplayName: "火山方舟 Coding Plan",
		APIURL: "https://ark.cn-beijing.volces.com/api/coding/v3", Model: "ark-code-latest",
		AuthStyle: "bearer", Protocol: ProtocolOpenAIChat, NativeTools: true,
	},
	{
		ID: ProviderMiniMax, DisplayName: "MiniMax",
		APIURL: "https://api.minimax.cn/v1", Model: "MiniMax-M4",
		AuthStyle: "bearer", Protocol: ProtocolOpenAIChat, NativeTools: true,
	},
	{
		ID: ProviderMimo, DisplayName: "Xiaomi MiMo Token Plan / MiMo Claw",
		APIURL: "https://token-plan-cn.xiaomimimo.com/v1", Model: "mimo-v2.6-pro",
		AuthStyle: "bearer", Protocol: ProtocolOpenAIChat, NativeTools: true,
	},
	{
		ID: ProviderGLM, DisplayName: "智谱 GLM",
		APIURL: "https://open.bigmodel.cn/api/paas/v4", Model: "glm-5.4",
		AuthStyle: "bearer", Protocol: ProtocolOpenAIChat, NativeTools: true,
	},
	{
		ID: ProviderHunyuan, DisplayName: "腾讯混元 Hunyuan / TokenHub",
		APIURL: "https://tokenhub.tencentmaas.com/v1", Model: "hy4",
		AuthStyle: "bearer", Protocol: ProtocolOpenAIChat, NativeTools: true,
	},
	{
		ID: ProviderTencentHY, DisplayName: "Tencent HY (alias)",
		APIURL: "https://tokenhub.tencentmaas.com/v1", Model: "hy4",
		AuthStyle: "bearer", Protocol: ProtocolOpenAIChat, NativeTools: true,
	},
	{
		ID: ProviderTeleAI, DisplayName: "中国电信星辰 TokenHub",
		APIURL: "https://ai.ctaigw.cn/coding/v1", Model: "GLM-5.2",
		AuthStyle: "bearer", Protocol: ProtocolOpenAIChat, NativeTools: true,
	},
	{
		ID: ProviderCTYun, DisplayName: "天翼云息壤 TokenHub (alias)",
		APIURL: "https://ai.ctaigw.cn/coding/v1", Model: "GLM-5.2",
		AuthStyle: "bearer", Protocol: ProtocolOpenAIChat, NativeTools: true,
	},
	{
		ID: ProviderOllama, DisplayName: "Ollama (本地)",
		APIURL:    "http://localhost:11434/v1",
		AuthStyle: "bearer", Protocol: ProtocolOpenAIChat, NativeTools: false,
	},
	{
		ID: ProviderLMStudio, DisplayName: "LM Studio (本地)",
		APIURL:    "http://localhost:1234/v1",
		AuthStyle: "bearer", Protocol: ProtocolOpenAIChat, NativeTools: false,
	},
	{
		ID: ProviderVLLM, DisplayName: "vLLM (本地/自托管)",
		APIURL:    "http://localhost:8000/v1",
		AuthStyle: "bearer", Protocol: ProtocolOpenAIChat, NativeTools: false,
	},
	{
		ID: ProviderLlamaCPP, DisplayName: "llama.cpp server (本地)",
		APIURL:    "http://localhost:8080/v1",
		AuthStyle: "bearer", Protocol: ProtocolOpenAIChat, NativeTools: false,
	},
	{
		ID: ProviderSGLang, DisplayName: "SGLang (本地/自托管)",
		APIURL:    "http://localhost:30000/v1",
		AuthStyle: "bearer", Protocol: ProtocolOpenAIChat, NativeTools: false,
	},
	{
		ID: ProviderLocalAI, DisplayName: "LocalAI (本地)",
		APIURL:    "http://localhost:8080/v1",
		AuthStyle: "bearer", Protocol: ProtocolOpenAIChat, NativeTools: false,
	},
	{
		ID: ProviderXAI, DisplayName: "xAI Grok",
		APIURL: "https://api.x.ai/v1", Model: "grok-4.7",
		AuthStyle: "bearer", Protocol: ProtocolOpenAIChat, NativeTools: true,
	},
	{
		ID: ProviderOpenRouter, DisplayName: "OpenRouter",
		APIURL:    "https://openrouter.ai/api/v1",
		AuthStyle: "bearer", Protocol: ProtocolOpenAIChat, NativeTools: false,
	},
	{
		ID: ProviderGrok, DisplayName: "Grok (alias)",
		APIURL: "https://api.x.ai/v1", Model: "grok-4.7",
		AuthStyle: "bearer", Protocol: ProtocolOpenAIChat, NativeTools: true,
	},
}

// AllModelPresets includes historical IDs for saved configurations. Only the
// provider default and entries marked Alternative appear in offline suggestions.
// Source links and the verification date are in README.md.
var AllModelPresets = []ModelPreset{
	{Provider: ProviderDeepSeek, ID: "deepseek-flash", ContextWindowTokens: 1_048_576, MaxOutputTokens: 393_216, SupportsVision: true},
	{Provider: ProviderDeepSeek, ID: "deepseek-v4.1-flash", ContextWindowTokens: 1_048_576, SupportsVision: true},
	{Provider: ProviderDeepSeek, ID: "deepseek-v4.1-flash-expires-on-0910", ContextWindowTokens: 1_048_576, SupportsVision: true},
	{Provider: ProviderDeepSeek, ID: "deepseek-v4-flash-vision-exp", ContextWindowTokens: 1_048_576, SupportsVision: true},
	{Provider: ProviderDeepSeek, ID: "deepseek-v4-flash", ContextWindowTokens: 1_048_576, SupportsVision: true},
	{Provider: ProviderDeepSeek, ID: "deepseek-v4-pro", ContextWindowTokens: 1_048_576, MaxOutputTokens: 393_216, Alternative: true},
	{Provider: ProviderGLM, ID: "glm-5.4", ContextWindowTokens: 1_000_000, MaxOutputTokens: 128_000, SupportsVision: true},
	{Provider: ProviderGLM, ID: "glm-5.3-flashx", ContextWindowTokens: 1_000_000, MaxOutputTokens: 128_000, SupportsVision: true, Alternative: true},
	{Provider: ProviderGLM, ID: "glm-5.3-flash", ContextWindowTokens: 1_000_000, MaxOutputTokens: 128_000, SupportsVision: true, Alternative: true},
	{Provider: ProviderGLM, ID: "glm-5.3", ContextWindowTokens: 1_000_000},
	{Provider: ProviderMiniMax, ID: "MiniMax-M4", ContextWindowTokens: 1_000_000, SupportsVision: true},
	{Provider: ProviderMiniMax, ID: "MiniMax-M3.1-Flash", ContextWindowTokens: 1_000_000, SupportsVision: true, Alternative: true},
	{Provider: ProviderMiniMax, ID: "MiniMax-M3", ContextWindowTokens: 1_000_000, SupportsVision: true, Alternative: true},
	{Provider: ProviderMiniMax, ID: "MiniMax-M2.7", ContextWindowTokens: 204_800},
	{Provider: ProviderMiniMax, ID: "MiniMax-M2.7-highspeed", ContextWindowTokens: 204_800},
	{Provider: ProviderMiniMax, ID: "MiniMax-M2.5", ContextWindowTokens: 204_800},
	{Provider: ProviderMiniMax, ID: "MiniMax-M2.5-highspeed", ContextWindowTokens: 204_800},
	{Provider: ProviderMimo, ID: "mimo-v2.6-pro", ContextWindowTokens: 1_000_000, SupportsVision: true},
	{Provider: ProviderMimo, ID: "mimo-v2.6-flash", ContextWindowTokens: 1_000_000, SupportsVision: true, Alternative: true},
	{Provider: ProviderMimo, ID: "mimo-v2.6-pro-ultraspeed", ContextWindowTokens: 1_000_000, SupportsVision: true, Alternative: true},
	{Provider: ProviderMimo, ID: "mimo-v2.5", ContextWindowTokens: 1_000_000, SupportsVision: true},
	{Provider: ProviderMimo, ID: "mimo-v2.5-pro", ContextWindowTokens: 1_000_000},
	{Provider: ProviderMimo, ID: "mimo-v2.5-pro-ultraspeed", ContextWindowTokens: 1_000_000},
	{Provider: ProviderOpenAI, ID: "gpt-6.3-astra", ContextWindowTokens: 1_050_000, MaxInputTokens: 922_000, MaxOutputTokens: 128_000, SupportsVision: true},
	{Provider: ProviderOpenAI, ID: "gpt-6.2-astra", ContextWindowTokens: 1_050_000, MaxInputTokens: 922_000, MaxOutputTokens: 128_000, SupportsVision: true},
	{Provider: ProviderOpenAI, ID: "gpt-6.2-sol", ContextWindowTokens: 1_050_000, MaxInputTokens: 922_000, MaxOutputTokens: 128_000, SupportsVision: true, Alternative: true},
	{Provider: ProviderOpenAI, ID: "gpt-6.1-terra", ContextWindowTokens: 1_050_000, MaxOutputTokens: 128_000, SupportsVision: true, Alternative: true},
	{Provider: ProviderOpenAI, ID: "gpt-6-astra", ContextWindowTokens: 1_050_000, SupportsVision: true},
	{Provider: ProviderOpenAI, ID: "gpt-6", ContextWindowTokens: 1_050_000, SupportsVision: true},
	{Provider: ProviderOpenAI, ID: "chatgpt-6", ContextWindowTokens: 1_050_000, SupportsVision: true},
	{Provider: ProviderOpenAI, ID: "chatgpt6", ContextWindowTokens: 1_050_000, SupportsVision: true},
	{Provider: ProviderOpenAI, ID: "gpt-6-sol", ContextWindowTokens: 1_050_000, SupportsVision: true},
	{Provider: ProviderOpenAI, ID: "gpt-6-terra", ContextWindowTokens: 1_050_000, SupportsVision: true},
	{Provider: ProviderOpenAI, ID: "gpt-6-luna", ContextWindowTokens: 1_050_000, MaxOutputTokens: 128_000, SupportsVision: true, Alternative: true},
	{Provider: ProviderOpenAI, ID: "gpt-5.6", ContextWindowTokens: 1_050_000, SupportsVision: true},
	{Provider: ProviderOpenAI, ID: "gpt-5.6-sol", ContextWindowTokens: 1_050_000, SupportsVision: true},
	{Provider: ProviderOpenAI, ID: "gpt-5.6-terra", ContextWindowTokens: 1_050_000, SupportsVision: true},
	{Provider: ProviderOpenAI, ID: "gpt-5.6-luna", ContextWindowTokens: 1_050_000, SupportsVision: true},
	{Provider: ProviderOpenAI, ID: "gpt-5.5", ContextWindowTokens: 400_000, SupportsVision: true},
	{Provider: ProviderAnthropic, ID: "claude-fable-5-2", ContextWindowTokens: 1_000_000, MaxOutputTokens: 128_000, SupportsVision: true, Alternative: true},
	{Provider: ProviderAnthropic, ID: "claude-sonnet-5-5", ContextWindowTokens: 1_000_000, MaxOutputTokens: 128_000, SupportsVision: true, Alternative: true},
	{Provider: ProviderAnthropic, ID: "claude-haiku-5-5", ContextWindowTokens: 1_000_000, MaxOutputTokens: 128_000, SupportsVision: true, Alternative: true},
	{Provider: ProviderAnthropic, ID: "claude-opus-5-5", ContextWindowTokens: 1_000_000, MaxOutputTokens: 128_000, SupportsVision: true},
	{Provider: ProviderAnthropic, ID: "claude-opus-5", ContextWindowTokens: 1_000_000, SupportsVision: true},
	{Provider: ProviderAnthropic, ID: "claude-sonnet-5", ContextWindowTokens: 1_000_000, SupportsVision: true},
	{Provider: ProviderAnthropic, ID: "claude-fable-5-1", ContextWindowTokens: 1_000_000, SupportsVision: true},
	{Provider: ProviderAnthropic, ID: "claude-fable-5", ContextWindowTokens: 1_000_000, SupportsVision: true},
	{Provider: ProviderAnthropic, ID: "claude-haiku-4-5", ContextWindowTokens: 200_000, SupportsVision: true},
	{Provider: ProviderAnthropic, ID: "claude-haiku-4-5-20251001", ContextWindowTokens: 200_000, SupportsVision: true},
	{Provider: ProviderAnthropic, ID: "claude-opus-4-8", ContextWindowTokens: 1_000_000, SupportsVision: true},
	{Provider: ProviderGoogle, ID: "gemini-4-hydrogen", ContextWindowTokens: 1_048_576, MaxOutputTokens: 65_536, SupportsVision: true},
	{Provider: ProviderGoogle, ID: "gemini-4-neon", ContextWindowTokens: 1_048_576, MaxOutputTokens: 65_536, SupportsVision: true, Alternative: true},
	{Provider: ProviderGoogle, ID: "gemini-4-carbon", ContextWindowTokens: 1_048_576, MaxOutputTokens: 65_536, SupportsVision: true, Alternative: true},
	{Provider: ProviderGoogle, ID: "gemini-3.8-flash", ContextWindowTokens: 1_048_576, SupportsVision: true},
	{Provider: ProviderGoogle, ID: "gemini-3.7-flash", ContextWindowTokens: 1_048_576, SupportsVision: true},
	{Provider: ProviderGoogle, ID: "gemini-3.6-flash", ContextWindowTokens: 1_048_576, SupportsVision: true},
	{Provider: ProviderGoogle, ID: "gemini-3.5-flash", ContextWindowTokens: 1_048_576, SupportsVision: true},
	{Provider: ProviderGoogle, ID: "gemini-3.5-flash-lite", ContextWindowTokens: 1_048_576, SupportsVision: true},
	{Provider: ProviderQwen, ID: "qwen4-max", ContextWindowTokens: 1_000_000, MaxOutputTokens: 131_072, SupportsVision: true},
	{Provider: ProviderQwen, ID: "qwen3.8-max", ContextWindowTokens: 1_000_000, SupportsVision: true},
	{Provider: ProviderQwen, ID: "qwen3.8-flash", ContextWindowTokens: 1_000_000, SupportsVision: true, Alternative: true},
	{Provider: ProviderQwen, ID: "qwen3.7-plus", ContextWindowTokens: 1_000_000, SupportsVision: true, Alternative: true},
	{Provider: ProviderHunyuan, ID: "hy4", ContextWindowTokens: 1_000_000, MaxInputTokens: 960_000, MaxOutputTokens: 64_000, SupportsVision: true},
	{Provider: ProviderHunyuan, ID: "hy4-flash", ContextWindowTokens: 1_000_000, MaxInputTokens: 960_000, MaxOutputTokens: 64_000, SupportsVision: true, Alternative: true},
	{Provider: ProviderHunyuan, ID: "hy4-preview", ContextWindowTokens: 1_000_000},
	{Provider: ProviderHunyuan, ID: "hy3", ContextWindowTokens: 256_000},
	{Provider: ProviderXAI, ID: "grok-4.7", ContextWindowTokens: 500_000, SupportsVision: true},
	{Provider: ProviderXAI, ID: "grok-4.6", ContextWindowTokens: 500_000, SupportsVision: true},
	{Provider: ProviderXAI, ID: "grok-4.5", ContextWindowTokens: 500_000, SupportsVision: true},
	{Provider: ProviderXAI, ID: "grok-4.3", ContextWindowTokens: 1_000_000, SupportsVision: true},
	{Provider: ProviderXAI, ID: "grok-4", ContextWindowTokens: 256_000, SupportsVision: true},
}

// FindModelPreset resolves exact official IDs case-insensitively. Gateways often
// expose an official model under provider=custom, so a unique exact ID remains
// useful even when the configured provider is a proxy rather than the vendor.
func FindModelPreset(provider, model string) (ModelPreset, bool) {
	provider = CanonicalProviderID(provider)
	model = strings.ToLower(strings.TrimSpace(model))
	if model == "" {
		return ModelPreset{}, false
	}
	for _, preset := range AllModelPresets {
		if !strings.EqualFold(preset.ID, model) {
			continue
		}
		if provider == "" || provider == string(ProviderCustom) || provider == string(preset.Provider) {
			return preset, true
		}
	}
	return ModelPreset{}, false
}

// CanonicalProviderID groups provider aliases without rewriting saved configuration.
func CanonicalProviderID(provider string) string {
	switch strings.ToLower(strings.TrimSpace(provider)) {
	case string(ProviderTencentHY):
		return string(ProviderHunyuan)
	case string(ProviderGrok):
		return string(ProviderXAI)
	case string(ProviderCTYun):
		return string(ProviderTeleAI)
	default:
		return strings.ToLower(strings.TrimSpace(provider))
	}
}

// FindProvider 按 ID 查找预设
func FindProvider(id string) (ProviderPreset, bool) {
	id = strings.ToLower(strings.TrimSpace(id))
	for _, p := range AllProviders {
		if string(p.ID) == id {
			return p, true
		}
	}
	return ProviderPreset{}, false
}

// officialModelAliases maps marketing or retired IDs to the names the vendor
// currently accepts. DeepSeek's product name is "V4.1 Flash", but the official
// API only accepts deepseek-flash and deepseek-v4-pro.
var officialModelAliases = map[string]string{
	"deepseek-v4.1-flash":                 "deepseek-flash",
	"deepseek-v4.1-flash-expires-on-0910": "deepseek-flash",
}

// CanonicalModelID rewrites known retired or marketing IDs to the official
// request name. Unknown IDs are returned unchanged.
func CanonicalModelID(model string) string {
	key := strings.ToLower(strings.TrimSpace(model))
	if alias, ok := officialModelAliases[key]; ok {
		return alias
	}
	return strings.TrimSpace(model)
}

// ApplyProviderDefaults 根据 provider 填充空的 api_url / model_name
func ApplyProviderDefaults(cfg *Config) {
	if cfg == nil {
		return
	}
	p := strings.ToLower(strings.TrimSpace(cfg.Provider))
	preset, known := FindProvider(p)
	if strings.TrimSpace(cfg.ApiURL) == "" {
		cfg.ApiURL = preset.APIURL
	}
	if IsLocalProvider(p) {
		// Local OpenAI-compatible servers mount chat routes under /v1. A
		// host:port-only value must not become the native /chat/completions path.
		if u, err := url.Parse(cfg.ApiURL); err == nil && u.Host != "" && (u.Path == "" || u.Path == "/") {
			u.Path = "/v1"
			u.RawPath = ""
			cfg.ApiURL = u.String()
		}
	}
	if strings.TrimSpace(cfg.ModelName) == "" {
		cfg.ModelName = preset.Model
	}
	if protocol := strings.TrimSpace(cfg.APIProtocol); protocol == "" || strings.EqualFold(protocol, ProtocolAuto) {
		if known {
			cfg.APIProtocol = preset.Protocol
		} else {
			cfg.APIProtocol = cfg.EffectiveAPIProtocol()
		}
	}
	cfg.ModelName = strings.TrimSpace(cfg.ModelName)
	if u, err := url.Parse(cfg.ApiURL); err == nil && strings.EqualFold(u.Hostname(), "api.deepseek.com") {
		cfg.ModelName = CanonicalModelID(cfg.ModelName)
	}
	cfg.ApiURL = NormalizeAPIURL(cfg.ApiURL, cfg.APIProtocol)
}

// NormalizeChatURL retains an existing endpoint and defaults to Chat Completions.
func NormalizeChatURL(raw string) string {
	return NormalizeAPIURL(raw, ProtocolAuto)
}

// apiEndpoint separates the escaped gateway prefix from the final route.
// A URL in a query parameter, a fragment or userinfo cannot select a protocol.
func apiEndpoint(u *url.URL, provider string) (string, string) {
	var path, host string
	if u != nil {
		path = strings.TrimRight(u.EscapedPath(), "/")
		host = strings.ToLower(u.Hostname())
	}
	switch {
	case strings.HasSuffix(path, "/chat/completions"):
		return strings.TrimSuffix(path, "/chat/completions"), ProtocolOpenAIChat
	case strings.HasSuffix(path, "/responses"):
		return strings.TrimSuffix(path, "/responses"), ProtocolOpenAIResponses
	case strings.HasSuffix(path, "/messages"):
		return strings.TrimSuffix(path, "/messages"), ProtocolAnthropicMessages
	case strings.EqualFold(strings.TrimSpace(provider), string(ProviderAnthropic)), host == "anthropic.com", strings.HasSuffix(host, ".anthropic.com"):
		return path, ProtocolAnthropicMessages
	default:
		return path, ProtocolOpenAIChat
	}
}

// IsAnthropic 是否 Anthropic API
func (c *Config) IsAnthropic() bool {
	return c.EffectiveAPIProtocol() == ProtocolAnthropicMessages
}

// IsOpenAICompatible 是否 OpenAI 兼容 Chat Completions
func (c *Config) IsOpenAICompatible() bool {
	return c.EffectiveAPIProtocol() == ProtocolOpenAIChat
}

func (c *Config) IsOpenAIResponses() bool {
	return c.EffectiveAPIProtocol() == ProtocolOpenAIResponses
}

func (c *Config) EffectiveAPIProtocol() string {
	protocol := strings.ToLower(strings.TrimSpace(c.APIProtocol))
	if protocol != "" && protocol != ProtocolAuto {
		return protocol
	}
	u, _ := url.Parse(strings.TrimSpace(c.ApiURL))
	_, protocol = apiEndpoint(u, c.Provider)
	return protocol
}

const (
	defaultLLMTimeoutSec = 120
	// MaxLLMTimeoutSeconds is the largest whole-second Go duration.
	MaxLLMTimeoutSeconds = math.MaxInt64 / int64(time.Second)
)

// EffectiveLLMTimeout 单步 LLM 超时秒
func (c *Config) EffectiveLLMTimeout() int {
	if c.LLMTimeoutSec > 0 {
		return c.LLMTimeoutSec
	}
	return defaultLLMTimeoutSec
}

// EffectiveLLMRetries 重试次数
func (c *Config) EffectiveLLMRetries() int {
	if c.LLMRetries > 0 {
		return c.LLMRetries
	}
	return 3
}

// EffectiveSSHTimeout SSH 单命令超时秒
func (c *Config) EffectiveSSHTimeout() int {
	if c.SSHCommandTimeoutSec > 0 {
		return c.SSHCommandTimeoutSec
	}
	return 90
}

// EffectiveSSHMaxOutputBytes SSH 单命令回传上限（字节）；超出后截断并继续排空管道，不报错
func (c *Config) EffectiveSSHMaxOutputBytes() int {
	if c.SSHMaxOutputBytes > 0 {
		return c.SSHMaxOutputBytes
	}
	return 512 * 1024
}

// NormalizeAPIURL selects the request endpoint without duplicating API versions.
// Explicit protocol wins; custom gateway prefixes are preserved.
func NormalizeAPIURL(raw, protocol string) string {
	raw = strings.TrimSpace(raw)
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" {
		return raw
	}
	path, inferred := apiEndpoint(u, "")
	protocol = strings.ToLower(strings.TrimSpace(protocol))
	if protocol == "" || protocol == ProtocolAuto {
		protocol = inferred
	}
	if strings.EqualFold(u.Hostname(), "api.deepseek.com") {
		if protocol == ProtocolAnthropicMessages {
			switch {
			case path == "" || path == "/v1":
				path = "/anthropic/v1"
			case strings.HasSuffix(path, "/anthropic"):
				path += "/v1"
			case !strings.HasSuffix(path, "/anthropic/v1"):
				path += "/anthropic/v1"
			}
		} else if path == "/anthropic" || path == "/anthropic/v1" {
			path = ""
		}
	}
	switch protocol {
	case ProtocolOpenAIChat:
		path += "/chat/completions"
	case ProtocolOpenAIResponses:
		path += "/responses"
	case ProtocolAnthropicMessages:
		if path == "" && strings.EqualFold(u.Hostname(), "api.anthropic.com") {
			path = "/v1"
		}
		path += "/messages"
	default:
		return raw
	}
	// The escaped path came from net/url and the suffixes are ASCII literals.
	u.RawPath = path
	u.Path, _ = url.PathUnescape(path)
	return u.String()
}

// IsLocalProvider reports whether a provider serves user-installed model IDs.
func IsLocalProvider(provider string) bool {
	switch CanonicalProviderID(provider) {
	case string(ProviderOllama), string(ProviderLMStudio), string(ProviderVLLM),
		string(ProviderLlamaCPP), string(ProviderSGLang), string(ProviderLocalAI):
		return true
	default:
		return false
	}
}

// ProviderModelSuggestions contains currently selectable model IDs. Historical
// capability entries are intentionally not offered as new configuration choices.
func ProviderModelSuggestions(provider string) []string {
	p, ok := FindProvider(CanonicalProviderID(provider))
	if !ok || p.Model == "" || IsLocalProvider(provider) {
		return nil
	}
	ids := []string{p.Model}
	for _, model := range AllModelPresets {
		if model.Provider == p.ID && model.Alternative {
			ids = append(ids, model.ID)
		}
	}
	return ids
}

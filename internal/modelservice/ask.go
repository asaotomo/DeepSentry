package modelservice

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"unicode/utf8"

	"ai-edr/internal/textutil"
)

const aliasInstruction = "Input may contain opaque placeholders of the form [[DS_…]]. When referring to one, copy the full placeholder verbatim, including its label if present."

// PlaceholderInstruction describes the aliases for this request without
// disclosing the local originals or the reverse mapping.
func (r *Redactor) PlaceholderInstruction() string {
	if len(r.usedAliases) == 0 {
		return aliasInstruction
	}
	labels, _ := json.Marshal(r.usedAliases)
	return aliasInstruction + " The following substitute labels must also be copied verbatim when referenced: " + string(labels)
}

type AskOptions struct {
	Model, Prompt, Thinking, Image string
	Instruction                    string
	ImageData                      []byte
	Redactor                       *Redactor
}

type askInput struct {
	model, text, instruction, thinking string
	image                              *inlineImage
}

type inlineImage struct {
	MIME string `json:"mimeType"`
	Data string `json:"data"`
}

type askReply struct {
	text      string
	truncated bool
}

type chatMessage struct {
	Role    string `json:"role"`
	Content any    `json:"content"`
}

// AskProvider sends a single user-initiated request with no tool definitions.
// A base override is used by a compatible endpoint or a local test fixture.
func AskProvider(ctx context.Context, provider, base, key string, opt AskOptions) (string, error) {
	switch provider {
	case "deepseek", "gemini", "anthropic", "openrouter", "xai", "ollama", "compatible":
	default:
		return "", errors.New("请选择 deepseek、gemini、anthropic、openrouter、xai、ollama 或 compatible")
	}
	preset, _ := CatalogPreset(provider)
	if preset.KeyEnv != "" && strings.TrimSpace(key) == "" {
		return "", errors.New("请设置 " + preset.KeyEnv)
	}
	if base == "" {
		base = preset.Base
	}
	c, err := newClient(provider, base, key)
	if err != nil {
		return "", err
	}
	return c.ask(ctx, opt)
}

func (c *client) ask(ctx context.Context, opt AskOptions) (string, error) {
	if len(opt.Prompt) <= MaxTextBytes {
		opt.Prompt = textutil.NormalizeUTF8(opt.Prompt)
	}
	if strings.TrimSpace(opt.Prompt) == "" || len(opt.Prompt) > MaxTextBytes || !utf8.ValidString(opt.Prompt) {
		return "", errors.New("请输入最多 256 KiB 的非空 UTF-8 文本")
	}
	opt.Model = strings.TrimSpace(opt.Model)
	if opt.Model == "" {
		if c.provider != "deepseek" {
			return "", errors.New("请用 --model 指定模型 ID，可先运行 model list")
		}
		opt.Model = DefaultDeepSeekModel
	}
	if c.provider != "deepseek" && opt.Thinking != "" && opt.Thinking != "auto" {
		return "", errors.New("此服务商使用默认思考设置，--thinking 的显式档位适用于 DeepSeek")
	}
	if opt.Image != "" && opt.ImageData != nil {
		return "", errors.New("请选择一个图片来源")
	}
	hasImage := opt.Image != "" || opt.ImageData != nil
	input := askInput{model: opt.Model, text: opt.Prompt, thinking: opt.Thinking, instruction: opt.Instruction}
	if opt.Redactor != nil {
		opt.Redactor.WithContext(ctx)
		if hasImage {
			return "", errors.New("启用文本脱敏时，请移除图像附件")
		}
		masked, err := opt.Redactor.MaskAgentText([]string{input.text, input.instruction}, []string{c.key}, nil)
		if err != nil {
			return "", err
		}
		input.text, input.instruction = masked[0], masked[1]
		if input.instruction != "" {
			input.instruction += "\n"
		}
		input.instruction += opt.Redactor.PlaceholderInstruction()
	}
	if hasImage {
		if c.provider == "deepseek" && opt.Model == "deepseek-v4-pro" {
			return "", errors.New("请为图像输入选择支持视觉的模型，例如 deepseek-flash")
		}
		var image *inlineImage
		var err error
		if opt.ImageData != nil {
			image, err = encodeImage(opt.ImageData, c.provider)
		} else {
			image, err = loadImage(opt.Image, c.provider)
		}
		if err != nil {
			return "", err
		}
		input.image = image
	}
	var reply askReply
	var err error
	switch c.provider {
	case "gemini":
		reply, err = c.askGemini(ctx, input)
	case "anthropic":
		reply, err = c.askAnthropic(ctx, input)
	case "ollama":
		reply, err = c.askOllama(ctx, input)
	default:
		reply, err = c.askChat(ctx, input)
	}
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(reply.text) == "" {
		return "", errors.New("模型接口未返回正文")
	}
	if opt.Redactor != nil {
		reply.text, err = opt.Redactor.Restore(reply.text)
		if err != nil {
			return "", err
		}
	}
	if reply.truncated {
		return reply.text, errors.New("模型输出达到上限，正文不完整")
	}
	return reply.text, nil
}

func (c *client) askChat(ctx context.Context, in askInput) (askReply, error) {
	var thinking map[string]string
	var effort string
	switch in.thinking {
	case "", "auto":
	case "off":
		thinking = map[string]string{"type": "disabled"}
	case "on", "low", "high", "max":
		thinking = map[string]string{"type": "enabled"}
		if in.thinking != "on" {
			effort = in.thinking
		}
	default:
		return askReply{}, errors.New("思考选项须为 auto、off、on、low、high 或 max")
	}
	var messages []chatMessage
	if in.instruction != "" {
		messages = append(messages, chatMessage{"system", in.instruction})
	}
	var content any = in.text
	if in.image != nil {
		url := "data:" + in.image.MIME + ";base64," + in.image.Data
		content = []map[string]any{
			{"type": "text", "text": in.text},
			{"type": "image_url", "image_url": map[string]string{"url": url}},
		}
	}
	messages = append(messages, chatMessage{"user", content})
	body := struct {
		Model    string            `json:"model"`
		Messages []chatMessage     `json:"messages"`
		Thinking map[string]string `json:"thinking,omitempty"`
		Effort   string            `json:"reasoning_effort,omitempty"`
	}{in.model, messages, thinking, effort}
	data, _, err := c.postJSON(ctx, "/chat/completions", body, 48<<20)
	if err != nil {
		return askReply{}, err
	}
	var response struct {
		Choices []struct {
			Message      struct{ Content string }
			FinishReason string `json:"finish_reason"`
		}
	}
	if err := json.Unmarshal(data, &response); err != nil || len(response.Choices) == 0 {
		return askReply{}, errors.New("模型接口未返回正文")
	}
	choice := response.Choices[0]
	return askReply{choice.Message.Content, choice.FinishReason == "length"}, nil
}

var geminiModelID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,255}$`)

func (c *client) askGemini(ctx context.Context, in askInput) (askReply, error) {
	model := strings.TrimPrefix(in.model, "models/")
	if !geminiModelID.MatchString(model) {
		return askReply{}, errors.New("请输入有效的 Gemini 模型 ID")
	}
	type part struct {
		Text       string       `json:"text,omitempty"`
		InlineData *inlineImage `json:"inlineData,omitempty"`
		Thought    bool         `json:"thought,omitempty"`
	}
	type content struct {
		Role  string `json:"role,omitempty"`
		Parts []part `json:"parts"`
	}
	user := content{Role: "user", Parts: []part{{Text: in.text}}}
	if in.image != nil {
		user.Parts = append(user.Parts, part{InlineData: in.image})
	}
	body := struct {
		Contents []content `json:"contents"`
		System   *content  `json:"systemInstruction,omitempty"`
	}{Contents: []content{user}}
	if in.instruction != "" {
		body.System = &content{Parts: []part{{Text: in.instruction}}}
	}
	data, _, err := c.postJSON(ctx, "/models/"+model+":generateContent", body, 20_000_000)
	if err != nil {
		return askReply{}, err
	}
	var response struct {
		Candidates []struct {
			Content      content
			FinishReason string `json:"finishReason"`
		}
	}
	if err := json.Unmarshal(data, &response); err != nil || len(response.Candidates) == 0 {
		return askReply{}, errors.New("Gemini 接口未返回正文")
	}
	var text strings.Builder
	candidate := response.Candidates[0]
	for _, p := range candidate.Content.Parts {
		if !p.Thought {
			text.WriteString(p.Text)
		}
	}
	return askReply{text.String(), candidate.FinishReason == "MAX_TOKENS"}, nil
}

func (c *client) askAnthropic(ctx context.Context, in askInput) (askReply, error) {
	var content any = in.text
	if in.image != nil {
		content = []map[string]any{
			{"type": "text", "text": in.text},
			{"type": "image", "source": map[string]string{"type": "base64", "media_type": in.image.MIME, "data": in.image.Data}},
		}
	}
	body := struct {
		Model     string        `json:"model"`
		Messages  []chatMessage `json:"messages"`
		System    string        `json:"system,omitempty"`
		MaxTokens int           `json:"max_tokens"`
	}{in.model, []chatMessage{{"user", content}}, in.instruction, 4096}
	data, _, err := c.postJSON(ctx, "/messages", body, 32<<20)
	if err != nil {
		return askReply{}, err
	}
	var response struct {
		Content    []struct{ Type, Text string }
		StopReason string `json:"stop_reason"`
	}
	if err := json.Unmarshal(data, &response); err != nil || response.Content == nil {
		return askReply{}, errors.New("Claude 接口未返回正文")
	}
	var text strings.Builder
	for _, block := range response.Content {
		if block.Type == "text" {
			text.WriteString(block.Text)
		}
	}
	return askReply{text.String(), response.StopReason == "max_tokens"}, nil
}

func imageSizeLimit(provider string) int64 {
	limit := int64(32 << 20)
	switch provider {
	case "gemini":
		// Keep inline requests within this CLI's 20 MB JSON budget.
		limit = 15_000_000
	case "anthropic":
		// Claude accepts up to 10 MB of base64 data per inline image.
		limit = 7_500_000
	case "xai":
		limit = 20 << 20
	}
	return limit
}

func loadImage(path, provider string) (*inlineImage, error) {
	limit := imageSizeLimit(provider)
	f, _, err := openFile(path, limit)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := readLimited(f, limit)
	if err != nil {
		return nil, err
	}
	return encodeImage(data, provider)
}

func encodeImage(data []byte, provider string) (*inlineImage, error) {
	if int64(len(data)) > imageSizeLimit(provider) {
		return nil, errors.New("图片大小超过服务商的上传上限")
	}
	mime := http.DetectContentType(data)
	if provider == "xai" && mime != "image/png" && mime != "image/jpeg" {
		return nil, errors.New("xAI 图像问答支持 PNG 或 JPEG")
	}
	switch mime {
	case "image/png", "image/jpeg", "image/gif", "image/webp":
		return &inlineImage{MIME: mime, Data: base64.StdEncoding.EncodeToString(data)}, nil
	default:
		return nil, errors.New("请选择 PNG、JPEG、GIF 或 WebP 图像")
	}
}

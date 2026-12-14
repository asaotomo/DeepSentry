package operatorcli

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"

	"ai-edr/internal/config"
	"ai-edr/internal/modelservice"
	"github.com/charmbracelet/x/ansi"
	"golang.org/x/term"
)

const modelUsage = `用法: deepsentry model <命令> [选项]

  setup   设置智能脱敏的默认状态
  settings  让模型理解自然语言并调整脱敏设置
  list    实时获取模型 ID、上下文和多模态元数据
  presets [服务商]  离线查看默认模型和候选 ID，无需密钥
  ask     向指定模型提问，支持单张图像和可选文本脱敏
  redact  在本机预览文本脱敏结果
  search  DeepSeek 网页搜索
  fetch   DeepSeek 公开网页抓取
  ocr     文档或图像 OCR，脱敏开启时可在本机提取 DOCX、PPTX，macOS 也支持图片和 PDF
  tts     DeepSeek 语音合成，写出音频文件
  asr     DeepSeek 语音识别

运行 deepsentry model <命令> --help 查看选项。`

func RunModel(args []string) int {
	if len(args) == 0 || args[0] == "--help" || args[0] == "-h" {
		fmt.Println(modelUsage)
		return 0
	}
	op, args := args[0], args[1:]
	if op == "setup" {
		return runPrivacySetup(args)
	}
	flags := flag.NewFlagSet("deepsentry model "+op, flag.ContinueOnError)
	var input, rules, model, thinking, image, target, purpose, out, voice, format string
	var provider, base, keyEnv string
	var redact, content bool
	var count int
	switch op {
	case "presets":
		flags.StringVar(&provider, "provider", "", "按服务商筛选，例如 openai、google、deepseek")
	case "list":
	case "ask", "settings", "redact", "search", "tts":
		flags.StringVar(&input, "input", "-", "UTF-8 文本文件；- 为标准输入")
	case "fetch":
		flags.StringVar(&target, "url", "", "公开网页的 HTTP(S) 链接")
	case "ocr", "asr":
		flags.StringVar(&input, "file", "", "要上传的本地文件")
	default:
		fmt.Fprintln(os.Stderr, modelUsage)
		return 2
	}
	if op == "ask" || op == "list" || op == "settings" {
		providers := "使用 model presets 中的服务商名称，或 gemini、openrouter、ollama、lmstudio、llamacpp、vllm、sglang、localai、compatible"
		flags.StringVar(&provider, "provider", "deepseek", providers)
		flags.StringVar(&base, "base-url", "", "模型基础 URL，适用于 compatible、ollama、lmstudio 或 llamacpp")
		flags.StringVar(&keyEnv, "key-env", "", "API Key 环境变量名，适用于 compatible、ollama、lmstudio 或 llamacpp")
	}
	usesPrivacy := op == "ask" || op == "search" || op == "fetch" || op == "tts" || op == "ocr" || op == "asr"
	if usesPrivacy {
		flags.BoolVar(&redact, "redact", false, "覆盖本次脱敏设置。--redact=false 允许原样发送本次内容")
	}
	switch op {
	case "ask":
		flags.StringVar(&model, "model", "", "模型 ID。留空使用该服务商的内置默认值，本地或自定义服务请显式指定")
		flags.StringVar(&thinking, "thinking", "auto", "DeepSeek 思考档位。auto | off | on | low | high | max")
		flags.StringVar(&image, "image", "", "可选的本地图像文件")
	case "settings":
		flags.StringVar(&model, "model", "", "设置助手使用的模型 ID。留空使用该服务商的内置默认值")
	case "redact":
		redact = true
	case "search":
		flags.IntVar(&count, "count", 5, "搜索结果数，1 到 50")
		flags.BoolVar(&content, "content", false, "请求网页正文")
	case "ocr":
		flags.StringVar(&purpose, "purpose", "text_recognition", "text_recognition | rich_layout_recognition")
	case "tts":
		flags.StringVar(&out, "out", "", "新音频文件路径")
		flags.StringVar(&voice, "voice", "stella", "stella | tide")
		flags.StringVar(&format, "format", "wav", "wav | pcm")
	}
	if op == "ask" || op == "redact" || op == "search" || op == "fetch" || op == "tts" {
		flags.StringVar(&rules, "rules", "", "附加脱敏规则 JSON 文件（正则表达式字符串数组）")
	}
	if err := flags.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		return 2
	}
	if op == "presets" {
		if flags.NArg() > 1 || flags.NArg() == 1 && provider != "" {
			fmt.Fprintln(os.Stderr, "用法: deepsentry model presets [服务商]")
			return 2
		}
		if flags.NArg() == 1 {
			provider = flags.Arg(0)
		}
		report, err := ModelPresets(provider)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 2
		}
		fmt.Println(report)
		return 0
	}
	if flags.NArg() != 0 || (op == "fetch" && target == "") || (op == "tts" && out == "") || ((op == "ocr" || op == "asr") && input == "") {
		flags.Usage()
		return 2
	}
	if op == "list" || op == "ask" || op == "settings" {
		service, err := resolveModelService(op, modelServiceOptions{provider, base, keyEnv, model})
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 2
		}
		provider, base, keyEnv, model = service.provider, service.base, service.keyEnv, service.model
	}
	var stdin *bufio.Reader
	if usesPrivacy {
		stdin = bufio.NewReader(os.Stdin)
		var err error
		redact, err = privacyForAsk(flags, redact, op == "ask" && privacyTerminal(), stdin, os.Stderr)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
	}
	if rules != "" && !redact {
		fmt.Fprintln(os.Stderr, "请使用 --redact 启用附加规则")
		return 2
	}
	if redact && (image != "" || (op == "ocr" && !localOCRPath(input)) || op == "asr") {
		fmt.Fprintln(os.Stderr, "脱敏已开启，文件会按原始字节上传。请移除附件，或明确使用 --redact=false 允许本次上传")
		return 2
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	var err error
	if op == "list" {
		err = printModelCatalog(ctx, provider, base, keyEnv)
	} else if op == "ask" {
		opt := modelservice.AskOptions{Model: model, Thinking: thinking, Image: image}
		err = askModel(ctx, provider, base, keyEnv, input, rules, redact, stdin, opt)
	} else if op == "redact" {
		err = previewModelRedaction(input, rules)
	} else if op == "settings" {
		err = runSettingsRequest(ctx, provider, base, keyEnv, model, input)
	} else if op == "ocr" && redact {
		var text string
		text, err = localOCRFileText(ctx, input)
		if err == nil {
			_, err = fmt.Fprintln(os.Stdout, text)
		}
	} else {
		var redactor *modelservice.Redactor
		if redact {
			redactor, err = modelRedactor(rules)
		}
		if err == nil {
			err = runModelApplication(ctx, op, modelApplicationOptions{input: input, target: target, purpose: purpose, out: out, voice: voice, format: format, count: count, content: content}, redactor)
		}
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return 0
}

type modelServiceOptions struct {
	provider, base, keyEnv, model string
}

// Keep the standalone commands config-free. Reuse the main catalog for
// defaults, using native adapters where available and the fixed vendor Chat
// endpoint otherwise. Never pair an implicit credential with a caller URL.
func resolveModelService(op string, opt modelServiceOptions) (modelServiceOptions, error) {
	opt.provider = config.CanonicalProviderID(opt.provider)
	if opt.provider == "gemini" {
		opt.provider = "google"
	}
	if opt.provider == "compatible" || opt.provider == "custom" {
		opt.provider = "compatible"
		return opt, nil
	}
	preset, ok := config.FindProvider(opt.provider)
	if !ok {
		return opt, errors.New("未知模型服务商，请运行 model presets 查看内置选项")
	}
	local := config.IsLocalProvider(opt.provider)
	if !local && (opt.base != "" || opt.keyEnv != "") {
		return opt, errors.New("自定义模型地址或凭据请使用 --provider compatible")
	}
	if op != "list" && strings.TrimSpace(opt.model) == "" {
		opt.model = preset.Model
	}
	switch opt.provider {
	case "google":
		opt.provider = "gemini"
		return opt, nil
	case "deepseek", "anthropic", "openrouter", "xai", "ollama":
		return opt, nil
	case "openai", "lmstudio", "llamacpp":
		if op == "list" {
			return opt, nil
		}
	}
	if !local {
		opt.keyEnv = strings.ToUpper(opt.provider) + "_API_KEY"
		if opt.provider == "qwen" {
			opt.keyEnv = "DASHSCOPE_API_KEY"
		}
	}
	if opt.base == "" {
		opt.base = preset.APIURL
	}
	if local {
		cfg := config.Config{Provider: opt.provider, ApiURL: opt.base}
		config.ApplyProviderDefaults(&cfg)
		opt.base = strings.TrimSuffix(cfg.ApiURL, "/chat/completions")
	}
	opt.provider = "compatible"
	return opt, nil
}

type modelApplicationOptions struct {
	input, target, purpose, out, voice, format string
	count                                      int
	content                                    bool
}

func runModelApplication(ctx context.Context, op string, opts modelApplicationOptions, redactor *modelservice.Redactor) error {
	key := strings.TrimSpace(os.Getenv("DEEPSEEK_API_KEY"))
	mask := func(text string) (string, error) {
		if redactor == nil {
			return text, nil
		}
		return redactor.MaskWithSecrets(text, key)
	}
	if op == "fetch" && redactor != nil {
		if err := checkFetchAddressPrivacy(opts.target, mask); err != nil {
			return err
		}
	}
	d, err := modelservice.NewDeepSeek(key)
	if err != nil {
		return err
	}
	switch op {
	case "search":
		text, err := readModelText(opts.input, modelservice.MaxTextBytes)
		if err != nil {
			return err
		}
		text, err = mask(strings.TrimSpace(text))
		if err != nil {
			return err
		}
		data, err := d.Search(ctx, text, opts.count, opts.content)
		if err == nil && redactor != nil {
			data, err = redactor.RestoreJSON(data)
		}
		return printAPIResponse(data, err)
	case "fetch":
		return printAPIResponse(d.Fetch(ctx, opts.target))
	case "ocr":
		return printAPIResponse(d.OCR(ctx, opts.input, opts.purpose))
	case "asr":
		return printAPIResponse(d.Transcribe(ctx, opts.input))
	case "tts":
		return speakModel(ctx, d, opts.input, opts.out, opts.voice, opts.format, mask)
	default:
		return errors.New("未知 DeepSeek 应用操作")
	}
}

func checkFetchAddressPrivacy(target string, mask func(string) (string, error)) error {
	decoded, err := url.PathUnescape(target)
	if err != nil {
		return errors.New("网页链接含无效的转义字符")
	}
	for _, candidate := range []string{target, decoded} {
		masked, err := mask(candidate)
		if err != nil {
			return err
		}
		if masked != candidate {
			return errors.New("链接包含需要脱敏的内容，请提供公开分享链接")
		}
		if decoded == target {
			break
		}
	}
	return nil
}

func runSettingsRequest(ctx context.Context, provider, base, keyEnv, model, input string) error {
	key, err := modelAPIKey(provider, base, keyEnv, false)
	if err != nil {
		return err
	}
	text, err := readModelText(input, 8192)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	instruction := SettingsIntentPrompt + BuiltinPrivacyActionsPrompt() + "\n当前入口 model settings 仅处理智能脱敏开关和规则。其他设置请求使用 unsupported。"
	profile := config.Config{Provider: provider, ApiURL: base, ApiKey: key, ModelName: model}
	masked, redactor, err := MaskSettingsUtterance(profile, text, ctx)
	if err != nil {
		return err
	}
	if redactor != nil {
		instruction += "\n" + redactor.PlaceholderInstruction()
	}
	opt := modelservice.AskOptions{Model: model, Prompt: masked, Instruction: instruction}
	if provider == "deepseek" {
		opt.Thinking = "off"
	}
	response, err := modelservice.AskProvider(ctx, provider, base, key, opt)
	if err != nil {
		return err
	}
	response, err = RestoreSettingsReply(response, redactor)
	if err != nil {
		return err
	}
	decision, err := DecodeSettingsDecision(response, text)
	if err != nil {
		return err
	}
	output, handled, err := ApplyPrivacySetting(decision)
	if err != nil {
		return err
	}
	if !handled {
		output = "model settings 支持智能脱敏开关和规则。"
	}
	return printModelText(output)
}

func printModelCatalog(ctx context.Context, provider, base, keyEnv string) error {
	key, err := modelAPIKey(provider, base, keyEnv, true)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	models, err := modelservice.ListModels(ctx, provider, base, key)
	if err != nil {
		return err
	}
	return printModelJSON(models)
}

func modelAPIKey(provider, base, keyEnv string, catalog bool) (string, error) {
	preset, ok := modelservice.CatalogPreset(provider)
	if !ok {
		return "", errors.New("未知模型服务商")
	}
	if provider == "compatible" && base == "" {
		return "", errors.New("请选择 --base-url")
	}
	if provider != "compatible" && provider != "ollama" && provider != "lmstudio" && provider != "llamacpp" && (base != "" || keyEnv != "") {
		return "", errors.New("自定义模型地址和凭据请选 --provider compatible、ollama、lmstudio 或 llamacpp")
	}
	if keyEnv == "" {
		keyEnv = preset.KeyEnv
	}
	key := strings.TrimSpace(os.Getenv(keyEnv))
	if keyEnv != "" && key == "" && !(catalog && provider == "openrouter") {
		return "", fmt.Errorf("请设置 %s", keyEnv)
	}
	return key, nil
}

func askModel(ctx context.Context, provider, base, keyEnv, path, rules string, redact bool, stdin io.Reader, opt modelservice.AskOptions) error {
	key, err := modelAPIKey(provider, base, keyEnv, false)
	if err != nil {
		return err
	}
	opt.Prompt, err = readModelTextFrom(stdin, path, modelservice.MaxTextBytes)
	if err != nil {
		return err
	}
	if redact {
		opt.Redactor, err = modelRedactor(rules)
		if err != nil {
			return err
		}
	}
	answer, err := modelservice.AskProvider(ctx, provider, base, key, opt)
	if answer != "" {
		if printErr := printModelText(answer); printErr != nil {
			return printErr
		}
	}
	return err
}

func previewModelRedaction(input, rules string) error {
	text, err := readModelText(input, modelservice.MaxTextBytes)
	if err != nil {
		return err
	}
	redactor, err := modelRedactor(rules)
	if err != nil {
		return err
	}
	masked, err := redactor.Mask(text)
	if err != nil {
		return err
	}
	return printModelText(masked)
}

func modelRedactor(rules string) (*modelservice.Redactor, error) {
	var custom []string
	if rules != "" {
		if rules == "-" {
			return nil, errors.New("请用文件路径加载规则")
		}
		text, err := readModelText(rules, 256<<10)
		if err != nil {
			return nil, err
		}
		if err = json.Unmarshal([]byte(text), &custom); err != nil || custom == nil {
			return nil, errors.New("脱敏规则须为 JSON 字符串数组")
		}
	}
	stored, fixed, err := modelservice.LoadActiveRedactionRules()
	if err != nil {
		return nil, err
	}
	return modelservice.NewRedactorWithPatternRules(custom, stored, fixed...)
}

func readModelText(path string, limit int64) (string, error) {
	return readModelTextFrom(os.Stdin, path, limit)
}

func readModelTextFrom(input io.Reader, path string, limit int64) (string, error) {
	if path != "-" {
		info, err := os.Stat(path)
		if err != nil {
			return "", err
		}
		if !info.Mode().IsRegular() || info.Size() > limit {
			return "", fmt.Errorf("请选择不超过 %d 字节的文本文件", limit)
		}
		file, err := os.Open(path)
		if err != nil {
			return "", err
		}
		defer file.Close()
		input = file
	}
	data, err := io.ReadAll(io.LimitReader(input, limit+1))
	if err != nil {
		return "", err
	}
	if int64(len(data)) > limit || !utf8.Valid(data) {
		return "", fmt.Errorf("输入须为最多 %d 字节的 UTF-8 文本", limit)
	}
	return string(data), nil
}

func speakModel(ctx context.Context, d *modelservice.DeepSeek, input, out, voice, format string, mask func(string) (string, error)) error {
	if _, err := os.Lstat(out); !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("输出路径已存在或不可用: %s", out)
	}
	text, err := readModelText(input, 64<<10)
	if err != nil {
		return err
	}
	text, err = mask(text)
	if err != nil {
		return err
	}
	data, err := d.Speak(ctx, text, voice, format)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(out, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	_, writeErr := f.Write(data)
	if err := errors.Join(writeErr, f.Close()); err != nil {
		_ = os.Remove(out)
		return err
	}
	return nil
}

func printModelText(text string) error {
	if term.IsTerminal(int(os.Stdout.Fd())) {
		text = strings.Map(func(r rune) rune {
			if r == '\n' || r == '\t' || unicode.IsPrint(r) && r != '\u2028' && r != '\u2029' {
				return r
			}
			return -1
		}, ansi.Strip(text))
	}
	if !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	_, err := io.WriteString(os.Stdout, text)
	return err
}

func printModelJSON(value any) error {
	encoder := json.NewEncoder(os.Stdout)
	encoder.SetIndent("", "  ")
	return encoder.Encode(value)
}

func printAPIResponse(raw json.RawMessage, err error) error {
	if err != nil {
		return err
	}
	return printModelJSON(raw)
}

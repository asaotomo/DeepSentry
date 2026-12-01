package operatorcli

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"ai-edr/internal/modelservice"

	"golang.org/x/term"
)

const (
	PrivacySetupQuestion = "是否开启智能脱敏（推荐关闭，自行选择）？"
	PrivacySetupHelp     = "推荐关闭：保留完整任务信息；任务文本中的真实地址、账号或凭据可能发送给所选模型。\n开启：先在本机替换敏感值，工具参数在本机还原并按原权限执行；编码异常和长输出会自动整理。模型看不到真实地址，地址段推理可能受影响；原图和音频需本机提取或另行授权。支持的回复可在本机还原。DOCX、PPTX 可在本机提取正文，macOS 也支持图片和 PDF；首次开启会生成本机规则文件。"
)

func readPrivacyChoice(in *bufio.Reader, out io.Writer, defaultEnabled bool) (bool, error) {
	label := "[y/N]"
	if defaultEnabled {
		label = "[Y/n]"
	}
	if _, err := fmt.Fprintln(out, PrivacySetupHelp); err != nil {
		return false, err
	}
	for {
		if _, err := fmt.Fprintf(out, "%s %s ", PrivacySetupQuestion, label); err != nil {
			return false, err
		}
		answer, err := in.ReadString('\n')
		if err != nil {
			return false, err
		}
		switch strings.ToLower(strings.TrimSpace(answer)) {
		case "":
			return defaultEnabled, nil
		case "y", "yes", "是", "开启":
			return true, nil
		case "n", "no", "否", "关闭":
			return false, nil
		default:
			if _, err := fmt.Fprintln(out, "请输入 y 或 n，或直接回车采用默认值。"); err != nil {
				return false, err
			}
		}
	}
}

func privacyForAsk(flags *flag.FlagSet, redact bool, interactive bool, in *bufio.Reader, out io.Writer) (bool, error) {
	if specified(flags, "redact") {
		return redact, nil
	}
	pref, err := modelservice.LoadPrivacyPreference()
	if err != nil || pref.Configured || !interactive {
		return pref.Enabled, err
	}
	enabled, err := readPrivacyChoice(in, out, false)
	if err != nil {
		return false, err
	}
	if err := modelservice.SavePrivacyPreference(enabled); err != nil {
		return false, err
	}
	if enabled {
		if _, err := modelservice.EnsureBuiltinPrivacyFile(); err != nil {
			return false, err
		}
	}
	return enabled, nil
}

func runPrivacySetup(args []string) int {
	flags := flag.NewFlagSet("deepsentry model setup", flag.ContinueOnError)
	redact := flags.Bool("redact", false, "直接保存默认脱敏设置，可用 --redact=true 或 --redact=false")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if flags.NArg() != 0 {
		flags.Usage()
		return 2
	}
	if !specified(flags, "redact") {
		if !privacyTerminal() {
			fmt.Fprintln(os.Stderr, "非交互环境请指定 --redact=true 或 --redact=false")
			return 2
		}
		_, err := modelservice.LoadPrivacyPreference()
		if err != nil && !errors.Is(err, modelservice.ErrInvalidPrivacyPreference) {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		*redact, err = readPrivacyChoice(bufio.NewReader(os.Stdin), os.Stderr, false)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
	}
	if err := modelservice.SavePrivacyPreference(*redact); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	state := "关闭"
	if *redact {
		state = "开启"
		created, err := modelservice.EnsureBuiltinPrivacyFile()
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		if created {
			if path, err := modelservice.BuiltinPrivacyFilePath(); err == nil {
				fmt.Printf("已生成本机脱敏规则文件 %s\n", path)
			}
		}
	}
	fmt.Printf("已保存设置。智能脱敏已%s。\n", state)
	return 0
}

func privacyTerminal() bool {
	return term.IsTerminal(int(os.Stdin.Fd())) && term.IsTerminal(int(os.Stderr.Fd()))
}

func specified(flags *flag.FlagSet, name string) bool {
	found := false
	flags.Visit(func(f *flag.Flag) {
		if f.Name == name {
			found = true
		}
	})
	return found
}

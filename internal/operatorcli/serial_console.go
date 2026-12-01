package operatorcli

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"ai-edr/internal/serialconsole"

	"github.com/AlecAivazis/survey/v2"
	surveyterm "github.com/AlecAivazis/survey/v2/terminal"
	"github.com/muesli/cancelreader"
	"go.bug.st/serial"
	"golang.org/x/term"
)

type consolePrompt func(survey.Prompt, interface{}, ...survey.AskOpt) error

const defaultConsoleProbeTime = 750 * time.Millisecond

type consoleOptions struct {
	list          bool
	port          string
	baud          int
	probe         time.Duration
	recoverStored bool
}

func RunConsole(args []string, ask consolePrompt) int {
	flags := flag.NewFlagSet("deepsentry console", flag.ContinueOnError)
	list := flags.Bool("list", false, "列出本地串口")
	name := flags.String("port", "", "本地串口，如 /dev/cu.usbserial-1、/dev/ttyUSB0、/dev/serial/by-id/... 或 COM3")
	baud := flags.Int("baud", 0, "波特率，0 表示被动识别")
	reselect := flags.Bool("reselect", false, "指定端口消失时允许重新选择")
	probe := flags.Duration("probe-time", defaultConsoleProbeTime, "自动识别时每种波特率的监听时间，范围 100ms 到 5s")
	if err := flags.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		return 2
	}
	if flags.NArg() != 0 || *probe < 100*time.Millisecond || *probe > 5*time.Second ||
		(*list && (*name != "" || *baud != 0 || *reselect)) {
		flags.Usage()
		return 2
	}
	if err := serialconsole.ValidateSettings(*name, *baud); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2
	}
	if err := serialConsole(consoleOptions{list: *list, port: *name, baud: *baud, probe: *probe, recoverStored: *reselect}, ask); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return 0
}

func serialConsole(opts consoleOptions, ask consolePrompt) error {
	name, baud := opts.port, opts.baud
	terminalInput := int(os.Stdin.Fd())
	if !opts.list && (!term.IsTerminal(terminalInput) || !term.IsTerminal(int(os.Stdout.Fd()))) {
		return errors.New("串口会话需要一个可交互的终端")
	}
	if opts.list || name == "" {
		ports, err := serialconsole.List()
		if opts.list {
			if err != nil {
				return err
			}
			if len(ports) == 0 {
				fmt.Fprintln(os.Stderr, "未发现串口")
			}
			for _, entry := range ports {
				fmt.Println(entry.Description("\t"))
			}
			return nil
		}
		if err == nil {
			name, err = serialconsole.Select(ports)
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			name, err = chooseConsolePort(ports, ask)
			if errors.Is(err, surveyterm.InterruptErr) || err == nil && name == "" {
				return nil
			}
		}
		if err != nil {
			return err
		}
	}
	initialBaud := baud
	if initialBaud == 0 {
		initialBaud = 9600
	}
	port, err := serialconsole.Open(name, initialBaud)
	for (opts.recoverStored || opts.port == "") && serialconsole.PortMissing(err) {
		fmt.Fprintf(os.Stderr, "Console 串口 %s 当前不可用，可为本次连接重新选择端口。\n", name)
		if err := clearPendingConsoleInput(terminalInput); err != nil {
			return err
		}
		ports, listErr := serialconsole.List()
		if listErr != nil {
			fmt.Fprintln(os.Stderr, listErr)
		}
		name, err = chooseConsolePort(ports, ask)
		if errors.Is(err, surveyterm.InterruptErr) || err == nil && name == "" {
			return nil
		}
		if err != nil {
			return err
		}
		port, err = serialconsole.Open(name, initialBaud)
	}
	if err != nil {
		return fmt.Errorf("打开 %s 失败: %w", name, err)
	}
	defer port.Close()
	var sample []byte
	if baud == 0 {
		baud, sample, err = probeConsoleBaud(port, name, terminalInput, opts.probe)
		if errors.Is(err, context.Canceled) {
			fmt.Fprintln(os.Stderr, "已取消 Console 波特率匹配。")
			return nil
		}
		var unmatched *serialconsole.BaudProbeError
		if errors.As(err, &unmatched) {
			if err := clearPendingConsoleInput(terminalInput); err != nil {
				return err
			}
			fmt.Fprintln(os.Stderr, unmatched)
			baud, err = enterConsoleBaud(ask)
			if errors.Is(err, surveyterm.InterruptErr) {
				return nil
			}
			if err == nil {
				err = serialconsole.SetBaud(port, baud)
			}
		}
		if err != nil {
			return err
		}
	}
	if err := port.SetReadTimeout(60 * time.Millisecond); err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	state, err := term.MakeRaw(terminalInput)
	if err != nil {
		return err
	}
	defer fmt.Fprintln(os.Stderr)
	defer term.Restore(terminalInput, state)
	input, err := cancelreader.NewReader(os.Stdin)
	if err != nil {
		return err
	}
	defer input.Close()
	if err := clearPendingConsoleInput(terminalInput); err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "已连接 %s · %d bps · 8N1 · Ctrl+] 退出\r\n", name, baud)
	if len(sample) > 0 {
		if _, err := serialconsole.NewDisplay(os.Stdout).Write(sample); err != nil {
			return err
		}
	}
	ctx, stopInput := context.WithCancel(ctx)
	keys := make(chan consoleInput, 1)
	done := make(chan struct{})
	go func() {
		defer close(done)
		readConsoleInput(ctx, input, keys)
	}()
	defer func() {
		stopInput()
		input.Cancel()
		select {
		case <-done:
		case <-time.After(100 * time.Millisecond):
		}
	}()
	return exchangeConsole(ctx, port, serialconsole.NewDisplay(os.Stdout), keys)
}

func probeConsoleBaud(port serial.Port, name string, fd int, dwell time.Duration) (int, []byte, error) {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	state, err := term.MakeRaw(fd)
	if err != nil {
		return 0, nil, err
	}
	defer term.Restore(fd, state)
	input, err := cancelreader.NewReader(os.Stdin)
	if err != nil {
		return 0, nil, err
	}
	defer input.Close()
	if err := clearPendingConsoleInput(fd); err != nil {
		return 0, nil, err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	keyboard := make(chan error, 1)
	go func() {
		var buf [128]byte
		for {
			n, err := input.Read(buf[:])
			if bytes.ContainsAny(buf[:n], "\x03\x1d") {
				keyboard <- context.Canceled
				cancel()
				return
			}
			if err != nil {
				if errors.Is(err, cancelreader.ErrCanceled) {
					keyboard <- nil
				} else {
					keyboard <- fmt.Errorf("读取探测取消键失败：%w", err)
					cancel()
				}
				return
			}
		}
	}()
	fmt.Fprintf(os.Stderr, "正在监听 %s 的串口输出以匹配波特率 · Ctrl+] 或 Ctrl+C 取消\r\n", name)
	baud, sample, probeErr := serialconsole.Probe(ctx, port, dwell)
	input.Cancel()
	select {
	case err := <-keyboard:
		if err != nil {
			probeErr = err
		}
	case <-time.After(150 * time.Millisecond):
		return 0, nil, errors.New("串口探测已停止，但终端输入未能恢复，请重新打开 Console")
	}
	if err := clearPendingConsoleInput(fd); err != nil {
		return 0, nil, err
	}
	return baud, sample, probeErr
}

func clearPendingConsoleInput(fd int) error {
	if err := discardConsoleInput(fd); err != nil {
		return fmt.Errorf("清理连接前的终端输入失败：%w", err)
	}
	return nil
}

func chooseConsolePort(ports []serialconsole.Candidate, ask consolePrompt) (string, error) {
	options := []string{"取消连接"}
	for _, port := range ports {
		options = append(options, port.Description(" · "))
	}
	options = append(options, "手动填写串口设备路径")
	var selected int
	if err := ask(&survey.Select{Message: "选择要连接的 Console 串口", Options: options, Default: options[0]}, &selected); err != nil || selected == 0 {
		return "", err
	}
	if selected == len(options)-1 {
		var path string
		if err := ask(&survey.Input{
			Message: "串口设备路径:",
			Help:    "例如 /dev/cu.usbserial-1410、/dev/ttyUSB0 或 COM3。",
		}, &path, survey.WithValidator(survey.Required), survey.WithValidator(func(input interface{}) error {
			return serialconsole.ValidateSettings(strings.TrimSpace(fmt.Sprint(input)), 0)
		})); err != nil {
			return "", err
		}
		return strings.TrimSpace(path), nil
	}
	return ports[selected-1].Name, nil
}

func enterConsoleBaud(ask consolePrompt) (int, error) {
	var input string
	err := ask(&survey.Input{
		Message: "输入设备波特率（Ctrl+C 取消）",
		Help:    "请填写设备手册指定的速率，例如 9600 或 115200。",
	}, &input, survey.WithValidator(func(input interface{}) error {
		value, err := strconv.Atoi(strings.TrimSpace(fmt.Sprint(input)))
		if err != nil || value == 0 {
			return errors.New("请输入明确的波特率")
		}
		return serialconsole.ValidateSettings("", value)
	}))
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(strings.TrimSpace(input))
}

type consoleInput struct {
	data []byte
	err  error
}

func readConsoleInput(ctx context.Context, input io.Reader, out chan<- consoleInput) {
	defer close(out)
	var buf [128]byte
	for {
		n, err := input.Read(buf[:])
		if n > 0 {
			chunk := buf[:n]
			exit := bytes.IndexByte(chunk, 0x1d) >= 0
			if exit {
				return // A local quit key discards its input chunk.
			}
			select {
			case out <- consoleInput{data: bytes.Clone(chunk)}:
			case <-ctx.Done():
				return
			}
		}
		if err != nil {
			if !errors.Is(err, io.EOF) {
				select {
				case out <- consoleInput{err: err}:
				case <-ctx.Done():
				}
			}
			return
		}
	}
}

func exchangeConsole(ctx context.Context, port io.ReadWriter, output io.Writer, keys <-chan consoleInput) error {
	var data [4096]byte
	for {
		if ctx.Err() != nil {
			return nil
		}
		select {
		case input, open := <-keys:
			if !open {
				return nil
			}
			if input.err != nil {
				return input.err
			}
			n, err := port.Write(input.data)
			if err != nil {
				return fmt.Errorf("串口写入中断，请检查连接后重新打开 Console：%w", err)
			}
			if n != len(input.data) {
				return io.ErrShortWrite
			}
		default:
		}
		n, err := port.Read(data[:])
		if n > 0 {
			if _, writeErr := output.Write(data[:n]); writeErr != nil {
				return writeErr
			}
		}
		if err != nil {
			return fmt.Errorf("串口读取中断，请检查连接后重新打开 Console：%w", err)
		}
	}
}

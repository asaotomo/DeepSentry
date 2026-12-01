// Package serialconsole provides a local, operator-driven serial terminal.
package serialconsole

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"
	"go.bug.st/serial"
)

var (
	macPort   = regexp.MustCompile(`^cu\..+$`)
	linuxPort = regexp.MustCompile(`^tty(?:USB|ACM|S|AMA|THS|HS|O|XRUSB|GS|AP|STM)\d+$`)
	winPort   = regexp.MustCompile(`^COM[1-9][0-9]*$`)
	macPTY    = regexp.MustCompile(`^/dev/ttys[0-9]+$`)
	linuxPTY  = regexp.MustCompile(`^/dev/pts/[0-9]+$`)
	baudRates = []int{9600, 115200, 38400, 19200, 57600, 4800, 230400}
)

type Candidate struct {
	Name         string
	Device       string
	Preferred    bool
	USBConfirmed bool
	Bluetooth    bool
}

func (p Candidate) Description(separator string) string {
	label := p.Name
	if p.Name != p.Device {
		label += separator + p.Device
	}
	switch {
	case p.USBConfirmed:
		label += separator + "USB（系统确认）"
	case p.Preferred:
		label += separator + "USB 候选"
	case p.Bluetooth:
		label += separator + "蓝牙串口，需手动指定"
	}
	return label
}

type discoveredPorts struct {
	nodes     []string
	usb       map[string]bool
	bluetooth map[string]bool
	links     map[string]string
}

// List identifies likely console adapters without opening any port.
func List() ([]Candidate, error) {
	ports, err := listPorts()
	if err != nil {
		return nil, err
	}
	return candidates(runtime.GOOS, ports), nil
}

func candidates(platform string, ports discoveredPorts) []Candidate {
	out := make([]Candidate, 0)
	seen := make(map[string]bool)
	for _, path := range ports.nodes {
		path = normalizePort(platform, path)
		name := strings.ToLower(filepath.Base(path))
		if path == "" || virtualPort(platform, path) || seen[path] || name == "cu.bluetooth-incoming-port" || name == "cu.debug-console" {
			continue
		}
		seen[path] = true
		bluetooth := ports.bluetooth[path]
		confirmed := ports.usb[path] && !bluetooth
		preferred := !bluetooth && (confirmed || strings.Contains(name, "usb") || strings.Contains(name, "slab_uart") ||
			strings.Contains(name, "wch") || strings.HasPrefix(name, "ttyacm"))
		selected := path
		if link := ports.links[path]; link != "" {
			selected = link
		}
		out = append(out, Candidate{Name: selected, Device: path, Preferred: preferred, USBConfirmed: confirmed, Bluetooth: bluetooth})
	}
	slices.SortFunc(out, func(a, b Candidate) int {
		if order := candidatePriority(b) - candidatePriority(a); order != 0 {
			return order
		}
		return strings.Compare(a.Name, b.Name)
	})
	return out
}

func candidatePriority(p Candidate) int {
	if p.Bluetooth {
		return -1
	}
	if p.USBConfirmed {
		return 2
	}
	if p.Preferred {
		return 1
	}
	return 0
}

func normalizePort(platform, name string) string {
	switch platform {
	case "windows":
		name = strings.ToUpper(name)
		if winPort.MatchString(name) {
			return name
		}
	case "darwin", "linux":
		if virtualPort(platform, name) {
			return name
		}
		if platform == "linux" && isLinuxStablePort(name) {
			return name
		}
		base, ok := strings.CutPrefix(name, "/dev/")
		if !ok || !validPortLeaf(base) {
			return ""
		}
		if (platform == "darwin" && macPort.MatchString(base)) || (platform == "linux" && linuxPort.MatchString(base)) {
			return name
		}
	}
	return ""
}

func virtualPort(platform, name string) bool {
	return platform == "darwin" && macPTY.MatchString(name) || platform == "linux" && linuxPTY.MatchString(name)
}

func ValidateSettings(name string, baud int) error {
	if name != "" && normalizePort(runtime.GOOS, name) == "" {
		return errors.New("请指定本机串口设备路径或 COM 端口")
	}
	if baud != 0 && (baud < 300 || baud > 4_000_000) {
		return errors.New("波特率须为 300–4000000，0 表示自动识别")
	}
	return nil
}

func validPortLeaf(name string) bool {
	return name != "" && name != "." && name != ".." && utf8.ValidString(name) &&
		!strings.ContainsAny(name, "/\\") && strings.IndexFunc(name, unicode.IsControl) < 0
}

func Select(ports []Candidate) (string, error) {
	if len(ports) == 0 {
		return "", errors.New("未发现串口，请检查转接线和驱动")
	}
	if ports[0].Bluetooth {
		return "", errors.New("仅发现蓝牙串口，请确认设备后用 --port 指定")
	}
	if len(ports) == 1 && !ports[0].Preferred && strings.HasPrefix(ports[0].Name, "/dev/cu.") {
		return "", errors.New("无法确认候选串口是 USB 转接器，请运行 console --list 后用 --port 指定")
	}
	if len(ports) == 1 || ports[0].Preferred && candidatePriority(ports[0]) > candidatePriority(ports[1]) {
		return ports[0].Name, nil
	}
	return "", errors.New("发现多个候选串口，请运行 console --list 后用 --port 指定")
}

func mode(baud int) *serial.Mode {
	return &serial.Mode{BaudRate: baud, DataBits: 8, Parity: serial.NoParity, StopBits: serial.OneStopBit,
		InitialStatusBits: &serial.ModemOutputBits{DTR: false, RTS: false}}
}

// Open limits sessions to local serial devices and validates an explicit rate.
func Open(name string, baud int) (serial.Port, error) {
	name = normalizePort(runtime.GOOS, name)
	if name == "" || baud == 0 || ValidateSettings(name, baud) != nil {
		return nil, errors.New("串口名称或波特率无效")
	}
	if runtime.GOOS == "linux" && isLinuxStablePort(name) {
		device, err := resolveLinuxAlias("/dev", name)
		if err != nil {
			return nil, err
		}
		name = device
	}
	if runtime.GOOS != "windows" {
		info, err := os.Lstat(name)
		if err != nil {
			return nil, err
		}
		if info.Mode()&os.ModeCharDevice == 0 {
			return nil, errors.New("路径须为本地串口字符设备")
		}
		if tty, err := os.Stdin.Stat(); err == nil && os.SameFile(info, tty) {
			return nil, errors.New("Console 端口不能是当前输入终端")
		}
	}
	settings := mode(baud)
	if virtualPort(runtime.GOOS, name) {
		// Pseudo-terminals provide a byte stream with no modem control bits.
		settings.InitialStatusBits = nil
	}
	return serial.Open(name, settings)
}

// PortMissing distinguishes a disappeared device from a busy or denied port.
func PortMissing(err error) bool {
	var portErr *serial.PortError
	return errors.Is(err, os.ErrNotExist) || (errors.As(err, &portErr) && portErr.Code() == serial.PortNotFound)
}

type listeningPort interface {
	io.Reader
	SetMode(*serial.Mode) error
	SetReadTimeout(time.Duration) error
	ResetInputBuffer() error
}

// BaudProbeError means a port is open, but passive listening could not pick
// one rate. Callers can offer manual setup without treating I/O errors as an
// invitation to continue.
type BaudProbeError struct {
	matched []int
	cause   error
}

func (e *BaudProbeError) Error() string {
	if len(e.matched) > 0 {
		return fmt.Sprintf("多个波特率收到可读数据 %v", e.matched)
	}
	if e.cause != nil {
		return fmt.Sprintf("未匹配波特率。首个串口配置错误为 %v", e.cause)
	}
	return "没有收到足以匹配波特率的输出"
}

func (e *BaudProbeError) Unwrap() error { return e.cause }

// SetBaud applies the session's line settings and discards bytes received
// with the previous rate.
func SetBaud(port listeningPort, baud int) error {
	if err := port.SetMode(mode(baud)); err != nil {
		return err
	}
	return port.ResetInputBuffer()
}

// Probe listens on a single port and returns the bytes that matched. Silence
// and ambiguous samples require the operator to select the rate. Probing
// never sends data or a break signal.
func Probe(ctx context.Context, port listeningPort, dwell time.Duration) (int, []byte, error) {
	var matched []int
	var matchedSample []byte
	var firstModeErr error
	var buf [512]byte
	for _, baud := range baudRates {
		if err := ctx.Err(); err != nil {
			return 0, nil, err
		}
		if err := port.SetMode(mode(baud)); err != nil {
			if firstModeErr == nil {
				firstModeErr = err
			}
			continue
		}
		if err := port.ResetInputBuffer(); err != nil {
			return 0, nil, err
		}
		var sample []byte
		deadline := time.Now().Add(dwell)
		for time.Until(deadline) > 0 && len(sample) < 4096 {
			if err := ctx.Err(); err != nil {
				return 0, nil, err
			}
			if err := port.SetReadTimeout(max(time.Millisecond, min(100*time.Millisecond, time.Until(deadline)))); err != nil {
				return 0, nil, err
			}
			n, err := port.Read(buf[:min(len(buf), 4096-len(sample))])
			if err != nil {
				return 0, nil, err
			}
			sample = append(sample, buf[:n]...)
		}
		if readable := consoleProbeSample(sample); len(readable) != 0 {
			matched = append(matched, baud)
			matchedSample = readable
		}
	}
	if err := ctx.Err(); err != nil {
		return 0, nil, err
	}
	if len(matched) != 1 {
		return 0, nil, &BaudProbeError{matched: matched, cause: firstModeErr}
	}
	if err := SetBaud(port, matched[0]); err != nil {
		return 0, nil, err
	}
	return matched[0], matchedSample, nil
}

func consoleProbeSample(data []byte) []byte {
	if len(data) < 4 {
		return nil
	}
	if utf8.Valid(data) && bytes.IndexByte(data, 0) < 0 && looksLikeConsoleText(ansi.Strip(string(data))) {
		return data
	}
	// Resynchronize at line boundaries after a broken frame. Strip escape
	// sequences before splitting so a multiline escape cannot supply evidence.
	marked := strings.ToValidUTF8(strings.ReplaceAll(string(data), "\x00", string(utf8.RuneError)), string(utf8.RuneError))
	text := ansi.Strip(marked)
	var sample []byte
	for len(text) > 0 {
		end := len(text)
		if at := strings.IndexAny(text, "\r\n"); at >= 0 {
			end = at + 1
			if text[at] == '\r' && end < len(text) && text[end] == '\n' {
				end++
			}
		}
		if looksLikeConsoleText(text[:end]) {
			sample = append(sample, text[:end]...)
		}
		text = text[end:]
	}
	return sample
}

func looksLikeConsoleText(text string) bool {
	if len(text) < 4 || strings.ContainsRune(text, utf8.RuneError) {
		return false
	}
	var visible, invalid, letters int
	for _, r := range text {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			letters++
			visible++
		case unicode.IsPrint(r):
			visible++
		case r != '\r' && r != '\n' && r != '\t' && r != '\b':
			invalid++
		}
	}
	if letters < 3 || invalid*20 > visible {
		return false
	}
	line := strings.TrimSpace(text)
	return strings.ContainsAny(text, "\r\n") && visible >= 8 ||
		strings.ContainsRune("#>:", rune(line[len(line)-1]))
}

// Display filters device-supplied escapes (including split OSC/CSI sequences)
// before writing to the local terminal. It preserves ordinary console text.
type Display struct {
	parser *ansi.Parser
	output io.Writer
	text   bytes.Buffer
	lastCR bool
}

func NewDisplay(output io.Writer) *Display {
	display := &Display{parser: ansi.NewParser(), output: output}
	display.parser.SetDataSize(256)
	display.parser.SetHandler(ansi.Handler{
		Print: func(r rune) {
			if unicode.IsPrint(r) {
				display.text.WriteRune(r)
				display.lastCR = false
			}
		},
		Execute: func(b byte) {
			if b == '\r' || b == '\n' || b == '\t' || b == '\b' {
				if b == '\n' && !display.lastCR {
					display.text.WriteByte('\r')
				}
				display.text.WriteByte(b)
				display.lastCR = b == '\r'
			}
		},
	})
	return display
}

func (d *Display) Write(data []byte) (int, error) {
	for _, b := range data {
		d.parser.Advance(b)
	}
	if _, err := d.text.WriteTo(d.output); err != nil {
		return 0, err
	}
	return len(data), nil
}

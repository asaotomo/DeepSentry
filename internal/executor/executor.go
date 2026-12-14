package executor

import (
	"ai-edr/internal/config"
	"ai-edr/internal/ui"
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/encoding/unicode"
	"golang.org/x/text/transform"
)

const truncationNoticeFmt = "\n\n...(输出已截断，仅保留前 %d 字节；大日志请使用 head/tail/wc 限制输出，或通过 read_file 查看 workspace 中的完整输出文件)..."

// outputCollector 收集命令输出，超出上限后丢弃后续内容但仍可继续读取以排空管道
type outputCollector struct {
	buf       strings.Builder
	truncated bool
	maxBytes  int
}

// streamingOutputWriter lets os/exec drain stdout and stderr before Wait
// returns, while preserving line-oriented callbacks. Cmd.WaitDelay bounds the
// case where a deliberately backgrounded child inherits the shell pipes.
type streamingOutputWriter struct {
	mu        sync.Mutex
	pending   []byte
	skipping  bool
	collector *outputCollector
	onLine    func(string)
}

func newStreamingOutputWriter(collector *outputCollector, onLine func(string)) *streamingOutputWriter {
	return &streamingOutputWriter{collector: collector, onLine: onLine}
}

func (w *streamingOutputWriter) Write(p []byte) (int, error) {
	n := len(p)
	w.consume(p, false)
	return n, nil
}

func (w *streamingOutputWriter) flush() {
	w.consume(nil, true)
}

func (w *streamingOutputWriter) consume(p []byte, flush bool) {
	w.mu.Lock()
	var emitted []string
	emit := func(clipped bool) {
		raw := w.pending
		w.pending = w.pending[:0]
		if clipped {
			// A partial UTF-8 sequence at the byte limit must not cause
			// Windows to interpret an entire UTF-8 line as GBK.
			raw = trimIncompleteUTF8(raw)
		}
		line := normalizeLocalOutputLine(raw)
		w.collector.appendLine(line)
		if clipped {
			w.collector.truncated = true
			line = safeUTF8BytePrefix(line, w.collector.maxBytes) + "…(单行输出已截断)\n"
		}
		if w.onLine != nil && line != "" {
			emitted = append(emitted, line)
		}
	}

	// Only search incoming bytes. A process writing a continuous line
	// cannot grow pending beyond the configured output budget. Keep draining
	// after the first overflow and resume callbacks on the next line.
	for len(p) > 0 && (w.onLine != nil || !w.collector.truncated) {
		end := bytes.IndexByte(p, '\n')
		part := p
		if end >= 0 {
			part = p[:end+1]
		}
		p = p[len(part):]
		if !w.skipping {
			n := min(len(part), w.collector.maxBytes-len(w.pending))
			w.pending = append(w.pending, part[:n]...)
			w.skipping = n < len(part)
			if w.skipping || end >= 0 {
				emit(w.skipping)
			}
		}
		if end >= 0 {
			w.skipping = false
		}
	}
	if flush && len(w.pending) > 0 {
		emit(false)
	}
	w.mu.Unlock()

	if w.onLine != nil {
		for _, line := range emitted {
			w.onLine(line)
		}
	}
}

func trimIncompleteUTF8(raw []byte) []byte {
	for i := len(raw) - 1; i >= 0 && i >= len(raw)-utf8.UTFMax; i-- {
		if utf8.RuneStart(raw[i]) {
			if !utf8.FullRune(raw[i:]) && utf8.Valid(raw[:i]) {
				return raw[:i]
			}
			break
		}
	}
	return raw
}

func normalizeLocalOutputLine(raw []byte) string {
	line := string(raw)
	if runtime.GOOS == "windows" {
		line = decodeWindowsOutput(raw)
	}
	line = strings.ReplaceAll(line, "Active code page: 65001\r\n", "")
	line = strings.ReplaceAll(line, "Active code page: 65001\n", "")
	return line
}

// Decode BOM-marked text before line splitting. UTF-16 newlines span two
// bytes and may straddle writes. Unmarked streams keep the per-line fallback.
func windowsOutputWriter(dst io.Writer) io.WriteCloser {
	return transform.NewWriter(dst, unicode.BOMOverride(transform.Nop))
}

// Modern Windows tools often emit UTF-8 even when legacy cmd tools use GBK.
func decodeWindowsOutput(raw []byte) string {
	if utf8.Valid(raw) {
		return string(raw)
	}
	if decoded, err := GbkToUtf8(raw); err == nil {
		return string(decoded)
	}
	return string(raw)
}

func newOutputCollector(maxBytes int) *outputCollector {
	if maxBytes <= 0 {
		maxBytes = 512 * 1024
	}
	return &outputCollector{maxBytes: maxBytes}
}

func (c *outputCollector) appendLine(line string) {
	if c.truncated {
		return
	}
	if c.buf.Len()+len(line) > c.maxBytes {
		c.truncated = true
		if remain := c.maxBytes - c.buf.Len(); remain > 0 {
			c.buf.WriteString(safeUTF8BytePrefix(line, remain))
		}
		return
	}
	c.buf.WriteString(line)
}

func (c *outputCollector) result() string {
	out := strings.TrimSpace(c.buf.String())
	if c.truncated {
		out += fmt.Sprintf(truncationNoticeFmt, c.maxBytes)
	}
	return out
}

func truncateOutput(s string, maxBytes int) string {
	if maxBytes <= 0 {
		maxBytes = 512 * 1024
	}
	if len(s) <= maxBytes {
		return s
	}
	return strings.TrimSpace(safeUTF8BytePrefix(s, maxBytes)) + fmt.Sprintf(truncationNoticeFmt, maxBytes)
}

func safeUTF8BytePrefix(s string, maxBytes int) string {
	if maxBytes <= 0 {
		return ""
	}
	if len(s) <= maxBytes {
		return s
	}
	// Scan once even when arbitrary binary output contains an invalid byte
	// near the start of a large buffer.
	end := 0
	for end < maxBytes {
		r, n := utf8.DecodeRuneInString(s[end:maxBytes])
		if r == utf8.RuneError && n == 1 {
			break
		}
		end += n
	}
	return s[:end]
}

func effectiveMaxOutputBytes() int {
	cfg := config.CurrentConfig()
	return cfg.EffectiveSSHMaxOutputBytes()
}

// Executor 接口定义了执行器的标准行为
type Executor interface {
	Run(cmd string) (string, error)
	ReadTargetFile(path string) ([]byte, error)
	ListTargetDir(path string) ([]string, error)
	IsRemote() bool
	Close()
}

type StreamingExecutor interface {
	RunWithStreaming(cmd string, onLine func(string)) (string, error)
}

type StoppableStreamingExecutor interface {
	RunWithStreamingAndStop(cmd string, onLine func(string), stop <-chan struct{}) (string, error)
}

type ModeReporter interface {
	Mode() string
}

func CurrentMode() string {
	ex := Active()
	if ex == nil {
		return "local"
	}
	if mode, ok := ex.(ModeReporter); ok {
		return mode.Mode()
	}
	if ex.IsRemote() {
		return "remote"
	}
	return "local"
}

// Current 全局变量，存储当前活动的执行器实例
var Current Executor
var modeOutputEnabled atomic.Bool

func init() {
	modeOutputEnabled.Store(true)
}

func SetModeOutputEnabled(enabled bool) {
	modeOutputEnabled.Store(enabled)
}

func emitModeSwitch(format string, args ...interface{}) {
	if modeOutputEnabled.Load() {
		fmt.Print(ui.TerminalText(fmt.Sprintf(format, args...)))
	}
}

// Reconnect 断线后重新初始化执行器
func Reconnect(cfg config.Config) error {
	next, err := NewConfigured(cfg, nil)
	if err != nil {
		return err
	}
	previous := SwapActive(next)
	if previous != nil {
		previous.Close()
	}
	return nil
}

func Init(cfg config.Config) error {
	return InitWithConsoleAuth(cfg, nil)
}

func InitWithConsoleAuth(cfg config.Config, auth ConsoleAuthPrompt) error {
	next, err := NewConfigured(cfg, auth)
	if err != nil {
		return err
	}
	SwapActive(next)
	emitModeSwitch("🔌 [模式切换] %s\n", ConnectionInfo(cfg, next))
	return nil
}

// ==========================================
// Local Executor (本地模式)
// ==========================================

type LocalExecutor struct{}

var errCommandStopped = fmt.Errorf("命令已按用户请求中断: %w", context.Canceled)

func (l *LocalExecutor) Run(cmdStr string) (string, error) {
	return l.RunWithStreaming(cmdStr, nil)
}

func (l *LocalExecutor) RunWithStreaming(cmdStr string, onLine func(string)) (string, error) {
	return l.RunWithStreamingAndStop(cmdStr, onLine, nil)
}

func (l *LocalExecutor) RunWithStreamingAndStop(cmdStr string, onLine func(string), stop <-chan struct{}) (string, error) {
	if isStopped(stop) {
		return "", errCommandStopped
	}
	// 1. 清洗 local_run 标记
	cmdStr = strings.TrimSpace(cmdStr)
	cmdStr = strings.TrimPrefix(cmdStr, "local_run ")
	if CommandUsesSudo(cmdStr) {
		cmdStr = ForceNonInteractiveSudo(cmdStr)
	}

	// 2. 拦截 download/upload
	if strings.HasPrefix(cmdStr, "download ") || strings.HasPrefix(cmdStr, "upload ") {
		_, src, dst, ok := parseTransferCommand(cmdStr)
		if !ok {
			return "", fmt.Errorf("用法错误: transfer <src> <dst>")
		}
		return copyLocalFileWithStop(src, dst, stop)
	}

	if guidance, blocked := blockRawSSHLikeCommand(cmdStr); blocked {
		return guidance, nil
	}

	outputStr, err := runLocalShellCommandWithStop(cmdStr, onLine, stop)

	if outputStr == "" && err == nil {
		outputStr = "(执行成功，无输出)"
	}

	return outputStr, err
}

func blockRawSSHLikeCommand(cmdStr string) (string, bool) {
	parts, err := splitShellFields(cmdStr)
	if err != nil || len(parts) == 0 {
		return "", false
	}
	name, args := unwrapSSHLikeCommand(parts)
	if name == "" || !sshLikeCommandConnects(name, args) {
		return "", false
	}
	return rawSSHLikeGuidance(name, cmdStr), true
}

func unwrapSSHLikeCommand(parts []string) (string, []string) {
	for len(parts) > 0 {
		name := filepath.Base(parts[0])
		switch name {
		case "ssh", "scp", "sftp":
			return name, parts[1:]
		case "sshpass":
			rest := skipSSHPassOptions(parts[1:])
			if len(rest) == 0 {
				return "", nil
			}
			parts = rest
		case "env":
			parts = skipEnvPrefix(parts[1:])
		case "timeout", "gtimeout":
			parts = skipTimeoutPrefix(parts[1:])
		case "command", "nohup":
			parts = parts[1:]
		case "sudo":
			parts = skipSudoPrefix(parts[1:])
		default:
			if strings.Contains(parts[0], "=") && !strings.HasPrefix(parts[0], "-") {
				parts = parts[1:]
				continue
			}
			return "", nil
		}
	}
	return "", nil
}

func skipSSHPassOptions(args []string) []string {
	for len(args) > 0 {
		a := args[0]
		switch {
		case a == "-p" || a == "-f" || a == "-d" || a == "-P":
			if len(args) < 2 {
				return nil
			}
			args = args[2:]
		case strings.HasPrefix(a, "-p") || strings.HasPrefix(a, "-f") || strings.HasPrefix(a, "-d") || strings.HasPrefix(a, "-P"):
			args = args[1:]
		case a == "-e" || a == "-v" || a == "-h" || a == "-V":
			args = args[1:]
		default:
			return args
		}
	}
	return args
}

func skipEnvPrefix(args []string) []string {
	for len(args) > 0 {
		a := args[0]
		if strings.Contains(a, "=") || strings.HasPrefix(a, "-") {
			args = args[1:]
			continue
		}
		return args
	}
	return args
}

func skipTimeoutPrefix(args []string) []string {
	for len(args) > 0 && strings.HasPrefix(args[0], "-") {
		if args[0] == "-s" || args[0] == "--signal" || args[0] == "-k" || args[0] == "--kill-after" {
			if len(args) < 2 {
				return nil
			}
			args = args[2:]
			continue
		}
		args = args[1:]
	}
	if len(args) == 0 {
		return nil
	}
	return args[1:]
}

func skipSudoPrefix(args []string) []string {
	for len(args) > 0 && strings.HasPrefix(args[0], "-") {
		if args[0] == "-u" || args[0] == "-g" || args[0] == "-h" || args[0] == "-p" {
			if len(args) < 2 {
				return nil
			}
			args = args[2:]
			continue
		}
		args = args[1:]
	}
	return args
}

func sshLikeCommandConnects(name string, args []string) bool {
	switch name {
	case "ssh":
		return sshArgsHaveDestination(args)
	case "scp":
		return scpArgsHaveRemotePath(args)
	case "sftp":
		return sftpArgsHaveDestination(args)
	default:
		return false
	}
}

func sshArgsHaveDestination(args []string) bool {
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			return i+1 < len(args)
		}
		if a == "-V" || a == "-h" || a == "-?" || a == "--help" || a == "-G" {
			return false
		}
		if strings.HasPrefix(a, "-") {
			if sshOptionTakesValue(a) && !sshOptionHasInlineValue(a) {
				i++
			}
			continue
		}
		return true
	}
	return false
}

func sftpArgsHaveDestination(args []string) bool {
	if hasAnyArg(args, "-V", "-h", "-?", "--help") {
		return false
	}
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			return i+1 < len(args)
		}
		if strings.HasPrefix(a, "-") {
			if sshOptionTakesValue(a) && !sshOptionHasInlineValue(a) {
				i++
			}
			continue
		}
		return true
	}
	return false
}

func scpArgsHaveRemotePath(args []string) bool {
	if hasAnyArg(args, "-V", "-h", "-?", "--help") {
		return false
	}
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			for _, rest := range args[i+1:] {
				if isSCPRemotePath(rest) {
					return true
				}
			}
			return false
		}
		if strings.HasPrefix(a, "-") {
			if sshOptionTakesValue(a) && !sshOptionHasInlineValue(a) {
				i++
			}
			continue
		}
		if isSCPRemotePath(a) {
			return true
		}
	}
	return false
}

func sshOptionTakesValue(opt string) bool {
	opt = strings.TrimLeft(opt, "-")
	if opt == "" {
		return false
	}
	switch opt[:1] {
	case "B", "b", "c", "D", "E", "e", "F", "I", "i", "J", "L", "l", "m", "O", "o", "P", "p", "Q", "R", "S", "W", "w":
		return true
	default:
		return false
	}
}

func sshOptionHasInlineValue(opt string) bool {
	if strings.HasPrefix(opt, "--") {
		return strings.Contains(opt, "=")
	}
	return len(opt) > 2
}

func hasAnyArg(args []string, wants ...string) bool {
	for _, a := range args {
		for _, want := range wants {
			if a == want {
				return true
			}
		}
	}
	return false
}

func isSCPRemotePath(s string) bool {
	if strings.Contains(s, "://") {
		return true
	}
	colon := strings.Index(s, ":")
	if colon <= 0 {
		return false
	}
	if len(s) >= 2 && s[1] == ':' && ((s[0] >= 'A' && s[0] <= 'Z') || (s[0] >= 'a' && s[0] <= 'z')) {
		return false
	}
	return strings.Contains(s[:colon], "@") || !strings.Contains(s[:colon], "/")
}

func rawSSHLikeGuidance(toolName, cmdStr string) string {
	var b strings.Builder
	b.WriteString(fmt.Sprintf("已拦截控制端裸 %s 命令，避免进入交互式密码提示导致 TUI 卡住。\n", toolName))
	b.WriteString("原因: `ssh/scp/sftp` 子进程不会读取 DeepSentry config.yaml 中的 targets 密码；OpenSSH 会直接向终端请求密码，而底部输入框不是该子进程 stdin。\n\n")
	if len(config.CurrentConfig().Targets) > 0 {
		b.WriteString("当前已配置 Fleet 目标，请改用会读取配置密码/私钥的内置工具:\n")
		b.WriteString(`{"action":"tool","tool_name":"fleet_exec","tool_args":{"selector":"target-01","command":"echo SSH_OK","concurrency":"1"}}` + "\n")
		b.WriteString(`{"action":"tool","tool_name":"fleet_file","tool_args":{"selector":"target-01","action":"download","remote_path":"/tmp/flag.txt","local_path":"~/.deepsentry/workspace/flag.txt"}}` + "\n\n")
		b.WriteString("可用目标:\n")
		for _, t := range config.CurrentConfig().Targets {
			b.WriteString(fmt.Sprintf("- %s protocol=%s host=%s user=%s tags=%s\n", TargetDisplayName(t), t.Protocol, t.Host, t.User, strings.Join(t.Tags, ",")))
		}
	} else {
		b.WriteString("请先把主机添加到 config.yaml targets，或使用 config_manage 添加目标，然后通过 fleet_exec/fleet_file 执行。\n")
		b.WriteString(`{"action":"tool","tool_name":"config_manage","tool_args":{"action":"add_target","protocol":"ssh","host":"<host:port>","user":"<user>","password":"<password>","tags":"prod"}}` + "\n")
	}
	b.WriteString("\n原始命令未执行:\n")
	b.WriteString(cmdStr)
	return b.String()
}

func expandLocalPath(path string) string {
	path = strings.TrimSpace(path)
	if path == "~" || strings.HasPrefix(path, "~/") || strings.HasPrefix(path, `~\`) {
		home, err := os.UserHomeDir()
		if err == nil && home != "" {
			if path == "~" {
				return home
			}
			return filepath.Join(home, path[2:])
		}
	}
	return path
}

func runLocalShellCommandWithStop(cmdStr string, onLine func(string), stop <-chan struct{}) (string, error) {
	ctx := context.Background()
	cancel := func() {}
	if stop != nil {
		var cancelContext context.CancelFunc
		ctx, cancelContext = context.WithCancel(ctx)
		cancel = cancelContext
		go func() {
			select {
			case <-stop:
				cancelContext()
			case <-ctx.Done():
			}
		}()
	}
	defer cancel()
	cmd := localShellCommand(ctx, cmdStr)
	configureCommandProcessGroup(cmd)
	if stop != nil {
		cmd.Cancel = func() error {
			killCommandProcessGroup(cmd)
			return nil
		}
	}

	collector := newOutputCollector(effectiveMaxOutputBytes())
	stream := newStreamingOutputWriter(collector, onLine)
	cmd.Stdout = stream
	var decoder io.WriteCloser
	if runtime.GOOS == "windows" {
		decoder = windowsOutputWriter(stream)
		cmd.Stdout = decoder
	}
	// Use one pipe so the two streams share a single ordered decoder.
	cmd.Stderr = cmd.Stdout
	// A background service may inherit stdout/stderr after the foreground shell
	// has exited. Give normal commands time to drain, then close inherited pipes
	// instead of blocking the Agent forever.
	cmd.WaitDelay = 250 * time.Millisecond
	// The watcher may not have been scheduled yet, so also check the stop
	// channel synchronously before starting any child.
	if isStopped(stop) || ctx.Err() != nil {
		return "", errCommandStopped
	}
	if err := cmd.Start(); err != nil {
		if errors.Is(err, context.Canceled) {
			return "", errCommandStopped
		}
		return "", err
	}
	err := cmd.Wait()
	if errors.Is(err, exec.ErrWaitDelay) {
		// The foreground shell exited successfully; only an inherited pipe from
		// a background child exceeded the bounded drain window.
		err = nil
	}
	if decoder != nil {
		if closeErr := decoder.Close(); err == nil {
			err = closeErr
		}
	}
	stream.flush()
	if ctx.Err() != nil {
		return strings.TrimSpace(collector.result()), errCommandStopped
	}
	return strings.TrimSpace(collector.result()), err
}

func parsePowerShellCommand(cmdStr string) (string, string) {
	shell, script, ok := splitPowerShellLauncher(cmdStr)
	if !ok {
		return "powershell", strings.TrimSpace(cmdStr)
	}
	script = stripPowerShellLauncherFlags(script)
	return shell, unwrapOneQuotePair(script)
}

func splitPowerShellLauncher(cmdStr string) (shell, script string, ok bool) {
	trimmed := strings.TrimSpace(cmdStr)
	lower := strings.ToLower(trimmed)
	for _, candidate := range []struct{ prefix, shell string }{
		{"powershell.exe", "powershell"}, {"powershell", "powershell"},
		{"pwsh.exe", "pwsh"}, {"pwsh", "pwsh"},
	} {
		if strings.HasPrefix(lower, candidate.prefix) &&
			(len(lower) == len(candidate.prefix) || lower[len(candidate.prefix)] == ' ' || lower[len(candidate.prefix)] == '\t') {
			return candidate.shell, strings.TrimSpace(trimmed[len(candidate.prefix):]), true
		}
	}
	return "", "", false
}

// stripPowerShellLauncherFlags drops flags the executor already supplies and
// returns only the script after -Command/-c. strings.Trim cannot be used for
// quotes: its cutset would delete a trailing quote that belongs to the script.
func stripPowerShellLauncherFlags(script string) string {
	for {
		script = strings.TrimSpace(script)
		end := strings.IndexAny(script, " \t\r\n")
		if end < 0 {
			end = len(script)
		}
		switch strings.ToLower(script[:end]) {
		case "-noprofile", "-noninteractive", "-nologo":
			script = script[end:]
		case "-command", "-c":
			return strings.TrimSpace(script[end:])
		case "-encodedcommand":
			if end == len(script) {
				return script
			}
			return "-EncodedCommand " + strings.TrimSpace(script[end:])
		default:
			return script
		}
	}
}

func unwrapOneQuotePair(script string) string {
	if len(script) >= 2 {
		if (script[0] == '"' && script[len(script)-1] == '"') || (script[0] == '\'' && script[len(script)-1] == '\'') {
			return script[1 : len(script)-1]
		}
	}
	return script
}

func parseTransferCommand(cmd string) (action, src, dst string, ok bool) {
	parts, err := splitShellFields(cmd)
	if err != nil || len(parts) != 3 {
		return "", "", "", false
	}
	if parts[0] != "upload" && parts[0] != "download" {
		return "", "", "", false
	}
	return parts[0], parts[1], parts[2], true
}

func splitShellFields(s string) ([]string, error) {
	var fields []string
	var b strings.Builder
	inSingle := false
	inDouble := false
	escaped := false
	have := false

	for i, r := range s {
		switch {
		case escaped:
			b.WriteRune(r)
			have = true
			escaped = false
		case r == '\\' && !inSingle:
			// Only escape separators and quotes. Preserve backslashes in
			// Windows drive paths and UNC paths on every host OS.
			if inDouble && i+1 < len(s) && s[i+1] == '"' && looksLikeWindowsPath(b.String()) {
				b.WriteRune(r)
			} else if i+1 < len(s) && (s[i+1] == ' ' || s[i+1] == '\t' || s[i+1] == '\n' || s[i+1] == '\r' || s[i+1] == '"' || s[i+1] == '\'') {
				escaped = true
			} else {
				b.WriteRune(r)
			}
			have = true
		case r == '\'' && !inDouble:
			inSingle = !inSingle
			have = true
		case r == '"' && !inSingle:
			inDouble = !inDouble
			have = true
		case (r == ' ' || r == '\t' || r == '\n' || r == '\r') && !inSingle && !inDouble:
			if have {
				fields = append(fields, b.String())
				b.Reset()
				have = false
			}
		default:
			b.WriteRune(r)
			have = true
		}
	}
	if escaped || inSingle || inDouble {
		return nil, fmt.Errorf("未闭合的引号或转义")
	}
	if have {
		fields = append(fields, b.String())
	}
	return fields, nil
}

// SplitCommandArguments parses a human-readable argument list without
// interpreting path backslashes or shell operators.
func SplitCommandArguments(s string) ([]string, error) {
	return splitShellFields(s)
}

func looksLikeWindowsPath(value string) bool {
	return len(value) >= 2 && ((value[0] >= 'A' && value[0] <= 'Z') || (value[0] >= 'a' && value[0] <= 'z')) && value[1] == ':' ||
		strings.HasPrefix(value, `\\`) || strings.HasPrefix(value, `.\`) ||
		strings.HasPrefix(value, `..\`) || strings.HasPrefix(value, `\`)
}

func (l *LocalExecutor) IsRemote() bool { return false }
func (l *LocalExecutor) Close()         {}
func (l *LocalExecutor) Mode() string   { return "local" }

func (l *LocalExecutor) ReadTargetFile(path string) ([]byte, error) {
	return ReadLocalFile(path)
}

func (l *LocalExecutor) ListTargetDir(path string) ([]string, error) {
	entries, err := os.ReadDir(path)
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names, nil
}

func copyLocalFile(src, dst string) (string, error) {
	return copyLocalFileWithStop(src, dst, nil)
}

func copyLocalFileWithStop(src, dst string, stop <-chan struct{}) (string, error) {
	src = expandLocalPath(src)
	dst = expandLocalPath(dst)

	sourceFile, err := os.Open(src)
	if err != nil {
		return "", fmt.Errorf("打开源文件失败: %v", err)
	}
	defer sourceFile.Close()

	sourceInfo, err := sourceFile.Stat()
	if err != nil {
		return "", err
	}
	if destInfo, e := os.Lstat(dst); e == nil {
		if !destInfo.Mode().IsRegular() {
			return "", fmt.Errorf("目标不是普通文件，未执行覆盖")
		}
		if os.SameFile(sourceInfo, destInfo) {
			return "", fmt.Errorf("源文件与目标文件相同，未执行复制")
		}
	} else if !os.IsNotExist(e) {
		return "", fmt.Errorf("检查目标文件失败: %w", e)
	}
	n, err := stageLocalCopy(sourceFile, dst, stop)
	if err != nil {
		return "", fmt.Errorf("复制失败: %w", err)
	}
	return fmt.Sprintf("%s文件传输成功 (Bytes: %d): %s -> %s", ui.Prefix("✅", "[OK]"), n, src, dst), nil
}

type stoppableCopyReader struct {
	reader io.Reader
	stop   <-chan struct{}
}

func (r stoppableCopyReader) Read(p []byte) (int, error) {
	if isStopped(r.stop) {
		return 0, errCommandStopped
	}
	return r.reader.Read(p)
}

// Publish only a complete copy. Keep the previous destination intact when
// the user stops a transfer, a read fails or the disk fills up.
func stageLocalCopy(src io.Reader, dst string, stop <-chan struct{}) (int64, error) {
	if isStopped(stop) {
		return 0, errCommandStopped
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return 0, fmt.Errorf("创建目录失败: %w", err)
	}
	temp, err := os.CreateTemp(filepath.Dir(dst), ".deepsentry-copy-*.tmp")
	if err != nil {
		return 0, fmt.Errorf("创建临时文件失败: %w", err)
	}
	defer os.Remove(temp.Name())
	n, err := io.Copy(temp, stoppableCopyReader{reader: src, stop: stop})
	if err == nil {
		err = temp.Sync()
	}
	if closeErr := temp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return n, err
	}
	if isStopped(stop) {
		return n, errCommandStopped
	}
	return n, replaceDownloadedFile(temp.Name(), dst)
}

// ==========================================
// SSH Executor (远程模式)
// ==========================================

type SSHExecutor struct {
	sftpMu           sync.Mutex
	sftpAttempted    bool
	sftpInitErr      error
	sftpSession      *ssh.Session
	connectionConfig *config.Config // private snapshot; never serialize credentials
	client           *ssh.Client
	session          *ssh.Session
	sftpClient       *sftp.Client
	stdin            io.WriteCloser
	stdout           *bufio.Reader
	commandTimeout   time.Duration
	mu               sync.Mutex
}

var knownHostsMu sync.Mutex

type sshHostKeyMismatchError struct {
	hostname            string
	knownHostsPath      string
	knownFingerprints   []string
	receivedFingerprint string
	receivedKey         ssh.PublicKey
	wantLines           map[int]struct{}
	knownHostsDigest    [sha256.Size]byte
	cause               error
}

func (e *sshHostKeyMismatchError) Error() string {
	known := strings.Join(e.knownFingerprints, ", ")
	if known == "" {
		known = "未知"
	}
	return fmt.Sprintf(
		"SSH 主机密钥已变化（%s）：已记录 %s，当前 %s；这不是算法降级问题，请先通过云控制台或主机管理员独立核对当前指纹",
		e.hostname,
		known,
		e.receivedFingerprint,
	)
}

func (e *sshHostKeyMismatchError) Unwrap() error { return e.cause }

// SSHHostKeyMismatchInfo contains public fingerprints only. It deliberately
// excludes credentials and the raw server key so callers can display it in a
// confirmation prompt without leaking authentication material.
type SSHHostKeyMismatchInfo struct {
	Hostname            string
	KnownHostsPath      string
	KnownFingerprints   []string
	ReceivedFingerprint string
}

// InspectSSHHostKeyMismatch returns details when an SSH failure was caused by
// a changed key for an already-pinned host.
func InspectSSHHostKeyMismatch(err error) (SSHHostKeyMismatchInfo, bool) {
	var mismatch *sshHostKeyMismatchError
	if !errors.As(err, &mismatch) || mismatch == nil {
		return SSHHostKeyMismatchInfo{}, false
	}
	return SSHHostKeyMismatchInfo{
		Hostname:            mismatch.hostname,
		KnownHostsPath:      mismatch.knownHostsPath,
		KnownFingerprints:   append([]string(nil), mismatch.knownFingerprints...),
		ReceivedFingerprint: mismatch.receivedFingerprint,
	}, true
}

// ReplaceSSHHostKeyFromMismatch replaces only the known_hosts lines that
// matched the failed host-key check. The mismatch object is bound to the file
// digest observed during the handshake, so an external edit causes a safe
// failure instead of overwriting newer trust data.
func ReplaceSSHHostKeyFromMismatch(err error) error {
	var mismatch *sshHostKeyMismatchError
	if !errors.As(err, &mismatch) || mismatch == nil || mismatch.receivedKey == nil {
		return fmt.Errorf("SSH 错误中没有可确认的主机密钥变更")
	}

	knownHostsMu.Lock()
	defer knownHostsMu.Unlock()

	raw, readErr := os.ReadFile(mismatch.knownHostsPath)
	if readErr != nil {
		return fmt.Errorf("读取 SSH known_hosts 失败: %w", readErr)
	}
	if sha256.Sum256(raw) != mismatch.knownHostsDigest {
		return fmt.Errorf("SSH known_hosts 已在核对期间发生变化，请重新连接并再次确认")
	}

	lines := strings.Split(string(raw), "\n")
	kept := make([]string, 0, len(lines)+1)
	removed := 0
	for index, line := range lines {
		if _, drop := mismatch.wantLines[index+1]; drop {
			if !knownHostsLineTargetsOnly(line, mismatch.hostname) {
				return fmt.Errorf("目标记录包含别名、哈希或通配符，无法只替换当前主机；请手动核对 %s 第 %d 行", mismatch.knownHostsPath, index+1)
			}
			removed++
			continue
		}
		kept = append(kept, line)
	}
	if removed == 0 {
		return fmt.Errorf("未定位到需要替换的 SSH known_hosts 记录")
	}

	content := strings.Join(kept, "\n")
	if content != "" && !strings.HasSuffix(content, "\n") {
		content += "\n"
	}
	content += knownhosts.Line([]string{knownhosts.Normalize(mismatch.hostname)}, mismatch.receivedKey) + "\n"

	dir := filepath.Dir(mismatch.knownHostsPath)
	tmp, createErr := os.CreateTemp(dir, ".known_hosts-*.tmp")
	if createErr != nil {
		return fmt.Errorf("创建 SSH known_hosts 临时文件失败: %w", createErr)
	}
	tmpPath := tmp.Name()
	committed := false
	defer func() {
		_ = tmp.Close()
		if !committed {
			_ = os.Remove(tmpPath)
		}
	}()
	if chmodErr := tmp.Chmod(0o600); chmodErr != nil {
		return fmt.Errorf("设置 SSH known_hosts 权限失败: %w", chmodErr)
	}
	if _, writeErr := tmp.WriteString(content); writeErr != nil {
		return fmt.Errorf("写入 SSH known_hosts 失败: %w", writeErr)
	}
	if syncErr := tmp.Sync(); syncErr != nil {
		return fmt.Errorf("同步 SSH known_hosts 失败: %w", syncErr)
	}
	if closeErr := tmp.Close(); closeErr != nil {
		return fmt.Errorf("关闭 SSH known_hosts 临时文件失败: %w", closeErr)
	}
	if replaceErr := replaceKnownHostsFile(tmpPath, mismatch.knownHostsPath); replaceErr != nil {
		return fmt.Errorf("替换 SSH known_hosts 失败: %w", replaceErr)
	}
	committed = true
	return nil
}

func knownHostsLineTargetsOnly(line, hostname string) bool {
	fields := strings.Fields(line)
	if len(fields) < 3 {
		return false
	}
	hostIndex := 0
	if strings.HasPrefix(fields[0], "@") {
		hostIndex = 1
	}
	return len(fields) > hostIndex && fields[hostIndex] == knownhosts.Normalize(hostname)
}

func replaceKnownHostsFile(src, dst string) error {
	if err := os.Rename(src, dst); err == nil {
		return nil
	} else if runtime.GOOS != "windows" {
		return err
	}
	if err := os.Remove(dst); err != nil && !os.IsNotExist(err) {
		return err
	}
	return os.Rename(src, dst)
}

type sshKnownHostAddr string

func (a sshKnownHostAddr) Network() string { return "tcp" }
func (a sshKnownHostAddr) String() string  { return string(a) }

// preferPinnedSSHHostKeyAlgorithms keeps all configured algorithms available,
// but asks the server for a key type that is already pinned first. This avoids
// a false key-mismatch when a server still presents the trusted key while also
// advertising a newly added ED25519/RSA/ECDSA key.
func preferPinnedSSHHostKeyAlgorithms(cfg config.Config, algorithms []string) []string {
	policy := strings.ToLower(strings.TrimSpace(cfg.SSHHostKeyPolicy))
	if policy == "insecure" || strings.TrimSpace(cfg.SSHHost) == "" || len(algorithms) < 2 {
		return algorithms
	}
	path, err := resolveKnownHostsPath(cfg.SSHKnownHostsPath)
	if err != nil {
		return algorithms
	}
	check, err := knownhosts.New(path)
	if err != nil {
		return algorithms
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return algorithms
	}

	address := normalizeSSHHost(cfg.SSHHost)
	pinnedTypes := map[string]bool{}
	scanner := bufio.NewScanner(bytes.NewReader(raw))
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) < 3 || strings.HasPrefix(fields[0], "#") {
			continue
		}
		keyIndex := 1
		if strings.HasPrefix(fields[0], "@") {
			keyIndex = 2
		}
		if len(fields) <= keyIndex+1 {
			continue
		}
		key, _, _, _, parseErr := ssh.ParseAuthorizedKey([]byte(strings.Join(fields[keyIndex:], " ")))
		if parseErr != nil {
			continue
		}
		if check(address, sshKnownHostAddr(address), key) == nil {
			pinnedTypes[key.Type()] = true
		}
	}
	if len(pinnedTypes) == 0 {
		return algorithms
	}

	isPinned := func(algorithm string) bool {
		if pinnedTypes[algorithm] {
			return true
		}
		if pinnedTypes[ssh.KeyAlgoRSA] {
			return algorithm == ssh.KeyAlgoRSASHA512 || algorithm == ssh.KeyAlgoRSASHA256 || algorithm == ssh.KeyAlgoRSA
		}
		return false
	}
	ordered := make([]string, 0, len(algorithms))
	for _, algorithm := range algorithms {
		if isPinned(algorithm) {
			ordered = append(ordered, algorithm)
		}
	}
	for _, algorithm := range algorithms {
		if !isPinned(algorithm) {
			ordered = append(ordered, algorithm)
		}
	}
	return ordered
}

func normalizeSSHHost(host string) string {
	host = strings.TrimSpace(host)
	if host == "" {
		return host
	}
	if strings.Contains(host, ":") {
		return host
	}
	return host + ":22"
}

func resolveKnownHostsPath(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		raw = "~/.deepsentry/known_hosts"
	}
	if raw == "~" || strings.HasPrefix(raw, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("无法定位用户主目录: %w", err)
		}
		if raw == "~" {
			raw = home
		} else {
			raw = filepath.Join(home, strings.TrimPrefix(raw, "~/"))
		}
	}
	return filepath.Clean(raw), nil
}

func ensureKnownHostsFile(path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if err := f.Chmod(0o600); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

func sshHostKeyCallback(cfg config.Config) (ssh.HostKeyCallback, error) {
	policy := strings.ToLower(strings.TrimSpace(cfg.SSHHostKeyPolicy))
	if policy == "" {
		policy = "accept-new"
	}
	if policy == "insecure" {
		// #nosec G106 -- explicit operator-selected compatibility mode. The
		// secure default is accept-new and public docs reject insecure in prod.
		return ssh.InsecureIgnoreHostKey(), nil
	}
	if policy != "strict" && policy != "accept-new" {
		return nil, fmt.Errorf("ssh_host_key_policy 不支持 %q，请使用 strict|accept-new|insecure", policy)
	}

	path, err := resolveKnownHostsPath(cfg.SSHKnownHostsPath)
	if err != nil {
		return nil, err
	}
	if policy == "accept-new" {
		if err := ensureKnownHostsFile(path); err != nil {
			return nil, fmt.Errorf("创建 SSH known_hosts 失败: %w", err)
		}
	} else if _, err := os.Stat(path); err != nil {
		return nil, fmt.Errorf("SSH strict 模式需要已存在的 known_hosts %s: %w", path, err)
	}

	return func(hostname string, remote net.Addr, key ssh.PublicKey) error {
		knownHostsMu.Lock()
		defer knownHostsMu.Unlock()

		check, err := knownhosts.New(path)
		if err != nil {
			return fmt.Errorf("读取 SSH known_hosts 失败: %w", err)
		}
		if err = check(hostname, remote, key); err == nil {
			return nil
		}
		var keyErr *knownhosts.KeyError
		if errors.As(err, &keyErr) && len(keyErr.Want) > 0 {
			raw, readErr := os.ReadFile(path)
			if readErr != nil {
				return fmt.Errorf("读取 SSH known_hosts 失败: %w", readErr)
			}
			fingerprints := make([]string, 0, len(keyErr.Want))
			seenFingerprints := map[string]bool{}
			wantLines := make(map[int]struct{}, len(keyErr.Want))
			for _, wanted := range keyErr.Want {
				if wanted.Key != nil {
					fingerprint := ssh.FingerprintSHA256(wanted.Key)
					if !seenFingerprints[fingerprint] {
						seenFingerprints[fingerprint] = true
						fingerprints = append(fingerprints, fingerprint)
					}
				}
				if wanted.Line > 0 {
					wantLines[wanted.Line] = struct{}{}
				}
			}
			return &sshHostKeyMismatchError{
				hostname:            hostname,
				knownHostsPath:      path,
				knownFingerprints:   fingerprints,
				receivedFingerprint: ssh.FingerprintSHA256(key),
				receivedKey:         key,
				wantLines:           wantLines,
				knownHostsDigest:    sha256.Sum256(raw),
				cause:               err,
			}
		}
		if policy != "accept-new" || !errors.As(err, &keyErr) {
			return fmt.Errorf("SSH 主机密钥校验失败（%s）: %w", hostname, err)
		}

		line := knownhosts.Line([]string{knownhosts.Normalize(hostname)}, key) + "\n"
		f, openErr := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600)
		if openErr != nil {
			return fmt.Errorf("写入 SSH known_hosts 失败: %w", openErr)
		}
		_, writeErr := f.WriteString(line)
		if syncErr := f.Sync(); writeErr == nil {
			writeErr = syncErr
		}
		if closeErr := f.Close(); writeErr == nil {
			writeErr = closeErr
		}
		if writeErr != nil {
			return fmt.Errorf("写入 SSH known_hosts 失败: %w", writeErr)
		}
		return nil
	}, nil
}

func newSSHExecutor(cfg config.Config) (Executor, error) {
	client, err := dialSSHClient(cfg)
	if err != nil {
		return nil, err
	}
	deviceType := normalizeDeviceType(cfg.SSHDeviceType)
	if deviceType != "auto" && deviceType != "linux" {
		network, networkErr := newSSHNetworkExecutor(client, cfg)
		if networkErr != nil {
			_ = client.Close()
			return nil, networkErr
		}
		return network, nil
	}

	// A working shell is checked first: missing SFTP is not a network-device signal.
	linux, linuxErr := newLinuxSSHExecutor(client, nil, cfg)
	if linuxErr == nil {
		return linux, nil
	}
	if deviceType == "auto" {
		if network, err := newSSHNetworkExecutor(client, cfg); err == nil {
			return network, nil
		}
		if files, err := openSFTPChannel(client, sshConnectTimeout(cfg)); err == nil {
			return &SFTPExecutor{ssh: client, files: files, timeout: secondsOrDefault(cfg.SSHCommandTimeoutSec, 90)}, nil
		}
	}
	_ = client.Close()
	return nil, fmt.Errorf("SSH 认证成功，但远程 Shell 不可用: %w；只提供文件服务的账号可配置 target_protocol=sftp", linuxErr)
}

func dialSSHClient(cfg config.Config) (*ssh.Client, error) {
	return dialSSHClientContext(context.Background(), cfg)
}

func dialSSHClientContext(ctx context.Context, cfg config.Config) (*ssh.Client, error) {
	hostKeyCallback, err := sshHostKeyCallback(cfg)
	if err != nil {
		return nil, err
	}
	sshConfig, err := buildSSHClientConfig(cfg, hostKeyCallback)
	if err != nil {
		return nil, err
	}

	addr := normalizeSSHHost(cfg.SSHHost)
	ctx, cancel := context.WithTimeout(ctx, sshConfig.Timeout)
	defer cancel()
	rawConn, err := config.ControllerDialContextForProxy(ctx, "tcp", addr, cfg.ControllerProxy)
	if err != nil {
		return nil, fmt.Errorf("SSH连接失败: %v", err)
	}
	deadline, _ := ctx.Deadline()
	_ = rawConn.SetDeadline(deadline)
	stopClose := context.AfterFunc(ctx, func() { _ = rawConn.Close() })
	defer stopClose()
	clientConn, channels, requests, err := ssh.NewClientConn(rawConn, addr, sshConfig)
	if err != nil {
		_ = rawConn.Close()
		return nil, formatSSHHandshakeErrorForConfig(addr, err, cfg)
	}
	_ = rawConn.SetDeadline(time.Time{})
	client := ssh.NewClient(clientConn, channels, requests)
	return client, nil
}

func newLinuxSSHExecutor(client *ssh.Client, sftpClient *sftp.Client, cfg config.Config) (*SSHExecutor, error) {
	session, stdin, stdout, err := startSSHCommandShell(client, "/bin/bash")
	if err != nil {
		session, stdin, stdout, err = startSSHCommandShell(client, "/bin/sh")
		if err != nil {
			return nil, fmt.Errorf("无法启动远程 Shell: %v", err)
		}
	}

	exe := &SSHExecutor{
		connectionConfig: &cfg,
		client:           client,
		session:          session,
		sftpClient:       sftpClient,
		stdin:            stdin,
		stdout:           bufio.NewReader(stdout),
		commandTimeout:   5 * time.Second,
	}

	if _, err := exe.run("export TERM=xterm; export LANG=en_US.UTF-8", false, nil, nil); err != nil {
		_ = session.Close()
		return nil, fmt.Errorf("远程 Linux Shell 探测失败: %w", err)
	}
	exe.commandTimeout = secondsOrDefault(cfg.SSHCommandTimeoutSec, 90)

	return exe, nil
}

func startSSHCommandShell(client *ssh.Client, command string) (*ssh.Session, io.WriteCloser, io.Reader, error) {
	session, err := client.NewSession()
	if err != nil {
		return nil, nil, nil, fmt.Errorf("创建 Session 失败: %w", err)
	}
	stdin, err := session.StdinPipe()
	if err != nil {
		_ = session.Close()
		return nil, nil, nil, err
	}
	stdout, err := session.StdoutPipe()
	if err != nil {
		_ = session.Close()
		return nil, nil, nil, err
	}
	session.Stderr = session.Stdout
	if err := session.Start(command); err != nil {
		_ = session.Close()
		return nil, nil, nil, err
	}
	return session, stdin, stdout, nil
}

func (s *SSHExecutor) Run(cmdStr string) (string, error) {
	return s.run(cmdStr, true, nil, nil)
}

func (s *SSHExecutor) RunWithStreaming(cmdStr string, onLine func(string)) (string, error) {
	return s.run(cmdStr, true, onLine, nil)
}

func (s *SSHExecutor) RunWithStreamingAndStop(cmdStr string, onLine func(string), stop <-chan struct{}) (string, error) {
	return s.run(cmdStr, true, onLine, stop)
}

func (s *SSHExecutor) run(cmdStr string, retryOnWriteFailure bool, onLine func(string), stop <-chan struct{}) (string, error) {
	if isStopped(stop) {
		return "", errCommandStopped
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if isStopped(stop) {
		return "", errCommandStopped
	}

	cmdStr = normalizeRemoteCommand(cmdStr)
	if CommandUsesSudo(cmdStr) {
		cmdStr = ForceNonInteractiveSudo(cmdStr)
	}

	if strings.HasPrefix(cmdStr, "local_run ") {
		realCmd := strings.TrimPrefix(cmdStr, "local_run ")
		outputStr, err := runLocalShellCommandWithStop(realCmd, onLine, stop)

		if err != nil {
			return fmt.Sprintf("%s[Local Exec Error]: %v\nOutput:\n%s", ui.Prefix("💻", "[CMD]"), err, outputStr), nil
		}
		return fmt.Sprintf("%s[Local Exec Success]:\n%s", ui.Prefix("💻", "[CMD]"), outputStr), nil
	}

	if strings.HasPrefix(cmdStr, "upload ") {
		_, localPath, remotePath, ok := parseTransferCommand(cmdStr)
		if !ok {
			return "", fmt.Errorf("用法: upload <本地文件> <远程路径>")
		}
		return s.uploadFile(localPath, remotePath)
	}

	if strings.HasPrefix(cmdStr, "download ") {
		_, remotePath, localPath, ok := parseTransferCommand(cmdStr)
		if !ok {
			return "", fmt.Errorf("用法: download <远程文件> <本地路径>")
		}
		return s.downloadFile(remotePath, localPath)
	}

	endMarker := fmt.Sprintf("__END_%d__", time.Now().UnixNano())
	fullCmd := fmt.Sprintf("%s; echo \"\"; echo \"%s:$?\"\n", cmdStr, endMarker)

	if _, err := s.stdin.Write([]byte(fullCmd)); err != nil {
		if retryOnWriteFailure && isSSHConnectionError(err) {
			if reconnectErr := reconnectSSHExecutor(s); reconnectErr != nil {
				return "", fmt.Errorf("写入命令失败: %v；自动重连失败: %v", err, reconnectErr)
			}
			if next, ok := Active().(*SSHExecutor); ok && next != s {
				return next.run(cmdStr, false, onLine, stop)
			}
			return "", fmt.Errorf("写入命令失败: %v；已尝试自动重连但未获得新的 SSH 执行器", err)
		}
		return "", fmt.Errorf("写入命令失败: %v", err)
	}

	timeout := s.commandTimeout
	if timeout <= 0 {
		timeout = time.Duration(config.GlobalConfig.EffectiveSSHTimeout()) * time.Second
	}
	type readResult struct {
		out string
		err error
	}
	ch := make(chan readResult, 1)
	maxBytes := effectiveMaxOutputBytes()
	go func() {
		collector := newOutputCollector(maxBytes)
		for {
			line, err := s.stdout.ReadString('\n')
			if err != nil {
				ch <- readResult{collector.result(), fmt.Errorf("读取中断: %v", err)}
				return
			}
			if strings.Contains(line, endMarker) {
				ch <- readResult{collector.result(), nil}
				return
			}
			collector.appendLine(line)
			if onLine != nil {
				onLine(line)
			}
		}
	}()

	select {
	case res := <-ch:
		if res.err != nil && strings.Contains(res.err.Error(), "读取中断") {
			_ = reconnectSSHExecutor(s)
		}
		return res.out, res.err
	case <-time.After(timeout):
		if !retryOnWriteFailure {
			return "", fmt.Errorf("SSH Shell 探测超时 (%v)", timeout)
		}
		reconnectErr := reconnectSSHExecutor(s)
		if reconnectErr != nil {
			return "", fmt.Errorf("SSH 命令超时 (%v)，且重连失败: %v", timeout, reconnectErr)
		}
		return "", fmt.Errorf("SSH 命令超时 (%v)，已重建远程 shell，后续命令可继续执行", timeout)
	case <-stop:
		reconnectErr := reconnectSSHExecutor(s)
		if reconnectErr != nil {
			return "", fmt.Errorf("SSH 命令已按用户请求中断，但远程 shell 重连失败: %v", reconnectErr)
		}
		return "", fmt.Errorf("SSH 命令已按用户请求中断，远程 shell 已重建")
	}
}

func normalizeRemoteCommand(cmd string) string {
	// Commands have already crossed the JSON boundary. Decoding again would
	// turn literal regexes and path components such as \u0041 into "A".
	return strings.TrimSpace(cmd)
}

func isSSHConnectionError(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	for _, needle := range []string{"eof", "closed", "broken pipe", "connection reset", "use of closed network connection"} {
		if strings.Contains(msg, needle) {
			return true
		}
	}
	return false
}

func reconnectSSHExecutor(s *SSHExecutor) error {
	cfg, err := sshReconnectConfig(s)
	if err != nil {
		return err
	}
	next, err := NewConfigured(cfg, nil)
	if err != nil {
		return err
	}
	currentMu.Lock()
	if Current != s {
		currentMu.Unlock()
		next.Close()
		return fmt.Errorf("连接已经切换，旧 SSH 会话不再自动重连或重放命令")
	}
	Current = next
	currentMu.Unlock()
	if s != nil {
		s.Close()
	}
	return nil
}

func sshReconnectConfig(s *SSHExecutor) (config.Config, error) {
	if s == nil || s.connectionConfig == nil {
		return config.Config{}, fmt.Errorf("SSH 缺少原连接配置快照；请明确重新建立连接")
	}
	cfg := *s.connectionConfig
	// Proxy changes apply to future connections, but saving a new target must
	// never redirect a retry of a command intended for the old target.
	cfg.ControllerProxy = config.CurrentConfig().ControllerProxy
	cfg.TargetProtocol = "ssh"
	return cfg, nil
}

func (s *SSHExecutor) uploadFile(localPath, remotePath string) (string, error) {
	if err := s.ensureSFTP(); err != nil {
		return "", err
	}
	return s.sftpAdapter().transfer("upload", localPath, remotePath)
}
func (s *SSHExecutor) downloadFile(remotePath, localPath string) (string, error) {
	if err := s.ensureSFTP(); err != nil {
		return "", err
	}
	return s.sftpAdapter().transfer("download", remotePath, localPath)
}

func (s *SSHExecutor) IsRemote() bool { return true }
func (s *SSHExecutor) Mode() string   { return "ssh" }

func (s *SSHExecutor) ReadTargetFile(path string) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	_ = s.ensureSFTP()
	if s.sftpClient != nil {
		return s.sftpAdapter().ReadTargetFile(path)
	}
	// 极简系统 fallback: busybox cat
	out, err := s.runLocked(fmt.Sprintf("cat %s 2>/dev/null", shellQuotePath(path)))
	if err != nil {
		return nil, fmt.Errorf("读取 %s 失败: %v", path, err)
	}
	return []byte(out), nil
}

func (s *SSHExecutor) ListTargetDir(path string) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	_ = s.ensureSFTP()
	if s.sftpClient != nil {
		entries, err := s.sftpClient.ReadDir(path)
		if err == nil {
			names := make([]string, 0, len(entries))
			for _, e := range entries {
				names = append(names, e.Name())
			}
			return names, nil
		}
	}
	out, err := s.runLocked(fmt.Sprintf("ls -1 %s 2>/dev/null", shellQuotePath(path)))
	if err != nil {
		return nil, err
	}
	var names []string
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line != "" {
			names = append(names, line)
		}
	}
	return names, nil
}

// runLocked 不加锁执行（调用方需已持有 mu）
func (s *SSHExecutor) runLocked(cmdStr string) (string, error) {
	endMarker := fmt.Sprintf("__END_%d__", time.Now().UnixNano())
	fullCmd := fmt.Sprintf("%s; echo \"\"; echo \"%s:$?\"\n", cmdStr, endMarker)
	if _, err := s.stdin.Write([]byte(fullCmd)); err != nil {
		return "", err
	}
	collector := newOutputCollector(effectiveMaxOutputBytes())
	for {
		line, err := s.stdout.ReadString('\n')
		if err != nil {
			return collector.result(), err
		}
		if strings.Contains(line, endMarker) {
			break
		}
		collector.appendLine(line)
	}
	return collector.result(), nil
}

func shellQuotePath(path string) string {
	return "'" + strings.ReplaceAll(path, "'", "'\\''") + "'"
}

func (s *SSHExecutor) Close() {
	if s.client != nil {
		_ = s.client.Close()
	}
	s.sftpMu.Lock()
	defer s.sftpMu.Unlock()
	if s.sftpSession != nil {
		_ = s.sftpSession.Close()
	}
	if s.sftpClient != nil {
		s.sftpClient.Close()
	}
	if s.session != nil {
		s.session.Close()
	}
	if s.client != nil {
		s.client.Close()
	}
}

// GbkToUtf8 核心转码函数：将 GBK 转换为 UTF-8
func GbkToUtf8(s []byte) ([]byte, error) {
	reader := transform.NewReader(bytes.NewReader(s), simplifiedchinese.GBK.NewDecoder())
	d, e := io.ReadAll(reader)
	if e != nil {
		return s, e
	}
	return d, nil
}

package executor

import (
	"fmt"
	"net"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"ai-edr/internal/config"
)

type FleetResult struct {
	Target   config.TargetConfig
	Success  bool
	Output   string
	Error    string
	Duration time.Duration
}

type FleetProgress struct {
	Target config.TargetConfig
	Status string
	Output string
	Error  string
}

func MatchTargets(targets []config.TargetConfig, selector string) []config.TargetConfig {
	selector = strings.TrimSpace(selector)
	if selector == "" || strings.EqualFold(selector, "all") {
		return targets
	}
	var out []config.TargetConfig
	for _, t := range targets {
		// Commas narrow a target set; explicit | joins alternative sets.
		// A union for "prod,ssh" can accidentally run a command on every SSH host.
		for _, alternative := range strings.Split(selector, "|") {
			matched := true
			for _, part := range strings.Split(alternative, ",") {
				part = strings.TrimSpace(part)
				if part == "" || !targetMatches(t, part) {
					matched = false
					break
				}
			}
			if matched {
				out = append(out, t)
				break
			}
		}
	}
	return out
}

func targetMatches(t config.TargetConfig, selector string) bool {
	field, value, qualified := strings.Cut(selector, ":")
	if qualified && (field == "name" || field == "host" || field == "protocol" || field == "tag") {
		selector = value
	} else {
		field = ""
	}
	host, _, err := net.SplitHostPort(t.Host)
	if err != nil {
		host = t.Host
	}
	if (field == "" || field == "name") && strings.EqualFold(selector, t.Name) {
		return true
	}
	if (field == "" || field == "host") && (strings.EqualFold(selector, t.Host) || strings.EqualFold(selector, host)) {
		return true
	}
	if (field == "" || field == "protocol") && strings.EqualFold(selector, t.Protocol) {
		return true
	}
	if field == "" || field == "tag" {
		for _, tag := range t.Tags {
			if strings.EqualFold(selector, tag) {
				return true
			}
		}
	}
	return false
}

func RunFleet(targets []config.TargetConfig, selector, command string, concurrency int) []FleetResult {
	return RunFleetWithProgress(targets, selector, command, concurrency, nil)
}

func RunFleetWithProgress(targets []config.TargetConfig, selector, command string, concurrency int, onProgress func(FleetProgress)) []FleetResult {
	return RunFleetWithProgressAndStop(targets, selector, command, concurrency, onProgress, nil)
}

// RunFleetWithProgressAndStop propagates an interactive stop request both to
// queued targets and to executors that are already running.
func RunFleetWithProgressAndStop(targets []config.TargetConfig, selector, command string, concurrency int, onProgress func(FleetProgress), stop <-chan struct{}) []FleetResult {
	selected := MatchTargets(targets, selector)
	if concurrency <= 0 {
		concurrency = 5
	}
	if concurrency > 20 {
		concurrency = 20
	}
	results := make([]FleetResult, len(selected))
	var wg sync.WaitGroup
	sem := make(chan struct{}, concurrency)
	recordCanceled := func(index int, target config.TargetConfig) {
		res := FleetResult{Target: target, Error: "已按用户请求取消"}
		if onProgress != nil {
			onProgress(FleetProgress{Target: target, Status: "canceled", Error: res.Error})
		}
		results[index] = res
	}
	for index, target := range selected {
		index := index
		target := target
		wg.Add(1)
		go func() {
			defer wg.Done()
			if isStopped(stop) {
				recordCanceled(index, target)
				return
			}
			select {
			case sem <- struct{}{}:
			case <-stop:
				recordCanceled(index, target)
				return
			}
			defer func() { <-sem }()
			if isStopped(stop) {
				recordCanceled(index, target)
				return
			}
			start := time.Now()
			if onProgress != nil {
				onProgress(FleetProgress{Target: target, Status: "running"})
			}
			var out string
			var err error
			if strings.EqualFold(target.Protocol, "ftp") || strings.EqualFold(target.Protocol, "sftp") {
				err = fmt.Errorf("FTP 目标不支持 shell 命令，请使用 fleet_file")
			} else {
				out, err = RunOnTargetWithStop(target, command, stop)
			}
			res := FleetResult{Target: target, Success: err == nil, Output: out, Duration: time.Since(start)}
			if err != nil {
				res.Error = err.Error()
			}
			if onProgress != nil {
				status := "ok"
				if err != nil {
					status = "error"
					if isStopped(stop) {
						status = "canceled"
					}
				}
				onProgress(FleetProgress{Target: target, Status: status, Output: out, Error: res.Error})
			}
			results[index] = res
		}()
	}
	wg.Wait()
	return results
}

func RunOnTarget(target config.TargetConfig, command string) (string, error) {
	return RunOnTargetWithStop(target, command, nil)
}

func RunOnTargetWithStop(target config.TargetConfig, command string, stop <-chan struct{}) (string, error) {
	if isStopped(stop) {
		return "", errCommandStopped
	}
	exe, err := NewEphemeralExecutor(target)
	if err != nil {
		return "", err
	}
	defer exe.Close()
	if isStopped(stop) {
		return "", errCommandStopped
	}
	if stoppable, ok := exe.(StoppableStreamingExecutor); ok {
		return stoppable.RunWithStreamingAndStop(command, nil, stop)
	}
	if stop != nil {
		type runResult struct {
			out string
			err error
		}
		done := make(chan runResult, 1)
		go func() {
			out, runErr := exe.Run(command)
			done <- runResult{out: out, err: runErr}
		}()
		select {
		case result := <-done:
			return result.out, result.err
		case <-stop:
			exe.Close()
			result := <-done
			if result.err != nil {
				return result.out, fmt.Errorf("已按用户请求取消: %w", result.err)
			}
			return result.out, fmt.Errorf("已按用户请求取消")
		}
	}
	return exe.Run(command)
}

func isStopped(stop <-chan struct{}) bool {
	if stop == nil {
		return false
	}
	select {
	case <-stop:
		return true
	default:
		return false
	}
}

func NewEphemeralExecutor(target config.TargetConfig) (Executor, error) {
	cfg := config.CurrentConfig()
	switch strings.ToLower(strings.TrimSpace(target.Protocol)) {
	case "ssh", "sftp":
		cfg.TargetProtocol = "ssh"
		cfg.SSHHost = target.Host
		cfg.SSHUser = firstNonEmpty(target.User, cfg.SSHUser, "root")
		cfg.SSHPassword = target.Password
		cfg.SSHKeyPath = target.KeyPath
		cfg.SSHKeyPassphrase = target.KeyPassphrase
		cfg.SSHPrompt = target.Prompt
		cfg.SSHDeviceType = target.DeviceType
		cfg.SSHEnablePassword = target.EnablePassword
		if strings.EqualFold(target.Protocol, "sftp") {
			return newSFTPExecutor(cfg)
		}
		return newSSHExecutor(cfg)
	case "telnet":
		cfg.TargetProtocol = "telnet"
		cfg.TelnetHost = target.Host
		cfg.TelnetUser = firstNonEmpty(target.User, cfg.TelnetUser, "root")
		cfg.TelnetPassword = target.Password
		cfg.TelnetPrompt = target.Prompt
		cfg.TelnetAuthPromptRegex = target.AuthPromptRegex
		cfg.TelnetDeviceType = target.DeviceType
		cfg.TelnetEnablePassword = target.EnablePassword
		return newTelnetExecutor(cfg)
	case "ftp":
		cfg.TargetProtocol = "ftp"
		cfg.FTPHost = target.Host
		cfg.FTPUser = firstNonEmpty(target.User, cfg.FTPUser, "anonymous")
		cfg.FTPPassword = target.Password
		cfg.FTPTLSMode = target.FTPTLSMode
		cfg.FTPTLSServerName = target.FTPTLSServerName
		cfg.FTPTLSCAFile = target.FTPTLSCAFile
		cfg.FTPTLSInsecureSkipVerify = target.FTPTLSInsecureSkipVerify
		cfg.FTPDataMode = target.FTPDataMode
		cfg.FTPActiveAddress = target.FTPActiveAddress
		return newFTPExecutor(cfg)
	default:
		return nil, fmt.Errorf("目标 %s 协议不支持: %s", target.Name, target.Protocol)
	}
}

func FleetFile(target config.TargetConfig, action, remotePath, localPath string) (string, error) {
	exe, err := NewEphemeralExecutor(target)
	if err != nil {
		return "", err
	}
	defer exe.Close()
	switch action {
	case "ls":
		names, err := exe.ListTargetDir(remotePath)
		return strings.Join(names, "\n"), err
	case "read":
		data, err := exe.ReadTargetFile(remotePath)
		return string(data), err
	case "download":
		return downloadWithExecutor(exe, remotePath, localPath)
	case "upload":
		return uploadWithExecutor(exe, localPath, remotePath)
	default:
		return "", fmt.Errorf("fleet file action 仅支持 ls|read|download|upload")
	}
}

func downloadWithExecutor(exe Executor, remotePath, localPath string) (string, error) {
	switch e := exe.(type) {
	case *SSHExecutor:
		return e.downloadFile(remotePath, localPath)
	case *FTPExecutor:
		return e.downloadFile(remotePath, localPath)
	case *LocalExecutor:
		return copyLocalFile(remotePath, localPath)
	default:
		return "", fmt.Errorf("%s 不支持 download", CurrentModeOf(exe))
	}
}

func uploadWithExecutor(exe Executor, localPath, remotePath string) (string, error) {
	switch e := exe.(type) {
	case *SSHExecutor:
		return e.uploadFile(localPath, remotePath)
	case *FTPExecutor:
		return e.uploadFile(localPath, remotePath)
	case *LocalExecutor:
		return copyLocalFile(localPath, remotePath)
	default:
		return "", fmt.Errorf("%s 不支持 upload", CurrentModeOf(exe))
	}
}

const fleetOutputLimit = 2000

// HostInspectionSkipReason reports why a target must not receive the Linux
// host-inspection command. An empty reason means the command may run.
func HostInspectionSkipReason(target config.TargetConfig) string {
	switch strings.ToLower(strings.TrimSpace(target.Protocol)) {
	case "ftp", "sftp":
		return "文件协议不执行主机命令，请用 fleet_file 或 inspection.devices"
	}
	switch normalizeDeviceType(target.DeviceType) {
	case "", "auto", "linux", "generic":
		return ""
	default:
		return "网络设备不执行 Linux 采集命令，请配置 inspection.devices"
	}
}

func FormatFleetResults(results []FleetResult) string {
	var b strings.Builder
	b.WriteString(formatFleetRollup(results))
	success := 0
	for _, r := range results {
		if r.Success {
			success++
		}
	}
	b.WriteString(fmt.Sprintf("Fleet 执行完成: %d/%d 成功\n\n", success, len(results)))
	for _, r := range results {
		status := "OK"
		if !r.Success {
			status = "ERR"
		}
		name := firstNonEmpty(r.Target.Name, r.Target.Host)
		b.WriteString(fmt.Sprintf("[%s] %s (%s %s) %s\n", status, name, r.Target.Protocol, r.Target.Host, r.Duration.Round(time.Millisecond)))
		if r.Error != "" {
			b.WriteString("error: " + r.Error + "\n")
		}
		if strings.TrimSpace(r.Output) != "" {
			b.WriteString(truncateFleetOutput(r.Output, fleetOutputLimit) + "\n")
		}
		b.WriteString("\n")
	}
	return b.String()
}

func formatFleetRollup(results []FleetResult) string {
	var ok, empty, failed, canceled, truncated int
	type failureGroup struct {
		reason string
		names  []string
	}
	groups := map[string]*failureGroup{}
	var order []string
	var table []string
	table = append(table, "| 目标 | 协议 | 状态 | 耗时 | 说明 |", "| --- | --- | --- | --- | --- |")
	for _, r := range results {
		name := firstNonEmpty(r.Target.Name, r.Target.Host, "未命名目标")
		status := "成功"
		note := ""
		switch {
		case strings.Contains(r.Error, "取消"):
			canceled++
			status = "已取消"
			note = oneLine(r.Error, 80)
		case !r.Success:
			failed++
			status = "失败"
			note = oneLine(r.Error, 80)
			key := oneLine(r.Error, 160)
			if key == "" {
				key = "无错误文本"
			}
			group := groups[key]
			if group == nil {
				group = &failureGroup{reason: key}
				groups[key] = group
				order = append(order, key)
			}
			group.names = append(group.names, name)
		case strings.TrimSpace(r.Output) == "":
			empty++
			status = "成功但无输出"
			note = "没有可引用的命令输出"
		default:
			ok++
			if len(strings.TrimSpace(r.Output)) > fleetOutputLimit {
				truncated++
				note = "原文已截断，结论只能引用保留下来的部分"
			}
		}
		table = append(table, fmt.Sprintf("| %s | %s | %s | %s | %s |",
			mdFleetCell(name), mdFleetCell(r.Target.Protocol), status, r.Duration.Round(time.Millisecond), mdFleetCell(note)))
	}
	var b strings.Builder
	b.WriteString(fmt.Sprintf("【批量汇总】目标 %d · 成功 %d · 成功但无输出 %d · 失败 %d · 已取消 %d · 输出已截断 %d\n",
		len(results), ok, empty, failed, canceled, truncated))
	if len(order) > 0 {
		b.WriteString("相同失败：\n")
		for _, key := range order {
			group := groups[key]
			b.WriteString("- " + fmt.Sprintf("%d 台 %s：%s", len(group.names), group.reason, joinFleetNames(group.names)) + "\n")
		}
	}
	b.WriteString("空输出、失败和已取消不能写成正常。本汇总只统计命令是否返回，不判断磁盘、内存、端口或告警是否健康；那些结论必须引用下方对应主机的原始输出。\n")
	b.WriteString(strings.Join(table, "\n"))
	b.WriteString("\n\n")
	return b.String()
}

func joinFleetNames(names []string) string {
	const maxShown = 8
	if len(names) <= maxShown {
		return strings.Join(names, "、")
	}
	return strings.Join(names[:maxShown], "、") + fmt.Sprintf(" 等 %d 台", len(names))
}

func oneLine(s string, limit int) string {
	s = strings.Join(strings.Fields(s), " ")
	if s == "" || utf8.RuneCountInString(s) <= limit {
		return s
	}
	runes := []rune(s)
	return string(runes[:limit]) + "…"
}

func mdFleetCell(s string) string {
	return strings.NewReplacer("|", "\\|", "\n", " ").Replace(s)
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func truncateFleetOutput(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.ValidString(s[:n]) {
		n--
	}
	return s[:n] + "\n...(单目标输出已截断)..."
}

func TargetDisplayName(t config.TargetConfig) string {
	name := firstNonEmpty(t.Name, filepath.Base(t.Host), t.Host)
	if len(t.Tags) > 0 {
		return fmt.Sprintf("%s [%s]", name, strings.Join(t.Tags, ","))
	}
	return name
}

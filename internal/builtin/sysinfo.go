package builtin

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// NetConnections 读取 /proc/net 解析连接（无需 ss/netstat）
func NetConnections(rt Runtime, filter string) (string, error) {
	if rt.IsWindows {
		return netConnectionsWindows(rt, filter)
	}

	entries, err := rt.readAllSockets()
	if err != nil {
		return "", err
	}

	filter = strings.ToLower(strings.TrimSpace(filter))
	if filter == "" {
		filter = "all"
	}

	var b strings.Builder
	b.WriteString(fmt.Sprintf("%s 网络连接 (解析 /proc/net)\n", rt.tag()))
	b.WriteString(fmt.Sprintf("%-5s %-21s %-25s %-15s %s\n", "PROTO", "LOCAL", "REMOTE", "STATE", "INODE"))

	count := 0
	for _, e := range entries {
		switch filter {
		case "listen":
			if e.State != "LISTEN" {
				continue
			}
		case "established":
			if e.State != "ESTABLISHED" {
				continue
			}
		}
		b.WriteString(formatSocket(e) + "\n")
		count++
	}
	b.WriteString(fmt.Sprintf("\n共 %d 条\n", count))
	return truncate(b.String(), 15000), nil
}

// PortListen 监听端口（/proc/net/tcp LISTEN）
func PortListen(rt Runtime) (string, error) {
	return NetConnections(rt, "listen")
}

// RouteTable 路由表（/proc/net/route）
func RouteTable(rt Runtime) (string, error) {
	if rt.IsWindows {
		return windowsSystemCommand(rt, "route print", "Windows 路由表", 12000)
	}
	data, err := rt.readTarget("/proc/net/route")
	if err != nil {
		return "", err
	}
	routes, err := parseProcRouteFixed(string(data))
	if err != nil {
		return "", err
	}

	var b strings.Builder
	b.WriteString(fmt.Sprintf("%s 路由表 (/proc/net/route)\n", rt.tag()))
	b.WriteString(fmt.Sprintf("%-8s %-16s %-16s %-6s %s\n", "IFACE", "DEST", "GATEWAY", "FLAGS", "MASK"))
	for _, r := range routes {
		b.WriteString(fmt.Sprintf("%-8s %-16s %-16s %-6s %s\n", r.Iface, r.Dest, r.Gateway, r.Flags, r.Mask))
	}
	return b.String(), nil
}

// ARPTable ARP 缓存（/proc/net/arp）
func ARPTable(rt Runtime) (string, error) {
	if rt.IsWindows {
		return windowsSystemCommand(rt, "arp -a", "Windows ARP 表", 12000)
	}
	data, err := rt.readTarget("/proc/net/arp")
	if err != nil {
		return "", err
	}
	entries, err := parseProcARP(string(data))
	if err != nil {
		return "", err
	}

	var b strings.Builder
	b.WriteString(fmt.Sprintf("%s ARP 表 (/proc/net/arp)\n", rt.tag()))
	for _, e := range entries {
		b.WriteString(fmt.Sprintf("%-16s %-18s %-6s %s\n", e.IP, e.HWAddress, e.Flags, e.Device))
	}
	return b.String(), nil
}

// MemInfo 内存信息（/proc/meminfo）
func MemInfo(rt Runtime) (string, error) {
	if rt.IsWindows {
		return windowsSystemCommand(rt, windowsPowerShellCommand(`Get-CimInstance Win32_OperatingSystem | Select-Object TotalVisibleMemorySize,FreePhysicalMemory`), "Windows 内存信息", 4000)
	}
	data, err := rt.readTarget("/proc/meminfo")
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%s 内存信息 (/proc/meminfo)\n%s", rt.tag(), truncate(string(data), 4000)), nil
}

// ProcessList 进程列表。无 query 时同时保留低 PID 和高 PID，避免只看见系统早期进程。
func ProcessList(rt Runtime, limit int, query string) (string, error) {
	if rt.IsWindows {
		if rt.Exec == nil {
			return "", fmt.Errorf("执行器未初始化")
		}
		limit = normalizeProcLimit(limit)
		script := fmt.Sprintf("Get-CimInstance Win32_Process | Select-Object -First %d ProcessId,ParentProcessId,Name,ExecutablePath,CommandLine | Format-Table -AutoSize | Out-String -Width 220", limit)
		if q := strings.TrimSpace(query); q != "" {
			like := powerShellLiteral("*" + strings.NewReplacer("*", "[*]", "?", "[?]").Replace(q) + "*")
			script = fmt.Sprintf("Get-CimInstance Win32_Process | Where-Object { $_.Name -like %s -or $_.CommandLine -like %s -or $_.ExecutablePath -like %s } | Select-Object -First %d ProcessId,ParentProcessId,Name,ExecutablePath,CommandLine | Format-Table -AutoSize | Out-String -Width 220", like, like, like, limit)
		}
		out, err := rt.Exec.Run(windowsPowerShellCommand(script))
		return fmt.Sprintf("%s Windows 进程列表\nPID 来自 Win32_Process，含父进程、路径和命令行。\n%s", rt.tag(), truncate(out, 16000)), err
	}
	limit = normalizeProcLimit(limit)
	names, err := rt.listTarget("/proc")
	if err != nil {
		return "", err
	}
	var pids []int
	for _, name := range names {
		pid, err := strconv.Atoi(name)
		if err == nil && pid > 0 {
			pids = append(pids, pid)
		}
	}
	sort.Ints(pids)
	query = strings.ToLower(strings.TrimSpace(query))
	var rows []procRow
	scanned := 0
	if query == "" {
		for _, pid := range selectProcPIDs(pids, limit) {
			rows = append(rows, rt.readProcRow(pid))
		}
		scanned = len(rows)
	} else {
		for i := len(pids) - 1; i >= 0 && len(rows) < limit && scanned < 1500; i-- {
			scanned++
			row := rt.readProcRow(pids[i])
			hay := strings.ToLower(row.comm + " " + row.cmd + " " + row.exe)
			if strings.Contains(hay, query) {
				rows = append(rows, row)
			}
		}
		sort.Slice(rows, func(i, j int) bool { return rows[i].pid < rows[j].pid })
	}
	var b strings.Builder
	b.WriteString(fmt.Sprintf("%s 进程列表 (/proc, 无需 ps)\n", rt.tag()))
	if query == "" {
		b.WriteString(fmt.Sprintf("共 %d 个进程，展示 %d 个。无 query 时同时保留低 PID 和高 PID，避免漏掉后启动的进程。\n", len(pids), len(rows)))
	} else {
		b.WriteString(fmt.Sprintf("query=%s，从高 PID 向下扫描 %d 个，命中 %d 个。扫描上限 1500。\n", query, scanned, len(rows)))
	}
	b.WriteString(fmt.Sprintf("%-8s %-8s %-8s %-16s %s\n", "PID", "PPID", "UID", "COMM", "EXE / CMD"))
	for _, row := range rows {
		b.WriteString(fmt.Sprintf("%-8d %-8s %-8s %-16s %s\n    %s\n", row.pid, row.ppid, row.uid, truncateOneLine(row.comm, 16), truncateOneLine(row.exe, 160), truncateOneLine(row.cmd, 180)))
	}
	return b.String(), nil
}

type procRow struct {
	pid  int
	ppid string
	uid  string
	comm string
	exe  string
	cmd  string
}

func normalizeProcLimit(limit int) int {
	if limit <= 0 {
		return 50
	}
	if limit > 200 {
		return 200
	}
	return limit
}

func selectProcPIDs(pids []int, limit int) []int {
	if len(pids) <= limit {
		out := append([]int(nil), pids...)
		sort.Ints(out)
		return out
	}
	sorted := append([]int(nil), pids...)
	sort.Ints(sorted)
	head := limit / 3
	if head < 1 {
		head = 1
	}
	tail := limit - head
	out := append([]int{}, sorted[:head]...)
	out = append(out, sorted[len(sorted)-tail:]...)
	return out
}

func (rt Runtime) readProcRow(pid int) procRow {
	id := strconv.Itoa(pid)
	row := procRow{pid: pid, ppid: "-", uid: "-", comm: "-", exe: "-", cmd: "-"}
	if comm := rt.readProcText("/proc/" + id + "/comm"); comm != "" {
		row.comm = oneLine(comm)
	}
	row.ppid, row.uid = parseProcStatus(rt.readProcText("/proc/" + id + "/status"))
	if cmd := rt.readProcCmdline(id); cmd != "" {
		row.cmd = cmd
	}
	if link, err := rt.readTargetLink("/proc/" + id + "/exe"); err == nil && strings.TrimSpace(link) != "" {
		row.exe = strings.TrimSpace(link)
	}
	return row
}

func parseProcStatus(text string) (ppid, uid string) {
	ppid, uid = "-", "-"
	for _, line := range strings.Split(text, "\n") {
		if strings.HasPrefix(line, "PPid:") {
			ppid = strings.TrimSpace(strings.TrimPrefix(line, "PPid:"))
		}
		if strings.HasPrefix(line, "Uid:") {
			fields := strings.Fields(line)
			if len(fields) >= 2 {
				uid = fields[1]
			}
		}
	}
	return ppid, uid
}

func oneLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

func windowsSystemCommand(rt Runtime, command, label string, limit int) (string, error) {
	if rt.Exec == nil {
		return "", fmt.Errorf("执行器未初始化")
	}
	out, err := rt.Exec.Run(command)
	return fmt.Sprintf("%s %s\n%s", rt.tag(), label, truncate(out, limit)), err
}

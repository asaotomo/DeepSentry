package tools

import "strings"

// Effects describe state changes, independently of approval risk. A harmless
// message send or settings edit still must not run as an independent read.
type Effect string

const (
	EffectRead  Effect = "read"
	EffectWrite Effect = "write"
	EffectMixed Effect = "mixed"
)

type ExecutionPolicy struct {
	ReadOnly   bool
	Idempotent bool
	Resource   string
}

func declaredEffect(name string) Effect {
	switch name {
	case "task_wait", "ping", "traceroute", "dns_lookup", "bandwidth_test",
		"net_connections", "port_listen", "route_table", "arp_table", "firewall_status",
		"mem_info", "process_list", "target_health_summary", "network_device_baseline",
		"network_device_diagnose", "competition_answer_check", "host_incident_baseline",
		"webshell_hunt", "disk_usage", "file_tail", "login_audit", "service_units",
		"file_hash", "file_ident", "file_strings", "document_parse", "read_gzip", "read_log",
		"nmap_scan", "cidr_scan", "web_search", "web_snapshot", "headless_browser",
		"flow_snapshot", "pcap_analyze", "proc_socket_map", "service_fingerprint",
		"redis_probe", "mysql_probe", "postgres_probe", "oracle_probe", "sqlite_inspect",
		"app_config_discover", "db_config_audit", "db_log_read", "secret_scan",
		"privacy_redact", "service_unit_audit", "container_inventory", "flag_scan",
		"awd_service_check", "mcp_resource", "mcp_prompt", "fleet_inventory":
		return EffectRead
	case "document_create", "chat_send_file", "browser_interact", "packet_capture",
		"script_run", "file_download", "file_upload", "archive_pack", "archive_extract",
		"media_process", "settings_apply":
		return EffectWrite
	case "task_context", "computer_use", "netcat_probe", "http_probe", "http_fetch",
		"browser_browse", "file_serve", "zip_password_recover",
		"tcp_forward", "socks5_proxy", "http_proxy", "inspection_run", "schedule_task",
		"config_manage", "skill_market", "fleet_exec", "fleet_file":
		return EffectMixed
	}
	return ""
}

// PolicyForCall is shared by both runtimes. Unknown operations are serial;
// classifying a read here never lowers its independent risk/approval level.
func PolicyForCall(name string, args map[string]string) ExecutionPolicy {
	if name == "tool_catalog" {
		return ExecutionPolicy{ReadOnly: true, Idempotent: true}
	}
	tool, ok := Get(name)
	if !ok {
		return ExecutionPolicy{}
	}
	read := tool.Effect == EffectRead
	action := strings.ToLower(strings.TrimSpace(args["action"]))
	resource := ""
	if tool.Effect == EffectMixed {
		switch name {
		case "task_context":
			read = action == "read"
			resource = "task-context"
		case "computer_use":
			read = oneOf(action, "status", "apps", "observe", "query", "wait")
			resource = "desktop"
		case "http_fetch", "http_probe":
			method := strings.ToUpper(strings.TrimSpace(args["method"]))
			read = method == "" || method == "GET" || method == "HEAD"
		case "browser_browse":
			read = oneOf(action, "status", "list", "snapshot", "screenshot")
			resource = "browser:" + args["session_id"]
		case "file_serve", "tcp_forward", "socks5_proxy", "http_proxy":
			read = action == "list"
		case "schedule_task":
			read = oneOf(action, "list", "show")
		case "config_manage":
			read = oneOf(action, "status", "get", "search", "describe")
		case "skill_market":
			read = oneOf(action, "search", "inspect", "managed", "check_updates", "audit")
		case "inspection_run":
			read = action == "inventory"
		case "zip_password_recover":
			read = action == "inspect"
		case "fleet_file":
			read = oneOf(action, "ls", "read")
		}
	}
	return ExecutionPolicy{ReadOnly: read, Idempotent: read, Resource: resource}
}

func oneOf(value string, values ...string) bool {
	for _, candidate := range values {
		if value == candidate {
			return true
		}
	}
	return false
}

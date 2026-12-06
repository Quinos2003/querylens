package pgquery

import "strings"

// Functions that sleep, touch files, run arbitrary SQL strings, change settings, signal backends,
// open external connections or read tables bypassing the allowlist.
var blockedExact = map[string]bool{
	"set_config":         true,
	"current_setting":    true,
	"nextval":            true,
	"setval":             true,
	"currval":            true,
	"lastval":            true,
	"version":            true,
	"inet_server_addr":   true,
	"inet_server_port":   true,
	"pg_notify":          true,
	"txid_current":       true,
	"pg_export_snapshot": true,
}

var blockedPrefixes = []string{
	"pg_sleep",
	"pg_read_",
	"pg_ls_",
	"pg_stat_file",
	"pg_file_",
	"pg_terminate_backend",
	"pg_cancel_backend",
	"pg_reload_conf",
	"pg_rotate_logfile",
	"pg_switch_wal",
	"pg_create_",
	"pg_drop_",
	"pg_advisory",
	"pg_try_advisory",
	"pg_promote",
	"pg_logical_",
	"pg_replication_",
	"pg_backup_",
	"pg_start_backup",
	"pg_stop_backup",
	"pg_import_system_collations",
	"lo_",
	"dblink",
	"query_to_xml",
	"table_to_xml",
	"cursor_to_xml",
	"schema_to_xml",
	"database_to_xml",
	"query_to_json",
}

func blockedFunction(name string) bool {
	if blockedExact[name] {
		return true
	}
	for _, p := range blockedPrefixes {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
}

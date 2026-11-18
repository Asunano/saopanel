// Package audit owns the audit trail.
//
// M1-B adds the hash-chained SQLite store, tamper evidence and the /audit API.
// Until then every security-relevant event is emitted through slog with a
// stable `audit_event` field, so it lands in journald (or the container log)
// as a greppable record and the call sites do not change when the store lands.
package audit

import "log/slog"

// Warn records a non-fatal security event. kv is passed through as structured
// attributes; never put a secret in it.
func Warn(log *slog.Logger, event string, kv ...any) {
	if log == nil {
		log = slog.Default()
	}
	args := make([]any, 0, len(kv)+2)
	args = append(args, "audit_event", event)
	args = append(args, kv...)
	log.Warn("audit", args...)
}

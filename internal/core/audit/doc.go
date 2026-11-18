// Package audit records every tool call and admin action: actor, node, tool,
// args hash, argv preview, risk, outcome and the previous record's hash
// (append-only hash chain, 01 §7.2).
//
// M0-1 only reserves the package; the writer and log table land with the
// approval pipeline in M1-B, so that no write path exists without an audit
// trail from the day writes exist.
package audit

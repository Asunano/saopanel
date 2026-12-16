package nodehub

// Row scanning and the startup read: every SQL shape of the nodes table that is
// shared by the write paths lives here.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// Load reads every node row and the persisted home node into memory. It is
// called once at panel startup; a restart therefore shows the same nodes as
// offline instead of losing them.
func (r *Registry) Load(ctx context.Context) error {
	if r == nil || r.db == nil {
		return errors.New("node registry: no database")
	}
	rows, err := r.selectAll(ctx)
	if err != nil {
		return err
	}
	home, err := r.readHome(ctx)
	if err != nil {
		return err
	}
	r.mu.Lock()
	r.rows = rows
	r.home = home
	r.loaded = true
	r.mu.Unlock()
	return nil
}

func (r *Registry) selectAll(ctx context.Context) (map[string]NodeRecord, error) {
	return r.queryRows(ctx, `SELECT `+nodeColumns+` FROM nodes ORDER BY node_id`)
}

func (r *Registry) queryRows(ctx context.Context, query string, args ...any) (map[string]NodeRecord, error) {
	ctx, cancel := context.WithTimeout(ctx, nodeWriteTimeout)
	defer cancel()
	rows, err := r.db.SQL().QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("load nodes: %w", err)
	}
	defer rows.Close()
	out := make(map[string]NodeRecord)
	for rows.Next() {
		rec, err := scanNode(rows)
		if err != nil {
			return nil, fmt.Errorf("scan node: %w", err)
		}
		out[rec.NodeID] = rec
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("load nodes: %w", err)
	}
	return out, nil
}

func (r *Registry) readHome(ctx context.Context) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, nodeWriteTimeout)
	defer cancel()
	var home string
	err := r.db.SQL().QueryRowContext(ctx,
		`SELECT home_node_id FROM panel_settings WHERE id = 1`).Scan(&home)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("read home node: %w", err)
	}
	return strings.TrimSpace(home), nil
}

const nodeColumns = `node_id, name, hostname, status, mode, COALESCE(transport, ''),
	os, arch, agent_version, protocol_version,
	credential_hash, credential_prefix, credential_epoch,
	COALESCE(credential_issued_at, ''), COALESCE(enrolled_at, ''),
	COALESCE(last_seen, ''), last_seen_ip, COALESCE(revoked_at, ''),
	labels_json, created_at, updated_at,
	api_transport, COALESCE(api_cert_sha256, ''), COALESCE(api_cert_not_after, 0),
	entry_mode, COALESCE(public_url, ''), COALESCE(relay_host, ''),
	COALESCE(control_panel_id, ''),
	COALESCE(writer_panel_id, ''), writer_epoch`

type rowScanner interface {
	Scan(dest ...any) error
}

func scanNode(row rowScanner) (NodeRecord, error) {
	var rec NodeRecord
	err := row.Scan(
		&rec.NodeID, &rec.Name, &rec.Hostname, &rec.Status, &rec.Mode, &rec.Transport,
		&rec.OS, &rec.Arch, &rec.AgentVersion, &rec.ProtocolVersion,
		&rec.CredentialHash, &rec.CredentialPrefix, &rec.CredentialEpoch,
		&rec.CredentialIssuedAt, &rec.EnrolledAt,
		&rec.LastSeen, &rec.LastSeenIP, &rec.RevokedAt,
		&rec.LabelsJSON, &rec.CreatedAt, &rec.UpdatedAt,
		&rec.APITransport, &rec.APICertSHA256, &rec.APICertNotAfter,
		&rec.EntryMode, &rec.PublicURL, &rec.RelayHost, &rec.ControlPanelID,
		&rec.WriterPanelID, &rec.WriterEpoch,
	)
	return rec, err
}

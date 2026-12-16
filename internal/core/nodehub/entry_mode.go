package nodehub

// Node routing metadata written by P8-4: how a user reaches the node
// (entry_mode), the independent Host a Relay-Panel is served on (relay_host),
// the secondary panel's public URL (public_url) and how the panel reaches its
// agent (api_transport). This file only stores and returns those values. The
// Relay-Panel proxy reads relay_host/public_url from here at request time; the
// BFF reads api_transport; certificate rotation is P8-5.
//
// P8-4b2b stopped using a path prefix: relay + relay_host is Relay-Panel and
// relay without a relay_host is Relay-Agent. public_url is the proxy target for
// a Relay-Panel and has no entry meaning on its own, so saving Relay-Agent
// clears it. That pairing lives in internal/api; this repository layer stays a
// plain, validated store.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

const (
	// EntryModeRelay means the user talks only to the master panel, which
	// forwards to the node. EntryModeDirect means the user opens the secondary
	// panel's own public URL.
	EntryModeRelay  = "relay"
	EntryModeDirect = "direct"

	// APITransportLoopback is plain HTTP to a local agent (the pre-P8 default,
	// and the fallback every node keeps). Tunnel is the reverse WSS data plane;
	// mTLS is the backup path where panel BFF dials the agent API directly.
	APITransportLoopback = "loopback"
	APITransportTunnel   = "tunnel"
	APITransportMTLS     = "mtls"
)

// ErrInvalidEntryMode rejects anything outside relay|direct. The column is
// TEXT (0041 style, comments not CHECK constraints), so the repository is the
// one place that keeps a typo from becoming a routing state.
var ErrInvalidEntryMode = errors.New("invalid node entry mode")

// ErrRelayHostConflict means another node already owns this Host. Host-based
// routing cannot be ambiguous, so the repository refuses the write instead of
// letting whichever row is listed first win.
var ErrRelayHostConflict = errors.New("relay host already assigned to another node")

// EntrySettings is the user-entry half of a node row: the explicit mode plus
// the secondary panel Host, URL and control anchor it implies.
type EntrySettings struct {
	Mode           string
	PublicURL      string
	RelayHost      string
	ControlPanelID string
}

// SetEntryMode persists the node's user entry. mode is validated against the
// two product states; public_url/relay_host/control_panel_id are stored
// verbatim (trimmed) because deployment decides their shape. A relay save
// without relay_host is Relay-Agent and therefore clears public_url; a direct
// save clears relay_host. The uniqueness check for relay_host runs in the same
// transaction as the update so two concurrent saves cannot both claim a Host.
//
// A missing node is ErrNodeNotFound rather than a silent no-op: an UPDATE that
// matched zero rows must not look like an accepted setting.
func (r *Registry) SetEntryMode(ctx context.Context, nodeID, mode, publicURL, controlPanelID, relayHost string) error {
	if r == nil || r.db == nil {
		return ErrRegistryDisabled
	}
	nodeID = strings.TrimSpace(nodeID)
	mode = strings.TrimSpace(mode)
	if nodeID == "" {
		return errors.New("node_id is required")
	}
	if !validEntryMode(mode) {
		return fmt.Errorf("%w: %q", ErrInvalidEntryMode, mode)
	}
	publicURL = strings.TrimSpace(publicURL)
	controlPanelID = strings.TrimSpace(controlPanelID)
	relayHost = strings.ToLower(strings.TrimSpace(relayHost))
	if mode == EntryModeDirect {
		// A direct entry opens the secondary panel on its own origin; a Host
		// left on the row would turn the master into a second entry.
		relayHost = ""
	}
	if mode == EntryModeRelay && relayHost == "" {
		publicURL = ""
	}
	return r.applyEntryMode(ctx, nodeID, mode, publicURL, controlPanelID, relayHost,
		r.now().UTC().Format(nodeTimeLayout))
}

// applyEntryMode owns the transaction: the uniqueness check and the update must
// see the same database state, or two concurrent saves could both claim a Host.
func (r *Registry) applyEntryMode(ctx context.Context, nodeID, mode, publicURL, controlPanelID, relayHost, now string) error {
	ctx, cancel := context.WithTimeout(ctx, nodeWriteTimeout)
	defer cancel()
	tx, err := r.db.SQL().BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("set node entry mode: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if relayHost != "" {
		taken, err := relayHostTaken(ctx, tx, nodeID, relayHost)
		if err != nil {
			return err
		}
		if taken {
			return ErrRelayHostConflict
		}
	}
	res, err := tx.ExecContext(ctx, `
		UPDATE nodes SET entry_mode = ?, public_url = ?, control_panel_id = ?,
			relay_host = ?, updated_at = ?
		WHERE node_id = ?`,
		mode, nullableString(publicURL), nullableString(controlPanelID),
		nullableString(relayHost), now, nodeID)
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "unique") {
			return ErrRelayHostConflict
		}
		return fmt.Errorf("set node entry mode: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNodeNotFound
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit node entry mode: %w", err)
	}
	r.cacheEntryMode(nodeID, EntrySettings{
		Mode: mode, PublicURL: publicURL, RelayHost: relayHost,
		ControlPanelID: controlPanelID,
	}, now)
	return nil
}

func (r *Registry) cacheEntryMode(nodeID string, settings EntrySettings, now string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	rec, ok := r.rows[nodeID]
	if !ok {
		return
	}
	rec.EntryMode = settings.Mode
	rec.PublicURL = settings.PublicURL
	rec.RelayHost = settings.RelayHost
	rec.ControlPanelID = settings.ControlPanelID
	rec.UpdatedAt = now
	r.rows[nodeID] = rec
}

// relayHostTaken compares Hosts by their routing key, not by raw text:
// "b.example.com" and "B.example.com:443" are the same entry as far as an
// inbound Host header is concerned, so the database's raw unique index is only
// the last line of defence.
func relayHostTaken(ctx context.Context, tx *sql.Tx, nodeID, relayHost string) (bool, error) {
	key := RelayHostMatchKey(relayHost)
	if key == "" {
		return false, nil
	}
	rows, err := tx.QueryContext(ctx, `
		SELECT node_id, COALESCE(relay_host, '') FROM nodes
		WHERE node_id <> ? AND relay_host IS NOT NULL AND relay_host <> ''`, nodeID)
	if err != nil {
		return false, fmt.Errorf("check relay host: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id, other string
		if err := rows.Scan(&id, &other); err != nil {
			return false, fmt.Errorf("scan relay host: %w", err)
		}
		if RelayHostMatchKey(other) == key {
			return true, nil
		}
	}
	if err := rows.Err(); err != nil {
		return false, fmt.Errorf("check relay host: %w", err)
	}
	return false, nil
}

// EntrySettings returns the cached user-entry settings. The cache is filled by
// Load and kept in sync by SetEntryMode; a node known only to the database
// needs Load, exactly like Registry.Get.
func (r *Registry) EntrySettings(nodeID string) (EntrySettings, bool) {
	rec, ok := r.Get(nodeID)
	if !ok {
		return EntrySettings{}, false
	}
	return EntrySettings{
		Mode:           rec.EntryMode,
		PublicURL:      rec.PublicURL,
		RelayHost:      rec.RelayHost,
		ControlPanelID: rec.ControlPanelID,
	}, true
}

func validEntryMode(mode string) bool {
	return mode == EntryModeRelay || mode == EntryModeDirect
}

// nullableString stores "" as SQL NULL for the optional columns 0043/0045
// added. The scan side uses COALESCE, so a round trip still yields "".
func nullableString(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// SetEntryMode is the hub half of PUT /api/nodes/{id}/entry-mode. It persists
// only the user entry (mode + Host + public URL) and deliberately leaves the
// agent's control anchor, api_transport and writer lease untouched: the
// control anchor is an operational restart recorded by its own endpoint, and a
// settings click must not silently move a live agent or its single-writer
// owner.
func (h *Hub) SetEntryMode(ctx context.Context, nodeID, mode, publicURL, relayHost string) error {
	if h == nil || h.registry == nil {
		return ErrRegistryDisabled
	}
	current, ok := h.registry.EntrySettings(nodeID)
	if !ok {
		return ErrNodeNotFound
	}
	return h.registry.SetEntryMode(ctx, nodeID, mode, publicURL, current.ControlPanelID, relayHost)
}

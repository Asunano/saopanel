package nodehub

// Placeholder rows: POST /api/nodes reserves an id before any agent has said
// Hello. The agent still owns identity, so this only writes what the panel owns.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// CreateInput is the minimal placeholder row POST /api/nodes writes. The agent
// still owns identity; this only reserves the id with a panel display name.
type CreateInput struct {
	NodeID   string
	Name     string
	Hostname string
	Labels   map[string]string
}

// Create inserts a pending/native row with empty legacy credentials. It does
// not create an enrollment token or a node_enrollments row (P5 owns that).
func (r *Registry) Create(ctx context.Context, in CreateInput) (NodeRecord, error) {
	if r == nil || r.db == nil {
		return NodeRecord{}, errors.New("node registry: no database")
	}
	id := strings.TrimSpace(in.NodeID)
	if id == "" {
		return NodeRecord{}, errors.New("node_id is required")
	}
	if _, ok := r.Get(id); ok {
		return NodeRecord{}, ErrNodeExists
	}
	name := createName(in, id)
	labels := "{}"
	if len(in.Labels) > 0 {
		raw, err := marshalLabels(in.Labels)
		if err != nil {
			return NodeRecord{}, err
		}
		labels = raw
	}
	now := r.now().UTC().Format(nodeTimeLayout)
	hostname := strings.TrimSpace(in.Hostname)
	ctx, cancel := context.WithTimeout(ctx, nodeWriteTimeout)
	defer cancel()
	_, err := r.db.SQL().ExecContext(ctx, `
		INSERT INTO nodes (
			node_id, name, hostname, status, mode, transport,
			labels_json, created_at, updated_at
		) VALUES (?, ?, ?, 'pending', 'native', NULL, ?, ?, ?)`,
		id, name, hostname, labels, now, now)
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "unique") {
			return NodeRecord{}, ErrNodeExists
		}
		return NodeRecord{}, fmt.Errorf("create node: %w", err)
	}
	rec := NodeRecord{
		NodeID: id, Name: name, Hostname: hostname, Status: "pending",
		Mode: "native", LabelsJSON: labels, CreatedAt: now, UpdatedAt: now,
		// Migration 0043 defaults. Create builds the cache row by hand, so it
		// must repeat them or the first List after POST would show an empty
		// api_transport/entry_mode until a restart reloads the row.
		APITransport: APITransportLoopback,
		EntryMode:    EntryModeRelay,
	}
	r.mu.Lock()
	r.rows[id] = rec
	r.mu.Unlock()
	return rec, nil
}

// createName falls back from the operator label to the hostname and finally to
// the id, so a row is never stored with an empty display name.
func createName(in CreateInput, id string) string {
	name := strings.TrimSpace(in.Name)
	if name != "" {
		return name
	}
	if hostname := strings.TrimSpace(in.Hostname); hostname != "" {
		return hostname
	}
	return id
}

func marshalLabels(labels map[string]string) (string, error) {
	// The column only groups nodes, it never authorises anything. json.Marshal
	// sorts map keys, so equal labels always produce the same bytes.
	clean := make(map[string]string, len(labels))
	for k, v := range labels {
		k, v = strings.TrimSpace(k), strings.TrimSpace(v)
		if k == "" {
			continue
		}
		clean[k] = v
	}
	raw, err := json.Marshal(clean)
	if err != nil {
		return "", fmt.Errorf("encode labels: %w", err)
	}
	return string(raw), nil
}

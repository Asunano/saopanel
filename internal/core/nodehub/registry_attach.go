package nodehub

// The Hello write path. This is the only place a Hello may write durable state,
// so the ownership rules of P1-5 are enforced here and nowhere else.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"saopanel/pkg/protocol"
)

// helloFacts is the normalised identity a Hello carries. Trimming and the
// name/hostname fallbacks happen once, before any SQL is built.
type helloFacts struct {
	hello    *protocol.Hello
	id       string
	name     string
	hostname string
	ip       string
}

func newHelloFacts(hello *protocol.Hello, remoteIP string) helloFacts {
	f := helloFacts{hello: hello}
	f.id = strings.TrimSpace(hello.NodeID)
	f.hostname = strings.TrimSpace(hello.Hostname)
	if f.hostname == "" {
		// Old agents do not send Hostname; Name is the best fact available.
		f.hostname = strings.TrimSpace(hello.Name)
	}
	f.name = strings.TrimSpace(hello.Name)
	if f.name == "" {
		f.name = f.hostname
	}
	if f.name == "" {
		f.name = f.id
	}
	f.ip = strings.TrimSpace(remoteIP)
	return f
}

// AttachHello upserts the machine facts a Hello carries and returns the row
// that resulted. It is the only place Hello may write:
//
//   - name/labels_json/mode/credential_* are never touched on an existing row;
//   - pending rows become active;
//   - revoked/retired rows are rejected before anything is written.
func (r *Registry) AttachHello(ctx context.Context, hello *protocol.Hello, remoteIP string) (NodeRecord, error) {
	if r == nil || r.db == nil {
		return NodeRecord{}, errors.New("node registry: no database")
	}
	if hello == nil || strings.TrimSpace(hello.NodeID) == "" {
		return NodeRecord{}, errors.New("hello has no node_id")
	}
	facts := newHelloFacts(hello, remoteIP)
	nowTime := r.now().UTC()
	now := nowTime.Format(nodeTimeLayout)

	ctx, cancel := context.WithTimeout(ctx, nodeWriteTimeout)
	defer cancel()
	tx, err := r.db.SQL().BeginTx(ctx, nil)
	if err != nil {
		return NodeRecord{}, fmt.Errorf("attach node: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if err := upsertHelloNode(ctx, tx, facts, nowTime, now); err != nil {
		return NodeRecord{}, err
	}
	row := tx.QueryRowContext(ctx, `SELECT `+nodeColumns+` FROM nodes WHERE node_id = ?`, facts.id)
	rec, err := scanNode(row)
	if err != nil {
		return NodeRecord{}, fmt.Errorf("read node after hello: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return NodeRecord{}, fmt.Errorf("commit node hello: %w", err)
	}
	r.mu.Lock()
	r.rows[facts.id] = rec
	r.mu.Unlock()
	return rec, nil
}

// upsertHelloNode chooses between the insert and the update, and rejects the
// terminal lifecycle states before either runs.
func upsertHelloNode(ctx context.Context, tx *sql.Tx, facts helloFacts, nowTime time.Time, now string) error {
	var status, previousSeen string
	err := tx.QueryRowContext(ctx,
		`SELECT status, COALESCE(last_seen, '') FROM nodes WHERE node_id = ?`, facts.id).
		Scan(&status, &previousSeen)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return insertHelloNode(ctx, tx, facts, now)
	case err != nil:
		return fmt.Errorf("read node: %w", err)
	case status == "revoked":
		return ErrNodeRevoked
	case status == "retired":
		return ErrNodeRetired
	}
	return updateHelloNode(ctx, tx, facts, nowTime, now, previousSeen)
}

func insertHelloNode(ctx context.Context, tx *sql.Tx, facts helloFacts, now string) error {
	hello := facts.hello
	_, err := tx.ExecContext(ctx, `
		INSERT INTO nodes (
			node_id, name, hostname, status, mode, transport,
			os, arch, agent_version, protocol_version,
			enrolled_at, last_seen, last_seen_ip, created_at, updated_at
		) VALUES (?, ?, ?, 'active', 'legacy_dual_source', NULL,
			?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		facts.id, facts.name, facts.hostname,
		hello.OS, hello.Arch, hello.AgentVersion, hello.Protocol,
		now, now, facts.ip, now, now)
	if err != nil {
		return fmt.Errorf("register node: %w", err)
	}
	return nil
}

func updateHelloNode(ctx context.Context, tx *sql.Tx, facts helloFacts, nowTime time.Time, now, previousSeen string) error {
	hello := facts.hello
	lastSeen := helloLastSeen(nowTime, now, previousSeen)
	_, err := tx.ExecContext(ctx, `
		UPDATE nodes SET
			hostname = ?, os = ?, arch = ?, agent_version = ?,
			protocol_version = ?,
			status = CASE WHEN status IN ('pending', 'pending_activation')
				THEN 'active' ELSE status END,
			last_seen = ?, last_seen_ip = ?, updated_at = ?
		WHERE node_id = ?`,
		facts.hostname, hello.OS, hello.Arch, hello.AgentVersion, hello.Protocol,
		lastSeen, facts.ip, now, facts.id)
	if err != nil {
		return fmt.Errorf("update node: %w", err)
	}
	return nil
}

// helloLastSeen applies the 10s last_seen write budget: a flapping agent must
// not turn into a SQLite write per WebSocket attempt. The in-memory clock still
// moves on every Hello.
func helloLastSeen(nowTime time.Time, now, previousSeen string) string {
	if previousSeen == "" {
		return now
	}
	prev, err := time.Parse(nodeTimeLayout, previousSeen)
	if err != nil || nowTime.Sub(prev) >= lastSeenWriteEvery {
		return now
	}
	return previousSeen
}

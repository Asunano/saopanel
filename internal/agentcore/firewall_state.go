package agentcore

// The P13-3 firewall state: the persisted management mode and the last
// persistence record. It lives in agentcore because that is the package allowed
// to write agent-owned files; internal/firewallstate stays pure and
// internal/firewallrules only names which mode it needs.

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"saopanel/internal/firewallstate"
	"saopanel/internal/paths"
)

const (
	firewallStateMaxBytes    = 64 << 10
	firewallSnapshotMaxBytes = 256 << 10
)

type firewallStateStore struct {
	root string
	now  func() time.Time
	mu   sync.Mutex
}

func newFirewallStateStore(root string, now func() time.Time) *firewallStateStore {
	if strings.TrimSpace(root) == "" {
		root = paths.Root()
	}
	if now == nil {
		now = time.Now
	}
	return &firewallStateStore{root: filepath.Clean(root), now: now}
}

func (s *firewallStateStore) statePath() string {
	return filepath.Join(s.root, "state", "firewall", "state.json")
}

func (s *firewallStateStore) snapshotDir() string {
	return filepath.Join(s.root, "state", "firewall", "snapshots")
}

// Load reads and normalizes the state. A missing file is the default state; a
// corrupt file is an error the caller surfaces instead of silently overwriting
// the operator's selection.
func (s *firewallStateStore) Load() (firewallstate.State, error) {
	now := s.now().UTC()
	raw, err := os.ReadFile(s.statePath())
	if errors.Is(err, os.ErrNotExist) {
		return firewallstate.Default(now), nil
	}
	if err != nil {
		return firewallstate.Default(now), err
	}
	if len(raw) > firewallStateMaxBytes {
		return firewallstate.Default(now), errors.New("firewall state is too large")
	}
	var in firewallstate.State
	if err := json.Unmarshal(raw, &in); err != nil {
		return firewallstate.Default(now), fmt.Errorf("firewall state is not valid JSON: %w", err)
	}
	return firewallstate.Normalize(in, now), nil
}

// Mode returns the configured management mode. An unreadable state is auto:
// reads must never fail the whole inventory, and auto is the documented safe
// default. SetMode reports the read error instead of overwriting it.
func (s *firewallStateStore) Mode() string {
	state, err := s.Load()
	if err != nil {
		return firewallstate.ModeAuto
	}
	return firewallstate.NormalizeMode(state.Mode)
}

// SetMode persists one of the four selections and returns the previous mode.
// It runs no host command.
func (s *firewallStateStore) SetMode(mode string) (string, firewallstate.State, error) {
	mode = strings.ToLower(strings.TrimSpace(mode))
	if !firewallstate.ValidMode(mode) {
		return "", firewallstate.State{}, fmt.Errorf("unknown management mode %q", mode)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	state, err := s.Load()
	if err != nil {
		return "", firewallstate.State{}, err
	}
	previous := state.Mode
	state.Mode = mode
	state.UpdatedAt = s.now().UTC()
	if err := s.writeState(state); err != nil {
		return previous, state, err
	}
	return previous, state, nil
}

// RecordSave stores the last persistence attempt. Failure to record is not a
// firewall failure: the caller already has the honest PersistResult.
func (s *firewallStateStore) RecordSave(record firewallstate.SaveRecord) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	state, err := s.Load()
	if err != nil {
		state = firewallstate.Default(s.now().UTC())
	}
	record.At = record.At.UTC()
	state.LastSave = &record
	state.UpdatedAt = s.now().UTC()
	return s.writeState(state)
}

// LastSave returns a copy so a caller cannot mutate the store's cache.
func (s *firewallStateStore) LastSave() *firewallstate.SaveRecord {
	state, err := s.Load()
	if err != nil || state.LastSave == nil {
		return nil
	}
	record := *state.LastSave
	return &record
}

// SaveSnapshot writes one bounded, agent-owned snapshot text and returns the
// path. Snapshots are evidence for the operator, never read back by a restore:
// this build has no bulk restore, and pretending a text file is one would be
// exactly the unsafe shortcut the marker model forbids.
func (s *firewallStateStore) SaveSnapshot(kind string, data []byte) (string, error) {
	if len(data) > firewallSnapshotMaxBytes {
		data = data[:firewallSnapshotMaxBytes]
	}
	dir := s.snapshotDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	name := safeSnapshotKind(kind) + "-" + s.now().UTC().Format("20060102T150405.000000000Z") + ".txt"
	path := filepath.Join(dir, name)
	if err := writeAgentFile(path, data, 0o600); err != nil {
		return "", err
	}
	return path, nil
}

func safeSnapshotKind(kind string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(kind) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' {
			b.WriteRune(r)
		}
	}
	if b.Len() == 0 {
		return "snapshot"
	}
	return b.String()
}

func (s *firewallStateStore) writeState(state firewallstate.State) error {
	if state.SchemaVersion != firewallstate.SchemaVersion {
		state.SchemaVersion = firewallstate.SchemaVersion
	}
	state.UpdatedAt = s.now().UTC()
	data, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return err
	}
	dir := filepath.Dir(s.statePath())
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return writeAgentFile(s.statePath(), append(data, '\n'), 0o600)
}

func writeAgentFile(path string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".saopanel-state-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Chmod(mode); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	handle, err := os.Open(dir)
	if err != nil {
		return err
	}
	if err := handle.Sync(); err != nil {
		_ = handle.Close()
		return err
	}
	return handle.Close()
}

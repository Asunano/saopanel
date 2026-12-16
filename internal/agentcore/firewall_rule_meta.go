package agentcore

// The panel-owned per-rule metadata store: <agentRoot>/state/firewall/rules.json
// 0600, written atomically (temp + fsync + rename) by writeAgentFile. It keeps
// the note, created/updated time, group and last observed status for a managed
// marker. A corrupt file is an honest error the caller turns into a warning; it
// is never silently overwritten.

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

const firewallRuleMetaMaxBytes = 512 << 10

type firewallRuleMetaStore struct {
	root string
	now  func() time.Time
	mu   sync.Mutex
}

func newFirewallRuleMetaStore(root string, now func() time.Time) *firewallRuleMetaStore {
	if strings.TrimSpace(root) == "" {
		root = paths.Root()
	}
	if now == nil {
		now = time.Now
	}
	return &firewallRuleMetaStore{root: filepath.Clean(root), now: now}
}

func (s *firewallRuleMetaStore) rulesPath() string {
	return filepath.Join(s.root, "state", "firewall", "rules.json")
}

// Load reads and normalizes the document. A missing file is an empty document;
// an unreadable or invalid one is an error.
func (s *firewallRuleMetaStore) Load() (firewallstate.RuleDoc, error) {
	now := s.now().UTC()
	raw, err := os.ReadFile(s.rulesPath())
	if errors.Is(err, os.ErrNotExist) {
		return firewallstate.DefaultRuleDoc(now), nil
	}
	if err != nil {
		return firewallstate.DefaultRuleDoc(now), err
	}
	if len(raw) > firewallRuleMetaMaxBytes {
		return firewallstate.DefaultRuleDoc(now), errors.New("firewall rule metadata is too large")
	}
	var in firewallstate.RuleDoc
	if err := json.Unmarshal(raw, &in); err != nil {
		return firewallstate.DefaultRuleDoc(now), fmt.Errorf("firewall rule metadata is not valid JSON: %w", err)
	}
	return firewallstate.NormalizeRuleDoc(in, now), nil
}

// Index projects the document for the read paths. An unreadable file is an
// empty map: a broken metadata file must not take the inventory with it.
func (s *firewallRuleMetaStore) Index() map[string]firewallstate.RuleMeta {
	doc, err := s.Load()
	if err != nil {
		return map[string]firewallstate.RuleMeta{}
	}
	return doc.Index()
}

// Upsert records one marker after a successful host write. A corrupt document
// is reported instead of replaced.
func (s *firewallRuleMetaStore) Upsert(meta firewallstate.RuleMeta) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now().UTC()
	doc, err := s.Load()
	if err != nil {
		return err
	}
	if !firewallstate.UpsertRule(&doc, meta, now) {
		return fmt.Errorf("firewall rule metadata: invalid marker %q", meta.Marker)
	}
	return s.write(doc)
}

// Remove drops one marker after its host rules are gone. A missing record is
// not a failure: the host marker is the source of truth.
func (s *firewallRuleMetaStore) Remove(marker string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	doc, err := s.Load()
	if err != nil {
		return err
	}
	if !firewallstate.RemoveRule(&doc, marker) {
		return nil
	}
	doc.UpdatedAt = s.now().UTC()
	return s.write(doc)
}

// RecordStatuses stores the statuses one fresh scan observed. Only changed
// records are written, so a stable host does not rewrite the file on every
// inventory read.
func (s *firewallRuleMetaStore) RecordStatuses(statuses map[string]string) error {
	if len(statuses) == 0 {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now().UTC()
	doc, err := s.Load()
	if err != nil {
		return err
	}
	changed := false
	for marker, status := range statuses {
		if firewallstate.SetRuleStatus(&doc, marker, status, now) {
			changed = true
		}
	}
	if !changed {
		return nil
	}
	return s.write(doc)
}

func (s *firewallRuleMetaStore) write(doc firewallstate.RuleDoc) error {
	doc.SchemaVersion = firewallstate.RuleSchemaVersion
	if doc.UpdatedAt.IsZero() {
		doc.UpdatedAt = s.now().UTC()
	}
	if doc.Rules == nil {
		doc.Rules = []firewallstate.RuleMeta{}
	}
	data, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	dir := filepath.Dir(s.rulesPath())
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return writeAgentFile(s.rulesPath(), append(data, '\n'), 0o600)
}

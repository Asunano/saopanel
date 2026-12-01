package selfbackup

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// create is the one backup transaction: VACUUM INTO a temp file, verify it,
// hash it, then publish the final name and metadata. A crash at any earlier
// point leaves the previous snapshots intact.
func (s *Service) create(ctx context.Context) (Backup, error) {
	if s.db == nil {
		return Backup{}, fmt.Errorf("database handle is not available")
	}
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return Backup{}, err
	}
	now := s.now()
	final := filepath.Join(s.dir, "panel-"+now.Format("20060102-150405")+".db")
	final = uniqueBackupName(final)
	tmp := final + ".tmp"
	_ = os.Remove(tmp)
	if _, err := s.db.ExecContext(ctx, "VACUUM INTO "+quoteSQL(tmp)); err != nil {
		return Backup{}, fmt.Errorf("vacuum into %s: %w", tmp, err)
	}
	if err := integrityCheck(tmp); err != nil {
		_ = os.Remove(tmp)
		return Backup{}, err
	}
	sum, size, err := sha256File(tmp)
	if err != nil {
		_ = os.Remove(tmp)
		return Backup{}, err
	}
	if err := os.Rename(tmp, final); err != nil {
		_ = os.Remove(tmp)
		return Backup{}, err
	}
	// VACUUM INTO creates the file with the process umask (often 0644). A
	// database backup contains secrets (sessions, encrypted provider keys), so
	// tighten it before the manifest is published.
	if err := os.Chmod(final, 0o600); err != nil {
		removeBackup(final)
		return Backup{}, err
	}
	m, err := s.publishArtifacts(ctx, final, sum, size, now)
	if err != nil {
		removeBackup(final)
		return Backup{}, err
	}
	return Backup{
		Name: filepath.Base(final), Path: final, Size: size, SHA256: sum,
		CreatedAt: now, Schema: m.Schema, Version: s.version, Commit: s.commit,
		Integrity: "ok", AuthKeySHA256: m.AuthKeySHA256,
	}, nil
}

// publishArtifacts writes the sidecars only after the database file itself is
// verified and renamed. Any failure here removes the whole snapshot: a .db
// without a manifest must never appear in the list.
func (s *Service) publishArtifacts(ctx context.Context, final, sum string, size int64, now time.Time) (Manifest, error) {
	m := Manifest{
		File: filepath.Base(final), Version: s.version, Commit: s.commit,
		Schema: s.schema(ctx), CreatedAt: now, Size: size, SHA256: sum,
		Integrity: "ok",
	}
	if err := s.copyAuthKey(final, &m); err != nil {
		s.log.Warn("panel backup: auth key not copied", "err", err)
	}
	if err := s.copyPanelConfig(final, &m); err != nil {
		return Manifest{}, err
	}
	if err := writeText(final+".sha256", sum+"  "+filepath.Base(final)+"\n"); err != nil {
		return Manifest{}, err
	}
	if err := writeJSON(final+".json", m); err != nil {
		return Manifest{}, err
	}
	s.prune()
	return m, nil
}

// removeBackup drops every artifact of a snapshot that failed before the
// manifest was published. A .db without a sidecar must not appear in the list.
func removeBackup(final string) {
	for _, suffix := range []string{"", ".sha256", ".json", ".auth.key", ".panel.yaml"} {
		_ = os.Remove(final + suffix)
	}
}

// configPathForDB derives <root>/etc/panel.yaml from the documented
// <root>/state/saopanel.db layout. An explicit ConfigPath wins; a non-standard
// database location simply yields no config copy.
func configPathForDB(dbPath string) string {
	state := filepath.Dir(filepath.Clean(dbPath))
	if filepath.Base(state) != "state" {
		return ""
	}
	return filepath.Join(filepath.Dir(state), "etc", "panel.yaml")
}

func (s *Service) schema(ctx context.Context) string {
	var v string
	err := s.db.QueryRowContext(ctx,
		`SELECT version FROM schema_migrations ORDER BY version DESC LIMIT 1`).Scan(&v)
	if err != nil {
		return "unknown"
	}
	return v
}

// copyAuthKey puts the TOTP key beside the database. Losing it makes an
// enabled second factor unverifiable, which is a data-loss event even when the
// SQLite rows survive.
func (s *Service) copyAuthKey(dbPath string, m *Manifest) error {
	if s.authKeyPath == "" {
		return nil
	}
	raw, err := os.ReadFile(s.authKeyPath)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	dst := dbPath + ".auth.key"
	if err := writeBytes(dst, raw, 0o600); err != nil {
		return err
	}
	sum := sha256.Sum256(raw)
	m.AuthKeyFile = filepath.Base(dst)
	m.AuthKeySHA256 = hex.EncodeToString(sum[:])
	return nil
}

// copyPanelConfig puts panel.yaml beside the database. The config is part of
// the recovery contract: a database restored under a different port, entrance
// path or allowlist is not the panel the operator backed up.
func (s *Service) copyPanelConfig(dbPath string, m *Manifest) error {
	if s.configPath == "" {
		return nil
	}
	raw, err := os.ReadFile(s.configPath)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	dst := dbPath + ".panel.yaml"
	if err := writeBytes(dst, raw, 0o600); err != nil {
		return err
	}
	sum := sha256.Sum256(raw)
	m.ConfigFile = filepath.Base(dst)
	m.ConfigSHA256 = hex.EncodeToString(sum[:])
	return nil
}

func (s *Service) prune() {
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return
	}
	var names []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasPrefix(e.Name(), "panel-") && strings.HasSuffix(e.Name(), ".db") {
			names = append(names, e.Name())
		}
	}
	sort.Sort(sort.Reverse(sort.StringSlice(names)))
	for i, name := range names {
		if i < s.keep {
			continue
		}
		base := filepath.Join(s.dir, name)
		for _, suffix := range []string{"", ".sha256", ".json", ".auth.key", ".panel.yaml"} {
			_ = os.Remove(base + suffix)
		}
	}
}

func integrityCheck(path string) error {
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(path)+"?mode=ro&_pragma=query_only(1)")
	if err != nil {
		return err
	}
	defer db.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var out string
	if err := db.QueryRowContext(ctx, "PRAGMA integrity_check").Scan(&out); err != nil {
		return fmt.Errorf("integrity_check %s: %w", path, err)
	}
	if strings.TrimSpace(out) != "ok" {
		return fmt.Errorf("integrity_check %s: %s", path, out)
	}
	return nil
}

func sha256File(path string) (string, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

func uniqueBackupName(base string) string {
	if _, err := os.Stat(base); errors.Is(err, os.ErrNotExist) {
		return base
	}
	for i := 1; i < 100; i++ {
		name := strings.TrimSuffix(base, ".db") + fmt.Sprintf("-%d.db", i)
		if _, err := os.Stat(name); errors.Is(err, os.ErrNotExist) {
			return name
		}
	}
	return base
}

// quoteSQL renders a path as a SQLite string literal. The path is generated by
// this package, but the escaping is still explicit: a path is data, not SQL.
func quoteSQL(v string) string {
	return "'" + strings.ReplaceAll(v, "'", "''") + "'"
}

func writeText(path, body string) error {
	return writeBytes(path, []byte(body), 0o600)
}

func writeJSON(path string, v any) error {
	raw, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return writeBytes(path, append(raw, '\n'), 0o600)
}

func writeBytes(path string, body []byte, mode os.FileMode) error {
	tmp := path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	if _, err := f.Write(body); err != nil {
		f.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		// Windows cannot rename over an existing file. The callers that
		// replace a file (the auth key during restore) have already copied the
		// old value aside, so removing the target here is the atomic-enough
		// fallback for this platform.
		if removeErr := os.Remove(path); removeErr == nil {
			err = os.Rename(tmp, path)
		}
		if err != nil {
			_ = os.Remove(tmp)
			return err
		}
	}
	return nil
}

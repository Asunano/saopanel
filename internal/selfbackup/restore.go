package selfbackup

import (
	"bufio"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"saopanel/migrations"
)

// RestoreOptions is the CLI contract. Every field is explicit so a test can
// run the real restore path without a terminal.
type RestoreOptions struct {
	From        string
	Recover     bool
	Force       bool
	Yes         bool
	DBPath      string
	StateDir    string
	BackupDir   string
	AuthKeyPath string
	ConfigPath  string
	Prompt      io.Writer
	Input       io.Reader
	Now         func() time.Time
}

// RestoreResult reports what changed, including the safety copies that make a
// failed restore reversible.
type RestoreResult struct {
	Source     string    `json:"source"`
	Schema     string    `json:"schema"`
	Bytes      int64     `json:"bytes"`
	Safety     string    `json:"safety,omitempty"`
	SafetyKey  string    `json:"safety_key,omitempty"`
	SafetyCfg  string    `json:"safety_config,omitempty"`
	RestoredAt time.Time `json:"restored_at"`
	AuthKey    bool      `json:"auth_key_restored"`
	Config     bool      `json:"config_restored"`
}

// Restore validates a backup and replaces the live database. It never creates
// an empty database: a missing source, a bad hash, a failed integrity check or
// an unknown migration all stop before the live file is touched.
func Restore(ctx context.Context, o RestoreOptions) (RestoreResult, error) {
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Prompt == nil {
		o.Prompt = os.Stderr
	}
	if o.Input == nil {
		o.Input = os.Stdin
	}
	src, err := selectSource(o)
	if err != nil {
		return RestoreResult{}, err
	}
	manifest, size, err := validateBackup(src)
	if err != nil {
		return RestoreResult{}, err
	}
	if Running(o.StateDir) && !o.Force {
		return RestoreResult{}, fmt.Errorf("panel is running; stop saopanel first or pass --force")
	}
	if o.Recover && fileExists(o.DBPath) && currentHealthy(o.DBPath) {
		return RestoreResult{}, fmt.Errorf("current database is healthy; --recover refuses to overwrite it")
	}
	if !o.Yes {
		if err := confirm(o, src); err != nil {
			return RestoreResult{}, err
		}
	}
	result := RestoreResult{Source: src, Schema: manifest.Schema, Bytes: size, RestoredAt: o.Now()}
	if err := replaceDatabase(ctx, o, src, &result); err != nil {
		return RestoreResult{}, err
	}
	if err := restoreAuthKey(o, src, &result); err != nil {
		return result, err
	}
	if err := restorePanelConfig(o, src, &result); err != nil {
		return result, err
	}
	return result, nil
}

func selectSource(o RestoreOptions) (string, error) {
	if o.From != "" {
		path := filepath.Clean(o.From)
		info, err := os.Stat(path)
		if err != nil {
			return "", err
		}
		if !info.Mode().IsRegular() {
			return "", fmt.Errorf("%s is not a regular file", path)
		}
		return path, nil
	}
	if !o.Recover {
		return "", fmt.Errorf("restore needs --from <file> (or --recover to use the newest valid backup)")
	}
	svc, err := New(Options{DBPath: o.DBPath, Dir: o.BackupDir, Keep: 7})
	if err != nil {
		return "", err
	}
	list, err := svc.List()
	if err != nil {
		return "", err
	}
	for _, b := range list {
		if _, _, err := validateBackup(b.Path); err == nil {
			return b.Path, nil
		}
	}
	return "", fmt.Errorf("no valid backup in %s; refusing to create an empty database", o.BackupDir)
}

func validateBackup(path string) (Manifest, int64, error) {
	raw, err := os.ReadFile(path + ".json")
	if err != nil {
		return Manifest{}, 0, fmt.Errorf("backup manifest missing: %w", err)
	}
	var m Manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return Manifest{}, 0, fmt.Errorf("backup manifest: %w", err)
	}
	if m.File != "" && filepath.Base(path) != m.File {
		return Manifest{}, 0, fmt.Errorf("manifest names %q, not %q", m.File, filepath.Base(path))
	}
	if err := verifySidecar(path, m.SHA256); err != nil {
		return Manifest{}, 0, err
	}
	if err := verifyAuthKey(path, m); err != nil {
		return Manifest{}, 0, err
	}
	if err := verifyConfig(path, m); err != nil {
		return Manifest{}, 0, err
	}
	if err := integrityCheck(path); err != nil {
		return Manifest{}, 0, err
	}
	if err := schemaCompatible(path); err != nil {
		return Manifest{}, 0, err
	}
	info, err := os.Stat(path)
	if err != nil {
		return Manifest{}, 0, err
	}
	return m, info.Size(), nil
}

func verifyAuthKey(path string, m Manifest) error {
	if m.AuthKeySHA256 == "" {
		return nil
	}
	keyPath := path + ".auth.key"
	sum, _, err := sha256File(keyPath)
	if err != nil {
		return fmt.Errorf("backup manifest names an auth key that is missing: %w", err)
	}
	if !strings.EqualFold(sum, m.AuthKeySHA256) {
		return fmt.Errorf("auth key sha256 mismatch")
	}
	return nil
}

func verifyConfig(path string, m Manifest) error {
	if m.ConfigSHA256 == "" {
		return nil
	}
	cfgPath := path + ".panel.yaml"
	sum, _, err := sha256File(cfgPath)
	if err != nil {
		return fmt.Errorf("backup manifest names a panel config that is missing: %w", err)
	}
	if !strings.EqualFold(sum, m.ConfigSHA256) {
		return fmt.Errorf("panel config sha256 mismatch")
	}
	return nil
}

func verifySidecar(path, want string) error {
	raw, err := os.ReadFile(path + ".sha256")
	if err != nil {
		return fmt.Errorf("sha256 sidecar missing: %w", err)
	}
	fields := strings.Fields(string(raw))
	if len(fields) == 0 {
		return fmt.Errorf("sha256 sidecar is empty")
	}
	got, _, err := sha256File(path)
	if err != nil {
		return err
	}
	if !strings.EqualFold(fields[0], got) || (want != "" && !strings.EqualFold(want, got)) {
		return fmt.Errorf("sha256 mismatch for %s", filepath.Base(path))
	}
	return nil
}

func schemaCompatible(path string) error {
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(path)+"?mode=ro&_pragma=query_only(1)")
	if err != nil {
		return err
	}
	defer db.Close()
	var n int
	if err := db.QueryRow(
		`SELECT COUNT(1) FROM sqlite_master WHERE type='table' AND name='schema_migrations'`).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		return fmt.Errorf("backup has no schema_migrations table")
	}
	known, err := migrations.List()
	if err != nil {
		return err
	}
	allowed := make(map[string]bool, len(known))
	for _, name := range known {
		allowed[name] = true
	}
	rows, err := db.Query(`SELECT version FROM schema_migrations`)
	if err != nil {
		return err
	}
	defer rows.Close()
	applied := 0
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return err
		}
		if !allowed[name] {
			return fmt.Errorf("backup contains migration %q this binary does not know (newer release?)", name)
		}
		applied++
	}
	if applied == 0 {
		return fmt.Errorf("backup records no applied migrations")
	}
	return rows.Err()
}

func currentHealthy(path string) bool {
	if !fileExists(path) {
		return false
	}
	return integrityCheck(path) == nil
}

func confirm(o RestoreOptions, src string) error {
	fmt.Fprintf(o.Prompt, "Replace %s with %s? Type yes to continue: ", o.DBPath, src)
	line, err := bufio.NewReader(o.Input).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	line = strings.ToLower(strings.TrimSpace(line))
	if line != "yes" && line != "y" {
		return fmt.Errorf("restore cancelled")
	}
	return nil
}

package database

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"
	"saopanel/internal/paths"
)

// Database DSNs are panel-owned credential files, like the agent token and
// the AI provider key. They are never user files: no snapshot or approval can
// apply to them. Keeping the file mutations here gives lint-arch one narrow
// credential-store exemption instead of weakening the module as a whole.

func (m *Module) stageSecret(id, dsn string) (string, string, error) {
	final, err := m.secretPath(id)
	if err != nil {
		return "", "", err
	}
	return m.stageSecretAt(final, id, "dsn", dsn)
}

func (m *Module) stageAdminSecret(id, dsn string) (string, string, error) {
	final, err := m.adminSecretPath(id)
	if err != nil {
		return "", "", err
	}
	return m.stageSecretAt(final, id, "admin.dsn", dsn)
}

func (m *Module) stageSecretAt(final, id, suffix, dsn string) (string, string, error) {
	dir := filepath.Dir(final)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", "", coded(CodeSecretCleanup, "cannot create database secret directory")
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return "", "", coded(CodeSecretCleanup, "cannot secure database secret directory")
	}
	tmp, err := os.CreateTemp(dir, "."+id+"."+suffix+"-*")
	if err != nil {
		return "", "", coded(CodeSecretCleanup, "cannot create database secret file")
	}
	tmpName := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}
	if err := tmp.Chmod(0o600); err != nil {
		cleanup()
		return "", "", coded(CodeSecretCleanup, "cannot secure database secret file")
	}
	if _, err := tmp.WriteString(dsn); err != nil {
		cleanup()
		return "", "", coded(CodeSecretCleanup, "cannot write database secret file")
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return "", "", coded(CodeSecretCleanup, "cannot close database secret file")
	}
	return tmpName, final, nil
}

func (m *Module) discardSecret(tmp string) {
	if tmp != "" {
		_ = os.Remove(tmp)
	}
}

// discardPanelTemp removes a panel-owned temporary file: a one-job password,
// an uploaded import or a pre-restore safety copy. These live under the panel
// data dir and never describe a user file, so they stay in this one mutation
// file rather than going through the site write pipeline.
func discardPanelTemp(path string) {
	if path != "" {
		_ = os.Remove(path)
	}
}

func renameSecret(tmp, final string) error {
	if err := os.Rename(tmp, final); err != nil {
		return coded(CodeSecretCleanup, "cannot store database secret")
	}
	return nil
}

// stageJobPassword writes a one-job password file under tmp/db-jobs. The job
// child deletes it after use; it is never part of the database registry.
func (m *Module) stageJobPassword(name, password string) (string, error) {
	if strings.TrimSpace(m.deps.DataDir) == "" {
		return "", coded(CodeSecretCleanup, "cannot create database job secret")
	}
	dir := filepath.Join(paths.Under(m.deps.DataDir).Work(), "db-jobs")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", coded(CodeSecretCleanup, "cannot create database job secret directory")
	}
	final := filepath.Join(dir, name+".pass")
	tmp, final, err := m.stageSecretAt(final, name, "pass", password)
	if err != nil {
		return "", err
	}
	if err := renameSecret(tmp, final); err != nil {
		return "", err
	}
	return final, nil
}

// sweepJobSecrets removes password files left behind by a submit that never
// reached a child (queue shutdown, canceled job). Live jobs read and remove
// their own file, so anything older than a day is an orphan.
func (m *Module) sweepJobSecrets(now time.Time) {
	if strings.TrimSpace(m.deps.DataDir) == "" {
		return
	}
	dir := filepath.Join(m.deps.DataDir, "tmp", "db-jobs")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	cutoff := now.Add(-24 * time.Hour)
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		info, err := e.Info()
		if err != nil || !info.Mode().IsRegular() || !info.ModTime().Before(cutoff) {
			continue
		}
		_ = os.Remove(filepath.Join(dir, e.Name()))
	}
}

func (m *Module) readSecret(id string) (string, error) {
	path, err := m.secretPath(id)
	if err != nil {
		return "", err
	}
	return readSecretFile(path)
}

func (m *Module) readAdminSecret(id string) (string, error) {
	path, err := m.adminSecretPath(id)
	if err != nil {
		return "", err
	}
	return readSecretFile(path)
}

func readSecretFile(path string) (string, error) {
	info, err := os.Stat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", coded(CodeSecretMissing, "database secret is missing")
		}
		return "", coded(CodeSecretMissing, "database secret cannot be read")
	}
	if !info.Mode().IsRegular() {
		return "", coded(CodeSecretMissing, "database secret is not a regular file")
	}
	if info.Mode().Perm()&0o077 != 0 {
		return "", coded(CodeSecretMissing, "database secret permissions are too broad")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", coded(CodeSecretMissing, "database secret cannot be read")
	}
	dsn := strings.TrimSpace(string(raw))
	if dsn == "" || strings.ContainsRune(dsn, 0) {
		return "", coded(CodeSecretMissing, "database secret is empty or invalid")
	}
	return dsn, nil
}

func (m *Module) removeSecret(id string) error {
	path, err := m.secretPath(id)
	if err != nil {
		return err
	}
	return removeSecretFile(path)
}

func (m *Module) removeAdminSecret(id string) error {
	path, err := m.adminSecretPath(id)
	if err != nil {
		return err
	}
	return removeSecretFile(path)
}

func removeSecretFile(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return coded(CodeSecretCleanup, "cannot remove database secret")
	}
	return nil
}

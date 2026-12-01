package database

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"saopanel/internal/paths"
)

var serverBackupNameRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)

func (m *Module) serverBackupTarget(ctx context.Context, id, database string, writable bool) (Server, string, error) {
	if err := requireAdmin(ctx); err != nil {
		return Server{}, "", err
	}
	srv, err := m.GetServer(ctx, id)
	if err != nil {
		return Server{}, "", err
	}
	if err := requireServerEngine(srv.Engine); err != nil {
		return Server{}, "", err
	}
	if writable {
		if err := requireServerWritable(srv); err != nil {
			return Server{}, "", err
		}
	}
	dbName, err := serverBackupDatabase(srv, database)
	if err != nil {
		return Server{}, "", err
	}
	return srv, dbName, nil
}

func serverBackupDatabase(srv Server, raw string) (string, error) {
	name := strings.TrimSpace(raw)
	if err := validateCatalogName(srv.Engine, name); err != nil {
		return "", err
	}
	if systemDatabase(srv.Engine, name) {
		return "", coded(CodeCatalogInvalid, "system databases cannot be backed up through this API")
	}
	return name, nil
}

func (m *Module) requireServerDatabase(ctx context.Context, srv Server, name string) error {
	_, err := m.servers.GetDatabase(ctx, serverDatabaseID(srv.ID, name))
	return err
}

func (m *Module) serverBackupDir(serverID, database string) (string, error) {
	if !sourceID.MatchString(serverID) {
		return "", coded(CodePathInvalid, "invalid database server id")
	}
	if strings.TrimSpace(m.deps.DataDir) == "" {
		return "", coded(CodeNoStore, "this panel has no backup directory")
	}
	root := paths.Under(m.deps.DataDir).DatabaseBackups(serverID)
	dir := filepath.Join(root, database)
	if !within(root, dir) {
		return "", coded(CodeBackupInvalid, "database backup directory escapes its root")
	}
	return dir, nil
}

func (m *Module) serverBackupPath(serverID, database, name string) (string, error) {
	if err := validateServerBackupName(name); err != nil {
		return "", err
	}
	dir, err := m.serverBackupDir(serverID, database)
	if err != nil {
		return "", err
	}
	path := filepath.Join(dir, name)
	if !within(dir, path) {
		return "", coded(CodeBackupInvalid, "backup path escapes its directory")
	}
	return path, nil
}

func validateServerBackupName(name string) error {
	if !serverBackupNameRE.MatchString(name) || strings.Contains(name, "..") ||
		strings.HasSuffix(strings.ToLower(name), ".tmp") {
		return coded(CodeBackupInvalid, "invalid backup name")
	}
	return nil
}

func serverBackupName(now time.Time, requested string) (string, error) {
	if requested != "" {
		if err := validateServerBackupName(requested); err != nil {
			return "", err
		}
		return requested, nil
	}
	var suffix [5]byte
	if _, err := rand.Read(suffix[:]); err != nil {
		return "", coded(CodeInternal, "cannot generate a backup name")
	}
	return "backup-" + now.UTC().Format("20060102T150405") + "-" +
		hex.EncodeToString(suffix[:]) + serverBackupExt, nil
}

func serverBackupJobKey(prefix, serverID, database, name string) string {
	sum := sha256.Sum256([]byte(serverID + "\x00" + database + "\x00" + name))
	return prefix + hex.EncodeToString(sum[:12])
}

func ensureServerBackupDir(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return coded(CodeBackupInvalid, "cannot create the database backup directory")
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return coded(CodeBackupInvalid, "cannot secure the database backup directory")
	}
	return nil
}

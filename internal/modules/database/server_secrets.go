package database

import (
	"strings"
)

const serverAdminSecretSuffix = ".server.admin.dsn"
const serverMonitorSecretSuffix = ".server.monitor.dsn"

// Server-level secrets are for adopted and read-only servers. A managed local
// server authenticates as the database's own saopanel account over a socket and
// never creates one of these files.
//
// stageServerAdminSecret keeps server credentials separate from the legacy
// source admin DSNs: an app id and a source id can be the same string.
func (m *Module) stageServerAdminSecret(id, dsn string) (string, string, error) {
	final, err := m.secretPathWithSuffix(id, serverAdminSecretSuffix)
	if err != nil {
		return "", "", err
	}
	return m.stageSecretAt(final, id, "server.admin.dsn", dsn)
}

func (m *Module) readServerAdminSecret(id string) (string, error) {
	path, err := m.secretPathWithSuffix(id, serverAdminSecretSuffix)
	if err != nil {
		return "", err
	}
	return readSecretFile(path)
}

func (m *Module) removeServerAdminSecret(id string) error {
	path, err := m.secretPathWithSuffix(id, serverAdminSecretSuffix)
	if err != nil {
		return err
	}
	return removeSecretFile(path)
}

// removeServerMonitorSecret clears the unused monitor DSN slot. A missing file
// is success, matching removeSecretFile's contract.
func (m *Module) removeServerMonitorSecret(id string) error {
	path, err := m.secretPathWithSuffix(id, serverMonitorSecretSuffix)
	if err != nil {
		return err
	}
	return removeSecretFile(path)
}

func (m *Module) ensureServerAdminSecret(id, dsn string) (string, error) {
	if _, err := m.readServerAdminSecret(id); err == nil {
		return serverSecretRef(id), nil
	}
	tmp, final, err := m.stageServerAdminSecret(id, dsn)
	if err != nil {
		return "", err
	}
	if err := renameSecret(tmp, final); err != nil {
		m.discardSecret(tmp)
		return "", err
	}
	return serverSecretRef(id), nil
}

func serverSecretRef(id string) string {
	return strings.TrimSpace(id) + serverAdminSecretSuffix
}

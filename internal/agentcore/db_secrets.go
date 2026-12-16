package agentcore

// P4d-2: the database DSN store. An adopted (or read-only) server authenticates
// with a credential the panel collected once; the registry row keeps only the
// file reference, never the credential itself.
//
// The store owns exactly one directory under the agent data root and one file
// per server id. It is a credential store like the agent token, not a user
// file: writes are atomic (temp file in the same directory, then rename) and
// the modes are fixed (directory 0700, file 0600). No caller can choose a path,
// and no error text carries the DSN.
//
// This file is the only writer of state/secrets/databases in the agent, and it
// owns the three server mutations that carry a DSN; the repository validates the
// reference it is given and publishes has_secret only.

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"

	"saopanel/internal/core/databaserepo"
	"saopanel/internal/paths"
	"saopanel/pkg/agentapi"
)

const (
	// databaseSecretSuffix is the file extension of one stored admin DSN.
	databaseSecretSuffix = ".dsn"
	// databaseSecretRoot is the reference prefix: a row stores
	// "state/secrets/databases/<id>.dsn", relative to the agent data root, so
	// the reference stays meaningful if the tree moves.
	databaseSecretRoot = "state/secrets/databases"
	// databaseDSNMaxBytes bounds one DSN; a longer value is a pasted file, not
	// a connection string.
	databaseDSNMaxBytes = 4096
	// codeDatabaseSecretUnavailable is the fail-closed answer of a node without
	// a data root: a DSN cannot be stored, so it is not silently dropped.
	codeDatabaseSecretUnavailable = "database_secret_unavailable"
	msgDatabaseSecretUnavailable  = "the agent data root is not configured on this node, so a database credential cannot be stored"
)

// databaseSecretErrID and databaseSecretErrDSN are request-shape failures: the
// handler maps them to 422 without ever echoing the value.
var (
	databaseSecretErrID  = errors.New("database secret: id is not a safe file name")
	databaseSecretErrDSN = errors.New("database secret: DSN is empty, longer than 4096 bytes or contains NUL")
)

// databaseSecrets is the per-server DSN directory. dir is absolute and derived
// from the data root; the reference a row stores is always relative.
type databaseSecrets struct {
	dir string
}

// newDatabaseSecrets wires the store. A node without a data root has none: the
// create/update routes then refuse a DSN rather than writing to a guessed tree.
func newDatabaseSecrets(root string) *databaseSecrets {
	root = strings.TrimSpace(root)
	if root == "" || !filepath.IsAbs(root) {
		return nil
	}
	return &databaseSecrets{dir: paths.Under(root).DatabaseSecrets()}
}

// Write stores one DSN atomically and returns the row reference
// "state/secrets/databases/<id>.dsn". An existing file is replaced whole; a
// failure leaves the previous file untouched and no temp file behind.
func (s *databaseSecrets) Write(id, dsn string) (string, error) {
	if s == nil || s.dir == "" {
		return "", errors.New("database secret: the agent data root is not configured")
	}
	if err := validateDatabaseSecretID(id); err != nil {
		return "", err
	}
	if err := validateDatabaseDSN(dsn); err != nil {
		return "", err
	}
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return "", fmt.Errorf("database secret: cannot create the secret directory: %w", err)
	}
	// MkdirAll keeps the mode of an existing directory; a 0755 leftover must be
	// closed before a credential lands in it.
	if err := os.Chmod(s.dir, 0o700); err != nil {
		return "", fmt.Errorf("database secret: cannot secure the secret directory: %w", err)
	}
	tmp, err := os.CreateTemp(s.dir, ".dsn-*")
	if err != nil {
		return "", fmt.Errorf("database secret: cannot create a temporary file: %w", err)
	}
	tmpName := tmp.Name()
	discard := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}
	if err := tmp.Chmod(0o600); err != nil {
		discard()
		return "", fmt.Errorf("database secret: cannot secure the temporary file: %w", err)
	}
	if _, err := tmp.WriteString(dsn); err != nil {
		discard()
		return "", fmt.Errorf("database secret: cannot write the temporary file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return "", fmt.Errorf("database secret: cannot close the temporary file: %w", err)
	}
	if err := os.Rename(tmpName, s.path(id)); err != nil {
		_ = os.Remove(tmpName)
		return "", fmt.Errorf("database secret: cannot replace the secret file: %w", err)
	}
	return databaseSecretRef(id), nil
}

// Remove deletes the stored DSN. A missing file is success: the row is gone
// either way, so there is nothing left to protect.
func (s *databaseSecrets) Remove(id string) error {
	if s == nil || s.dir == "" {
		return nil
	}
	if err := validateDatabaseSecretID(id); err != nil {
		return err
	}
	if err := os.Remove(s.path(id)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("database secret: cannot remove the secret file: %w", err)
	}
	return nil
}

// Has reports whether this server has a stored DSN.
func (s *databaseSecrets) Has(id string) bool {
	if s == nil || s.dir == "" || validateDatabaseSecretID(id) != nil {
		return false
	}
	info, err := os.Stat(s.path(id))
	return err == nil && info.Mode().IsRegular()
}

// DatabaseSecretRef is the relative reference a registry row stores. It names
// no absolute tree, so the row survives a moved data root unchanged.
func databaseSecretRef(id string) string {
	return path.Join(databaseSecretRoot, id+databaseSecretSuffix)
}

// path is the absolute location of one stored DSN; id must already be safe.
func (s *databaseSecrets) path(id string) string {
	return filepath.Join(s.dir, id+databaseSecretSuffix)
}

// validateDatabaseSecretID keeps one id to one file directly under the secret
// directory: no separator, no dot entry, no control character, and no longer
// than the registry's own id budget.
func validateDatabaseSecretID(id string) error {
	switch {
	case id == "":
		return databaseSecretErrID
	case len(id) > 64:
		return databaseSecretErrID
	case id == "." || id == "..":
		return databaseSecretErrID
	case strings.ContainsAny(id, " /\\\x00\r\n\t"):
		return databaseSecretErrID
	}
	for _, r := range id {
		if r < 0x20 || r == 0x7f {
			return databaseSecretErrID
		}
	}
	if strings.TrimSpace(id) != id {
		return databaseSecretErrID
	}
	return nil
}

// validateDatabaseDSN rejects a value that is not one connection string. The
// message never quotes the value: a DSN is the credential.
func validateDatabaseDSN(dsn string) error {
	if strings.TrimSpace(dsn) == "" || len(dsn) > databaseDSNMaxBytes {
		return databaseSecretErrDSN
	}
	if strings.ContainsRune(dsn, '\x00') {
		return databaseSecretErrDSN
	}
	return nil
}

// handleDatabaseServerCreate answers POST /v1/database/servers with 201,
// Location and the row's ETag. The repository owns the closed-set validation.
// A supplied DSN is staged first, so the row is only written with a reference
// to a file that already exists; a failed create removes that file again.
func (s *APIServer) handleDatabaseServerCreate(w http.ResponseWriter, r *http.Request, rid string) {
	var in agentapi.DatabaseServer
	if !decodeDatabaseBody(w, r, rid, &in, false) {
		return
	}
	id := strings.TrimSpace(in.ID)
	if id == "" {
		id = databaseServerIDPrefix + randomID()
	}
	def := databaseServerFromAPI(in, id)
	if in.DSN != "" {
		// A duplicate id must not overwrite the credential of the row that is
		// already registered: refuse before the secret file is touched.
		if _, err := s.dbrepo.GetServer(r.Context(), id); err == nil {
			writeAPIError(w, http.StatusConflict, codeAlreadyExists,
				"a database registry row with that id or name already exists", rid)
			return
		} else if !errors.Is(err, databaserepo.ErrNotFound) {
			s.writeDatabaseWriteError(w, rid, "check database server "+id,
				codeDatabaseServerNotFound, msgDatabaseServerNotFound, err)
			return
		}
		ref, ok := s.storeDatabaseSecret(w, rid, id, in.DSN)
		if !ok {
			return
		}
		def.SecretRef = ref
	}
	row, err := s.dbrepo.CreateServer(r.Context(), def)
	if err != nil {
		if def.SecretRef != "" {
			s.discardDatabaseSecret(rid, id)
		}
		s.writeDatabaseWriteError(w, rid, "create database server",
			codeDatabaseServerNotFound, msgDatabaseServerNotFound, err)
		return
	}
	w.Header().Set("Location", apiPathDatabaseServers+"/"+row.ID)
	w.Header().Set("ETag", row.ETag())
	writeAPIJSON(w, http.StatusCreated, agentapi.Envelope{
		OK: true, Data: apiDatabaseServer(row), RequestID: rid,
	})
}

// handleDatabaseServerUpdate answers PUT /v1/database/servers/{id}: If-Match is
// mandatory, a stale version is 409. A supplied DSN replaces the stored secret
// and its reference; an empty DSN carries the registered secret over, never
// clears it.
func (s *APIServer) handleDatabaseServerUpdate(w http.ResponseWriter, r *http.Request, rid, id string) {
	_, rv, ok := requireDatabaseIfMatch(w, r, rid, id, serverResource(id))
	if !ok {
		return
	}
	current, err := s.dbrepo.GetServer(r.Context(), id)
	if err != nil {
		s.writeDatabaseWriteError(w, rid, "get database server "+id,
			codeDatabaseServerNotFound, msgDatabaseServerNotFound, err)
		return
	}
	var in agentapi.DatabaseServer
	if !decodeDatabaseBody(w, r, rid, &in, false) {
		return
	}
	if in.ID != "" && strings.TrimSpace(in.ID) != id {
		writeDatabaseArgs(w, rid, "the id in the body must equal the id in the path")
		return
	}
	def := databaseServerFromAPI(in, id)
	if in.DSN != "" {
		// A stale PUT must not replace the credential of the row it failed to
		// update: check the version before the secret file is touched.
		if current.ResourceVersion != rv {
			writeAPIError(w, http.StatusConflict, codeVersionConflict,
				"the database registry changed since the version in this request", rid)
			return
		}
		ref, ok := s.storeDatabaseSecret(w, rid, id, in.DSN)
		if !ok {
			return
		}
		def.SecretRef = ref
	} else {
		def.SecretRef = current.SecretRef
	}
	row, err := s.dbrepo.UpdateServerWithVersion(r.Context(), def, rv)
	if err != nil {
		s.writeDatabaseWriteError(w, rid, "update database server "+id,
			codeDatabaseServerNotFound, msgDatabaseServerNotFound, err)
		return
	}
	w.Header().Set("ETag", row.ETag())
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{
		OK: true, Data: apiDatabaseServer(row), RequestID: rid,
	})
}

// handleDatabaseServerDelete answers DELETE /v1/database/servers/{id}: If-Match
// is mandatory, the answer an empty 204, and the gate required confirm=id. The
// row goes first; the stored DSN is removed afterwards, so a failed row delete
// can never destroy the credential of a server that is still registered.
func (s *APIServer) handleDatabaseServerDelete(w http.ResponseWriter, r *http.Request, rid, id string) {
	_, rv, ok := requireDatabaseIfMatch(w, r, rid, id, serverResource(id))
	if !ok {
		return
	}
	if err := s.dbrepo.DeleteServerWithVersion(r.Context(), id, rv); err != nil {
		s.writeDatabaseWriteError(w, rid, "delete database server "+id,
			codeDatabaseServerNotFound, msgDatabaseServerNotFound, err)
		return
	}
	s.discardDatabaseSecret(rid, id)
	w.WriteHeader(http.StatusNoContent)
}

// storeDatabaseSecret writes one admin DSN and answers the request itself on a
// failure. The error never repeats the value: a DSN is the credential.
func (s *APIServer) storeDatabaseSecret(w http.ResponseWriter,
	rid, id, dsn string) (string, bool) {
	if s.dbsecrets == nil {
		writeAPIError(w, http.StatusServiceUnavailable, codeDatabaseSecretUnavailable,
			msgDatabaseSecretUnavailable, rid)
		return "", false
	}
	ref, err := s.dbsecrets.Write(id, dsn)
	switch {
	case err == nil:
		return ref, true
	case errors.Is(err, databaseSecretErrID):
		writeDatabaseArgs(w, rid, "the id is not a safe database secret name")
	case errors.Is(err, databaseSecretErrDSN):
		writeDatabaseArgs(w, rid,
			"dsn must be non-empty, at most 4096 bytes and must not contain NUL")
	default:
		s.log.Error("agent api: store database secret failed", "id", id, "err", err)
		writeAPIError(w, http.StatusInternalServerError, "internal",
			"cannot store the database credential", rid)
	}
	return "", false
}

// discardDatabaseSecret removes a stored DSN, either as the rollback of a create
// that failed after the file was written or after a server row was deleted. The
// row change has already been decided, so a file failure is logged, not turned
// into a second response.
func (s *APIServer) discardDatabaseSecret(rid, id string) {
	if s.dbsecrets == nil {
		return
	}
	if err := s.dbsecrets.Remove(id); err != nil {
		s.log.Error("agent api: remove database secret failed", "id", id,
			"request_id", rid, "err", err)
	}
}

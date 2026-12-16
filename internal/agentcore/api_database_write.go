package agentcore

// P4d-3: database registry writes. Seven routes share four approval tools;
// If-Match guards server/schema changes and backups have approval + confirm.
// No credential is read or written here: db_secrets.go owns the DSN store.
import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"

	"saopanel/internal/core/databaserepo"
	"saopanel/internal/core/jobrepo"
	"saopanel/pkg/agentapi"
)

const (
	// The two id prefixes name rows this surface mints when the body leaves the
	// id out; a server id is part of every ETag of its children.
	databaseServerIDPrefix = "db_"
	databaseBackupIDPrefix = "bk_"
	// databaseBackupJobPriority is the manual tier of the node queue: a backup
	// click must not sort below an automatic snapshot. jobrepo has no named
	// priorities; this is the one place the number is explained.
	databaseBackupJobPriority = 2
	// databaseBackupRuntimeMaxSec is one dump's budget. A large schema can take
	// half an hour; the runner's 300s default would cut a normal dump off.
	databaseBackupRuntimeMaxSec = 1800
)

// runDatabaseWrite is runWrite with an explicit method, for the tool that serves
// both POST and PUT: method, idempotency, approval, handler.
func (s *APIServer) runDatabaseWrite(w http.ResponseWriter, r *http.Request,
	tool, method, rid string, handler apiWriteHandler) {
	if !requireWriteMethod(w, r, method, rid) {
		return
	}
	pending, ok := s.beginIdempotent(w, r, rid)
	if !ok {
		return
	}
	if !s.requireApproval(w, r, tool, rid) {
		s.abortIdempotent(context.Background(), pending)
		return
	}
	if pending == nil {
		handler(w, r, rid)
		return
	}
	cap := newIdemCapture()
	handler(cap, r, rid)
	s.finishIdempotent(w, cap, pending, rid)
}

// handleDatabaseCreate answers POST /v1/database/servers/{server_id}/databases
// with 201, Location and the schema's own ETag. The parent is resolved first (a
// schema row has no foreign key); the id defaults to "<server_id>:<name>".
func (s *APIServer) handleDatabaseCreate(w http.ResponseWriter, r *http.Request, rid, serverID string) {
	srv, err := s.dbrepo.GetServer(r.Context(), serverID)
	if err != nil {
		s.writeDatabaseWriteError(w, rid, "get database server "+serverID,
			codeDatabaseServerNotFound, msgDatabaseServerNotFound, err)
		return
	}
	var in agentapi.Database
	if !decodeDatabaseBody(w, r, rid, &in, false) {
		return
	}
	if in.ServerID != "" && strings.TrimSpace(in.ServerID) != serverID {
		writeDatabaseArgs(w, rid, "the server_id in the body must equal the server in the path")
		return
	}
	id := strings.TrimSpace(in.ID)
	if id == "" {
		id = serverID + ":" + strings.TrimSpace(in.Name)
	}
	if !s.createEngineSchema(w, r, rid, srv, id, in.Name) {
		return
	}
	row, err := s.dbrepo.CreateDatabase(r.Context(), databaseFromAPI(in, serverID, id))
	if err != nil {
		s.writeDatabaseWriteError(w, rid, "create database "+id,
			codeDatabaseNotFound, msgDatabaseNotFound, err)
		return
	}
	w.Header().Set("Location", apiPathDatabaseDatabases+"/"+row.ID)
	w.Header().Set("ETag", row.ETag())
	writeAPIJSON(w, http.StatusCreated, agentapi.Envelope{
		OK: true, Data: apiDatabase(row), RequestID: rid,
	})
}

// handleDatabaseDelete answers DELETE /v1/database/databases/{id}: If-Match is
// mandatory and names the parent server (§7.7 — a schema's own ETag is display
// only). The parent is read first, so a server that is gone answers 404.
func (s *APIServer) handleDatabaseDelete(w http.ResponseWriter, r *http.Request, rid, id string) {
	parentID, rv, ok := requireDatabaseIfMatch(w, r, rid, "", schemaResource(id))
	if !ok {
		return
	}
	row, err := s.dbrepo.GetDatabase(r.Context(), id)
	if err != nil {
		s.writeDatabaseWriteError(w, rid, "get database "+id,
			codeDatabaseNotFound, msgDatabaseNotFound, err)
		return
	}
	if parentID != row.ServerID {
		writeDatabaseArgs(w, rid, "If-Match names another database server")
		return
	}
	if !s.dropEngineSchema(w, r, rid, row) {
		return
	}
	if err := s.dbrepo.DeleteDatabaseWithVersion(r.Context(), id, row.ServerID, rv); err != nil {
		s.writeDatabaseWriteError(w, rid, "delete database "+id,
			codeDatabaseNotFound, msgDatabaseNotFound, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// databaseBackupAccepted is the 202 payload of a queued dump.
type databaseBackupAccepted struct {
	JobID    string `json:"job_id"`
	BackupID string `json:"backup_id"`
}

// databaseBackupLocks serializes the busy check and the insert per database.
var databaseBackupLocks = struct {
	mu sync.Mutex
	m  map[string]*sync.Mutex
}{m: make(map[string]*sync.Mutex)}

func lockDatabaseBackup(id string) func() {
	databaseBackupLocks.mu.Lock()
	mu, ok := databaseBackupLocks.m[id]
	if !ok {
		mu = &sync.Mutex{}
		databaseBackupLocks.m[id] = mu
	}
	databaseBackupLocks.mu.Unlock()
	mu.Lock()
	return mu.Unlock
}

// handleDatabaseBackupCreate answers POST /v1/database/databases/{id}/backups
// with 202, Location and {job_id,backup_id}. The row is queued with no path: the
// executor records the artifact. An active dump for the database is 409
// database_busy.
func (s *APIServer) handleDatabaseBackupCreate(w http.ResponseWriter, r *http.Request, rid, databaseID string) {
	stored, jobID, ok := s.queueSchemaDump(w, r, rid, databaseID)
	if !ok {
		return
	}
	w.Header().Set("Location", apiPathJobs+"/"+jobID)
	writeAPIJSON(w, http.StatusAccepted, agentapi.Envelope{
		OK: true, Data: databaseBackupAccepted{JobID: jobID, BackupID: stored.ID},
		RequestID: rid,
	})
}

// queueDatabaseBackup writes the queued row and its database_dump job, and
// removes the row again if the job cannot be created. The minted id is kept.
func (s *APIServer) queueDatabaseBackup(w http.ResponseWriter, r *http.Request, rid string,
	repo *jobrepo.Repo, row databaserepo.Database, in databaseBackupBody) (databaserepo.Backup, string, bool) {
	id := databaseBackupIDPrefix + randomID()
	name := strings.TrimSpace(in.Name)
	if name == "" {
		name = row.Name + "-" + s.now().UTC().Format("20060102-150405")
	}
	stored, err := s.dbrepo.CreateBackup(r.Context(), databaserepo.Backup{
		ID: id, DatabaseID: row.ID, Name: name, State: databaserepo.BackupQueued,
	})
	if err != nil {
		s.writeDatabaseWriteError(w, rid, "create database backup "+id,
			codeDatabaseBackupNotFound, msgDatabaseBackupNotFound, err)
		return databaserepo.Backup{}, "", false
	}
	spec, err := json.Marshal(databaseDumpSpec{
		BackupID: stored.ID, DatabaseID: stored.DatabaseID, Operation: databaseDumpOperation,
	})
	var job jobrepo.Job
	if err == nil {
		job, err = repo.Create(r.Context(), jobrepo.Job{
			ID: "job_" + randomID(), Kind: string(KindDatabaseDump), Target: stored.DatabaseID,
			Priority: databaseBackupJobPriority, RuntimeMax: databaseBackupRuntimeMaxSec,
			SpecJSON: string(spec),
		})
	}
	if err != nil {
		s.log.Error("agent api: queue database dump job", "backup", id, "rid", rid, "err", err)
		if delErr := s.dbrepo.DeleteBackup(context.WithoutCancel(r.Context()), id); delErr != nil {
			s.log.Warn("agent api: remove backup after a failed queue", "backup", id, "err", delErr)
		}
		writeAPIError(w, http.StatusInternalServerError, "internal",
			"cannot queue the database backup job", rid)
		return databaserepo.Backup{}, "", false
	}
	return stored, job.ID, true
}

// handleDatabaseBackupDelete answers DELETE /v1/database/backups/{id} with 204.
// The archive stays: a file that outlives its row is the recoverable order.
func (s *APIServer) handleDatabaseBackupDelete(w http.ResponseWriter, r *http.Request, rid, id string) {
	if err := s.dbrepo.DeleteBackup(r.Context(), id); err != nil {
		s.writeDatabaseWriteError(w, rid, "delete database backup "+id,
			codeDatabaseBackupNotFound, msgDatabaseBackupNotFound, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// databaseBackupBody is the request of one queued dump: an optional display name.
// Id, path and state are server-owned; size and hash belong to the dump job.
type databaseBackupBody struct {
	Name string `json:"name"`
}

// decodeDatabaseBody reads one bounded JSON body. With emptyOK an absent body
// decodes as the zero value, which is what an all-optional request means.
func decodeDatabaseBody(w http.ResponseWriter, r *http.Request, rid string, dst any, emptyOK bool) bool {
	if r.Body == nil {
		if emptyOK {
			return true
		}
		writeDatabaseArgs(w, rid, "a JSON body is required")
		return false
	}
	r.Body = http.MaxBytesReader(w, r.Body, fileJSONBodyMaxBytes)
	if err := json.NewDecoder(r.Body).Decode(dst); err != nil {
		if emptyOK && errors.Is(err, io.EOF) {
			return true
		}
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writePayloadTooLarge(w, rid, "database request body exceeds the 64 KiB limit")
			return false
		}
		writeDatabaseArgs(w, rid, "request body is not a valid JSON object")
		return false
	}
	return true
}

// databaseServerFromAPI maps the wire body onto the repository row; the
// projection cannot carry secret_ref or an ownership column.
func databaseServerFromAPI(in agentapi.DatabaseServer, id string) databaserepo.Server {
	return databaserepo.Server{
		ID:             id,
		Engine:         databaserepo.Engine(strings.TrimSpace(in.Engine)),
		Name:           in.Name,
		Listen:         in.Listen,
		ManagementMode: databaserepo.ManagementMode(strings.TrimSpace(in.ManagementMode)),
		Version:        in.Version,
	}
}

// databaseFromAPI maps the schema body onto the repository row; the version is
// repository-owned (a fresh row is always 1).
func databaseFromAPI(in agentapi.Database, serverID, id string) databaserepo.Database {
	return databaserepo.Database{
		ID: id, ServerID: serverID, Name: in.Name,
		Charset: in.Charset, Purpose: in.Purpose,
	}
}

// requireDatabaseIfMatch enforces §7.2 for a registry write: exactly one strong
// server ETag `"db:<server_id>:<resource_version>"`. wantID, when non-empty, must
// be the id the header names; another server's ETag is 422, not "no precondition".
func requireDatabaseIfMatch(w http.ResponseWriter, r *http.Request, rid, wantID, resource string) (string, int, bool) {
	values := r.Header.Values("If-Match")
	if len(values) > 1 {
		writeDatabaseArgs(w, rid, "If-Match must be a single header")
		return "", 0, false
	}
	raw := ""
	if len(values) == 1 {
		raw = strings.TrimSpace(values[0])
	}
	if raw == "" {
		writeAPIErrorDetails(w, http.StatusPreconditionRequired, codePreconditionRequired,
			"this write must carry If-Match", rid,
			map[string]any{"resource": resource, "method": r.Method})
		return "", 0, false
	}
	serverID, rv, ok := parseDatabaseServerETag(raw)
	if !ok {
		writeDatabaseArgs(w, rid, `If-Match must be one strong database ETag such as "db:pg-main:1"`)
		return "", 0, false
	}
	if wantID != "" && serverID != wantID {
		writeDatabaseArgs(w, rid, "If-Match names another resource")
		return "", 0, false
	}
	return serverID, rv, true
}

// parseDatabaseServerETag splits one quoted server ETag into its id and version.
// The version must be canonical: "07" or "+7" must not silently become 7 here.
func parseDatabaseServerETag(raw string) (string, int, bool) {
	v := strings.TrimSpace(raw)
	if len(v) < 2 || v[0] != '"' || v[len(v)-1] != '"' {
		return "", 0, false
	}
	rest, ok := strings.CutPrefix(v[1:len(v)-1], "db:")
	if !ok {
		return "", 0, false
	}
	i := strings.LastIndex(rest, ":")
	if i <= 0 {
		return "", 0, false
	}
	id, version := rest[:i], rest[i+1:]
	if len(id) > 64 || strings.ContainsAny(id, " \t\r\n/\\\"") {
		return "", 0, false
	}
	rv, err := strconv.Atoi(version)
	if err != nil || rv <= 0 || strconv.Itoa(rv) != version {
		return "", 0, false
	}
	return id, rv, true
}

// serverResource and schemaResource are the details.resource values of a failed
// precondition: the contract names the kind, not only the id (§5.4).
func serverResource(id string) string { return "db:" + id }
func schemaResource(id string) string { return "database:" + id }

// writeDatabaseArgs answers the shared 422 args_invalid.
func writeDatabaseArgs(w http.ResponseWriter, rid, msg string) {
	writeAPIError(w, http.StatusUnprocessableEntity, codeArgsInvalid, msg, rid)
}

// writeDatabaseWriteError maps the repository's typed failures; a validation
// failure names the field with the repository's own text (never SQL or a secret).
func (s *APIServer) writeDatabaseWriteError(w http.ResponseWriter, rid, what, notFoundCode, notFoundMsg string, err error) {
	switch {
	case errors.Is(err, databaserepo.ErrParentNotFound):
		writeAPIError(w, http.StatusNotFound, codeDatabaseServerNotFound, msgDatabaseServerNotFound, rid)
	case errors.Is(err, databaserepo.ErrNotFound):
		writeAPIError(w, http.StatusNotFound, notFoundCode, notFoundMsg, rid)
	case errors.Is(err, databaserepo.ErrExists):
		writeAPIError(w, http.StatusConflict, codeAlreadyExists,
			"a database registry row with that id or name already exists", rid)
	case errors.Is(err, databaserepo.ErrVersionConflict):
		writeAPIError(w, http.StatusConflict, codeVersionConflict,
			"the database registry changed since the version in this request", rid)
	case strings.Contains(err.Error(), "databaserepo: "):
		writeDatabaseArgs(w, rid, databaseArgsMessage(err))
	default:
		s.log.Error("agent api: "+what+" failed", "err", err)
		writeAPIError(w, http.StatusInternalServerError, "internal",
			"cannot write the database registry", rid)
	}
}

// databaseArgsMessage keeps the repository's validation text, without the
// package prefix and bounded to a reply-sized line.
func databaseArgsMessage(err error) string {
	msg := strings.TrimPrefix(err.Error(), "databaserepo: ")
	if len(msg) > 200 {
		msg = msg[:200]
	}
	return msg
}

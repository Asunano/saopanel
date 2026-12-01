package database

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"saopanel/internal/store/writer"
)

type serverStore struct {
	db  *sql.DB
	w   *writer.Writer
	now func() time.Time
}

func newServerStore(db *sql.DB, w *writer.Writer, now func() time.Time) *serverStore {
	if now == nil {
		now = time.Now
	}
	return &serverStore{db: db, w: w, now: now}
}

func (s *serverStore) ready() error {
	if s == nil || s.db == nil || s.w == nil {
		return coded(CodeNoStore, "this panel has no database server registry")
	}
	return nil
}

const serverColumns = `id, node_id, engine, version, listen, management_mode, app_id,
	auth_mode, admin_secret_ref, monitor_secret_ref, capabilities_json, state,
	created_at, last_ok_at`

func (s *serverStore) UpsertServer(ctx context.Context, v Server) error {
	if err := s.ready(); err != nil {
		return err
	}
	if v.NodeID == "" {
		v.NodeID = localNodeID
	}
	if v.State == "" {
		v.State = serverStateUnknown
	}
	if v.AuthMode == "" {
		v.AuthMode = authModeSecret
	}
	caps, err := json.Marshal(v.Capabilities)
	if err != nil || string(caps) == "null" {
		caps = []byte("[]")
	}
	now := s.now().UTC().UnixMilli()
	created := timeToMilli(v.CreatedAt)
	if created == 0 {
		created = now
	}
	return s.w.Exec(ctx, `INSERT INTO sp_database_servers
			(id, node_id, engine, version, listen, management_mode, app_id,
			 auth_mode, admin_secret_ref, monitor_secret_ref, capabilities_json, state,
			 created_at, last_ok_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET
			node_id=excluded.node_id,
			engine=excluded.engine,
			version=CASE WHEN excluded.version <> '' THEN excluded.version
				ELSE sp_database_servers.version END,
			listen=excluded.listen,
			management_mode=excluded.management_mode,
			app_id=excluded.app_id,
			auth_mode=excluded.auth_mode,
			admin_secret_ref=excluded.admin_secret_ref,
			monitor_secret_ref=excluded.monitor_secret_ref,
			capabilities_json=excluded.capabilities_json,
			state=excluded.state,
			last_ok_at=CASE WHEN excluded.last_ok_at > 0
				THEN excluded.last_ok_at ELSE sp_database_servers.last_ok_at END`,
		v.ID, v.NodeID, v.Engine, v.Version, v.Listen, v.ManagementMode, v.AppID,
		v.AuthMode, v.AdminSecretRef, v.MonitorSecretRef, string(caps), v.State,
		created, timeToMilli(v.LastOKAt))
}

func (s *serverStore) GetServer(ctx context.Context, id string) (Server, error) {
	if err := s.ready(); err != nil {
		return Server{}, err
	}
	row := s.db.QueryRowContext(ctx,
		`SELECT `+serverColumns+` FROM sp_database_servers WHERE id = ?`, id)
	v, err := scanServer(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Server{}, coded(CodeServerNotFound, "database server not found: "+id)
	}
	return v, err
}

func (s *serverStore) ListServers(ctx context.Context) ([]Server, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT `+serverColumns+` FROM sp_database_servers ORDER BY created_at, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]Server, 0, 4)
	for rows.Next() {
		v, err := scanServer(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func (s *serverStore) SetServerState(ctx context.Context, id, state string, ok bool) error {
	if err := s.ready(); err != nil {
		return err
	}
	now := s.now().UTC().UnixMilli()
	var n int64
	var err error
	if ok {
		n, err = s.w.ExecResult(ctx, `UPDATE sp_database_servers
			SET state = ?, last_ok_at = ? WHERE id = ?`, state, now, id)
	} else {
		n, err = s.w.ExecResult(ctx, `UPDATE sp_database_servers
			SET state = ? WHERE id = ?`, state, id)
	}
	if err != nil {
		return err
	}
	if n == 0 {
		return coded(CodeServerNotFound, "database server not found: "+id)
	}
	return nil
}

func (s *serverStore) DeleteServer(ctx context.Context, id string) error {
	if err := s.ready(); err != nil {
		return err
	}
	_, err := s.w.ExecResult(ctx, `DELETE FROM sp_database_servers WHERE id = ?`, id)
	return err
}

const databaseColumns = `id, server_id, name, charset, state, size_bytes, created_at`

func (s *serverStore) UpsertDatabase(ctx context.Context, v Database) (Database, error) {
	if err := s.ready(); err != nil {
		return Database{}, err
	}
	if v.State == "" {
		v.State = databaseStateReady
	}
	created := timeToMilli(v.CreatedAt)
	if created == 0 {
		created = s.now().UTC().UnixMilli()
	}
	if err := s.w.Exec(ctx, `INSERT INTO sp_databases
			(id, server_id, name, charset, state, size_bytes, created_at)
		VALUES (?,?,?,?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET
			name=excluded.name,
			charset=CASE WHEN excluded.charset <> '' THEN excluded.charset
				ELSE sp_databases.charset END,
			state=excluded.state,
			size_bytes=excluded.size_bytes`, v.ID, v.ServerID, v.Name, v.Charset,
		v.State, v.SizeBytes, created); err != nil {
		return Database{}, err
	}
	return s.GetDatabase(ctx, v.ID)
}

func (s *serverStore) GetDatabase(ctx context.Context, id string) (Database, error) {
	if err := s.ready(); err != nil {
		return Database{}, err
	}
	row := s.db.QueryRowContext(ctx,
		`SELECT `+databaseColumns+` FROM sp_databases WHERE id = ?`, id)
	v, err := scanDatabase(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Database{}, coded(CodeDatabaseNotFound, "database not found: "+id)
	}
	return v, err
}

func (s *serverStore) ListDatabases(ctx context.Context, serverID string) ([]Database, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+databaseColumns+`
		FROM sp_databases WHERE server_id = ? ORDER BY name`, serverID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]Database, 0, 8)
	for rows.Next() {
		v, err := scanDatabase(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func (s *serverStore) DeleteDatabase(ctx context.Context, id string) error {
	if err := s.ready(); err != nil {
		return err
	}
	_, err := s.w.ExecResult(ctx, `DELETE FROM sp_databases WHERE id = ?`, id)
	return err
}

const serverBackupColumns = `server_id, database_name, backup_name, job_id,
	size_bytes, sha256, state, error_code, remote_key, remote_provider,
	uploaded_at, remote_error, created_at, updated_at`

func (s *serverStore) InsertServerBackup(ctx context.Context, v ServerBackup) error {
	if err := s.ready(); err != nil {
		return err
	}
	if v.State == "" {
		v.State = serverBackupStateQueued
	}
	now := s.now().UTC().UnixMilli()
	created := timeToMilli(v.CreatedAt)
	if created == 0 {
		created = now
	}
	return s.w.Exec(ctx, `INSERT INTO sp_database_server_backups
			(server_id, database_name, backup_name, job_id, size_bytes, sha256,
			 state, error_code, remote_key, remote_provider, uploaded_at,
			 remote_error, created_at, updated_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		v.ServerID, v.DatabaseName, v.BackupName, v.JobID, v.SizeBytes, v.SHA256,
		v.State, v.ErrorCode, v.RemoteKey, v.RemoteProvider,
		nullMillis(v.UploadedAt), v.RemoteError, created, now)
}

func (s *serverStore) GetServerBackup(ctx context.Context, serverID, databaseName, backupName string) (ServerBackup, error) {
	if err := s.ready(); err != nil {
		return ServerBackup{}, err
	}
	row := s.db.QueryRowContext(ctx, `SELECT `+serverBackupColumns+`
		FROM sp_database_server_backups
		WHERE server_id = ? AND database_name = ? AND backup_name = ?`,
		serverID, databaseName, backupName)
	v, err := scanServerBackup(row)
	if errors.Is(err, sql.ErrNoRows) {
		return ServerBackup{}, coded(CodeBackupNotFound, "database backup not found")
	}
	return v, err
}

func (s *serverStore) ListServerBackups(ctx context.Context, serverID, databaseName string) ([]ServerBackup, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+serverBackupColumns+`
		FROM sp_database_server_backups
		WHERE server_id = ? AND database_name = ?
		ORDER BY created_at DESC, backup_name DESC`, serverID, databaseName)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]ServerBackup, 0, 8)
	for rows.Next() {
		v, err := scanServerBackup(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func (s *serverStore) ListAllServerBackups(ctx context.Context) ([]ServerBackup, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+serverBackupColumns+`
		FROM sp_database_server_backups
		ORDER BY server_id, database_name, created_at, backup_name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]ServerBackup, 0, 16)
	for rows.Next() {
		v, err := scanServerBackup(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func (s *serverStore) SetServerBackupJob(ctx context.Context, serverID, databaseName, backupName, jobID string) error {
	if err := s.ready(); err != nil {
		return err
	}
	n, err := s.w.ExecResult(ctx, `UPDATE sp_database_server_backups
		SET job_id = ?, updated_at = ?
		WHERE server_id = ? AND database_name = ? AND backup_name = ?`,
		jobID, s.now().UTC().UnixMilli(), serverID, databaseName, backupName)
	if err != nil {
		return err
	}
	if n == 0 {
		return coded(CodeBackupNotFound, "database backup not found")
	}
	return nil
}

func (s *serverStore) SetServerBackupState(ctx context.Context, serverID, databaseName, backupName,
	state string, sizeBytes int64, errorCode string) error {
	if err := s.ready(); err != nil {
		return err
	}
	n, err := s.w.ExecResult(ctx, `UPDATE sp_database_server_backups
		SET state = ?, size_bytes = ?, error_code = ?, updated_at = ?
		WHERE server_id = ? AND database_name = ? AND backup_name = ?`,
		state, sizeBytes, errorCode, s.now().UTC().UnixMilli(),
		serverID, databaseName, backupName)
	if err != nil {
		return err
	}
	if n == 0 {
		return coded(CodeBackupNotFound, "database backup not found")
	}
	return nil
}

func (s *serverStore) DeleteServerBackup(ctx context.Context, serverID, databaseName, backupName string) (int64, error) {
	if err := s.ready(); err != nil {
		return 0, err
	}
	return s.w.ExecResult(ctx, `DELETE FROM sp_database_server_backups
		WHERE server_id = ? AND database_name = ? AND backup_name = ?`,
		serverID, databaseName, backupName)
}

func scanServer(row interface{ Scan(...any) error }) (Server, error) {
	var v Server
	var caps string
	var created, lastOK int64
	err := row.Scan(&v.ID, &v.NodeID, &v.Engine, &v.Version, &v.Listen,
		&v.ManagementMode, &v.AppID, &v.AuthMode, &v.AdminSecretRef,
		&v.MonitorSecretRef, &caps, &v.State, &created, &lastOK)
	if err != nil {
		return Server{}, err
	}
	v.Capabilities = []string{}
	_ = json.Unmarshal([]byte(caps), &v.Capabilities)
	v.HasAdminSecret = v.AdminSecretRef != ""
	v.CreatedAt = time.UnixMilli(created).UTC()
	if lastOK > 0 {
		v.LastOKAt = time.UnixMilli(lastOK).UTC()
	}
	return v, nil
}

func scanDatabase(row interface{ Scan(...any) error }) (Database, error) {
	var v Database
	var created int64
	if err := row.Scan(&v.ID, &v.ServerID, &v.Name, &v.Charset, &v.State,
		&v.SizeBytes, &created); err != nil {
		return Database{}, err
	}
	v.CreatedAt = time.UnixMilli(created).UTC()
	return v, nil
}

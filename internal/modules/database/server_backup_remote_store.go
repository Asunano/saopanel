package database

import (
	"context"
	"database/sql"
	"time"
)

// SetServerBackupSHA records the digest used to verify a remote download.
func (s *serverStore) SetServerBackupSHA(ctx context.Context, serverID, databaseName, backupName, sha string) error {
	if err := s.ready(); err != nil {
		return err
	}
	_, err := s.w.ExecResult(ctx, `UPDATE sp_database_server_backups
		SET sha256=?, updated_at=? WHERE server_id=? AND database_name=? AND backup_name=?`,
		sha, s.now().UTC().UnixMilli(), serverID, databaseName, backupName)
	return err
}

// SetServerBackupRemote records a successful upload or a retryable failure.
func (s *serverStore) SetServerBackupRemote(ctx context.Context, serverID, databaseName, backupName,
	provider, key string, uploadedAt *time.Time, remoteError string) error {
	if err := s.ready(); err != nil {
		return err
	}
	_, err := s.w.ExecResult(ctx, `UPDATE sp_database_server_backups
		SET remote_provider=?, remote_key=?, uploaded_at=?, remote_error=?, updated_at=?
		WHERE server_id=? AND database_name=? AND backup_name=?`,
		provider, key, nullMillis(uploadedAt), remoteError, s.now().UTC().UnixMilli(),
		serverID, databaseName, backupName)
	return err
}

func scanServerBackup(row interface{ Scan(...any) error }) (ServerBackup, error) {
	var v ServerBackup
	var created, updated int64
	var uploaded sql.NullInt64
	if err := row.Scan(&v.ServerID, &v.DatabaseName, &v.BackupName, &v.JobID,
		&v.SizeBytes, &v.SHA256, &v.State, &v.ErrorCode, &v.RemoteKey,
		&v.RemoteProvider, &uploaded, &v.RemoteError, &created, &updated); err != nil {
		return ServerBackup{}, err
	}
	v.CreatedAt = time.UnixMilli(created).UTC()
	v.UpdatedAt = time.UnixMilli(updated).UTC()
	if uploaded.Valid {
		t := time.UnixMilli(uploaded.Int64).UTC()
		v.UploadedAt = &t
	}
	return v, nil
}

func nullMillis(t *time.Time) any {
	if t == nil || t.IsZero() {
		return nil
	}
	return t.UnixMilli()
}

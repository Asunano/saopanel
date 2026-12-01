package database

import "context"

// DeleteServerUnlessSiteBound keeps the unregister path's safety check and the
// delete in one statement. A site binding inserted after the caller counted
// bindings therefore still blocks the delete instead of being cascaded away.
func (s *serverStore) DeleteServerUnlessSiteBound(ctx context.Context, id string) (bool, error) {
	if err := s.ready(); err != nil {
		return false, err
	}
	n, err := s.w.ExecResult(ctx, `DELETE FROM sp_database_servers
		WHERE id = ? AND NOT EXISTS (
			SELECT 1 FROM sp_site_databases sd
			JOIN sp_databases d ON d.id = sd.database_id
			WHERE d.server_id = ?)`, id, id)
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

func (s *serverStore) CountServerDatabases(ctx context.Context, serverID string) (int, error) {
	if err := s.ready(); err != nil {
		return 0, err
	}
	return s.count(ctx, `SELECT COUNT(1) FROM sp_databases WHERE server_id = ?`, serverID)
}

func (s *serverStore) CountServerBackups(ctx context.Context, serverID string) (int, error) {
	if err := s.ready(); err != nil {
		return 0, err
	}
	return s.count(ctx, `SELECT COUNT(1) FROM sp_database_server_backups
		WHERE server_id = ?`, serverID)
}

func (s *serverStore) CountServerSiteBindings(ctx context.Context, serverID string) (int, error) {
	if err := s.ready(); err != nil {
		return 0, err
	}
	return s.count(ctx, `SELECT COUNT(1) FROM sp_site_databases sd
		JOIN sp_databases d ON d.id = sd.database_id
		WHERE d.server_id = ?`, serverID)
}

func (s *serverStore) count(ctx context.Context, query string, args ...any) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, query, args...).Scan(&n)
	return n, err
}

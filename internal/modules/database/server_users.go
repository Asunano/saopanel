package database

// Server-level account lifecycle. The server-first path uses its own admin
// session (socket or stored secret) and applies the same allowlists and
// protected-account rules as the older source-management path.

import (
	"context"
	"strings"
)

// ListServerUsers reads accounts through the server's administrative session.
// Listing is safe on a read-only server: it does not change grants.
func (m *Module) ListServerUsers(ctx context.Context, id string) (ServerUserList, error) {
	if err := requireAdmin(ctx); err != nil {
		return ServerUserList{}, err
	}
	srv, err := m.GetServer(ctx, id)
	if err != nil {
		return ServerUserList{}, err
	}
	if err := requireServerEngine(srv.Engine); err != nil {
		return ServerUserList{}, err
	}
	s, err := m.openServerAdminSession(ctx, srv)
	if err != nil {
		return ServerUserList{}, err
	}
	defer s.Close()
	users, err := queryUsers(ctx, s)
	if err != nil {
		return ServerUserList{}, err
	}
	markProtectedUsers(users)
	_ = m.servers.SetServerState(ctx, srv.ID, serverStateRunning, true)
	srv.State = serverStateRunning
	srv.LastOKAt = m.deps.Now().UTC()
	m.audit(ctx, "database.server_users", srv.ID, srv.Engine,
		map[string]any{"users": len(users)})
	return ServerUserList{Server: srv, Users: users}, nil
}

// CreateServerUser is the direct administrator path. It validates the account
// and password before opening a session, and never mints an AI approval.
func (m *Module) CreateServerUser(ctx context.Context, id string, in CreateServerUserInput) (User, error) {
	srv, name, host, err := m.prepareServerUserWrite(ctx, id, in.User, in.Host)
	if err != nil {
		m.auditServerUser(ctx, "create", id, in.User, in.Host, err)
		return User{}, err
	}
	if err := validatePassword(in.Password); err != nil {
		m.auditServerUser(ctx, "create", id, name, host, err)
		return User{}, err
	}
	s, err := m.openServerAdminSession(ctx, srv)
	if err != nil {
		m.auditServerUser(ctx, "create", id, name, host, err)
		return User{}, err
	}
	defer s.Close()
	if err := createAccount(ctx, remoteAccounts{s}, srv.Engine, name, host, in.Password); err != nil {
		m.auditServerUser(ctx, "create", id, name, host, err)
		return User{}, err
	}
	_ = m.servers.SetServerState(ctx, srv.ID, serverStateRunning, true)
	m.audit(ctx, "database.server_create_user", srv.ID, srv.Engine,
		map[string]any{"user": name, "host": host})
	return User{Name: name, Host: host, CanLogin: true}, nil
}

// DeleteServerUser drops one account. The typed account name is part of the
// request, checked before the panel connects; there is no approval nonce.
func (m *Module) DeleteServerUser(ctx context.Context, id, user, host, confirm string) (User, error) {
	srv, name, accountHost, err := m.prepareServerUserWrite(ctx, id, user, host)
	if err != nil {
		m.auditServerUser(ctx, "drop", id, user, host, err)
		return User{}, err
	}
	if strings.TrimSpace(confirm) != name {
		err := coded(CodeConfirmInvalid, "confirm must equal the user name")
		m.auditServerUser(ctx, "drop", id, name, accountHost, err)
		return User{}, err
	}
	s, err := m.openServerAdminSession(ctx, srv)
	if err != nil {
		m.auditServerUser(ctx, "drop", id, name, accountHost, err)
		return User{}, err
	}
	defer s.Close()
	if err := dropAccount(ctx, remoteAccounts{s}, srv.Engine, name, accountHost); err != nil {
		m.auditServerUser(ctx, "drop", id, name, accountHost, err)
		return User{}, err
	}
	_ = m.servers.SetServerState(ctx, srv.ID, serverStateRunning, true)
	m.audit(ctx, "database.server_drop_user", srv.ID, srv.Engine,
		map[string]any{"user": name, "host": accountHost})
	return User{Name: name, Host: accountHost}, nil
}

// SetServerUserPassword changes one account's password directly. The request
// must repeat the account name, and neither the old nor the new password is
// returned or written to the audit trail.
func (m *Module) SetServerUserPassword(ctx context.Context, id, user, host, password, confirm string) error {
	srv, name, accountHost, err := m.prepareServerUserWrite(ctx, id, user, host)
	if err != nil {
		m.auditServerUser(ctx, "password", id, user, host, err)
		return err
	}
	if strings.TrimSpace(confirm) != name {
		err := coded(CodeConfirmInvalid, "confirm must equal the user name")
		m.auditServerUser(ctx, "password", id, name, accountHost, err)
		return err
	}
	if err := validatePassword(password); err != nil {
		m.auditServerUser(ctx, "password", id, name, accountHost, err)
		return err
	}
	s, err := m.openServerAdminSession(ctx, srv)
	if err != nil {
		m.auditServerUser(ctx, "password", id, name, accountHost, err)
		return err
	}
	defer s.Close()
	if err := requireServerAccount(ctx, s, srv.Engine, name, accountHost); err != nil {
		m.auditServerUser(ctx, "password", id, name, accountHost, err)
		return err
	}
	stmt := mysqlPasswordSQL(name, accountHost, password)
	if srv.Engine == enginePostgres {
		stmt = pgPasswordSQL(name, password)
	}
	if _, err := s.conn.ExecContext(ctx, stmt); err != nil {
		err = remoteError(srv.Engine, err)
		m.auditServerUser(ctx, "password", id, name, accountHost, err)
		return err
	}
	_ = m.servers.SetServerState(ctx, srv.ID, serverStateRunning, true)
	m.audit(ctx, "database.server_password", srv.ID, srv.Engine,
		map[string]any{"user": name, "host": accountHost})
	return nil
}

func (m *Module) prepareServerUserWrite(ctx context.Context, id, user, host string) (Server, string, string, error) {
	if err := requireAdmin(ctx); err != nil {
		return Server{}, "", "", err
	}
	srv, err := m.GetServer(ctx, id)
	if err != nil {
		return Server{}, "", "", err
	}
	if err := requireServerWritable(srv); err != nil {
		return Server{}, "", "", err
	}
	user = strings.TrimSpace(user)
	host = serverUserHost(srv.Engine, host)
	if err := validateAccount(srv.Engine, user, host); err != nil {
		return Server{}, "", "", err
	}
	if err := rejectProtectedAccount(user); err != nil {
		return Server{}, "", "", err
	}
	return srv, user, host, nil
}

func serverUserHost(engine, host string) string {
	if engine == enginePostgres {
		return ""
	}
	return strings.TrimSpace(host)
}

func requireServerAccount(ctx context.Context, s *remoteSession, engine, user, host string) error {
	exists, err := remoteAccounts{s}.exists(ctx, engine, user, host)
	if err != nil {
		return err
	}
	if !exists {
		return coded(CodeUserNotFound, "user not found: "+user)
	}
	return nil
}

func (m *Module) auditServerUser(ctx context.Context, action, id, user, host string, err error) {
	event := "database.server_" + action + "_user"
	if action == "password" {
		event = "database.server_password"
	}
	m.audit(ctx, event, id, "", map[string]any{
		"user": user, "host": host, "error": codeOf(err),
	})
}

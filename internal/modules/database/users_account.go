package database

// Creating and dropping accounts.
//
// Password and grant management existed; account lifecycle did not, so an
// operator could change a password only for a user somebody else had created.
// Both halves are write operations on the server's grant table, so both go
// through the same single-use approval nonce as the password path, and both
// refuse to touch the accounts the server itself runs on.
//
// The rules live in createAccount/dropAccount, above the wire, behind
// accountRunner: that is what makes them testable without a server, which is
// the only way they get tested at all.

import (
	"context"
	"strings"
)

// AccountInput is the create-account payload. Confirm is only read by the
// approval step: the nonce, not the flag, is what unlocks the write.
type AccountInput struct {
	User     string `json:"user"`
	Host     string `json:"host"`
	Password string `json:"password"`
	Confirm  string `json:"confirm,omitempty"`
	Approval string `json:"approval,omitempty"`
}

// DropInput is the drop-account payload: the account, the typed confirmation
// and the approval nonce.
type DropInput struct {
	User     string `json:"user"`
	Host     string `json:"host"`
	Confirm  string `json:"confirm"`
	Approval string `json:"approval"`
}

// accountRunner is the slice of an admin session the account lifecycle needs.
type accountRunner interface {
	exists(ctx context.Context, engine, user, host string) (bool, error)
	exec(ctx context.Context, stmt string) error
}

// CreateUserApproval mints the nonce for a new account. A password sent along is
// validated here so a typo is caught before an approval is spent; omitting it is
// allowed because the nonce is about the account, not the secret. Either way the
// password never becomes part of the approved payload.
func (m *Module) CreateUserApproval(ctx context.Context, id string, in AccountInput) (string, error) {
	src, err := m.prepareAccount(ctx, id, in.User, in.Host)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(in.Confirm) != in.User {
		return "", coded(CodeConfirmInvalid, "confirm must equal the user name")
	}
	if in.Password != "" {
		if err := validatePassword(in.Password); err != nil {
			return "", err
		}
	}
	nonce, err := m.mintApproval(ctx, "database.user_create",
		userApprovalArgs{ID: id, User: in.User, Host: in.Host})
	if err != nil {
		return "", err
	}
	m.audit(ctx, "database.user_create_approval", id, src.Engine,
		map[string]any{"user": in.User, "host": in.Host})
	return nonce, nil
}

// CreateUser creates the account the approval was minted for.
func (m *Module) CreateUser(ctx context.Context, id string, in AccountInput) (User, error) {
	src, err := m.prepareAccount(ctx, id, in.User, in.Host)
	if err != nil {
		return User{}, err
	}
	if err := m.consumeApproval(ctx, "database.user_create", in.Approval,
		userApprovalArgs{ID: id, User: in.User, Host: in.Host}); err != nil {
		return User{}, err
	}
	return m.createAccountOn(ctx, src, in)
}

// createAccountOn is everything after the gate. The tool path calls it directly
// because invoke has already consumed an approval for the same call (the tool's
// risk class); the HTTP path must not, which is why CreateUser is the door.
func (m *Module) createAccountOn(ctx context.Context, src Source, in AccountInput) (User, error) {
	s, err := m.openAdminSession(ctx, src)
	if err != nil {
		return User{}, err
	}
	defer s.Close()
	if err := createAccount(ctx, remoteAccounts{s}, src.Engine, in.User, in.Host, in.Password); err != nil {
		return User{}, err
	}
	m.audit(ctx, "database.user_create", src.ID, src.Engine,
		map[string]any{"user": in.User, "host": in.Host})
	return User{Name: in.User, Host: in.Host, CanLogin: true}, nil
}

// DropUserApproval mints the nonce for a destructive drop.
func (m *Module) DropUserApproval(ctx context.Context, id, user, host, confirm string) (string, error) {
	src, err := m.prepareAccount(ctx, id, user, host)
	if err != nil {
		return "", err
	}
	if err := dropConfirm(DropInput{User: user, Confirm: confirm}); err != nil {
		return "", err
	}
	nonce, err := m.mintApproval(ctx, "database.user_drop",
		userApprovalArgs{ID: id, User: user, Host: host})
	if err != nil {
		return "", err
	}
	m.audit(ctx, "database.user_drop_approval", id, src.Engine, map[string]any{"user": user, "host": host})
	return nonce, nil
}

// DropUser drops the account. The confirm field is checked here as well as at
// approval time: a destructive call must carry the name it is about to destroy.
func (m *Module) DropUser(ctx context.Context, id string, in DropInput) (User, error) {
	src, err := m.prepareAccount(ctx, id, in.User, in.Host)
	if err != nil {
		return User{}, err
	}
	if err := dropConfirm(in); err != nil {
		return User{}, err
	}
	if err := m.consumeApproval(ctx, "database.user_drop", in.Approval,
		userApprovalArgs{ID: id, User: in.User, Host: in.Host}); err != nil {
		return User{}, err
	}
	return m.dropAccountOn(ctx, src, in)
}

// dropConfirm is the typed confirmation a destructive call has to carry.
func dropConfirm(in DropInput) error {
	if strings.TrimSpace(in.Confirm) != in.User {
		return coded(CodeConfirmInvalid, "confirm must equal the user name")
	}
	return nil
}

// dropAccountOn is everything after the gate; see createAccountOn for why the
// tool path may enter here.
func (m *Module) dropAccountOn(ctx context.Context, src Source, in DropInput) (User, error) {
	s, err := m.openAdminSession(ctx, src)
	if err != nil {
		return User{}, err
	}
	defer s.Close()
	if err := dropAccount(ctx, remoteAccounts{s}, src.Engine, in.User, in.Host); err != nil {
		return User{}, err
	}
	m.audit(ctx, "database.user_drop", src.ID, src.Engine,
		map[string]any{"user": in.User, "host": in.Host})
	return User{Name: in.User, Host: in.Host}, nil
}

// prepareAccount is the gate both halves share: a managed remote source and an
// account name that passed the allowlist and is not the server's own.
func (m *Module) prepareAccount(ctx context.Context, id, user, host string) (Source, error) {
	src, err := m.managedRemote(ctx, id)
	if err != nil {
		return Source{}, err
	}
	if err := validateAccount(src.Engine, user, host); err != nil {
		return Source{}, err
	}
	if err := rejectProtectedAccount(user); err != nil {
		return Source{}, err
	}
	return src, nil
}

// createAccount checks the account is absent and then creates it.
func createAccount(ctx context.Context, r accountRunner, engine, user, host, password string) error {
	if err := validateAccount(engine, user, host); err != nil {
		return err
	}
	if err := rejectProtectedAccount(user); err != nil {
		return err
	}
	if err := validatePassword(password); err != nil {
		return err
	}
	exists, err := r.exists(ctx, engine, user, host)
	if err != nil {
		return err
	}
	if exists {
		return coded(CodeUserExists, "user already exists: "+user)
	}
	if err := r.exec(ctx, createAccountSQL(engine, user, host, password)); err != nil {
		return accountError(engine, true, err)
	}
	return nil
}

// dropAccount checks the account exists and then drops it.
func dropAccount(ctx context.Context, r accountRunner, engine, user, host string) error {
	if err := validateAccount(engine, user, host); err != nil {
		return err
	}
	if err := rejectProtectedAccount(user); err != nil {
		return err
	}
	exists, err := r.exists(ctx, engine, user, host)
	if err != nil {
		return err
	}
	if !exists {
		return coded(CodeUserNotFound, "user not found: "+user)
	}
	if err := r.exec(ctx, dropAccountSQL(engine, user, host)); err != nil {
		return accountError(engine, false, err)
	}
	return nil
}

// accountError classifies a failed CREATE/DROP USER. 1396 is the one number the
// statement itself produces (the pre-check lost a race, a proxy rewrote the
// account, …) and it means "exists" for a create and "does not exist" for a
// drop, so it cannot live in the generic mysqlError table.
func accountError(engine string, create bool, err error) error {
	if mysqlErrno(err) == 1396 {
		if create {
			return coded(CodeUserExists, "user already exists")
		}
		return coded(CodeUserNotFound, "user not found")
	}
	return remoteError(engine, err)
}

// protectedAccount reports the accounts the panel refuses to create, change or
// drop: the accounts servers and the panel run as, MariaDB's mariadb.sys/PUBLIC,
// and MySQL's mysql.* internal accounts, which are how the server recovers
// itself. saopanel is the packaged server's panel account; mysql is its service
// account. Both are created by the package and must survive UI operations.
func protectedAccount(user string) bool {
	switch strings.ToLower(strings.TrimSpace(user)) {
	case "root", "postgres", "mariadb.sys", "public", "saopanel", "mysql":
		return true
	}
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(user)), "mysql.")
}

func rejectProtectedAccount(user string) error {
	if !protectedAccount(user) {
		return nil
	}
	return coded(CodeUserProtected,
		"the server's own accounts cannot be created, changed or dropped by the panel")
}

// remoteAccounts is an admin session seen through accountRunner.
type remoteAccounts struct{ s *remoteSession }

func (r remoteAccounts) exists(ctx context.Context, engine, user, host string) (bool, error) {
	var n int
	var err error
	if engine == enginePostgres {
		err = r.s.conn.QueryRowContext(ctx,
			`SELECT COUNT(1) FROM pg_roles WHERE rolname = $1`, user).Scan(&n)
	} else {
		err = r.s.conn.QueryRowContext(ctx,
			`SELECT COUNT(1) FROM mysql.user WHERE User = ? AND Host = ?`, user, host).Scan(&n)
	}
	if err != nil {
		return false, remoteError(engine, err)
	}
	return n > 0, nil
}

// exec returns the driver's error unclassified: whether 1396 means "exists" or
// "not found" depends on the statement, so accountError decides.
func (r remoteAccounts) exec(ctx context.Context, stmt string) error {
	_, err := r.s.conn.ExecContext(ctx, stmt)
	return err
}

// createAccountSQL renders CREATE USER/ROLE. The account cannot be a placeholder
// (neither server accepts one there), so it is quoted by the same helper GRANT
// uses and validateAccount has already refused anything outside the allowlist.
// The password is a literal for the same reason the password path uses one: the
// server hashes it while parsing, and a protocol-level parameter would be a
// different question per version.
func createAccountSQL(engine, user, host, password string) string {
	if engine == enginePostgres {
		return "CREATE ROLE " + pgIdent(user) + " LOGIN PASSWORD " + pgLiteral(password)
	}
	return "CREATE USER " + mysqlAccount(user, host) + " IDENTIFIED BY " + mysqlLiteral(password)
}

func dropAccountSQL(engine, user, host string) string {
	if engine == enginePostgres {
		return "DROP ROLE " + pgIdent(user)
	}
	return "DROP USER " + mysqlAccount(user, host)
}

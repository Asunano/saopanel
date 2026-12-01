package database

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	mysql "github.com/go-sql-driver/mysql"

	"saopanel/internal/core/approval"
	"saopanel/pkg/tool"
)

// fakeAccounts is accountRunner without a server: the rules above the wire are
// exactly the ones that only get tested when the wire is out of the way.
type fakeAccounts struct {
	present   bool
	existsErr error
	execErr   error
	probed    []string
	stmt      string
}

func (f *fakeAccounts) exists(_ context.Context, engine, user, host string) (bool, error) {
	f.probed = append(f.probed, engine+"|"+user+"|"+host)
	if f.existsErr != nil {
		return false, f.existsErr
	}
	return f.present, nil
}

func (f *fakeAccounts) exec(_ context.Context, stmt string) error {
	f.stmt = stmt
	return f.execErr
}

// mysqlSource inserts a remote source that no server answers for: enough to
// reach every rule above the session.
func (h *harness) mysqlSource(t *testing.T, id string) Source {
	t.Helper()
	src, err := h.module.st.Insert(context.Background(), Source{
		ID: id, Engine: engineMySQL, DisplayName: "MySQL probe",
		DSNRedacted: "app:***@tcp(127.0.0.1:3306)/appdb", HasSecret: true,
	})
	if err != nil {
		t.Fatalf("insert mysql source: %v", err)
	}
	return src
}

func (h *harness) managedMySQLSource(t *testing.T, id string) Source {
	t.Helper()
	h.mysqlSource(t, id)
	src, err := h.module.st.SetManagement(context.Background(), id, true, true)
	if err != nil {
		t.Fatalf("manage mysql source: %v", err)
	}
	return src
}

func TestCreateAccountRules(t *testing.T) {
	ctx := context.Background()
	fake := &fakeAccounts{}
	if err := createAccount(ctx, fake, engineMySQL, "app_user", "%", "goodpass123"); err != nil {
		t.Fatalf("create: %v", err)
	}
	if want := "CREATE USER 'app_user'@'%' IDENTIFIED BY 'goodpass123'"; fake.stmt != want {
		t.Fatalf("statement = %q, want %q", fake.stmt, want)
	}
	if len(fake.probed) != 1 || fake.probed[0] != "mysql|app_user|%" {
		t.Fatalf("existence probe = %v", fake.probed)
	}

	dup := &fakeAccounts{present: true}
	if err := createAccount(ctx, dup, engineMySQL, "app_user", "%", "goodpass123"); codeOf(err) != CodeUserExists {
		t.Fatalf("duplicate error = %v", err)
	}
	if dup.stmt != "" {
		t.Fatal("CREATE USER ran for an account that already exists")
	}
}

func TestCreateAccountRefusalsReachNoServer(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name, user, host, password, code string
	}{
		{"quote in name", "bad'user", "%", "goodpass123", CodeUserInvalid},
		{"space in host", "app_user", "bad host", "goodpass123", CodeUserInvalid},
		{"short password", "app_user", "%", "short", CodePasswordInvalid},
		{"newline in password", "app_user", "%", "longenough\npass", CodePasswordInvalid},
		{"root", "root", "%", "goodpass123", CodeUserProtected},
		{"mysql internal", "mysql.session", "%", "goodpass123", CodeUserProtected},
		{"panel account", "saopanel", "localhost", "goodpass123", CodeUserProtected},
		{"service account", "mysql", "localhost", "goodpass123", CodeUserProtected},
	}
	for _, tc := range cases {
		fake := &fakeAccounts{}
		err := createAccount(ctx, fake, engineMySQL, tc.user, tc.host, tc.password)
		if codeOf(err) != tc.code {
			t.Fatalf("%s: code = %s, want %s (%v)", tc.name, codeOf(err), tc.code, err)
		}
		if fake.stmt != "" || len(fake.probed) != 0 {
			t.Fatalf("%s: reached the server", tc.name)
		}
	}
}

func TestCreateAccountPostgresAndEscaping(t *testing.T) {
	ctx := context.Background()
	pg := &fakeAccounts{}
	if err := createAccount(ctx, pg, enginePostgres, "app_role", "", "goodpass123"); err != nil {
		t.Fatalf("pg create: %v", err)
	}
	if want := `CREATE ROLE "app_role" LOGIN PASSWORD 'goodpass123'`; pg.stmt != want {
		t.Fatalf("statement = %q, want %q", pg.stmt, want)
	}

	quote := &fakeAccounts{}
	if err := createAccount(ctx, quote, engineMySQL, "app_user", "%", "pa'ss12345"); err != nil {
		t.Fatalf("quoted create: %v", err)
	}
	if want := "CREATE USER 'app_user'@'%' IDENTIFIED BY 'pa''ss12345'"; quote.stmt != want {
		t.Fatalf("statement = %q, want %q", quote.stmt, want)
	}
	slash := &fakeAccounts{}
	if err := createAccount(ctx, slash, engineMySQL, "app_user", "%", `pa\ss12345`); err != nil {
		t.Fatalf("backslash create: %v", err)
	}
	if want := "CREATE USER 'app_user'@'%' IDENTIFIED BY 'pa\\\\ss12345'"; slash.stmt != want {
		t.Fatalf("statement = %q, want %q", slash.stmt, want)
	}
}

func TestDropAccountRules(t *testing.T) {
	ctx := context.Background()
	fake := &fakeAccounts{present: true}
	if err := dropAccount(ctx, fake, engineMySQL, "app_user", "%"); err != nil {
		t.Fatalf("drop: %v", err)
	}
	if want := "DROP USER 'app_user'@'%'"; fake.stmt != want {
		t.Fatalf("statement = %q, want %q", fake.stmt, want)
	}

	missing := &fakeAccounts{}
	if err := dropAccount(ctx, missing, engineMySQL, "app_user", "%"); codeOf(err) != CodeUserNotFound {
		t.Fatalf("missing user error = %v", err)
	}
	if missing.stmt != "" {
		t.Fatal("DROP USER ran for an account that does not exist")
	}

	for _, user := range []string{"root", "mariadb.sys", "mysql.session", "postgres", "PUBLIC", "saopanel", "mysql"} {
		protected := &fakeAccounts{present: true}
		if err := dropAccount(ctx, protected, engineMySQL, user, "%"); codeOf(err) != CodeUserProtected {
			t.Fatalf("%s: code = %s", user, codeOf(err))
		}
		if protected.stmt != "" || len(protected.probed) != 0 {
			t.Fatalf("%s: reached the server", user)
		}
	}
}

// 1396 is ER_CANNOT_USER: the pre-check can lose a race, and the statement then
// says "exists" for a create and "does not exist" for a drop.
func TestAccountErrorClassifiesCannotUser(t *testing.T) {
	ctx := context.Background()
	create := &fakeAccounts{execErr: &mysql.MySQLError{Number: 1396}}
	if err := createAccount(ctx, create, engineMySQL, "app_user", "%", "goodpass123"); codeOf(err) != CodeUserExists {
		t.Fatalf("create 1396 code = %s", codeOf(err))
	}
	drop := &fakeAccounts{present: true, execErr: &mysql.MySQLError{Number: 1396}}
	if err := dropAccount(ctx, drop, engineMySQL, "app_user", "%"); codeOf(err) != CodeUserNotFound {
		t.Fatalf("drop 1396 code = %s", codeOf(err))
	}
	denied := &fakeAccounts{present: true, execErr: &mysql.MySQLError{Number: 1142}}
	if err := dropAccount(ctx, denied, engineMySQL, "app_user", "%"); codeOf(err) != CodePermission {
		t.Fatalf("denied code = %s", codeOf(err))
	}
}

// onceApprover is a real single-use nonce: the second Consume fails.
type onceApprover struct{ used bool }

func (a *onceApprover) Create(context.Context, approval.Request) (approval.Approval, error) {
	return approval.Approval{ID: "approval-once", Nonce: "once", Status: approval.Approved}, nil
}

func (a *onceApprover) Approve(context.Context, string, string) (approval.Approval, error) {
	return approval.Approval{ID: "approval-once", Nonce: "once", Status: approval.Approved}, nil
}

func (a *onceApprover) Consume(context.Context, string, string, string) (approval.Approval, error) {
	if a.used {
		return approval.Approval{}, &approval.Error{ErrCode: approval.CodeRequired, Msg: "nonce already used"}
	}
	a.used = true
	return approval.Approval{ID: "approval-once", Status: approval.Used}, nil
}

func TestUserAccountApprovalGate(t *testing.T) {
	h := newHarness(t)
	h.managedMySQLSource(t, "mdb")
	h.module.deps.Approvals = &testApprover{nonce: "account-nonce"}
	ctx := approval.WithRole(context.Background(), "admin")

	confirm := AccountInput{User: "app_user", Host: "%", Confirm: "other", Password: "goodpass123"}
	if _, err := h.module.CreateUserApproval(ctx, "mdb", confirm); codeOf(err) != CodeConfirmInvalid {
		t.Fatalf("create confirm error = %v", err)
	}
	weak := AccountInput{User: "app_user", Host: "%", Confirm: "app_user", Password: "short"}
	if _, err := h.module.CreateUserApproval(ctx, "mdb", weak); codeOf(err) != CodePasswordInvalid {
		t.Fatalf("create password error = %v", err)
	}
	ok := AccountInput{User: "app_user", Host: "%", Confirm: "app_user", Password: "goodpass123"}
	nonce, err := h.module.CreateUserApproval(ctx, "mdb", ok)
	if err != nil || nonce != "account-nonce" {
		t.Fatalf("create approval = %q err=%v", nonce, err)
	}
	// The documented approval body carries no password: the secret belongs to
	// the create call, and a nonce is about the account.
	if _, err := h.module.CreateUserApproval(ctx, "mdb", AccountInput{
		User: "app_user", Host: "%", Confirm: "app_user",
	}); err != nil {
		t.Fatalf("approval without a password: %v", err)
	}
	if _, err := h.module.CreateUser(ctx, "mdb", AccountInput{
		User: "app_user", Host: "%", Password: "goodpass123", Approval: "wrong",
	}); codeOf(err) != CodeApprovalRequired {
		t.Fatalf("wrong nonce error = %v", err)
	}

	if _, err := h.module.DropUserApproval(ctx, "mdb", "root", "%", "root"); codeOf(err) != CodeUserProtected {
		t.Fatalf("root drop error = %v", err)
	}
	if _, err := h.module.DropUserApproval(ctx, "mdb", "app_user", "%", "other"); codeOf(err) != CodeConfirmInvalid {
		t.Fatalf("drop confirm error = %v", err)
	}
	if _, err := h.module.DropUser(ctx, "mdb", DropInput{
		User: "app_user", Host: "%", Confirm: "other", Approval: "account-nonce",
	}); codeOf(err) != CodeConfirmInvalid {
		t.Fatalf("drop with wrong confirm spent the nonce: %v", err)
	}
}

func TestProtectedAccountsBlockPasswordGrantAndDrop(t *testing.T) {
	h := newHarness(t)
	h.managedMySQLSource(t, "mdb")
	ctx := approval.WithRole(context.Background(), "admin")
	for _, user := range []string{"saopanel", "mysql"} {
		t.Run(user, func(t *testing.T) {
			if _, err := h.module.PasswordApproval(ctx, "mdb", user, "localhost", user); codeOf(err) != CodeUserProtected {
				t.Fatalf("password approval code = %s (%v)", codeOf(err), err)
			}
			if err := h.module.SetPassword(ctx, "mdb", user, "localhost", "goodpass123", "nonce"); codeOf(err) != CodeUserProtected {
				t.Fatalf("set password code = %s (%v)", codeOf(err), err)
			}
			grant := GrantInput{
				User: user, Host: "localhost", Scope: "appdb.*",
				Privileges: []string{"SELECT"}, Confirm: user,
			}
			if _, err := h.module.GrantApproval(ctx, "mdb", grant, false); codeOf(err) != CodeUserProtected {
				t.Fatalf("grant approval code = %s (%v)", codeOf(err), err)
			}
			if err := h.module.ApplyGrant(ctx, "mdb", grant, "nonce", false); codeOf(err) != CodeUserProtected {
				t.Fatalf("apply grant code = %s (%v)", codeOf(err), err)
			}
			if _, err := h.module.DropUserApproval(ctx, "mdb", user, "localhost", user); codeOf(err) != CodeUserProtected {
				t.Fatalf("drop approval code = %s (%v)", codeOf(err), err)
			}
		})
	}
}

func TestUserListMarksProtectedAccounts(t *testing.T) {
	users := []User{
		{Name: "app_user"}, {Name: "saopanel"}, {Name: "mysql"},
		{Name: "mysql.session"}, {Name: "postgres"},
	}
	markProtectedUsers(users)
	for _, u := range users {
		want := u.Name != "app_user"
		if u.Protected != want {
			t.Fatalf("%s protected = %v, want %v", u.Name, u.Protected, want)
		}
	}
}

func TestUserAccountNonceIsSingleUse(t *testing.T) {
	h := newHarness(t)
	h.managedMySQLSource(t, "mdb")
	h.module.deps.Approvals = &onceApprover{}
	ctx := approval.WithRole(context.Background(), "admin")
	in := DropInput{User: "app_user", Host: "%", Confirm: "app_user", Approval: "once"}
	// The first call spends the nonce and then fails opening an admin secret
	// that does not exist; that is the point - the nonce is gone either way.
	if _, err := h.module.DropUser(ctx, "mdb", in); codeOf(err) != CodeSecretMissing {
		t.Fatalf("first drop error = %v", err)
	}
	if _, err := h.module.DropUser(ctx, "mdb", in); codeOf(err) != CodeApprovalRequired {
		t.Fatalf("reused nonce error = %v", err)
	}
}

func TestUserAccountRequiresManagement(t *testing.T) {
	h := newHarness(t)
	h.mysqlSource(t, "raw")
	ctx := approval.WithRole(context.Background(), "admin")
	_, err := h.module.CreateUser(ctx, "raw", AccountInput{
		User: "app_user", Host: "%", Password: "goodpass123", Approval: "x",
	})
	if codeOf(err) != CodeManagementDisabled {
		t.Fatalf("unmanaged source error = %v", err)
	}
}

func TestUserAccountHTTPRoutes(t *testing.T) {
	h := newHarness(t)
	h.managedMySQLSource(t, "mdb")
	h.module.deps.Approvals = &testApprover{nonce: "account-nonce"}
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.module.HTTP().ServeHTTP(w, r.WithContext(approval.WithRole(r.Context(), "admin")))
	})

	rec := httptest.NewRecorder()
	body := `{"user":"app_user","host":"%","confirm":"other","password":"goodpass123"}`
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/databases/mdb/users/approval", strings.NewReader(body)))
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), CodeConfirmInvalid) {
		t.Fatalf("approval response = %d %s", rec.Code, rec.Body.String())
	}

	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodDelete,
		"/databases/mdb/users/app_user?host=%25&confirm=other", strings.NewReader(`{"approval":"x"}`)))
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), CodeConfirmInvalid) {
		t.Fatalf("drop response = %d %s", rec.Code, rec.Body.String())
	}
}

// The tools are what the assistant calls, so the risk class and the absence of a
// schema-level nonce matter: invoke's gate is the approval, and a tool that also
// demanded one would need two approvals for one call.
func TestUserAccountTools(t *testing.T) {
	h := newHarness(t)
	byName := map[string]tool.Tool{}
	for _, candidate := range h.module.Tools() {
		byName[candidate.Name] = candidate
	}
	create, ok := byName["database.user_create"]
	if !ok || create.Risk != tool.RiskWrite {
		t.Fatalf("create tool = %+v present=%v", create, ok)
	}
	drop, ok := byName["database.user_drop"]
	if !ok || drop.Risk != tool.RiskDestructive {
		t.Fatalf("drop tool = %+v present=%v", drop, ok)
	}
	if strings.Contains(string(drop.Schema), "approval") || strings.Contains(string(create.Schema), "approval") {
		t.Fatal("a tool schema carries the nonce; invoke's risk gate already owns it")
	}

	h.managedMySQLSource(t, "mdb")
	ctx := approval.WithRole(context.Background(), "admin")
	if _, err := drop.Call(ctx, json.RawMessage(`{"id":"mdb","user":"app_user","host":"%","confirm":"other"}`)); codeOf(err) != CodeConfirmInvalid {
		t.Fatalf("drop tool confirm error = %v", err)
	}
	if _, err := create.Call(ctx, json.RawMessage(`{"id":"mdb","user":"bad'user","host":"%","password":"goodpass123"}`)); codeOf(err) != CodeUserInvalid {
		t.Fatalf("create tool name error = %v", err)
	}
}

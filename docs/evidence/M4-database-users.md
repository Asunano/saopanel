# M4 database users, grants and catalog: acceptance

Status: users/grants slice complete; phpMyAdmin and stats remain later
slices.

Branch: `feat/m4-database-users` (stacked on `feat/m4-database-backup`)

```text
code: f8f0e79 database: add user, grant and database catalog management
ui:   c0caa0b web: rebuild dist for the user and catalog tabs
base: 71ac5d2
```

Post-walkthrough fixes and evidence:

```text
3acd132 jobs: carry database payloads across the agent wire
4a93448 jobs: route database jobs through the agent
842f3fc database: map existing-database errors
ab169b8 web: refresh the database management copy
6eddf1a web: rebuild dist for the database UI walkthrough fixes
2cfed82 docs: record the database UI walkthrough
beacefc jobs: split database job helpers
```

## 1. Scope

This slice adds, for MySQL and PostgreSQL only:

- account list (`mysql.user` / `pg_roles`);
- grant list (`SHOW GRANTS` / `role_table_grants` + schema usage);
- password change with a 0600 admin DSN and one-time approval;
- grant and revoke with an explicit privilege/scope allowlist;
- catalog list with size and current-source marker;
- create database and drop database with approval and typed name;
- audit for every read and write operation.

SQLite returns `database_management_unsupported`. The slice does not add
user creation/deletion, table/row editing, SQL IDE, stats, phpMyAdmin or
remote-agent management.

## 2. Safety rules

- The admin DSN is read from `<data>/secrets/databases/<id>.admin.dsn`; it
  never enters API, logs, audit or a job spec.
- Password change binds approval to source + user + host; the password itself
  is never stored in an approval payload, audit event or log.
- Grant/revoke bind approval to source + user + host + scope + sorted
  privileges. Scope must be `db.*`, `db.table`, `schema.*` or `schema.table`
  according to the engine.
- Privilege allowlist: MySQL table/database privileges; PostgreSQL table
  privileges. `GRANT OPTION`, wildcard grants and arbitrary SQL are rejected.
- Create/drop require the database name typed twice; drop also requires an
  approval nonce and refuses system databases and the registered source
  database.
- All identifiers are validated and quoted; no user value is concatenated
  into SQL without a validator.

## 3. Real database integration

Environment:

- MySQL 8.4.13, `127.0.0.1:13306`, `appdb`;
- PostgreSQL 16.16, `127.0.0.1:15432`, `appdb`;
- read-only accounts for the source, superuser accounts for management.

`TestUserManagementMySQLIntegration` and
`TestUserManagementPostgresIntegration` proved:

- a fresh probe account appears in the user list with no grants;
- granting `SELECT` on `notes` makes a real probe connection able to query;
- revoking `SELECT` makes the same query fail;
- changing the password makes the new password work and the old one fail;
- create/drop a probe database through the catalog approvals;
- dropping the registered source database returns `database_permission`;
- dropping a system database returns `database_catalog_invalid`;
- probe role/database cleanup leaves no residue.

The browser walkthrough in `docs/evidence/M4-database-ui-walkthrough.md` also
passed for real MySQL, PostgreSQL and SQLite sources. It found two product
bugs in the job wire (database payload dropped by `Submit`; database kinds not
routed to the agent) and the generic existing-database error. Both job bugs
are fixed on the backup PR branch so PR #25 ships a working backup job.

## 4. Gates

Linux, Go 1.23.4, clean bundle clone at `beacefc`:

```text
go test ./...            42 ok packages, 0 FAIL
make units-check         units match install.sh
make lint-arch           lint-arch: 0 violation(s)
go vet ./...             PASS
make verify-clean        tree matches HEAD
GOOS=linux make build    PASS
make verify-version      beacefc == HEAD
pnpm typecheck           PASS
pnpm build               PASS
lint-web                 0 violation(s)
```

Full output: `docs/evidence/logs/M4-database-users-gate.log`.

## 5. Deviations and unverified items

- The branch is stacked on `feat/m4-database-backup` because it uses the
  backup slice's `Source.Database` index and UI shell. The PR base is the
  backup branch until that PR merges; then it should be retargeted to master.
- Browser walkthrough of the “用户与库” tab was not performed. Typecheck,
  build and lint-web pass; screenshots/HAR are unverified.
- MySQL 8.4 was tested; MariaDB 11 was not run separately.
- PostgreSQL role memberships and database-level CONNECT grants are not
  listed; the grant list covers table and schema USAGE grants.
- User creation/deletion, stats, table/row editing and SQL IDE are out of
  scope for this slice.
- SQLite management remains unsupported.

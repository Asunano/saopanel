# M4-A MySQL/Postgres read-only sources: acceptance

Status: MySQL and Postgres read-only registration, schema, preview/query,
redaction, session-level read-only enforcement, permission probing, timeout
handling and secret cleanup are implemented and accepted on Linux.

Branch: `feat/m4-database-readonly-mysql-pg`

```text
backend:  d0b202f database: add read-only MySQL and Postgres sources
postgres: 0a3c29b database: read Postgres primary keys from pg_catalog
ui hint:  2cb75d6 web: describe read-only mode for all engines
code head: 0a3c29b
base:     9f6fe91
```

The screenshots and logs in this document are from the final panel build at
`0a3c29b`; the following docs commit only records this evidence.

## 1. Scope

This increment adds the MySQL/Postgres half of M4-A. It does not touch M3 site,
certificate, PHP runtime or backup semantics, does not change
`internal/modules/site/service.go`, and does not implement M4-B container
management.

The shared linter file `internal/tools/lintarch/safety.go` gained one narrow
credential-store exemption for `internal/modules/database/secrets.go`. That
file is the only place in the module that stages, reads and removes panel-owned
DSN files, analogous to the existing agent token and AI provider key. The
database module still has no general file-write door.

## 2. Environment

- Linux x86_64 test host, Go 1.23.4.
- MySQL 8.4.13 in a disposable Docker container, loopback `127.0.0.1:13306`.
- PostgreSQL 16.16 in a disposable Docker container, loopback
  `127.0.0.1:15432`.
- A separate panel data directory and a loopback-only panel process. No
  `0.3.0-s1` data, site configuration, Nginx instance or M3 site was used.
- Database passwords were test-only and never committed. The evidence contains
  redacted DSNs only.

The test databases contained `notes` and `users`; `users` had a unique index
and sensitive `password`/`token` columns. The read-only accounts had only
`SELECT`/metadata privileges; separate write accounts were used to prove
registration rejects them.

## 3. Real database acceptance

Command:

```bash
SAOPANEL_TEST_MYSQL_RO_DSN=... \
SAOPANEL_TEST_MYSQL_RW_DSN=... \
SAOPANEL_TEST_POSTGRES_RO_DSN=... \
SAOPANEL_TEST_POSTGRES_RW_DSN=... \
go test ./internal/modules/database \
  -run 'TestRemote(MySQL|Postgres)Integration' -count=1 -v
```

Result: both tests PASS.

[`M4-A-mysql-pg/logs/integration.log`](M4-A-mysql-pg/logs/integration.log)

Covered:

- read-only DSN registration; write-capable account rejected with
  `database_permission`;
- `SHOW GRANTS` / `pg_roles` / database and table write-privilege checks;
- schema: tables, columns, primary keys, indexes, row estimates where available;
  Postgres primary-key columns come from `pg_catalog`, because
  `information_schema` hides constraints from a read-only role;
- preview and query with `password` and `token` returned as `[redacted]`;
- query-disabled behavior before explicit enablement;
- multi-statement and write/DDL rejection;
- driver/session write attempt rejected by the read-only transaction;
- statement timeout (`database_timeout`) for an expensive MySQL query and
  `pg_sleep`;
- secret file mode exactly `0600`;
- unregister removes the secret file;
- audit events for register, schema, query-enabled, preview, query and
  unregister.

No DSN, password or secret-file content appears in the integration log.

## 4. Browser walkthrough

The final panel binary (`6fc784c`) ran on the test host with a separate data
directory and a loopback-only listener. A local SSH tunnel reached it from a
headless Chrome session through CDP. The regular panel build was used; the test
configuration disabled only the entrance gate.

The walkthrough covered:

1. login and open `/database`;
2. open the registration dialog and confirm engine choices: SQLite (disabled
   because `sqlite_allow_dirs` is empty), MySQL, PostgreSQL;
3. register the real MySQL read-only source through the dialog;
4. register the real Postgres read-only source through the dialog;
5. open MySQL and Postgres details and inspect real schema;
6. enable query on Postgres, run
   `SELECT password, token FROM users ORDER BY id`, and confirm two
   `[redacted]` values;
7. run `INSERT ...` and confirm `database_read_only: write statements are not
   allowed` (HTTP 403 in the panel log).

Screenshots:

- [`M4-A-mysql-pg/database-list.png`](M4-A-mysql-pg/database-list.png)
- [`M4-A-mysql-pg/database-detail.png`](M4-A-mysql-pg/database-detail.png)
- [`M4-A-mysql-pg/database-postgres.png`](M4-A-mysql-pg/database-postgres.png)
- [`M4-A-mysql-pg/database-query.png`](M4-A-mysql-pg/database-query.png)
- [`M4-A-mysql-pg/database-write-denied.png`](M4-A-mysql-pg/database-write-denied.png)

Browser summary:

[`M4-A-mysql-pg/browser.txt`](M4-A-mysql-pg/browser.txt)

Panel log, including audit rows:

[`M4-A-mysql-pg/logs/panel.log`](M4-A-mysql-pg/logs/panel.log)

The redacted DSNs in the detail page contain `***` (MySQL) or `REDACTED`
(Postgres); the passwords do not appear in the page or log.

## 5. Linux gates at final head

Final code head: `0a3c29b`.

```text
go test -count=1 ./...     all packages pass
make lint-arch             0 violation(s)
go vet ./...              pass
make units-check          units match install.sh
make verify-clean         tree matches HEAD (0a3c29b)
GOOS=linux GOARCH=amd64 make build  pass
./bin/saopanel -version   commit 0a3c29b, linux/amd64
make verify-version       panel commit 0a3c29b == HEAD
```

Full log:

[`M4-A-mysql-pg/logs/gate.log`](M4-A-mysql-pg/logs/gate.log)

Web gates for the same source:

```text
pnpm typecheck            pass
pnpm build                pass
lint-web                  0 violations
```

## 6. Explicitly unverified

- Production-sized MySQL/Postgres schemas and query-planner behavior.
- TLS/verified DSNs and non-loopback database network paths.
- MySQL/Postgres versions other than the containers above.
- Remote agent database access.
- arm64 database test execution.
- Official release packaging, app mirror publication and installation.
- M4-B container detection/management.

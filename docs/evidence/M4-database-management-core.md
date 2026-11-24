# M4 database management core: acceptance

Status: management gate complete for the first vertical slice. User/grant,
database backup/import and phpMyAdmin are later slices.

Branch: `feat/m4-database-management-core`

```text
code: fb83146 database: add the explicit management gate
head: 9ed792c web: hide the zero management timestamp
base: 3aeabdc
```

## 1. Scope

This slice adds only the management gate:

- a second, independent admin DSN file per MySQL/Postgres source;
- `management_enabled` persisted in `sp_database_sources`;
- explicit admin-only enable/disable with typed source-id confirmation;
- audit for enable/disable and permission failures;
- admin role propagation through HTTP module handlers and invoke tools;
- a Management tab and API gate;
- SQLite management state without an admin DSN.

It does not yet implement users, grants, password changes, create/drop
database, dump/import/backup or phpMyAdmin.

## 2. Data and secrets

Migration `0021_database_management.sql` adds:

```text
management_enabled
admin_secret_ref
managed_at
```

Admin DSNs live in `<data>/secrets/databases/<id>.admin.dsn` with directory
`0700` and file `0600`. The source row stores only the reference. API, logs,
audit and the UI never receive the admin DSN. SQLite has no admin DSN.

Management is disabled by default. Enabling requires:

- an authenticated `admin` role;
- a literal source-id confirmation;
- for MySQL/Postgres, a writable admin DSN that passes a probe.

## 3. Real database integration

MySQL 8.4.13 and PostgreSQL 16.16 containers were used with read-only and
write-capable accounts. The existing read-only path still rejects writes.
The new management gate:

- opened the admin DSN separately from the read-only DSN;
- stored the admin secret at `0600`;
- reported `management_enabled=true` without exposing the secret;
- disabled management and removed the admin secret;
- wrote `database.management_enable` / `database.management_disable` audit
  events.

Integration log:

[`M4-database-management-core/logs/integration.log`](M4-database-management-core/logs/integration.log)

The command was:

```bash
SAOPANEL_TEST_MYSQL_RO_DSN=... \
SAOPANEL_TEST_MYSQL_RW_DSN=... \
SAOPANEL_TEST_POSTGRES_RO_DSN=... \
SAOPANEL_TEST_POSTGRES_RW_DSN=... \
go test ./internal/modules/database -run 'TestRemote' -count=1 -v
```

## 4. Browser walkthrough

The final panel binary (`9ed792c`) ran with a separate loopback-only data
directory. A Chrome Headless CDP session:

1. opened `/database`;
2. opened the MySQL source;
3. selected the Management tab;
4. submitted a one-time admin DSN and typed `mysql-app`;
5. saw `已开启`, `管理凭据已保存`, and the managed timestamp;
6. confirmed the admin DSN was not displayed.

Screenshot:

[`M4-database-management-core/management.png`](M4-database-management-core/management.png)

Panel log:

[`M4-database-management-core/logs/panel.log`](M4-database-management-core/logs/panel.log)

## 5. Gates at head

```text
go test -count=1 ./...               all packages pass
make lint-arch                       0 violations
go vet ./...                         pass
make units-check                     pass
make verify-clean                    tree matches HEAD (9ed792c)
GOOS=linux GOARCH=amd64 make build   pass
./bin/saopanel -version              commit 9ed792c
make verify-version                  pass
```

Full log:

[`M4-database-management-core/logs/gate.log`](M4-database-management-core/logs/gate.log)

Web:

```text
pnpm typecheck   pass
pnpm build       pass
lint-web         0 violations
```

## 6. Explicitly not in this slice

- users/grants/password;
- create/drop database;
- dump/import/export/backup/restore;
- phpMyAdmin app entry;
- SQLite file create/delete;
- M4-B container.

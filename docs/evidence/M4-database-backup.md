# M4 database backup, restore and SQL import: acceptance

Status: backup slice complete; users/grants and phpMyAdmin remain later
slices.

Branch: `feat/m4-database-backup`

```text
code:  5768582 database: add backup, restore and SQL import jobs
ui:    6937187 web: rebuild dist for the database backup tab
base:  ce41e88
```

Post-walkthrough fixes:

```text
39ff102 jobs: carry database payloads across the agent wire
4cb9643 jobs: route database jobs through the agent
```

## 1. Scope

This slice adds:

- independent database backup directories under
  `<data>/backups/databases/<source-id>/`;
- SQLite `backup` / `dump` / `export` / `restore` using SQLite itself;
- MySQL and PostgreSQL `backup` / `dump` / `export` / `restore` through
  `mysqldump`, `mysql`, `pg_dump` and `psql`;
- MySQL/PostgreSQL `.sql` import through a streamed upload and a job child;
- approval for restore/import, bound to the source, the file name and the
  target database name;
- disk guard, 50 MB/s stream limit, `.tmp` + rename, and retention (7 per
  source);
- a Backup tab with create, SQL dump, export, restore and import.

It does not add users, grants, password changes, create/drop database or
phpMyAdmin. SQLite import stays deferred.

## 2. Data and secrets

```text
<data>/backups/databases/<id>/backup-*.db|sql
<data>/tmp/db-jobs/<id>-<nano>.pass        0600, one job
<data>/tmp/db-imports/<id>-<random>.sql    0600, deleted by the job
```

The admin DSN is read from
`<data>/secrets/databases/<id>.admin.dsn` only when a job is created. The job
receives a one-time password file, never the DSN; job spec, argv, logs, audit
and API never carry the password. Restore/import consume a nonce bound to
`id + filename + target database`; the target name must be typed by the user.

## 3. Job semantics

- Remote dumps write to `archive.tmp`; the job fsyncs and renames only after
  the tool exits zero.
- Remote restore first writes a safety dump, imports the archive, and on
  failure imports the safety dump back.
- SQLite dump uses `VACUUM INTO` on a read-only connection, so WAL-only
  transactions are included. SQLite restore snapshots the current file the
  same way, replaces the main file atomically, and removes stale `-wal` /
  `-shm`.
- MySQL import is streamed to `mysql` stdin; PostgreSQL import is streamed to
  `psql` stdin. Both use the 50 MB/s limiter.
- Imported uploads are deleted whether the import succeeds or fails; they are
  never treated as retained backups.

### Bug fixed in this slice

The module used to delete the one-time job password immediately after
`Jobs.Submit`. A queued child then found no secret. The secret now belongs to
the child after a successful submit; the module removes it only when submit
fails. Orphans older than 24h are swept at module start.

## 4. Real database integration

Environment:

- MySQL 8.4.13 container, loopback `127.0.0.1:13306`, `appdb`;
- PostgreSQL 16.16 container, loopback `127.0.0.1:15432`, `appdb`;
- host PostgreSQL 16.16 / MariaDB 10.11 dump clients;
- read-only accounts `saopanel_ro`, write-capable accounts for restore.

`TestDatabaseToolIntegration` proved, for both engines:

- create a probe table and row;
- dump to a file;
- delete the row;
- restore and read the row back;
- dump again, delete, import through the `import` operation, read the row
  back and verify the uploaded archive was removed;
- the probe table was dropped by test cleanup.

`TestRemoteMySQLIntegration` and `TestRemotePostgresIntegration` proved the
read-only path still rejects writes and the management DSN remains separate.
`TestStartImportStagesFileAndQueuesJob` and
`TestImportApprovalIsBoundToFileAndTarget` prove the upload, job spec and
approval binding.

## 5. Gates

Linux, Go 1.23.4, clean bundle clone at `4cb9643`:

```text
go test ./...            42 ok packages, 0 FAIL
make units-check         units match install.sh
make lint-arch           lint-arch: 0 violation(s)
go vet ./...             PASS
make verify-clean        tree matches HEAD
GOOS=linux make build    PASS
make verify-version      commit 4cb9643 == HEAD
pnpm typecheck           PASS
pnpm build               PASS
lint-web                 0 violation(s)
```

Full output: `docs/evidence/logs/M4-database-backup-gate.log`.

The web build was produced on Windows and committed as `web/dist`; the Linux
build above embeds that committed dist. The Windows gate is not a substitute
for a Linux `pnpm build`, but the dist was rebuilt with the same lockfile and
then compiled into the Linux binary.

## 6. Deviations and unverified items

- Browser walkthrough of the Backup tab was not performed. Typecheck, build
  and lint-web pass; screenshots/HAR are unverified.
- PostgreSQL restore/import requires a role that owns the dumped objects.
  `pg_dump --clean` emits `DROP` statements; a role with `ALL` privileges but
  no ownership fails with `must be owner of ...`. The tested restore used the
  `postgres` role. The UI/API do not yet probe ownership before submit.
- SQLite `VACUUM INTO` is not rate-limited; the 50 MB/s limiter covers remote
  dump streams, import stdin and file copies.
- MySQL 8.4 was tested; MariaDB 11 was not run separately.
- SQLite import is not implemented (restore only).
- Remote-agent database jobs and remote backup providers are out of scope.

## 7. UI walkthrough regression fixes

The browser walkthrough on the stacked candidate found two product bugs that
made every database job stay `starting`:

- `jobs.Submit` persisted only a site backup payload; `Spec.Database` was
  dropped, so the agent got a job without paths or credentials. Fixed by
  `39ff102`.
- `jobs.privileged` did not list `database_dump` / `database_import`, so
  dispatch marked the row starting and never handed it to the agent. Fixed by
  `4cb9643`.

The full walkthrough, including real MySQL/Postgres/SQLite backup, restore,
clone and delete, is recorded in
`docs/evidence/M4-database-ui-walkthrough.md`.

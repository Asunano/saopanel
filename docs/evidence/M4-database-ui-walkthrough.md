# M4 database Backup and Users UI: browser walkthrough

Candidate: `feat/m4-database-users` at `4a93448` (includes PR #25 backup
commits), deployed in a dedicated Debian 12 + systemd container with the
candidate panel and agent.

## 1. Environment

```text
panel         0.0.0.0:18150 in saopanel-m4-ui
agent         systemd container, connected
SQLite        /sqlite/app.db
MySQL         8.4.13, 127.0.0.1:13306, appdb
PostgreSQL    16.16, 127.0.0.1:15432, appdb
browser       Playwright + local Chrome, 1440x1100
```

Admin login was performed through the real login form. Sources were registered
through the API (SQLite, MySQL read-only, Postgres read-only); management was
enabled with the real admin DSNs before the Backup/Users walkthrough.

## 2. Backup tab

SQLite:

- empty state, create, list, restore and typed delete all passed;
- clone is intentionally hidden (SQLite clone is unsupported);
- import shows the SQLite “use restore” note;
- Backups tab shows no stale error after refresh.

MySQL:

- empty state, create, list and restore passed;
- clone to `ui_clone_db` passed and the target appeared in the catalog;
- typed delete removed the backup and returned to empty state;
- loading state captured with the backups API delayed.

PostgreSQL:

- empty state, create, list, restore, clone to `ui_pg_clone_db` and typed
  delete passed.

The `database_error` screenshots are the real existing-database failure path
before the error-code mapping fix; the fixed server returns
`database_exists`.

## 3. Users and catalog

MySQL (`ui_probe@%`) and PostgreSQL (`ui_probe`):

- account list and grant list loaded;
- password modal masked the input and the password did not appear in the DOM
  after submit; the new password worked in a real database connection;
- grant/revoke of `SELECT` on `notes` changed the real database permissions;
- create/drop `ui_probe_db` with typed confirmation passed;
- the current source database (`appdb`) had its delete button disabled and the
  server would reject it;
- SQLite shows `database_management_unsupported` unsupported text.

## 4. Real bugs found and fixed

The walkthrough found three product bugs, not just CSS:

1. `jobs.Submit` persisted only `Spec.Backup`; `Spec.Database` was dropped.
   The agent received a database job without its payload and the job stayed
   `starting`. Fixed by `3acd132`.
2. `jobs.privileged` did not include `database_dump` / `database_import`, so
   dispatch never handed those jobs to the agent. Fixed by `4a93448`.
3. MySQL 1007 and PostgreSQL 42P04 were mapped to `database_error`; the UI now
   gets `database_exists` (`842f3fc`).

The stale Management tab copy (“users/grants are later slices”) was also fixed
(`ab169b8`).

## 5. Evidence

Screenshots, console logs and HAR archives are under
`docs/evidence/M4-database-ui/`:

- `sqlite-backup-*`, `sqlite-users-unsupported.png`;
- `mysql-backup-*`, `mysql-user-*`, `mysql-catalog-*`;
- `postgres-backup-*`, `postgres-user-*`, `postgres-catalog-*`;
- `*.har.zip` for all three sources.

## 6. Unverified

- The loading screenshot shows the refresh button state, not a full skeleton;
  there is no list-level skeleton in this component.
- PostgreSQL test container uses trust authentication on loopback; the new
  password was accepted, but “old password rejected” is not observable without
  changing `pg_hba.conf`.
- Clone failure rollback (job drops the new database) was unit/route tested but
  not forced in the browser.
- Mobile viewport was not walked in this round.
- MariaDB 11 was not run separately.


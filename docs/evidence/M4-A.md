# M4-A SQLite read-only inventory: acceptance

Status: SQLite vertical slice implemented and accepted. The later MySQL/
Postgres increment is recorded in
[`M4-A-mysql-pg.md`](M4-A-mysql-pg.md); M4-B container work remains out of
scope.

Branch: `feat/m4-database-readonly-sqlite`

```text
product code: ab73a1e
test head:    4b05afe
base:         16b2a11
```

The product code is the same at `ab73a1e` and `4b05afe`; the later commits
split the HTTP test from the SQL tests and add byte-limit/unregister-audit
coverage.

## 1. What was added

- `migrations/0020_database_sources.sql` with `sp_database_sources`.
- `internal/modules/database`:
  - explicit SQLite registration with a stable slug id;
  - canonical `filepath.Abs` + `EvalSymlinks` path validation;
  - allowlist `database.sqlite_allow_dirs` (empty by default);
  - rejection of `..`, symlink escapes, non-regular files, the panel's own
    `saopanel.db`/WAL/SHM and app/agent internal databases;
  - `mode=ro` + `PRAGMA query_only=ON`;
  - `database.list`, `database.register`, `database.unregister`,
    `database.schema`, `database.preview`, `database.query`,
    `database.set_query_enabled`;
  - 200-row / 256 KiB / 5 s / 8 KiB SQL / one concurrent query per DB;
  - preview 20 rows / 16 KiB;
  - column/value redaction and stable error codes;
  - audit for register, unregister, schema, preview, query and
    query-enabled.
- `web/src/views/database`:
  - list/register UI;
  - schema tree;
  - preview and read-only SQL query;
  - query-enabled switch;
  - redaction/truncation indicators.
- `deploy/config.example.yaml` documents `database.sqlite_allow_dirs`.

## 2. Real SQLite acceptance

The acceptance target is a real SQLite file:

```text
/root/m4-demo/db/app.db
```

It contains:

```text
notes (table): id, body                 (250 rows)
users (table): id, name, password, token (3 rows)
user_names (view): id, name
```

API evidence:

- [`M4-A/logs/databases.json`](M4-A/logs/databases.json)
- [`M4-A/logs/schema.json`](M4-A/logs/schema.json)
- [`M4-A/logs/preview.json`](M4-A/logs/preview.json)
- [`M4-A/logs/query.json`](M4-A/logs/query.json)
- [`M4-A/logs/write-denied.json`](M4-A/logs/write-denied.json),
  status `403`
- [`M4-A/logs/target-schema.txt`](M4-A/logs/target-schema.txt)

Preview/query rows return `[redacted]` for `password` and `token`, with
`redacted_columns` in the response. The denied write returns:

```json
{"error":{"code":"database_read_only","message":"write statements are not allowed"},"ok":false}
```

The target file hash was identical before and after the API read/query run:

[`M4-A/logs/target-hash-before.txt`](M4-A/logs/target-hash-before.txt)
[`M4-A/logs/target-hash-after.txt`](M4-A/logs/target-hash-after.txt)

```text
fb341520aace04b24402f9b11dbe5033c1d3ad6edcbf24e4218d90487fd61819
```

## 3. Browser walkthrough

The test panel ran on the test host at `127.0.0.1:18130` with its own data
directory `/root/m4-demo/panel`; no M3 site/certificate/backup data was used.
The browser reached it through an SSH local port forward.

The UI walkthrough covered:

1. open `/database`;
2. register the real SQLite file through the dialog;
3. open the schema tree and inspect `notes`, `users` and `user_names`;
4. switch query on;
5. preview `users` and see `password`/`token` redacted;
6. run `SELECT id, name, password, token FROM users ORDER BY id` and see the
   same redaction;
7. run `INSERT ...` and see `database_read_only: write statements are not
   allowed`.

Screenshots:

- [`M4-A/database-empty.png`](M4-A/database-empty.png)
- [`M4-A/database-list.png`](M4-A/database-list.png)
- [`M4-A/database-schema.png`](M4-A/database-schema.png)
- [`M4-A/database-preview.png`](M4-A/database-preview.png)
- [`M4-A/database-query.png`](M4-A/database-query.png)
- [`M4-A/database-write-denied.png`](M4-A/database-write-denied.png)

Network HAR (cookies and static bodies removed):

[`M4-A/browser.har`](M4-A/browser.har)

Final script result:

[`M4-A/browser.txt`](M4-A/browser.txt)

```text
unexpected: []
expected403: 1
schema: true
previewRedacted: true
queryRedacted: true
writeDenied: true
```

The expected 403 is the denied write request; it is the API's correct
response, not a UI error.

## 4. Audit

The panel log contains the expected events:

[`M4-A/logs/audit.log`](M4-A/logs/audit.log)

```text
database.register
database.schema
database.query_enabled
database.preview
database.query
database.query error=database_read_only
```

The query audit carries `sql_sha256`, a literal-redacted `sql_preview`, row
count, byte count, duration and truncation. The denied write records the
error code only.

## 5. Gates

Linux clean clone at `4b05afe`:

[`M4-A/logs/gate.log`](M4-A/logs/gate.log)

```text
go test -count=1 ./...   all packages pass, including internal/modules/database
make lint-arch           0 violations
go vet ./...             passed
make verify-clean        tree matches HEAD (4b05afe)
GOOS=linux make build    passed
```

Web:

[`M4-A/logs/web-gate.log`](M4-A/logs/web-gate.log)

```text
pnpm typecheck           passed
pnpm build               passed
lint-web                 0 violations
```

### Pre-existing `make units-check` issue

`make units-check` still fails on this tree for a reason unrelated to M4-A:
`scripts/gen-units.sh` expects `install.sh --dry-run --tiny` to emit separate
`saopanel-tiny.service` / `saopanel-agent-tiny.service` files, while the
current installer writes a single `saopanel.service` with tiny content. This
also fails on `16b2a11` before M4-A and was not changed here. It is reported
separately rather than folded into the M4-A commit.

## 6. Explicitly unverified

- MySQL and Postgres: not implemented in M4-A.
- M4-B container detection: not started.
- Production-sized databases and query-planner performance: not tested.
- Remote nodes / remote database access: not in M4-A.
- The browser panel was built with `go build` for the test (`vdev`), not a
  release package.
- `make units-check`: pre-existing failure described above.

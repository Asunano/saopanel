# P8-6 shared panel DB: node_writer_leases across two panel processes

Status: **PASS (lease + shared-DB hardening)** after the 2026-12-07 follow-up.
`node_writer_leases` still coordinates two panel processes on one SQLite
database: one writer per node, 423 for the other panel, epoch-monotonic
release/expiry/force. The two blockers recorded by the first run are fixed:

1. the panel audit log is now one hash chain across processes, with
   `audit_head` (migration 0046) as the single committed head;
2. a concurrent first boot is serialized by `<db>.migrate.lock`, so the loser
   waits and both panels start against one migration set.

A third shared-root defect is also fixed: liveness markers are per panel
(`panel-<id>.pid/.heartbeat`), so one panel cannot clear another's "restore is
unsafe" signal. The audit archive and snapshot purge take a `panel_locks` row
(migration 0047), making each pass single-runner. The residual constraints are
listed in §12; the important one is that this remains a same-host, local-storage
model because SQLite WAL does not work on NFS/SMB.

```text
acceptance:  scripts/accept-p8-shared-db-lease.sh  ->  exit 0
checkout:    9d4a759 (+ uncommitted P8 work; this follow-up adds the files in §8)
date:        2026-12-07 UTC
host:        Linux x86_64, Go 1.23.12, modernc SQLite driver, sqlite3 CLI 3.40.1
run:         bash scripts/accept-p8-shared-db-lease.sh  ->  exit 0
             (LEASE PASS / SQLITE PASS / MODEL PASS; 31 PASS lines in this
             record, 0 FAIL)
count note:  this record's run is the 31 lease/model checks in §2. The script
             later gained the five direct-overview read checks in its `3b` section, so
             the final P8 matrix records 36 PASS lines for this step
             (31 + 5, P8-acceptance.md §4.10). The difference is a script
             revision, not a changed result.
final node:  c26d60669fc3cdc8 (generated per fresh DB; a rerun prints a different id)
final state: node_writer_leases 0 rows; nodes.writer_epoch=5; schema_migrations=47
```

## 1. Model under test and shape

The operator chose "panels share one panel DB" for the cross-panel lease. This
run implements that shape on one host, with one data root and therefore one
`state/saopanel.db`:

```text
build/p8-shared-db-lease.<pid>/run/           one root, one panel DB
  state/saopanel.db                           shared by both panels
  state/secrets/auth.key                      one auth key
  state/node.token, etc/agent/api.token       one agent/loopback credential
  etc/agent/panel_ed25519.pub                 one panel approval key
  |
  +-- saopanel  SAOPANEL_PANEL_ID=panel-a  127.0.0.1:$PORT_A
  +-- saopanel  SAOPANEL_PANEL_ID=panel-b  127.0.0.1:$PORT_B
  +-- saopanel-agent                       127.0.0.1:$AGENT_API_PORT
```

Host mode is the smallest faithful version of the model: the container
equivalent is one named volume mounted into both panel containers, which is the
same local filesystem and the same SQLite guarantees. Host mode also creates no
Docker resources at all.

The agent exists so the write path is real end to end: A's approved
`PUT /api/v1/files/content` acquires the lease, then the BFF calls the agent's
loopback API, which writes the file. B's write is refused by the lease guard
**before** the transport, so no agent call happens; the absent file is the
proof.

## 2. Checks and evidence

Every row is a `PASS` line from the recorded clean run of
`scripts/accept-p8-shared-db-lease.sh`. Node ids are generated per fresh DB, so
a rerun prints a different id; the write digest, epochs and 423 bodies are
stable.

The 31 rows below are the lease/SQLite/model checks. The same script now also
runs a `3b` section that reads B's roster through the direct-overview route and
prints five more PASS lines, so the final matrix records **36 PASS lines** for
this step (31 + 5; `docs/evidence/P8-acceptance.md` §4.10). This record was
written before that section was added and was not re-run for this documentation
correction; the lease result above is unchanged.

| # | Check | Evidence |
|---|-------|----------|
| 1 | Current checkout built into a private temp tree; no image, no git add/commit | `built saopanel and saopanel-agent from the current checkout into a private temp tree` |
| 2 | Panel A on the shared root and DB | `panel A up on 127.0.0.1:18091 with SAOPANEL_PANEL_ID=panel-a and …/run/state/saopanel.db` |
| 3 | One agent online, home node created in the shared DB | `one agent (data root = the same state root) is online: panel A sees its home node` |
| 4 | Panel A sees node `c26d60669fc3cdc8` (`localhost`) online | `A node row c26d60669fc3cdc8 (localhost) is online in the shared panel DB` |
| 5 | Both processes hold the same DB inode open | `both panels have …/state/saopanel.db open (inode 65025:3543265); distinct identities panel-a/panel-b on ports 18091/18092` |
| 6 | Per-panel liveness markers exist for both processes | `per-panel liveness markers exist: panel-panel-a.pid and panel-panel-b.pid hold each process pid` |
| 7 | A's session authenticates on B (shared auth key + sessions table) | `A's session cookie authenticates on B: one shared auth.key and sessions table (same auth key/session)` |
| 8 | The same node row is visible from both panels | `the same node row c26d60669fc3cdc8 (name 'localhost') is visible from A and B; no lease yet` |
| 9 | SQLite runtime: WAL, integrity while both run | `WAL is active and integrity_check=ok while both processes have the DB open` |
| 10 | A's real write acquires the lease and writes the file | `A's write landed (sha=5e74e95c21cc) and set holder=panel-a epoch=1; B's list view reads the same row from the same DB` |
| 11 | B's write is 423, not a second writer | `B got 423 node_write_lease_conflict holder=panel-a epoch=1; no B file, no second lease row, no epoch bump` |
| 12 | A's graceful exit removes only A's marker | `A's graceful exit removed only panel-panel-a.pid; panel-panel-b.pid still marks B live` |
| 13 | A's graceful exit releases; `writer_epoch` is kept | `A's graceful exit released its lease row; nodes.writer_epoch stayed 1 (monotonic, never reused)` |
| 14 | B acquires after the release with a new epoch | `the release let B acquire holder=panel-b epoch=2 and write its file; the epoch advanced past A's 1` |
| 15 | A restart sees B's lease; its session still works | `A restarted against the shared DB, its session still works and it sees holder=panel-b epoch=2` |
| 16 | A is refused while B holds | `A got 423 holder=panel-b epoch=2; the holder did not move and no file was written` |
| 17 | B force takeover bumps the epoch (self-takeover) | `B's explicit force takeover kept holder=panel-b and bumped the epoch 2 -> 3 (a self-takeover still bumps)` |
| 18 | A is refused after that force | `A got 423 holder=panel-b epoch=3 after the takeover` |
| 19 | Force is audited with actor/holder/epoch | `force is audited with actor=admin holder=panel-b epoch=3 previous=panel-b epoch 2 (DB row + process log)` |
| 20 | An expired row is free (test-only clock simulation) | `the expired B row was free: A acquired epoch 4 and wrote; B then got 423 holder=panel-a epoch=4` |
| 21 | 6 parallel writes per panel + 12 parallel reads | `6 parallel A writes = 200, 6 parallel B writes = 423 only, 12 parallel reads = 200; one lease row left, no B file` |
| 22 | No lock/busy/corruption/audit-drop error under load | `neither panel logged a lock/busy/corruption/audit-drop error during the concurrent load` |
| 23 | B force-takes A's live lease, then writes | `the forced holder wrote immediately (adopted epoch 5, renewed it and wrote its file)` |
| 24 | A is refused after the cross-panel force | `B force-took A's live lease (holder=panel-b epoch 5, bumped from A's 4); A's next write got 423` |
| 25 | Cross-panel force is audited | `force is audited with actor=admin holder=panel-b epoch=5 previous=panel-a epoch 4 (DB row + process log)` |
| 26 | Audit chain links across both processes, no fork | `panel audit hash chain links across both processes; no fork` (the script also checks `audit_head` = last row hash) |
| 27 | Concurrent first boot on an empty DB, 3/3 attempts | `concurrent empty-DB bootstrap succeeded in 3/3 attempts with one migration set (47)` |
| 28 | Both panels restart simultaneously on the existing DB | `both panels restarted simultaneously on the existing DB, both healthy, same node row, no lease (graceful release)` |
| 29 | Both panel markers are removed by their own process | `both panel liveness markers were removed by their own process; no marker is left to block a restore` |
| 30 | Final DB state | `final SQLite state: WAL, integrity_check=ok, quick_check=ok, no foreign-key rows, no rollback journal` |
| 31 | No errors across the whole run | `no lock/busy/corruption/audit-drop error in either panel log across the whole run` |

### 2.1 The lease state machine as observed

`node_writer_leases` is the authoritative table; `nodes.writer_panel_id` /
`nodes.writer_epoch` is the list-view mirror written in the same transaction
(`internal/core/nodehub/leases_acquire.go`). The observed sequence:

| step | actor | HTTP | `node_writer_leases` row | `nodes.writer_epoch` |
|------|-------|------|--------------------------|----------------------|
| A real write | panel-a | 200 | `panel-a`, epoch 1 | 1 |
| B real write | panel-b | 423 | `panel-a`, epoch 1 | 1 |
| A graceful exit | panel-a | — | *(row deleted)* | 1 |
| B real write | panel-b | 200 | `panel-b`, epoch 2 | 2 |
| A restarts, writes | panel-a | 423 | `panel-b`, epoch 2 | 2 |
| B force takeover | panel-b | 200 | `panel-b`, epoch 3 | 3 |
| A writes | panel-a | 423 | `panel-b`, epoch 3 | 3 |
| row expired, A writes | panel-a | 200 | `panel-a`, epoch 4 | 4 |
| B writes | panel-b | 423 | `panel-a`, epoch 4 | 4 |
| B force-takes A's live lease | panel-b | 200 | `panel-b`, epoch 5 | 5 |
| B writes (forced holder adopts) | panel-b | 200 | `panel-b`, epoch 5 | 5 |
| A writes | panel-a | 423 | `panel-b`, epoch 5 | 5 |

The conflict never became a second writer: at the B-conflict row the lease row
count was still 1, the holder/epoch were unchanged, and B's target file did not
exist. The 423 body carries the holder, epoch and expiry
(`internal/api/nodes_write_lease.go`), so an operator can tell whether to wait
for the TTL or use the explicit force route.

The expiry step is a test-only clock simulation: the script sets `expires_at`
to `now - 10` with SQLite and then uses the normal write path. No table, column
or repository rule changed; the repository's `now >= expires_at` comparison is
exactly what decides the takeover. The expiry branch is direction-agnostic; it
was exercised as B-expired → A-acquires because the release case already proved
A-releases → B-acquires.

## 3. Same auth key and session

Both panels read the same `state/secrets/auth.key` and the same `sessions`
table, because the root is shared. Proof used by the script: the cookie jar
created by logging into A answers `200` with
`{"authenticated":true,"user":{"id":1,"username":"admin"}}` on B, and the same
session still authenticates on A after A restarts. This is the "same auth
key/session" required by the model, and it is also a product consequence: see
§7.

## 4. SQLite concurrent open/WAL behaviour

### 4.1 Runtime: safe in this shape

- `PRAGMA journal_mode` is `wal` while both processes are running.
- Both processes open the same DB inode (`/proc/<pid>/fd` → the same path).
- `PRAGMA integrity_check` is `ok` while both are running, after a simultaneous
  restart of both, and at the end; `quick_check` is `ok`,
  `foreign_key_check` returns no rows, and no `saopanel.db-journal` exists.
- 6 parallel writes from each panel plus 12 parallel reads produced exactly
  6×200 (holder) and 6×423 (other panel), with one lease row; no
  `database is locked`, `SQLITE_BUSY`, disk I/O or audit-drop line appeared in
  either panel log.
- The open policy (`internal/core/store/store.go`) is `busy_timeout(5000)`,
  WAL, `synchronous(NORMAL)`, `MaxOpenConns(1)` per process. SQLite serialises
  the writers; the single-connection pool is per process, not global, but the
  DB-level lock plus the timeout is what makes the runtime path safe.

Deployment constraint (SQLite, not this code): WAL needs shared memory and
POSIX locks on the **same local filesystem**. Do not put this DB on NFS/SMB or
on a volume shared across hosts; that is exactly the case where WAL is
documented not to work. The shared-DB model is therefore a same-host model.
If cross-host panels are required, the lease needs an external DB (not
implemented in this checkout).

Residual risk not exercised: a single write transaction longer than 5 seconds
(e.g. a large backup or DDL) can still exhaust `busy_timeout` in the other
process. The runtime load here used short transactions only.

### 4.2 First boot: FIXED by a cross-process migration lock

`store.Open` now acquires an exclusive `flock` on `<db>.migrate.lock` before
the first connection/pragma setup and holds it until the applied-set check and
every pending migration transaction have finished:

```text
store.Open(path)
  flock(LOCK_EX) on path+".migrate.lock"      retry every 50 ms
  PRAGMA busy_timeout/WAL/synchronous/...      loser waits here
  CREATE TABLE IF NOT EXISTS schema_migrations
  for each pending migration: BEGIN; DDL; INSERT; COMMIT
  release flock
```

- The loser waits (context-bounded, 60 s for the open path) and then sees the
  winner's committed `schema_migrations` set, so it applies nothing.
- The lock files are `internal/core/store/lock_unix.go` (Linux/BSD/macOS/
  Solaris `flock`) and `lock_other.go` (portable `O_EXCL` fallback with a
  10-minute stale window). The Windows fallback was compile-checked with
  `GOOS=windows GOARCH=amd64 go build ./internal/core/store`.
- Regression test: `TestOpenSerializesConcurrentFirstBoot` starts four
  independent `store.Open` calls on one empty DB (separate handles, so the
  flock excludes the same way two processes do). All four return, the DB has
  exactly one `schema_migrations` row per migration, and no duplicate version.
- Acceptance: three concurrent cold boots on an empty DB all ended with both
  panels healthy and `migrations=47` each
  (`concurrent empty-DB bootstrap succeeded in 3/3 attempts with one migration
  set (47)`). The old loser errors
  (`UNIQUE schema_migrations.version`, `database is locked`,
  `duplicate column name`, `no such table`) did not appear.

The lock file is left next to the DB after release; that is intentional,
because `flock` ownership is the open file description and unlinking it would
race a new opener. A `<db>.migrate.lock` file therefore does not mean a
migration is running.

## 5. Audit hash chain: FIXED (one committed head, no fork)

Before this fix `SQLSink` cached the last hash in the process
(`internal/core/audit/sqlite.go`), so two panels continued from their own
cached head and forked the trail. Now the head is a database row:

- migration `0046_audit_chain_head.sql` creates
  `audit_head (id INTEGER PRIMARY KEY CHECK (id = 1), hash, updated_at)` and
  backfills `hash` from the last committed `audit_logs` row. A database that
  already forked under the old code keeps its old rows; the new writer links to
  the latest committed hash, and the historical fork is evidence rather than
  something silently repaired.
- Every flush runs one transaction:

  ```text
  UPDATE audit_head SET hash = hash WHERE id = 1   -- take SQLite's writer lock
  SELECT hash FROM audit_head WHERE id = 1         -- committed head
  INSERT audit_logs … prev_hash = head, hash = …   -- whole batch
  UPDATE audit_head SET hash = <last>, updated_at = …
  COMMIT
  ```

  Because the first statement is a write, no second process can interleave an
  insert between the head read and the batch insert. The `UPDATE` is also the
  cross-process chain lock, so no separate advisory lock is needed.
- A busy database is retried (six attempts with backoff) instead of dropping
  the batch. `SQLSink` still has the same queue, `Close` drain and `QueryPage`
  API; the only constructor change is an optional `PanelID` used for the
  archive lock holder.
- `NewSQLSink` no longer caches a hash. It only checks that the `audit_head`
  row exists, so a binary started against an unmigrated/foreign DB fails
  clearly instead of appending to an unknown chain.

Evidence:

- `TestTwoSQLSinksOneChain` opens two independent DB handles on one file, starts
  two sinks, emits 120 events from each concurrently, then verifies every row's
  `prev_hash` equals the previous row's `hash`, `audit_head` equals the last
  row, and a restarted sink appends one more row that still links. This is the
  regression that fails with the old process-cached `prev`.
- The acceptance interleaves A logins and B force events. It reports
  `panel audit hash chain links across both processes; no fork`, with
  `audit_head` equal to the last row (`rows=5` in this run). Previously the
  same probe produced `FAIL model: … broken row id(s): 5`.

## 6. Other consequences of one panel DB

- **Liveness markers are per panel (FIXED).**
  `selfbackup.MarkRunning(dir, panelID)` writes
  `panel-<safe-id>.pid` and `panel-<safe-id>.heartbeat`; the stop function
  removes only this panel's files. `Running(dir)` scans every `panel*.pid` /
  `panel*.heartbeat`, including the legacy `panel.pid`/`panel.heartbeat` names
  from older releases. `cmd/saopanel` passes `cfg.Panel.ID`. Tests cover
  A live + B stop → `Running` true and A's marker still present; both stop →
  false; restore refuses while A is live after B stops; legacy markers still
  count. The acceptance line is
  `A's graceful exit removed only panel-panel-a.pid; panel-panel-b.pid still
  marks B live`.
- **Background loops (partially FIXED).** Migration 0047 adds
  `panel_locks(name PRIMARY KEY, holder, expires_at)`. The audit archive
  (`internal/core/audit/archive.go`) and snapshot purge
  (`cmd/saopanel/services.go`) acquire `audit_archive` / `snapshot_purge` for
  one pass and release it; a loser skips the pass. `panellock` is an advisory
  TTL lock, not a fencing lease. `TestArchiveLockedSkipsWhileAnotherPanelHolds`
  proves a non-holder cannot archive/delete. Idempotent SQL sweeps
  (`auth.sweep`, `approval.sweep`, `nodehub.sweep`) still run in both
  processes, which is safe because each statement is an idempotent update; the
  panel self-backup is not locked (see §12).
- **Presence is per-process, the node row is shared.** With one agent (one
  control anchor), B's `/api/nodes` reports the same node id/name but status
  `offline` while A sees it online: the roster is in memory per panel and only
  A has the agent socket. A direct-mode overview cannot trust a non-anchor
  panel's `status`/presence fields from this model.
- **`writer.Writer` is a single-writer queue per process** (`internal/store/writer`).
  SQLite serialises the SQL, so correctness holds, but the architecture's
  "one writer queue" assumption is local, not global.
- **Force grants a lease the holder's process does not track.** The force
  route (`internal/api/nodes_writer_lease_force.go`) writes the row through
  `internal/core/nodehub/leases_force.go`, but nothing tells the BFF
  `LeaseKeeper` (`internal/bff/lease_keeper.go`) that this panel now holds the
  new epoch. If the forced panel stops before its next write, `ReleaseAll` has
  nothing (or a stale epoch) to release and the row stays until its 90 s TTL;
  the next write adopts the forced epoch and renews it. An intermediate run of
  this acceptance hit this exactly: `FAIL graceful shutdown left 1 lease
  row(s)` after a cross-panel force with no follow-up write. The final script
  performs the intended follow-up write (PASS row 23) and proves the adopt
  path. This is not specific to a shared DB, but it matters for a clean
  handoff between panels.
- **Panel Ed25519 key is one file under the shared root**, so both panels sign
  approvals with the same key and the agent trusts that one key. The planned
  per-panel `pc_` identity separation is lost in the shared-root shape. If only
  the DB is shared (separate state dirs), the agent must trust both keys.
- **`relay_host` rows are shared**, so both panels know every relay Host. If
  DNS/TLS point a relay Host at both, either panel can serve it; there is no
  per-panel relay ownership. Not tested.
- **Non-DB first-boot files remain read-then-write.** `nodehub.LoadOrCreateToken`
  and `panelkey.LoadOrCreate` still read a missing file, generate, and write.
  The migration lock serialises the DB bootstrap but is released before those
  calls, so a truly simultaneous first boot on a brand-new root can still race
  the node token or panel key. The acceptance starts A first, then B, and the
  cold-start probe only asserts HTTP health; this is a documented residual. On
  a new root, initialize one panel first if the agent credential/trust key
  matters (or pre-provision both files).

## 7. Direct-overview and panel-auth gaps

The plan's direct mode assumed B has its own user system, no master SSO, and A
sees B's overview through a read-only pull (`docs/plan/20-P8-跨主机多节点.md`
§P8-6). One panel DB changes all three:

1. **Users, roles and sessions are global.** A's session is accepted by B
   (verified, §3). That is SSO at the session-store level: an administrator on
   A is an administrator on B, and a stolen/leaked session token is valid on
   both. Browser cookie scoping still prevents *automatic* sending across
   different hostnames, but it is not an authentication boundary. The plan and
   this evidence now state the boundary explicitly: **a shared DB is one
   administration domain with no tenant boundary.** Per-panel admins require
   separate databases (or a tenant/panel scoping redesign of users and
   sessions, which this slice does not do).
2. **Entrance/2FA policy is per process, while the session is shared.** A
   session minted under A's `security.entrance`/2FA policy is accepted by B.
   Whether B's `require2FAOnPublic` re-checks the session per request was not
   exercised; it needs review before two panels with different security
   postures share a DB.
3. **The master overview is a read, not a boundary.** A read-only direct-
   overview route now exists (`GET /api/nodes/{id}/overview`, exercised by the
   script's `3b` section and by `docs/evidence/P8-6-direct-overview-e2e.md`). It is a
   convenience projection through B's own session, not a security boundary: B
   still returns its whole roster to A's admin session, and A can read the same
   rows directly from the shared DB. There is no "B's data is B's" boundary
   left. Global visibility is the intent of this deployment model; a per-panel
   ownership model would need ownership columns and RBAC filtering on every
   list. With separate panel DBs the route fails closed with
   `503 secondary_panel_auth_failed` instead of synthesizing a roster.
4. **Direct B still works** and A's relay Host is unaffected by the lease; the
   lease blocks writes, not entry. This run did not test relay/TLS.

## 8. Code changes

```text
internal/core/store/lock_unix.go                 flock migration lock (Unix)
internal/core/store/lock_other.go                O_EXCL portable fallback
internal/core/store/store.go                     acquire the lock across open/migrate
internal/core/store/migrate_lock_test.go         concurrent first-boot regression
internal/core/store/p8_shared_db_schema_test.go  audit_head/panel_locks + backfill
internal/core/store/migrate_channels_test.go     fixture creates 0033 audit_logs for 0046
migrations/0046_audit_chain_head.sql             audit_head + backfill
migrations/0047_panel_locks.sql                  advisory single-runner locks
internal/core/panellock/panellock.go             TryAcquire/Holder/Release
internal/core/panellock/panellock_test.go        exclusive/expiry/release tests
internal/core/audit/sqlite.go                    head-locked flush, no cached prev
internal/core/audit/archive.go                   audit_archive lock
internal/core/audit/sqlite_test.go               audit_head test schema
internal/core/audit/sqlite_chain_test.go         two-sink chain + restart continuity
internal/core/audit/archive_lock_test.go         non-holder cannot archive
internal/selfbackup/running.go                   panel-aware markers, scan all + legacy
internal/selfbackup/running_test.go              marker independence/legacy/stale tests
internal/selfbackup/selfbackup_test.go           restore refuses while A live after B stops
cmd/saopanel/serve.go                            MarkRunning(..., cfg.Panel.ID)
cmd/saopanel/core.go                             SQLOptions.PanelID
cmd/saopanel/background.go                       pass DB + panel id to snapshot purge
cmd/saopanel/services.go                         snapshot_purge lock
internal/tools/lintarch/safety.go                portable lock-file write exemption
scripts/accept-p8-shared-db-lease.sh             expected exit 0 + new probes
docs/plan/20-P8-跨主机多节点.md                  shared-DB direct-overview boundary note
```

No production table other than `audit_head`/`panel_locks` was added or changed;
`node_writer_leases` is still the four columns from migration 0043 and its
acquire/release/expiry/force semantics are unchanged. No `node_writer_leases`
lease is taken by background work. No `git add`, no commit.

## 9. Regression gates

Pinned toolchain, `umask 0022`:

```text
go test ./internal/core/store ./internal/core/audit ./internal/selfbackup \
        ./cmd/saopanel -count=1
    exit 0
    ok  saopanel/internal/core/store      6.903s
    ok  saopanel/internal/core/audit      0.439s
    ok  saopanel/internal/selfbackup      0.131s
    ok  saopanel/cmd/saopanel             0.339s

go test ./internal/core/panellock -count=1
    exit 0
    ok  saopanel/internal/core/panellock  0.010s

go test ./... -count=1
    exit 0; 78 packages ok, 9 "no test files", 0 FAIL lines

go run ./internal/tools/lintarch
    lint-arch: 0 violation(s)

bash -n scripts/accept-p8-shared-db-lease.sh
    exit 0 (syntax ok)

bash scripts/accept-p8-shared-db-lease.sh
    exit 0; 31 PASS, 0 FAIL, final model PASS
```

The `31 PASS` line is this record's run, taken before the `3b` section existed. A current
run of the same script also prints the five direct-overview checks, so the final
matrix records 36 PASS lines for the `shared-db` step (31 + 5); see
`docs/evidence/P8-acceptance.md` §4.10. This document was not re-run for the
count correction.

The Windows portable fallback was compile-checked:

```text
GOOS=windows GOARCH=amd64 go build ./internal/core/store   -> exit 0
```

One transient note, reported rather than hidden: an intermediate full-suite run
hit `FAIL saopanel/internal/agentcore 600.024s` (the package-level timeout) while
all other packages passed. `go test ./internal/agentcore -count=1 -timeout 180s`
alone passed (24.174s), and an immediate `go test ./... -count=1` rerun passed
with 78 ok / 9 no-test / 0 FAIL. Nothing in this slice changes
`internal/agentcore`; the earlier P8-6 run reported the same kind of transient
agentcore-only failure. The result above is the clean rerun.

## 10. Cleanup evidence

Host mode creates no container, image, network or volume. Default run (`KEEP`
unset) removes the whole `build/p8-shared-db-lease.<pid>` tree and signals both
panels and the agent:

```text
$ ls -d build/p8-shared-db-lease.*
(no temp trees)

$ ps -eo pid,args | grep -E 'bin/saopanel' | grep -v grep
(no panel or agent process from this run)
```

No Docker command was used for this slice. `build/` is gitignored; the source
files it adds are the ones listed in §8. The acceptance log used while writing
this document was removed after the run.

## 11. Reproduction

```bash
export PATH=$PWD/.toolchain/go/bin:$PATH
export GOROOT=$PWD/.toolchain/go
export GOPATH=$PWD/.toolchain/gopath
export GOCACHE=$PWD/.toolchain/gocache
export GOMODCACHE=$PWD/.toolchain/gopath/pkg/mod
export GOPROXY=https://goproxy.cn,direct

bash scripts/accept-p8-shared-db-lease.sh            # clean up on exit
KEEP=1 bash scripts/accept-p8-shared-db-lease.sh     # keep temp for inspection
```

The script is Linux-only (it reads `/proc/<pid>` and uses `stat -Lc`). Ports are
loopback-private and overridable (`PORT_A`, `PORT_B`, `AGENT_API_PORT`,
`COLD_PORT_A`, `COLD_PORT_B`). The script fails if a port is already serving.
Exit code 0 requires both the lease/SQLite checks and the model probes to be
clean; on this checkout that is the expected result.

## 12. Verdict and recommendation

**`node_writer_leases` on one panel DB: PASS.** Two panel processes with
different `panel.id` values share the row correctly: acquisition, 423 conflict,
graceful release, expiry takeover, explicit force with epoch bump, node mirror,
and parallel load all behave. SQLite WAL runtime behaviour is safe on one local
filesystem.

**Shared panel DB as a deployment model: PASS with the constraints below.**
The first-boot race, the audit fork, the shared liveness marker and the
double-run archive/purge are fixed and covered by tests plus the acceptance
script.

Remaining constraints (not defects to fix in this slice):

1. **Same host, local block storage only.** WAL needs POSIX locks/shared
   memory on one filesystem. No NFS/SMB/cross-host volume; cross-host panels
   need an external DB and a real lease table.
2. **One administration domain, no tenant boundary.** Users, roles, sessions,
   entrance/2FA policy effects and the overview are global. The direct-mode
   "B has its own login" default applies only to separate databases.
3. **Brand-new-root state files are still initialized without a cross-process
   lock** (`state/node.token`, panel Ed25519 key). Start one panel first on a
   new root, or pre-provision those files, if the agent credential/trust key
   must be stable from the first second.
4. **`panel_locks` is advisory and TTL-based.** A crashed holder delays the
   next archive/purge until expiry (6 h / 1 h), and a pass longer than the TTL
   could overlap another panel's pass. There is no fencing token. The panel
   self-backup loop is not locked; two panels can create two snapshots.
5. **Force does not update the forcing panel's BFF `LeaseKeeper`.** The row is
   correct and audited, but a forced panel that exits before writing leaves
   the row until its 90 s TTL. Follow the intended write after force or wait
   for expiry.
6. **Shared files remain shared by design:** one panel Ed25519 key, one
   `node.token`, shared `relay_host` rows. There is no per-panel ownership.
7. **A write transaction longer than 5 s** can still exhaust `busy_timeout` in
   the other process; the acceptance used short transactions.

If those constraints are acceptable, the shared-DB model is safe for the
two-panel, one-host deployment this acceptance measures.
```

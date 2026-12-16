# P7 acceptance — legacy shell removed

> 2026-12-06. P7-0..P7-6 are implemented; this document records the acceptance
> run that proves the end state. Script: `scripts/accept-p7.sh`.
> Result: **P7 ACCEPTANCE PASS (28/30 checks, 2 environment-limited)** on the
> Docker path, plus a host-binary fallback run **PASS (25/28, 3 skips)**.

## 1. Environment

| Item | Value |
|---|---|
| Repository | `/root/work/saopanel-git`, HEAD `9d4a759ac102fda92786378b3b43e53930e3ff33` (P7 working tree uncommitted) |
| Docker | 29.10.1 (server reachable; no registry access) |
| Go | go1.23.12 linux/amd64 (`.toolchain/go`) |
| Node / pnpm | v24.9.0 / 10.34.9 |
| Network | blocked: `proxy.golang.org` and `registry-1.docker.io` time out |
| Panel image | built offline: `FROM alpine:3.20` (local) + host-built static binaries |
| Database probe | generated `p7probe` (modernc.org/sqlite); **no `sqlite3` binary** |
| Mode | Docker, fresh named volume `p7-accept-<pid>`, panel+agent in one container |

The acceptance image is built from the **local** alpine base and the binaries the
script compiles with the repository module cache. No pull, no apk, no network.
That also means the image has no nginx and no application package index; both
gaps are reported as SKIP, never as PASS (see §5).

## 2. Result

| # | Check | Result |
|---|---|---|
| C1 | Fresh volume/root, setup + login, agent linked | PASS |
| C2 | `/api/modules` = 16 pages; 8 modules registered, deleted 8 are pages only | PASS |
| C3 | All old `/api/<domain>` routes 404 `not_found` (GET+POST) | PASS (28 requests / 14 paths) |
| C4 | `/api/jobs` retired (6 routes); `/api/v1/jobs` 200 | PASS |
| C5 | v1 reads 200 for files/sites/apps/database/cron/logs | PASS |
| C5 | v1 lifecycle writes where the environment can execute them | PASS (14 assertions) + 2 SKIP |
| C6 | 15 legacy tables absent; `nodes` + `panel_client_keys` present; 0044 applied | PASS |
| C7 | No `migrate.*`/`site.source`/`appstore.source`; no `/api/file`,`/api/jobs` URL in `web/src` | PASS |
| C8 | Container, volume, image and work dir removed | PASS |

```text
mode=docker checks=30 pass=28 fail=0 skip=2
P7 ACCEPTANCE PASS (28/30 checks, 2 environment-limited)
coverage note: writes that need nginx or the app package network are SKIPPED, not PASSed
```

Run log: none retained. `scripts/accept-p7.sh` writes its panel/agent logs into
the temporary `build/p7-accept` work dir and deletes it on exit (`KEEP=1` keeps
it for debugging); `build/` is gitignored. An earlier revision of this document
named `build/p7-runs/*.log`, which the script has never produced. Re-run the
script to reproduce this result.

## 3. Check details

### C1 fresh root, setup, login

```text
PASS  C1 fresh docker volume p7-accept-3 + container p7-accept-3 (saopanel:p7-accept-3, port 55217)
PASS  C1 setup + login 200 on a fresh root
PASS  C1 node agent linked; /api/v1/jobs reachable
```

A new named volume is mounted at `/opt/saopanel`; the container entrypoint
creates the layout, starts `saopanel serve`, waits for `state/node.token`, then
starts `saopanel-agent` against `ws://127.0.0.1:8080/agent`. Setup and login use
the normal CSRF double-submit flow (`/api/auth/session` →
`/api/auth/setup` → `/api/auth/login`).

### C2 pages vs modules

```text
PASS  C2 /api/modules serves exactly 16 pages (unique names, routes, components)
PASS  C2 registry has 8 modules; the 8 deleted names are page-only (not registered)
      registered: dashboard, monitor, takeover, docker, terminal, security, ai, settings
PASS  C2 retired domain tools are unknown (5/5 404 tool_not_found); invoke stays alive (host.info 200)
```

- `/api/modules` returns exactly 16 entries and the names match the panelnav
  catalog (`dashboard monitor site appstore database redis takeover docker file
  logs cron terminal security system ai settings`); every entry has
  `path=/<name>` and a non-empty component.
- `p7probe registry` builds the real registry (`modules.Register`) and reports
  8 registered modules. None of `site appstore database redis file cron logs
  system` is registered, yet all eight still appear as panelnav pages.
- The HTTP endpoint deliberately has no "registered" field: it is a page roster.
  The registry probe is what distinguishes "page survives" from "module still
  registered".
- Cross-check through the tool registry: old panel tools `file.list`,
  `cron.create`, `site.list`, `database.list`, `system.services` are all
  `404 tool_not_found`, while live `host.info` is 200. This proves the deletion
  removed registration, not only routes.

### C3 old routes

The script asserts `GET` and `POST` on 14 paths, each must be `404` with
`"code":"not_found"` in the body:

```text
/api/file            /api/file/roots
/api/cron            /api/cron/tasks
/api/site            /api/site/sites
/api/appstore        /api/appstore/apps
/api/database        /api/database/servers
/api/redis           /api/redis/status
/api/system          /api/system/services
```

```text
PASS  C3 all old domain routes are 404 not_found (28 requests on 14 paths)
```

POST carries a valid CSRF header so the assertion is about routing, not the CSRF
gate.

### C4 jobs

```text
PASS  C4 /api/jobs (list/create/detail/logs/cancel/retry) 404; /api/v1/jobs 200
```

Six panel job routes return 404 `not_found`: `GET /api/jobs`,
`GET /api/jobs/{id}`, `GET /api/jobs/{id}/logs`, `POST /api/jobs`,
`POST /api/jobs/{id}/cancel`, `POST /api/jobs/{id}/retry`. The agent read
surface `/api/v1/jobs` returns 200 with the v1 envelope. A cron run later in the
same run is followed through `/api/v1/jobs/<job_id>` until `succeeded`
(`job_18b51ec8d93249d6` in the recorded run output; no log is retained).

### C5 v1 surfaces

Reads (all 200):

| Surface | Endpoint |
|---|---|
| files | `GET /api/v1/files?path=/opt/saopanel/www` |
| sites | `GET /api/v1/sites` |
| apps | `GET /api/v1/apps` |
| database | `GET /api/v1/database/servers` |
| cron | `GET /api/v1/cron/tasks` |
| logs | `GET /api/v1/logs/lifecycle` |

Lifecycle writes exercised in the container:

| Domain | Sequence | Result |
|---|---|---|
| files | mkdir → PUT content → GET bytes → DELETE to trash → list | 200/200/200 round-trip/200/200 |
| database | create server → read → delete | 201/200/204 |
| cron | create (`run_as: root` + confirm) → run → follow job | 201/202/`succeeded` |
| logs | read policy → PUT policy → rotate 2 MiB file | 200/200/200 `rotated=1` |
| sites | read list | 200; **write SKIP**, image has no nginx |
| apps | read list | 200; **index refresh SKIP**, no signed index/offline |

Sites/apps write coverage is not hidden: the script prints
`SKIP ... nginx absent in the offline image` and
`SKIP ... no signed index configured/offline`. Those two writes are covered by
the agent handler tests in `go test ./...` and by the earlier P3/P6 E2E evidence
that ran on images with nginx and package access. The P7 concern — v1 stays
served after the panel modules are deleted — is fully exercised for reads and
for files/database/cron/logs writes.

### C6 panel database

After stopping the panel, the script copies `state/saopanel.db` (plus `-wal` /
`-shm` when present) and reads it through the generated Go probe.

```text
PASS  C6 all 15 legacy tables absent; nodes + panel_client_keys present
      panel tables=30 (15 legacy names absent); kept lookups: "nodes" "panel_client_keys"
PASS  C6 0044_drop_legacy_panel_domain.sql is recorded in schema_migrations
```

The 15 names asserted absent are exactly those dropped by
`migrations/0044_drop_legacy_panel_domain.sql`:

```text
sp_site_databases sp_site_backups sp_site_certificates sp_site_versions
sp_site_trash sp_sites sp_database_server_backups sp_databases
sp_database_servers sp_database_sources sp_appstore_installed sp_cron_tasks
job_logs job_attempts jobs
```

`nodes`, `panel_client_keys` (and the rest of the panel/node coordination
schema: `node_enrollments`, `node_credentials`, `panel_settings`,
`node_api_addrs`, `node_writer_leases`, auth/audit/AI/monitor tables) remain.
The probe opens a copy, never the live database, and needs no `sqlite3` binary.

### C7 config, README, web sources

```bash
grep -nE 'migrate\.|site\.source|appstore\.source' deploy/config.example.yaml README.md
# no output, exit 1
grep -rnE "[\"']/api/(file|jobs)([/\"'?#]|$)" web/src
# no output
grep -rn '`/api/\(file\|jobs\)' web/src
# no output
```

The config example now documents only the eight compiled-in modules and states
that the old `database:` inventory block "went away with the panel's database
module in P7-3". The web check targets URL literals: TypeScript imports such as
`from '../../api/file'` are module paths, not HTTP calls, so the regex requires a
quote immediately before `/api/file` or `/api/jobs`.

### C8 cleanup

```text
PASS  C8 container, volume, image and work directory removed
```

Independently verified after the run:

```text
$ docker ps -a --format '{{.Names}}'      # (empty)
$ docker volume ls -q                     # (empty)
$ docker images --format '{{.Repository}}:{{.Tag}}'
saopanel:dev-review
alpine:3.20
busybox:1.36
$ ls -d build/p7-accept                   # No such file or directory
```

Only the acceptance container/volume/image and `build/p7-accept` are removed.
The three images above pre-date the run (the acceptance image is a temporary
`saopanel:p7-accept-<pid>` layer built from `alpine:3.20`; `dev-review` is the
developer image already present).

## 4. Host-binary fallback

Run with `MODE=host` (fresh temporary root, panel and agent as plain processes,
no Docker):

```text
mode=host checks=28 pass=25 fail=0 skip=3
P7 ACCEPTANCE PASS (25/28 checks, 3 environment-limited)
```

Same C1–C4, C6–C8 results. Differences, all deliberate:

- cron write is SKIP by policy: an agent cron write reconciles
  `/etc/cron.d/saopanel` from the panel database, and the host-binary path runs
  against a disposable database. Rewriting the real deployment's drop-in from
  it would be a side effect, so host mode leaves `/etc` alone; the Docker path
  covers the write inside the container;
- site write is SKIP: the host's nginx is the panel-managed production instance,
  and a site apply runs `nginx -t` + `nginx -s reload`; the acceptance must not
  touch it;
- apps index refresh is SKIP for the same offline reason as Docker mode.

The Docker run is the primary evidence and covers cron writes as well.

## 5. Validation suite

```bash
umask 0022
go test ./... -count=1
go run ./internal/tools/lintarch
cd web && pnpm -s typecheck && pnpm -s lint && pnpm -s build && node --test scripts/*.test.mjs
```

| Command | Result |
|---|---|
| `go test ./... -count=1` | **PASS** — every package `ok`; 0 failures (no log retained; rerun to reproduce) |
| `go run ./internal/tools/lintarch` | **PASS** — `lint-arch: 0 violation(s)` |
| `pnpm -s typecheck` | **PASS** — no output |
| `pnpm -s lint` | **PASS** — `lint-web: 0 violation(s)` |
| `pnpm -s build` | **PASS** — vite 5.4.11, 2035 modules transformed |
| `node --test scripts/*.test.mjs` | **PASS** — 295 tests, 295 pass, 0 fail |

The Go suite includes the P7 regression tests this acceptance relies on:

- `internal/api/modules_test.go` — `TestModulesEndpointServesCatalogWithoutModules`
- `internal/modules/panelnav_parity_test.go` — `TestPanelnavParityWithRegisteredModules`
- `internal/api/router_test.go` — `TestRetiredDomainRoutesAreNotFound`
- `internal/api/jobs_retired_test.go` — `TestPanelJobRoutesAreRetired`
- `internal/core/store/p7_drop_legacy_panel_test.go` — `TestP7LegacyPanelTablesAreDropped` (plus rerun/kept-rows cases)

`pnpm build` rewrote the committed `web/dist` embedded assets; the working tree
remains uncommitted (`git add`/`commit` deliberately not run).

## 6. Artifacts

- `scripts/accept-p7.sh` — new executable acceptance script (Docker-first,
  host fallback, `MODE=auto|docker|host`, `KEEP=1` for debugging).
- `docs/evidence/P7-acceptance.md` — this document.
- Run logs: none retained. The script logs to its temporary `build/p7-accept`
  work dir (gitignored) and removes it unless `KEEP=1`. An earlier revision of
  this document listed `build/p7-runs/*.log`; those files were never produced
  by the script and are not in this checkout.
- The database/module probe (`build/p7-accept/probe/main.go`) is generated and
  removed by the script; it is not a product file.

## 7. Reproduction

```bash
cd /root/work/saopanel-git
scripts/accept-p7.sh                    # docker when available, else host
MODE=docker scripts/accept-p7.sh        # strict docker path
MODE=host   scripts/accept-p7.sh        # host binaries only
KEEP=1      scripts/accept-p7.sh        # keep container/volume/work dir
```

Exit status is 0 only when no check FAILs; SKIPs are printed and counted
separately and are never upgraded to PASS.

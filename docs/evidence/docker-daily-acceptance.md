# Docker daily-use acceptance — read-only, real Engine

- Date: 2026-12-09 (verification window 17:05–17:07 UTC)
- Repository: `/root/work/saopanel-git`
- Verifier: `docker-verify-daily` (delegated subagent)
- Mode: **read-only**. No production code, test, migration, config or git index was
  modified by this run. No `git add`, no commit, no Docker restart, no engine
  uninstall, no `docker system prune` and no CLI-level global prune was run.
- Tree: `HEAD 9d4a759` with the pre-existing uncommitted Docker work
  (1663 porcelain entries before this report). Other agents were editing the checkout during the
  session (terminal policy at 16:49, inspect env at 16:52); the final binary was
  built at 17:05 from the tree whose last source write was 17:02:45, and no
  source file changed during the measured run.
- The only file this verification adds is this report. The harness and raw
  artifacts live under the gitignored `build/dv-accept/`.

## 1. Result at a glance

| Gate | Result |
|---|---|
| Docker daily-use checks (real Engine, panel BFF + agent tunnel) | **PASS — 116/117 executed checks passed, 0 failed, 1 skipped** |
| v1 policy (enabled / allowlist / terminal / admin / status) | **PASS** |
| Compose save-only / up / down / policy / >5 s budgets | **PASS** |
| Logs newest-line semantics | **PASS** |
| Generated name / lifecycle / port conflict | **PASS** |
| Images, networks, volumes, bulk prune, pagination | **PASS** (build-cache prune skipped, see §5) |
| UI typecheck | **PASS** (`vue-tsc --noEmit`, exit 0) |
| UI lint | **PASS** (`lint-web: 0 violation(s)`, exit 0) |
| UI test suite | **FAIL — 322 tests, 321 pass, 1 fail** (stale assertion, §3.6) |
| Audit blockers/high from `docker-audit-backend.md` / `docker-audit-ui.md` | **13/13 PASS** (§3.7) |
| Docker resources returned to baseline | **PASS** (§4) |

**Overall: PASS for the Docker daily-use scope** (every executed Docker check
passed); the only red gate is one UI test contract that still asserts the old
"environment variables are not inspected" behaviour (§3.6).

## 2. Environment and method

| Item | Value |
|---|---|
| Docker Engine | 29.10.1, API 1.57, `overlayfs`, `/var/lib/docker` |
| Docker Compose | v5.8.1 |
| Baseline containers / volumes | none / none |
| Baseline networks | `bridge`, `host`, `none` only |
| Baseline images | `saopanel:dev-review` (173 MB), `alpine:3.20` (12.2 MB), `busybox:1.36` (6.76 MB); 0 dangling |
| Panel | host process, throwaway root under `/tmp`, `127.0.0.1:18380` |
| Agent | host process, uid 0, real `/var/run/docker.sock`, enrolled via `enr_` and serving over the `/agent` tunnel (no loopback agent token in the panel root) |
| Sessions | admin (setup + login) and a `viewer` account created through `POST /api/auth/users` |
| Go | 1.23.12 from `.toolchain`, binaries built from the checkout at run start |

Method: the checkout's own `cmd/saopanel` and `cmd/agent` binaries are built into a
throwaway tree, the panel is started with a throwaway `panel.yaml`, the agent
enrols with a one-shot token and dials the tunnel, and every call below is a real
HTTP request to the panel BFF (`/api/v1/*`) that reaches the real Engine. The panel
is restarted twice to change `docker.enabled` / `docker.allowed_containers`, which
is the only way the startup policy is read.

Three policy shapes were exercised:

1. `docker.enabled: true`, `allow_all_containers: true` — functional pass.
2. `docker.enabled: true`, `allow_all_containers: false`, `allowed_containers: ["spdv-allowed*"]`.
3. `docker.enabled: false`, empty allowlist.

The harness (`build/dv-accept/run.sh`, gitignored) creates only `spdv*` / `sp-<hex>`
objects, removes them (explicitly and in a `trap`), and compares the final Engine
state with the snapshot taken before the first call.

## 3. Evidence by requirement

### 3.1 R1 — v1 policy: disabled, allowlist, admin, status

Status (enabled): `GET /api/v1/docker/status` → 200
`{"enabled":true,"available":true,"version":"29.10.1","node_id":"spdv-node",...}`.
Allowed mode: admin container list/inspect/lifecycle all 200/201.

Allowlist mode (`allow_all_containers: false`, `allowed_containers: ["spdv-allowed*"]`):

| Call | Observed |
|---|---|
| `GET /containers/spdv-outside-1` (inspect) | **403** `permission_denied` — "容器 spdv-outside-1 不在 docker.allowed_containers 白名单" |
| `GET /containers/spdv-outside-1/logs?tail=50` | **403** |
| `GET /containers/spdv-outside-1/stats` | **403** |
| `POST /containers/spdv-outside-1/stop` | **403** |
| `GET /containers/spdv-allowed-1` / `POST .../restart` | **200 / 200** |
| `POST /containers` with blank name | **403** — generated `sp-1acb1a2f8cfa` rejected by the allowlist before the agent |
| `POST /containers` `{"name":"spdv-allowed-new"}` | **201** |
| `GET /api/v1/containers` (list, admin) | **200** (the allowlist is per-container; a list has no target) |

Terminal ticket (`POST /api/v1/terminal/tickets`):

| Target | Observed |
|---|---|
| allowlisted container | **201** ticket |
| non-allowlisted container | **403** `permission_denied` — allowlist resolved through inspect |

Note: `docker-fix-backend.md` §4 item 1 says the terminal allowlist is the one remaining
D1 bypass. That is no longer true in the verified tree: `internal/api/nodes_terminal_policy.go`
now applies the same `docker.enabled` + allowlist policy to a container ticket, and
the real call above confirms it. This report supersedes that statement.

Read RBAC (backend D7): a logged-in `viewer` gets **403 `admin_required`** on
`GET /api/v1/containers`, `GET /api/v1/images`, `GET /api/v1/docker/status` and
`POST /api/v1/containers/spdv-allowed-1/stop`; admin is 200/201 throughout.

Disabled mode (`docker.enabled: false`):

| Call | Observed |
|---|---|
| `GET /v1/docker/status` | **200** `{"enabled":false,"available":false,"reason_code":"docker_disabled"}` |
| `GET /containers`, `/images`, `/networks`, `/volumes`, `/compose` | **503 `docker_disabled`** each |
| `POST /containers` (create) | **503 `docker_disabled`** |
| `POST /containers/{name}/stop` | **503** |
| `PUT /compose/{p}` | **503** |
| `POST /containers/prune?confirm=prune` | **503** |
| `POST /terminal/tickets` (container target) | **503 `docker_disabled`** |
| `GET /v1/docker/host` | **200** — documented provisioning exception (`installed=true`) |

### 3.2 R2 — compose save-only / up / down / budgets / policy

| Check | Observed |
|---|---|
| `PUT /compose/spdvcomp {"yaml":..., "up":false}` | **200 in 0.021 s**, `started:false` |
| containers after save-only | `docker ps -a` count **0** for the project |
| `POST /compose/spdvcomp/apply` | **200 in 0.489 s**, `started:true`, `spdvcomp-app-1 Up` |
| `POST /compose/spdvcomp/down?confirm=spdvcomp` | **200 in 10.287 s**, member state `exited` |
| `PUT /compose/spdvsleep {...}` then `/apply` (service waits on `depends_on: condition: service_healthy`, first healthy ~6 s) | **200 in 7.355 s**, `started:true`, both members running — the old 5 s BFF default would have been a 504 |
| slow container stop (`trap "" TERM`) | **200 in 10.280 s** (25 s route budget), not 504 |

Compose policy (all via real `PUT`, validated by the agent before any write):

| Rejected document | Observed |
|---|---|
| `volumes: ["/var/run:/hostrun"]` | **422 `docker_compose_invalid`** — "挂载源 /var/run 不在面板目录（www、data）内" |
| `volumes: ["/etc:/hostetc:ro"]` | **422** — same bind-root refusal |
| `cap_add: ["SYS_ADMIN"]` | **422** — "使用了被拒绝的配置：cap_add" |
| `devices: ["/dev/kvm:/dev/kvm"]` | **422** — `devices` |
| `build.context: /` | **422** — "build.context 不在项目目录内" |

Budget table in the verified tree: compose mutations 2 m 5 s
(`internal/api/nodes_compose.go:67`), image save 5 m 5 s
(`internal/api/nodes_docker_exports.go:46`), image remove/prune 95 s
(`internal/api/nodes_docker_images.go:70-71`), container create 65 s, remove 95 s,
lifecycle 25 s (`internal/api/nodes_docker.go:196-218`), logs/stats 35 s
(`internal/api/nodes_proxy_read.go:64-78`).

### 3.3 R3 — logs keep the newest lines

Container prints 8000 lines of ~104 bytes, then sleeps; request
`GET /api/v1/containers/spdv-logs/logs?tail=5000`:

```
bytes=524285  truncated=true  lines=4558
newest line log-line-7999 present
second-newest log-line-7998 present
oldest line log-line-0 absent
```

The 512 KiB cap keeps the tail (including line boundaries), not `raw[:limit]`
(`internal/dockerctl/logs.go`, `rollingTail`). The previous audit's failure
(line 7999 missing) does not reproduce.

### 3.4 R4 — blank name, lifecycle, port conflict

| Check | Observed |
|---|---|
| `POST /containers {"image":"alpine:3.20","cmd":["sleep","180"]}` (no name) | **201**, name `sp-3ec76c83115c` (matches `^sp-[0-9a-f]{12}$`), `started:true` |
| stop / start / restart / remove that name | **200 / 200 / 200 / 200**, then absent from `docker ps -a` |
| second container on host port 18099 | **409 `docker_conflict`**, message keeps Docker's sentence: "Bind for 0.0.0.0:18099 failed: port is already allocated" |
| rollback | no half-created `spdv-port2` in `docker ps -a` |

### 3.5 R5 — images, networks, volumes, prune, pagination

| Check | Observed |
|---|---|
| tag `alpine:3.20` → `spdv/tagged:1` | 200 |
| `POST /images/save {"reference":"spdv/tagged:1"}` | **200 in 0.181 s**, tar name returned, 3,731,968 bytes |
| `GET /images/exports/{name}/download` | **200**, exact byte count, valid tar (`tar -tf`) |
| save of the 173 MB `saopanel:dev-review` | **200 in 1.617 s**, archive 59,910,656 bytes |
| download that archive | **200** with all 59,910,656 bytes (streamed, above the 4 MiB proxy bound) |
| `DELETE /images/spdv%2Ftagged:1?confirm=spdv/tagged:1` | **200**, tag gone from the Engine |
| dangling image created by this run, then `POST /images/prune?confirm=prune` | **200**, `deleted=2`, `space_reclaimed=4833`, 0 dangling left |
| `POST /images/prune?confirm=wrong` | **422** |
| `POST /networks {"name":"spdvnet1"}` then immediate `GET /networks` | new network **present in the immediate response** (cache invalidated) |
| immediate `DELETE /networks/spdvnet1?confirm=spdvnet1` | **200**, no stale-cache 404 |
| `POST /containers/prune?confirm=prune` (allow_all on) | **200**, `deleted=3` stopped containers (all created by this run) |
| `POST /networks/prune?confirm=prune` | **200**, `deleted=2` unused networks |
| `POST /volumes/prune?confirm=prune` (default) | **200**, `deleted=1` anonymous volume; named `spdvvol1` kept |
| `POST /volumes/prune?confirm=prune&all=1` | **200**, `deleted=2` unused named volumes |
| `POST /containers/prune` under restrictive allowlist | **403** — "清理已停止的容器会删除白名单之外的容器…" |
| `POST /networks/prune` under restrictive allowlist | **200** (not container-scoped) |
| `GET /images?limit=1&offset=0` / `offset=1` | rows=1, limit=1, `has_more=true`, total=3; the second page returns a different image |
| `GET /networks?limit=2` / `GET /volumes?limit=1` | rows=2 / rows=1, `has_more=true`, totals 3 / 2 |
| `GET /images?limit=abc` | **422** |

### 3.6 R6 — UI tests / typecheck / lint (no build)

```bash
cd web && pnpm typecheck   # vue-tsc --noEmit  -> exit 0
cd web && pnpm lint        # lint-web: 0 violation(s) -> exit 0
cd web && node --test scripts/*.test.mjs
# tests 322 / pass 321 / fail 1 -> exit 1
cd web && node --test scripts/docker-ui.test.mjs
# tests 33 / pass 32 / fail 1
```

The single failure is a **stale test contract**, not a Docker regression:

```
✖ misc daily UX: status policy, blank names, push timer, keep-data default
web/scripts/docker-ui.test.mjs:941
expected: /安全投影暂不包含环境变量/
actual:   ContainerInspectModal.vue now renders the redacted env table
```

`ContainerInspectModal.vue` (mtime 16:52:39) implements the audit's M8
recommendation — a read-only environment table with `******` redaction — but the
test still asserts the old "inspect does not read environment variables" note.
This verification did not edit the test (read-only scope). The UI owner must update
that assertion; until then the web test gate is red.

### 3.7 R7 — audit blockers/high: status

Backend (`docs/evidence/docker-audit-backend.md`):

| ID | Severity | Status | Evidence |
|---|---|---|---|
| D1 | blocker | **PASS** | disabled → 503/`docker_disabled` on all v1 reads/writes/compose/prune; allowlist → 403 on inspect/logs/stats/stop/blank-name create/terminal; status reports the policy; viewer 403. List reads are not allowlist-filtered (no container target) and `/v1/docker/host` stays readable while disabled, both as designed |
| D2 | blocker | **PASS** | compose save 0.021 s, apply 0.489 s, up 7.355 s (health-gated), down 10.287 s — all 200; no 504 |
| D3 | high | **PASS** (residual: save stays synchronous) | save 173 MB in 1.617 s → 59.9 MB tar, download byte-exact; remove/prune 200; budgets 5 m 5 s / 95 s in code and covered by `TestAgentDockerImageWriteTimeouts` |
| D4 | high | **PASS** | 8000-line container, `tail=5000`: 524,285 bytes, line 7999 present, line 0 absent |
| D5 | high | **PASS** | `/var/run`, `/etc`, `cap_add`, `devices`, `build.context:/` all 422 `docker_compose_invalid` |
| D6 | high | **PASS** | second bind on 18099 → 409 `docker_conflict` with the daemon's "port is already allocated"; rollback clean |
| D7 | high | **PASS** | viewer 403 `admin_required` on containers/images/status/stop; admin 200/201 |

UI (`docs/evidence/docker-audit-ui.md`):

| ID | Severity | Status | Evidence |
|---|---|---|---|
| H2 | blocker | **PASS** | `ComposeEditorModal.vue:81-86` passes `start` to `saveCompose(..., start)`; real `up:false` stored the file, `started:false`, zero containers created |
| H1 | high | **PASS** | `DockerCreateEntry.vue:84` still omits a blank name; the panel generated `sp-3ec76c83115c` and started it (201) |
| H3 | high | **PASS** (source-level) | `DockerImagesTab.vue:123-130` calls `resumePull()` on open and `resetPull()` when no pull is running, so a failed/canceled pull can be retried without reload; no browser E2E |
| H4 | high | **PASS** (source-level) | `ComposeEditorModal.vue:28-40,58-76` sets `loadFailed`, seeds an empty document (not the template), and `canSave` is false after a failed read; no browser E2E |
| H5 | high | **PASS** (source-level) | `DockerHostPanel.vue:16,41` uses `mirrorOverride`, `index.vue:130-136` records the saved mirror and refreshes the host card (`:206,:260`); no browser E2E |
| H6 | high | **PASS** | real prune routes for containers/volumes/networks and images/build-cache; `DockerPruneEntry.vue` wired in containers/volumes/networks/images tabs; `/containers/prune` is allow_all-only (403 otherwise). Build-cache prune only unit-tested (§5) |

## 4. Cleanup and final baseline

After the run (no `docker ps` container, no volume, no compose project, no dangling
image):

```
$ docker ps -a
(empty)

$ docker network ls
50442308e8ea bridge bridge
67c58080f826 host host
d1fbbbd6e3d9 none null

$ docker volume ls
(empty)

$ docker images
saopanel:dev-review 341216f0161c 173MB
alpine:3.20 d9e853e87e55 12.2MB
busybox:1.36 73aaf090f3d8 6.76MB

$ docker images -f dangling=true -q | wc -l
0

$ docker compose ls
(empty)
```

This matches the pre-run snapshot exactly (same container/volume/network/image
sets). Resources created and removed by this run: `spdvcomp` / `spdvsleep` compose
projects, `spdv-*` and `sp-<hex>` containers, `spdvnet*`, `spdvvol*`, `spdv/tagged:1`, and the
imported probe image that became the dangling image after its tag moved. Nothing
outside the objects this run created was removed.

The panel prune endpoints are engine-wide by design (Docker's prune cannot be
scoped to this panel), but the baseline of every prune target was verified empty or
built-in-only first — 0 containers, 0 volumes, 0 dangling images, only
`bridge/host/none` networks — so they could only delete objects this run created.
No `docker system prune`, `docker image prune`, `docker volume prune`,
`docker network prune` CLI call, `docker rmi` of a pre-existing image, Docker
service restart or uninstall was performed. Build-cache prune was skipped (§5)
because that baseline is not empty.

## 5. Remaining gaps and residual risk

1. **Web test suite is red (1/322).** `web/scripts/docker-ui.test.mjs:941` asserts
   the old "no environment variables in inspect" behaviour while
   `ContainerInspectModal.vue` now renders a redacted env table. Test update is
   owned by the UI change; it is not a Docker functional failure, but it fails the
   "UI tests" gate as required by this task.
2. **Build-cache prune was not exercised against the real Engine.** The host had a
   pre-existing 2.2 MB build cache; pruning it would have deleted a resource this
   run did not create. The route exists and is unit-tested
   (`TestAPIDockerPruneRoutes`, `TestDockerPruneRoutesForwarding`), and its UI
   button is present, but no live evidence is claimed.
3. **Image save/load remain synchronous.** The budget is now 5 m 5 s / 5 m, but a
   multi-GB export still holds one HTTP request; only a 173 MB image (59.9 MB tar
   in 1.6 s) was verified. An async start/status/download shape is still the audit's
   recommendation.
4. **No browser E2E.** H1/H3/H4/H5 are verified from source and the API contract
   only; there is no Playwright/real-browser run in this pass.
5. **Still open from the audits (medium/low, out of the fixed list):** D9 (missing
   image reported as `docker_container_not_found`), D12 (inspect still does not
   project published ports; the modal falls back to the list row), D13 (Docker
   mutations still send no `Idempotency-Key`), D14 (`compose up` on a stored
   zero-container project still resolves no project), D15 (stats refresh cannot
   bypass the 60 s cache), D16 (volume list `count` semantics), D19 (no network or
   health check in the create vocabulary).
6. **Container prune is engine-wide by nature** and is refused unless
   `allow_all_containers` is on (verified 403); this is a deliberate safety gate,
   not a bug, but it means a restrictive deployment cannot use that button.
7. **Not covered by design:** remote-node Docker, mirror write (`daemon.json` +
   Docker restart), uninstall, container terminal WebSocket end-to-end, large
   (>1 GB) image save/load, private-registry pull/push.

## 6. Hygiene and reproduction

- Production code, tests, config and migrations: **unchanged by this pass**.
- Git: no `git add`, no `git commit`, no checkout/reset. `HEAD` is still `9d4a759`;
  the pre-existing uncommitted Docker work (1663 porcelain entries before this report) is untouched.
- The harness lives at `build/dv-accept/run.sh` and writes into
  `build/dv-accept/out/` (`results.txt`, per-call JSON, `ui-*.log`,
  `go-targeted.log`, baseline/post snapshots). `build/` is gitignored, so neither
  the harness nor the artifacts enter the committed tree.
- To reproduce: run `bash build/dv-accept/run.sh` on a host with a real Docker
  socket. It builds `cmd/saopanel` and `cmd/agent` from the checkout, starts both
  with throwaway roots, runs the three policy modes, and restores the baseline in
  a `trap`. Every service used a local image; the run needed no registry pull.

Supplementary Go checks (all passed in the verified tree):

```bash
go test ./internal/dockerctl -run 'LogsKeep|LogsRaw|CreateNetworkInvalidates|StartPortConflict|CreateRollbackKeeps|Prune' -count=1   # ok
go test ./internal/agentcore -run 'Prune|Compose|KeepData|Paging|CreateGenerates' -count=1                                        # ok
go test ./internal/api -run 'TestDockerV1|TestAgentCompose|TestAgentDockerImageWriteTimeouts|TestAgentDockerReadTimeouts|TestDockerPrune|TestDockerContainerPrune|TestAgentDockerImageSave' -count=1  # ok
go run ./internal/tools/lintarch                                                                                                  # lint-arch: 0 violation(s)
```

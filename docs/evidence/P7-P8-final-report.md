# P7/P8 final report — legacy shell removal and cross-host node layer

> 2026-12-07. **P7 acceptance PASS** (Docker: 28/30 checks, 0 FAIL, 2
> environment-limited SKIPs; host fallback: 25/28, 0 FAIL, 3 SKIPs).
> **P8 acceptance PASS** (21/21 steps, 0 FAIL, 0 environment SKIP, 1 documented
> SKIP line inside a passing step). The P7 and P8 code is implemented in the
> working tree.
>
> **Production readiness is not claimed.** The evidence covers test topologies:
> temporary Docker images over `saopanel:dev-review`, one Docker daemon, local
> loopback/host processes, and static certificate fixtures. No formal image is
> present in the current P8 evidence (the older P6 tag must be verified before
> it can be used), there is no real WAN/NAT run, there is no browser E2E, and
> the tree is uncommitted (HEAD
> `9d4a759ac102fda92786378b3b43e53930e3ff33`; 1241 dirty paths at the r6 run).
>
> This report is documentation plus acceptance orchestration. Its original pass
> did not modify code or tests. The later documentation pass ran only the static
> rollout gate; the 2026-12-07 r6 pass then ran the full P8 matrix
> (`STAMP=final-r6 bash scripts/accept-p8.sh`, exit 0, 21/21) including
> `go test ./...` and the Docker E2E steps. No `git add` or `git commit` was run.

## 1. Scope and decisions

### 1.1 P7 — remove the legacy shell, keep one runtime

| Decision | Shipped shape | Consequence |
|---|---|---|
| No legacy fallback | No `-tags legacy`, no dual runtime, no 7-day/410 transition | Old panel domain modules, routes, jobs and tables are deleted |
| Direct dev data drop | `migrations/0044_drop_legacy_panel_domain.sql` drops the 15 legacy tables; no export/compatibility | Code rollback point only; legacy data is not recoverable |
| Old routes are 404 | Removed handlers and mounts; no 410 shell | `/api/file`, `/api/cron`, `/api/site`, `/api/appstore`, `/api/database`, `/api/redis`, `/api/system`, `/api/jobs` answer `404 not_found` |
| Page catalog first | `panelnav` provides 16 pages independently of module registration | Deleting a backend module no longer deletes its page/navigation entry |
| Agent is the runtime | Domain execution lives in the agent `/api/v1`; panel keeps BFF, auth, audit, AI, settings, monitor, terminal, dashboard | The panel job queue and domain writers are gone |
| Docker archive upload moves to the agent | Build contexts and `docker save` archives go through the agent inbox; the panel does not stage them | Covered end to end by the P8-6 Docker image slice |

P7 plan and decisions: `docs/plan/19-P7-legacy壳移除.md` §1, §1.1, §7, §8.

### 1.2 P8 — cross-host node layer

| Decision | Shipped shape | Consequence |
|---|---|---|
| Reverse tunnel is the primary data plane | Agent-initiated WSS `/agent/tunnel`; panel `TunnelTransport`; streaming frames | Node needs no inbound agent port; NAT/firewall friendly |
| mTLS is the backup data plane | Agent API HTTPS listener with `RequireAndVerifyClientCert`; panel client identity | No plaintext or silent scheme downgrade; inbound port/cert lifecycle are deployment inputs |
| Per-panel, per-node `nct_` | Each panel enrolls its own node credential; the panel global token is not a node credential | An `nct_` is not portable between panels; copy/replay is refused |
| Node-level single-writer lease | `node_writer_leases` with holder/epoch/expiry; 90 s TTL, 30 s renewal; explicit force with audit | One writer per node; other panels get `423 node_write_lease_conflict` |
| Relay and direct entry | Per-node `entry_mode` is `relay` or `direct`; relay uses a Host-based Relay-Panel, direct opens the secondary panel | Browser only talks to a panel; the agent API is never the direct browser entry |
| Host Relay-Panel, not path prefix | `relay_host` matches the inbound `Host`; full path/query proxied to `public_url`; `/relay/{id}/` is retired | DNS and a certificate covering the relay Host are deployment inputs |
| Control anchor is an operational restart | `PUT /api/nodes/{id}/control-anchor` persists `control_panel_id`, releases the local lease, returns `restart_required:true` | No live rebind; an operator restarts the agent to move the anchor |
| Shared panel DB for the cross-panel lease | One SQLite DB/auth key/session store shared by two panels on one host | One administration domain; separate DBs do not coordinate leases (see §4) |
| Chunked upload and image archives | 8 MiB chunks, idempotent init/chunk, 8 GiB default, 24 h staging; Docker build/load consume inbox archives | No whole-body buffering; panel never stages the archive |
| WSS/TLS entry and cert reload | `panel_tls` with an external certificate; mTLS material reloads on `(mtime,size)` or SIGHUP | `panel_tls` itself still needs a restart; mTLS rotation does not |
| Read-only direct overview | `GET /api/nodes/{id}/overview` uses the admin session cookie, returns B's `{node,health,counts}`, never follows redirects, no writes | Works only with shared DB/auth key; separate DB fails closed `503 secondary_panel_auth_failed` |

P8 plan and frozen defaults: `docs/plan/20-P8-跨主机多节点.md` §3, §4, §9, §10.

## 2. Completed matrix

### 2.1 P7 slices

| Slice | Completed result | Evidence |
|---|---|---|
| P7-0 | Deletion inventory, no-fallback/no-export/no-410 decisions, intended code rollback image `b88bc68a1a86` (the P8 environment reports the `formal-latest` tag absent; see §4/§6) | `docs/plan/19-P7-legacy壳移除.md` §0, §1.1, §7; `docs/evidence/P7-acceptance.md` |
| P7-1 | `panelnav` page catalog; 16 pages served while only 8 modules are registered; 8 deleted domains survive as pages | `P7-acceptance.md` §3 C2; `internal/modules/panelnav_parity_test.go`; `internal/api/modules_test.go` |
| P7-2 | Owner switches/`migrate.*`/`*Source` removed; old domain routes answer 404 | `P7-acceptance.md` §3 C3, C7; `internal/api/router_test.go` |
| P7-3 | Panel domain HTTP/services/registration removed; agent v1 reads and 14 lifecycle write assertions still served. Site/apps writes are the 2 environment-limited SKIPs in the offline image (no nginx/package index) and are covered by the agent handler tests plus the earlier P3/P6 E2E, not by P7. | `P7-acceptance.md` §3 C5, §4; `internal/api/router_test.go` |
| P7-3.5 | Docker build/load upload path moved to the agent | `docs/plan/19-P7-legacy壳移除.md` §3 P7-3.5; end-to-end proof in `docs/evidence/P8-6-docker-image-e2e.md` (51 checks) |
| P7-4 | Panel job queue/executor removed; six `/api/jobs` routes 404; `/api/v1/jobs` 200 | `P7-acceptance.md` §3 C4; `internal/api/jobs_retired_test.go` |
| P7-5 | 15 legacy tables dropped by 0044; `nodes`/`panel_client_keys` and panel coordination tables kept | `P7-acceptance.md` §3 C6; `migrations/0044_drop_legacy_panel_domain.sql`; `internal/core/store/p7_drop_legacy_panel_test.go` |
| P7-6 | Config/README/web cleanup; no `migrate.*`, `site.source`, `appstore.source`, or `/api/file`/`/api/jobs` URL literals in `web/src` | `P7-acceptance.md` §3 C7, §5 |

`P7-acceptance.md` records the acceptance as C1–C8: C1 fresh-root setup/login
and agent link; C2 16 pages, 8 registered modules and retired tools 404; C3
28 requests over 14 old paths; C4 six `/api/jobs` routes retired; C5 v1 reads
and lifecycle writes; C6 15 legacy tables absent and 0044 recorded; C7 no
legacy config/URL literals; C8 container/volume/image/work-dir cleanup.

### 2.2 P8 slices

| Slice | Completed result | Evidence |
|---|---|---|
| P8-0 | Transport, lease, entry, control-anchor and shared-DB decisions recorded | `docs/plan/20-P8-跨主机多节点.md` §3, §9, §10; `docs/design/agent-transport.md` |
| P8-1 | `bff.Transport` abstraction with loopback/tunnel/mTLS selection; no behavior change to loopback | `internal/bff/transport.go`; Go suites in `go-test` |
| P8-2 | Agent tunnel client and local proxy; nct-only `/agent/tunnel`; streaming body/SSE; reconnect | `internal/agentcore/tunnel_client.go`, `internal/agentcore/tunnel_proxy.go`; `docs/evidence/P8-6-tunnel-e2e.md` (50 PASS lines) |
| P8-3 | Panel tunnel endpoint/hub and `TunnelTransport`; NodeID binding; 503 when tunnel-required and down; no loopback fallback | `internal/core/nodehub/tunnel.go`, `internal/bff/tunnel.go`; `P8-6-tunnel-e2e.md` |
| P8-4a | `node_writer_leases` acquire/renew/release/expire; 423 with holder/epoch | `internal/core/nodehub/leases.go`; `docs/evidence/P8-6-shared-db-lease.md` (31 lease/model checks in its own run; 36 PASS lines in the final matrix) |
| P8-4b2a | Admin force takeover API/UI; epoch bump; audit | `internal/api/nodes_*`; `P8-acceptance.md` §4.9, §4.10; P8 UI contracts |
| P8-4b2b | Host Relay-Panel, `/relay/{id}` retirement, `entry_mode`, `relay_host`, operational control anchor | `internal/api/relay_host.go`, `internal/api/nodes_control_anchor.go`; `docs/evidence/P8-4b2b-relay-panel.md`; `docs/evidence/P8-6-two-panel-e2e.md` (34 PASS / 1 SKIP) |
| P8-5 | Agent API mTLS listener/client; `api_transport=mtls`; no plaintext fallback; wildcard-bind advertise rules | `internal/agentcore/api_tls.go`, `internal/bff/mtls.go`; `docs/evidence/P8-5-mtls.md`; `P8-6-mtls-e2e.md` (33 PASS lines) |
| P8-6 | Runtime E2E matrix — see §2.3 | `docs/evidence/P8-acceptance.md`; per-slice records |
| P8-7 | Rollout/rollback runbook and static runbook gate | `docs/ops/P8-rollout.md`; `scripts/accept-p8-rollout.sh` (172 checks) |

### 2.3 P8-6 runtime slices

| Slice | Recorded result | Evidence |
|---|---|---|
| `tunnel` | 50 PASS lines, 0 FAIL, 0 SKIP | `docs/evidence/P8-6-tunnel-e2e.md`; `scripts/accept-p8-tunnel.sh` |
| `mtls` | 33 PASS lines, 0 FAIL, 0 SKIP | `docs/evidence/P8-6-mtls-e2e.md`; `scripts/accept-p8-mtls.sh` |
| `wss` | 35 PASS lines, 0 FAIL, 0 SKIP | `docs/evidence/P8-6-wss-e2e.md`; `scripts/accept-p8-wss.sh` |
| `cert-reload` (static gate in the 21-step matrix) | 34 PASS checks | `P8-acceptance.md` §4.8; `scripts/accept-p8.sh` inline step |
| `cert-reload-e2e` (host-process E2E in the 21-step matrix) | 44 PASS lines, exit 0 | `docs/evidence/P8-6-cert-reload-e2e.md`; `scripts/accept-p8-cert-reload.sh`; `P8-acceptance.md` §4.8b |
| `two-panel` | 34 PASS lines, 1 documented SKIP, 0 FAIL | `docs/evidence/P8-6-two-panel-e2e.md`; `scripts/accept-p8-two-panel.sh` |
| `shared-db` | 36 PASS lines in the final matrix (31 lease/model checks + 5 direct-overview read checks), 0 FAIL | `docs/evidence/P8-6-shared-db-lease.md` (its own run records the 31 lease/model checks; header/§9 now note the 36-line matrix count); `P8-acceptance.md` §4.10 |
| `overview-live` | 26 PASS lines, 0 FAIL, 0 SKIP | `docs/evidence/P8-6-direct-overview-e2e.md`; `scripts/accept-p8-direct-overview.sh` |
| `upload` | 49 PASS lines, 0 FAIL, 0 SKIP | `docs/evidence/P8-6-upload-e2e.md`; `scripts/accept-p8-upload.sh` |
| `revoke` | 53 PASS lines, 0 FAIL, 0 SKIP | `docs/evidence/P8-6-revoke-e2e.md`; `scripts/accept-p8-revoke.sh` |
| `docker-image` | 51 checks / 52 PASS lines including the summary line, 0 FAIL | `docs/evidence/P8-6-docker-image-e2e.md`; `scripts/accept-p8-docker-image.sh` |

The single two-panel SKIP is a model limit, not a missed assertion: a live
cross-panel writer-lease conflict cannot be represented when the two panels own
independent SQLite databases. The script seeds the foreign holder through the
production repository call and then drives A's real control-anchor and force
routes. The shared-DB slice is the live two-panel lease proof.

## 3. Verification summary

Recorded runs:

| Gate | Exact result | Provenance |
|---|---|---|
| P7 Docker acceptance | `checks=30 pass=28 fail=0 skip=2`; `P7 ACCEPTANCE PASS (28/30 checks, 2 environment-limited)` | `docs/evidence/P7-acceptance.md`; 2026-12-06 |
| P7 host fallback | `checks=28 pass=25 fail=0 skip=3`; `P7 ACCEPTANCE PASS (25/28 checks, 3 environment-limited)` | `P7-acceptance.md` §4 |
| P7 Go suite | Every package `ok`, 0 failures (the P7 document does not record a package count) | `P7-acceptance.md` §5 |
| P7 web suite | 295 tests, 295 pass, 0 fail; typecheck/lint/build PASS; lint-arch 0 violations | `P7-acceptance.md` §5 |
| P8 acceptance matrix | **21/21 steps PASS, 0 FAIL, 0 environment SKIP, 1 documented SKIP line inside a passing step; 5m42s wall clock** | `docs/evidence/P8-acceptance.md`; `build/p8-acceptance-final-r6/matrix.tsv` |
| P8 Go suite | 78 packages `ok`, 0 FAIL, 85 s | `P8-acceptance.md` §3, §4.2; `build/p8-acceptance-final-r6/logs/go-test.log` |
| P8 architecture lint | `lint-arch: 0 violation(s)` | `P8-acceptance.md` §3, §4.3 |
| P8 web typecheck/lint | no type errors; `lint-web: 0 violation(s)` | `P8-acceptance.md` §3, §4.4 |
| P8 web build | fresh vite build byte-identical to `web/dist`, 77 files | `P8-acceptance.md` §4.4; `build/p8-acceptance-final-r6/web-dist/` |
| P8 web UI | 311 tests, 311 pass, 0 fail | `P8-acceptance.md` §4.4 |
| P8 UI contracts | 17 tests, 17 pass, 0 fail (four P8 suites; subset of the 311) | `P8-acceptance.md` §4.4 |
| P8 cert-reload E2E (`cert-reload-e2e` matrix step) | 44 PASS lines, exit 0, host processes, no Docker | `docs/evidence/P8-6-cert-reload-e2e.md` §4; `P8-acceptance.md` §4.8b |

The P8 matrix row counts are: `rollout` 172 checks; `go-test` 78 packages;
`lintarch` 0; web 311/17; `tunnel` 50; `mtls` 33; `wss` 35; `cert-reload` 34;
`cert-reload-e2e` 44; `two-panel` 34 + 1 SKIP; `shared-db` 36;
`overview-live` 26; `upload` 49; `revoke` 53; `docker-image` 51 checks
(52 PASS lines); `cleanup` and `git-guard` PASS.

Provenance notes:

- P7 Docker SKIPs are the two writes the offline image cannot execute: site
  apply (no nginx in the image) and app-index refresh (no signed index/network).
  The host fallback adds the cron write SKIP by policy (a host cron write would
  reconcile the real `/etc/cron.d/saopanel`) and keeps the site write skipped
  because the host nginx is the production instance; apps stays offline.
  `P7-acceptance.md` §3 C5 and §4 record both cases.
- The P7 acceptance document originally named `build/p7-runs/*.log`; no such
  directory exists and `scripts/accept-p7.sh` never produced it (it logs to the
  temporary `build/p7-accept` work dir and deletes it unless `KEEP=1`;
  `build/` is gitignored). `P7-acceptance.md` now states this. No P7 run log is
  retained; rerun the script for a release audit. The P8 r5 and r6 run
  directories are present; the r6 matrix (`build/p8-acceptance-final-r6/`) is
  authoritative for this report.
- Counts in older slice records can be lower than the final matrix because
  later slices added checks to the same script (for example,
  `shared-db` 31 lease/model checks in its own record versus 36 PASS lines in
  the final matrix after the five direct-overview checks). The final matrix is
  authoritative for the P8 acceptance total.
- All acceptance scripts set the documented `umask 0022`; the session's
  inherited `umask 077` makes two unrelated permission-mode assertions fail
  (`internal/backup` `0640`, `internal/paneltls`). This is an environment fact,
  not a P7/P8 defect.
- The P8 matrix was recorded at HEAD `9d4a759…` with the P8 work uncommitted;
  `git-guard` PASS means no `git add`, no commit and an unchanged index.

## 4. Remaining production gaps

These are coverage and deployment gaps, not failures of the recorded
acceptance. Production deployment must not claim more than the evidence below.

| # | Gap | What is missing | Evidence |
|---|---|---|---|
| 1 | Formal image absent | `saopanel:formal-latest` is absent in the P8 evidence. Every P8 Docker E2E builds a temporary image over `saopanel:dev-review` (ID `341216f0161c…`), which runs both processes as root. The product image's account split (`setpriv`/`saopanel`, `0640` token ownership) is outside acceptance. Note: the older P6 report recorded `saopanel:formal-latest` as `b88bc68a1a86`; the P8 evidence says it is absent, so the current state is missing/unknown and the tag must be rebuilt, not assumed. The P6 report keeps that historical line and now carries a current-state note (§4 there). | `P8-acceptance.md` §2, §8 item 13; `P8-6-direct-overview-e2e.md` row 25; `P6-final-report.md` §4 |
| 2 | No real WAN/NAT hosts | All "two-host" slices are two containers on one Docker daemon/private bridge. No real DNS, NAT, firewall, public CA/ACME, browser HTTPS, or large/concurrent WSS transfer was exercised. | `P8-acceptance.md` §8.1; `P8-6-wss-e2e.md` §11 |
| 3 | Relay DNS/TLS and B canonical origin | `relay-b.test` is a Host header over plain HTTP. DNS records and a certificate covering the relay Host are deployment inputs. B is not configured with the relay Host as its canonical public origin; master entrance/CSRF/admin gates do not apply to relayed requests, so B must protect itself; cookies must be host-only. | `P8-acceptance.md` §8.2; `P8-4b2b-relay-panel.md` §6; `P8-6-two-panel-e2e.md` |
| 4 | Certificate issuance/CRL/OCSP | Certificates are static fixtures. There is no issuance, renewal, expiry watcher, CRL, OCSP, serial allowlist, or per-node client certificate; one panel client identity is shared by all mTLS nodes; failed reloads are log-only; established connections keep the old TLS session until closed. The r6 matrix includes a 44-check host-process rotation E2E (`cert-reload-e2e`), but it is same-host, not WAN, and does not exercise systemd. | `P8-acceptance.md` §4.8b, §8.5; `P8-6-cert-reload-e2e.md` §4/§6 |
| 5 | `panel_tls` restart | The panel HTTPS listener (`panel_tls`) loads its cert/key at startup; replacing the pair requires a panel restart. The plain HTTP listener on 8080 remains as the documented rescue path and must be firewalled/fronted in production. | `P8-acceptance.md` §8.1; `P8-6-wss-e2e.md` §11 |
| 6 | Shared DB is single-host/global-admin | SQLite WAL requires one host and local block storage (no NFS/SMB). Users/roles/sessions are global: A's session is valid on B, with no tenant or per-panel ownership boundary. `panel_locks` is advisory TTL without a fencing token. A force takeover does not update the forcing panel's BFF `LeaseKeeper`; new-root state files (`node.token`, panel key) are initialized without a cross-process lock. | `P8-acceptance.md` §8.3; `P8-6-shared-db-lease.md` §12 |
| 7 | Separate DB lease unsupported | `node_writer_leases` lives in the panel SQLite DB. Separate panel databases do not coordinate. The supported shape is one control anchor plus read-only panels; cross-panel write/force requires the shared DB. | `P8-acceptance.md` §8.4; `docs/ops/P8-rollout.md` §7 gap 1 |
| 8 | Control anchor restart is manual | `PUT /control-anchor` only persists the desired `control_panel_id`, releases the local lease and returns `restart_required:true`. There is no live rebind; the operator restarts the agent. The two-panel run proves B's agent stayed with B. | `P8-4b2b-relay-panel.md` §4; `P8-acceptance.md` §4.9 |
| 9 | No browser E2E | The relay, direct overview, upload and image paths were exercised with curl/API calls and UI contract tests, not a real browser. There is no browser render of the relay Host, direct overview, upload flow, or image import; `public_url` should be HTTPS because the forwarded session cookie is a bearer credential. | `P8-acceptance.md` §8.7, §8.8; `P8-6-direct-overview-e2e.md` §9.1 |
| 10 | `web/dist` uncommitted | `web/dist` is tracked and embedded by `web/embed.go`, but the working tree has 147 dirty paths inside it: 73 tracked assets deleted, 73 new hashes untracked, `index.html` modified. HEAD's `web/dist` is stale relative to the P8 UI; a release must commit the rebuilt dist or the binary embeds the old SPA. | `P8-acceptance.md` §4.4, §8.12; current `git status` |
| 11 | 1242 dirty paths | HEAD is unchanged at `9d4a759…`, but the tree has 1242 paths at this report update: 653 untracked, 400 deleted, 189 modified (the r6 run itself saw 1241). P7/P8 scripts, plans and evidence files are among the untracked files. This is not a release state. | `P8-acceptance.md` §2; current `git status --porcelain` |

Additional gaps already recorded in the P8 evidence:

- No live cross-panel lease conflict with independent DBs; the two-panel SKIP is
  a model limit (`P8-acceptance.md` §8.4).
- mTLS data-plane breadth: SSE, multi-MiB upload/download and concurrent
  streams are covered through the tunnel, not end to end over mTLS
  (`P8-acceptance.md` §8.6).
- Upload resumability: an agent restart discards an in-flight session; no
  cross-process resume, offset negotiation or SPA-driven upload; quota/TTL/
  sweeper were not stressed (`P8-acceptance.md` §8.7).
- Revocation edge cases: in-flight request at revocation, mid-upload
  revocation, revocation while the panel is down, and revocation under a
  shared DB with another panel holding a lease (`P8-acceptance.md` §8.9).
- Direct overview: local loopback/HTTP only; no cross-host DNS/TLS validation,
  no browser render, no load/latency stress, and the registry cache is
  load-at-start, so a row created by B after A starts is not hot-reloaded.
  Failure injection is local, not a remote DNS/TLS/hostile-address scenario
  (`P8-acceptance.md` §8.8, §8.10; `P8-6-direct-overview-e2e.md` §9).
- Test-environment umask: the Go suite must run with `umask 0022` for two
  permission-mode assertions (`P8-acceptance.md` §8.11).

## 5. Release checklist

Do not tag or call this production until every item below is done and its
evidence is recorded. The commands are for the release owner; this report did
not run them.

- [ ] **1. Commit code, scripts, docs and `web/dist`.**
  ```bash
  cd /root/work/saopanel-git
  make web                 # rebuild the SPA if web/src changed
  git add -A               # includes web/dist and the untracked P7/P8 scripts/docs
  git commit -m "P7/P8: legacy removal and cross-host node layer"
  git status --porcelain   # must be empty
  git rev-parse HEAD       # record the release commit
  ```
  Without this, the release binary embeds HEAD's stale `web/dist` and the P8
  scripts/evidence are not in the release history.

- [ ] **2. Re-run the full gates on the clean commit.**
  ```bash
  umask 0022
  go test ./... -count=1
  go run ./internal/tools/lintarch
  pnpm --dir web run typecheck
  pnpm --dir web run lint
  pnpm --dir web run build
  node --test web/scripts/*.test.mjs
  scripts/accept-p7.sh
  MODE=host scripts/accept-p7.sh
  STAMP=release-candidate bash scripts/accept-p8.sh
  ```
  Expect the same recorded counts: P7 28/30 Docker and 25/28 host; P8 21/21
  including the `cert-reload-e2e` matrix step; Go 78 packages;
  web 311 + 17 P8 UI tests; cert-reload E2E 44 PASS. The matrix preflight
  `bash -n`s all eleven `accept-p8-*.sh` scripts and runs the cert E2E, so the
  separate `bash scripts/accept-p8-cert-reload.sh` invocation is now only a
  focused diagnostic.

- [ ] **3. Build `saopanel:formal-latest`.**
  ```bash
  docker build -f deploy/Dockerfile -t saopanel:formal-latest .
  docker image inspect saopanel:formal-latest
  ```
  This needs Docker and network access for the `golang:1.23-bookworm` build
  stage and Alpine packages, unless the release environment pre-seeds them.
  Record the image ID and verify the entrypoint/account split; do not ship the
  `saopanel:dev-review` development image.

- [ ] **4. Run the Docker slices against the formal image.**
  ```bash
  export BASE_IMAGE=saopanel:formal-latest
  STAMP=formal-release bash scripts/accept-p8.sh
  ```
  `tunnel`, `mtls`, `two-panel`, `upload`, `revoke` and `docker-image` support
  `BASE_IMAGE`; `wss` builds static binaries, and `shared-db`/`overview-live`
  are host mode. Also run a formal-image smoke for setup/login, the built-in
  agent, one v1 read/write and one node read, because the P7 acceptance Docker
  path builds its own `alpine`-based test image, not the product image.

- [ ] **5. Supply the deployment inputs.**
  From `docs/ops/P8-rollout.md` §7: unique `panel.id` for every panel; DNS for
  the master and every `relay_host`; TLS certificates covering those names;
  B's `public_url`/TLS and canonical relay origin; agent server certs with
  SAN = the advertised name/IP and the panel's CA; panel client certificate/key
  for each agent's client CA; per-panel `nct_` enrollment; firewall rules (node
  outbound WSS 443, mTLS 7443 only from panel IPs, master/B 443, master→B
  target port); certificate lifecycle owner (issuance, rotation, revocation,
  CRL/OCSP); B admin/2FA and host-only cookie configuration; read-only panel
  identity if B only reads; shared-vs-separate lease store decision; backup
  destination and restore drill; monitoring/log retention; capacity/uplink
  plan.

- [ ] **6. Run a canary rollout and rollback drills.**
  Follow `docs/ops/P8-rollout.md` §0.2, §2 and §3: one non-home node at a time,
  then the home node last. Drill tunnel→loopback (home only), mTLS→tunnel,
  relay→direct, control-anchor revert and lease release. Stop on the runbook's
  stop conditions; do not combine entry-mode, mTLS and anchor changes in one
  window.

- [ ] **7. Record explicit acceptance of the remaining gaps.**
  Formal image, WAN/NAT, relay DNS/TLS, certificate lifecycle, `panel_tls`
  restart, shared-DB/global-admin, separate-DB lease, manual control-anchor
  restart and browser E2E are not closed by the P7/P8 acceptance. A production
  decision needs an owner and a sign-off for each, or a deployment scope that
  does not rely on it (for example, one anchor plus read-only panels rather
  than cross-panel writes).

- [ ] **8. Tag only after 1–7 pass.** Keep the pre-P7 code rollback point and
  the formal image ID; legacy data is not recoverable by design. Verify that
  the image the P6/P7 records name (`b88bc68a1a86`) still exists and resolves
  to the intended digest; the P8 evidence reports `saopanel:formal-latest`
  absent, so do not assume the old tag is available.

## 6. Inconsistencies found

These are documentation/harness inconsistencies, not failed acceptance checks.
The recorded PASS results remain valid for their stated scopes. All findings
below were resolved by the 2026-12-07 documentation and r6 acceptance passes;
there is no open cert-reload matrix inconsistency.

| # | Finding | Where | Assessment / action |
|---|---|---|---|
| 1 | The shared-DB record says 31 PASS lines; the final matrix says 36. | `P8-6-shared-db-lease.md` §2 header/§9; `P8-acceptance.md` §4.10 | **Resolved (doc pass).** The record's header, §2 intro and §9 now state 31 PASS in its own run and 36 in the final matrix (31 lease/model + 5 direct-overview), with the script-revision explanation. No re-run; the lease result is unchanged. |
| 2 | The shared-DB record says the master overview has no boundary and the planned read-only pull is unnecessary. A live read-only direct-overview route and a 26-check E2E now exist. | `P8-6-shared-db-lease.md` §7 item 3; `P8-6-direct-overview-e2e.md`; `P8-acceptance.md` §4.11 | **Resolved.** §7 item 3 now describes the shipped route as a read/projection through B, keeps the global-admin boundary, and states that separate DBs fail closed with `503 secondary_panel_auth_failed`. |
| 3 | The rollout runbook calls a panel-to-panel overview a gap and says A has no read path; the direct-overview route exists and is statically checked by the rollout gate. | `docs/ops/P8-rollout.md` §2.4, §3.3, §7 table row 13 and §7 item 2; `scripts/accept-p8-rollout.sh`; `P8-acceptance.md` §4.11 | **Resolved.** The runbook now documents `GET /api/nodes/{id}/overview`, the shared-DB precondition and `503`/`502`/`504` errors. The static gate now asserts the route/shared-DB/503 text instead of the stale phrase and passes (172 checks). |
| 4 | The direct-overview record says it is "not yet in the P8 matrix"; the r5 matrix does include `overview-live` with 26 PASS. | `P8-6-direct-overview-e2e.md` §8 item 8; `P8-acceptance.md` §3, §4.11 | **Resolved.** §8 item 8 now records `overview-live` in the matrix (26 PASS, §4.11) and the five-check read in the `shared-db` step (§4.10). |
| 5 | P8-0 planned `docs/design/agent-transport.md`; the file does not exist. | `docs/plan/20-P8-跨主机多节点.md` §P8-0; `docs/design/agent-transport.md` | **Resolved.** New `docs/design/agent-transport.md` covers tunnel frames/timeouts/cancel/backpressure, NodeID binding, mTLS, Host relay, direct overview, auth and limits, and indexes the evidence; plan P8-0 is annotated as delivered. |
| 6 | P7 acceptance references `build/p7-runs/*.log`; the directory is absent. | `P7-acceptance.md` §2/§5/§6; `scripts/accept-p7.sh` | **Resolved.** The document now says no log is retained, that `build/p7-runs/*.log` was never produced, and that the script logs to the temporary `build/p7-accept` dir (deleted unless `KEEP=1`; `build/` is gitignored). |
| 7 | The P6 report records `saopanel:formal-latest` = `b88bc68a1a86`, while the P7 plan uses that image as the pre-P7 rollback point. The P8 acceptance says `saopanel:formal-latest` is absent. | `docs/evidence/P6-final-report.md` §4; `docs/plan/19-P7-legacy壳移除.md:213`; `P8-acceptance.md` §2, §8 item 13 | **Resolved as documentation.** The P6 report keeps the historical b88 line and adds a 2026-12-07 current-state note: the tag is absent, must be inspected or rebuilt, and b88 is only an unverified rollback candidate. The image is still missing, so §4 gap 1 stands. |

## 7. Report file and method

- Report file: `docs/evidence/P7-P8-final-report.md` (this document).
- Evidence read: `docs/evidence/P7-acceptance.md`,
  `docs/evidence/P8-acceptance.md`, all `docs/evidence/P8-6-*.md`,
  `docs/evidence/P8-4b2b-relay-panel.md`, `docs/evidence/P8-5-mtls.md`,
  `docs/ops/P8-rollout.md`, `docs/plan/19-P7-legacy壳移除.md`,
  `docs/plan/20-P8-跨主机多节点.md` and the new
  `docs/design/agent-transport.md`.
- No code, test, migration, Dockerfile or deploy unit was changed. No `git add`
  or `git commit` was run; the index is untouched.
- This report's original pass changed only this report. Its 2026-12-07
  documentation pass resolved §6 rows 1–7 in:
  `docs/evidence/P8-6-shared-db-lease.md`, `docs/ops/P8-rollout.md`,
  `scripts/accept-p8-rollout.sh`, `docs/evidence/P8-6-direct-overview-e2e.md`,
  `docs/evidence/P6-final-report.md`, `docs/plan/20-P8-跨主机多节点.md`,
  `docs/evidence/P7-acceptance.md`, the new `docs/design/agent-transport.md`,
  and this report.
- The r6 acceptance pass changed `scripts/accept-p8.sh` (added the
  `cert-reload-e2e` step, the eleventh-script preflight, `SKIP_CERT_RELOAD_E2E`
  and the `build/p8r-cert-reload.*` cleanup glob), `docs/evidence/P8-acceptance.md`
  and this report. It ran `bash -n` on all eleven scripts, then
  `STAMP=final-r6 bash scripts/accept-p8.sh` with `umask 0022`: exit 0,
  **21/21 steps, 0 FAIL, 0 environment SKIP, 1 documented two-panel SKIP line**,
  5m42s. That run executed `go test ./...`, `lintarch`, the web chain, every
  Docker E2E step and the cert-reload E2E. The evidence tree is
  `build/p8-acceptance-final-r6/` (gitignored). No product code was touched.
- The working tree's dirty paths and HEAD `9d4a759…` are unchanged by the r6
  pass; no `git add` or `git commit` was run.

# P8 final acceptance — one matrix for the remote-node layer

> 2026-12-07 (UTC). Orchestrator: `scripts/accept-p8.sh`. This document records
> the full run that executes every P8 acceptance slice in a clean state and
> reports one PASS/FAIL/SKIP matrix.
>
> **Result: P8 ACCEPTANCE PASS — 21/21 steps, 0 FAIL, 0 environment SKIP,
> 1 documented SKIP line inside `two-panel`. Wall clock 5m42s.**
>
> Run directory (gitignored): `build/p8-acceptance-final-r6/` with `matrix.tsv`,
> `run.log`, `logs/<step>.log`, `docker-df.before`, `docker-df.after`, and the
> throwaway `web-dist/` the build check compared against `web/dist`.

## 1. Scope and command

```bash
cd /root/work/saopanel-git
STAMP=final-r6 bash scripts/accept-p8.sh          # exit 0
```

The orchestrator runs these steps in order and collects the rows itself; it
runs the scripts that carry the runtime assertions. `cert-reload` stays as the
cheap static gate (definitions and tests, no process); `cert-reload-e2e` is the
real host-process rotation over the mTLS data plane. Both are in the matrix.

| Step | Command |
|---|---|
| `rollout` | `bash scripts/accept-p8-rollout.sh` (172 static checks) |
| `go-test` | `go test ./... -count=1` (umask 022) |
| `lintarch` | `go run ./internal/tools/lintarch` |
| `web-typecheck` | `pnpm --dir web run typecheck` |
| `web-lint` | `pnpm --dir web run lint` |
| `web-build` | `vite build` to a temp dir, byte-compared with `web/dist` |
| `web-ui` | `node --test web/scripts/*.test.mjs` (311 tests) |
| `web-ui-p8` | the four `node-*.test.mjs` P8 UI contracts (17 tests) |
| `tunnel` | `bash scripts/accept-p8-tunnel.sh` |
| `mtls` | `bash scripts/accept-p8-mtls.sh` |
| `wss` | `bash scripts/accept-p8-wss.sh` |
| `cert-reload` | static cert reload/SIGHUP definitions (34 checks, inline) |
| `cert-reload-e2e` | `bash scripts/accept-p8-cert-reload.sh` (44 PASS, host processes, no Docker) |
| `two-panel` | `bash scripts/accept-p8-two-panel.sh` |
| `shared-db` | `bash scripts/accept-p8-shared-db-lease.sh` (lease + direct-overview read) |
| `overview-live` | `bash scripts/accept-p8-direct-overview.sh` (direct-overview E2E) |
| `upload` | `bash scripts/accept-p8-upload.sh` |
| `revoke` | `bash scripts/accept-p8-revoke.sh` |
| `docker-image` | `bash scripts/accept-p8-docker-image.sh` |
| `cleanup` | remove the fixed P8 Docker names/temp trees, compare the daemon |
| `git-guard` | HEAD unchanged and the index untouched |

Before this run, the preflight asserts that **all eleven P8 scripts** exist and
pass `bash -n`, and that `scripts/accept-p8.sh` itself parses. It does not
`git add`, commit, or write a tracked file: the only writable areas are `build/`
and the fixed Docker resource names listed in §6.

New in this revision: `scripts/accept-p8-cert-reload.sh` joins the matrix as
`cert-reload-e2e`. The existing static `cert-reload` gate is kept because it is
fast, read-only and catches a missing reload wire or rotation test even when the
live step is skipped. The two cert steps are complementary, not duplicates: the
static step checks the definitions and test inventory; the E2E step builds the
current checkout, starts a panel and an agent as host processes, rotates
cert/key/client-CA under them and proves the wire behaviour without a restart.
The WSS evidence record is `docs/evidence/P8-6-wss-e2e.md`; the cert E2E's own
record is `docs/evidence/P8-6-cert-reload-e2e.md`.

One orchestration race was found and fixed in an earlier revision: the `mtls`
script read `home_node_id` immediately after login, but the panel assigns it
when the built-in agent's Hello lands a few milliseconds later. The step failed
once (`FAIL the panel has no home node`) in `build/p8-acceptance-final-r4/` and
passed when run alone. `accept-p8-mtls.sh` now waits up to 30 s for the row; no
product code changed. This revision adds only the cert E2E matrix step, its
preflight entry and cleanup glob; no production code changed.

## 2. Environment

| Item | Value |
|---|---|
| Repository | `/root/work/saopanel-git` |
| HEAD | `9d4a759ac102fda92786378b3b43e53930e3ff33` (unchanged before/after) |
| Working tree | 1241 uncommitted paths at the run; the P8 work is not committed |
| Docker | 29.10.1, daemon reachable |
| Base images | `alpine:3.20`, `busybox:1.36`, `saopanel:dev-review` (ID `341216f0161c…`) |
| Formal image | `saopanel:formal-latest` absent; every Docker E2E builds a temporary image over `saopanel:dev-review` and leaves the base unchanged. The WSS slice builds no image at all: it runs static binaries on `alpine:3.20`; the cert E2E builds two static Go binaries into `build/` and uses no Docker. |
| Go | go1.23.12 linux/amd64 (`.toolchain/go`) |
| Node / pnpm | v24.9.0 / 10.34.9, `web/node_modules` installed |
| sqlite3 / dd / ss / file | 3.40.1 / present / present / present (shared-DB, image and WSS slices) |
| OpenSSL | 3.0.22 (mTLS/WSS fixtures and the cert E2E CA-A/CA-B chains) |
| Mode | all slices in one run; Docker E2E on loopback/private bridges, shared-DB and overview in host mode, cert E2E as two host processes |
| Network | no image pull and no module download: builds use the local base image and the module cache |

## 3. Matrix

```text
STEP           STATUS     TIME  NOTE
rollout        PASS         0s  P8 ROLLOUT PASS (172 checks)
go-test        PASS        85s  78 packages ok / 0 FAIL
lintarch       PASS         0s  lint-arch: 0 violation(s)
web-typecheck  PASS        31s  no type errors
web-lint       PASS         1s  lint-web: 0 violation(s)
web-build      PASS        14s  fresh vite build is byte-identical to web/dist (77 files)
web-ui         PASS         7s  311 tests pass / 0 fail
web-ui-p8      PASS         0s  17 tests pass / 0 fail
tunnel         PASS        26s  50 PASS lines / 0 SKIP / 0 FAIL
mtls           PASS        21s  33 PASS lines / 0 SKIP / 0 FAIL
wss            PASS        17s  35 PASS lines / 0 SKIP / 0 FAIL
cert-reload    PASS         0s  34 PASS lines / 0 SKIP / 0 FAIL
cert-reload-e2e PASS        9s  44 PASS lines / 0 SKIP / 0 FAIL
two-panel      PASS        21s  34 PASS lines / 1 SKIP / 0 FAIL
shared-db      PASS        11s  36 PASS lines / 0 SKIP / 0 FAIL
overview-live  PASS        12s  26 PASS lines / 0 SKIP / 0 FAIL
upload         PASS        34s  49 PASS lines / 0 SKIP / 0 FAIL
revoke         PASS        25s  53 PASS lines / 0 SKIP / 0 FAIL
docker-image   PASS        19s  52 PASS lines / 0 SKIP / 0 FAIL
cleanup        PASS         1s  PASS  Docker lists match the pre-run baseline; temp trees removed
git-guard      PASS         0s  PASS  HEAD 9d4a759… unchanged and the index is untouched
```

`P8 ACCEPTANCE PASS (21/21 steps passed, 1 documented SKIP line(s) inside passing steps)`

The one SKIP is inside `two-panel` and is a model limit, not a missed check:
a *live* cross-panel writer-lease conflict cannot be represented when the two
panels own independent SQLite databases. The script seeds the foreign holder
through the production repository call and then drives A's real control-anchor
and force routes (§4.9). It is listed by the orchestrator, not swallowed.

`docker-image` prints `PASS 51 lines, FAIL 0`; the matrix counts the 51 checks
plus that summary line (52 PASS lines). `cert-reload-e2e` is a standalone
`set -euo pipefail` script: its matrix note counts its 44 `PASS` lines plus the
zero SKIP/FAIL counters; its footer names the two PIDs. It starts no container
and leaves no temp tree.

## 4. Step evidence

### 4.1 `rollout` — 172 checks

```text
PASS runbook exists
PASS runbook is substantial (>= 200 lines)
PASS section: Preconditions
PASS section: Per-node migration order
PASS section: Rollback by layer
PASS tunnel E2E script is syntactically valid
== 5b. Admin surface: api_transport, entry mode and the direct overview ==
PASS overview route exists
PASS overview route is admin-session gated
PASS overview is a GET read, never a write route
PASS api_transport route is admin-session gated
PASS api_transport accepts only loopback, tunnel or mtls
PASS api_transport refuses loopback for a non-home node
PASS api_transport requires a typed confirmation
PASS api_transport reports the restart marker
PASS api_transport writes through the registry
PASS overview requires entry_mode=direct
PASS overview requires a stored public_url
PASS overview never follows a redirect
PASS overview refuses metadata hosts before DNS
PASS overview refuses metadata and link-local addresses after DNS
PASS overview carries only the session cookie
PASS overview sends no Authorization header
PASS overview bounds the secondary panel body
PASS overview fails closed when the second panel rejects the session
PASS overview is never cached
PASS web client calls the overview route
PASS web client calls the entry-mode route
PASS web client calls the api-transport route
PASS web overview card exists
PASS web api-transport card exists
PASS web direct-overview contract suite exists
PASS revoke E2E script is syntactically valid
PASS docker-image E2E script is syntactically valid
PASS direct-overview E2E script is syntactically valid
P8 ROLLOUT PASS (172 checks)
```

The static runbook gate covers `docs/ops/P8-rollout.md`, the panel/agent config
keys that actually exist, the quoted tunnel/mTLS/relay/lease defaults, the
retired `/relay/{id}` path, credential placement (Authorization header, not a
URL) and the admin routes for entry mode, `api_transport`, control anchor, force
lease and the direct overview. The overview checks pin the outbound policy the
handler documents: no redirect following, no metadata address, only the session
cookie, a 1 MiB body bound, and a typed fail-closed error when the second panel
rejects the session.

### 4.2 `go-test` — 78 packages, 0 fail

```text
ok  	saopanel/internal/agentcore	…
ok  	saopanel/internal/api	…
ok  	saopanel/internal/backup	…
…
ok  	saopanel/pkg/protocol
```

`go test ./... -count=1` passes all 78 packages. The step runs under
`umask 022` on purpose: this session's shell default is `umask 077`, under which
the permission-mode assertions in `internal/backup` (and, per the two-panel
evidence, `internal/paneltls`) fail because `0640` becomes `0600`. The
repository's documented test convention is `umask 0022` (all acceptance scripts
set it); no test or product file was changed. See §8.11.

### 4.3 `lintarch`

```text
lint-arch: 0 violation(s)
```

The import-boundary checker is clean (`internal/tools/lintarch`, 01 §2.4).

### 4.4 Web chain

```text
typecheck:  no type errors (vue-tsc --noEmit)
lint:       lint-web: 0 violation(s)
build:      PASS  fresh vite build is byte-identical to web/dist (77 files)
UI:         ℹ tests 311  ℹ pass 311  ℹ fail 0  ℹ skipped 0
P8 UI:      ℹ tests 17   ℹ pass 17   ℹ fail 0
```

- The build check writes to `build/p8-acceptance-final-r6/web-dist`, then
  `diff -rq` against the working tree's `web/dist`: byte-identical, 77 files.
  It deliberately does not run `pnpm run build` in place because `web/dist` is
  tracked (embedded by `web/embed.go`); the temp output proves the pipeline
  without rewriting a tracked path.
- `web-ui-p8` runs the P8 contracts explicitly, so the feature names are in the
  matrix even though the full suite also covers them:
  `node-direct-overview` 4, `node-entry-mode` 5, `node-control-anchor` 4,
  `node-writer-lease` 4 tests.

One honest note: the working tree's `web/dist` is the rebuilt P8 output, not
HEAD's copy (`git status`: 73 tracked assets deleted, 73 new hashes untracked,
`index.html` modified). The build check proves **the working tree's dist matches
the working tree's source**; a release still has to commit the rebuilt dist
(§8.12).

### 4.5 `tunnel` — 50 PASS

```text
PASS the panel global token cannot open /agent/tunnel (nct_ required)
PASS panel issued credential_prefix=nct_… epoch=1
PASS first tunnel connect marked p8e-b api_transport=tunnel; home … stays loopback
PASS the panel container has no listener on the node's 127.0.0.1:7443; only the tunnel can serve that read
PASS the tunnel read succeeded with no panel etc/agent/api.token (panel-only host)
PASS writer lease after the write: holder=p8e-panel epoch=1 expired=false
PASS POST /v1/files/upload carried 5 MiB over the tunnel
PASS GET /v1/files/download streamed 6 MiB over the tunnel
PASS GET /v1/logs/tail/stream streamed an SSE lines frame through the tunnel
PASS node stopped: the same read answers 503 agent_api_unavailable (the closed loopback is not a fallback)
PASS node restarted: control link + tunnel reconnected on the persisted nct_ (sha256=…, epoch unchanged)
PASS api_transport=tunnel persisted across the panel restart
PASS no nct_/enr_ plaintext in either container log, no Bearer header in the panel log
```

Two containers, one published endpoint, the node enrolled out of band. The
panel's built-in agent is stopped and its local `etc/agent/api.token` removed,
so every successful read is provably tunneled and needs no panel-local
credential. Node and panel restarts reconnect on the same `nct_`.

### 4.6 `mtls` — 33 PASS

```text
PASS agent listener is mTLS: … transport=mtls url=https://127.0.0.1:17443
PASS no tunnel client: … "agent tunnel disabled" reason="agent.api.transport=mtls"
PASS plaintext HTTP is refused: the listener answers 400 'Client sent an HTTP request to an HTTPS server' and never an API body
PASS no client certificate fails the handshake … certificate required
PASS a client cert from another CA fails the handshake … unknown ca
PASS a trusted client cert completes TLS; the bearer gate still answers 401
PASS api_transport=loopback with an https address answers 503 agent_api_unavailable and reaches the agent zero times (no silent scheme downgrade)
PASS GET /api/v1/files and /api/v1/files/content answer 200 over mTLS
PASS panel log: time=… level=DEBUG msg="agent mtls response" addr=https://127.0.0.1:17443 … status=200
PASS rogue client identity: panel answers 503 agent_api_unavailable, agent logs a TLS handshake error and serves zero requests
PASS server identity is verified against nodes.mtls.ca_file: 503 x509 unknown authority
PASS no private key, client key or api token in any boot log; no Bearer header; server key stays 0600
PASS docker system df: no containers, no volumes, only the base images from the start of the run
```

The negative controls are the point: no silent scheme downgrade, no loopback
fallback, no `InsecureSkipVerify`, and mTLS is machine identity (a valid cert
still gets 401 from the bearer gate). The `nodes.api_transport=mtls` row used in
this slice is now also settable through `PUT /api/nodes/{id}/api-transport`
(covered statically in §4.1); the slice still writes it through the store and
restarts the panel, which is the operator-equivalent flow.

### 4.7 `wss` — 35 PASS

The WSS/TLS cross-host slice: a panel with `panel_tls` on an operator-supplied
certificate, and a second node that reaches `/agent` and `/agent/tunnel` over
`wss://` trusting only the test CA. Its full record is
`docs/evidence/P8-6-wss-e2e.md`; this is the matrix run.

```text
PASS built saopanel and saopanel-agent from the working tree (CGO_ENABLED=0, static)
PASS server certificate SANs: DNS:p8w-panel, DNS:localhost, IP Address:127.0.0.1, IP Address:172.31.86.10
PASS leaf verifies against the test CA for DNS p8w-panel, IP 172.31.86.10 and 127.0.0.1
PASS leaf is CA:FALSE with serverAuth EKU, issued by the CA, refused by the rogue CA
PASS private keys are 0600; the panel mount holds only the leaf pair, never the CA key
PASS panel HTTPS listening on 18443 with cert_source=external self_signed=false
PASS GET /healthz over TLS: {"enabled":true,"running":true,"listen":"0.0.0.0:8443","cert_source":"external","self_signed":false,"cert_file":"/pki/panel.crt"}
PASS the plain HTTP listener on 18206 still answers 200 (the documented rescue path)
PASS s_client: TLS handshake OK, version=TLSv1.3, peer CN=p8w-panel, chain verified
PASS plaintext HTTP to 18443 -> 400 "Client sent an HTTP request to an HTTPS server."
PASS client verification: DNS p8w-panel and IP 127.0.0.1 accepted, wrong name and rogue CA refused
PASS administrator created via /api/auth/setup over TLS
PASS login as admin over TLS succeeded
PASS panel is panel-only: GET /api/nodes has 0 rows before the node's Hello
PASS POST /api/nodes/enroll -> 201 enrollment_id=ne_… prefix=enr_… (plaintext withheld)
PASS GET /api/nodes after enroll: 0 rows (the row appears only after the WSS Hello)
PASS panel approval public key published (sha256=365ba604…)
PASS agent control link up over WSS: … server=wss://p8w-panel:8443/agent
PASS agent tunnel up over WSS: url=wss://p8w-panel:8443/agent/tunnel … (no query, no token)
PASS panel sockets: 2 established from 172.31.86.2 on :8443 (TLS), 0 on :8080
PASS node p8w-b online/active, api_transport=tunnel, credential_prefix=nct_… epoch=1
PASS token file replaced by nct_: prefix=nct_… length=47 sha256=555167… mode=600 root:root
PASS panel-only host: no local agent token and no 127.0.0.1:7443 listener
PASS GET /api/nodes/p8w-b/v1/files answered 200 and lists tunnel-marker.txt
PASS GET /v1/files/content returned the node marker byte for byte through the tunnel
PASS PUT /v1/files/content over the tunnel wrote the node file (sha256=e450cf9e…)
PASS writer lease after the write: holder=p8w-panel epoch=1 expired=false
PASS rogue CA node refused: … x509: certificate signed by unknown authority
PASS node without SSL_CERT_FILE refused by the system roots: … x509: certificate signed by unknown authority
PASS plaintext ws:// to the TLS port refused: … websocket: bad handshake (http 400)
PASS no negative-test node reached /agent or created a row; no plaintext fallback exists
PASS node stopped: the same read answers 503 agent_api_unavailable (no loopback fallback)
PASS both WSS links reconnected on the persisted nct_ (sha256 unchanged, epoch 1, no re-enrollment)
PASS no nct_/enr_ (shape or plaintext), no Bearer header, no key material, no token in argv
PASS containers, bridge and temp tree removed; no image or volume was created
P8-6 WSS/TLS E2E PASSED (node=p8w-b, panel_tls=external, server_cert=CN p8w-panel)
```

The two containers are separate network namespaces and filesystems on one
daemon, not two physical hosts. The panel is panel-only, so every node read is
provably tunneled; the TLS port is proven by `s_client`, by the plaintext 400
and by the panel's own socket table (two `ESTABLISHED` sockets on `:8443`,
zero on `:8080`). The negative nodes never reach `/agent` and create no row.

### 4.8 `cert-reload` — 34 static checks

The static definitions gate is intentionally separate from the live rotation.
It is read-only (grep/stat over tracked sources, no process, no Docker) and
stays in the matrix so a missing reload wire or rotation test is caught even on
a run that sets `SKIP_CERT_RELOAD_E2E=1`. The behaviour is proven by
`cert-reload-e2e` (§4.8b) and by the Go suites below.

```text
PASS  tlsreload defines Files/Material/Reloader
PASS  tlsreload Get(force bool) is the SIGHUP entry
PASS  tlsreload caches on the (mtime, size) signature
PASS  tlsreload keeps the previous material when a read fails
PASS  tlsreload records a version only after a complete parse
PASS  tlsreload parses cert, key and CA as one set
PASS  tlsreload rejects a mismatched or half-written triple
PASS  agent API exposes HasTLS/ReloadTLS
PASS  agent handshake consults the reloader on every connection
PASS  agent ReloadTLS forces the three-file re-read
PASS  agent failed reload keeps the previous identity
PASS  agent handshake hook is installed on the base config
PASS  agent server wires the handshake hook
PASS  agent TLS config is rebuilt from one Material with ClientAuth
PASS  agent refuses the handshake when no identity ever loaded
PASS  agent reload path imports the shared tlsreload core
PASS  panel mTLS client exposes HasMTLS/ReloadMTLS
PASS  panel mTLS reload forces the three-file read
PASS  panel mTLS call notices a replaced file without SIGHUP
PASS  panel mTLS bad reload fails the call closed
PASS  panel mTLS client still verifies the node chain
PASS  panel reload path imports the shared tlsreload core
PASS  agent registers SIGHUP and owns the subscription
PASS  agent consumes SIGHUP with the API disabled
PASS  agent watcher logs a no-op instead of implying a reload
PASS  panel registers SIGHUP
PASS  panel consumes SIGHUP when the app is built
PASS  panel watcher logs a no-op instead of implying a reload
PASS  every systemd unit sends SIGHUP on systemctl reload
PASS  agent SIGHUP loop test drives one reload per signal
PASS  panel client rotation test forces ReloadMTLS
PASS  panel client bad-reload test fails closed
PASS  agent listener rotation test forces ReloadTLS
PASS  agent listener bad-reload test keeps the previous identity
INFO  34 cert-reload static checks passed
```

The behaviour also runs in `go-test`:

- `internal/agentcore/api_mtls_reload_test.go` — the listener swaps server
  cert and client CA on the next handshake without a restart; `ReloadTLS`
  forces the read; the old CA stops authenticating; a mismatched pair or a
  CA with no certificate keeps the previous identity, refuses handshakes
  without ever serving plaintext, and recovers after repair.
- `internal/bff/mtls_reload_test.go` — the panel client picks up a rotated
  keypair on the next call; `ReloadMTLS` forces it; a broken replacement is
  `503 agent_api_unavailable` for that call, never a stale certificate.
- `cmd/agent/tls_reload_test.go` — one SIGHUP drives exactly one reload and
  cancellation ends the loop; a loopback listener does not reload.

Scope is precise: this is the **mTLS data plane** (agent API listener and the
panel's node client). The panel's own `panel_tls` HTTPS listener still loads its
pair at startup and needs a restart after replacement (§8.1). SIGHUP is consumed
by both daemons even when no identity is configured, so `systemctl reload` can
never become a restart-by-signal; all four systemd units carry
`ExecReload=/bin/kill -HUP $MAINPID`.

### 4.8b `cert-reload-e2e` — 44 PASS, host processes, no Docker

`scripts/accept-p8-cert-reload.sh` is the live complement: it builds
`saopanel` and `saopanel-agent` from the current checkout, puts them in one
installation root as separate host processes, enrolls the agent, switches the
node row to `api_transport=mtls`, then rotates the agent server cert/client CA
and the panel client cert/key/CA on disk. The panel's next call reloads on the
`(mtime,size)` path; SIGHUP forces the reload. The run has **44 PASS lines**,
0 FAIL, 0 SKIP; it ends:

```text
P8-6 certificate reload E2E PASSED (panel_boots=2, node=p8r-cert-reload-node, panel_pid=6734, agent_pid=6636)
```

The only restart is the one-time setup switch from `loopback` to `mtls`
(`panel_boots=2`); the reload baseline is recorded after it and every later
rotation, bad replacement and repair keeps the same PIDs and `/proc` starttimes.
Key lines from the step log (`build/p8-acceptance-final-r6/logs/cert-reload-e2e.log`):

```text
PASS toolchain go1.23.12; ports panel=18130 agent=17443; no Docker
PASS built saopanel and saopanel-agent from the current checkout
PASS CA-A, CA-B, two server certs (SAN 127.0.0.1/localhost) and two panel client certs generated
PASS A and B chains verify independently; panel client A does not chain to CA B
PASS POST /api/nodes/enroll -> 201 … node=p8r-cert-reload-node token=enr_… (plaintext withheld)
PASS panel pid 6599 and agent pid 6636 are host processes in this PID namespace
PASS agent listens with mTLS: … transport=mtls url=https://127.0.0.1:17443
PASS no tunnel client: agent.api.transport=mtls
PASS node p8r-cert-reload-node row now has api_transport=mtls and api_addr=https://127.0.0.1:17443 (panel stopped)
PASS panel boot 2 reads api_transport=mtls; node mTLS client configured
PASS panel read and content over mTLS with CA-A: HTTP 200, marker matches
PASS plaintext HTTP is refused with 400 and no API body
PASS no client certificate fails the handshake: … tlsv13 alert certificate required
PASS agent serves CA-A server cert sha256=43:8F:EE:D8:D7:6…; panel client A reaches the bearer gate (401 unauthenticated)
PASS CA-A mTLS is real: server identity verified, client certificate required, bearer gate separate
PASS baseline pids: panel=6734 agent=6636 (starttime recorded)
PASS agent SIGHUP reloaded CA-B server cert/client CA in place (no restart)
PASS agent now serves CA-B server cert sha256=D7:B6:42:58:19:E…
PASS old CA-A client certificate is rejected at the handshake: … tlsv1 alert unknown ca
PASS new CA-B client certificate completes TLS and reaches the bearer gate (401)
PASS the running panel's old CA-A client identity fails closed (503 agent_api_unavailable) without a restart
PASS panel files replaced with CA-B; the next call reloaded on mtime and answered 200 (no SIGHUP, no restart)
PASS agent rejected the mismatched cert/key on SIGHUP and kept the previous CA-B identity
PASS agent log: … msg="agent API TLS reload failed; previous certificate remains active" …
PASS new handshakes and the panel still use the previous CA-B identity (200)
PASS the bad reload left the listener TLS-only (plaintext still 400, no API body)
PASS agent files repaired; SIGHUP reloaded CA-B again and the panel read answered 200
PASS panel rejected the mismatched cert/key on SIGHUP and stayed up
PASS panel log: … msg="panel mTLS client reload failed; mTLS calls fail closed until the files parse" …
PASS panel fails closed while the files are mismatched: 503 agent_api_unavailable, zero agent requests
PASS panel HTTP surface stays healthy (/healthz 200); only the mTLS call failed
PASS panel files repaired; SIGHUP reloaded CA-B and the panel read answered 200
PASS final state: CA-B server cert served, CA-B panel identity works, CA-A client rejected
PASS no restart across rotation/negative/repair: panel pid 6734 and agent pid 6636 unchanged
PASS panel /proc starttime 22890673 and agent /proc starttime 22890585 unchanged
PASS no panel-side agent call used plaintext http and no tunnel data plane was opened
PASS no private key, agent API token, node token or Bearer header in any process log
PASS private key files remain mode 0600 (agent server key, panel client key)
PASS both process groups stopped; panel and agent ports are free; temp tree removed
```

This is a same-host, same-PID-namespace rotation. It proves the mTLS reload
contract on the wire; it does **not** prove a two-host/WAN rotation, systemd
`reload` under a real unit, certificate issuance/CRL/OCSP, or the `panel_tls`
listener hot reload. Those remain deployment gaps (§8.5). The script's own
record is `docs/evidence/P8-6-cert-reload-e2e.md`.

### 4.9 `two-panel` — 34 PASS, 1 documented SKIP

Relay and entry mode:

```text
PASS A with Host: relay-b.test returns B's SPA root byte for byte
PASS SPA root paths stay absolute /assets paths; neither body nor headers carry a /relay/{id} prefix (src="/assets/index-NVoza9b-.js")
PASS relay /api/auth/session and /api/nodes are B's own origin (count=1, home=7a546f5ec458d8c5), not A's two-node view
PASS unknown Host is A's normal route (count=2, no proxy): B's /api/nodes log count did not move (4)
PASS /relay/{id}/ remains retired: 404 relay_path_proxy_removed
PASS http://panel-b:8080 answers directly with B's root and B's one-node API
```

Control anchor, force lease and independence:

```text
PASS control-anchor answers 423 node_write_lease_conflict with holder=panel-b epoch=1
PASS A's explicit force takeover moved the lease to panel-a with epoch 2
PASS control-anchor persists control_panel_id=panel-b, keeps relay entry fields and returns restart_required=true
PASS A restart preserved control_panel_id=panel-b on node 7a546f5ec458d8c5 and the relay still returns B's root
PASS no live rebind: B's agent stayed with B (connections=1, presence=online)
PASS A's BFF read for node 7a546f5ec458d8c5 answers 503 agent_api_unavailable (the browser relay is not a data plane)
PASS A holds no B node credential (epoch=0, no prefix)
PASS A's relay Host proxied browser HTTP only: zero B enrollments, zero B tunnels
PASS http://panel-b:8080 still answers with B's one-node API while A is stopped
```

SKIP (reported, not hidden):

```text
SKIP live cross-panel writer-lease conflict is not representable with independent
     panel databases; the seeded holder exercises A's real control-anchor/force routes
```

### 4.10 `shared-db` — 36 PASS (lease + a direct-overview read)

Lease and SQLite:

```text
PASS both panels have …/state/saopanel.db open (inode …); distinct identities panel-a/panel-b
PASS A's session cookie authenticates on B: one shared auth.key and sessions table
PASS WAL is active and integrity_check=ok while both processes have the DB open
PASS A's write landed … holder=panel-a epoch=1
PASS B got 423 node_write_lease_conflict holder=panel-a epoch=1; no B file, no second lease row
PASS A's graceful exit released its lease row; nodes.writer_epoch stayed 1
PASS the release let B acquire holder=panel-b epoch=2 and write its file
PASS A restarted against the shared DB … and it sees holder=panel-b epoch=2
PASS A got 423 holder=panel-b epoch=2; the holder did not move and no file was written
PASS B's explicit force takeover kept holder=panel-b and bumped the epoch 2 -> 3
PASS force is audited with actor=admin holder=panel-b epoch=3 previous=panel-b epoch 2
PASS the expired B row was free: A acquired epoch 4 and wrote; B then got 423 holder=panel-a epoch=4
PASS 6 parallel A writes = 200, 6 parallel B writes = 423 only, 12 parallel reads = 200
PASS B force-took A's live lease (holder=panel-b epoch 5, bumped from A's 4); A's next write got 423
PASS panel audit hash chain links across both processes; no fork
PASS concurrent empty-DB bootstrap succeeded in 3/3 attempts with one migration set (47)
PASS final SQLite state: WAL, integrity_check=ok, quick_check=ok
```

Section 3b adds the small direct-overview read to this slice (the fuller E2E is
`overview-live`, §4.11):

```text
PASS A set entry_mode=direct with public_url=http://127.0.0.1:18092 on the shared node …
PASS A's overview answered 200 with B's roster: node=… presence=offline (B's own verdict,
     A still holds the live link), counts nodes=1 offline=1, health=secondary_panel/ok,
     no public_url in the body, and B logged exactly one more GET /api/nodes
PASS no session cookie: 401 unauthenticated at the admin gate, B was called zero times
     (no synthesized panel-to-panel credential)
PASS entry_mode=relay: 409 overview_requires_direct, and relay without relay_host cleared public_url
PASS restoring direct mode makes the same overview answer 200 again (the policy is applied
     per request, not cached from the first call)
```

This is the opposite topology from §4.11: the agent's control link belongs to A,
so B's roster says `offline` while A's says online, and the route must repeat
B's verdict. The negative controls are the admin gate (401 before the handler)
and a relay entry mode (409).

### 4.11 `overview-live` — 26 PASS

The dedicated direct-overview E2E. Host mode: panel B opens the shared DB first
and B's **own** agent registers the node, so B reports `online` and A's own
roster reports the same durable row `offline`.

```text
PASS built saopanel and saopanel-agent from the current checkout into a private temp tree
PASS built the local request recorder (temp-only helper) with the checkout toolchain
PASS both panels hold the shared DB … open (inode …); identities panel-a/panel-b on ports 18095/18096
PASS A's session cookie authenticates on B: one shared auth.key and sessions table
PASS anonymous overview -> 401 before any outbound call (the route requires an admin session)
PASS B reports its own node … online (count=1, online=1, home=…)
PASS A's own roster reports the durable node … offline (count=1, online=0): the overview must not return this value
PASS local recorder ready on 127.0.0.1:18198 (GET /ready; every other request is logged with its headers)
PASS A overview of … -> 200 with B's status online and counts online=1 (A's own roster: offline/0);
     B's log grew by exactly one GET /api/nodes
PASS overview body is the selected view only: no session/CSRF echo, no public_url/lease/snapshot/credential, no B Set-Cookie
PASS outbound request is GET /record/api/nodes with only Cookie sp_session=<A session>, Accept and User-Agent
     (no Authorization/CSRF/Origin/Referer/forwarded/approval header, no second cookie)
PASS POST/PUT/DELETE to /api/nodes/{id}/overview -> 405; neither B nor the recorder saw a request,
     and B logged no write-method HTTP call
PASS relay node overview -> 409 overview_requires_direct
PASS relay (public_url cleared) is refused before the transport; B saw no request
PASS separate-DB overview -> 503 secondary_panel_auth_failed
PASS separate DB/auth key: B2 answers 401 to A's cookie, A maps it to 503 secondary_panel_auth_failed,
     and A's own session stays authenticated
PASS redirect overview -> 502 secondary_panel_redirected
PASS 302 is refused, not followed: 502 secondary_panel_redirected; the recorder saw exactly one request
PASS timeout overview -> 504 secondary_panel_timeout
PASS a 6s secondary answer hit the 5s client budget: 504 secondary_panel_timeout after 5s;
     the recorder saw exactly one request
PASS final overview still returns B's online/counts=1 while A's own roster still reports offline;
     the route is read-only and repeatable
PASS no Docker resource with prefix 'p8t-direct-overview' exists; the pre-run footprint is unchanged
PASS saopanel:formal-latest unchanged (absent)
PASS temp tree … removed; no process or file from this run remains
```

This closes the old "unit only" gap with the real boundary: A's browser session
is the only credential that crosses, the answer is B's status and counts (not
A's cached row), write methods answer 405, and the four failure modes are typed
(409 not-direct, 503 separate DB, 502 redirect, 504 timeout) without logging the
master browser out.

### 4.12 `upload` — 49 PASS

```text
PASS generated 70 MiB … as 9 chunks: 8x8 MiB + 6 MiB
PASS init 201 upload_id=… chunk_size=8388608 chunks=9 max_bytes=8589934592
PASS replayed init (same Idempotency-Key) returned the same upload_id
PASS chunk 0 streamed into the staging file: 15 intermediate sizes observed
PASS retried chunk 0 with different bytes: 409 upload_chunk_conflict
PASS skipped index 2 before index 1: 409 upload_out_of_order
PASS complete 200: node file is 73400320 bytes sha256=… mode=644; staging file removed
PASS the upload phase made exactly 16 tunnel calls … none loopback
PASS 70 MiB download … Range 206 … SSE tail still streams
PASS peak RSS (panel pid 8, agent pid 1): panel 74 MiB (+0 MiB from 74), agent 28 MiB (+5 MiB from 23);
     bound 40 MiB, so one 64 MiB body buffer would be visible
```

The 40 MiB growth bound is below the 64 MiB a buffered body would need; the
panel's absolute 74 MiB is its normal resident set, and the measured **growth**
is zero on the panel and 5 MiB on the agent. Every byte crossed `/agent/tunnel`;
the panel container had no loopback agent at all.

### 4.13 `revoke` — 53 PASS

```text
PASS built saopanel:p8r-revoke from saopanel:dev-review (base image unchanged, ID 341216f0161c…)
PASS built-in agent stopped; 127.0.0.1:7443 closed and etc/agent/api.token removed
PASS node p8r-b online/active mode=native entry_mode=relay
PASS panel issued credential_prefix=nct_Dv4ykObp epoch=1
PASS first tunnel connect marked p8r-b api_transport=tunnel; home … stays loopback
PASS GET /api/nodes/p8r-b/v1/files (list + content) answered 200 over the tunnel
PASS the panel has no local agent token and no listener on 127.0.0.1:7443
PASS POST /api/nodes/p8r-b/revoke -> 204 with an empty body
PASS GET /api/nodes after revoke: status=offline lifecycle=revoked revoked_at=… has_agent_api=false
PASS revoked at t+0: panel closed the live tunnel and the control session (243ms)
PASS panel log: … msg="agent tunnel rejected" … err="node identity: credential revoked"
PASS agent log: … msg="tunnel down" err="tunnel dial: websocket: bad handshake (http 401)" …
PASS agent log: … msg="link down" err="welcome: websocket: close 4401: invalid node credential" …
PASS no new tunnel/control session and no new 'link up' after revoke (counts unchanged)
PASS direct GET /agent/tunnel with the revoked nct_ -> 401 unauthenticated
PASS read after revoke -> 404 node_not_found (terminal row: the BFF is not called, so no fallback)
PASS the revoked node has no loopback fallback: panel loopback closed, no local agent token
PASS same-id re-enrollment refused: no new attach, no new credential verification, lifecycle stays revoked
PASS node p8r-c online/active on a fresh nct_ … api_transport=tunnel
PASS GET /api/nodes/p8r-c/v1/files (list + content) answered 200; the service path recovered
PASS old node stays revoked: read 404 node_not_found, old nct_ dial still 401
PASS no nct_/enr_ plaintext in any container log, no Bearer header in the panel log
PASS no credential in the panel or new-node process command line; the tunnel URL carries no query
```

The panel container is image-built from this checkout, its built-in agent is
stopped and its `etc/agent/api.token` removed, so both the pre-revoke read and
its failure after revoke are provably tunneled. Revocation is terminal for the
`node_id`: a fresh `enr_` is consumed and the Hello is refused, while a new
`node_id` recovers the service path and the old `nct_` stays dead.

Status-code note: a revoked row answers `404 node_not_found` on the read path by
design (docs/design/agent-api.md §14.6); the script records the actual code
instead of assuming a 503.

### 4.14 `docker-image` — 51 checks

```text
PASS docker 29.10.1, socket /var/run/docker.sock, base saopanel:dev-review ID 341216f0161c…
PASS starting state: 3 image(s), 0 container(s), 0 volume(s)
PASS source guard holds: upload chunks hand r.Body to the BFF; build/load take a path only;
     the agent inboxFile is the sole entry
PASS the panel has no etc/agent/api.token: the BFF must use the tunnel (loopback would 401)
PASS agent pid … is a host process (same PID ns), uid 0, not a container
PASS panel process holds no docker.sock fd; Engine calls are the agent's
PASS panel root … has no state/images and no archive before the first upload
PASS small context complete 200 path=…/agent/state/images/inbox/…-context.tar.gz
PASS the archive exists only at …/agent/state/images/inbox/… (panel root still has none)
PASS POST /api/docker/images/build?tag=p8i-e2e-…:build -> 202
PASS docker cp p8i-e2e-…:build:/hello.txt matches the uploaded context byte for byte
PASS docker save p8i-e2e-…:build -> image.tar (13824 bytes, sha256=…)
PASS removed p8i-e2e-…:build; the tag is absent before /images/load
PASS POST /api/docker/images/load -> 200 loaded=p8i-e2e-…:build bytes=13824
PASS reloaded image ID … matches the built ID; the agent consumed the inbox tar
PASS build path /etc/passwd -> 422 docker_request_invalid
PASS load path …/agent/etc/agent/agent.yaml -> 422 docker_request_invalid
PASS generated 65 MiB build context (sha256=…, 9 chunks of 8 MiB)
PASS a half-received staging file cannot be built: 422 docker_request_invalid
PASS cancel 200: cancelled=true bytes_removed=8388608; a later chunk is 404 upload_not_found
PASS large context complete 200 path=…-context-large.tar.gz sha256=…
PASS large build done image_id=sha256:… size=136340869 bytes (> 64 MiB)
PASS the agent consumed the inbox archives; the inbox is empty again
PASS base image saopanel:dev-review unchanged (ID 341216f0161c…)
PASS cleanup restored the Docker sets: 3 pre-existing image(s), containers/volumes/networks unchanged
PASS no p8i-e2e-… tag remains; the base image and all pre-existing images survived
PASS Docker build cache pruned (set PRUNE_BUILD_CACHE=0 to keep it)
```

The slice runs a real host agent against the host Docker socket, so it proves the
Engine path rather than a mock: the panel holds no socket, every archive crosses
the tunnel into the agent's inbox, `build`/`load` accept a path only, the inbox
guard refuses outside paths/hidden staging files, and the >64 MiB context goes
through 9 chunks with a cancelled chunk leaving no staging bytes.

### 4.15 `cleanup` and `git-guard`

```text
INFO  docker system df after cleanup: Images=3 Containers=0 Local Volumes=0 Build Cache=5
INFO  containers=0 volumes=0 networks=3 images=3
PASS  Docker lists match the pre-run baseline; temp trees removed
PASS  HEAD 9d4a759ac102fda92786378b3b43e53930e3ff33 unchanged and the index is untouched
```

## 5. Feature coverage map

| P8 feature | Step(s) | Concrete evidence |
|---|---|---|
| Agent tunnel | `tunnel` | `nct_`-only `/agent/tunnel`; panel-only read with no local `api.token`; 5/6 MiB streamed; SSE |
| mTLS data plane | `mtls` | TLS-only listener; client-cert required; rogue CA/no-cert/server-CA negatives; no fallback |
| Shared DB writer lease | `shared-db` | one DB inode, two `panel.id`s; 423 on the other panel; release/expiry/force; 6+6 parallel writes |
| Host Relay-Panel | `two-panel` | `Host: relay-b.test` returns B's SPA and B's own `/api`; unknown Host is A; no `/relay/{id}` |
| `entry_mode` | `two-panel`, `shared-db`, `overview-live`, `web-ui-p8` | relay accepted via `PUT /api/nodes/<id>/entry-mode`; the live overview flips direct↔relay; 5 UI tests |
| `api_transport` admin setter | `rollout`, `mtls`, `go-test` | admin gate, enum, confirm echo, `restart_required` static checks; UI card; mTLS slice writes the row |
| Control-anchor restart | `two-panel`, `web-ui-p8` | 423 without force; force moves holder; `control_panel_id` persists across restart; 4 UI tests |
| Force lease | `shared-db`, `two-panel` | epoch bump with audit row; forced holder writes; other panel gets 423 |
| Chunked upload | `upload`, `tunnel` | 70 MiB in 9 chunks over the tunnel; idempotent init/chunk; limits; Range/SSE; bounded RSS |
| Docker image archive | `docker-image` | tunnel-only archive upload; inbox-only storage; build; save/load with matching ID; 65 MiB context; cancel |
| `nct_` revocation | `revoke` | 204 + terminal row; tunnel/control closed; 401/4401 on redial; no fallback; same-id refused; new node recovers |
| Direct overview | `overview-live`, `shared-db`, `rollout`, `web-ui-p8`, `go-test` | live 200 returns B's verdict with A's cookie; boundary headers; 409/503/502/504; read-only 405; 4 UI tests |
| WSS/TLS transport (`panel_tls`) | `wss` | external cert + SANs verified; TLS-only listener; plaintext 400; node dials `wss://` with `SSL_CERT_FILE`; two WSS sockets, zero plaintext; rogue CA/no-CA refused; no fallback |
| Certificate reload / SIGHUP | `cert-reload`, `cert-reload-e2e`, `go-test` | static gate: atomic `tlsreload` (mtime+size, forced re-read), agent/panel reload paths, SIGHUP wiring, `systemctl reload`; live: CA-A→CA-B server/client rotation, old client refused, mtime reload, bad agent keeps previous identity, bad panel fails closed 503, repair, PIDs/starttimes unchanged |
| Rollout inputs | `rollout` | 172 static checks: runbook sections, real config keys, defaults, credential rules, admin surface |

## 6. Clean state, cleanup and `docker system df`

- Each Docker step owns fixed names (`p8e-*`, `p8m-*`, `p8w-*`, `p8t-*`,
  `p8u-*`, `p8r-*`, plus the image slice's `p8i-e2e-*` repositories). The runner
  removes those containers, networks, volumes, the `saopanel:p8r-revoke` tag,
  any `p8i-e2e-*` tag and any container created from such an image **before**
  each step, so a leaked previous run cannot colour the result. The WSS slice
  creates no volume and no image (bind mounts only), so its names are containers
  and the `p8w-net` bridge. This also means the run assumes it owns those names,
  the shared Docker daemon and the fixed loopback ports (18106–18108, 18111,
  18117/17443 for the image slice, 17443, 18091/18092, 18095/18096/18198 for the
  overview slice, 18191/18192, 18206/18443 for WSS, and 18130/17443 upward for
  the cert E2E, which picks the first free port in each range) for its duration.
  A parallel acceptance session must override the scripts' name/port env knobs
  or wait; a concurrent session that creates or removes a container between the
  before/after snapshots would be reported as residue.
- After the last step, `cleanup` removes the same names, removes
  `build/p8-shared-db-lease.*`, `build/p8t-two-panel.*`,
  `build/p8-direct-overview.*`, `build/p8w-wss.*`, `build/p8r-cert-reload.*`,
  `/tmp/p8e-tunnel.*`, `/tmp/p8u-upload.*`, `/tmp/p8m-mtls.*`,
  `/tmp/p8r-revoke.*` and `/tmp/p8i-docker-image.*`, then compares
  `docker ps -a`, volumes, networks and image tags with the pre-run snapshot.
  All four match. The cert E2E normally removes its own `build/p8r-cert-reload.*`
  tree in its EXIT trap; the runner's glob covers a hard-killed run.
- `docker system df` is recorded before and after; the final run is identical:

```text
TYPE            TOTAL     ACTIVE    SIZE      RECLAIMABLE
Images          3         0         184.9MB   178.2MB (96%)
Containers      0         0         0B        0B
Local Volumes   0         0         0B        0B
Build Cache     5         0         59.89MB   0B
```

- An EXIT trap repeats the removal when a step aborts the run. `KEEP=1` keeps
  the resources and temp trees for debugging; `SKIP_CLEANUP=1` suppresses both
  the cleanup step and the trap without keeping resources.
- The Docker build cache is shared daemon state, not a resource this run owns;
  each E2E script prunes it in its own cleanup (`docker builder prune -f`). The
  final `Build Cache=5` equals the pre-run baseline even though the image slice
  built a >64 MiB image.

## 7. Skips, and how partial runs are reported

- **No environment skip happened in this run.** Docker, Go, Node, pnpm, sqlite3,
  dd, ss and the private web tooling were all present, and the runner was uid 0,
  so every step executed.
- A step can be skipped only by an explicit `SKIP_<STEP>=1`, `KEEP=1`
  (cleanup), a missing required tool, missing uid 0 (image slice), or `ONLY=`
  selection. A step whose log contains only SKIP lines is reported as SKIP, not
  PASS. Every skip is a `SKIP` row in the matrix with the reason; the summary
  then prints `PASS (PARTIAL: N of 21 steps skipped)` instead of `PASS`.
  `ONLY=cert-reload` was verified to report 18 SKIP rows with "not selected by
  ONLY" (21 steps minus the selected step, `cleanup` and `git-guard`); a full
  `ONLY=cert-reload-e2e` run would likewise report 18 SKIP rows, and
  `ONLY=cert-reload-e2e SKIP_CERT_RELOAD_E2E=1` was verified to report the
  `SKIP_CERT_RELOAD_E2E=1` reason.
  `ONLY=wss SKIP_WSS=1` and `ONLY=wss SKIP_DOCKER=1` were verified to report
  `SKIP_WSS=1`; `ONLY=revoke SKIP_REVOKE=1` was verified to report the
  `SKIP_REVOKE=1` reason.
- `SKIP_WEB=1` and `SKIP_DOCKER=1` are shorthands for the five web and seven
  Docker/Engine E2E steps (the latter includes `SKIP_WSS`). `SKIP_CERT_RELOAD=1`
  drops only the static reload gate; `SKIP_CERT_RELOAD_E2E=1` drops only the
  live rotation step. `STRICT=1` turns any skip into a failure for CI use.
- `ONLY=tunnel,mtls` is a debug subset; `cleanup` and `git-guard` always run so
  a debug run still cleans up and still proves the index/HEAD guard.
- SKIP lines printed **inside** a passing script are collected and listed
  separately (`§4.9`); they are never converted to PASS and they are never
  dropped from the summary.

## 8. Remaining gaps

These are coverage gaps, not failures of this run. The P8 feature slices each
carry their own detailed "not this slice" section; the list below is the union
that still matters for deployment.

1. **WSS/TLS is proven on one daemon, not a WAN.** The new `wss` slice covers
   the server-auth TLS listener (`panel_tls` with an external certificate),
   SAN/chain verification, plaintext refusal, outbound `wss://` control and
   tunnel links, rogue-CA/no-CA negatives and reconnect on the persisted `nct_`.
   The two "hosts" are two containers on one Docker daemon: NAT, firewall, real
   DNS, a public CA/ACME issuance, a browser UI over HTTPS and large-body or
   concurrent transfer over WSS are not exercised. The plain HTTP listener stays
   up as the documented rescue path, so a real deployment must firewall it.
   `panel_tls` loads its pair at startup; replacing it still needs a restart
   (the reload path below covers the mTLS data plane only).
2. **Real relay DNS/TLS and B's canonical origin.** `relay-b.test` is a Host
   header on plain HTTP; the certificate and DNS record are deployment inputs.
   B is not configured with the relay Host as its public origin; the run only
   proves that B's root-relative assets and host-only cookies survive the proxy.
   Master IP allowlist/entrance/CSRF do not apply to relayed requests, so B
   must protect itself (documented in `P8-4b2b`).
3. **Shared DB is one administration domain.** Users/roles/sessions are global,
   so A's session is valid on B; there is no tenant or per-panel ownership
   boundary, and `panel_locks` is advisory TTL without a fencing token. WAL
   requires one host and local block storage (no NFS/SMB). A force takeover
   does not update the forcing panel's BFF `LeaseKeeper`; new-root state files
   (`node.token`, panel key) are still initialized without a cross-process lock.
   The direct overview inherits this model: it works precisely because the two
   panels share users/sessions, so it is not a multi-tenant read.
4. **No live cross-panel lease conflict.** With two independent SQLite
   databases the conflict is seeded through the production repository call
   rather than produced by two live panels; the shared-DB slice is the live
   two-panel lease proof. A is not an enrollment of B and holds no B credential,
   tunnel or agent session by design.
5. **mTLS certificates are fixtures; rotation is proven same-host, not WAN.**
   `api_transport` has a real admin setter (`PUT /api/nodes/{id}/api-transport`,
   statically checked and covered by the UI card), and cert/key/CA rotation now
   takes effect on the next handshake or call, with `systemctl reload` (SIGHUP)
   as the forced path. The evidence is the Go rotation suites, the static wiring
   gate and the `cert-reload-e2e` host-process rotation: CA-A→CA-B server cert,
   client CA and panel client identity, old client rejected, bad agent keeps the
   previous identity, bad panel fails closed, repair, no restart. It is still
   **one host and one PID namespace**, not a remote node over a network; one
   panel client identity is shared by every mTLS node, there is no issuance,
   per-node client certificate, CRL/OCSP, or systemd-level reload exercise.
   Established TLS connections keep the old session until closed (the E2E sends
   SIGHUP to drop idle connections before asserting the old identity fails).
   Panel TLS (`panel_tls`) has no hot reload. Certificate lifecycle remains
   deployment work.
6. **mTLS data-plane breadth.** The mTLS slice covers list/content reads and one
   approved write. SSE, multi-MiB upload/download and concurrent streams are
   covered only over the tunnel (and the mTLS `Stream` contract in unit tests),
   not end to end over TLS.
7. **Upload resumability and browser walkthrough.** An agent restart discards
   an in-flight session (asserted); there is no cross-process resume, no
   offset negotiation and no SPA-driven upload in this run. The 8-session quota,
   16 GiB staging quota, 24 h TTL and sweeper were not stressed. The image slice
   adds build/load archives but not browser-driven image import, build
   cancellation (only upload-chunk cancel) or cross-process resume.
8. **Direct overview over a real network.** The live E2E is loopback HTTP with a
   shared auth key; a cross-host DNS/TLS `public_url`, certificate validation of
   B, a browser render and a non-shared trust model remain unexercised. The
   route's answer is deliberately B's verdict, so deployment must accept that
   the master may show `offline` for a node B reports `online` (or the reverse,
   per §4.10).
9. **Revocation breadth.** Revocation is proven for a single tunneled node with
   its own control link: the panel closes the live tunnel/control session, the
   next dial gets 401/4401, and the row is terminal. Not covered: an in-flight
   request at the moment of revocation (the script waits for the next dial), a
   node that is mid-upload, revocation while the panel is down, and revocation
   under a shared panel DB with the other panel holding a lease for that node.
10. **Overview failure injection is local.** The 409/503/502/504 negatives use a
    local recorder and a second panel on loopback; DNS failure, a slow TLS
    handshake and a hostile resolved address are unit-level (the dial guard) or
    not simulated end to end.
11. **Test-environment umask.** `go test ./...` passes under the documented
    `umask 022`; under this session's inherited `umask 077` two mode assertions
    (`internal/backup` `0640`, and `internal/paneltls` per the two-panel
    evidence) fail. The orchestrator fixes the umask for that step only; no
    test or product code was touched. This is an environment fact, not a P8
    defect.
12. **`web/dist` is uncommitted in the working tree.** The fresh build matches
    it byte for byte, but the tracked `web/dist` in HEAD is stale relative to
    the P8 UI. A release must commit the rebuilt `web/dist` (and the untracked
    P8 scripts) or the shipped binary will embed the old SPA.
13. **Formal image absent; dev image is not production.** Every Docker E2E
    builds a temporary image from `saopanel:dev-review`, which runs both
    processes as root. The product image's account split (`setpriv`/`saopanel`
    user, `0640` token ownership) is outside this acceptance.

## 9. Reproduce

```bash
cd /root/work/saopanel-git

# full matrix, clean up by default, logs under build/p8-acceptance-<stamp>/
bash scripts/accept-p8.sh

# keep containers/volumes/images and temp trees for inspection
KEEP=1 bash scripts/accept-p8.sh

# debug one slice; cleanup and the git guard still run
ONLY=tunnel bash scripts/accept-p8.sh
ONLY=mtls bash scripts/accept-p8.sh
ONLY=wss bash scripts/accept-p8.sh
ONLY=cert-reload bash scripts/accept-p8.sh
ONLY=cert-reload-e2e bash scripts/accept-p8.sh
ONLY=overview-live bash scripts/accept-p8.sh
ONLY=revoke bash scripts/accept-p8.sh
ONLY=docker-image bash scripts/accept-p8.sh

# skip a slow/flaky slice explicitly; the matrix shows SKIP, never PASS
SKIP_UPLOAD=1 bash scripts/accept-p8.sh
SKIP_WSS=1 bash scripts/accept-p8.sh           # WSS/TLS E2E only
SKIP_CERT_RELOAD=1 bash scripts/accept-p8.sh   # static cert definitions only
SKIP_CERT_RELOAD_E2E=1 bash scripts/accept-p8.sh  # live rotation only
SKIP_DOCKER=1 bash scripts/accept-p8.sh        # the seven Docker/Engine E2E steps
STRICT=1 bash scripts/accept-p8.sh             # any skip fails the run

# per-step wall clock (default 2400 s)
STEP_TIMEOUT=3600 bash scripts/accept-p8.sh
```

Artifacts: `build/p8-acceptance-final-r6/matrix.tsv` (tab-separated, one row per
step), `run.log`, `logs/*.log` (each script's full output), `docker-df.before`,
`docker-df.after`, `docker-*.{before,after,diff}`, and `web-dist/` for the build
comparison. The directory is gitignored; delete it freely.

## 10. Files

| Path | Change |
|---|---|
| `scripts/accept-p8.sh` | orchestrator: 21 steps; adds the `cert-reload-e2e` step (runs `scripts/accept-p8-cert-reload.sh`), the `build/p8r-cert-reload.*` cleanup glob, `SKIP_CERT_RELOAD_E2E`, the eleven-script preflight (including the cert E2E) and keeps the inline `cert-reload` static gate plus the existing `wss`/Docker steps; no product code |
| `scripts/accept-p8-cert-reload.sh` | host-process panel+agent mTLS rotation E2E (44 PASS, no Docker); already present, now in the matrix |
| `docs/evidence/P8-6-cert-reload-e2e.md` | the cert E2E's own record |
| `scripts/accept-p8-mtls.sh` | harness race fix: wait (bounded, 30 s) for `home_node_id` instead of reading it once while the built-in agent's Hello can still be in flight; no product code |
| `scripts/accept-p8-wss.sh` | WSS/TLS cross-host E2E (35 PASS), new and uncommitted in the working tree |
| `docs/evidence/P8-6-wss-e2e.md` | the WSS slice's own record, new and uncommitted |
| `scripts/accept-p8-rollout.sh` | unchanged 172-check static gate (runbook, config keys, defaults, relay retirement, credential rules, admin surface) |
| `scripts/accept-p8-shared-db-lease.sh` | shared-DB lease plus the live direct-overview read (36 PASS) |
| `docs/evidence/P8-acceptance.md` | this record |
| `internal/core/tlsreload/tlsreload.go`, `internal/agentcore/api_tls_reload.go`, `internal/bff/mtls.go`, `cmd/agent/tls_reload.go`, `cmd/saopanel/mtls_reload.go` + three `*_reload_test.go` | cert reload/SIGHUP implementation and tests under evaluation; uncommitted, not modified by this acceptance work |

No production Go/Vue file was modified by this work, and no `git add` or
`git commit` was run (`git-guard` PASS, index untouched). The only files the
orchestrator writes are under `build/` and the fixed Docker names above.

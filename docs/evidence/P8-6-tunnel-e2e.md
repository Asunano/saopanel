# P8-6 first E2E slice: panel + enrolled node over `/agent/tunnel`

Status: passed. This is the first runnable P8-6 slice, not the whole P8-6
matrix (see §7). This run also fixes the two routing hazards the previous slice
reported:

1. a tunnel call no longer reads the panel's local `etc/agent/api.token`, so a
   panel-only host can use a tunnel;
2. a node that has established a tunnel (or whose `api_transport` is
   `tunnel`/`mtls`) never falls back to loopback when its tunnel is down.

Relay-Panel, the control-anchor switch, `entry_mode` changes and mTLS are not
implemented by this slice.

```text
acceptance:  scripts/accept-p8-tunnel.sh
checkout:    worktree at 9d4a759 (+ uncommitted P8 work, not committed)
base image:  saopanel:dev-review (ID 8c4411209aca, never modified)
test image:  saopanel:p8e-tunnel (built from the current checkout, removed on exit)
docker:      29.10.1, x86_64
```

## 1. Shape

```text
host 127.0.0.1:18106
  |
  v
[ p8e-panel ]  network p8e-net  (panel :8080 published on loopback only)
  |  panel + the image's built-in agent at boot, then the built-in agent is
  |  stopped and its etc/agent/api.token is removed
  |  /agent          <- outbound control link (nct_)
  |  /agent/tunnel   <- outbound data plane  (nct_)
  |
[ p8e-agent-b ]  second node, no published port, own data tree /opt/agent2
```

The node enrols out of band (`POST /api/nodes/enroll` → `enr_`), the panel
issues `nct_` in Welcome, the agent persists it and both WebSockets reconnect
with it. The panel's built-in agent is stopped after boot and its local
`etc/agent/api.token` is removed before the second node is enrolled, so every
remote tunnel read in this run is panel-only. The panel container then has:

- no listener on `127.0.0.1:7443` (the negative control for "the read did not
  go over loopback"), and
- no local agent token (the negative control for "a tunnel call needs no
  panel-local credential").

The node's only loopback API is inside its own network namespace, and its
persisted address is its own `127.0.0.1:7443`. On the first successful
`/agent/tunnel` connection the panel marks that node `api_transport=tunnel` and
persists it, which is what prevents a later disconnect from resolving that
address inside the panel container.

## 2. Checks and evidence

Run: `bash scripts/accept-p8-tunnel.sh` (exit 0). Every line below is a `PASS`
line from the run.

| # | Check | Evidence |
|---|-------|----------|
| 1 | Temp image built from the current checkout; base image byte-identical | `built saopanel:p8e-tunnel from saopanel:dev-review (base image unchanged, ID 8c4411209aca…)` |
| 2 | Panel healthy with the dev entrypoint | `panel healthy at http://127.0.0.1:18106/healthz` |
| 3 | Panel boots its built-in agent and has a real local `etc/agent/api.token` 0640 before removal | `panel etc/agent/api.token present (mode=640 root:root)` |
| 4 | The panel's **global** node token is refused by `/agent/tunnel` (401, not an nct_) | `agent tunnel rejected … err="bearer is not a node credential"` |
| 5 | Built-in agent stopped; panel-side `127.0.0.1:7443` closed **and** local token removed | `built-in agent stopped; 127.0.0.1:7443 closed and etc/agent/api.token removed` |
| 6 | Admin setup + login | `administrator created via /api/auth/setup`, `login as admin succeeded` |
| 7 | The built-in home node stays loopback | `home loopback node 07b1fdb031ef95ae keeps api_transport=loopback` |
| 8 | Enrollment returns one-shot `enr_`, creates no node row | `POST /api/nodes/enroll -> 201 enrollment_id=ne_ff…`, `GET /api/nodes after enroll: count=1, no row for p8e-b yet` |
| 9 | Second node online/active on credential epoch 1; entry mode default relay | `node p8e-b online/active mode=native entry_mode=relay`, `credential_prefix=nct_P8JXS9HL epoch=1` |
| 10 | Agent persisted the Welcome `nct_` (0600 file, 0700 tree, 47 bytes) | `token file replaced by nct_: prefix=nct_P8JXS9HL length=47 sha256=ec4f667b… mode=600 root:root root=700 root:root` |
| 11 | Agent tunnel dials `/agent/tunnel`, token in the header only, no query | `agent tunnel started url=ws://p8e-panel:8080/agent/tunnel api_addr=…` |
| 12 | First successful tunnel connect marks `api_transport=tunnel` and leaves home loopback | `first tunnel connect marked p8e-b api_transport=tunnel; home 07b1fdb031ef95ae stays loopback` |
| 13 | Node-scoped file read arrives from the second node | `GET /api/nodes/p8e-b/v1/files answered 200 and lists tunnel-marker.txt`; content read returned the marker byte for byte |
| 14 | That read used the tunnel, not loopback | panel debug `agent tunnel response node=p8e-b status=200` + no listener on `127.0.0.1:7443` in the panel container |
| 15 | The same read works with **no** panel-local `etc/agent/api.token` | `the tunnel read succeeded with no panel etc/agent/api.token (panel-only host)` |
| 16 | The literal home-node endpoint `/api/v1/files` is a tunnel read too | `GET /api/v1/files (home=p8e-b) answered 200 through the tunnel` |
| 17 | Approved write through the tunnel (`PUT /v1/files/content`) lands on the node | `sha256=66ba79a8…`, node file holds the exact body; node log `panel approval key loaded` |
| 18 | The write acquired the node's writer lease | `writer lease after the write: holder=p8e-panel epoch=1 expired=false` |
| 19 | 5 MiB upload (over the 4 MiB small-write bound) crosses the tunnel | `POST /v1/files/upload carried 5 MiB over the tunnel (sha256=edaf9e5d…)` |
| 20 | 6 MiB download (over the BFF 4 MiB buffered bound) streams over the tunnel | `GET /v1/files/download streamed 6 MiB … (sha256=6f47b49a…)`, `agent tunnel stream opened node=p8e-b status=200` |
| 21 | SSE log tail streams through the tunnel | `text/event-stream` + `event: lines` + the node's log marker; `GET /v1/logs/tail/stream streamed an SSE lines frame` |
| 22 | Tunnel down = 503 through the tunnel-required path, never a loopback answer | node stopped → `the same read answers 503 agent_api_unavailable`; panel log `agent tunnel required but not live; refusing loopback node=p8e-b (tunnel-required refusal, no loopback attempt)` |
| 23 | Node restart: control link + tunnel reconnect on the persisted nct_ | `agent connected`, `agent tunnel connected`, `agent credential verified` counts each +1; token hash unchanged; marker readable again |
| 24 | Panel restart: both links reconnect, no re-enrollment, `api_transport` persists, token removed again | same three counts +1; `api_transport=tunnel persisted across the panel restart; home … stays loopback`; `the post-restart tunnel read also ran with no panel etc/agent/api.token` |
| 25 | No credential in logs / argv / URLs | no `nct_`/`enr_` shaped string in either container log; no plaintext of the actual token; no `Authorization: Bearer` line; token absent from `/proc/1/cmdline` |

Notes on the observation lines:

- `mode=native` is the node's fixed mode; `entry_mode=relay` is the P8-4 user
  entry default.
- The SSE client intentionally times out after 5 s (`curl: (28)`); the
  assertion is on the flushed frame, not on the stream ending.
- `sha256=ec4f667b…` is the digest of the persisted `nct_` file. The plaintext
  never appears in the evidence; the registry only projects the 12-char prefix.
- `07b1fdb031ef95ae` is the built-in node's id in this run; it is generated per
  fresh panel volume and changes per run.
- The panel-only checks remove `etc/agent/api.token` after the built-in agent is
  stopped. The tunnel transport sends no `Authorization`; the agent's tunnel
  proxy injects its own local-admin token. The loopback transport still reads
  the token file and still fails 503 without it (unit-tested).

## 3. Credential hygiene

- The `enr_` plaintext moved from the enroll response to the node volume
  through a 0600 host temp file and a tar stream on stdin; never argv.
- The agent replaced `enr_` with `nct_` atomically (0600 in a 0700 tree).
- The panel's built-in global token was refused by `/agent/tunnel` with 401
  before the upgrade; it opened only `/agent` for the built-in node.
- Both tunnel URLs (`ws://…/agent/tunnel`) carry no token and no query; the
  credential is in the `Authorization` header.
- The panel's local `etc/agent/api.token` was deleted before the first tunnel
  read and again after the panel restart. The tunnel request carries no
  `Authorization` at all; the agent's proxy overwrites it with the node's own
  local-admin token. This is what makes the panel-only shape work.
- Logs scanned in both directions: credential-shaped regex, the actual token
  via `grep -f` on a temp file, the agent's `/proc/1/cmdline`, and any
  `Authorization: Bearer` line.

## 4. Cleanup

`scripts/accept-p8-tunnel.sh` cleans up by default (containers, network, both
volumes, the temporary image, its temp dir). `KEEP=1` keeps them for a rerun.
After the final run:

```text
$ docker ps -a --format '{{.Names}} {{.Status}}'
(no containers)

$ docker volume ls
DRIVER    VOLUME NAME
(no volumes)

$ docker network ls | grep p8e
(no p8e networks)

$ docker images
saopanel:dev-review   8c4411209aca
alpine:3.20           d9e853e87e55
busybox:1.36          73aaf090f3d8

$ docker system df
TYPE            TOTAL     ACTIVE    SIZE      RECLAIMABLE
Images          3         0         184MB     177.2MB (96%)
Containers      0         0         0B        0B
Local Volumes   0         0         0B        0B
Build Cache     5         0         59.55MB   0B
```

The only growth was Docker's BuildKit cache for the temporary image. It was
pruned after the run: 141.7 MB reclaimed, leaving 59.55 MB that the daemon
reports as in use and non-reclaimable. No container, volume, network or image
from the acceptance remains.

## 4.1 Regression gates

Run with the pinned toolchain in `.toolchain` and `umask 0022`:

```text
go test ./internal/bff ./internal/core/nodehub ./internal/api ./cmd/saopanel -count=1
                              ok saopanel/internal/bff, internal/core/nodehub,
                              internal/api, cmd/saopanel (exit 0)
go test ./... -count=1        exit 0; 77 packages ok
go run ./internal/tools/lintarch
                              lint-arch: 0 violation(s)
bash -n scripts/accept-p8-tunnel.sh
                              syntax ok; the full Docker run above exited 0
```

The new tests cover the two hazards directly:

- `internal/bff/tunnel_fallback_test.go`: a `bff.Client` with a missing token
  file calls through a fake tunnel; loopback still fails 503; a
  tunnel-required node with the tunnel down answers 503 with zero fallback
  calls; a loopback home node still falls back.
- `internal/bff/tunnel_test.go`, `tunnel_wire_test.go`: the tunnel REQUEST
  carries no `Authorization`; the approval header is unchanged.
- `internal/core/nodehub/tunnel_transport_test.go`: the first successful
  tunnel connection marks `api_transport=tunnel` and the value survives a
  registry reload; an explicit `mtls` choice is not downgraded; a node that
  never tunneled (including the home node) stays loopback.

## 5. Reproduce

```bash
export PATH=$PWD/.toolchain/go/bin:$PATH
export GOROOT=$PWD/.toolchain/go GOPATH=$PWD/.toolchain/gopath
export GOCACHE=$PWD/.toolchain/gocache GOMODCACHE=$GOPATH/pkg/mod
export GOPROXY=https://goproxy.cn,direct
bash scripts/accept-p8-tunnel.sh          # clean up on exit
KEEP=1 bash scripts/accept-p8-tunnel.sh   # keep for inspection
```

Ports/names can be overridden: `HOST_PORT`, `BASE_URL`, `PANEL`, `NODE_CT`,
`NET`, `PANEL_VOL`, `NODE_VOL`, `NODE_ID`, `PANEL_ID`, `IMAGE`, `BASE_IMAGE`,
`ADMIN_USER`, `ADMIN_PASS`.

## 6. Code changes

- `internal/bff/tunnel.go`
  - `TunnelHub` gained `TunnelRequired(nodeID string) bool`.
  - `TunnelTransport` refuses a node that requires the tunnel when no live
    tunnel exists (`503 agent_api_unavailable`, debug log) instead of calling
    the loopback fallback. The fallback is allowed only for a node that is
    still `api_transport=loopback` and has never established a tunnel.
  - The tunnel REQUEST no longer reads `credentialFor` and no longer carries
    `Authorization`. The approval header is minted exactly as before. The
    loopback transport is untouched.
- `cmd/saopanel/bff_wire.go`: the adapter exposes `TunnelRequired`.
- `internal/core/nodehub/tunnel.go`: `TunnelHub` tracks nodes that have ever
  established a tunnel and calls `noteTunnel` on the first successful upgrade,
  before the socket is served.
- `internal/core/nodehub/tunnel_transport.go`: the routing decision:
  `TunnelRequired` (in-memory mark or durable `tunnel`/`mtls`) and the
  best-effort durable `api_transport=tunnel` write. An explicit `mtls` choice
  is not overwritten.
- `internal/core/nodehub/registry_transport.go`: `SetAPITransport` repository
  method with validation and `ErrNodeNotFound`.
- `scripts/accept-p8-tunnel.sh`: removes the panel's local
  `etc/agent/api.token` after stopping the built-in agent (and again after the
  panel restart), asserts the file is absent, asserts the first tunnel connect
  marks `api_transport=tunnel` while the home node stays `loopback`, and
  asserts the tunnel-required refusal log on the 503 path.
- Tests: `internal/bff/tunnel_fallback_test.go`,
  `internal/core/nodehub/tunnel_transport_test.go`, plus updates to
  `internal/bff/tunnel_test.go`, `tunnel_wire_test.go`,
  `tunnel_wire_fixture_test.go`.

No Relay-Panel, control-anchor switch, `entry_mode` change or mTLS was added.

## 7. Remaining P8-6 coverage (not this slice)

- **WSS/TLS across real hosts.** This run is one Docker host on a private
  bridge with `ws://`; the token is still header-only, but transport encryption
  and certificate handling are untested. The plan requires WSS for cross-host.
- **Relay-Panel** (master proxies the secondary panel's `/api` + SPA) and
  **entry_mode switching** relay → direct → relay with control-anchor/lease
  handoff (P8-4b2b) are not exercised. This slice only asserts the default
  `entry_mode=relay`.
- **Second read-only panel / per-panel identity and the cross-panel writer-lease
  conflict (423).** Only one panel mints approvals and holds the lease here.
- **nct_ revocation → immediate 401/403** on `/agent`, `/agent/tunnel` and
  calls in flight.
- **Direct entry:** a user reaching the node's secondary panel while the master
  is down.
- **mTLS as a data plane.** `api_transport=mtls` is treated as tunnel-required
  (no loopback fallback), but the mTLS dialer, certificate rotation and
  revocation are P8-5 and are not implemented here.
- **Browser UI walkthrough** of relayed node pages over the tunnel (the API
  surface is covered; the SPA is not).
- **Load/soak:** concurrency limits (16 streams), 30 s panel ping, 2 min stream
  idle and 4 h total caps are unit-tested, not acceptance-tested here.
- **Uploads above 64 MiB** are refused by the agent's synchronous upload bound
  (P2b-4), not by the tunnel: a 5 MiB upload already crosses the tunnel's
  multi-frame request path, and a stream is capped at 8 GiB. The planned
  two-phase streaming upload is the missing piece for larger bodies.

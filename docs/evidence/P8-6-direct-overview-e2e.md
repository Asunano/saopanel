# P8-6 direct overview live E2E: A's session cookie read through B

Status: **PASS** (2026-12-07 UTC). `GET /api/nodes/{id}/overview` was exercised
against two real panel processes that share one panel DB and auth key. Panel B
owns the agent and reports its node **online**; panel A's own roster reports the
same durable row **offline** because it has no control link. A's overview
answered with B's **online** status and `counts.online=1`, so the value came
from B, not from A's roster. The outbound request carried `sp_session` as its
only credential (plus `Accept`, `User-Agent` and Go's automatic
`Accept-Encoding`); no Authorization, CSRF, approval, Origin/Referer or
forwarding header crossed. The route is GET-only
and never proxies a write. The shared-DB auth boundary fails closed (503) when
B does not share users/sessions.

```text
acceptance:  scripts/accept-p8-direct-overview.sh  ->  exit 0
checkout:    9d4a759 (+ uncommitted P8 work; this slice adds only the script
             and this evidence file)
date:        2026-12-07 UTC
host:        Linux 6.1.0-50-cloud-amd64 x86_64, Go 1.23.12, sqlite3 3.40.1
run:         bash scripts/accept-p8-direct-overview.sh  ->  exit 0
             (26 PASS lines, 0 FAIL, 0 SKIP)
final node:  cba5ab536e221473 (generated per fresh DB; a rerun prints a
             different id)
mode:        two host panel processes, one shared data root/DB, B's own agent;
             no container, image, network or volume was created
```

## 1. Shape

```text
build/p8-direct-overview.<pid>/run/            one root, one panel DB
  state/saopanel.db                            shared by A and B
  state/secrets/auth.key                       one auth key -> one session table
  state/node.token                             panel-wide legacy agent token
  |
  +-- saopanel  SAOPANEL_PANEL_ID=panel-a  127.0.0.1:18095
  +-- saopanel  SAOPANEL_PANEL_ID=panel-b  127.0.0.1:18096
  +-- saopanel-agent  data root agent-b/   -> ws://127.0.0.1:18096/agent
  +-- recorder       127.0.0.1:18198       temp-only request/HTTP stub
  +-- saopanel        panel-b2, own root  127.0.0.1:18197 (separate DB)
```

Panel B is started first, on the shared root. B's own agent uses a **separate
agent data root** (so its `agent.id` is distinct) but connects to B and
presents B's shared `node.token`; B persists the node row into the shared DB.
Panel A then starts on the same root with a distinct `panel.id`. A's registry
loads the durable row at startup, so A can target it without an enrollment and
without holding B's agent credential.

The recorder is a generated, temp-only Go helper (never part of the product).
It records the exact request headers and can answer:
`/record/` (JSON for the selected node), `/redirect/` (302),
`/slow/` (sleep 6 s), `/html/` and `/error/`.

Host mode is deliberate: the Docker equivalent is one named volume mounted into
both panel containers, which is the same local filesystem and the same SQLite
guarantees. Host mode also creates no Docker resource at all.

## 2. Why B's answer is distinguishable from A's

Both panels share the node row, but **online/offline is a per-process verdict**:
`nodehub.Hub.List` overlays the durable row with the in-memory control session
(`internal/core/nodehub/roster.go`). B's agent is connected to B only, so:

| View | node status | counts |
|------|-------------|--------|
| B's own `GET /api/nodes` | `online` | nodes=1, online=1, offline=0 |
| A's own `GET /api/nodes` | `offline` | nodes=1, online=0, offline=1 |
| A's `GET /api/nodes/{id}/overview` | `online` | nodes=1, online=1, offline=0 |

This is the live proof that the overview read B's view: if the handler had
reused A's roster, it would have answered `offline/0`. The shared cookie is
also live: A's session authenticates on B directly (`/api/auth/session` 200,
`authenticated=true`, `user.username=admin`), and B's access log grows by
exactly one `GET /api/nodes` per overview call.

## 3. Checks and evidence

Every row is a `PASS` line (or an `INFO` line where stated) from the clean run
of `scripts/accept-p8-direct-overview.sh`. Node ids are random per fresh DB, so
a rerun prints a different id; the status/counts and HTTP codes are stable.

| # | Check | Evidence |
|---|-------|----------|
| 1 | Current checkout built into a private temp tree; no image, no git add/commit | `built saopanel and saopanel-agent from the current checkout into a private temp tree` |
| 2 | Temp-only recorder built with the checkout toolchain | `built the local request recorder (temp-only helper) with the checkout toolchain` |
| 3 | Panel B started on the shared root with its own `panel.id`/port | `panel B up on 127.0.0.1:18096 with SAOPANEL_PANEL_ID=panel-b and the shared …/run/state/saopanel.db` |
| 4 | B owns the agent and the durable node row | `B's own agent (separate data root) registered node cba5ab536e221473 in the shared DB; row lifecycle=active` |
| 5 | Both panels hold the same DB inode open; distinct identities | `both panels hold the shared DB …/state/saopanel.db open (inode 65025:3544642); identities panel-a/panel-b on ports 18095/18096` |
| 6 | A's session cookie is accepted by B (one auth key + sessions table) | `A's session cookie authenticates on B: one shared auth.key and sessions table` |
| 7 | Anonymous access is refused before any outbound call | `anonymous overview -> 401 before any outbound call (the route requires an admin session)` |
| 8 | B's own view: node online, count=1, online=1 | `B reports its own node cba5ab536e221473 online (count=1, online=1, home=cba5ab536e221473)` |
| 9 | A's own view: the same row offline, count=1, online=0 | `A's own roster reports the durable node cba5ab536e221473 offline (count=1, online=0): the overview must not return this value` |
| 10 | Recorder ready on loopback | `local recorder ready on 127.0.0.1:18198 (GET /ready; every other request is logged with its headers)` |
| 11 | A's node is direct; overview returns B's status/counts | `INFO overview: node=cba5ab536e221473 status=online source=secondary_panel counts={"nodes":1,"online":1,"offline":0}`; `A overview of cba5ab536e221473 -> 200 with B's status online and counts online=1 (A's own roster: offline/0); B's log grew by exactly one GET /api/nodes` |
| 12 | Response is the selected view only, no secrets/extra fields | `overview body is the selected view only: no session/CSRF echo, no public_url/lease/snapshot/credential, no B Set-Cookie` |
| 13 | Outbound request has only the session cookie | `INFO outbound header names: Accept,Accept-Encoding,Cookie,User-Agent`; `outbound request is GET /record/api/nodes with only Cookie sp_session=<A session>, Accept and User-Agent (no Authorization/CSRF/Origin/Referer/forwarded/approval header, no second cookie)` |
| 14 | Overview route is GET-only; no write reaches B or the recorder | `POST/PUT/DELETE to /api/nodes/{id}/overview -> 405; neither B nor the recorder saw a request, and B logged no write-method HTTP call` |
| 15 | Relay (not direct, public_url cleared) is refused before transport | `relay node overview -> 409 overview_requires_direct` |
| 16 | The 409 did not call B | `relay (public_url cleared) is refused before the transport; B saw no request` |
| 17 | Separate DB/auth key: B answers 401, A maps to 503 | `separate-DB overview -> 503 secondary_panel_auth_failed` |
| 18 | A's browser session survives B's 401; B2 logged the 401 | `separate DB/auth key: B2 answers 401 to A's cookie, A maps it to 503 secondary_panel_auth_failed, and A's own session stays authenticated` |
| 19 | Redirect is refused | `redirect overview -> 502 secondary_panel_redirected` |
| 20 | Redirect is not followed (one recorder hit only) | `302 is refused, not followed: 502 secondary_panel_redirected; the recorder saw exactly one request` |
| 21 | Timeout is mapped | `timeout overview -> 504 secondary_panel_timeout` |
| 22 | The 5 s client budget applied to a 6 s answer | `a 6s secondary answer hit the 5s client budget: 504 secondary_panel_timeout after 5s; the recorder saw exactly one request` |
| 23 | Restored direct row still returns B's value; route is repeatable/read-only | `final overview still returns B's online/counts=1 while A's own roster still reports offline; the route is read-only and repeatable` |
| 24 | No Docker resource with this run's prefix; pre-run footprint unchanged | `no Docker resource with prefix 'p8t-direct-overview' exists; the pre-run footprint is unchanged` |
| 25 | `saopanel:formal-latest` untouched | `saopanel:formal-latest unchanged (absent)` |
| 26 | Temp tree/processes removed by default | `temp tree …/build/p8-direct-overview.<pid> removed; no process or file from this run remains` |

`Cache-Control: no-store` is asserted directly on the overview response, and
the body is checked for the session value, the CSRF value, `public_url`,
`writer_lease`, `snapshot`, `credential` and any `Set-Cookie` relay.

## 4. Negative mapping (live vs unit)

| Condition | B's answer | A's answer | Live? |
|-----------|-----------|------------|-------|
| `entry_mode` is relay (Relay-Agent), `public_url` empty | no request | `409 overview_requires_direct` | yes |
| B has its own DB/auth key (session not shared) | `401 unauthenticated` | `503 secondary_panel_auth_failed`; A's session stays valid | yes |
| B redirects | `302` | `502 secondary_panel_redirected`; one request only | yes |
| B is slower than the 5 s budget | no answer | `504 secondary_panel_timeout` after ~5 s | yes |
| B has no `/api/nodes` | `404` | `502 secondary_panel_overview_unavailable` | unit (`TestNodeDirectOverviewUpstreamStatusMapping`) |
| B answers `500` | `500` | `502 secondary_panel_unavailable` | unit |
| B answers `403` | `403` | `503 secondary_panel_auth_failed` | unit |
| B answers non-JSON / oversized / invalid JSON | `200` | `502 secondary_panel_response_invalid` / `…_too_large` | unit (`TestNodeDirectOverviewBoundsAndValidatesResponse`) |
| direct row with an empty URL (only possible by old/edited DB) | no request | `409 overview_public_url_missing` | unit (`seedEntry`); the admin API refuses to persist this state, so the live negative uses the operator-reachable relay/no-URL state |
| POST/PUT/DELETE to the overview path | no request | `405` | yes |

## 5. Security boundary

- **Admin-only route.** `GET /api/nodes/{id}/overview` is mounted with
  `requireAdminSession` (`internal/api/nodes_routes.go:12`). The live run sends
  an anonymous request with no session and gets `401` with no B request; the
  unit test also pins operator `403 admin_required`.
- **One credential, explicitly.** The outbound request is built with
  `Cookie: sp_session=<value>` only (`internal/api/nodes_overview.go:236`).
  A's CSRF cookie, entrance cookie and any other browser cookie never cross.
  The live recorder saw exactly `Accept`, `Accept-Encoding`, `Cookie`,
  `User-Agent`; no `Authorization`, `X-CSRF-Token`, approval, Origin/Referer,
  `X-Forwarded-*`, `X-Real-Ip` or second cookie.
- **No redirect following.** `CheckRedirect` returns `http.ErrUseLastResponse`
  (`internal/api/nodes_overview_transport.go:30`), so the attached cookie
  cannot be moved to a host the operator did not configure. The live 302 was
  recorded once and mapped to `502 secondary_panel_redirected`.
- **SSRF guard at request time.** `public_url` is admin-set and revalidated
  (http/https, no userinfo/query/fragment). Metadata hostnames/IPs and
  link-local/unspecified/multicast addresses are refused before and after DNS;
  loopback and RFC1918 are allowed because the admin chooses the target
  (`internal/api/nodes_overview_transport.go`). The live test uses loopback.
- **Fail closed without shared auth.** B's 401/403 becomes A's
  `503 secondary_panel_auth_failed`; A does not synthesize a credential, fall
  back to another route or log the browser out. The separate-DB run proves
  this with a real second panel.
- **Read-only, no write proxy.** The handler constructs `http.MethodGet` only;
  the router mounts only GET; POST/PUT/DELETE answer 405 with no B/recorder
  request; B's access log contains no write-method HTTP call.
- **Response minimization.** The selected view omits `public_url`, relay host,
  writer lease, snapshots and credentials; B's `Set-Cookie` is not relayed;
  the response is `Cache-Control: no-store` and contains neither the session
  nor the CSRF value.
- **Transport caveat.** The live run uses `http://127.0.0.1`, which is
  appropriate for a loopback/secondary-panel-on-the-same-host test. The session
  cookie is a bearer credential: a production `public_url` should be HTTPS.
  The route accepts both schemes by design and does not enforce TLS.

## 6. Cleanup and footprint

Host mode creates no container, image, network or volume. The script:

- records `saopanel:formal-latest` before the run (absent here) and asserts it
  is unchanged after;
- checks that no Docker resource with the `p8t-direct-overview` prefix exists
  before or after (when a Docker CLI/daemon is usable; otherwise it prints a
  `SKIP` line for that guard);
- stops every panel/agent/recorder by PID, using `/proc/<pid>/cmdline` to avoid
  signalling a reused PID;
- removes the whole `build/p8-direct-overview.<pid>` tree by default
  (`KEEP=1` keeps it for inspection).

Final state of the clean run:

```text
PASS no Docker resource with prefix 'p8t-direct-overview' exists; the pre-run footprint is unchanged
PASS saopanel:formal-latest unchanged (absent)
PASS temp tree /root/work/saopanel-git/build/p8-direct-overview.<pid> removed; no process or file from this run remains
```

`build/` is gitignored. The run makes no `git add` and no commit; the two
deliverables are untracked additions.

## 7. Verification run

```text
bash -n scripts/accept-p8-direct-overview.sh                  -> exit 0
go test ./... -count=1 (umask 022)                            -> exit 0
go test ./internal/api -run 'TestNodeDirectOverview' -count=1 -> PASS (all 7 tests)
go run ./internal/tools/lintarch                              -> lint-arch: 0 violation(s)
```

The full Go suite was run uncached (`-count=1`) under the documented
`umask 022`; `internal/api` took 36.5 s and every overview test passed. The
session's inherited `umask 077` makes two unrelated mode assertions fail (the
environment fact recorded in `P8-acceptance.md` §8 item 9), so the suite was
run in a subshell with the documented umask.

## 8. Reproduction

```bash
cd /root/work/saopanel-git
export PATH=$PWD/.toolchain/go/bin:$PATH
export GOROOT=$PWD/.toolchain/go
export GOPATH=$PWD/.toolchain/gopath
export GOCACHE=$PWD/.toolchain/gocache
export GOMODCACHE=$PWD/.toolchain/gopath/pkg/mod
export GOPROXY=https://goproxy.cn,direct

bash scripts/accept-p8-direct-overview.sh            # clean up on exit
KEEP=1 bash scripts/accept-p8-direct-overview.sh     # keep temp for inspection
```

The script is Linux-only (it reads `/proc/<pid>`). Ports are loopback-private
and overridable (`PORT_A`, `PORT_B`, `SEP_B_PORT`, `REC_PORT`,
`AGENT_B_API_PORT`); it fails if one is already serving. Requirements: bash,
curl, jq, sqlite3 and the checkout's Go toolchain (the recorder is built from
generated Go source in the temp tree, so there is no Python dependency).

## 9. Remaining P8 work

This closes the **live API-level** part of the direct-overview gap recorded in
`P8-acceptance.md` §8 item 8. It does not close the whole item:

1. **No browser render.** The SPA card was not exercised against this live
   pair; the proof is HTTP/API-level. The UI contract tests remain the browser
   contract coverage.
2. **No cross-host/TLS deployment.** Both panels are on loopback and the
   secondary URL is plain HTTP. DNS resolution to a remote host, certificate
   validation and a cross-host network path were not exercised. The SSRF
   dial guard's blocked ranges and redirect refusal are covered live/unit, but
   a production `public_url` should be HTTPS because the forwarded session
   cookie is a bearer credential.
3. **Shared-DB boundary is global.** Users, roles and sessions are one
   administration domain. That is why the overview works at all; a B with its
   own DB/auth key correctly answers 401 and A maps it to 503. There is no
   per-panel tenant boundary in this model.
4. **The direct-with-empty-URL branch is unit-only.** The admin API refuses to
   persist `entry_mode=direct` without a URL, so the live negative uses the
   operator-reachable relay/no-URL state; the `overview_public_url_missing`
   branch is covered by `TestNodeDirectOverviewRequiresDirectAndURL`.
5. **No load/latency stress.** Overview calls were sequential; the timeout
   case deliberately waits ~5 s. Parallel overviews, a slow-but-under-budget
   B and repeated invocations were not profiled.
6. **The registry cache is load-at-start.** A sees B's durable row because A
   starts after B's agent registered it. A row created by B *after* A has
   started is not hot-reloaded into A's cached registry (no refresh loop
   exists), so A would answer `404 node_not_found` for it until A restarts or
   the row is imported through A. This is a shared-DB model constraint, not an
   overview-handler defect; the test models the operational order in which the
   row exists before A serves it.
7. **B's agent uses the shared panel-wide `node.token`.** Its identity and
   online verdict are real, but per-node `nct_` enrollment/rotation is not
   exercised in this shared-root topology. The revocation slice covers the
   `nct_` door separately.
8. **In the P8 matrix as `overview-live`, 26 PASS.** This record was written
   before the r5 matrix. `scripts/accept-p8.sh` now runs this script as the
   `overview-live` step and `docs/evidence/P8-acceptance.md` §3/§4.11 records
   26 PASS lines, 0 FAIL, 0 SKIP. The five-check direct-overview read inside
   the `shared-db` step (§4.10) covers the opposite topology; the fuller
   negative controls remain in this E2E.
9. **Formal image still absent.** This is a host-mode slice; it says nothing
   about the product image, account split or container networking. The
   two-panel/upload/mTLS slices remain the Docker coverage.
10. **`nct_` revocation immediacy** (the other half of P8-acceptance §8 item 8)
    is a separate slice and is not touched here.

# P8-6 revocation E2E: revoke a live `nct_`, then recover on a new node

Status: **passed**, with one documented contract deviation: the panel answers a
revoked node's read with **404 `node_not_found`**, not the requested 503. That
is the implemented terminal-row contract (`internal/api/nodes_inventory.go:81`,
`docs/design/agent-api.md` §14.6), not a bug this slice should change; the
revocation itself is fail-closed and never falls back to loopback. Details and
the reasoning are in §6.

```text
acceptance:  scripts/accept-p8-revoke.sh  -> exit 0, 53 PASS lines
checkout:    worktree at 9d4a759 (+ uncommitted P8 work, not committed)
base image:  saopanel:dev-review (ID 341216f0161cd9fb..., never modified)
test image:  saopanel:p8r-revoke (built from the current checkout, removed on exit)
docker:      29.10.1, x86_64
```

## 1. Shape

```text
host 127.0.0.1:18111
  |
  v
[ p8r-panel ]  network p8r-net  (panel :8080 published on loopback only)
  |  panel + the image's built-in agent at boot; the built-in agent is stopped
  |  and its etc/agent/api.token removed before the remote node enrols
  |  /agent          <- outbound control link (nct_)
  |  /agent/tunnel   <- outbound data plane  (nct_)
  |
[ p8r-agent-b ]  second node, no published port, own tree /opt/agent2
  |
  |  revoke -> both sockets close; same-node-id re-enrol is refused
  v
[ p8r-agent-c ]  fresh node id + fresh nct_, proves the service path recovers
```

From the moment the remote node enrols, the panel container has no local
listener on `127.0.0.1:7443` and no `etc/agent/api.token` (both belong to the
built-in agent, stopped and removed before enrollment). A read that succeeded
over the tunnel therefore cannot have been answered by a panel-local agent, and
any fallback to the node's persisted loopback address is impossible by
construction.

## 2. What revoke does (inspected)

`POST /api/nodes/{id}/revoke` (`internal/api/nodes_enroll.go:80`, handler
`:178`) calls `Hub.RevokeNode` (`internal/core/nodehub/registry_credential.go:224`),
which:

1. revokes every `node_credentials` generation and stamps `revoked_at`
   (`RevokeCredentials`);
2. marks `nodes.status=revoked` and stamps the row's `revoked_at`
   (`MarkNodeStatus`);
3. calls `Hub.DropNode` (`internal/core/nodehub/hub.go:228`), which closes the
   live `/agent` session, the `/agent/tunnel` socket
   (`TunnelHub.Close`, `internal/core/nodehub/tunnel.go:254` →
   `tunnelConn.shutdown`) and deletes the node's API address;
4. writes the `node.revoked` audit event.

The two doors then fail independently:

- `/agent/tunnel` authenticates the bearer before the upgrade
  (`internal/core/nodehub/tunnel.go:199`); a revoked generation is refused, so
  the agent's next dial is **HTTP 401** and no WebSocket is created.
- `/agent` upgrades first (a WebSocket cannot answer 401 after the fact), then
  `bindCredential` rejects the revoked generation and closes **4401**
  (`internal/core/nodehub/ws.go`). A fresh `enr_` for the same node id reaches
  `AttachHello`, whose terminal-row check returns `node revoked`
  (`internal/core/nodehub/registry_attach.go:100`), so no new `nct_` is issued.

The separate `DELETE /api/nodes/{id}?confirm=<id>` retire endpoint is a soft
retirement, not the credential-revoke door: it refuses the home node, does not
revoke the `node_credentials` generations, and its `retired` row is refused at
`AttachHello` the same way (the P5a implementation notes describe it). This
slice uses `POST .../revoke` because the goal is specifically the node
credential.

## 3. Checks and evidence

Run: `bash scripts/accept-p8-revoke.sh` (exit 0). Every line below is a `PASS`
line from that run.

| # | Check | Evidence |
|---|-------|----------|
| 1 | Temp image built from the current checkout; base image byte-identical | `built saopanel:p8r-revoke from saopanel:dev-review (base image unchanged, ID 341216f0161c…)` |
| 2 | Panel healthy; built-in agent stopped; panel-only precondition | `built-in agent stopped; 127.0.0.1:7443 closed and etc/agent/api.token removed` |
| 3 | Enrollment returns one-shot `enr_` (47 bytes, prefix only) | `POST /api/nodes/enroll -> 201 … node=p8r-b`; `enrollment token prefix=enr_w7dsHYP8 length=47 sha256=425513b0… (plaintext withheld)` |
| 4 | Node online/active, credential epoch 1 | `node p8r-b online/active mode=native entry_mode=relay`; `panel issued credential_prefix=nct_cUmtpFxk epoch=1` |
| 5 | Agent persists the Welcome `nct_` at 0600 in a 0700 tree | `token file replaced by nct_: prefix=nct_cUmtpFxk length=47 sha256=7c67cd00… mode=600 root:root root=700 root:root` |
| 6 | Tunnel up with the token in the header only | `agent tunnel up: … url=ws://p8r-panel:8080/agent/tunnel`; no query string |
| 7 | First tunnel connection marks `api_transport=tunnel`; home stays loopback | `first tunnel connect marked p8r-b api_transport=tunnel; home cd11e6026f1d36e6 stays loopback` |
| 8 | Credential absent from the agent process command line | `no nct_ plaintext in the node process command line` |
| 9 | A node-scoped read works over the tunnel | `GET /api/nodes/p8r-b/v1/files (list + content) answered 200 over the tunnel`; panel `agent tunnel response node=p8r-b status=200` |
| 10 | Revoke answers 204 with no body | `POST /api/nodes/p8r-b/revoke -> 204 with an empty body` |
| 11 | Row becomes terminal: offline/revoked with `revoked_at`, no agent API | `GET /api/nodes after revoke: status=offline lifecycle=revoked revoked_at=2026-12-07T05:29:15Z has_agent_api=false` |
| 12 | The live tunnel **and** control session close immediately | `revoked at t+0: panel closed the live tunnel and the control session (362ms)`; panel `agent tunnel disconnected node=p8r-b`, `agent disconnected node=p8r-b` |
| 13 | The agent's next tunnel dial is refused 401/403 pre-upgrade | `agent tunnel rejected … err="node identity: credential revoked"`; `tunnel down err="tunnel dial: websocket: bad handshake (http 401)"` |
| 14 | The control reconnect is closed 4401 | `agent credential rejected node=p8r-b … err="node identity: credential revoked"`; `link down err="welcome: websocket: close 4401: invalid node credential"` |
| 15 | No reconnect succeeds: no new tunnel/control session, no new `link up` | `no new tunnel/control session and no new 'link up' after revoke (counts unchanged)` |
| 16 | A direct dial with the revoked `nct_` answers 401 before the upgrade | `direct GET /agent/tunnel with the revoked nct_ -> 401 unauthenticated` |
| 17 | The panel read fails closed and never reaches the BFF (see §6) | `read after revoke -> 404 node_not_found (terminal row: the BFF is not called, so no fallback)`; `no post-revoke tunnel response; api_transport stays 'tunnel' but is unreachable` |
| 18 | No loopback fallback on the panel | `the revoked node has no loopback fallback: panel loopback closed, no local agent token` |
| 19 | Same-node-id re-enrollment is refused by the terminal row | `agent rejected node=p8r-b … err="node revoked"`; `same-id re-enrollment refused: no new attach, no new credential verification, lifecycle stays revoked` |
| 20 | A new node id + new `nct_` recovers the service path | `node p8r-c online/active on a fresh nct_ prefix=nct_dI9VhJhX epoch=1 api_transport=tunnel`; `GET /api/nodes/p8r-c/v1/files (list + content) answered 200; the service path recovered` |
| 21 | The old credential stays dead after the new enrollment | `old node stays revoked: read 404 node_not_found, old nct_ dial still 401` |
| 22 | No credential plaintext in any log, argv or Bearer header | `no nct_/enr_ plaintext in any container log, no Bearer header in the panel log`; `no credential in the panel or new-node process command line; the tunnel URL carries no query` |

## 4. Re-enrollment and recovery

The task allows "re-enroll a new credential and prove service recovers (or
document if not supported)". Both halves were exercised:

- **Same `node_id` after revoke: not supported.** The panel mints a fresh `enr_`
  (201), but the `Hello` is refused at `AttachHello` because the row is
  terminal (`agent rejected … err="node revoked"`). No new `nct_` is issued and
  the row stays revoked. The refused attempt also consumes the one-shot `enr_`,
  so an operator must mint another token if they later decide to use a different
  path. There is no `replace=true` enrollment flag in this tree; the P0 design
  mentions one (`docs/design/node-identity-enrollment.md` §4), but it is not
  implemented.
- **A new `node_id` recovers the panel's service path.** `p8r-c` enrolls, gets
  `nct_dI9VhJhX` at epoch 1, brings up its own tunnel and serves the read with
  200. The old node remains 404 and the old `nct_` remains 401, so this is a
  fresh credential rather than a resurrection of the revoked one.

## 5. Hygiene and cleanup

- The script never prints a token: enrollment records show the 12-character
  prefix and the SHA-256 only; the `nct_`/`enr_` plaintext lives in `0600` files
  under the temp dir and is deleted on exit.
- Log and command-line scans cover the panel and both node containers, both
  credential schemes, the exact plaintext of every token minted in the run, and
  a `Bearer` header scan of the panel log. All are clean.
- Default cleanup removes containers `p8r-panel`, `p8r-agent-b`, `p8r-agent-c`,
  network `p8r-net`, volumes `p8r-panel-root`, `p8r-agent-b-root`,
  `p8r-agent-c-root`, image `saopanel:p8r-revoke` and the temp directory.
  A post-run check found no `p8r-*` container, volume, network or image and no
  `/tmp/p8r-revoke.*` directory. `KEEP=1` keeps them only on request.

## 6. Deviation: the revoked-node read is 404, not 503

The requested check was "panel read 503". The run observed:

```text
read after revoke -> 404 node_not_found (terminal row: the BFF is not called, so no fallback)
```

This is the deliberate terminal-row policy, not a missing tunnel refusal:

- `inventoryTarget` (`internal/api/nodes_inventory.go:71`) returns
  `404 node_not_found` for `lifecycle` `retired` or `revoked` before it resolves
  an address (`:81-83`), and it never calls the BFF. The design contract is
  `docs/design/agent-api.md` §14.6 ("terminal row has no agent API and must not
  stay addressable"); `internal/api/nodes_inventory_test.go:249`
  (`TestNodeInventoryRejectsTerminalLifecycle`) asserts 404 for both states.
- `503 agent_api_unavailable` is the *other* path: a non-terminal node whose
  durable `api_transport` is `tunnel`/`mtls` (or that has tunneled at least
  once) has no live tunnel, and the tunnel-required refusal returns 503 instead
  of falling back to loopback (`internal/bff/tunnel.go:103`). That path is
  exercised by `scripts/accept-p8-tunnel.sh` when the node container is stopped.

The script accepts either 404 `node_not_found` or 503 `agent_api_unavailable`
and records the actual answer. It does not change the API to manufacture a 503:
that would be a product/contract change (code + tests + design doc), not a
"real bug" fix, and it would weaken the current signal that a revoked row is
permanently unaddressable. If the accepted behavior should be 503, it should be
decided explicitly and migrated together with the tests.

The security outcome is the same either way: no successful read, no BFF call on
the 404 path, no tunnel response, and no loopback fallback.

## 7. Code changes

- `scripts/accept-p8-revoke.sh` (new): the acceptance above.
- `docs/evidence/P8-6-revoke-e2e.md` (new): this record.
- **No Go code changed.** The E2E found no real bug: revocation closed both
  sockets in 362 ms, the next tunnel dial was 401, the control reconnect was
  4401, the row was terminal, and recovery on a new node worked. The 404/503
  difference is the documented contract described in §6.
- No `git add` and no commit were performed.

## 8. Static and test gates

| Gate | Result |
|------|--------|
| `bash -n scripts/accept-p8-revoke.sh` | PASS (exit 0) |
| `go run ./internal/tools/lintarch` | PASS (`lint-arch: 0 violation(s)`) |
| `go test ./...` | PASS under umask 022 (78 packages `ok`, no `FAIL`; see §9 for the umask caveat) |
| `bash scripts/accept-p8-revoke.sh` | PASS (exit 0, 53 PASS lines) |

The full suite was run as:

```bash
umask 022
export PATH=$PWD/.toolchain/go/bin:$PATH GOROOT=$PWD/.toolchain/go \
  GOPATH=$PWD/.toolchain/gopath GOCACHE=$PWD/.toolchain/gocache \
  GOMODCACHE=$PWD/.toolchain/gopath/pkg/mod GOPROXY=https://goproxy.cn,direct
go test ./... -count=1
```

Result: `GO_TEST_EXIT=0`, 78 packages `ok`, no `FAIL`. The exact command
`go test ./...` (cache allowed) also passes with 78 packages `ok`.

## 9. Remaining / not covered

- **WSS/TLS across real hosts.** This run is one Docker host on a private
  bridge with `ws://`; the credential is header-only, but transport encryption
  and certificate handling are out of scope here.
- **In-flight streams.** The unit test
  `TestDropNodeClosesTunnel` (`internal/core/nodehub/tunnel_test.go:383`) covers
  the shutdown of the socket and its streams; this E2E observes the disconnect
  log and the refused reconnect, not a mid-stream SSE/upload cancellation.
- **Same-node-id `replace=true` re-enrollment** is not implemented. It is
  listed as a design option in `docs/design/node-identity-enrollment.md` §4,
  and the refused attach consumes the new one-shot token (documented in §4).
- **Control-link close code.** `/agent` is closed 4401 after the upgrade, not
  refused with an HTTP status before it. The task's 401/403 requirement is met
  by `/agent/tunnel`, which refuses before the upgrade.
- **Panel restart / long soak / audit API.** This slice does not restart the
  panel, run a soak, or query the audit sink (the `node.revoked` event is
  visible in the panel log: `audit_event=node.revoked node_id=p8r-b`).
- **Browser UI.** The API surface is covered; the node card's revoked state and
  the re-enrollment flow are not walked in the SPA.
- **Test umask.** The session's default umask is `077`. The first
  `go test ./... -count=1` run under it failed two permission-sensitive tests:
  `internal/backup` (`TestCreateAndStageRoundTrip` expected a staged `0640`
  file, got `0600`) and `internal/paneltls`
  (`TestBadPrivateKeyPermissionsRejected` wrote the key `0644`, umask made it
  `0600`, so the "bad permissions" case was not bad). Both packages pass when
  the suite runs with the normal `umask 022`; no source change was involved.
  The rerun with `umask 022` is the reported result (`GO_TEST_EXIT=0`, 78
  packages `ok`).

# P8-6 chunked-upload E2E: 70 MiB through `/agent/tunnel`

Status: passed. This slice proves the P8 chunked-upload protocol end to end on a
real panel + node pair joined only by the tunnel, and it is the first run that
moves a file the synchronous `POST /v1/files/upload` refuses: that route buffers
its whole body at 64 MiB, the session protocol streams 8 MiB chunks instead.

It also closes the gap the tunnel slice reported (§7 of
`docs/evidence/P8-6-tunnel-e2e.md`): "uploads above 64 MiB are refused by the
agent's synchronous upload bound … the planned two-phase streaming upload is the
missing piece". That piece now exists and this is its acceptance.

```text
acceptance:  scripts/accept-p8-upload.sh
checkout:    worktree at 9d4a759 (+ uncommitted P8 work, not committed)
base image:  saopanel:dev-review (ID 341216f0161c, never modified)
test image:  saopanel:p8u-upload (built from the current checkout, removed on exit)
docker:      29.10.1, x86_64
run:         2026-12-07T04:06Z, exit 0, 49 PASS lines, 0 FAIL, ~2 min wall clock
```

## 1. Shape

```text
host 127.0.0.1:18107
  |
  v
[ p8u-panel ]  network p8u-net  (panel :8080 published on loopback only)
  |  the image's built-in agent runs at boot and is then stopped; its
  |  etc/agent/api.token is removed. The panel container keeps no listener on
  |  127.0.0.1:7443 and no local agent credential, so nothing loopback can
  |  answer an /api/v1 call: every call below crossed the tunnel.
  |  the home node is switched to the enrolled node, so the literal
  |  /api/v1/files/uploads paths (not only /api/nodes/{id}/v1/…) are tunnel
  |  calls; it is restored before the run ends.
  |
  |  /agent          <- outbound control link (nct_)
  |  /agent/tunnel   <- outbound data plane  (nct_)
  |
[ p8u-agent-b ]  second node, no published port, own tree /opt/agent2
```

The node enrols out of band (`POST /api/nodes/enroll` → `enr_`), receives `nct_`
in Welcome, persists it and dials both WebSockets. `api_transport=tunnel` after
the first connect, credential epoch 1. The panel approves the upload writes with
its own key; the node's `etc/agent/panel_ed25519.pub` is provisioned by file, as
in the tunnel slice.

The transfer: a 70 MiB random file (73400320 bytes) with `sha256` declared at
init, sent as 8×8 MiB + 1×6 MiB chunks, committed to `/opt/agent2/data/p8u-70m.bin`.

## 2. Checks and evidence

Run: `bash scripts/accept-p8-upload.sh` (exit 0). Every line below is a `PASS`
line from that run.

| # | Check | Evidence |
|---|-------|----------|
| 1 | Temp image built from the current checkout; base image byte-identical | `built saopanel:p8u-upload from saopanel:dev-review (base image unchanged, ID 341216f0161c…)` |
| 2 | Panel healthy; its built-in agent creates `etc/agent/api.token`, is then stopped, the token removed and `127.0.0.1:7443` closed | `panel etc/agent/api.token present (640)`, `built-in agent stopped; 127.0.0.1:7443 closed and etc/agent/api.token removed` |
| 3 | Admin setup + login | `administrator created via /api/auth/setup`, `login as admin succeeded` |
| 4 | One-shot `enr_` enrollment, node online, `api_transport=tunnel` | `POST /api/nodes/enroll -> 201 enrollment_id=ne_d52065…`, `node p8u-b online/active api_transport=tunnel credential_epoch=1` |
| 5 | Staging tree is agent-only | `staging directory /opt/agent2/state/uploads exists (mode=700)` |
| 6 | Panel-only precondition (no loopback agent, no local token) holds before and after the run | `panel-only precondition holds: no 127.0.0.1:7443 listener, no local etc/agent/api.token`; `the panel still has no loopback agent and no local agent token after the run` |
| 7 | The chunk route is not the buffered path | `route inspection: only the init metadata is buffered (64 KiB); chunks stream (r.Body -> 64 KiB tunnel frames -> 256 KiB agent copy)` |
| 8 | The literal home-node shape `/api/v1/files/uploads` reaches the node | `home node switched to p8u-b; /api/v1/* is now the enrolled node` |
| 9 | 70 MiB sliced into 9 chunks | `generated 70 MiB (sha256=8100fb93…) as 9 chunks: 8x8 MiB + 6 MiB` |
| 10 | init 201: 8 MiB chunks, 9 chunks, 8 GiB ceiling, expiry | `init 201 upload_id=df245cbb… chunk_size=8388608 chunks=9 max_bytes=8589934592 expires_at=2026-12-08T04:06:19Z` |
| 11 | init replay with the same `Idempotency-Key` returns the same session, one 0600 staging file | `replayed init (same Idempotency-Key) returned the same upload_id; one session, one 600 staging file` |
| 12 | Chunk 0 reaches disk while the request is still open | `chunk 0 streamed into the staging file: 15 intermediate sizes observed, then 8388608 bytes (received_bytes=8388608 chunks_received=1)` |
| 13 | A retry of a received index with identical bytes is 200 and idempotent | `retried chunk 0 with identical bytes: 200, received_bytes unchanged (8388608)` |
| 14 | A retry with different bytes is 409, prefix untouched | `retried chunk 0 with different bytes: 409 upload_chunk_conflict, staging prefix unchanged` |
| 15 | A skipped index is 409 | `skipped index 2 before index 1: 409 upload_out_of_order` |
| 16 | Chunks 1..8 in order; staged bytes equal the declared size | `chunks 1..8 accepted in order; staged bytes == 73400320 after the last chunk (complete=true)` |
| 17 | complete verifies and commits; the node's file matches | `complete 200: node /opt/agent2/data/p8u-70m.bin is 73400320 bytes sha256=8100fb93… mode=644; staging file removed` |
| 18 | A repeated complete replays the stored result without rewriting the target | `replayed complete: 200 with the stored result; target inode/mtime unchanged (524521 1796616387)` |
| 19 | Exactly the expected calls crossed the tunnel, none loopback | `the upload phase made exactly 16 tunnel calls to node p8u-b: init x2, chunks x12, complete x2; none loopback` |
| 20 | The upload writes acquired the node's writer lease | `writer lease held by p8u-panel (epoch 1) for the upload writes` |
| 21 | A wrong declared hash fails the commit and leaves no target | `wrong declared sha256: complete 422 upload_hash_mismatch; target absent; staging removed (node-scoped shape)` |
| 22 | Cancel removes the session and its staging bytes; the session is not resurrected | `cancel 200: cancelled=true bytes_removed=8388608 staging removed; later chunk/complete 404 upload_not_found` |
| 23 | Limits and metadata validation over the tunnel | `limits over the tunnel: 9 GiB init 413 payload_too_large, malformed sha256 422 args_invalid (field=sha256), >64 KiB metadata 413` |
| 24 | An agent restart discards a session in flight (no resume across processes) | `agent restart discarded the session: chunk 404 upload_not_found, staging cleared, no target (no resume across processes)` |
| 25 | The same 70 MiB comes back through the tunnel's streaming path | `GET /api/v1/files/download streamed 70 MiB over the tunnel (sha256=8100fb93…, Transfer-Encoding: chunked (no Content-Length), Accept-Ranges: bytes)` + panel `agent tunnel stream opened node=p8u-b status=200` |
| 26 | Range works across the tunnel | `Range bytes=0-1048575: 206 with Content-Range bytes 0-1048575/73400320, first MiB matches` |
| 27 | SSE still streams after the large transfers | `GET /v1/logs/tail/stream still streams an SSE lines frame after the 70 MiB transfers` |
| 28 | Neither process held the file or a 64 MiB body (see the caveat in §3) | `peak RSS (panel pid 7, agent pid 1): panel 72 MiB (+0 MiB from 72), agent 27 MiB (+4 MiB from 23); bound 40 MiB…`, `resident set (13 samples during the upload): panel max 39 MiB (+6 MiB from 32), agent max 24 MiB (+0 MiB from 23)` |
| 29 | 30 tunnel responses for the whole run, no loopback answer possible | `the whole run made 30 tunnel response(s) to node p8u-b; the panel container never had a loopback agent to answer one` |
| 30 | The home node is restored | `home node restored to 8a694889966f5fae` |

Notes on the observation lines:

- `sha256=8100fb93…` is the digest of the generated 70 MiB file, declared at
  init, returned by complete and re-read by `sha256sum` inside the node
  container. The three values agree.
- `upload_id` is the agent's 32-hex session id; it changes per run.
- The SSE client intentionally times out after 5 s (`curl: (28)`); the assertion
  is on the flushed `event: lines` frame, not on the stream ending.
- `524521 1796616387` is the target's inode and mtime, unchanged by the replayed
  complete: the replay served the stored `FileWriteResult`, it did not run the
  pipeline again.
- `Transfer-Encoding: chunked` on the download is a finding, not a goal: see §5.

## 3. Why the chunk path does not buffer

The 64 MiB/8 GiB bounds in the synchronous route are what make a big upload
impossible; the session protocol was written so that no hop ever holds the file.
Three kinds of evidence are recorded.

**Shape (asserted against the checked-out source, so the run cannot drift from it).**
The script fails if any of these stops being true:

| File | Assertion |
|---|---|
| `internal/api/nodes_upload.go:21` | the synchronous bound is still `agentUploadBodyMax = 64 << 20` |
| `internal/api/nodes_upload_chunked.go` | exactly one `BodyBytes:` (the init metadata) and zero uses of `agentUploadBodyMax` |
| `internal/api/nodes_upload_chunked.go` (chunk handler) | `Body: r.Body`, so the browser body is handed over unread |
| `internal/api/nodes_upload_chunked.go:41` | `agentUploadJSONMax = 64 << 10` is the metadata bound, not a data bound |
| `internal/agentcore/api_uploads_chunk.go:29` | the agent copies a chunk through a 256 KiB buffer |
| `internal/agentcore/api_uploads_chunk.go` | `io.CopyBuffer(f, io.LimitReader(body, expected+1), …)` into the staging file |
| `internal/agentcore/tunnel_proxy.go` | `body = st.bodyR` (the request body is the stream pipe) |
| `internal/agentcore/tunnel_stream.go` | `io.Pipe()`, i.e. zero buffering between frames and net/http |
| `internal/tunnel/frame.go:14` | `MaxFramePayload = 1 << 20` |
| `internal/agentcore/tunnel_client.go:50` | `tunnelBodyChunk = 64 << 10` |

So one 8 MiB chunk travels as ≤128 BODY frames of 64 KiB: panel `r.Body` →
tunnel → agent `io.Pipe` → `net/http` body → 256 KiB copy → the staging file at
`index * chunk_size`. The only buffered body on the whole route is the 64 KiB
init metadata that the approval signs.

**Streaming as observed on the node.** Chunk 0 is sent at `--limit-rate 2m`
(≈4 s) while the script samples the staging file size inside the node container:
it saw **15 intermediate sizes** before the request ended (0 < size < 8388608).
A handler that buffered the chunk would show 0 for the whole request and one jump
at the end. Every later chunk is then checked against its committed prefix, and
the prefix after the last chunk is exactly 73400320.

**Memory.** `VmHWM` and sampled `VmRSS` are read from the panel process
(`saopanel`, a child of the image entrypoint) and the agent (`saopanel-agent`,
PID 1), before the upload and again after the download:

```text
panel  VmHWM 72 MiB -> 72 MiB   sampled RSS max 39 MiB (+6 from 32)
agent  VmHWM 23 MiB -> 27 MiB   sampled RSS max 24 MiB (+0 from 23)
```

Across a 140 MiB round trip (70 MiB up, 70 MiB down) the largest observed growth
is single-digit MiB. The script fails if either peak grows by more than
`RSS_BOUND_MIB` (40 MiB) or if any sampled resident set grows by more than that;
one buffered 64 MiB body would add ≥64 MiB of resident set (agent peak 23 → ≥87
MiB, panel resident 32 → ≥96 MiB), roughly ten times the observed growth, and
the sampled set would trip the bound even where the panel's already-high boot
peak (72 MiB) would not move. Three consecutive runs with the process-based
reading gave panel +6..+7 MiB and agent +0..+6 MiB.

*Caveat, stated plainly:* this is a resident-set measurement, not an allocator
trace. It excludes an allocation on the order of the file or of the 64 MiB
synchronous bound; it would not detect a short-lived buffer of a few hundred KiB,
which the 256 KiB copy buffer is.

## 4. Limits observed

| Limit | Value | In this run |
|---|---|---|
| Per-file declared size | 8 GiB (`internal/agentcore/api_uploads.go:49`) | 9 GiB init → 413 `payload_too_large` |
| init metadata | 64 KiB (`internal/api/nodes_upload_chunked.go:41`) | padded init → 413 |
| Chunk size | 8 MiB (`api_uploads.go:53`) | advertised 8388608, 9 chunks for 70 MiB |
| Chunk order | index must equal `received_bytes / chunk_size` | index 2 before 1 → 409 `upload_out_of_order` |
| Chunk retry | identical bytes → 200; different → 409 | both observed |
| Digest | optional at init, enforced at complete | correct → 200; wrong → 422 `upload_hash_mismatch` |
| Session TTL | 24 h (`api_uploads.go:62`) | not elapsed |
| Concurrent sessions / node | 8 (`api_uploads.go:55`) | one open at a time; the bound was not stressed |
| Staging quota / node | 16 GiB (`api_uploads.go:59`) | not approached |
| Completed-result replay | 1 h (`api_uploads.go:77`) | replay exercised seconds later; expiry not tested |
| Agent restart | sessions and staging files are discarded | chunk after restart → 404 `upload_not_found` |
| Tunnel stream | 8 GiB each direction (`internal/agentcore/tunnel_client.go:38`) | 70 MiB, 1% of the cap |
| Tunnel frame | 1 MiB max (`internal/tunnel/frame.go:14`), 64 KiB writes | route inspection |
| Panel chunk timeout | 10 min read/write (`nodes_upload_chunked.go:47`) | chunk 0 took ≈4 s (throttled) |
| Panel complete timeout | 30 min (`nodes_upload_chunked.go:50`) | the 70 MiB hash + commit finished well inside it |
| Buffered read bound | 4 MiB (`internal/bff/agentclient.go:55`) | applies to JSON reads only; a 70 MiB download can only use the stream route |

## 5. Findings

**F1 — a tunneled download loses `Content-Length`.** The 70 MiB download is
correct (digest and length match) but arrives `Transfer-Encoding: chunked` with
no `Content-Length`, while `Range` still answers 206 with
`Content-Range: bytes 0-1048575/73400320`. Cause: the tunnel RESPONSE carries the
length as the `ResponseMeta.BodyLen` field and `tunnelResponseHeader`
(`internal/bff/tunnel.go:307`) deliberately drops the `Content-Length` header; the
download route copies only headers (`internal/api/nodes_download.go:134`), so
`resp.Header.Get("Content-Length")` is empty and nothing fills it in. The route's
own whitelist names `Content-Length`, so this is a loss of an intended contract,
not a decision.

Impact: a browser cannot show a progress total or a save-size dialog for a
tunneled download without a HEAD/Range probe; resume still works via `Range`.
The evidence doc reports it instead of hiding it; the acceptance asserts either
shape so it stays honest if the fix lands. Suggested fix (not applied in this
acceptance-only slice): in `copyAgentDownload`, fall back to
`resp.ContentLength` when the header is absent, or stop dropping the header in
`tunnelResponseHeader` now that `http.Response.ContentLength` is set from it.

**F2 — the SPA's init does not declare `sha256`.** `web/src/api/file.ts:853`
sends `{path, size}` only, so the browser path cannot pre-agree the digest the
node verifies. The protocol supports it (this run proves 422 on a mismatch); the
UI path would have to compute a hash over a `File` (streamable with
`crypto.subtle` + chunks) or accept the node's digest as a post-hoc value. Not a
defect in the server, but the digest contract is unused where the largest
uploads originate.

## 6. Cleanup

The script removes everything it created by default (`KEEP=1` keeps it, and
`PRUNE_BUILD_CACHE=0` keeps Docker's shared build cache). After the final run:

```text
$ docker ps -a --format '{{.Names}}'
(no containers)

$ docker volume ls
DRIVER    VOLUME NAME
(no volumes)

$ docker network ls | grep p8u
(no p8u networks)

$ docker images
saopanel:dev-review   341216f0161c
alpine:3.20           d9e853e87e55
busybox:1.36          73aaf090f3d8

$ docker system df
TYPE            TOTAL     ACTIVE    SIZE      RECLAIMABLE
Images          3         0         184.9MB   178.2MB (96%)
Containers      0         0         0B        0B
Local Volumes   0         0         0B        0B
Build Cache     5         0         59.89MB   0B
```

No container, volume, network or acceptance image remains; the temporary image
`saopanel:p8u-upload` is gone. The BuildKit cache entry the temporary image
creates is pruned by the same cleanup (`docker builder prune -f`), which is why
the cache is back to the daemon's 59.89 MB baseline rather than the 896 MB the
repeated development runs had accumulated. The temp dir (`mktemp -d`) is removed
on every path, including failures.

## 7. Remaining integration (not this slice)

- **Docker build context.** `DockerActionImageBuild` already takes a context
  path on the node (`internal/agentcore/docker_tool.go:241`), but nothing uploads
  a build context through the chunked protocol yet. This run proves the upload
  half (a 70 MiB file lands intact through the tunnel); it does not run an
  `image build` over such a context, which would also need a Docker engine inside
  the node container.
- **Resumability.** There is none across processes: an agent restart discards
  every session and staging file (asserted here), and a reconnecting client must
  start a new session. Within one process a lost chunk answer is recoverable by
  retrying the same index (asserted). Cross-session resume, offset negotiation
  and a browser-side resume are not implemented.
- **WSS/TLS across real hosts.** This is one Docker host on a private bridge with
  `ws://`; the credential is header-only, but transport encryption is P8-5
  (mTLS) and untested here.
- **Browser UI walkthrough.** `uploadFileChunked` exists (progress, per-chunk
  retry, cancel on failure) and switches at 64 MiB, but the SPA was not driven in
  this run; F2 above is the digest gap on that path.
- **Concurrency and quota.** 8 sessions/node and the 16 GiB staging quota were
  not stressed; the run kept one session open at a time.
- **Session expiry and the cleanup sweep.** The 24 h TTL, the 5 min sweep and the
  1 h completed-result window are configured, not elapsed here.
- **Second read-only panel, lease conflict (423), `nct_` revocation, Relay-Panel
  and `entry_mode` handoff.** Still the rest of the P8-6 matrix; unchanged by
  this slice.

## 8. Regression gates

Run with the pinned toolchain and `umask 0022` (two of the panel's own
file-mode tests fail under this machine's default `umask 0077`):

```text
go test ./... -count=1     exit 0, 78 packages ok
go run ./internal/tools/lintarch
                           lint-arch: 0 violation(s)
bash -n scripts/accept-p8-upload.sh
                           syntax ok; the Docker run above exited 0
```

`umask 0022` matters: `internal/backup` and `internal/paneltls` create files and
assert their modes, so a 0077 umask fails them on this machine
(`mode = -rw-------`, `start error = <nil>`). Both pass under 0022; neither is
related to this slice.

## 9. Reproduce

```bash
export PATH=$PWD/.toolchain/go/bin:$PATH
export GOROOT=$PWD/.toolchain/go GOPATH=$PWD/.toolchain/gopath
export GOCACHE=$PWD/.toolchain/gocache GOMODCACHE=$GOPATH/pkg/mod
export GOPROXY=https://goproxy.cn,direct
bash scripts/accept-p8-upload.sh           # clean up on exit
KEEP=1 bash scripts/accept-p8-upload.sh    # keep for inspection
```

Overridable: `HOST_PORT`, `BASE_URL`, `PANEL`, `NODE_CT`, `NET`, `PANEL_VOL`,
`NODE_VOL`, `NODE_ID`, `PANEL_ID`, `IMAGE`, `BASE_IMAGE`, `ADMIN_USER`,
`ADMIN_PASS`, `SIZE_MIB`, `RSS_BOUND_MIB`, `KEEP`, `PRUNE_BUILD_CACHE`.

## 10. Files

- `scripts/accept-p8-upload.sh` (new): the acceptance above.
- `docs/evidence/P8-6-upload-e2e.md` (new): this document.

No production code changed. The two findings are recorded, not fixed: F1 is a
one-line fallback in `internal/api/nodes_download.go`, F2 is an SPA change in
`web/src/api/file.ts`.

# Docker container logs: follow + heartbeat + resume

Date: 2026-12-09, updated 2026-12-10. Scope: the remaining daily-use Docker log
gaps — live follow, timestamped lines, idle-stream keepalive, auto-reconnect and
pause/resume without duplicates. No DB/file/terminal/AI code changed; no git
add/commit; no web build and no `web/dist` write.

## Delivered

| Layer | Change |
|---|---|
| Agent API | `GET /v1/containers/{id}/logs/stream?tail=&timestamps=&follow=&since=` (SSE, `readRouteAs(MediaSSE)` in `routes_manifest.go`). `tail=0` means no history; `follow` defaults to 1; `timestamps=1` is forwarded to the daemon. `since` accepts RFC3339Nano or Unix seconds and is validated (422) before the 200. |
| Agent keepalive | `api_docker_logs_stream.go` runs the blocking daemon `Next()` on an `rt.Go` reader goroutine and selects over its events and a 15s ticker. A silent stream writes `: keepalive\n\n` every 15s, so an idle reverse proxy sees bytes. One goroutine per stream; `stream.Close` releases a blocked read when the handler leaves. |
| Agent cursor | `event: log` data adds `ts` (daemon RFC3339Nano) when `timestamps=1`. The handler converts the client cursor to Docker's required numeric `since` (Docker rejects RFC3339) and omits `?tail=` when `since` is set with `tail=0`, because Docker treats an explicit `tail=0` as "no history" and would skip the replay. |
| Agent reader | `internal/dockerctl/logs_stream.go`: lazy framing detection (multiplexed vs TTY raw), stdout/stderr kept in separate line buffers, one 32 KiB chunk at a time, 4 KiB line cap, EOF on container exit, coded error on daemon failure. |
| Agent policy | Same docker backend gate as `/logs`; invalid `tail`/`timestamps`/`follow`/`since` answer 422 before the 200; a backend without the stream capability answers `docker_unsupported`. |
| BFF | `internal/api/nodes_docker_stream.go`: admin → `docker.enabled` → node → container allowlist, then `Stream` (not `Do`), body copied unread; route mounted before the generic Docker wildcard. Registered for `/api/v1/containers/{ref}/logs/stream` and `/api/nodes/{id}/v1/containers/{ref}/logs/stream`. Query string (including `since`) is forwarded unchanged. |
| Snapshot timestamps | The JSON read accepts `timestamps=1` end to end (`DockerManageRequest.Timestamps`, `dockerctl.Logs(..., timestamps)`). |
| OpenAPI / design | `docs/design/agent-api.md` §9.9 documents `ts`, `since`, the 15s `: keepalive` comment and the legacy snapshot boundary. |
| Web | `useContainerLogs.ts` + `ContainerLogsModal.vue`: follow toggle, timestamp toggle, pause/resume, clear, download (stderr prefixed), auto-scroll, 2000-line/512 KiB display cap with a dropped-line count, 404/405/`docker_unsupported` fallback to the snapshot route, stderr colouring. The stream always requests `timestamps=1` (the prefix is the cursor) and hides it when the operator turned timestamps off. |
| Web reconnect | A closed/errored non-`end` stream retries with bounded backoff 1s→15s, at most 5 attempts; `event: end` (container exit), pause, follow-off and modal close stop it. Reconnect/pause sends the last rendered `ts` as `since`; the modal keeps the buffer and only appends. |
| Web dedupe | Docker's `since` is inclusive, so the first replayed line can be the boundary line already rendered. `logStream.ts#isRepeatedBoundary` drops only an identical `(ts,text)` pair; a different line at the same nanosecond survives. Without a cursor (no lines yet) resume uses `tail=0`: a documented possible gap but no duplicate. |
| Legacy | The module surface `/api/docker/containers/{id}/logs` stays a bounded JSON snapshot, with a code comment and a design-doc note; no SSE was added there. |

The follow route never uses the 4 MiB buffered proxy: `nodes_docker_stream.go`
calls `StreamBFF.Stream` and `copyAgentStream`, and a test sends 4 MiB+1KiB
through it.

## Verification (run in this workspace)

Toolchain env from the task was exported for every Go command.

```
go test ./internal/dockerctl ./internal/modules/docker ./internal/agentcore ./internal/api -count=1
ok  saopanel/internal/dockerctl       0.167s
ok  saopanel/internal/modules/docker  0.044s
ok  saopanel/internal/agentcore      27.533s
ok  saopanel/internal/api            31.745s

go run ./internal/tools/lintarch
lint-arch: 0 violation(s)

./scripts/check-openapi
ok  saopanel/internal/agentcore
```

Web (no build, no `web/dist`):

```
cd web && pnpm typecheck      # vue-tsc --noEmit: clean
cd web && pnpm lint           # lint-web: 0 violation(s)
cd web && node --test scripts/docker-log-live.test.mjs
# tests 5, pass 5, fail 0
cd web && node --test scripts/*.test.mjs
# tests 327, pass 327, fail 0
```

Real Docker (opt-in tests, disposable container, stopped and auto-removed):

```
docker run -d --rm --name saopanel-logs-e2e busybox:1.36 sh -c '...5 lines...'
SAOPANEL_DOCKER_E2E_CONTAINER=saopanel-logs-e2e \
  go test ./internal/dockerctl -run TestLogsStreamRealDocker -count=1 -v
# PASS: read 5 real Docker log lines (snapshot)
SAOPANEL_DOCKER_E2E_CONTAINER=saopanel-logs-e2e SAOPANEL_DOCKER_E2E_FOLLOW=1 \
  go test ./internal/dockerctl -run TestLogsStreamRealDocker -count=1 -v
# PASS: read 3 real Docker log lines (live follow, stdout/stderr demuxed)
SAOPANEL_DOCKER_E2E_CONTAINER=saopanel-logs-e2e \
  go test ./internal/dockerctl -run TestLogsStreamRealDockerSince -count=1 -v
# PASS: RFC3339Nano cursor -> daemon numeric since -> boundary line replayed
```

The non-env runs of these tests are skips, so a normal `go test ./...` needs no
daemon and leaves nothing behind.

## Remaining / known limits

1. If a stream never produced a line, there is no timestamp cursor. Resume uses
   `tail=0` (live edge): output written during the pause/reconnect gap is not
   replayed, but nothing is duplicated. This is the documented fallback.
2. Docker's `since` replay is bounded only by the daemon's log retention; a long
   pause can replay many lines, and the browser display cap drops the oldest
   with a visible count.
3. The legacy module surface `/api/docker/containers/{id}/logs` stays a JSON
   snapshot; the web page uses the v1 stream. No module-side streaming route was
   added.
4. Unrelated environment failures in the full `go test ./...` run (not touched
   by this change): `internal/backup TestCreateAndStageRoundTrip` expects mode
   0640 while the workspace umask produces 0600, and `internal/paneltls
   TestBadPrivateKeyPermissionsRejected` runs as root, so the 0644 key is
   readable and the permission rejection cannot trigger. Both are outside the
   Docker log surface and are not regressions from this change.

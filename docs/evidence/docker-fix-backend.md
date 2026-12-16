# Docker backend fixes — evidence

Date: 2026-12-09
Repository: `/root/work/saopanel-git`
Agent: `docker-fix-backend`
Scope: blockers/high and the required cheap-medium findings from
`docs/evidence/docker-audit-backend.md` (D1–D6, D8, D10, D11, D17/12, D18, plus
the required list items). No Docker uninstall, prune-all of host data, git add
or git commit was performed. `web/` was not edited here; the UI agent owns it
and received the wire contract.

## 1. Fixes by finding

### D1 / required 1 — `docker.enabled` + `docker.allowed_containers` on BFF v1

- New `internal/api/nodes_docker_policy.go`: `DockerPolicy{Enabled, AllowAll,
  AllowedContainers}` is passed from startup (`cmd/saopanel/serve.go` fills it
  from `DockerEnabled()`/`AllowedContainers`/`AllowAllContainers`).
- Every v1 Docker read kind (`docker`, `containers`, `images`, `networks`,
  `volumes`, `compose`) now requires admin and an enabled policy before node
  resolution. `GET /v1/docker/host` remains readable while disabled (host
  provisioning is the module's documented exception).
- Container-scoped reads (`/containers/{ref}`, `.../logs`, `.../stats`) resolve
  an id through the agent's inspect and compare the resolved *name* against the
  allowlist. An already-allowed name skips the extra call.
- Writes: create, start/stop/restart/rename/remove, image/compose/network/volume
  writes all check `enabled`; container writes check the allowlist. A create
  with a blank name is given `sp-<12 hex>` **before** the check and the rewritten
  body is what the approval/agent receive.
- `GET /api/v1/docker/status` is now a panel route (`nodes_docker_status.go`)
  that merges policy with the agent runtime: disabled → 200
  `enabled:false, reason_code:"docker_disabled"`; enabled → enabled/available
  plus version/counts/socket; unreachable agent → 200 `available:false,
  reason_code:"docker_unavailable"` (not a proxy 502/504).
- `internal/modules/docker/create.go` now uses the shared
  `dockerctl.GeneratedContainerName`, so both surfaces generate the same shape.

Tests: `TestDockerV1DisabledGatesEverything`, `TestDockerV1ReadsAreAdminOnly`,
`TestDockerV1AllowlistResolvesNames`, `TestDockerV1CreateAllowlist`,
`TestDockerV1LifecycleAllowlist`, `TestDockerV1CreatePreservesUnknownFields`,
`TestDockerV1StatusReflectsPolicy`, `TestDockerV1StatusUnreachableAgent`.

### D2 / required 2 — per-route BFF budgets

`nodes_compose.go`: every compose mutation gets
`dockerctl.Timeout(compose.up) + 5s = 2m5s`.
`nodes_docker_images.go`: pull 2m, tag 25s, remove/prune 95s.
`nodes_docker_exports.go`: image save 5m5s (agent image save/load timeout raised
from the 20s default to 5m in `dockerctl.Timeout`).
`nodes_proxy.go` read proxy: container/compose `logs` and container `stats`
get 35s; list reads keep the default.
`dockerctl.Timeout` also gives `compose.save` / `compose.apply` the 2m CLI
budget instead of the 20s default.

Tests: `TestAgentComposeWriteTimeouts`, `TestAgentDockerImageWriteTimeouts`,
`TestAgentDockerReadTimeouts`, and the slow
`TestAgentComposeSaveOutlivesDefaultBudget` (agent answers at 5.3s, panel
returns 200 instead of 504).

The agent's server-wide 30s `WriteTimeout` is now raised per action in
`internal/agentcore/api_write_deadline.go` (compose, image save/pull,
remove/prune, create/remove/lifecycle, logs), so the panel budget is not cut off
by the socket deadline. ReadTimeout/IdleTimeout are unchanged.

### D3 — image save/remove/prune budgets

Covered by the per-route budgets above. `dockerctl.Timeout` for
`image.save`/`image.load` is 5 minutes.

### D4 / required 3 — log tail keeps the newest lines

`internal/dockerctl/logs.go` was rewritten to decode the multiplexed stream
incrementally into a rolling tail buffer (`rollingTail`, last 512 KiB), instead
of `raw[:limit]`. A truncated result also cuts the leading partial line.
Non-multiplexed (TTY) streams use the same rolling tail.

Tests: `TestLogsKeepNewestLines` (8000 lines: line 7999 kept, line 0 dropped,
≤512 KiB), `TestLogsRawKeepNewest`, existing `TestLogsAreCappedAt512KiB`.

Real Docker: 8000-line busybox container, 512 KiB cap →
`bytes=524285`, `log-line-7999-` present, `log-line-0-` absent.

### D5 / required 4 — compose policy

`internal/agentcore/docker_compose_file.go` now takes a policy
(`roots`, `projectDir`):

- host binds must resolve inside the panel's `www`/`data` roots, including after
  symlink resolution; `/var/run`, `/etc`, `..` and parent-of-socket binds are
  refused;
- `cap_add`, `devices`, `privileged`, host `network_mode/pid/ipc/userns_mode`
  are refused;
- `build.context` must stay in the project directory: absolute contexts outside
  it, `../` escapes, URLs and `git@` contexts are refused; a project-relative
  context and `dockerfile` remain allowed.

Tests: `TestComposePolicyHostBinds`, `TestComposePolicyAllowsProjectRelativeBuild`
(existing `TestComposeSaveRefusesHostEscape` still passes).

### D6 / required 6 — port conflict keeps the daemon message

`internal/dockerctl/client.go` recognizes Docker's port/address collision
phrases even on HTTP 500 and returns `docker_conflict` with the daemon sentence;
`CreateUserContainer` keeps the rollback wrapper and preserves the inner code.
The agent maps `docker_conflict` to 409 (BFF forwards it).

Tests: `TestStartPortConflictKeepsDaemonMessage`,
`TestCreateRollbackKeepsPortConflict`.

Real Docker: second container on host port 18099 →
`code=docker_conflict`, message includes
`Bind for 0.0.0.0:18099 failed: port is already allocated`; rollback removed the
half-created container.

### D8 / required 10 — network list cache

`CreateNetwork` now calls `invalidateNetworkCache()`; `PruneNetworks` does too.

Tests: `TestCreateNetworkInvalidatesListCache`,
`TestPruneNetworkInvalidatesCache`.

Real Docker: create network → immediate list contained it.

### D10 / required 5 — compose save vs apply

- Protocol: `DockerManageRequest.Up *bool` (compose save only) and
  `DockerComposeSaveResult.Started bool`.
- Agent PUT `/v1/compose/{project}` accepts `{"yaml":"...","up":false}`;
  omitted `up` keeps the historical save-and-start, `false` stores only.
  `composeDo` no longer hard-codes `Save(..., true)`.
- Apply remains `POST /v1/compose/{project}/apply` (`up -d` on the stored file).
- Session actions remain `compose.save` / `compose.apply` / `compose.up` /
  `compose.down`; approval ids remain `docker.compose` for save/apply/up and
  `docker.compose.down` for down (the agent route table requires those ids).

UI contract was sent to `docker-fix-ui`: PUT body `{"yaml","up":false}` for
"仅保存"; response has `started`.

Tests: `TestComposeSaveOnlyDoesNotStart`, `TestComposeSaveHonoursUpFlag`.

### Required 6 — bulk cleanup endpoints

New protocol actions `prune.containers`, `prune.volumes`, `prune.networks`,
`prune.build_cache`; dockerctl functions in `prune_objects.go`; agent routes in
`api_docker_prune.go`; BFF routes in `nodes_docker_prune.go`.

Wire contract:

| BFF route | Agent path | Approval id | Notes |
|---|---|---|---|
| `POST /api/v1/containers/prune?confirm=prune` | `/v1/containers/prune` | `docker.container.prune` | stopped containers; requires `allow_all` because Docker prune cannot respect the name allowlist |
| `POST /api/v1/volumes/prune?confirm=prune[&all=1]` | `/v1/volumes/prune` | `docker.volume.prune` | default anonymous unused; `all=1` includes unused named volumes |
| `POST /api/v1/networks/prune?confirm=prune` | `/v1/networks/prune` | `docker.network.prune` | unused networks; built-ins refused by the daemon |
| `POST /api/v1/build-cache/prune?confirm=prune` | `/v1/build-cache/prune` | `docker.build.prune` | unused build cache |

All are POST-only, destructive approval, confirm literal `prune`
(case-insensitive; canonical `PRUNE` to dockerctl), 95s BFF budget, and return
`DockerPruneResult{deleted, space_reclaimed}`. The handler re-checks the literal
so a server with approvals disabled still refuses.

Tests: `TestPruneConfirmationsAndEndpoints`, `TestPruneRejectsWrongConfirm`,
`TestPruneVolumesWithoutAllHasNoFilters`, `TestAPIDockerPruneRoutes`,
`TestAPIDockerPruneConfirmAndMethod`, `TestDockerPruneRoutesForwarding`,
`TestDockerPruneRoutesRejectNonPost`, `TestDockerContainerPruneNeedsAllowAll`.

Real Docker: created volume/stopped container/unused network → each prune
removed exactly its object; cleanup verified.

### D11 / required 9 — uninstall `keep_data`

`protocol.DockerManageRequest.KeepData` is now `*bool`; `nil` means keep.
`dockerUninstallKeepData` applies that default in the agent; only explicit
`false` deletes `/var/lib/docker`. The agent request struct is also `*bool`.

Tests: `TestAPIDockerHostUninstallKeepDataDefault` (omitted/true/false).
UI note sent: keep an explicit boolean, default true, label "保留数据（默认）".

### D17 / required 12 — image/network/volume pagination

Agent `GET /v1/images`, `/v1/networks`, `/v1/volumes` now parse and forward
`query`, `limit`, `offset` (dockerctl already filters/pages). The BFF forwards
the query untouched.

Tests: `TestAPIDockerObjectListPaging` (all three actions + 422 on bad limit).

### Required 11 — blank container name

Two layers:
- BFF create rewrites a blank name to `sp-<12 lowercase hex>` before the
  allowlist check and approval hash;
- agent `dockerctl.NormalizeCreateSpec` generates the same shape if a direct
  agent caller omits it.

Tests: `TestDockerV1CreateAllowlist/blank_name_is_generated_and_checked`,
`TestAPIDockerCreateGeneratesBlankName`,
`TestNormalizeCreateSpecGeneratesBlankName`.

## 2. Verification

Go toolchain: `.toolchain/go` (go1.23.12), `GOROOT/GOPATH/GOCACHE/GOMODCACHE`
under `.toolchain`.

Targeted final run:

```bash
go test ./internal/api -run 'TestDockerV1|TestAgentCompose|TestAgentDockerImageWriteTimeouts|TestAgentDockerReadTimeouts|TestDockerPrune|TestDockerContainerPrune|TestAgentDockerImageSave' -count=1
# ok saopanel/internal/api 5.588s
go test ./internal/agentcore -run 'Prune|Compose|KeepData|Paging|CreateGenerates' -count=1
# ok saopanel/internal/agentcore 0.334s
go test ./internal/dockerctl -run 'LogsKeep|LogsRaw|CreateNetworkInvalidates|StartPortConflict|CreateRollbackKeeps|Prune' -count=1
# ok saopanel/internal/dockerctl 0.071s
go run ./internal/tools/lintarch
# lint-arch: 0 violation(s)
```

Full affected packages:

```bash
go test ./internal/dockerctl ./internal/agentcore ./internal/api ./internal/modules/docker ./internal/bff ./internal/config ./pkg/protocol -count=1
# ok dockerctl 0.132s
# ok agentcore 28.050s
# ok api 35.173s
# ok modules/docker 0.041s
# ok bff 6.744s
# ok config 0.028s
# ok protocol 0.002s
go build ./...
# BUILD_OK
```

Full repository `go test ./...`: only two pre-existing environment-related
failures outside this change:

- `internal/backup TestCreateAndStageRoundTrip`: expects mode `0640`, got
  `0600` (umask/staging environment; file not touched here).
- `internal/paneltls TestBadPrivateKeyPermissionsRejected`: test runs as root,
  so the ownership/permission rejection cannot trigger (file not touched here).

Flaky install test fix (test-only): `TestAPIDockerHostInstallStartsRealPlan` now
accepts a plan that completes before the assertion — 202, `Install != nil`,
`len(Steps) > 0`, `!Failed`, and `FinishedAt != 0` when `Running` is false.
Proved with `go test ./internal/agentcore -run TestAPIDockerHostInstallStartsRealPlan -count=50`
(`ok`, 0.041s) and a full `go test ./internal/agentcore -count=1` (`ok`, 24.982s).

Agent OpenAPI/route manifest: regenerated with `scripts/gen-openapi`
(`docs/design/agent-api.openapi.yaml`) and `TestRouteManifest*` passes.

### Real Docker targeted smoke

Temporary opt-in tests were added, run, then deleted; Docker left with only
`bridge/host/none`, no containers, no volumes, and the original
`saopanel:dev-review`, `alpine:3.20`, `busybox:1.36` images.

- 8000-line log: newest kept (`bytes=524285`, the 512 KiB cap; line 7999
  present, line 0 absent).
- network create → immediate list contains it.
- port conflict on 18099 → `docker_conflict` with the daemon's
  `port is already allocated`; rollback removed the half-created container.
- prune containers/volumes/networks against a real Engine → each deleted only
  the intended object.

No image build/pull, host uninstall, mirror write, or system prune was run.

## 3. Files changed (production + tests)

Production:

- `cmd/saopanel/serve.go` (Docker policy wiring)
- `internal/api/nodes_proxy.go`, `nodes_proxy_read.go` (gate + read budgets;
  write dispatch moved out for the lint file budget)
- `internal/api/nodes_docker.go` (enabled/allowlist on container writes)
- `internal/api/nodes_docker_policy.go` (new)
- `internal/api/nodes_docker_status.go` (new merged status)
- `internal/api/nodes_docker_prune.go` (new)
- `internal/api/nodes_compose.go`, `nodes_docker_images.go`,
  `nodes_docker_objects.go`, `nodes_docker_exports.go` (gates/budgets)
- `internal/agentcore/api_docker.go`, `api_docker_compose.go`,
  `api_docker_images.go`, `api_docker_lists.go` (new), `api_docker_objects.go`,
  `api_docker_prune.go` (new), `api_docker_exports.go`,
  `api_docker_host_uninstall.go`, `api_write_deadline.go` (new),
  `docker_tool.go`, `docker_compose.go`, `docker_compose_file.go`,
  `routes_manifest.go`
- `internal/dockerctl/logs.go`, `client.go`, `storage.go`, `errors.go`,
  `user_create.go`, `normalize_create.go`, `normalize.go`,
  `normalize_compose.go`, `prune_objects.go` (new)
- `internal/modules/docker/create.go`
- `pkg/protocol/docker.go`, `pkg/protocol/docker_compose.go`
- `docs/design/agent-api.openapi.yaml` (regenerated)

Tests added/updated: `internal/api/nodes_docker_policy_test.go`,
`internal/api/nodes_docker_budget_test.go`,
`internal/api/nodes_docker_images_test.go`, `nodes_inventory_test.go`;
`internal/agentcore/docker_compose_policy_test.go`,
`internal/agentcore/api_docker_prune_test.go`,
`internal/agentcore/api_docker_host_mirror_test.go`,
`internal/dockerctl/logs_prune_test.go`, `user_create_test.go`,
`host_config_test.go`.

`web/` was not edited by this agent. The UI agent received:
status shape/enabled, uninstall keep-data note, pagination params, compose
`up:false` + `started`, prune routes/confirmations, blank-name `sp-...` shape,
and the container-prune `allow_all` restriction.

## 4. Remaining / not done

1. **Terminal ticket allowlist** (`POST /api/v1/terminal/tickets` with a
   container target) still mints a ticket without the Docker allowlist. The
   task explicitly excluded terminal; this is the one known D1 bypass left.
2. **Container prune is all-or-nothing**: Docker's prune cannot express a name
   allowlist, so the BFF refuses it unless `allow_all_containers` is on.
   Volumes/networks/build cache are not container-scoped and remain available.
3. **Image save remains synchronous.** The budget is now 5m5s and the agent
   action 5m, but a multi-GB archive still holds one HTTP request; the audit's
   async start/status/download recommendation is not implemented.
4. **Compose policy is intentionally strict**: all `cap_add`/`devices` are
   refused and build contexts are limited to the project directory / panel
   roots. A legitimate compose file needing `/etc` or a capability now needs a
   documented exception; none was added.
5. **Not in the required list, left as-is**: D9 (missing image still reports
   `docker_container_not_found`), D12 (inspect ports), D13 (frontend
   idempotency keys), D14 (compose up on a stored zero-container project), D15
   (stats refresh cache), D16 (volume list `count` is page length), D19
   (network/health at create).
6. **Legacy `/api/docker` module** does not expose the new bulk prunes; the v1
   BFF/UI surface does.
7. **Web typecheck/lint was not run here** because `web/` is owned by the UI
   agent and its edits were in flight. Contract types were changed with the UI
   agent informed; the backend Go/OpenAPI contract is verified.
8. Remote-node Docker was not exercised; all real tests were local Engine
   (29.10.1 / API 1.57).

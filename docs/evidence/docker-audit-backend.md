# Docker backend audit — read-only evidence

Date: 2026-12-09
Repository: `/root/work/saopanel-git`
Auditor: `docker-audit-backend` (delegated subagent)
Mode: read-only. No production code, tests, git index or remote server touched. The only file added by this audit is this report.

## 1. Result at a glance

- **2 blockers**, 5 high, 7 medium, 5 low findings.
- The Docker engine path itself is functional: status/info/df, container create/start/stop/restart/rename/remove, logs, stats, image list/tag/save/download/pull/build, networks, volumes and compose all worked against a real Docker Engine.
- The largest problem is not the Engine client, it is the **panel policy surface**: the UI uses `/api/v1/*` routes that proxy straight to the agent, so `docker.enabled`, `docker.allowed_containers`, the admin-only module gate and the module's timeouts are not applied there.
- The second largest problem is **compose**: `save`, `apply` and `up` get the BFF's 5 s default budget. A real `compose up` with one non-local image took **6.84 s**, so the browser receives `504 upstream_timeout` while the agent keeps working.
- Long container logs are truncated at the **wrong end**: the newest lines are discarded, which is exactly what an operator opens the log view for.
- No global prune, no uninstall, no Docker restart and no remote node test was performed.

## 2. Environment and method

| Item | Value |
|---|---|
| Docker Engine | 29.10.1, API 1.57, overlayfs (`/var/lib/docker`), Debian 12 |
| Docker Compose | v5.8.1 (`/usr/bin/docker-compose` also present) |
| Images at start/end | `saopanel:dev-review`, `alpine:3.20`, `busybox:1.36` (unchanged) |
| Containers at start/end | none |
| Networks at start/end | `bridge`, `host`, `none` only |
| Volumes at start/end | none |
| Go | 1.23.12 from `.toolchain`, module cache reused |
| Remote nodes | not used (per instruction) |

Method:

1. Static review of `internal/modules/docker/*`, `internal/agentcore/docker_*`, `internal/dockerctl/*`, `internal/api/nodes_docker*`, `internal/api/nodes_compose.go`, `internal/api/nodes_terminal.go`, `pkg/protocol/docker*.go`, `pkg/agentapi/docker.go`, `internal/bff/*` and `web/src/api/docker.ts` plus the Docker views.
2. Real Docker tests. To keep the checkout clean, the source was copied to a throwaway `/tmp` tree and audit-only `_test.go` files were added **there**, never to this repository. The throwaway tree was deleted; no file from it remains.
3. The agent HTTP surface was driven in-process with the repository's existing test fixture (`newTestAPIServer` with `DisableApproval`), but with the **real** `dockerctl` client and the real socket. This exercises validation, routing, envelopes, timeouts and the Engine, not a fake daemon.
4. Panel BFF timeouts were exercised through the existing `internal/api` test fixture with a deliberately slow upstream, which reproduces the browser 504 exactly.
5. Existing repository tests were also run unchanged (see §7).

No image/volume prune was run. Every container, network, volume, tag and test image created by the audit was removed; final proof is in §8.

## 3. Findings

Severity meaning used here: **blocker** = feature or security control is unusable/bypassed on the normal path; **high** = daily operation fails silently or gives unusable feedback; **medium** = wrong state/error or a real workaround needed; **low** = cosmetic, robustness or documentation-level.

| ID | Severity | Area | Exact location | Reproduction (observed) | Expected |
|---|---|---|---|---|---|
| D1 | **blocker** | Policy bypass: `docker.enabled` + allowlist + terminal | `internal/modules/docker/agent.go:41-44`, `internal/api/nodes_proxy.go:19-23`, `internal/api/nodes_docker.go:91-94`, `web/src/api/docker.ts:730-743`, `internal/modules/docker/allowlist.go:18-36`, `internal/api/nodes_terminal.go:73` | The only Docker policy check on the v1 write path is `adminOK`; the read path has no role check at all. Module policy is enforced only by `Module.callAgent`. `getDockerStatus()` calls `/api/v1/docker/status` and unconditionally returns `enabled: true`; the agent's status handler never emits `docker_disabled` (grep confirms the code exists only in `internal/modules/docker`). With `docker.enabled: false`, the page, list, writes and container terminal still work through `/api/v1/*`. Allowlist is not consulted before minting v1 writes or terminal tickets. Static proof, no full panel binary run. | Every v1 Docker route must resolve the same policy as the module (enabled, allowlist, admin), or be unregistered when disabled; status must report module policy, not only daemon reachability. |
| D2 | **blocker** | Compose writes time out at 5 s | `internal/api/nodes_compose.go:88-96`, `internal/bff/agentclient.go:53`, `internal/dockerctl/errors.go:58` | Audit BFF test with an agent that answers after 5.5 s: `PUT /api/v1/compose/{p}` → **504** `upstream_timeout` at 5.0 s; same for `/apply`, `/up`. Real `compose up` with `hello-world:latest` (not local) took **6.84 s** at the agent, so any first start that needs a pull 504s in the browser. Agent budget is 20 s; the operation can even complete after the browser gave up. | Give compose save/apply/up a budget at least the agent's 20 s (and ideally an async start + status triple); retries must not start the stack twice. |
| D3 | **high** | Image save/remove/prune 5 s; save/load 20 s at agent | `internal/api/nodes_docker_exports.go:81-92`, `internal/api/nodes_docker_images.go:97-102`, `internal/dockerctl/errors.go:49-58`, `internal/agentcore/api_docker_exports.go:131-133` | BFF test: `POST /images/save`, `DELETE /images/{ref}`, `POST /images/prune` all 504 at 5.0 s when the agent needs 5.5 s. Container stop (control) returns 200 with its 25 s budget. Agent `image.save` / `image.load` fall into the 20 s default branch; a multi-GB `docker save`/`load` cannot finish in 20 s. Raw `docker save` of the 173 MB local image produced a 58 MB tar in 1.37 s, so this is size-proportional, not a small constant. | Save should use a long/async budget; remove/prune should use the 90 s agent budget. Load should be async or use a size-derived budget, not 20 s. |
| D4 | **high** | Long logs keep the wrong end | `internal/dockerctl/client.go:226-231`, `internal/dockerctl/logs.go:40-48` | Container printed 8000 lines (`tail=5000`). Response: `bytes=505465 truncated=true`, contains `log-line-3000`, does **not** contain `log-line-7999`. `readCapped` keeps `raw[:limit]`, i.e. the oldest bytes of the requested tail, and discards the newest. | Keep the newest bytes after demux (or cap per-line from the end). The newest lines are the ones an operator needs. |
| D5 | **high** | Compose policy bypass | `internal/agentcore/docker_compose_file.go:55-75` | `validateComposeFile` rejects `privileged`, `network_mode/pid/ipc/userns=host` and the literal string `/var/run/docker.sock`, but **accepts**: `/var/run:/hostrun` (parent of the socket), `/etc:/hostetc:ro`, `cap_add: [SYS_ADMIN]`, `devices: [/dev/kvm]`, `build.context: /`. Verified by direct unit test. Container create, by contrast, restricts host binds to the panel's `www` and `data` roots (`internal/dockerctl/user_create.go:270-297`). | Apply the same bind-root allowlist and refuse capabilities/devices/build contexts outside the panel tree, or document compose as an intentional full-host escape hatch. Admin-only reduces the blast radius, not the inconsistency. |
| D6 | **high** | Port conflict mapped to generic 502, daemon reason dropped | `internal/dockerctl/client.go:249-258`, `internal/dockerctl/user_create.go:254-259` | Second container publishing host port 18080 returned **502 `docker_error`**, message `容器 ... 已创建但启动失败，已回滚：Docker 操作失败`. Docker's own explanation (`Bind for 0.0.0.0:18080 failed: port is already allocated`) is not in the response because `httpErrorFor` only appends detail for 400/409, and Docker returns 500 for a start-time port conflict. Rollback itself worked (no orphan container). | Surface the daemon message; map this case to `docker_conflict`/409 (or a dedicated port-conflict code) so the user can change the port. |
| D7 | **high** | Read RBAC: any authenticated session can read Docker | `internal/api/nodes_file_gate.go:11-15`, `internal/api/nodes_proxy.go:81-83`, `internal/modules/docker/http.go:40-50` | `fileReadAllowed` returns `true` for every kind except `files`; `handleAgentRead` never calls `adminOK`. Therefore any logged-in operator/viewer can `GET /api/v1/containers`, `/containers/{id}` (inspect), `/logs`, `/images`, `/networks`, `/volumes`, `/compose`, `/compose/{p}/file`, and `/docker/host`. The module path (`/api/docker/*`) is admin-only, so the same data is protected on one surface and open on the one the UI uses. | Require admin (or an explicit per-user Docker read permission) on the v1 Docker read kinds, and honour the container allowlist for logs/inspect. |
| D8 | **medium** | Network list cache not invalidated on create | `internal/dockerctl/storage.go:149-172`, `internal/dockerctl/cache.go:134-138` | Create network → immediate `GET /v1/networks` returns `count=3`, new network missing; after 3.5 s `count=4`. An immediate `DELETE` after create fails with `docker_container_not_found` (`未找到该 Docker 网络`) because `RemoveNetwork` resolves from the same stale cache. Observed when the audit cleanup tried to delete the just-created network. | Call `invalidateNetworkCache()` after `CreateNetwork` (and after any create/remove path). |
| D9 | **medium** | Missing image on create reported as missing container | `internal/dockerctl/containers_create.go:66`, `internal/dockerctl/client.go:260-261` | Create with `image: spaudit-does-not-exist:1` → **404 `docker_container_not_found`**, message `Docker 对象不存在`. The user is told the container is missing, not the image. | Map `No such image` to `docker_image_not_found` and keep the daemon detail. |
| D10 | **medium** | Compose "save only" actually starts the project | `web/src/views/docker/components/ComposeEditorModal.vue:62-72`, `:127`, `internal/agentcore/docker_tool.go:281-282`, `internal/agentcore/docker_compose.go:53-75` | The "仅保存" button calls `submit(false)`, but `submit` always calls `saveCompose`, and the agent always calls `Save(..., true)`, which runs `docker compose up -d`. The toast then says `已保存 ...，尚未启动`. There is no save-only wire action. Static proof; real compose save did start `spauditcomp-app-1`. | Add a save-only action (or a `start:false` field) and only run `up -d` from "保存并启动". |
| D11 | **medium** | Async pull/push have no timeout; one hung registry blocks the slot forever | `internal/agentcore/docker_pull.go:54`, `internal/agentcore/docker_push.go:50` | Both start with `context.WithCancel(context.Background())` and no deadline. A healthy `hello-world:latest` pull took 9.82 s; a registry that stalls would keep `state.Running` and the single slot until the operator cancels or the agent restarts. | Add a bounded overall timeout (and/or idle timeout), expose it, and free the slot on cancel/timeout. Build already has `buildTimeout=30m`. |
| D12 | **medium** | Inspect returns no published ports | `internal/dockerctl/containers.go:164-201` | List row had `ports=[{0.0.0.0 80 18080 tcp} {:: 80 18080 tcp}]`; `GET /containers/{id}` returned `ports=[]`. `projectInspect` never fills `DockerContainer.Ports`. `ContainerInspectModal.vue:83-88` works around it by keeping the list row's ports. | Fill ports from `NetworkSettings.Ports` in the inspect projection so the detail is self-contained. |
| D13 | **medium** | Docker mutations carry no idempotency key | `web/src/api/docker.ts:1137` (only uploads), `internal/api/nodes_docker.go:66-72`, `internal/agentcore/api_idem.go:21` | The frontend sets `Idempotency-Key` only for image uploads/file uploads. Docker create/start/stop/remove/save/compose requests do not. Combined with D2/D3 a user retry after a 504 re-runs the operation (a second export file, a second compose up, a second destructive click). Agent dedupe is opt-in on the header, so it cannot help. | Send one key per user action and reuse it on retry; ensure the BFF forwards it (it is already whitelisted). |
| D14 | **medium** | Compose "up" fails for a stored project with zero containers | `internal/dockerctl/compose.go:92-100`, `web/src/views/docker/components/DockerComposeTab.vue:217-219` | `ComposeAction` finds a project only through container labels; a panel-managed stored file with no containers is listed by `stored()` but `findComposeProject` returns nil → `docker_compose_not_found`. The UI shows "启动项目（up）" for every project. | Fall back to the stored file and run `compose up -d` (or hide the button / use apply). |
| D15 | **low** | Stats "刷新" returns the same cached sample for 60 s | `internal/agentcore/docker_tool.go:20`, `:312`, `web/src/views/docker/components/ContainerStatsModal.vue:67-68` | Two consecutive `GET /stats` returned identical `read_at` (`15:40:19.601068745` twice). The modal says it is a snapshot with a 60 s cache, but the Refresh button cannot bypass the cache. | Add an explicit refresh/no-cache parameter or a short stream; do not label a no-op button "刷新". |
| D16 | **low** | Volume page `count` is page length, not total | `internal/dockerctl/storage.go:77-92` | With `limit>0`, `Count=len(out.Volumes)`; container/image/network pages set `Count=total`. The UI happens to use `total`, so impact is limited to other clients. | Make `Count` the total in every list shape, or document the difference. |
| D17 | **low** | UI never pages images/networks/volumes | `web/src/api/docker.ts:588-592`, `web/src/views/docker/usePagedList.ts` | `queryFilter` forwards only `q`; `limit/offset` are dropped even though the agent supports them. Every refresh loads the full list; `has_more` is always false. Fine for this host, slow for hundreds of images/volumes. | Forward `limit/offset` (or drop the unused paging UI). |
| D18 | **low** | Uninstall API defaults to deleting `/var/lib/docker` if the field is omitted | `pkg/protocol/docker.go:116`, `internal/agentcore/docker_tool.go:176-177`, `internal/agentcore/docker_host_uninstall.go:46-47` | `KeepData` is a plain `bool` with `omitempty`; an API caller that sends only `{"confirm":"UNINSTALL DOCKER"}` gets `keep_data=false` and the plan removes the data directory. The bundled UI sends `true` by default (`DockerUninstallCard.vue:31`), so only non-UI callers are exposed. | Default to keep-data unless `keep_data:false` is explicit; or require the field. |
| D19 | **low** | Create vocabulary cannot attach a network or set health/resources | `pkg/protocol/docker.go:123-131`, `internal/dockerctl/containers_create.go:84-125` | Create has no `network`, `healthcheck` or resource-limit field. Networks can be created in the UI but no panel-created container can join one; health checks are only available to the app installer's `ContainerSpec`. | Add a bounded network/health field (and at least an "attach existing container" action) if the Networks tab is meant to be useful. |

### 3.1 Detailed evidence for the blockers

#### D1 — panel policy is not on the path the UI uses

The module is explicit that it is the policy owner:

- `internal/modules/docker/module.go:13-17`: the module "refuses every management call until docker.enabled is true".
- `internal/modules/docker/agent.go:41-44`: `callAgent` returns `docker_disabled` when the module is off.
- `internal/modules/docker/allowlist.go:18-36`: writes resolve a name and check `allowed_containers`.

The UI, however, does not use `/api/docker/*` for the main page. `web/src/api/docker.ts` documents that status, containers, images, networks, volumes, compose, host and terminal use `/api/v1/*`. `getDockerStatus()` calls `/api/v1/docker/status` and hard-codes `enabled: true`:

```ts
const runtime = await v1<DockerRuntimeStatus>('/api/v1/docker/status', {}, READ_TIMEOUT_MS)
return { enabled: true, available: true, ... }
```

On the BFF side, `docker` is just another read kind (`internal/api/nodes_proxy.go:19-23`). The read handler does not call `adminOK` for non-file kinds (`internal/api/nodes_file_gate.go:11-15`). The write handler calls only `adminOK` (`internal/api/nodes_docker.go:91-94`). Nothing in `internal/api` imports or consults the Docker module, its `Enabled` flag or `AllowedContainers`.

The agent has no allowlist either: `dockerctl` accepts any name; `internal/agentcore/api_docker.go` routes straight to `dockerManager.Do`. Grep for `CodeDockerDisabled` shows only module files plus one agent error-mapping switch; the agent status handler never returns it (`internal/agentcore/api_docker.go:170-175`).

Consequences:

1. `docker.enabled: false` does not hide or disable the page. The only visible symptom would require the agent to return `docker_disabled`, which it never does.
2. `docker.allowed_containers` is not enforced for any v1 start/stop/restart/rename/remove, logs, stats, inspect or terminal ticket. The legacy module routes still enforce it, so behaviour depends on which UI path is used.
3. The container terminal ticket route is admin-only but mints a ticket for any `target`; `internal/modules/terminal/ticket.go:49-56` assumes the docker module already authorized the name. The v1 route bypasses that module call.

Expected: one policy resolver used by both surfaces, or make the module the only Docker HTTP surface (route v1 through it). At minimum, disable v1 Docker kinds when `docker.enabled` is false and check the allowlist for v1 writes/reads/terminal.

#### D2 — real compose up outlives the panel budget

`internal/api/nodes_compose.go:88-96` builds a `bff.ProxyRequest` without a `Timeout`. `bff.DefaultTimeout` is 5 s (`internal/bff/agentclient.go:53`). The agent's compose save runs `compose up -d` synchronously (`internal/agentcore/docker_compose.go:75`), with a 10-minute internal CLI timeout, but the action context is 20 s (`internal/dockerctl/errors.go:58`).

Observed with a real Engine and a non-local image:

```
COMPOSE up non-local image dur=6.838941477s err=<nil>
output="Image hello-world:latest Pulling ... Pulled
Network spauditslow_default Creating ...
Container spauditslow-app-1 Started"
```

BFF reproduction with a 5.5 s upstream:

```
compose save  status=504 elapsed=5.005s body={"code":"upstream_timeout",...}
compose apply status=504 elapsed=5.002s
compose up    status=504 elapsed=5.000s
container stop (control) status=200 elapsed=5.501s
```

The container stop route has a deliberate 25 s budget and a regression test (`internal/api/nodes_docker_timeout_test.go:11-75`); compose was not given the same treatment. The user sees a timeout, retries, and may start a second stack or leave the first one half-created.

#### D3 — image export/import budget is not size-aware

`handleAgentDockerImageSave` uses the default 5 s (`internal/api/nodes_docker_exports.go:81-92`). `handleAgentImagesWrite` gives only pull a custom budget; tag/remove/prune keep 0 (`internal/api/nodes_docker_images.go:97-102`). The agent's `Timeout` table gives save/load the 20 s default and remove/prune 90 s (`internal/dockerctl/errors.go:43-59`). The agent HTTP server additionally has a 30 s `WriteTimeout` (`internal/agentcore/api_server.go:210-213`), so even the 20 s agent budget is not the only ceiling for a large image.

Audit BFF results (5.5 s upstream): save/remove/prune all 504. A 173 MB image produced a 58 MB save in 1.37 s with the CLI; a 1–4 GB image cannot fit 5 s and likely cannot fit 20 s.

Expected: save/load should be asynchronous (start + status + download), with remove/prune using the same 90 s budget as the agent. If synchronous is kept, derive the budget from image size or set a documented large constant.

#### D4 — long logs lose the newest lines

`readCapped` reads `limit+1` bytes and returns `raw[:limit]` (`internal/dockerctl/client.go:226-231`). `Logs` requests the last `tail` lines from Docker, so the response is already "newest tail"; cutting its head off keeps the oldest part of that tail. A second cap after demux repeats the same mistake (`internal/dockerctl/logs.go:40-48`).

Observed with an 8000-line container and `tail=5000`:

```
LOGS bytes=505465 truncated=true
head="log-line-3000-0123456789..."
line 3000 present=true, line 7999 present=false
```

The UI shows the `已截断` tag, but not which side was lost, so a user reading the last lines sees older output and may not realize the newest failure line is gone.

Expected: after demux, if the result exceeds the cap, keep the **last** cap bytes (and preferably cut at a line boundary), or cap by line count before transferring.

#### D5 — compose accepts what container create refuses

`checkComposeService` only refuses `privileged`, host namespaces and the literal string `/var/run/docker.sock` (`internal/agentcore/docker_compose_file.go:55-75`). Audit test results:

```
privileged: rejected
host network: rejected
docker.sock literal: rejected
parent /var/run: ACCEPTED
host /etc bind: ACCEPTED
cap_add SYS_ADMIN: ACCEPTED
device /dev/kvm: ACCEPTED
build context /: ACCEPTED
pid host: rejected
```

A compose file with `volumes: ["/var/run:/hostrun"]` reaches the Docker socket through the parent directory and bypasses the literal guard. This contradicts the file's own comment ("Compose is a power feature, not a way to bypass the rules the container form already enforces") and `CreateUserContainer`'s `checkHostBind` root restriction (`internal/dockerctl/user_create.go:270-297`).

Expected: share the bind-root/refusal policy between compose and create, at least for host paths and capabilities; otherwise state clearly that compose is a full-host escape hatch (and consider not exposing it to less-trusted admins).

#### D6 — port conflicts become an opaque 502

Docker returns HTTP 500 for `failed to start container ... port is already allocated`. `httpErrorFor` only appends the daemon message for 400/409 (`internal/dockerctl/client.go:249-258`), and `CreateUserContainer` wraps the start error with its own rollback text (`internal/dockerctl/user_create.go:254-259`). Observed:

```
CONFLICT port status=502 code=docker_error
msg="容器 spaudit-port-... 已创建但启动失败，已回滚：Docker 操作失败"
```

The rollback is good; the diagnosis is missing. Port collisions are one of the two most common create failures (the other is name collision, which is correctly 409 with detail).

Expected: keep the daemon message for 5xx caused by container start (or specifically map "port is already allocated"), and return `docker_conflict`/409 so the UI can suggest changing the host port.

#### D7 — Docker reads are not administrator-only on v1

`fileReadAllowed` deliberately gates only `files`; every other kind returns true (`internal/api/nodes_file_gate.go:11-15`). `handleAgentRead` has no role check (`internal/api/nodes_proxy.go:81-83`). The module path uses `dockerAdmin` for every route (`internal/modules/docker/http.go:40-50`), and writes on v1 use `adminOK`, but reads do not.

This exposes, to any authenticated session: all container names/images/states, inspect (mounts, networks, user, PID, exit code), container logs (often containing credentials), image list, network and volume names/mountpoints, compose project files (environment blocks with passwords), and `/api/v1/docker/host` (daemon config path and engine info). `web/src/api/docker.ts:877-881`, `:975-981`, `:1277-1283`, `:1340-1343` shows the UI uses these reads.

Expected: require admin on the Docker read kinds (as the module already does), or introduce an explicit Docker read permission and apply it consistently, including the allowlist for logs/inspect.

## 4. Working (verified against real Docker)

| Capability | Evidence |
|---|---|
| Engine status / info / system df | `STATUS version=29.10.1 api=1.57 images=3`; `ENGINE driver=overlayfs root=/var/lib/docker ... df=true df_err=""` |
| Container create with image/name/env/port/named volume/restart | 201, `started=true`; inspect showed `restart=unless-stopped`, volume mount `/data`, list showed published `18080→80/tcp`; inspect body did not contain `AUDIT=1` (env not leaked) |
| List after create | New container visible immediately (container cache invalidated on create) |
| Start / stop / restart | All 200; duplicate start and duplicate stop also 200 (Docker 304 treated as success) |
| Rename | 200, `spaudit-web-... -> spaudit-renamed-...` |
| Remove confirmation | Missing confirm → 422 `需要输入名称确认`; wrong confirm → 422; running without force → 409 with daemon detail; `force=1` → 200; named volume survived |
| Name conflict | 409 `docker_conflict`, daemon detail preserved |
| Bind outside panel roots | 422 `挂载源 /etc 不在面板目录（www、data）内` |
| Logs basic tail + cap | 505,465 bytes, `truncated=true`; cap enforced at 512 KiB (but see D4) |
| Stats sample | `pids=1`, memory/network/block counters populated; second read identical within 60 s (see D15) |
| Images list/tag/save/download/remove confirm | List `count=3`; tag created `spaudit/tagged:1`; save produced a tar and download returned 200 `application/x-tar` with exact bytes; wrong confirm 422 |
| Async pull | `hello-world:latest` done in 9.82 s; nonexistent reference failed with `docker_image_not_found`/“not found”, not a hang |
| Build | Real `docker build` through the agent: `done=true`, image ID returned, 1.6 s for a small context; concurrent build rejected 409; cancel produced `canceled=true` |
| Networks | Create 200; duplicate 409 with daemon detail; remove 200 |
| Volumes | Create 200; in-use remove 409 with “volume is in use”; remove after container removal 200 |
| Compose | Save/list/file/logs/down/up/remove all 200 against real Compose v5.8.1; local image up 0.66 s; non-local image 6.84 s (D2) |
| Offline socket | `docker_unavailable` / “Docker daemon 不可用，请检查 socket 和权限” |
| Terminal ticket/WS | Existing tests pass: single-use ticket, session/IP binding, WS frame bridge, real host shell; container terminal stream/exit-code tests pass. Not exercised end-to-end against a real container in this audit. |

## 5. Broken / unverified

Broken (confirmed, details above): D1, D2, D3, D4, D5, D6, D7, D8, D9, D10, D11, D12, D13, D14.

Unverified by design or by environment:

| Item | Why |
|---|---|
| Registry mirror apply (`PUT /v1/docker/host/mirror`) | It writes `/etc/docker/daemon.json`, restarts Docker and can stop containers without a restart policy. Instruction says read-only; only the pure merge/parse functions and the UI wiring were reviewed. |
| Engine uninstall (`POST /v1/docker/host/uninstall`) | Destructive; static review only (`docker_host_uninstall.go`). The plan stops containers, disables/stops the service, purges packages, deletes fixed CLI paths and optionally `/var/lib/docker`; rollback tries to start the service again. |
| Container terminal against a real container | The ticket route, module gate and WS bridge are unit-tested; no real `docker exec` over a browser WS was run. |
| Disabled-module behaviour with a full panel binary | The bypass is proven by code paths; no panel was started with `docker.enabled:false`. |
| Multi-node / remote node Docker | No remote server was used. `internal/modules/docker/module.go` notes v1 picks the most recently active node, not an operator-selected node; that was not exercised. |
| Approval-token end-to-end | Existing BFF/agent tests cover mint/verify/consume; the real audit fixture uses `DisableApproval`. |
| Large image (>1 GB) save/load | Only a 173 MB image was available; timing is extrapolated from the size-proportional operation and the fixed 5 s/20 s budgets. |
| Long log **follow** (stream) | No Docker log follow endpoint exists; only the snapshot route was tested. |
| Pull/push against an authenticated private registry | No credentials/registry available; push code reviewed statically only. |

## 6. Daily-use gaps vs Docker Desktop / Portainer basics

These are product gaps, not necessarily bugs, but they matter for daily operation:

1. **No live log follow.** Only a snapshot with manual refresh; Portainer/Desktop tail continuously. D4 makes the snapshot lose the newest lines.
2. **No container edit/recreate.** Ports, env, binds, restart policy and image cannot be changed after create; the only path is remove + recreate.
3. **No network attach at create or later.** The Networks tab can create a bridge network, but `DockerCreateSpec` has no network field and there is no connect/disconnect action. New networks are effectively unusable from the panel (D19).
4. **No health check or resource limits** in the admin create form (the installer's internal `ContainerSpec` supports health; the UI vocabulary does not).
5. **No container pause/unpause**, no “duplicate”, no “export container filesystem”, no “commit”.
6. **No image search / registry browse**, no pull-by-digest UI, no build-from-URL; build requires an uploaded `.tar.gz` context.
7. **No compose scale/restart/pull**; compose logs are a snapshot, and "up" on a zero-container stored project fails (D14).
8. **No volume browse/backup**, no volume prune; only named-volume create/remove.
9. **Only dangling-image prune**, no build-cache prune or system prune (possibly intentional safety).
10. **Docker page is effectively single-node**: the module picks the most recently active node; there is no node selector on the Docker page.
11. **Read access is inconsistent**: operators/viewers can read everything on v1 but the module page is admin-only (D7); there is no read-only Docker role.
12. **No real-time events/health stream**; status is polled.

## 7. Commands and test evidence

All Go commands used the supplied toolchain:

```bash
export PATH=$PWD/.toolchain/go/bin:$PATH
export GOROOT=$PWD/.toolchain/go
export GOPATH=$PWD/.toolchain/gopath
export GOCACHE=$PWD/.toolchain/gocache
export GOMODCACHE=$PWD/.toolchain/gopath/pkg/mod
export GOPROXY=https://goproxy.cn,direct
```

Existing repository tests (repo unchanged):

```bash
go test ./internal/dockerctl ./internal/modules/docker -count=1
# ok saopanel/internal/dockerctl 0.090s
# ok saopanel/internal/modules/docker 0.026s

go test ./internal/api -run 'Docker|Compose|Image' -count=1
# ok saopanel/internal/api 6.027s

go test ./internal/modules/terminal -run 'ContainerTicket|Ticket' -count=1 -v
# PASS: dials container, needs container, cwd, admin-only single-use, expiry/IP binding

go test ./internal/agentcore -run 'TestTerminalWS|TestContainerTerminal' -count=1 -v
# PASS: ticket routing, one-time ticket, cwd, frame bridge, error frame, real shell,
#       container stream/exit code, bad shell/missing wiring
```

Audit-only real-Docker tests (run in a throwaway `/tmp` copy, never committed):

| Test | Result | Key output |
|---|---|---|
| `TestAuditRealDockerDailyOps` | PASS 57.0 s | Full container/network/volume/image/compose sequence; details in §4 |
| `TestAuditRealDockerOffline` | PASS | `code=docker_unavailable` |
| `TestAuditRealBuildAndPull` | PASS 43.1 s | Build 1.6 s, concurrent build conflict, cancel, pull 9.82 s, missing pull fails cleanly |
| `TestAuditComposeUpNonLocalImageDuration` | PASS 7.2 s | `dur=6.838941477s`, `err=nil`, container started |
| `TestAuditComposePolicyBypass` | PASS | Accepted `/var/run`, `/etc`, `cap_add`, `devices`, `build.context:/`; rejected privileged/host-net/docker.sock-literal |
| `TestAuditDockerSlowRoutesTimeout` | PASS (expected failures logged) | compose save/apply/up and image save/remove/prune → 504 at 5.0 s; container stop control → 200 at 5.5 s |

Reproduction commands for the main findings:

```bash
# D4: long log
# container prints 8000 lines; GET /v1/containers/{id}/logs?tail=5000
# -> bytes=505465 truncated=true, line 3000 present, line 7999 absent

# D6: port conflict
# create two containers publishing 18080:80/tcp
# -> second: 502 docker_error "已创建但启动失败，已回滚：Docker 操作失败"

# D8: network cache
# POST /v1/networks then GET /v1/networks immediately -> new name absent
# sleep 3.5s then GET -> present

# D9: missing image
# POST /v1/containers {"image":"spaudit-does-not-exist:1"}
# -> 404 docker_container_not_found "Docker 对象不存在"
```

## 8. Docker cleanup proof

Final state after all tests (the host had only `bridge`, `host`, `none` and the three original images before the audit):

```
$ docker ps -a --format '{{.ID}} {{.Names}} {{.Image}} {{.Status}}'
(no output)

$ docker network ls --format '{{.ID}} {{.Name}} {{.Driver}}'
50442308e8ea bridge bridge
67c58080f826 host host
d1fbbbd6e3d9 none null

$ docker volume ls --format '{{.Name}} {{.Driver}}'
(no output)

$ docker images --format '{{.Repository}}:{{.Tag}} {{.ID}} {{.Size}}'
saopanel:dev-review 341216f0161c 173MB
alpine:3.20 d9e853e87e55 12.2MB
busybox:1.36 73aaf090f3d8 6.76MB

$ docker compose ls
NAME STATUS CONFIG FILES
(empty)
```

Resources created and removed by the audit:

- Containers: `spaudit-web-*`, `spaudit-renamed-*`, `spaudit-port-*` (create failed and rolled back), `spauditcomp-app-1` (compose), plus compose/port probes. All force-removed.
- Networks: one `spaudit-net-*` per run; removed. One transient network from the first failed harness run was removed manually with `docker network rm spaudit-net-153752.650978`; later runs removed their own networks.
- Volumes: `spaudit-vol-*`; in-use conflict was verified, then removed after the container was gone.
- Images: `spaudit/tagged:1`, `spaudit/build:1`, `spaudit/build:2/3` (canceled), `hello-world:latest`; all removed.
- Export tars: written under the throwaway test root (`state/images/exports`) and removed with `t.TempDir()`. No tar was written into the repository.
- No `docker system prune`, `docker image prune`, `docker volume prune` or `docker network prune` was run. No Docker service restart or uninstall was run.

## 9. Repository hygiene

- Production code and tests: **unchanged**.
- Git: no `git add`, no `git commit`, no checkout/reset.
- The worktree already contained a large pre-existing uncommitted change set (1616 porcelain entries) before this audit; none of it was created or reverted here.
- The only new file is `docs/evidence/docker-audit-backend.md`.
- Audit harness files existed only under `/tmp/docker-audit-*` and were deleted after each run; they are not part of the repository.

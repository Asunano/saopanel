# Docker UI/UX and daily-workflow audit

- Date: 2026-12-09
- Scope: `web/src/views/docker/**`, `web/src/api/docker.ts`, Docker tabs/components,
  web test contracts, and source-level backend contract checks.
- Mode: read-only audit. No production code or tests were changed, no build was run,
  no Docker daemon operation (install/uninstall/remove/prune) was executed.
- Limit: no live Docker daemon or browser E2E was available for this pass. Findings
  are source-level; responsive behavior was checked in the `matchMedia`/CSS code,
  not on a physical phone.

## Verdict

**One blocker was found:** the Compose editor's “仅保存” action is not implemented —
both buttons start the project. The page is otherwise broadly functional and the
destructive paths are unusually well guarded. Five additional high-impact issues
include an advertised create path that always fails, a pull dialog that cannot
retry, a Compose edit path that can overwrite a project after a failed read, and a
first-run mirror/install race.

Severity counts: **blocker 1, high 5, medium 12, low 10**.

## Verification (commands run)

```bash
cd web
pnpm typecheck          # vue-tsc --noEmit, exit 0
pnpm lint               # lint-web: 0 violation(s), exit 0
node --test scripts/*.test.mjs
# tests 313, pass 313, fail 0, duration ~8.6 s, exit 0
```

No `pnpm build` was run, per scope. No Go tests were run (not needed beyond web for
this audit); backend claims below come from source inspection.

## Findings — blocker

| ID | Area | Finding | Evidence (exact) | Expected / repro |
| --- | --- | --- | --- | --- |
| H2 | Compose editor | “仅保存” saves **and starts** the project. Both editor buttons call the same `saveCompose`, and the backend always runs `up -d`, so save-only is not achievable from the UI. | UI: `web/src/views/docker/components/ComposeEditorModal.vue:62-71` (single `saveCompose` call; `start` only changes the toast), `:127-129` (两个按钮). API: `web/src/api/docker.ts:1347-1351` has no `start` flag. Backend contract: `internal/agentcore/api_docker_compose.go:27` (“save also starts the project”), `:212-225`; `internal/agentcore/docker_tool.go:282` hard-codes `Save(..., true)`. The underlying `Save` supports `start=false` at `internal/agentcore/docker_compose.go:72-75`, but the HTTP layer never passes it. | **Repro:** edit an existing project, click “仅保存”. The toast says “已保存…尚未启动”, but containers are created/recreated and started. There is no UI path that writes the file without starting it. **Expected:** expose the backend's `start` flag or a separate save route; the save-only button must not call `up -d`. This can cause an unplanned deployment. |

## Findings — high

| ID | Area | Finding | Evidence (exact) | Expected / repro |
| --- | --- | --- | --- | --- |
| H1 | Containers / create | The UI promises an auto-generated name when the name is blank, but the v1 create route rejects a blank name. The generator exists only in the legacy module path, which the web page no longer uses. | UI: `web/src/views/docker/components/DockerCreateEntry.vue:84` (blank name is sent as `undefined`), `:134-142` (label/extra and placeholder `可留空`; “留空时面板会生成 sp-xxxx”). Type: `web/src/api/docker.ts:422-424`. Backend: `internal/agentcore/api_docker_create.go:64-67` normalizes before dispatch; `internal/dockerctl/normalize_create.go:13-17`; `internal/dockerctl/user_create.go:47-49`; `internal/dockerctl/normalize.go:270-273` returns “容器 id 或名称不能为空”. Generator only at `internal/modules/docker/create.go:24-30`. | **Repro:** create a container with the name field blank and any valid local image. Request omits `name`, backend returns 422 `docker_container_invalid` (“容器 id 或名称不能为空”); no `sp-xxxx` is generated. **Expected:** generate the name in the v1 path (or client-side), or mark the field required and validate before submit. This is high, not a blocker: the advertised default path fails, but typing a name works. |
| H3 | Images / pull | After a failed or canceled pull, the pull dialog cannot start another pull. It stays on the failed/canceled progress view until a full page reload. | UI: `web/src/views/docker/components/DockerImagesTab.vue:103-119` only calls `resetPull()` when `status.done`; `:121-125` `openPull()` resumes but never resets a finished failure. `web/src/views/docker/useImagePull.ts:74-91` `resume()` returns early when not running; `reset()` is never called on open. Modal: `web/src/views/docker/components/ImagePullModal.vue:88-115` shows the progress branch for `running`, `done`, or `finished`, and only the form is in the `v-else` at `:117`. | **Repro:** pull a nonexistent image → “失败”; close; click “拉取镜像” again → same failure progress, no reference input, only “关闭”. Cancel a pull → same stuck state. **Expected:** reset on open when no pull is running, or add “重新拉取”. |
| H4 | Compose editor | If loading an existing project's file fails, the editor leaves the new-project template in the textarea and keeps Save enabled. Clicking save can overwrite the existing compose file with the template and start it. | UI: `web/src/views/docker/components/ComposeEditorModal.vue:47-60` sets `yaml.value = TEMPLATE` before the fetch; the `catch` only records the error; `:28` `canSave` ignores `error`; `:98` error title is incorrectly “保存失败”; `:127-130` buttons remain enabled. | **Repro:** open “编辑文件” for a stored project while `getComposeFile` fails (agent offline, transient error). The textarea shows `services: web: image: nginx:alpine…`; “仅保存/保存并启动” are enabled. Clicking either overwrites the real file and runs `up -d`. **Expected:** for an existing project, keep Save disabled after a read failure (and do not seed the template), or require an explicit “start from template” choice. |
| H5 | First-run / mirror | A registry mirror saved in Settings immediately before install is not used by the Host install card: the two components hold independent host snapshots, so the install request can omit the mirror. | Page mounts both cards while disabled/unavailable: `web/src/views/docker/index.vue:185-186`, `:234-235`. Host card owns its own `host`: `web/src/views/docker/components/DockerHostPanel.vue:23-43` (`installMirror` computed from local `host`), `:70-83` (load), `:102` (`installDocker(..., installMirror.value)`). Settings owns another: `web/src/views/docker/components/DockerSettingsTab.vue:12-27`; saving happens in `DockerMirrorSettings.vue:82-92`. No refresh event or shared state connects them. | **Repro:** fresh host with no mirrors; open the Docker page in disabled/unavailable state; save a mirror in “镜像源与代理”; without pressing Refresh in the Host card, click “安装 Docker”. The install body has no `registry_mirrors`, so the daemon's first start is unmirrored. **Expected:** lift host state, refresh the Host card on mirror save, or pass the saved mirror explicitly to install. |
| H6 | Containers / cleanup | There is no bulk cleanup for containers, volumes, networks, or build cache. Only dangling images can be pruned. | Container toolbar has search/filter/create/refresh only: `web/src/views/docker/components/DockerContainersTab.vue:196-217`; table has no selection column: `web/src/views/docker/components/ContainerTable.vue:29-41`. The only cleanup entry is `web/src/views/docker/components/DockerImagesTab.vue:170` + `:136-159`. Backend route list exposes only image prune: `internal/agentcore/routes_manifest.go:238`; no container/volume/network prune route exists. | **Repro:** with many stopped containers or unused volumes, the user can only delete one at a time by typing its name. **Expected:** multi-select + “remove stopped”, volume prune, build-cache prune, or at minimum a documented, safe “cleanup” flow. This is a capability gap, not polish; it needs backend endpoints. |

## Findings — medium

| ID | Area | Finding | Evidence (exact) | Expected / repro |
| --- | --- | --- | --- | --- |
| M1 | Containers / list | “运行中 N” counts only the loaded page, not all containers. The list is paged at 50, so the count is wrong on hosts with more than one page. | `web/src/views/docker/components/DockerContainersTab.vue:94-96` filters `containers.value` (loaded rows) and renders it at `:200`; page size at `web/src/views/docker/useContainerList.ts:8`. | **Repro:** 100 containers, first page has 10 running. Header says “运行中 10” even if 40 run overall. **Expected:** use `status.containers_running` (already loaded by the page) or label the number “本页运行中”. |
| M2 | Containers / lifecycle | While one container action is in flight, lifecycle clicks on other rows are silently ignored. Other rows stay visually enabled; only the acting row shows loading. | `web/src/views/docker/components/DockerContainersTab.vue:105-107` returns on `busyId`; row loading only for the matching id: `web/src/views/docker/components/ContainerTable.vue:145,154`; cards: `ContainerCard.vue:91-107`. | **Repro:** click start on a slow container, then quickly click start on another. No request and no toast; the second click looks broken. **Expected:** disable all lifecycle buttons while busy, or queue/scope per container. |
| M3 | Networks / cross-tab freshness | Creating or deleting a network does not refresh the network badge; host state is also duplicated across three components, so saves in one are stale in another. | Badge reads `networkCount` from the overview only: `web/src/views/docker/index.vue:86-96`. `DockerNetworksTab.vue:81-122` reloads its own list but has no `emit('changed')` or `defineEmits`. Overview's `EngineCard` fetches host independently (`DockerEngineCard.vue:50-63`), as do Settings and Host. | **Repro:** create a network; the “网络” tab badge does not change. Save a mirror; the Overview engine card still shows the old mirror list until its manual refresh. **Expected:** network tab emits `changed` to update the badge; one host snapshot or an explicit refresh event shared by the three cards. |
| M4 | Settings / mirror | Saving a mirror restarts Docker (interrupting all containers) on one click, with no confirmation. | Button: `web/src/views/docker/components/DockerMirrorSettings.vue:164-171`; backend restart/verify/rollback: `internal/agentcore/docker_host_mirror.go:86-137`, `:128-135`. API: `web/src/api/docker.ts:673-679`. | **Repro:** click “保存并应用” on a host running production containers. Docker restarts immediately. **Expected:** typed confirmation or an explicit “restart Docker” acknowledgement; at least a modal naming the containers affected. |
| M5 | Images / build | A build cannot be reattached after the dialog closes. Closing stops local polling; reopening resets the form, while the agent build may still be running. | `web/src/views/docker/components/ImageBuildEntry.vue:55-58` resets on open; `:130-132` stops polling on close; `getBuildStatus` is only polled after a new submit (`:65-84`, `:101-108`). | **Repro:** start a build, close the dialog or navigate away, reopen “构建镜像” → blank form; the agent may still be building; a second submit can conflict. **Expected:** resume `getBuildStatus()` on open, as the pull dialog does. |
| M6 | Images / push | Push polling has no unmount cleanup; a started interval survives route changes and keeps calling `getPushStatus`. | `web/src/views/docker/components/ImageRowMenu.vue:101-106` (stop helper), `:137-139` (interval), no `onBeforeUnmount` in the file. Contrast: `useImagePull.ts:93` and `DockerHostPanel.vue:114-117`. | **Repro:** start a push, navigate to another page. The interval keeps polling every second until the agent finishes; if it never finishes, it polls indefinitely. **Expected:** clear the interval on unmount/close. |
| M7 | Containers / logs+stats | Logs are one-shot only (no follow, no timestamps, no auto-refresh); stats are a single cached snapshot, not live. These are backend-limited, but the UI also offers no refresh cadence or follow control. | Logs UI: `web/src/views/docker/components/ContainerLogsModal.vue:21-25`, `:77-83`; backend: `internal/dockerctl/logs.go:18-36` (`timestamps: 0` at `:33`); `internal/agentcore/docker_compose.go:128` says “never follows”. Stats UI: `ContainerStatsModal.vue:28-45`, `:67` (“一次 Docker stats 快照”). | **Repro:** watch a busy container's logs; the modal never appends. Refresh stats manually; the agent cache can return the same values for up to 60 s. **Expected:** daily workflow needs follow/auto-scroll and a stats polling toggle; this needs backend support (`follow`/`stream`). |
| M8 | Container contract coverage | Inspect shows ports, mounts, networks, restart policy and commands, but **not environment variables**; create has no network selection and no CPU/memory/resource limits. This is partly deliberate (safe projection / closed create spec), but it is a capability gap versus daily Docker management. | Inspect rows: `web/src/views/docker/components/ContainerInspectModal.vue:43-67`; explicit note at `:179` (“环境变量不会被读取或显示”). Backend detail has no `Env`: `pkg/protocol/docker_container.go:60-73`. Create fields: `DockerCreateEntry.vue:125-183`; closed spec: `pkg/protocol/docker.go:123-131` (no networks/HostConfig). | **Repro:** troubleshoot a container with a wrong env var; the UI cannot show it. Create two containers on a custom network or cap memory; the UI cannot express either. **Expected:** at least a redacted env view, network picker, and resource-limit fields; otherwise state explicitly that these are out of scope. |
| M9 | Compose editor | Unsaved YAML is discarded with no confirmation when the user clicks 取消, the mask, or closes the modal. | `web/src/views/docker/components/ComposeEditorModal.vue:91` (`@cancel` closes immediately), `:125-127` (取消), no dirty tracking anywhere. | **Repro:** paste a long compose document, click 取消 → content is gone. **Expected:** confirm discard when the editor is dirty, or autosave a draft. |
| M10 | Lists / pagination affordance | Image, network and volume lists advertise “加载更多”, but the API drops `limit`/`offset`; the backend handlers only read `query`. The controls are therefore dead and the full list is always fetched. | API: `web/src/api/docker.ts:586-591` (“not paged yet … not forwarded”); UI call with limit: `web/src/views/docker/usePagedList.ts:36-42`; dead control: `DockerImagesTab.vue:254-260`, `DockerNetworksTab.vue:230-236`, `DockerVolumesTab.vue:210-216`. Backend handlers ignore paging: `internal/agentcore/api_docker_images.go:181-208`; lower layer does support it: `internal/dockerctl/pages.go:47-84`. | **Repro:** host with >50 images: all rows are fetched on first load; “加载更多” never appears. **Expected:** forward `limit`/`offset` (and parse them in the handlers) or remove the dead control and state the lists are unpaged. |
| M11 | First-run / daemon down | When Docker is installed but the daemon is down, the only action is a text instruction (`systemctl enable --now docker`); there is no “start service”/“restart daemon” button. | `web/src/views/docker/components/DockerHostPanel.vue:194-204`. No backend host start/restart route exists in `internal/agentcore/routes_manifest.go:210-213` (status/install/mirror/uninstall only). | **Repro:** daemon stopped; the page explains the command but cannot recover from the UI. **Expected:** a fixed agent plan action to start/enable the service, or clearly mark it as host-only manual recovery. |
| M12 | Tests / contract coverage | The suite passes, but it does not test the high-impact behaviors above. Several assertions are string-presence checks that a broken conditional UI still satisfies. | `web/scripts/docker-ui.test.mjs:198-214` checks create field names but not omitted `name`; `:473-495` says “four URL-backed tabs” while the page has seven tabs (`web/src/views/docker/index.vue:33-41`) and asserts only five; `:606-638` accepts “加载更多” strings without behavior; no tests for compose save-only, pull reset, compose read-failure, install mirror, network badge, build resume, or push cleanup. | **Repro:** H1-H5 all pass the current suite. **Expected:** add behavior/component tests and a create test with `name` omitted; extend the tab assertion to all seven keys. |

## Findings — low / polish

| ID | Area | Finding | Evidence (exact) | Expected / repro |
| --- | --- | --- | --- | --- |
| L1 | Compose / loading | Initial Compose load renders a blank project area (no skeleton/spinner in the body). Only the toolbar refresh button shows loading. | `web/src/views/docker/components/DockerComposeTab.vue:186-194`: the empty state requires `!loading`; otherwise the empty `.projects` div renders. Loading state only at `:28`, `:160`. | **Repro:** open the Compose tab on a slow agent; blank space until the list arrives. **Expected:** skeleton or “正在读取项目…”. |
| L2 | Compose logs | Logs from the previous project remain visible if the next project's log request fails; `truncated` is also stale. | `web/src/views/docker/components/ComposeLogsModal.vue:23-35`: neither `logs` nor `truncated` is cleared before/after `load()`; error leaves old content. | **Repro:** open project A logs successfully, close, open project B while its logs fail → B's title over A's log text. **Expected:** clear on open/load and show the error alone. |
| L3 | Settings / mirror | Save is enabled even when `daemon.json` is known to be unparsable, although the alert says saving will be refused. | `web/src/views/docker/components/DockerMirrorSettings.vue:46` (`canSave` ignores `host.daemon_config_error`), alert at `:115-117`, button at `:165`. | **Repro:** malformed `daemon.json`; the warning appears but “保存并应用” is clickable and fails with a predictable error. **Expected:** disable Save until the file is fixed, or offer a repair path. |
| L4 | Errors / consistency | Many modal failures are reported twice: inline alert plus toast. The repo convention says keep one surface when the dialog stays open. | Examples: `DockerNetworksTab.vue:91-94`, `DockerVolumesTab.vue:101-104`, `ImageRowMenu.vue:93-96`, `ContainerRenameModal.vue:51-54`, `DockerMirrorSettings.vue:93-96`. | **Repro:** fail a network create → inline “创建失败” and a toast with the same text. **Expected:** inline only while the dialog stays open; toast only for row/page actions. |
| L5 | Images / row actions | Delete is tied to the first repo tag only; an image with several tags has no tag chooser. The export modal is dead code (`exportVisible` is never set true). | `web/src/views/docker/format.ts:101-103` (`repo_tags[0]`); delete uses that reference at `ImageRowMenu.vue:178-193`; `exportVisible` declared at `:37` but never opened; modal at `:296-306` is unreachable; export runs immediately at `:155-176`. | **Repro:** image tagged `app:1` and `app:latest`; delete dialog only offers `app:1`; there is no export progress dialog. **Expected:** choose the tag to delete; remove the dead modal or wire it. |
| L6 | Accessibility | Scrollable log panes have no explicit focusability or focus style; hidden file input has no visible focus treatment; async progress/log updates have no `aria-live`. | `ContainerLogsModal.vue:102-106` (`pre` with overflow, no tabindex/focus style); `ImageLoadEntry.vue:107-110` (opacity-0 file input inside label); pull/build progress updates at `ImagePullModal.vue:88-107`, `ImageBuildEntry.vue:164-169` have no live region. | **Repro:** keyboard-only user relies on browser default for scrolling long logs (not consistent across browsers) and cannot see focus on “选择归档并导入”; screen reader does not announce pull percentage. **Expected:** `tabindex="0"` plus a focus-visible style on log panes, focus-visible style on the picker, and `aria-live="polite"` on progress/status text. |
| L7 | Settings / information | Engine info and `system df` live only on Overview; the Settings tab has mirror and uninstall but no engine facts or reclaimable-space summary. | `web/src/views/docker/components/DockerSettingsTab.vue:32-39`; `DockerOverviewTab.vue:100`; `DockerEngineCard.vue:20-46`. | **Repro:** user opens Settings to manage the engine and cannot see version/driver/df without going back to Overview. **Expected:** move or repeat the engine card in Settings, or link to it. |
| L8 | Networks / empty state | Empty network state offers “刷新”, not “创建网络”, although the copy says a network can be created. | `web/src/views/docker/components/DockerNetworksTab.vue:183-191`. | **Repro:** clear search returns no rows → CTA only refreshes. **Expected:** primary CTA “创建网络” when the daemon truly has no networks; “清除搜索” when filtered. |
| L9 | Compose / terminology | “启动项目（up）” and “停止项目（down）” are member start/stop, not Docker CLI `compose up/down`; standard `down` removes containers/networks, this one does not. | `web/src/views/docker/components/DockerComposeTab.vue:55-67` descriptions, `:213-229` buttons; backend semantics at `internal/agentcore/api_docker_compose.go:17-22` (label-level member actions; no rewrite/remove). | **Repro:** user expects `down` to remove project containers; it only stops running members. **Expected:** label “启动已停止成员 / 停止运行中成员”, or add a real compose down action distinct from project deletion. |
| L10 | Docs / test titles | Test title and source comments are stale: “four URL-backed tabs” vs seven; “image verbs stay legacy” while tag/pull/push/save are v1; frontend map says six Docker tabs. | `web/scripts/docker-ui.test.mjs:473`, `:33-35`; `web/src/views/docker/index.vue:33-41` (seven); `docs/design/frontend-ui-map.md:186` (six). | **Repro:** a developer trusts the title/comment and misses volumes/settings coverage. **Expected:** update titles/comments and assert all seven tab keys. |

## What works (verified from source)

### Page shell, access, first-run

- Route-backed tabs (`?tab=`) for overview, containers, images, networks, volumes,
  compose, settings; invalid values fall back to overview; tab changes scroll to top:
  `web/src/views/docker/index.vue:33-41`, `:54-100`.
- Admin-only gate; non-admin makes no Docker request and sees an explanatory warning:
  `index.vue:58-66`, `:116-126`, `:171-175`.
- Disabled / daemon-unavailable / available states are distinct, with reason tags,
  panel.yaml/env-variable instructions, host card and settings card:
  `index.vue:176-235`.
- Host provisioning: facts (installed/daemon/version/compose/socket/package manager),
  fixed install plan steps with per-step output, 2 s polling, typed install confirmation
  (UI phrase “安装 Docker”, wire token “install”), and install-time mirror forwarding
  when the card's host snapshot is current:
  `DockerHostPanel.vue:20-117`, `:120-241`.
- Access settings: enable switch, allow-all typed confirmation, allowlist textarea,
  save requires panel restart, saves only the docker section:
  `DockerAccessSettings.vue:93-128`, `:153-203`.
- Mirror settings: arrays and proxy fields, daemon.json merge, backup, restart,
  verify, rollback messaging, and “not installed yet” behavior:
  `DockerMirrorSettings.vue:69-99`, `:102-173`; `internal/agentcore/docker_host_mirror.go:86-137`.
- Uninstall: keep-/var/lib/docker switch, typed “UNINSTALL DOCKER”, step results,
  rolled-back/data-removed indicators:
  `DockerUninstallCard.vue:29-74`, `:94-169`.

### Containers

- List with server-side search, `all`/`running`/`stopped` filter, 50-row append-only
  pagination, loading/error/empty states, persisted table/card view:
  `DockerContainersTab.vue:35-84`, `:196-285`; `useContainerList.ts:8-76`.
- Table priority columns on ≤720 px, card grid single-column on phones, managed-app
  origin badge, health/restart count, ports, Compose project/service:
  `ContainerTable.vue:29-65`, `:90-162`; `ContainerCard.vue:35-111`;
  `DockerContainersTab.vue:359-371`.
- Create with explicit name: image, ports, env, binds, restart policy, command;
  closed vocabulary (no privileged/host-network/HostConfig), create-and-start with
  rollback on start failure:
  `DockerCreateEntry.vue:31-101`, `:125-187`; backend `internal/dockerctl/user_create.go:230-263`.
- Start/stop/restart (restart in the More sheet), row-scoped loading, success/error
  toasts, list reload: `DockerContainersTab.vue:105-119`, `:164-172`;
  `ContainerMoreModal.vue:69-97`.
- Remove: typed full name, force switch, remove anonymous volumes switch, in-dialog
  error, retry: `DockerContainersTab.vue:98-103`, `:174-192`, `:303-316`;
  `DockerConfirmModal.vue:41-65`, `:88-133`.
- Inspect: ID/image/state/health/restart/PID/exit/times/ports/Compose/working dir/
  managed origin, network tags, mounts table, entrypoint+cmd; safe projection notice:
  `ContainerInspectModal.vue:43-67`, `:106-185`.
- Logs: tail choices 100/200/500/1000, refresh, truncation and byte count,
  403 allowlist explanation: `ContainerLogsModal.vue:21-66`, `:77-115`.
- Stats: CPU, memory/limit/percent, PIDs, network, block IO, sample time, 403
  explanation: `ContainerStatsModal.vue:28-55`, `:66-131`.
- Terminal: one-use ticket, shell choice (sh/bash/ash), connect/disconnect, session
  limits, focused keyboard input, container-scoped warning:
  `ContainerTerminalModal.vue:17-89`, `:91-146`; ticket route
  `web/src/api/docker.ts:701-725`.
- Rename: inline validation, managed-container warning, typed backend refusal:
  `ContainerRenameModal.vue:23-57`, `:60-87`.

### Images

- List/search, tags, short ID, size, created time, container count, empty-state CTA:
  `DockerImagesTab.vue:33-50`, `:68-85`, `:196-261`.
- Pull: async start/status/cancel, progress (phase, percent, layers, bytes), resume
  while a pull is already running, success auto-close/reload: `useImagePull.ts:15-94`;
  `ImagePullModal.vue:15-141` (failure-retry bug is H3).
- Build: `.tar.gz` context upload with progress/cancel, tag + Dockerfile fields,
  polled build log, cancel, output/image id, error: `ImageBuildEntry.vue:20-132`,
  `:135-194`.
- Load: archive upload/import, 4 GiB guidance, upload cancel, import result/output,
  in-dialog errors: `ImageLoadEntry.vue:16-79`, `:82-113`.
- Save/export: export tar, automatic download link, result hint; export URL never
  exposes the node path: `ImageRowMenu.vue:155-176`; `web/src/api/docker.ts:1023-1040`.
- Tag: source→target, validation, in-dialog error: `ImageRowMenu.vue:59-99`, `:218-237`.
- Push: target + optional credentials, async progress, cancel, error, no credential
  persistence: `ImageRowMenu.vue:131-153`, `:239-293`.
- Remove: typed full reference, force, in-dialog error/retry; prune dangling only with
  typed `PRUNE` and reclaimed-space toast: `ImageRowMenu.vue:178-193`, `:308-329`;
  `DockerImagesTab.vue:136-159`, `:273-282`.

### Networks / volumes / Compose

- Networks: list/search, bridge create with name validation, delete typed by network
  name, attached containers, internal/attachable flags, empty/loading/error,
  phone columns: `DockerNetworksTab.vue:27-44`, `:46-63`, `:75-122`, `:142-283`.
- Volumes: list/search, local-volume create, destructive delete with typed name and
  force switch, mountpoint, empty/loading/error, phone columns:
  `DockerVolumesTab.vue:29-46`, `:48-73`, `:85-132`, `:144-265`.
- Compose: list/search, panel-managed vs label-discovered projects, member status,
  working dir/config files, create/edit, logs, member start/stop with typed project
  confirmation, project delete with typed name and optional volumes, mobile action
  layout: `DockerComposeTab.vue:46-143`, `:146-277`; `ComposeRemoveModal.vue:20-85`;
  `ComposeLogsModal.vue:16-59`.
- Engine info/df: version/API/driver/root/container/image/volume/network counts and
  system-df sizes/reclaimable, mirror list, error/empty messaging:
  `DockerEngineCard.vue:20-121`.

### Errors, confirmations, a11y, mobile

- `describeDockerError` maps the stable backend codes to actionable Chinese hints,
  including allowlist, daemon down, compose, confirm and timeout:
  `web/src/api/docker.ts:604-640`.
- Typed confirmation is used for container/image/network/volume/compose/uninstall/
  allow-all, with disabled submit until the exact token matches:
  `DockerConfirmModal.vue:48-64`, `UiTypedConfirm.vue:23-33`; call sites above.
- 403s inside logs/stats explicitly explain `docker.allowed_containers`:
  `ContainerLogsModal.vue:85-94`, `ContainerStatsModal.vue:71-80`.
- Tablist arrow/Home/End navigation, roving tabindex, URL-backed tabs:
  `web/src/components/ui/UiPageTabs.vue:83-108`; Docker tab labels
  `index.vue:238-241`.
- View toggle exposes `aria-pressed`; status uses text+color, not color alone:
  `ContainerViewToggle.vue:7-23`; `DockerStatusBar.vue:20-43`.
- Modal geometry is viewport-capped (including mobile safe-area bottom), body scrolls,
  footer stays reachable: `web/src/components/ui/UiModal.vue:39-78`.
- Core mobile layout: 720 px switch to priority columns, single-column cards,
  wrapped toolbars, full-width compose actions, capped modals:
  `ContainerTable.vue:43-57`, `DockerContainersTab.vue:359-371`,
  `DockerImagesTab.vue:82-96`, `DockerComposeTab.vue:370-379`.

## Missing capabilities vs polish-only

| Classification | Item | Why it matters |
| --- | --- | --- |
| Capability gap | Bulk cleanup: stopped containers, unused volumes, build cache, networks | Daily Docker maintenance expects prune/multi-select. Only image prune exists (H6); needs backend routes. |
| Capability gap | Container pause/unpause, resource limits (CPU/mem), env inspection/editing | Common troubleshooting/operations. Backend create spec is deliberately closed and inspect intentionally omits env (M8). |
| Capability gap | Logs follow/auto-scroll/timestamps; live stats | Daily log watching and load debugging. Backend explicitly does not follow (`logs.go`, `docker_compose.go:128`) (M7). |
| Capability gap | Network inspect/connect/disconnect; non-bridge drivers | UI can create/remove bridge only. Backend rejects non-bridge by design (`dockerctl/storage.go:149-156`), so this is a product decision, not a UI oversight. |
| Capability gap | Volume browse/backup/prune | Only create/delete. No mountpoint browsing or unused-volume cleanup. |
| Capability gap | Build from server path/Git/URL; registry login persistence | Build requires a browser-uploaded `.tar.gz`; push takes per-call credentials. Fine as a constrained design, but not daily parity. |
| Capability gap | Compose service-level actions/logs; real `compose down` retaining the file | Only project-wide member up/down and project delete. Wording is also misleading (L9). |
| Capability gap | Start/enable Docker service when installed-but-down | Only manual `systemctl` instructions (M11). |
| Blocker | Compose “仅保存” does not save-only | H2; backend already has `start=false` internally but no HTTP path. |
| Contract bug | Blank container name cannot auto-generate | H1; v1 route lost the legacy generator. |
| Polish-only | Compose/settings loading skeletons | L1, L7. |
| Polish-only | Cross-tab stale counts/host data | M3. |
| Polish-only | Duplicate inline+toast errors | L4. |
| Polish-only | Dead “加载更多” controls | M10. |
| Polish-only | Dead export modal / first-tag-only delete | L5. |
| Polish-only | Empty-state CTA wording | L8. |
| Polish-only | Unsaved YAML discard confirmation | M9. |
| Polish-only | Log pane focus / file-picker focus / `aria-live` | L6. |
| Polish-only | Stale test titles and frontend-map counts | L10. |

## Test-contract assessment

Current result: **313/313 pass**, so there is no red test. The problem is coverage
shape, not a failing assertion.

- `web/scripts/docker-ui.test.mjs` is almost entirely source-string matching. It can
  prove a route or a literal exists, but it cannot prove a branch is reachable or a
  dialog can be reopened. H3 (pull stuck), H4 (template overwrite), M5 (build resume)
  and M6 (push timer) are invisible to it.
- The create test (`:198-214`) asserts the seven field names exist; it never posts a
  spec with `name` omitted, so H1 passes.
- The tab test title says “four URL-backed tabs” (`:473`) while the page defines seven
  (`index.vue:33-41`) and the test asserts only five keys. Volumes/settings can be
  removed without a failure.
- The pagination test (`:606-638`) asserts the string “加载更多” exists; it does not
  assert `has_more` can ever be true, so the dead controls pass.
- There are no tests for: install-time mirror after a settings save, network badge
  refresh, compose save-only semantics, compose read-failure guard, pull retry,
  build resume, push interval cleanup, or the page-local running count.
- The comment at `:33-35` (“image verbs stay legacy”) is stale; pull/tag/push/save are
  v1 now. This is documentation drift, but it can mislead the next contract edit.

Recommended test additions (not implemented in this audit):

1. Create spec with `name` omitted → expect either generated `sp-*` or an explicit
   required-field error; align UI copy.
2. Compose editor: assert “仅保存” sends a save-only signal (or remove the button).
3. Pull: fail/cancel then reopen → form is available again.
4. Compose edit: `getComposeFile` rejection → save disabled, no template overwrite.
5. Host: save mirror then install without reload → install request includes the mirror.
6. Network create/delete → badge refresh event.
7. Push/build: unmount/close → polling stops/resumes correctly.
8. Docker tab test: assert all seven keys and the volumes/settings panels.

## Not run / residual risk

- No live `docker` command, install, uninstall, remove or prune was executed.
- No browser/Playwright run; 720 px conclusions come from `matchMedia` and CSS.
- No backend Go test run in this pass; backend statements are source-level and point
  at the exact handlers/normalizers.
- The main residual risk is that the static tests will continue to pass while the
  conditional UI regressions above remain. Browser-level tests for the Compose editor,
  pull dialog and create dialog would cover most of the high-severity items.

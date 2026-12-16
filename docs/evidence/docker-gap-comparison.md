# Docker management — reference UI vs saopanel, gap comparison

- Date: 2026-12-10
- Agent: `docker-gap-analysis` (delegated, read-only)
- Reference: `docs/evidence/docker-reference-analysis.md` (verbatim transcription of
  `.tmp-refs/01-overview.png` … `09-settings.png`)
- Current implementation: `/root/work/saopanel-git` working tree (Docker work of
  2026-12-09/10 included: `docs/evidence/docker-daily-acceptance.md`,
  `docker-logs-follow.md`, `docker-audit-*.md`)
- Mode: **analysis only**. No code, test, config, migration or git index was modified; no Docker
  command (including any destructive or prune) was run. The only file written is this document.

## 0. Method and limits

1. Read the reference analysis in full, then re-read three screenshots directly with
   `read_image` to confirm the load-bearing claims:
   - `01-overview.png` — 6 stat cards (`容器数量 8 占用空间20.7MB` … `镜像仓库数量 1`), then a
     `容器列表` card wall with per-card `CPU使用率` / `内存使用情况` bars.
   - `03-online-images.png` — curated catalog table `镜像名 / Start数 / 来源 / 描述/说明 / 操作`
     with `创建容器 │ 简介 │ 拉取`, pager `1…18`, `共 175 条`.
   - `05-compose.png` — master pane (project list + `添加容器编排` / `编排模板` / search +
     `批量删除`), detail pane with `停止/重启/更新镜像/重建/备份/删除`, `容器列表`
     (`终端` / `日志` per member), dark `编排日志` pane, `配置文件`
     (`docker-compose文件内容` / `跳转目录` tabs, line-numbered editor, `.env` editor, `保存`).
   The other six screenshots are taken from the reference analysis transcription; the vision API
   (`vision_glance`) returned 429/502 during this run, so no additional OCR was produced, and
   nothing below depends on a label that was not already transcribed there.
2. Walked the implementation: `web/src/views/docker/**` (41 files), `web/src/api/docker.ts`,
   `internal/modules/docker/**`, `internal/dockerctl/**`, `internal/agentcore/{docker*,api_docker*}`,
   `internal/api/nodes_docker*`, `pkg/protocol/docker*.go`,
   `internal/agentcore/routes_manifest.go` (Docker block), and the four Docker evidence docs.
3. Status vocabulary used below:
   - **present** — the capability exists and is reachable from the Docker page.
   - **partial** — it exists but is weaker/different in a way that changes daily use (fewer fields,
     different affordance, reachable only indirectly).
   - **missing** — no UI path and no API route.

## 1. Verdict

The saopanel Docker page is **functionally ahead of the reference on safety and on the hard
container paths** (typed confirmation, allowlist/policy, logs follow/SSE, build/pull/push progress,
prune for all four object kinds, host install/uninstall) and **behind on the presentation layer the
reference is built around**: the catalog/registry pages, the volume/network metadata columns, the
compose master–detail workspace, and three daemon-lifecycle settings.

Nothing is a functional blocker: every operation an operator needs to keep existing containers
running is reachable. The gaps that matter for daily stable use are
(1) **no daemon start/stop/restart from the UI**, (2) **no "update image" action for a compose
project**, and, on private-registry hosts, (3) **no registry management**.

Counts over the 96 matrix rows in §2 (deduplicated capabilities): **present 19, partial 30,
missing 27**, **18 marked `(extra)`** where saopanel has a capability the reference does not show,
and **2 marked `—`** as reference-only by design. §6 lists 9 further reference-only chrome items
that are not Docker features at all.

## 2. Feature matrix

Legend: `P` = present, `Pa` = partial, `M` = missing, `—` = reference-only, no saopanel
equivalent by design (§6.1).

### 2.1 Shell and navigation

| # | Reference behaviour | saopanel | Evidence |
|---|---|---|---|
| S1 | Single horizontal tab strip, 11 labels, active = green text + underline | `P` — `UiPageTabs` with 7 keys, URL-backed (`?tab=`), arrow/Home/End keys, roving tabindex | `web/src/views/docker/index.vue:32-40`, `:266-306`; `web/src/components/ui/UiPageTabs.vue:83-108` |
| S2 | Tabs: 总览 / 容器 / 线上镜像 / 本地镜像 / 容器编排 / 网络 / 存储卷 / 仓库 / 设置 | `Pa` — 7 tabs: 总览 / 容器 / 镜像 / 网络 / 存储卷 / Compose / 设置. Online vs local images are one tab; no 仓库 tab | `index.vue:32-40` |
| S3 | Tab badges are absent in the reference | `P` (extra) — counts on 容器/镜像/网络/Compose tabs | `index.vue:90-99` |
| S4 | `企业版` badge, `需求反馈`, `>>使用帮助`, gear “list settings” | `—` (n/a) — reference chrome, not a Docker capability; saopanel has its own shell (§6.1) | — |
| S5 | No page title; toolbar is the first element | `Pa` — `PageHeader title="容器"` + description above tabs, then per-tab toolbars | `index.vue:163-172` |
| S6 | Single daemon, no node selector | `Pa` — page shows `节点 <node_id>` but has no selector; the backend picks the most recently active node | `DockerStatusBar.vue:34`; `internal/modules/docker/module.go` note (see `docker-audit-backend.md` §5) |

### 2.2 `总览` — overview

| # | Reference behaviour | saopanel | Evidence |
|---|---|---|---|
| O1 | 6 stat cards: 容器 / 编排 / 镜像 / 网络 / 存储卷 / 镜像仓库 | `Pa` — 6 KPI cards but a different set: 容器 / 运行中 / 已停止 / 镜像 / 网络 / Compose. No 存储卷 count card, no 仓库 count card | `DockerOverviewTab.vue:32-75` |
| O2 | Per-card storage footprint (`占用空间20.7MB` / `1.67GB` / `7.329MB`) | `Pa` — footprint exists only as one aggregate `system df` block on the engine card (镜像/容器层/卷/构建缓存/合计/可回收), not per KPI card | `DockerEngineCard.vue:35-46`, `:100-110` |
| O3 | Collapsible `资源概览` (︿) | `M` — static section | `DockerOverviewTab.vue:113-142` |
| O4 | KPI cards are not clickable | `P` (extra) — each card navigates to its tab | `DockerOverviewTab.vue:126-140` |
| O5 | Container wall: 6 cards/row, live `CPU使用率 %` + `内存 used/limit` bars per container | `M` — `最近容器` is an 8-row list (state/name/image/created), no CPU, no memory, no bars | `DockerRecentContainers.vue:21`, `:46-67` |
| O6 | Status dot per card | `P` — `StatusTag dot` per row | `DockerRecentContainers.vue:54-58` |
| O7 | Overview filter `全部` + search `搜索容器名称或镜像名` + manual refresh | `M` — overview has no filter, no search, no refresh; recent list loads once on mount | `DockerRecentContainers.vue:31`, `:35-45` |
| O8 | Engine facts/`system df` are not on the reference overview (they appear nowhere visible) | `P` (extra) — `Docker Engine 信息` card: Server/API/存储驱动/Root/容器/镜像/卷/网络 + df + mirrors | `DockerEngineCard.vue:20-46`, `:93-120` |
| O9 | Cross-page counts are real aggregates | `P` — status endpoint supplies them; network count is corrected by the networks tab | `index.vue:138-141`, `DockerOverviewTab.vue:77-102` |

### 2.3 `容器` — container list

| # | Reference behaviour | saopanel | Evidence |
|---|---|---|---|
| C1 | Table: 容器名 / 容器ID / 状态▾ / 镜像 / 端口(主机-->容器) / 操作 | `Pa` — table: 容器(name+shortID) / 镜像 / 状态 / 端口 / Compose / 操作. Compose column added; no separate ID column | `ContainerTable.vue:29-41` |
| C2 | Full 64-char ID in a hover tooltip | `M` — short ID rendered with no `title` | `ContainerTable.vue:93-97` |
| C3 | Status column carries a `▾` dropdown/sort caret | `Pa` — status is a static tag + health tag + restart count; state changes are buttons (start/stop) and the More sheet | `ContainerTable.vue:104-124`, `:145-176` |
| C4 | Port mappings as light-green pills, multiple per row | `Pa` — mappings rendered as stacked `<code>` lines (`127.0.0.1:8080:80`), no pill styling; avoids the reference's overflow defect | `ContainerTable.vue:126-132`; `format.ts` `portsText` |
| C5 | Row actions `管理 │ 终端 │ 删除 │ 更多 ▾` | `Pa` — row: `停止/启动` + `日志` + `更多`; `终端`/`删除`/`重启`/`重命名`/`资源占用`/`查看详情` live inside the More sheet | `ContainerTable.vue:145-176`; `ContainerMoreModal.vue:74-110` |
| C6 | Toolbar: 创建容器 / 日志管理 / 清理容器 / 安全检测 / 需求反馈 / 帮助 + search + gear | `Pa` — search + state filter + table/card toggle + 新建容器 + 清理已停止 + 刷新. No 日志管理, no 安全检测 | `DockerContainersTab.vue:205-234` |
| C7 | Search across name / ID / image | `P` — placeholder `搜索名称、镜像或 Compose`, server-side `query` | `DockerContainersTab.vue:211-216`; `api/docker.ts:622-630` |
| C8 | State filter only on the overview (`全部`) | `P` (extra) — `全部/运行中/已停止` on the containers tab | `DockerContainersTab.vue:217-219`, `:65-69` |
| C9 | Card view exists only on the overview | `P` (extra) — table/card toggle persisted in `localStorage`, single-column on ≤720 px | `DockerContainersTab.vue:44-70`; `ContainerViewToggle.vue` |
| C10 | Leading checkbox column + `请选择批量操作` + `批量操作` footer bar | `M` — no row selection anywhere in `web/src/views/docker/**`; the only bulk action is prune | grep: no `checkbox`/`selection` match under `views/docker`; `DockerContainersTab.vue:221-233` |
| C11 | Create container dialog (not captured) | `P` — 镜像 / 容器名(可留空, panel generates `sp-<12hex>`) / 端口 / 环境变量 / 挂载 / 重启策略 / 覆盖命令 | `DockerCreateEntry.vue:125-183`; blank-name generation verified in `docker-daily-acceptance.md` §3.4 |
| C12 | — (no evidence of network attach or limits) | `M` (shared gap) — create has no network picker, no CPU/mem limits, no healthcheck; closed spec | `pkg/protocol/docker.go:140-148`; `DockerCreateEntry.vue:125-183` |
| C13 | Logs: `日志管理` page entry + per-row `日志` | `Pa` — per-container logs modal with follow/SSE/timestamps/pause/download (stronger than the reference's static pane), but no cross-container log view | `ContainerLogsModal.vue`; `useContainerLogs.ts:1-60`; `api/docker.ts:904-920` |
| C14 | `安全检测` button | `M` — no scan route, no UI | `routes_manifest.go:207-266` (no such route) |
| C15 | `清理容器` (bulk prune) | `P` — typed `PRUNE`, refuses unless `allow_all_containers` | `DockerPruneEntry.vue`; `api/docker.ts:994-996`; `docker-daily-acceptance.md` §3.5 |
| C16 | Pagination `10条/页 / 共 N 条 / 前往 n 页` | `Pa` — append-style `加载更多` at 50 rows, `已加载 x / 共 y`; no numbered pager, no page size | `useContainerList.ts:8`; `DockerContainersTab.vue:206-207` |

### 2.4 `线上镜像` — online image catalog

| # | Reference behaviour | saopanel | Evidence |
|---|---|---|---|
| I1 | Curated catalog with `镜像名 / Start数 / 来源 / 描述`, 175 records | `M` — no catalog route, no index data, no UI. Only free-text pull by exact reference | no `/api/v1/docker/*catalog*` or Hub search route in `routes_manifest.go:207-266`; grep for `hub.docker`/`catalog` in `web/src` and `internal` returns only unrelated modules |
| I2 | `搜索` split-button with a source/scope caret | `M` | — |
| I3 | Per-row `创建容器` / `简介` / `拉取` | `M` — creating from an image is only possible from the containers tab (type the image name), not from an image row | `ImageRowMenu.vue:208-211` (tag/push/export/delete only) |
| I4 | Large-range pager with ellipsis | `M` | — |

### 2.5 `本地镜像` — local images

| # | Reference behaviour | saopanel | Evidence |
|---|---|---|---|
| L1 | Table: ID / 镜像名 / 大小 / 创建时间 / 使用镜像的容器 / 操作 | `Pa` — 镜像/标签 (chips) / ID / 大小 / 创建时间 / 容器 (count only) / 操作. `<none>` dangling tag is shown; consumer **count** is a number, not per-container name chips | `DockerImagesTab.vue:65-77`, `:215-248`; `pkg/protocol/docker.go:236-244` (`containers int`) |
| L2 | Toolbar: 从仓库中拉取 / 导入镜像 / 构建镜像 / 线上镜像 / 清理镜像 + search + gear | `Pa` — 构建镜像 / 导入镜像 / 拉取镜像 / 清理悬空 / 清理构建缓存 + search + 刷新. No cross-link to a catalog (none exists) | `DockerImagesTab.vue:146-179` |
| L3 | Per-row `创建容器 │ 推送 │ 导出 │ 删除` | `Pa` — 标记(tag) / 推送到仓库 / 导出 tar 并下载 / 删除镜像. No `创建容器` from the row | `ImageRowMenu.vue:208-211` |
| L4 | `<none>` dangling rows visible | `P` | `DockerImagesTab.vue:225-227` |
| L5 | Batch selection | `M` | same as C10 |
| L6 | Pull / build / load / push / export flows (dialogs not captured) | `P` — async pull with progress+cancel+retry, `.tar.gz` build context upload with polled log, archive load, chunked upload, tar export/download, tag, push with per-call credentials | `useImagePull.ts:15-99`; `ImageBuildEntry.vue:20-194`; `ImageLoadEntry.vue:16-113`; `api/docker.ts:1165-1350`, `:1114-1131` |
| L7 | Prune (“清理镜像”) | `P` (extra) — dangling prune **and** build-cache prune, both typed `PRUNE` | `api/docker.ts:969-1011`; `routes_manifest.go:239-241` |
| L8 | Paging `10条/页` | `Pa` — `加载更多` at 50, same as C16 | `usePagedList.ts:8`, `:36-42`; `DockerImagesTab.vue:252-259` |

### 2.6 `容器编排` — Compose projects

| # | Reference behaviour | saopanel | Evidence |
|---|---|---|---|
| P1 | Two-pane master–detail (~250 px list + flexible detail) | `M` — single scrolling column of project cards; the list and the detail are the same element | `DockerComposeTab.vue:236-260` |
| P2 | Master pane: `添加容器编排` / `编排模板` / keyword search, rows with checkbox + state pill + name | `Pa` — toolbar 搜索 / 新建项目 / 刷新; rows are cards with `x/y 运行` tag, services count, working dir, config files | `DockerComposeTab.vue:199-234`, `:212-234` |
| P3 | Template gallery (`编排模板`) | `M` — no template store, no gallery route | no route in `routes_manifest.go:207-266`; `DockerComposeTab.vue` has only 新建项目 |
| P4 | Batch delete from the master pane | `M` — per-project delete only, typed project name | `ComposeRemoveModal.vue`; `DockerComposeTab.vue:255` |
| P5 | Per-project inline note (`点击编辑备注`) | `M` — project name is not editable and there is no note field | `pkg/protocol/docker.go:301-314` (project has no note/comment field) |
| P6 | Header metadata `创建时间` + `容量数量` | `Pa` — shows `x/y 运行`, `N 个服务`, working dir, config files; no created time | `DockerComposeTab.vue:216-234`; project protocol has no created field |
| P7 | Actions `停止 │ 重启 │ 更新镜像 │ 重建 │ 备份 │ 删除` | `Pa` — 启动项目(up) / 停止项目(down) / 应用文件(启动) / 编辑文件 / 日志 / 删除项目. **No 更新镜像, no 重建, no 备份, no 重启** | `DockerComposeTab.vue:236-255`; `internal/agentcore/docker_compose.go:126-142` (`Apply` runs `up -d --remove-orphans`, never `pull`) |
| P8 | Project container list with status, ID, ports, and per-member `终端` / `日志` buttons | `Pa` — members listed with state tag + service + name only; no ID, no ports, no per-member buttons (reachable only by switching to the 容器 tab) | `DockerComposeTab.vue:248-260`; `pkg/protocol/docker.go:290-298` (member has no ports) |
| P9 | Inline dark `编排日志` pane, pipe-delimited, no wrap | `Pa` — snapshot log in a modal with tail choice; not a page region | `ComposeLogsModal.vue`; `internal/agentcore/docker_compose.go:144-163` (“never follows”) |
| P10 | Inline `配置文件` editor with line numbers, `docker-compose文件内容` / `跳转目录` tabs, `.env` editor, `保存` | `Pa` — editor is a modal; single YAML document, save-only vs save-and-start are now distinct; no `.env` editor, no file-manager jump, no line numbers (plain textarea) | `ComposeEditorModal.vue:62-86`, `:127-130`; `docker-daily-acceptance.md` §3.2 (H2 fixed) |
| P11 | Create/edit project from the UI | `P` — 新建项目 saves a file and starts it; 仅保存 stores without starting (`up:false`) | `DockerComposeTab.vue:155-170`; `api/docker.ts:1442-1453`; verified in `docker-daily-acceptance.md` §3.2 |
| P12 | Project delete (confirmations not captured) | `P` (extra) — typed project name, optional `--volumes`, destructive styling | `ComposeRemoveModal.vue`; `internal/agentcore/docker_compose.go:164-190` |
| P13 | “up”/“down” as project-wide lifecycle | `Pa` — same member-level semantics but explicitly labelled `启动已停止成员 / 停止运行中成员` in the confirm text (reference wording is misleading) | `DockerComposeTab.vue:55-67`; audit L9 rationale |
| P14 | Logs of a project | `P` | `api/docker.ts:1463-1477` |

### 2.7 `网络` — networks

| # | Reference behaviour | saopanel | Evidence |
|---|---|---|---|
| N1 | Columns: 网络名 / 设备 / ipv4网络号 / ipv4网关 / 标签 / 创建时间 / 操作 | `Pa` — 网络(+short id) / 驱动+Scope / 属性(internal, attachable) / 连接容器(chips) / 操作. **No subnet, no gateway, no labels, no created time** | `DockerNetworksTab.vue:50-63`; `pkg/protocol/docker.go:270-278` |
| N2 | Toolbar 添加网络 / 清理网络, no search | `P` (extra) — 创建网络 / 清理未使用 / 刷新 + search | `DockerNetworksTab.vue:155-178` |
| N3 | Create network | `P` — bridge only, name validated, typed confirm on delete | `api/docker.ts:1400-1418`; `internal/dockerctl/storage.go` (non-bridge rejected by design) |
| N4 | Delete per row | `P` — typed network name | `DockerConfirmModal.vue`; `DockerNetworksTab.vue:100-130` |
| N5 | Batch selection | `M` | same as C10 |
| N6 | Attached-container relation rendered | `P` (extra vs reference, which has no such column) | `DockerNetworksTab.vue:54`, `:239-243` |
| N7 | Search/filter absent | `P` (extra) | `DockerNetworksTab.vue:155-178` |

### 2.8 `存储卷` — volumes

| # | Reference behaviour | saopanel | Evidence |
|---|---|---|---|
| V1 | Columns: 存储卷 / 挂载点 / 所属容器 / 设备 / 创建时间 / 标签 / 操作 | `Pa` — 存储卷 / 驱动 / 挂载点 / 操作. **No owning container, no created time, no labels** (labels and created_at exist on the wire but are not rendered) | `DockerVolumesTab.vue:50-59`; `pkg/protocol/docker_storage.go:19-27` |
| V2 | Anonymous vs named volumes distinguishable (hash vs name, `com.docker.volume.anonymous` label) | `Pa` — a 64-char hash wraps across lines (`overflow-wrap: anywhere`) and carries only a `scope` tag; no anonymous/named label is shown, so the distinction is implicit in the string shape | `DockerVolumesTab.vue:50-59`, `:207-210`, `:300-304` |
| V3 | Toolbar 添加存储卷 / 清理存储卷 | `P` (extra) — 创建存储卷 + 清理未使用 (with `all` variant) + search | `DockerVolumesTab.vue:148-169`; `api/docker.ts:1376-1398`, `:999-1001` |
| V4 | Delete per row | `P` — typed name, force switch, in-use 409 explained | `DockerVolumesTab.vue:85-132`; verified `docker-audit-backend.md` §4 |
| V5 | Batch selection | `M` | same as C10 |

### 2.9 `仓库` — registries

| # | Reference behaviour | saopanel | Evidence |
|---|---|---|---|
| R1 | Registry table: URL / 用户 / 仓库名 / 操作, built-in `docker.io` row non-removable | `M` — no registry object, no table, no route. Credentials are per-push, never persisted | `routes_manifest.go` has no registry route (`routes_manifest.go:207-266`); `api/docker.ts:1078-1090` takes username/password per call; `pkg/protocol/docker.go:114-116` (comments: “never logged”) |
| R2 | `添加仓库` (custom registry + credentials) | `M` | — |
| R3 | Registry **mirror** configuration (accelerator URL) | `P` (extra) — mirrors + insecure registries + HTTP/HTTPS/no-proxy, daemon.json merge, backup, restart, verify, rollback | `DockerMirrorSettings.vue:6-140`; `internal/agentcore/docker_host_mirror.go:86-137` |
| R4 | Push to a registry from local images | `P` (extra vs the reference's inline `推送`) — with per-call credentials and progress/cancel | `ImageRowMenu.vue:243-291`; `api/docker.ts:1078-1108` |

### 2.10 `设置` — Docker settings

| # | Reference row | saopanel | Evidence |
|---|---|---|---|
| T1 | `服务状态: 当前状态 开启` + `停止` / `重启` | `M` — no daemon start/stop/restart route or button. When the daemon is down the page only says “重新检查” and prints `systemctl enable --now docker` | `DockerHostPanel.vue:206-213`; `routes_manifest.go:210-213` (install/mirror/uninstall only) |
| T2 | `加速URL` + recommended-mirror warning | `P` — mirrors list, insecure list, proxy; typed `重启 Docker` gate before a restart | `DockerMirrorSettings.vue:69-140`, `:164-171` |
| T3 | `docker compose` binary path override | `M` — compose binary is discovered, not configurable | `pkg/protocol/docker_host.go` (`ComposeVersion` only); no setting field |
| T4 | `私有仓库` textarea | `Pa` — insecure registries (list) exists; no separate private-registry/mirror-list block labelled 私有仓库 | `DockerMirrorSettings.vue:12-27` |
| T5 | `日志切割` (max-size + retain count) | `M` — no log-opts support; container logs are unbounded on disk | no `log-opts`/`max-size` in `internal/agentcore` or `pkg/protocol` |
| T6 | `ipv6` toggle + address range + restart warning | `M` | no `ipv6` key handling in `daemon.json` merge (`internal/agentcore/docker_host_mirror.go`) |
| T7 | `iptables` toggle | `M` | same |
| T8 | `live_restore` toggle | `M` | same |
| T9 | `cgroup driver` radio (`cgroups` / `systemd`) | `M` | same |
| T10 | `打开配置文件` | `Pa` — the daemon.json path is shown (`/etc/docker/daemon.json`) but there is no open-in-file-manager action; the repo has a file module the UI does not link to | `DockerEngineCard.vue:112-114`; `DockerMirrorSettings.vue:52-53` |
| T11 | `Docker代理` toggle + settings | `P` — proxy fields are part of the same daemon.json form, applied with the mirror save | `DockerMirrorSettings.vue:24-29`, `:71-95` |
| T12 | `应用商店目录` (`/www/dk_project`) | `—` (n/a) — saopanel's app store is not a compose-directory store (§6.1) | grep: no app-store directory setting |
| T13 | `卸载Docker` | `P` — keep-data switch, typed `UNINSTALL DOCKER`, per-step output, rollback/data-removed indicators | `DockerUninstallCard.vue:29-169` |
| T14 | — (not in reference) | `P` (extra) — access policy form: enable switch, allow-all typed confirmation, allowlist textarea, “save requires a panel restart” | `DockerAccessSettings.vue:93-203`; `index.vue:170`, `:311` |
| T15 | — (not in reference) | `P` (extra) — first-run install plan with per-step output, 2 s polling, typed confirmation, install-time mirror forwarding | `DockerHostPanel.vue:20-241`; `docker-audit-ui.md` “What works” |

### 2.11 Cross-cutting

| # | Reference behaviour | saopanel | Evidence |
|---|---|---|---|
| X1 | No danger styling; no confirmation dialog anywhere | `P` (extra) — typed-token confirmation for container/image/network/volume/compose/uninstall/allow-all, plus `status="danger"` buttons | `DockerConfirmModal.vue:41-64`; `UiTypedConfirm.vue:23-33` |
| X2 | Status vocabulary limited to green `运行中` | `P` (extra) — running/restarting/paused/exited/created/dead + health + restart count, text+colour | `format.ts` `containerState`/`healthTone`; `ContainerTable.vue:104-124` |
| X3 | Fixed 10-per-page pager everywhere | `Pa` — 50-per-load append; `网络/存储卷/镜像` use the same `usePagedList` | `usePagedList.ts:8`; `useContainerList.ts:8` |
| X4 | No loading/empty/error states captured | `P` (extra) — `UiSkeleton`, `EmptyState` with `filtered`/`empty` variants and CTAs, inline error + retry | `DockerImagesTab.vue:204-213`; `DockerNetworksTab.vue:183-191`; `DockerContainersTab.vue:249-274` |
| X5 | Desktop-only evidence | `P` (extra) — 720 px breakpoint: priority columns, single-column cards, wrapped toolbars, viewport-capped modals | `ContainerTable.vue:43-57`; `DockerImagesTab.vue:82-96`; `UiModal.vue:39-78` |
| X6 | No accessibility affordances observable | `P` (extra) — tablist arrow keys/roving tabindex, `aria-pressed` on the view toggle, `aria-label` on toolbars/status bar | `UiPageTabs.vue:83-108`; `ContainerViewToggle.vue:7-23`; `DockerStatusBar.vue:18` |
| X7 | No auto-refresh anywhere | `P` — manual refresh everywhere; logs are the only live surface (SSE) | `useContainerLogs.ts:1-60` |
| X8 | No cross-page freshness guarantee | `Pa` — networks tab emits its total and the badge follows; images/containers emit `changed` → `refreshCounts`. Compose/volumes only refresh the status counts, not the other tabs' lists | `index.vue:120-141`; `DockerVolumesTab.vue` has no `changed` emit |

## 3. UX / layout gaps, area by area

### 3.1 Tabs
- Reference: 9 Docker tabs (plus 2 cross-module links). saopanel: 7. **线上镜像** and **本地镜像**
  are merged into one 镜像 tab, and **仓库** has no equivalent at all.
  Splitting local from online is the reference's way of separating “installed” from “discoverable”;
  merging them means the pull action has no browsing surface behind it.
- Badges on tabs are a saopanel addition; the reference has none. Keep.
- The reference's active-tab styling (green text + 2 px underline) cannot be compared without a
  running panel; `UiPageTabs` owns the visual contract, not the Docker page.

### 3.2 Overview
- The concept gap is **monitoring vs operating**: the reference's overview is a live card wall
  (CPU %, memory used/limit per container) and its tables are the operating surface. saopanel's
  overview is an information page (engine facts + KPI + recent list) and the operating surface is
  the containers tab. There is currently **no place where per-container CPU/memory is visible
  without opening one container's stats modal**. For “is the host healthy right now” this is the
  single biggest UX regression against the reference.
- Stat-card set differs: reference answers “how many of each object + how much disk”; saopanel
  answers “how many containers and how many are running” and drops 存储卷/仓库 counts and per-kind
  footprint. The data exists (`docker_host` engine + df), it is just not projected onto the cards.
- No collapsible section, no overview filter/search, no refresh on the recent list.

### 3.3 Container card / list
- Table-first with an opt-in card view is a defensible improvement over the reference (which has
  cards on the overview and a table on 容器). Keep both.
- Missing affordances that the reference does have on the operating page: **multi-select + batch
  bar**, **inline terminal/delete** (now two clicks via 更多), **full-ID tooltip**.
- The reference's `状态▾` dropdown is replaced by explicit 启动/停止 buttons — functionally better
  (no hidden menu), visually different. Not a gap.
- The ports column is stacked text instead of pills; it avoids the reference's documented overflow
  defect (§14 #1 of the reference analysis). Keep, but consider pill styling for scanability.

### 3.4 Online image catalog
- Entirely missing: no index, no search, no `创建容器` from a catalog row, no `简介`.
  A pull therefore requires knowing an exact reference. This is the largest “first day” gap.
- The reference's split-button source selector is not observable, so only keyword search +
  pull/create would have to be designed from scratch.

### 3.5 Local images
- Columns are close (ID/size/created/`<none>`), but the reference's `使用镜像的容器` column lists
  **container names as chips**; saopanel shows a count. When deciding whether deleting an image is
  safe, a count is not enough — the operator wants to know *which* containers. The backend already
  computes `containers int`; names would need a new projection.
- No `创建容器` from an image row.
- Paging is `加载更多` rather than a numbered pager (all three list tabs).

### 3.6 Compose master–detail
- The structural gap is the whole left master pane: project list with per-row state, selection,
  inline note editing, batch delete. saopanel renders every project as a full-width card, so a host
  with 8 projects requires scrolling, and there is no “selected project” concept.
- The detail pane's three regions (member table with per-member terminal/log, inline log pane,
  file editor with `.env`) collapse into: a member list (state/service/name only), a logs **modal**,
  and a file **modal**. For an operator watching a stack come up, the reference's single-screen
  layout is materially faster.
- Missing actions: **更新镜像** (pull then up), **重建** (forced recreate), **备份** (project file
  backup), **重启**. `Apply` is `up -d --remove-orphans` and never pulls, so the everyday “there is
  a new tag, update the stack” flow has no UI path.
- Missing `编排模板` gallery and unsaved-draft protection (M9 still open).

### 3.7 Networks
- Missing the four columns that make the table diagnostic: **ipv4 网络号 (subnet)**, **ipv4 网关**,
  **标签**, **创建时间**. Subnet/gateway are absent from both the protocol type and the projection,
  so this needs a wire change, not a template change.
- Search + attached-container chips are saopanel extras that the reference lacks (welcome).
- Only bridge networks can be created; a created network cannot be attached to a container at
  create time, so the Networks tab is currently a list/prune surface, not a usable network feature.

### 3.8 Volumes
- Missing **所属容器**, **创建时间**, **标签**. `labels` and `created_at` are already returned by the
  agent (`pkg/protocol/docker_storage.go:19-27`, `internal/dockerctl/storage.go:60-72`) and simply
  not rendered — cheap fix for created/labels, real work for owning container (needs a container
  mount scan, which the reference itself does inconsistently, see its §14 #4).
- No anonymous-volume badge; a 64-char hash wraps as an unlabelled name.

### 3.9 Registry
- No page at all. What exists is the *mirror* half of the reference's `设置` (`加速URL`) plus
  per-push credentials. On Docker Hub–only hosts this is acceptable; on a host that pulls from a
  private registry it means re-typing credentials on every push and no place to record the
  registry list.

### 3.10 Settings
- Of the thirteen reference rows, three are fully covered (加速URL and Docker代理 by one
  daemon.json form, 卸载Docker by its own card), two are partial (私有仓库 as an insecure-registry
  list, 配置文件 as a displayed path), and eight have no control. The settings tab itself holds only
  `DockerMirrorSettings` + `DockerUninstallCard` (`DockerSettingsTab.vue:47-55`); the engine facts
  and the access policy live on the overview / in a header dialog, not here.
- The most operationally important missing row is **服务状态 / 停止 / 重启**: a daemon that is
  installed but down cannot be recovered from the panel (`DockerHostPanel.vue:206-213`).
- Then the daemon.json tuning keys: log rotation (`log-opts` max-size/retain), ipv6 + range,
  iptables, `live-restore`, cgroup driver, compose binary path. All of them are a merge into the
  same daemon.json that `docker_host_mirror.go` already writes and rolls back, so these are mostly
  a schema + form problem, not a new execution path.
- `私有仓库` vs saopanel's `insecure_registries` are adjacent but not the same thing: the reference
  textarea is a registry address, saopanel's is an insecure-registry list.

## 4. Backend / API gaps

All routes for the page are the agent's v1 surface, mounted through the panel BFF
(`web/src/api/docker.ts:1-20`; `internal/agentcore/routes_manifest.go:207-266`). The table lists
what the reference UI needs and the current wire has no shape for.

| # | Capability | Current state | Needed |
|---|---|---|---|
| B1 | Daemon lifecycle (start / stop / restart / enable) | none; only install, mirror (which restarts), uninstall | fixed host plan action + route; status must report service state separately from daemon reachability (`DockerHostStatus` has `daemon_running` but no “can be started” action) |
| B2 | Overview per-container CPU/memory on the list | `GET /containers/{id}/stats` is one container, one cached sample (60 s) | either a bounded batch projection on the list response or a small sampler; without it the card wall cannot exist |
| B3 | Online image catalog | none | index/search route (external catalog) + pull-by-name; or an explicit “not provided” decision |
| B4 | Registry objects + credentials store | per-push credentials only | registry CRUD + a credential store with an explicit “never log/persist plaintext” stance |
| B5 | Compose `更新镜像` (`compose pull` + `up -d`) | `Apply` = `up -d --remove-orphans` (`internal/agentcore/docker_compose.go:126-142`) | a pull-then-up action (or `pull` flag) with the same 2 m 5 s budget |
| B6 | Compose `重建` / `备份` | `Apply` recreates changed services only; `Remove` deletes | `up -d --force-recreate` action + a project-file backup (copy to a panel-owned dir, or reuse the backup module) |
| B7 | Compose templates | none | template list + materialise-to-project |
| B8 | Compose per-member actions | project-level up/down only | reuse the container routes per member for terminal/log; member ports in the projection |
| B9 | Network IPAM projection (subnet, gateway, labels, created) | `DockerNetwork` has id/name/driver/scope/internal/attachable/containers only | add `ipam.config[].subnet/gateway`, `Labels`, `Created` to `dockerNetworkRaw` + protocol |
| B10 | Volume owning container | not projected | scan containers' mounts (or `volume inspect` consumers) |
| B11 | Volume created/labels **rendering** | already on the wire | UI only |
| B12 | Image → consuming container **names** | `containers int` only (`pkg/protocol/docker.go:243`) | names list (bounded) |
| B13 | Container create: network, resource limits, healthcheck | closed spec (`pkg/protocol/docker.go:140-148`), no network connect/disconnect route | bounded `network` field + connect/disconnect, `--memory`/`--cpus`, healthcheck (the app-installer `ContainerSpec` already models health, `internal/dockerctl/containers_create.go:22-40`) |
| B14 | Container batch operations | per-container routes only | either N sequential calls from the UI (fine) or a batch route; prune is already engine-wide |
| B15 | Container security scan | none | out of scope unless a scanner is a product decision |
| B16 | Docker settings: log rotation / ipv6 / iptables / live-restore / cgroup / compose path | mirror+proxy+insecure only (`dockerHostMirrorRequest`) | extend the daemon.json request/merge/validate shape; validation must reject unknown keys, as it does today |
| B17 | Daemon config “open file” | path returned, no link | deep-link into the existing file module |
| B18 | Node selection | gateway picks the most recently active node | an explicit node parameter on the Docker page (v1 routes are node-scoped already, `internal/api/nodes_docker*.go`) |
| B19 | Container inspect published ports | inspect still returns `ports=[]`; the modal falls back to the list row (backend D12, still open per `docker-daily-acceptance.md` §5.5) | fill from `NetworkSettings.Ports` |
| B20 | Compose logs follow | snapshot only, by design (`docker_compose.go:144-163`) | optional: reuse the SSE shape the container logs already have |
| B21 | Stats refresh bypassing the 60 s cache | refresh returns the cached sample (D15, still open) | no-cache parameter |

Already-closed items (do not re-open): policy on v1 (enabled/allowlist/admin/terminal), compose
save-only + budgets, newest-line log cap, compose bind-root/capability refusal, port-conflict
mapping, prune routes for all four kinds, pagination forwarding, blank-name generation,
network cache invalidation — all verified in `docker-daily-acceptance.md` §3.1–3.5, §3.7.

## 5. Severity and priority for daily stable use

Priority is about *daily stable operation of a host that already runs containers*, not about visual
parity. `P0` = blocks daily operation, `P1` = daily friction with a manual workaround,
`P2` = weekly friction / discoverability, `P3` = polish.

**P0: none.** Every operation needed to keep running containers healthy (start/stop/restart/remove,
logs with follow, stats, terminal, image pull/build/tag/push/export/prune, network/volume create/
remove/prune, compose save/apply/logs/delete) is reachable, typed-confirmed, and policy-gated.

| Priority | Gap | Why it matters daily | Size |
|---|---|---|---|
| **P1** | B1 daemon start/stop/restart (T1) | A stopped daemon is the most common “Docker is down” state; the panel currently cannot recover it, and its only advice is a CLI command. Also the missing counterpart to the existing restart-on-mirror path. | M — one fixed plan action + route + 2 buttons |
| **P1** | B5 compose 更新镜像 (P7) | “New tag released, update the stack” is the single most frequent compose task; today it needs a CLI (`compose pull`) because `Apply` never pulls. | S — one flag/action on an existing path |
| **P1** | B4 + R1 registry management (private-registry hosts only) | Credentials are re-typed per push, and there is no record of which registry a host uses. Conditional: not a gap on Docker-Hub-only hosts. | M — CRUD + credential storage decision |
| **P2** | B2 overview CPU/memory card wall (O5) | Answers “is the host healthy now” without opening N stat modals; the reference's core monitoring idea. | M — batch stats projection + card |
| **P2** | B3 online image catalog (I1–I4) | First-day discoverability and pull-by-name; also the only place the reference offers `创建容器` from an image. | L — new data source |
| **P2** | B13 network attach + resource limits (C12, N3) | Without it the Networks tab cannot be used for anything a panel-created container does, and memory caps are a routine safety measure. | M — wire + form |
| **P2** | B9/B10 network & volume metadata (N1, V1) | Subnet/gateway/owner/created are the columns an operator reads when debugging connectivity or deciding what is safe to delete. | S–M (B9 wire, B10 scan) |
| **P2** | B12 image consumer names (L1) | Deciding whether an image delete is safe needs names, not a count. | S |
| **P2** | Batch selection (C10, L5, N5, V5) | Multi-start/stop/remove. Prune covers the bulk-destructive case, so this is convenience, not safety. | M — UI only, N calls |
| **P2** | B6 compose 重建/备份 (P7) | Recreate and back-up-before-change are standard pre-upgrade steps. | S–M |
| **P2** | B16 log rotation (T5) | Unbounded container logs are a real disk-risk on a busy host; every other daemon knob is optional. | S |
| **P3** | P1/P2 compose master–detail, P3 templates, P5 notes, P8 per-member buttons, P9 inline log, P10 `.env`/jump-to-dir | Workflow speed, not capability. | L |
| **P3** | B16 ipv6 / iptables / live-restore / cgroup / compose path (T3, T6–T9) | One-off host configuration; a CLI trip is acceptable. | S each |
| **P3** | O3 collapsible section, O7 overview filter/search, C2 full-ID tooltip, X3 numbered pager, S5 page title | Polish. | S |
| **P3** | B18 node selector | Only matters on multi-node panels; today the page silently shows the most recently active node. | M |
| **P3** | B15 security scan | No product equivalent; would need a scanner dependency. | L |
| **—** | B19/B20/B21 (inspect ports, compose follow, stats cache bypass) | Existing audit leftovers; correct small fixes, none blocks a workflow. | S |

**Recommended order:** B1 → B5 → (B4 if private registry) → B2 + B13 → B9/B10/B12 → batch selection →
compose workspace. Rationale: the first three close the only paths that force a CLI trip for a
routine daily task; the rest are parity/quality.

## 6. Explicit non-gaps

### 6.1 Reference-only chrome (not Docker features — do not port)
`企业版` badge; `需求反馈` links; `>>使用帮助`; per-page gear “list settings” (function never
observable); floating avatar / `AI助手` vertical tab; editor overlay chip row `S 中 ℃ ⊞`. The
reference analysis itself classifies these as page chrome (§1.3, §12.1), and saopanel has its own
shell.
`应用商店目录` (`/www/dk_project`) is a 1Panel compose-directory setting; saopanel's app store is a
source/manifest store, so the setting has no meaning here.
`应用商店` and `网站` siblings in the same strip are the reference's information architecture;
saopanel has a global nav with its own entries.

### 6.2 Deliberate product differences (not gaps)
- **Danger vocabulary.** The reference has none (§12.10); saopanel uses typed confirmations and
  `status="danger"`. This is a safety improvement, not a deviation to fix.
- **Destructive actions in the row.** `删除` sits inside the More sheet in the containers table,
  while the reference exposes it as a row link. Intentional (destructive verbs behind one extra
  click). The images/volumes/networks rows do expose 删除 directly.
- **Closed create vocabulary.** No privileged/host-network/HostConfig is expressible
  (`pkg/protocol/docker.go:140-148`) — a stated security boundary, not an oversight
  (`docker-audit-backend.md` D19 lists the network/limits part as a capability gap only).
- **Compose `up`/`down` are member-level, not `compose up/down`.** Labelled explicitly in the
  confirmation copy (`DockerComposeTab.vue:55-67`), which removes the reference's misleading
  wording.
- **Paging model.** Append-only `加载更多` at 50 rows instead of a 10-row numbered pager: fewer
  round trips, but no page-size choice and no jump-to-page.

### 6.3 saopanel capabilities the reference does not show (keep, and protect in any redesign)
1. Access policy: enable switch, allow-all typed confirmation, `allowed_containers` allowlist,
   “save requires panel restart” (`DockerAccessSettings.vue`).
2. Policy on every v1 route — disabled→503, allowlist→403 (incl. logs/stats/inspect/terminal),
   viewer→`admin_required` (`docker-daily-acceptance.md` §3.1).
3. Host provisioning: install plan with per-step output and 2 s polling, install-time mirror
   forwarding, uninstall with keep-data and rollback indicators.
4. Daemon.json mirror writes with backup, restart, `docker info` verification and rollback, plus a
   typed `重启 Docker` gate.
5. Container logs: SSE **follow**, timestamps, pause/resume, buffer cap with dropped-line count,
   bounded reconnect with `since` cursor and boundary dedupe, download (`docker-logs-follow.md`).
6. Container terminal with a one-time ticket, per-container scope, shell choice
   (`ContainerTerminalModal.vue:17-146`).
7. Container stats modal: CPU/memory/limit/PIDs/network/block IO + sample time.
8. Redacted environment table in inspect (added after the audit's M8).
9. Image lifecycle with progress/cancel: async pull, `.tar.gz` build with polled log, archive
   load, chunked upload, tar export/download, tag, push with per-call credentials, dangling and
   build-cache prune.
10. Prune for containers / volumes (named-only and `all`) / networks / build cache, all typed
    `PRUNE`, with the allowlist refusal explained inline.
11. Compose save-only vs save-and-start (the reference's single `保存` cannot distinguish them).
12. Engine card with `system df` and **reclaimable** space (the reference shows only footprint).
13. Mobile layout: 720 px priority columns, single-column cards, full-width actions, capped modals
    — the reference provides no responsive evidence at all.
14. Managed-app origin badges + health + restart count, tying Docker to the app store.

## 7. Residual risk / not verified

- No live browser run. Every “present” claim is source-level (component + route), matching the
  evidence docs' own standard; H1/H3/H4/H5 in `docker-audit-ui.md` were closed source-level only,
  and no Playwright pass exists.
- No Docker command was run in this pass; no daemon state, container, image, network, volume or
  compose project was changed. Claims about engine behaviour are quoted from
  `docker-audit-backend.md` / `docker-daily-acceptance.md`, which did run against a real Engine.
- Six of nine screenshots were not re-OCR'd (vision provider 429/502). Their facts are taken from
  the reference transcription; a re-verification with a working vision backend is cheap if any
  single label becomes load-bearing.
- The reference's dialogs, empty states, toasts and hover menus were never captured, so “reference
  behaviour” above is limited to what is visible. Where the reference has an entry point with no
  visible target (e.g. `创建容器` from a catalog row), only the entry point is compared.
- Line numbers are from the current working tree (which carries the uncommitted Docker work of
  2026-12-09/10); they will drift after further edits.
- Repository hygiene: the worktree already contained a large uncommitted change set (1763 porcelain
  entries, including the Docker work of the two previous days) before this pass. The only entry added
  here is `?? docs/evidence/docker-gap-comparison.md`; no tracked file was touched.

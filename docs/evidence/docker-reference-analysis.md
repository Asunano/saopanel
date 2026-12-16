# Docker management UI — reference screenshot analysis

- Date: 2026-12-10
- Agent: `docker-ref-analysis`
- Source: `.tmp-refs/01-overview.png` … `.tmp-refs/09-settings.png` (9 PNGs, read-only)
- Mode: visual analysis only. **No code, config, or test was modified**; the only file written is this document.
- Method: `read_image` on every file, plus local crops (`vision_crop`) at 2–3× to verify small text, and
  `vision_dominant_colors` for measured colours. All labels below are transcribed verbatim from pixels.
- Limit: static screenshots. Dialogs, confirm menus, loading/empty/error states, and hover-only menus are
  **not captured** except the one tooltip in `02`. Anything not visible is marked
  `not observable` rather than inferred.

## Evidence index

| File | Viewport (px) | Proves |
| --- | --- | --- |
| `01-overview.png` | 1731×759 | Top tab bar, 资源概览 stat cards, 容器列表 card grid, card internals (CPU/memory bars), overview filters |
| `02-containers-table.png` | 1717×623 | 容器 page as a table, 7 columns, row actions, port pills, container-ID tooltip, batch bar + pagination |
| `03-online-images.png` | 1719×624 | 线上镜像 catalog table, search split-button, 175 records / 18 pages |
| `04-local-images.png` | 1729×684 | 本地镜像 table, 6 toolbar buttons, used-by pills, `<none>` dangling rows, 15 records |
| `05-compose.png` | 1737×825 | 容器编排 master–detail: project list, project header + segmented action group, container card, log pane, compose/env editor |
| `06-networks.png` | 1737×683 | 网络 table, 8 columns, 14 records / 2 pages |
| `07-volumes.png` | 1748×411 | 存储卷 table, 8 columns, anonymous volume row, 2 records |
| `08-registries.png` | 1728×397 | 仓库 table, 4 columns, built-in `docker.io` row, 1 record |
| `09-settings.png` | 1228×849 | 设置 page: 13 label/value rows, toggles, radios, hint texts, destructive 卸载 |

All nine share one shell, so the shell is described once and only differences are noted per page.

---

## 1. Global shell

### 1.1 Top navigation (identical on all 9 screenshots)

Single horizontal tab strip, no icons, no sidebar, no breadcrumb. Left to right:

| # | Label | Scope in this reference |
| --- | --- | --- |
| 1 | `应用商店` | App store (separate module entry) |
| 2 | `总览` | Docker overview (active in `01`) |
| 3 | `网站` | Sites (separate module entry) |
| 4 | `容器` | Containers (active in `02`) |
| 5 | `线上镜像` | Online image catalog (active in `03`) |
| 6 | `本地镜像` | Local images (active in `04`) |
| 7 | `容器编排` | Compose projects (active in `05`) |
| 8 | `网络` | Networks (active in `06`) |
| 9 | `存储卷` | Volumes (active in `07`) |
| 10 | `仓库` | Registries (active in `08`) |
| 11 | `设置` | Docker settings (active in `09`) |

- Active tab: green text `#20A53A` + 2 px green underline directly beneath the label, no pill/background.
  Verified in every screenshot; underline sits on the strip's bottom border.
- Inactive tab: dark gray text, same weight; hover state not observable.
- Ordering is stable across all 9 captures, so it is a static catalog, not reordered per page.
- Width: left cluster occupies ~0–960 px of a ~1730 px strip; the rest is empty until the right anchor.
- Note: `应用商店` and `网站` sit inside the same strip as the Docker tabs, while `总览` renders Docker
  resource stats. Whether these are sibling modules on one nav bar or a Docker-only bar with two
  cross-links is **ambiguous from pixels alone** — worth confirming against the real app before rebuilding
  navigation structure.

### 1.2 Right-side global anchor

- `企业版` button, top-right, rounded, dark filled (near-black with a small icon), present on all nine pages.
  Reads as an upgrade/edition badge-button, and it is the only right-anchored element in the strip.

### 1.3 Repeated utility affordances

| Element | Where | Appearance |
| --- | --- | --- |
| `需求反馈` | Every list page toolbar, `05` project header | Green text link (no border), sits inline after the last button |
| `>>使用帮助` | `02` only, right after `需求反馈` | Green link with `>>` prefix |
| Gear icon button | `02`, `04`, `06`, `07`, `08` top-right of the content card | Bordered square, gray gear glyph, no label |
| Floating avatar | `01`–`07`, right edge / bottom-right | Circular gradient avatar; `05` also shows a vertical `AI助手` tab. Origin uncertain (panel widget vs. browser overlay) — treat as **page chrome, not a Docker feature** pending confirmation |
| Editor overlay widget | `05` only, bottom-right of the code editor | Floating chip row `S 中 ℃ ⊞`; sits above the `保存` button and is not aligned to the card — almost certainly a browser/translation overlay, not app UI. Excluded from the feature set. |

### 1.4 Layout metrics (measured)

- Page background: near-white `#FBFBFB`; cards and table surface `#FDFDFD`; hairline borders `#DCDFE6`.
- Content is a single full-width card with ~16–24 px inner padding; **no page-level `<h1>` title on any list
  page** — the toolbar row is the first element. Section titles only appear inside `总览` (`资源概览`,
  `容器列表`) and `05` (`容器列表`, `编排日志`, `配置文件`).
- Primary/action green: `#20A53A`; table header background `#F6F6F6`; table header text gray `#7D7F85`-ish.

---

## 2. `总览` — Docker overview (`01`)

**Purpose:** at-a-glance health of the Docker host — resource counts plus a live container card wall.

### 2.1 `资源概览` section

- Section header `资源概览` (bold, ~20 px) with a collapse chevron `︿` at the far right → the section is
  collapsible.
- One row of **6 stat cards**, equal width (~262 px each, ~24 px gaps, 6-up at 1731 px):

| Card title | Big number | Sub-metric line | Caption | Watermark icon |
| --- | --- | --- | --- | --- |
| `容器数量` | `8` | `占用空间20.7MB` | — | stacked boxes |
| `编排数量` | `8` | — | `Docker Compose 项目` | 3-bar list |
| `镜像数量` | `15` | `占用空间1.67GB` | — | two-page book |
| `网络数量` | `14` | — | `已创建的网络` | globe |
| `存储卷数量` | `2` | `占用空间7.329MB` | — | cylinder stack |
| `镜像仓库数量` | `1` | — | `已配置的仓库` | bank/home |

- Card anatomy: small gray title (top), oversized number (bold, ~28 px), a gray sub-metric or caption under
  it, and a faint outline icon watermark anchored right-center at ~10 % opacity.
- Sub-metric semantics differ per card: storage footprint for 容器/镜像/存储卷, descriptor text otherwise.

### 2.2 `容器列表` section

Section header `容器列表` + controls pushed right:

| Control | Detail |
| --- | --- |
| Status filter select | Current value `全部`, caret; bordered, ~104 px wide |
| Search input | Left magnifier glyph, placeholder `搜索容器名称或镜像名` |
| Refresh button | Bordered square with circular-arrow glyph (manual refresh) |

**Card grid:** 6 per row, wrapping; vertical scrollbar inside the section (2nd row partially visible in the
capture, 8 cards total = exactly the 8 containers).

**Card anatomy (top → bottom):**

1. Monitor/display outline icon (~24 px) at left, container name bold (~18 px).
2. Green filled dot (`#20A53A`, ~8 px) at the far right of the name row = running state. No text label, no
   other states visible.
3. Image reference, gray, single line, ellipsis-truncated (`ghcr.io/misakano7545/workb…`).
4. `创建时间: 2026-12-04 12:58:30` — gray label + value, same line.
5. Hairline divider.
6. `CPU使用率` label left, percentage right-aligned in green (`0.4%`), then a thin (~4 px) rounded track with
   a green fill from the left. Fill width is proportional; 0.0 % renders as an almost invisible sliver.
7. `内存使用情况` label left, value right in `used/total` form (`47.29 MB/2.41 GB`), plus the same track+fill
   bar underneath, with a small green dot at the bar's left end.

**Card data captured (all 8):**

| Container | Image | Created | CPU | Memory |
| --- | --- | --- | --- | --- |
| workbuddy2api | `ghcr.io/misakano7545/workb…` | 2026-12-04 12:58:30 | 0.4 % | 47.29 MB / 2.41 GB |
| komari | `ghcr.io/komari-monitor/kom…` | 2026-12-03 12:56:26 | 5.6 % | 66.88 MB / 2.41 GB |
| class-schedule | `class-schedule/class-server:…` | 2026-11-20 22:01:08 | 0.0 % | 4.99 MB / 256.00 MB |
| new-api | `calciumion/new-api:latest` | 2026-10-30 18:43:59 | 0.7 % | 110.40 MB / 2.41 GB |
| adguardhome | `adguard/adguardhome:latest` | 2026-10-26 12:54:47 | 0.0 % | 150.20 MB / 2.41 GB |
| 3xui_app | `ghcr.io/mhsanaei/3x-ui:latest` | 2026-10-26 11:41:01 | 0.8 % | 217.20 MB / 2.41 GB |
| aimilivpn | `aimilivpn:latest` | 2026-10-13 14:52:36 | 6.7 % | 127.20 MB / 2.41 GB |
| hubproxy | `ghcr.io/sky22333/hubproxy` | 2026-10-10 23:42:26 | 0.8 % | 13.67 MB / 2.41 GB |

Notes: cards are **not clickable in the capture** (no affordance rendered), and no per-card action buttons
(start/stop/logs) exist on the overview — all actions live on the `容器` page. Memory limits vary per
container (2.41 GB vs 256 MB), so the bar denominator is per-container, not host memory.

---

## 3. `容器` — container list (`02`)

**Purpose:** the operational container table; the only container page with row actions.

### 3.1 Toolbar

| Position | Item | Style |
| --- | --- | --- |
| Left 1 | `创建容器` | Solid green primary |
| Left 2 | `日志管理` | Bordered outline |
| Left 3 | `清理容器` | Bordered outline (bulk prune entry) |
| Left 4 | `安全检测` | Bordered outline |
| Left 5 | `需求反馈` | Green text link |
| Left 6 | `>>使用帮助` | Green text link |
| Right | Search input | Placeholder `请输入容器名、ID、容器镜像`, trailing magnifier inside the field |
| Right | Gear icon | Bordered square, unfilled |

Searchable fields are enumerated in the placeholder itself (name / ID / image) — a pattern repeated on `04`.

### 3.2 Table

Columns, in order:

| # | Column | Content / behaviour |
| --- | --- | --- |
| 0 | (checkbox) | Row selection; header has select-all |
| 1 | `容器名` | Green text link (navigates to management) |
| 2 | `容器ID` | 12-char short SHA (`119b0f37563d`); **hover shows the full 64-char ID** in a dark tooltip (`dfa3716f1f4dee5a9ed6ebff274b4bb9afa54593a3b93e6003232b7d76a9e85`) |
| 3 | `状态 ▾` | `运行中` in green + right-pointing caret; caret implies a status dropdown (start/stop/…). Sort/dropdown affordance exists **only on this column** |
| 4 | `镜像` | Raw image reference, monospace-ish gray, clipped at column edge |
| 5 | `端口(主机-->容器)` | Light-green pills, one per mapping: `127.0.0.1:7863-->7863/tcp` |
| 6 | `操作` | Right-aligned link group: `管理 │ 终端 │ 删除 │ 更多 ▾` (thin separators, all green incl. 删除) |

Port-pill specifics: background `#E9F5EC`, border `#DBEFDA`, green text, ~13 px font, single-line.
Containers with many mappings render **multiple pills in one row** (e.g. `3xui_app`: 17800, 40469, 442…);
the trailing pills are clipped under the 操作 column in the capture — a layout defect to avoid reproducing.

Observed mappings: workbuddy2api `7863→7863/tcp`, komari `25774→25774/tcp`, class-schedule
`8790→8787/tcp` (host and container ports differ), new-api `3000→3000/tcp`, adguardhome `3001→80/tcp`,
3xui_app `17800→17800`, `40469→40469`, `442…` (clipped), aimilivpn `41620`, `41621`, `416…` (clipped),
hubproxy `5000→5000/tcp`.

Rows (8, matching the overview count): workbuddy2api, komari, class-schedule, new-api, adguardhome,
3xui_app, aimilivpn, hubproxy.

### 3.3 Footer (shared pattern — see §10)

Left: select-all checkbox, `请选择批量操作` select (grayed placeholder), `批量操作` button rendered in muted
green when nothing is selected (visually disabled). Right: `‹ 1 ›` pager, `10条/页` select, `共 8 条`,
`前往 [ 1 ] 页`.

---

## 4. `线上镜像` — online image catalog (`03`)

**Purpose:** search a curated/public Docker Hub–style index and pull a result.

### 4.1 Toolbar

- One full-width search input (left magnifier, placeholder `请输入需要搜索的镜像名`), spanning to ~x=530.
- Attached **split button**: `搜索` (solid green) with a separated caret segment on its right — a
  "search + choose source/scope" affordance. What the caret opens is **not observable**.
- No other buttons, no gear icon here.

### 4.2 Table

| # | Column | Content |
| --- | --- | --- |
| 1 | `镜像名` | Plain text (`nginx`, `ubuntu`, …) |
| 2 | `Start数` | Integer popularity (`19712`) |
| 3 | `来源` | `官方` for every visible row |
| 4 | `描述/说明` | Chinese one-liner, wide column |
| 5 | `操作` | `创建容器 │ 简介 │ 拉取` — three green links |

Captured rows (10 of 175): nginx 19712 · ubuntu 16960 · mysql 14947 · node 13334 · postgres 13219 ·
redis 12731 · alpine 10758 · mongo 10141 · python 9506 · centos 7717 (`已被官方弃用;CentOS的官方版本。`).

### 4.3 Pagination

`‹ 1 2 3 4 5 6 … 18 ›` with page 1 highlighted solid green; `10条/页`; `共 175 条`; `前往 [ 1 ] 页`.
This is the only capture showing the ellipsis + many-page variant of the pager.

---

## 5. `本地镜像` — local images (`04`)

**Purpose:** manage images present on the host.

### 5.1 Toolbar

| Position | Item | Style |
| --- | --- | --- |
| 1 | `从仓库中拉取` | Solid green primary |
| 2 | `导入镜像` | Outline |
| 3 | `构建镜像` | Outline |
| 4 | `线上镜像` | Outline (cross-link to `03`) |
| 5 | `清理镜像` | Outline (bulk prune) |
| 6 | `需求反馈` | Green link |
| right | Search | Placeholder `镜像名、ID、使用的容器` + magnifier |
| right | Gear | Bordered square |

### 5.2 Table

| # | Column | Content |
| --- | --- | --- |
| 0 | (checkbox) | selection |
| 1 | `ID` | 12-char short digest (`2d6a0fb31b5b`) |
| 2 | `镜像名` | Reference; `<none>` for dangling images |
| 3 | `大小` | `128.50 MB` (2-decimal MB) |
| 4 | `创建时间` | `2026-12-04 11:10:03` |
| 5 | `使用镜像的容器` | Green bordered chip(s) naming consumer containers, or `--` |
| 6 | `操作` | `创建容器 │ 推送 │ 导出 │ 删除` |

Captured rows (10 of 15): 5 images are used by a container (`workbuddy2api`, `komari`, `class-schedule`,
`3xui_app`), the rest show `--`; two rows are `<none>` (127.96 MB, 126.62 MB) = dangling; several rows show
rollback-tag images (`class-schedule/class-server:rollback-20261120a`, `…-20261110`, `…-20261109`).

Key point: the used-by column proves the UI models **image → container dependency** (why `删除` is risky)
and renders it inline as chips rather than in a detail drawer.

---

## 6. `容器编排` — Compose projects (`05`)

**Purpose:** master–detail management of `docker compose` projects. The only two-pane page in the set.

### 6.1 Left master pane (~250 px fixed)

Top:
- `添加容器编排` — solid green primary.
- `编排模板` — outline (template gallery entry).
- Search input, left magnifier, placeholder `请输入关键字`.

Project list rows (checkbox + status pill + name), 8 projects:

`workbuddy2api-…` (selected), `komari`, `class-schedule`, `new-api`, `adguardhome`, `3x-ui`,
`aimili-vpngate-doc…` (truncated), `hubproxy`.

- Each row: checkbox, green pill `运行中`, project name. Long names truncate with `…`.
- Selected row: light gray background, name turned green; it also carries a second line
  `点击编辑备注` in italic-gray = inline note editing on click (only the selected project shows it).
- Sticky bottom bar: select-all checkbox + `批量删除` button (muted green when empty).

### 6.2 Right detail pane

**Header:** project title `workbuddy2api-panel` (~22 px, semibold); metadata line
`创建时间: 2026-12-04 12:58:30  容量数量: 1` (two labeled values on one line).

**Segmented action group** (one wrapped control with vertical dividers, outline, not filled):

`停止 │ 重启 │ 更新镜像 │ 重建 │ 备份 │ 删除` — followed by `需求反馈` link.

Note: `删除` is styled identically to the benign actions inside this group; no red treatment, and no
confirmation dialog is captured.

**Card `容器列表`:** lists the project's containers.

- Row: container name `workbuddy2api`, green `运行中` badge, then muted container ID `119b0f37563d`.
- Port pill below: `127.0.0.1:7863-->7863/tcp` (same pill component as §3).
- Right side, per-container: `终端` and `日志` buttons — outline, each with a small leading glyph
  (terminal-square / document). This is the container-level terminal/log entry on the compose page.

**Card `编排日志`:** dark console block (`#1E1E1E`-ish) with monospace, ~8 px leading, no wrapping, horizontal
overflow allowed. Content is the project's runtime log, e.g.
`workbuddy2api | #29084 | 23:31:25 | cn:deepseek-v4.1-flash | stream | 200 | 131****5356/(74b70350) |
TTFB=3106ms | tok=139 think=17 | 138.2tok/s | cache=99% | total=4.1s | pre=57ms do=2912ms effort=max
rid=req-b51a30140be8bda9 | out=success | try=1 | credit=0.2600 | src=155.94.133.38
ua="Go-http-client/2.0" |`
Pattern: `container | seq | time | key=value | …`, pipe-delimited, no colouring.

**Card `配置文件`:** header title `配置文件`, then a two-tab strip: `docker-compose文件内容` (active, dark) and
`跳转目录` (gray — likely a sibling tab or a link into the file manager).

- Code editor: line-number gutter 1…14, monospace ~12 px, light background, syntax in plain dark text.
- Content shows a real compose file: `services:` → `wb2api:` → `image: ghcr.io/misakano7545/workbuddy2api-panel:latest`,
  `container_name: workbuddy2api`, `restart: unless-stopped`, `user: "${PUID:-10001}:${PGID:-10001}"`,
  `environment:`, plus **multi-line Chinese comments** explaining uid/pid `/auths/.json.tmp` permission-denied
  cases (root vs non-root, `sudo chown -R 10001:10001`, `PUID=$(id -u) PGID=$(id -g) docker compose up`).
- Second editor block below, labeled `.env`, line `1` with an empty content area → the page edits both files.
- `保存` solid green button anchored bottom-right of the editor card.

---

## 7. `网络` — networks (`06`)

**Purpose:** list/clean/create Docker networks.

Toolbar: `添加网络` (solid green), `清理网络` (outline), `需求反馈` (green link). Right: gear icon only —
**no search box and no status filter** on this page.

Table:

| # | Column | Content |
| --- | --- | --- |
| 0 | (checkbox) | selection |
| 1 | `网络名` | `komari_default`, `bridge`, `docker_default`, … |
| 2 | `设备` | `bridge` for every row |
| 3 | `ipv4网络号` | CIDR, e.g. `172.28.0.0/16` |
| 4 | `ipv4网关` | e.g. `172.28.0.1` |
| 5 | `标签` | Truncated label text, e.g. `com.docker.compose.config-hash:b678da0b`; empty for the built-in `bridge` |
| 6 | `创建时间` | `2026-12-03 12:56:26` |
| 7 | `操作` | `删除` (single green link) |

Rows (10 of 14): komari_default · class-schedule_default · bridge · adguardhome_default ·
workbuddy2api-panelq_default · new-api_default · aimili-vpngate-docker_default · 3x-ui_default ·
hubproxy_default · docker_default. Subnets run downward 172.28 → 172.20, i.e. no sorting control is applied
(default creation-ish order).

Footer: batch bar + `共 14 条`, 2 pages.

Observation: the compose project in §6 is named `workbuddy2api-panel` while its network is
`workbuddy2api-panelq_default` (extra `q`). Both are transcribed as rendered; the discrepancy is recorded,
not explained.

---

## 8. `存储卷` — volumes (`07`)

**Purpose:** list/clean/create volumes; shows mount point and owning container.

Toolbar: `添加存储卷` (solid green), `清理存储卷` (outline), `需求反馈` (link). Right: gear icon; no search.

Table:

| # | Column | Content |
| --- | --- | --- |
| 0 | (checkbox) | selection |
| 1 | `存储卷` | Anonymous volume = full 64-char hash, **wraps onto 2 lines**; named volume = `class-schedule-data` |
| 2 | `挂载点` | `/var/lib/docker/volumes/<name>` (clipped at column boundary) |
| 3 | `所属容器` | `class-schedule` for the named volume; **empty** for the anonymous one |
| 4 | `设备` | `local` |
| 5 | `创建时间` | `2026-11-20 12:58:42` |
| 6 | `标签` | `com.docker.volume.anonymous:` / `com.docker.compose.config-hash:493659ad` (clipped) |
| 7 | `操作` | `删除` |

Only 2 rows (`共 2 条`), matching the overview's `存储卷数量 2` / `占用空间7.329MB`.

Contrast worth noting: the anonymous volume's 所属容器 is blank even though the volume is in use — the
used-by relation is not resolved consistently with the local-images page, which does resolve it.

---

## 9. `仓库` — registries (`08`)

**Purpose:** manage image registries (credentials/mirrors).

Toolbar: `添加仓库` (solid green), `需求反馈` (link). Right: gear icon. No search, no cleanup action.

Table: `URL` (very wide column) · `用户` · `仓库名` · `操作`. Footer: `共 1 条`, single page.

Single row: `docker.io` / (empty 用户) / `docker官方库` / (empty 操作). So the built-in registry is listed
but exposes **no row action** (no delete/edit link rendered), which is consistent with it being
non-removable; whether a disabled control exists is not observable.

---

## 10. `设置` — Docker settings (`09`)

**Purpose:** daemon-level configuration. Layout is a **two-column label/value form** (label column ~180 px,
left-aligned; value column starts ~x=150), one row per setting, generous ~58 px row height. No submit/save
button at page level — every row submits itself with an adjacent green action button.

| Row label | Control(s) | Adjacent action | Hint / note text |
| --- | --- | --- | --- |
| `服务状态` | `当前状态: 开启` in green + caret | `停止`, `重启` (outline) | — |
| `加速URL` | text input, value `https://docker.1ms.run` | `设置` (green) | `>>帮助` link + `*提示: 检测到您上次拉取镜像出现异常，请尝试添加推荐的加速站: https://docker.1ms.run` |
| `docker compose` | text input, value `/usr/bin/docker-compose` | `修改` (green) | `*docker compose路径` |
| `私有仓库` | textarea, placeholder `Docker私有仓库地址` (~4 lines visible) | `修改` (green) | — |
| `日志切割` | toggle (off) | `设置` (green) | `*切割文件大小0MB，保留份数0份` |
| `ipv6` | toggle (off) | `ipv6地址配置` (green) | `*此ipv6范围将会在默认的bridge网络中使用，启用或关闭ipv6后需要重启docker，请确保可以重启docker再操作` |
| `iptables` | toggle (**on**) | — | `*Docker 对 iptables 规则的自动配置` |
| `live_restore` | toggle (off) | — | `*开启后Docker守护进程发生意外停机或崩溃时保留正在运行的容器状态` |
| `cgroup driver` | radio group `cgroups` / `systemd` (systemd selected, green dot) | — | — |
| `配置文件` | — | `打开配置文件` (green) | — |
| `Docker代理` | toggle (off) | `设置代理` (green) | — |
| `应用商店目录` | text input, value `/www/dk_project` | `修改` (green) | — |
| `卸载Docker` | — | `卸载` (**outline**, not red — the only destructive control on the page) | — |

Pattern: the row is read-only until its own action button is pressed — inputs look editable but each carries a
paired 修改/设置 submit, so edits are per-row commits rather than a page-level save. Hint texts are gray,
prefixed with `*`, and inline to the right of the action button (not beneath the control).

Anomalies visible: `日志切割` shows `切割文件大小0MB，保留份数0份` while its toggle is off (stale/hidden
config values); `私有仓库` textarea is tall but shows a placeholder only.

---

## 11. Cross-page data model surfaced by the UI

| Entity | Identity shown | Relations rendered |
| --- | --- | --- |
| Container | name + 12-char ID (full ID in tooltip) | image, port mappings, status, CPU/mem live metrics, owning compose project |
| Image | 12-char ID + reference (`<none>` when dangling) | size, created, consuming containers (chips) |
| Online image | name | stars, source (`官方`), description |
| Compose project | project dir/name | container count (`容量数量`), containers, runtime log, `docker-compose.yml` + `.env` files, editable note |
| Network | name | driver, subnet, gateway, labels, created |
| Volume | name/hash | mount point, owning container, driver, labels, created |
| Registry | URL | user, display name |

Counts cross-check across pages: 容器 8 = 8 table rows; 镜像 15 = `共 15 条`; 网络 14 = `共 14 条`;
存储卷 2 = `共 2 条`; 编排 8 = 8 sidebar items; 仓库 1 = `共 1 条`. The overview cards are therefore real
aggregates of the same collections, not decorative numbers.

---

## 12. UX patterns

### 12.1 Navigation and page frame

1. **1Panel-style horizontal top tabs**, 11 items, no icons, no left rail; active state = green text + green
   underline. Works at 1730 px; no overflow/scroll affordance visible.
2. **No page titles.** Each page opens directly on its action toolbar; context comes from the active tab.
   Only `总览` and `05` introduce section titles inside the body.
3. **Right-anchored edition badge** (`企业版`) is constant, independent of Docker context.
4. **Per-page gear button** on all list pages except `03`; it is the only place a "list/display settings"
   concept could live (function not observable).

### 12.2 Layout grammar

| Pattern | Pages | Notes |
| --- | --- | --- |
| Stat cards + card grid | `01` | 6 stat cards, 6 container cards/row |
| Flat data table | `02`, `03`, `04`, `06`, `07`, `08` | identical header/footer chrome |
| Master–detail two-pane | `05` | fixed ~250 px list + flexible detail |
| Label/value settings form | `09` | per-row action buttons |

Card grid vs table is a deliberate split: the overview is for *monitoring* (glanceable live metrics), every
other page is for *operating* (sortable columns, row actions, batch ops). Both are used for the same entity
(containers), which is the single most distinctive UX decision in the reference.

### 12.3 Tables

- Borderless body, hairline row separators only, light gray sticky-looking header (`#F6F6F6`), gray header
  text, left-aligned columns, right-aligned `操作` column.
- **Leading checkbox column** on every table except `03` (online catalog) — batch operations are a
  first-class pattern on local resources and absent on remote catalog data.
- Row actions are compact **text links with thin `│` separators**, all in the same green, including
  destructive `删除`. No icons, no red, no kebab-only menus (except `更多 ▾` on `02`).
- Truncation: `…` for long names, full value in tooltip (`02` container ID); volume hashes wrap instead.
- Sort affordance only rendered on `02`'s `状态` (`▾`), so sorting is not a global table feature here.

### 12.4 Batch operations

Distinctive three-part footer bar on every local-resource table:

`[ ] select-all` → `请选择批量操作 ▾` (placeholder select) → `批量操作` button in muted green.

- The action list lives *inside* the select, so the destructive verb is chosen after rows are selected; the
  button stays visually disabled until then.
- `05` uses a different variant: row checkboxes with a sticky `批量删除` button at the bottom of the master
  pane (no action select) — batch delete only.

### 12.5 Pagination bar

Right-aligned cluster, identical on all tables:
`‹ prev` · numbered pages (active page = solid green square) · `…` for long ranges (`03`: 1–6 … 18) ·
`10条/页 ▾` · `共 N 条` · `前往 [ n ] 页`.
Page size is a fixed 10 in every capture; the select implies other options exist.

### 12.6 Status indicators

| Indicator | Form | Where |
| --- | --- | --- |
| Running (card) | 8 px solid green dot, top-right of the name row, no text | `01` |
| Running (table) | green text `运行中` + small right caret (dropdown) | `02` |
| Running (list/pill) | light-green pill with green border, green text `运行中` | `05` sidebar, `05` container row |
| Service state | `当前状态: 开启` green text + caret | `09` |
| Toggle state | green track + white knob (on) / gray track (off) | `09` |
| Radio selection | green filled dot + green label | `09` (`systemd`) |

No stopped/exited/error/paused states are visible anywhere in the set, so **no red/amber status palette is
demonstrated**. Likewise CPU/memory bars have a single green fill with no threshold colouring.

### 12.7 Resource meters

- Two-tier card meter: label + right-aligned numeric value on one line, thin track below, green fill,
  proportional width.
- CPU value = percentage; memory value = `used / limit` with unit strings on both sides.
- Bars have no ticks, no capacity text inside, and no warning colour — purely comparative.

### 12.8 Terminal / logs

- Entry points: `终端` + `日志` per row (`02`) and per container (`05`).
- `05` renders logs inline in a dark terminal pane (monospace, dark background, no wrap) — logs are a
  *page region* there, not a modal.
- Terminal is never shown open; only its launch button. Whether it opens a drawer, modal, or new page is
  not observable.

### 12.9 Create / edit entry points

| Entry | Page | Dialog captured? |
| --- | --- | --- |
| `创建容器` | `02` | no |
| `创建容器` per row of `03`/`04` | `03`, `04` | no |
| `拉取` (pull) | `03` | no |
| `从仓库中拉取` / `导入镜像` / `构建镜像` | `04` | no |
| `推送` / `导出` | `04` | no |
| `添加容器编排` / `编排模板` | `05` | no |
| `添加网络` / `添加存储卷` / `添加仓库` | `06`, `07`, `08` | no |
| `保存` (compose/env editor) | `05` | inline editor, not a modal |
| `点击编辑备注` (project note) | `05` | inline edit |

All dialogs are **not observable** — field lists, validation, and post-create behaviour must come from the
implementation, not from these references.

### 12.10 Confirmations and destructive safety

- Not a single confirmation dialog is captured. Destructive verbs (`删除`, `清理容器`, `清理镜像`,
  `清理网络`, `清理存储卷`, `重建`, `卸载`, `批量删除`, `卸载Docker`) are styled as ordinary outline buttons or
  green text links; only `卸载` on `09` is visually distinct, and that is a plain outline button, not red.
- Implication for the redesign: the reference gives **no visual language for danger**, so confirmations must
  be specified deliberately rather than copied.

### 12.11 Search / filter affordances

- Search exists on `01` (name or image), `02` (name/ID/image), `03` (image name), `04` (name/ID/using
  container), `05` (keyword over project list). `06`, `07`, `08`, `09` have none.
- Placeholders document the searchable fields — a consistent convention.
- Only `01` has a structural filter (`全部` select); `03` has the search split-button caret; nothing else
  exposes filters. Column-level filtering, date ranges, and multi-select facets are absent from the set.
- Refresh is manual and explicit (`01` circular-arrow button); no auto-refresh indicator or "updated at"
  timestamp is rendered anywhere.

### 12.12 Empty, loading, error states

Not captured. Every table in the set is populated (`共 N 条` ≥ 1). One near-empty state is inferable from
`08` (single row, empty 用户/操作 cells), but no empty-state illustration or copy is shown.

### 12.13 Density and typography

- Font sizes track a compact admin scale: nav ~14, table body ~13, card name ~18, stat number ~28,
  section title ~20, hints ~12.
- Neutral text `#333`/`#555`; secondary/meta gray; green used exclusively for interactive/positive states.
- Toolbar buttons: solid green = create/primary (exactly one per page, always first), outline = secondary or
  bulk maintenance, green text = tertiary (feedback, help, row actions).

---

## 13. Feature checklist implied by the screenshots

Legend: `[x]` = behaviour/control directly visible; `[~]` = entry point visible but target UI not captured;
`[ ]` = implied by a visible affordance but content unverifiable.

### Overview

- [x] Aggregate counts: containers, compose projects, images, networks, volumes, registries
- [x] Storage footprint per entity kind (`占用空间` for containers / images / volumes)
- [x] Collapsible `资源概览` section
- [x] Container wall with live CPU % and memory used/limit per container
- [x] Status dot per container
- [x] Filter containers by state (`全部` select)
- [x] Search containers by name or image
- [x] Manual refresh of the live metrics
- [ ] Auto-refresh / polling interval (no evidence)
- [ ] Drill-down from a card to container detail (no click affordance rendered)

### Containers

- [x] Tabular list with name, short ID, state, image, host→container port mappings
- [x] Full container ID on hover (tooltip)
- [x] State column with dropdown affordance / sort caret
- [x] Per-row actions: manage, terminal, delete, more-menu
- [x] Batch selection + batch action selector + batch execute
- [~] Create container dialog
- [~] Log management page/entry (`日志管理`)
- [~] Bulk prune (`清理容器`)
- [~] Security scan (`安全检测`)
- [x] Pagination with page size, total, jump-to-page
- [ ] State-change actions (start/stop/restart) — reachable only via `状态▾`/`更多▾`, contents not captured

### Online images

- [x] Catalog list with popularity (`Start数`), source (`官方`), Chinese description
- [x] Keyword search + search split button (source/scope selector not captured)
- [x] Per-row: create container from image, view summary (`简介`), pull
- [x] Large-result pagination with ellipsis windowing (175 records)

### Local images

- [x] List with short ID, reference, size, created time, consuming containers
- [x] Dangling images surfaced as `<none>`
- [x] Tag/build history visible in reference names (`:rollback-<date>`)
- [x] Per-row: create container, push, export/download, delete
- [x] Toolbar: pull from registry, import (load), build, jump to online catalog, prune
- [x] Batch selection
- [~] Import / build / push / export dialogs

### Compose projects

- [x] Master project list with per-project state and selectable rows
- [x] Per-project inline note editing (`点击编辑备注`)
- [x] Project detail header with created time and container count (`容量数量`)
- [x] Lifecycle group: stop, restart, update image, rebuild, backup, delete
- [x] Project container listing with status, container ID, ports
- [x] Per-container terminal and log buttons
- [x] Inline runtime log pane (dark, monospace, pipe-delimited)
- [x] Compose file viewer/editor with line numbers
- [x] Second file tab/`.env` editing
- [x] Explicit `保存` for edited files
- [x] `跳转目录` (jump to project directory)
- [x] Batch delete of projects from the master pane
- [~] `添加容器编排` (compose import/create)
- [~] `编排模板` (template gallery)
- [~] `更新镜像` / `重建` / `备份` flows

### Networks

- [x] List: name, driver, IPv4 subnet, gateway, labels, created
- [x] Delete per row
- [x] Batch selection + batch action
- [x] Create (`添加网络`)
- [x] Cleanup unused (`清理网络`)
- [ ] Search/filter (absent)

### Volumes

- [x] List: volume name/hash, mount point, owning container, driver, labels, created
- [x] Anonymous vs named volume distinguishability (hash vs friendly name, label prefix)
- [x] Delete per row
- [x] Batch selection
- [x] Create (`添加存储卷`), cleanup (`清理存储卷`)

### Registries

- [x] List: URL, user, display name
- [x] Built-in `docker.io` entry flagged as `docker官方库` with no row action
- [x] Add registry (`添加仓库`)
- [x] Batch selection (even with one row)
- [ ] Edit/delete of a custom registry — no row action rendered on the sample; unverifiable
- [ ] Credential entry UI (only reachable through the add dialog)

### Docker settings

- [x] Daemon service state with stop / restart
- [x] Registry mirror URL with recommended-mirror warning
- [x] `docker compose` binary path override
- [x] Private registry address (textarea)
- [x] Log rotation (size / retain count) with a separate config button
- [x] IPv6 enable + address range config, with restart warning
- [x] iptables auto-config toggle
- [x] `live_restore` toggle
- [x] cgroup driver selection (`cgroups` / `systemd`)
- [x] Open daemon config file (`打开配置文件`)
- [x] Docker proxy toggle + proxy settings
- [x] App-store directory override (`/www/dk_project`)
- [x] Uninstall Docker
- [ ] Restart-required gating / apply-and-restart flow (only hinted in copy)

### Cross-cutting

- [x] Global edition badge (`企业版`)
- [x] Per-page feedback link (`需求反馈`) and a help link (`>>使用帮助`)
- [x] Per-page list settings gear (function unverified)
- [x] Consistent table footer: batch bar, pager, page size, total, jump
- [x] Status colour system limited to green/neutral
- [ ] Confirmation dialogs for every destructive verb (none captured)
- [ ] Toast/notification surface (none captured)
- [ ] Loading skeletons / spinners (none captured)
- [ ] Empty states (none captured)
- [ ] Permission/disabled affordances by role (none captured)
- [ ] Multi-host / node selector (absent — all pages appear single-daemon)

---

## 14. Defects and open questions to resolve before rebuilding

| # | Observation | Risk if copied blindly |
| --- | --- | --- |
| 1 | Multiple port pills overflow under the `操作` column (`02`, 3xui_app / aimilivpn rows) | Mappings become unreadable exactly for the containers that need them most |
| 2 | Destructive actions (`删除`, `清理*`, `批量删除`, `卸载`) get no danger styling | Accidental deletion; no visual pause before an irreversible op |
| 3 | No confirmation dialog is evidenced anywhere | Cannot assume the reference has any; must be designed explicitly |
| 4 | `所属容器` empty for the in-use anonymous volume (`07`) while `04` resolves used-by correctly | Inconsistent relation modelling between volumes and containers |
| 5 | Registry table shows an empty `操作` column for the only row (`08`) | Either a rendering gap or an intentional lock on `docker.io`; needs a decision |
| 6 | `日志切割` shows `0MB / 0份` while disabled (`09`) | Misleading config values shown as if effective |
| 7 | Compose project `workbuddy2api-panel` vs network `workbuddy2api-panelq_default` (`05` vs `06`) | Naming source ambiguity; verify which string the panel actually owns |
| 8 | Nav strip mixes `应用商店` / `网站` with Docker tabs while `总览` shows Docker stats | Unclear information architecture; do not hard-code 11 tabs without confirming scope |
| 9 | Only one status value (`运行中`) appears in the whole set | The stopped/exited/created state vocabulary is unknown |
| 10 | All dialogs, toasts, and empty states are missing from the evidence | Any field-level requirement must be sourced from the app, not from these images |

## 15. Scope statement

This document is analysis-only. Files read: the nine PNGs in `.tmp-refs/`; derived crops were written by the
vision toolkit to `.dsh-vision-toolkit/artifacts/` (tool output, not project content). No file outside this
document was created or modified in the repository.

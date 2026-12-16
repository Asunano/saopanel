# P5 panel 本地领域逻辑盘点

> 日期：2026-12-06（UTC）。基线：`9d4a759` + 工作区未提交改动。
> 范围：`internal/modules/{site,appstore,cron,database,docker,redis,system,security,takeover,terminal,file,logs}`、
> `internal/api/*` 中非 BFF 的领域读写、`internal/jobs` panel 队列、panel 领域表 `sp_*`。
> 口径：本文件是 P5d/P6 的输入，不是迁移完成报告。只做静态代码盘点，未改代码、未跑 E2E；
> 文中“agent v1”指 `internal/agentcore` 的 `/v1` HTTP 路由（`internal/agentcore/routes_manifest.go`），
> 不把仅经 nodehub tool 调用的路径算作 v1。

## 1. 结论摘要

- **默认单源只覆盖四域**：`site`、`appstore`、`redis`、`system` 默认 owner 是 agent，旧 `/api/<module>`
  默认 410；`cron`、`database`、`docker`、`security`、`takeover`、`terminal`、`file`、`logs`
  **没有单源开关，旧模块默认仍然挂载**，同时 v1 BFF 也挂载，存在两套入口。
- **panel 进程仍有真正的本地副作用**：文件模块直接写/改/删本地文件系统（含 `chown`），
  database 模块直连数据库执行 DDL/账号 SQL/查询并保存 DSN 文件，logs 模块本地切日志/自备份并
  `journalctl`，site/appstore/cron 模块仍写 panel `sp_*` 表；site/appstore 默认只关 HTTP 挂载，后台 `Start` 仍会运行（见 §3 注）。
- **多数“节点操作”已经不在 panel 进程执行**：Docker 容器/镜像/网络/卷/compose、system、redis、
  takeover、security 写、site/appstore 的节点侧动作，均由 panel 模块校验后调用 agent；但它们的
  **旧 `/api/<module>` 入口和 panel 侧 DB/编排仍在**。
- **agent v1 的缺口集中在**：database 的引擎 DDL/schema/query/management/trash/源注册；
  file 的 `chown` 与 `move`；cron 的 root 二次确认；docker 的 build/load/host；logs 的 lifecycle；
  jobs 的创建（agent v1 只有 list/get/logs/cancel）。
- **最高风险不是“旧代码多”，而是 panel 仍有可绕过审批的写入口**：`POST /api/jobs` 由 panel
  权威创建 `cron_run`/`backup` 等任务，`operator` 角色在代码路径上可提交 `run_as=root` 的任意
  argv，也可把任意可读绝对路径备份到任意可写绝对路径；agent v1 的 `cron.write` 也不校验
  panel 旧模块的“输入任务名确认”。

## 2. 判定标准

| 标签 | 含义 |
|---|---|
| 本地权威写 | panel 进程自己写 DB、文件、执行 SQL/命令，或自己持有唯一状态；不是“HTTP 路径看起来像 BFF”。 |
| panel BFF | panel 只做认证/角色/审计/参数校验和转发，领域事实由 agent 返回。 |
| agent v1 | `internal/agentcore` 有对应 `/v1` 路由；仅 nodehub tool 调用记为“tool，无 v1”。 |
| panel 自算读 | 读的是宿主/节点事实，但 panel 自己读 `/proc`、`/etc`、本地日志、panel DB 后聚合。 |
| 可保留 | 身份、会话、配置、审批、UI 导航、panel 自身数据等不构成“节点领域操作”的逻辑。 |

## 3. 当前 owner 与挂载面

`internal/api/router.go:257-305` 只对 `site`/`redis`/`system`/`appstore` 在 agent 模式下跳过旧模块并
挂 410；其余模块无论 owner 如何都挂载。`internal/api/nodes_proxy.go:54-63` 同时为
`agentReadKinds`（files/logs/sites/jobs/services/processes/redis/docker/images/networks/volumes/
apps/containers/security/takeover/cron/database/compose）挂 v1 BFF。因此：

| 域 | 默认 owner | 旧 `/api/<module>` | v1 BFF | 当前形态 |
|---|---|---|---|---|
| site | agent | 410 `deprecated_endpoint` | 有 | 单源，panel 模块默认不可达 |
| appstore | agent | 410 | 有 | 单源，panel 模块默认不可达 |
| redis | agent | 410 | 有 | 单源，panel 模块默认不可达 |
| system | agent | 410 | 有 | 单源，panel 模块默认不可达 |
| cron | 无开关（旧模块 + v1 并存） | 200（panel） | 有 | 两套任务表/调度器/入口 |
| database | 无开关 | 200（panel） | 有 | v1 核心面 + 大量 legacy 面并存 |
| docker | 无开关 | 200（panel BFF/tool） | 有 | v1 全量 + build/load/host legacy |
| security | 无开关 | 200（panel 读 + agent 写） | 有（写） | 读在 panel，写在 agent |
| takeover | 无开关 | 200（panel BFF） | 有 | 基本是旧路径 BFF |
| terminal | 无开关 | 200（panel 票据/WS） | 有（ticket/WS） | panel 票据 + agent PTY；两套票据 |
| file | 无开关 | 200（panel 本地 FS） | 有 | 前端走 v1；旧模块与 AI tool 仍本地 |
| logs | 无开关 | 200（panel 本地读/lifecycle） | 有（读/审计） | 前端读走 v1；lifecycle/自备份与 AI tool 在 panel |

默认值证据：`internal/config/site.go:10-15,58-62`、`internal/config/config.go:94-99`、
`internal/config/migrate.go:9-45`。开关拒绝证据：`internal/api/site_source.go:79-88`、
`internal/api/appstore_source.go:53-63`、`internal/api/nodes_proxy.go:58`。

**注意：`migrate.<module>` 只关 HTTP 挂载，不关模块 `Start`。** `cmd/saopanel/serve.go:211-220`
对每个 enabled 模块调用 `Start`（`internal/core/supervisor/supervisor.go:102-116`），与 owner 无关。
因此即使 `site.source=agent` / `appstore.source=agent`，panel 的 site reconciler、证书续期、
trash 清理、appstore 索引刷新和 `StartBoot` 仍会运行；cron 调度器、database 的 remote backup
loop、file trash purge、logs lifecycle/selfbackup 同样始终启动。详见 4.1 的“后台维护循环”行。

## 4. 操作矩阵

### 4.1 panel 本地权威写（DB / 文件 / SQL / exec）

| domain | 操作 | 当前实现位置 | 是否已有 agent v1 | 迁移优先级 | 风险 | 备注 |
|---|---|---|---|---|---|---|
| file | 写文件、建目录、rename、copy、delete、compress、extract、trash | panel `internal/modules/file/tools.go:228-324`、`service_archive.go:47,137`、`http_v2.go:61-174`；写入经 `internal/core/safety/pipeline` | 有（除 chown/move） | P1 | 高 | 前端文件页已走 `/api/v1/files`，但旧 `/api/file` 与 AI `file.*` tool 仍直接操作 panel 本地 FS；`file.move` 只是 panel 侧 rename 别名（`tools.go:289-324`） |
| file | `chown`（属主/属组） | panel `internal/modules/file/service_perm.go:125`、`http_v2.go:82`；pipeline `OpChown` | **无**；agent 明确“chown is not in v1 (§9.6)” | P1 | 高 | 证据：`internal/agentcore/api_files_write_ops.go:273`。P4 已列非目标，但它是真实本地写 |
| database | 服务器/库表的引擎 DDL（CREATE/DROP DATABASE） | panel 直连引擎：`internal/modules/database/server_databases.go:105-160,283-302`；`users_manage.go:248-316`；`clone.go:35-57` | **部分/不完整**：agent v1 的 schema create/delete 只写 `sp_databases` 行；`internal/agentcore/api_database_write.go:80-120` 无引擎 DDL | P1 | 高 | UI 的 `createServerDatabase` 已切 v1，但 v1 只登记行，不执行引擎 DDL；panel legacy 仍是正常管理员建库路径。agent job 的 clone 失败清理另有 `DROP`（`internal/jobs/database.go:160-180`），不属于 v1 API |
| database | 账号/授权/改密（legacy `/api/database` 面） | panel 直连引擎：`users_account.go:73-279`、`users_manage.go:81-316`、`server_users.go:45-132`、`server_grants.go:57-211` | 有（P4d） | P1 | 高 | v1 已有 `database.user*`/`database.grant*`/`database.password`；legacy 是第二套实现，密码/DSN 不进日志的约束需两边一致 |
| database | schema 读取、preview、query、query-enabled | panel 直连 SQLite/MySQL/PG：`sqlite_schema.go:20-181`、`sqlite_query.go:27-146`、`remote_schema.go:42-308`、`remote_query.go` | **无** | P1 | 高 | 读的是节点数据库事实，但 SQL 在 panel 连接上执行；agent v1 无 schema/query 路由 |
| database | management enable/disable、admin DSN、secret 文件 | panel：`management.go:12-117`、`management_local.go`、`secrets.go:35-192`；`state/secrets/databases/*` | **无** | P1 | 高 | DSN 目前 panel 落盘（0600、未加密）；agent 另有 `db_secrets.go`。两套 secret store |
| database | 源注册、probe、注销、trash（恢复/永久删除） | panel：`service.go:176-286`、`probe.go:127`、`trash.go:53-140`、`trash_store.go:23-97`；表 `sp_database_sources` 的 `deleted_at` | **无** | P1 | 高 | P4 非目标；trash 只保留 panel 注册与 DSN，不涉及目标库 |
| database | backup/clone/import 的 panel 侧目录、catalog 与作业提交 | panel：`backup.go:74-171`、`server_backups.go`、`clone.go`、`import.go`、`server_store.go:235-345`；写 `sp_database_server_backups`，作业走 `internal/jobs` 后在 agent 子进程执行 | 有（backup/restore）；clone/import 无 v1 | P1 | 中 | 实际 dump/import 在 agent 子进程；panel 仍是 catalog/目录/审批所有者。agent 表名是 `sp_database_backups`，panel 是 `sp_database_server_backups` |
| site | panel 模式下的站点 CRUD、版本、证书、trash、备份、站点库绑定 | panel：`internal/modules/site/change.go:114-231`、`service_trash.go:42-140`、`cert_service.go:87-304`、`backup.go:94-160`；写 `sp_sites`/`sp_site_versions`/`sp_site_trash`/`sp_site_certificates`/`sp_site_backups`/`sp_site_databases` | 有（P3/P4） | P3 | 中 | 默认 `site.source=agent`，旧模块 410；panel 模式是显式开发回退。节点侧 `site.apply`/证书仍调 agent（`change_node.go:55-66`、`cert_service.go:311`） |
| appstore | panel 模式下的 ledger、index 缓存、安装/升级/生命周期 | panel：`module.go:147-158`、`catalog.go:24-72`、`index_http.go:25`、`job.go:34-120`；写 `sp_appstore_installed`；缓存写 `state/appstore/manifests` | 有（P4b） | P3 | 中 | 默认 `appstore.source=agent`，旧模块 410；panel 模式仍把安装作业交给 agent job runner |
| background | site reconciler / 证书续期 / trash 清理；appstore index 刷新 / `StartBoot`；database remote backup loop；file trash purge；logs lifecycle/selfbackup | `site/module.go:292-305`；`appstore/boot.go:36-39`、`appstore/boot.go:44-85`；`database/service.go:120-136`；`file/module.go:73-78`；`cmd/saopanel/maintenance.go:19-53`；`cmd/saopanel/serve.go:211-220` | site 部分（reconcile/cert）有 v1 数据面，但后台循环没有 v1 owner；appstore index/boot 有 v1；database remote loop/file/logs 无 | P1 | 高 | `migrate.*` 不关 `Start`：agent owner 下 panel 仍可能写 `sp_site_*`/发 app job/扫 trash。必须按 owner 跳过后台循环 |
| cron | 任务 CRUD、启停、run-now、历史、内部调度器 | panel：`internal/modules/cron/tasks.go:29-180`、`module.go:83-138`、`SetJobs` 启动 scheduler；表 `sp_cron_tasks`；`cmd/saopanel/cron.go:43-100` 为 crond 入口 | 有（tasks/run/runs/scheduler） | P1 | 高 | 无单源开关，panel 与 agent 各有一套任务表/调度器；v1 任务不会进 panel 调度器，legacy 任务不会进 agent 调度器 |
| cron | root save/toggle/run/root-approval | panel：`rootgate.go:60-170`、`http.go:85-220`；`run_as=root` + 输入任务名 + destructive approval | **部分**：agent v1 接受 `run_as:"root"`（`api_cron_write.go:243-255`、`pkg/agentapi/cron.go:23-49`），但无输入名确认/root approval | **P0** | 高 | 旧 panel 路径有二次确认；BFF `/api/v1/cron/tasks` 直接转发，未补确认，形成安全回归 |
| logs | lifecycle（轮转/压缩/删除） | panel：`internal/modules/logs/lifecycle_http.go:41-80`、`internal/loglife/rotate.go:19-263`、`prune.go` | **无** | P3（panel 自用可保留） | 中 | P4 非目标。操作对象是 panel 宿主日志，不是节点领域；但仍是本地文件删除/重命名 |
| logs | panel-backups（面板自备份/恢复） | panel：`internal/modules/logs/backup_http.go:19-60`、`internal/selfbackup/selfbackup.go:190-255`、`create.go:26-286` | **无** | P3（panel 自用可保留） | 中 | P4 非目标；是 panel 自身 DB/文件备份，建议明确命名/隔离为 panel-own，不要与节点备份混在一起 |
| jobs | panel 队列（`jobs`/`job_attempts`/`job_logs`）与作业创建 | panel：`internal/jobs/store.go:75-341`、`service.go:40-200`、`internal/api/jobs.go:56-190`；执行经 `internal/jobs/executor.go:61-87` 转 agent nodehub | **部分**：agent v1 有 list/get/logs/cancel，**无 create**（`routes_manifest.go:174-180`） | P1 | 高 | panel `/api/jobs` 是唯一 HTTP 作业创建入口；agent v1 的 job 表和 panel job 表不是同一份，`/api/v1/jobs` 看不到 panel 队列作业 |
| jobs | `POST /api/jobs` 任意 spec（`cron_run`/`backup`/`database_*`） | panel：`internal/api/jobs.go:56-110`、`internal/jobs/validate.go:13-32`、`internal/jobs/types.go:200-350` | 无对应 v1 create | **P0** | 高 | `operator` 在 `allowRisk(RiskWrite)` 路径上可提交；`cron_run` 可带 `run_as=root` + 任意 argv；`backup` 可指定任意绝对 target/dest。绕过 cron root 确认与领域审批 |
| docker | build/load 的 panel 上传暂存 | panel：`internal/modules/docker/http_images_extra.go:129-175`、`images.go:97-141,150-166`；上传落 `state/images/inbox` 后调 agent tool | **tool，无 v1**：agent 有 build/load action，但无 `/v1` 路由 | P2 | 中 | P4 非目标（D2）；4 GiB 上传经 panel 进程/磁盘，依赖 panel-agent 同机路径可读 |
| docker | host status/install | panel：`internal/modules/docker/host.go:21-42`、`http_host.go:17-40`；调 agent `docker.host*` tool | **tool，无 v1** | P2 | 中 | P4 非目标；宿主安装是明确的面板宿主编排动作，迁移时需决定归 agent 还是独立 panel-host 模块 |

### 4.2 只读但 panel 自己算（不是 agent 提供）

| domain | 操作 | 当前实现位置 | 是否已有 agent v1 | 迁移优先级 | 风险 | 备注 |
|---|---|---|---|---|---|---|
| security | baseline 聚合（SSH/端口/防火墙/证书/磁盘/2FA） | panel：`internal/modules/security/baseline.go:17-30`；聚合 `ssh.go:17`、`ports.go:41`、`firewall.go:18`、`store.go:13-71`、`disk_*.go` | **无**（仅 firewall inspect 与 ssh harden） | P1 | 高 | 前端仍 fetch `/api/security/baseline`（`web/src/api/security.ts:280`）；主机事实从 panel 宿主读，跨节点时是错误事实源 |
| security | ports（`/proc/net/*` + `/proc/<pid>`） | panel：`ports.go:41-290`，读 `d.ProcRoot` | **无** | P1 | 高 | 纯宿主事实；应走 agent 的 `/v1/security/ports` 或 system/inventory |
| security | ssh audit（sshd_config + Include） | panel：`ssh.go:17-100`、`ssh_parse.go`，读 `SSHConfigDir` | **无**（v1 只有 harden） | P1 | 高 | 同上；跨节点读的是 panel 宿主 SSH 配置 |
| security | firewall status/rules 的本地文件检测 | panel：`firewall.go:18-200`；`/api/security/firewall/status`、`/rules` GET | **部分**：v1 `GET /v1/security/firewall` 提供 inspect | P1 | 中 | 写路径已 v1；读路径仍 panel 本地检测，且 P4 D15 记录 BFF 丢弃 confirm/plan_token、hostname 校验只在浏览器 |
| security | 证书健康度（读 `sp_site_certificates`） | panel：`internal/modules/security/store.go:13-68` | **无**（agent site v1 有证书读） | P1 | 中 | `site.source=agent` 时 panel 表可能为空/旧；security 页面会给出错误的证书健康度 |
| security | 登录会话/2FA 状态 | panel：`logins.go:21`、`store.go:71-160`，读 panel `sessions`/`auth_totp`/`users` | 不适用 | KEEP | 低 | panel 自身身份数据，不是节点领域 |
| database | schema/preview/query 的读取计算 | panel 直连 DB：`sqlite_schema.go`、`remote_schema.go`、`sqlite_query.go`、`remote_query.go` | **无** | P1 | 高 | 与 4.1 的写是同一连接层；读也不能留在 panel |
| logs | sources/tail/query/summary/errors 的 legacy 本地读 | panel：`internal/modules/logs/http.go:50-160`、`tail.go:232`（`journalctl`）、`analytics.go` | 有（`/v1/logs/*`） | P2 | 中 | 前端读已切 v1；旧 `/api/logs/*` 与 AI `logs.*` tool 仍本地读 panel 宿主，跨节点会读错机器 |
| redis | backup 列表/下载（读共享目录） | panel：`internal/modules/redis/backup.go:17-75`，`redisctl.ListBackups/OpenBackup` 读 `DataDir/state/backups/redis` | 有（`/v1/redis/backups` + download） | P2 | 低 | 默认 `migrate.redis=agent`，旧模块 410；panel 模式或旧模块恢复时仍是本地读 |
| site | 站点列表 extras（备份数、证书到期） | panel：`internal/modules/site/list_extra.go:89-117`，读 `sp_site_backups`/`sp_site_certificates` | 有（agent site backups/cert read） | P2 | 低 | 仅 `site.source=panel` 时走这里；agent 模式旧模块 410 |
| ai | 自动化巡检计数（sites/databases/backups） | panel：`internal/ai/automation/survey.go:39-64`，读 panel `sp_sites`/`sp_databases`/`sp_site_backups` | 无（应读 agent inventory/site/db） | P1 | 中 | `site.source=agent` 或 database v1 下，panel 表不是事实源，巡检数字会错 |
| system | `system.info`（面板版本/Go runtime/主机架构） | panel：`internal/modules/system/tools.go:28-36,206` | 不适用（面板自身信息） | KEEP | 低 | 只描述 panel 进程，可保留 |
| jobs | panel 队列的 list/get/logs | panel：`internal/api/jobs.go:38-120`、`internal/jobs/store.go` | **部分**：agent v1 有自己 job 表的读 | P2 | 中 | 两套 job 历史；v1 页面看到的是 agent job，panel 队列作业只出现在 `/api/jobs` |

### 4.3 已有 agent v1、旧路径基本是 BFF/可退休

| domain | 操作 | 当前实现位置 | 是否已有 agent v1 | 迁移优先级 | 风险 | 备注 |
|---|---|---|---|---|---|---|
| site | 站点 CRUD/版本/证书/trash/备份/克隆/站点库 | panel 旧模块已默认 410；v1 BFF `nodes_site*.go`、`nodes_site_databases.go` | 有（完整） | P3 | 低 | 保留 panel 模式仅作开发回退；P6 可删除 panel 模块/表 |
| appstore | ledger/catalog/index/refresh/六个动作 | panel 旧模块默认 410；v1 `nodes_apps.go` | 有（P4b） | P3 | 低 | 同上 |
| system | services/processes/action | panel 旧模块默认 410；v1 `nodes_system.go`；模块本身调 agent tool（`system/module.go:71-140`） | 有（完整） | P3 | 低 | 旧模块即使被 `migrate.system=panel` 打开，也只是 agent 的 BFF |
| redis | status/keys/delete/backup/create | panel 旧模块默认 410；模块调 agent tool（`redis/agent.go:36-75`） | 有（完整） | P3 | 低 | 除备份列表/下载的本地目录读 |
| takeover | runtimes/nginx status/adopt | panel 模块调 agent tool（`takeover/agent.go:25-45`） | 有（完整） | P3 | 低 | 旧 `/api/takeover` 是薄 BFF |
| security | firewall inspect/plan/schedule/get/undo、ssh harden | panel 模块调 agent tool（`security/agent.go:31-60`、`firewall_write.go`） | 有（P4a） | P2 | 中 | 写已 v1；读仍 panel 本地（见 4.2）；BFF confirm/hostname 问题见 P4 D15 |
| docker | 容器/镜像/网络/卷/compose 的读/写/下载/pull/push | panel 模块调 agent tool（`docker/agent.go:47-82`），v1 BFF `nodes_docker*.go` | 有（P4a 全矩阵） | P3 | 低 | 旧模块除 build/load/host 外基本是 BFF；可退休 |
| database | server CRUD、backup create/restore/download、users/grants/password | v1 `nodes_database_write.go`、`nodes_database_users.go`、`nodes_database_backup.go`；panel 旧模块仍在 | 有（P4d） | P1/P2 | 中 | v1 的 schema create 只登记行；backup 作业在 agent；legacy 仍有第二套 |
| file | v1 文件读写/上传/下载/trash | v1 BFF `nodes_proxy.go:36-47`、`nodes_files_write.go`；agent `api_files*` | 有（除 chown/move） | P2 | 中 | 前端已 v1；旧 panel 模块与 AI tool 仍本地 |
| logs | sources/tail/query/summary/errors/audit | v1 BFF `nodes_proxy.go:20-31`；agent `api_logs*` | 有 | P2 | 低 | 旧 panel 模块仍本地读；lifecycle 不在此列 |
| terminal | ticket/WS/容器终端 | panel `terminal/ticket.go:41-115`、`http.go:35-120`；PTY 经 nodehub 到 agent | 有（agent `/v1/terminal/tickets` + WS） | P2 | 中 | 两套 ticket；panel 的 2/node 限制与 session 绑定是会话逻辑，可保留在 BFF，但票据应统一 |
| jobs | list/get/logs/cancel | panel `/api/jobs` + agent `/v1/jobs`；panel 队列执行在 agent | 有（读/取消） | P2 | 中 | agent v1 无 create；两套 job 表/历史 |

### 4.4 纯 UI/会话/配置，可保留

| domain | 操作 | 当前实现位置 | 是否已有 agent v1 | 迁移优先级 | 风险 | 备注 |
|---|---|---|---|---|---|---|
| auth | 登录/会话/2FA/用户/API key | panel：`internal/api/auth*.go`、`sessions.go`、`users.go`、`apikeys.go`、`internal/auth/*` | 不适用 | KEEP | 低 | 面板身份，不是节点领域 |
| entrance | 入口路径/一次性入口 | panel：`internal/api/entrance*.go`、`internal/gate/*` | 不适用 | KEEP | 低 | UI/安全配置 |
| settings | panel.yaml/更新/远程备份配置 | panel：`internal/modules/settings`、`internal/api/settings*.go` | 不适用 | KEEP | 低 | 面板配置 |
| modules | 菜单/健康 | panel：`internal/api/modules.go` | 不适用 | KEEP | 低 | UI 导航 |
| approvals | 审批创建/批准/拒绝 | panel：`internal/api/approvals.go`、`internal/core/approval` | 不适用 | KEEP | 低 | 写操作的人类闸门；agent 也消费其 token |
| audit | panel 审计事件/链 | panel：`internal/core/audit`、`internal/modules/logs/audit_http.go` | 节点审计有 v1 `/v1/logs/audit` | KEEP | 低 | panel 自身事件保留；节点链走 v1 |
| ai | provider/channel/conversation/skills/docs | panel：`internal/ai/*`、`internal/api/ai*`、`mcp.go` | 不适用 | KEEP | 低 | 面板 AI 数据；但 AI 调用的领域 tool 仍可能落到 panel 本地模块 |
| monitor | metrics/alerts/channels | panel：`internal/metrics/*`、`internal/api/stream.go` | 不适用 | KEEP | 低 | 面板监控数据 |
| phpmyadmin | 反向代理到本地 phpMyAdmin | panel：`internal/api/phpmyadmin.go` | 不适用 | KEEP | 低 | UI 代理；数据库写发生在 phpMyAdmin 进程，不是 panel 领域逻辑 |
| system.info | panel 版本/运行时 | panel：`system/tools.go` | 不适用 | KEEP | 低 | 面板自述 |
| logs lifecycle/panel-backups | panel 自身日志轮转/自备份 | panel：`internal/loglife/*`、`internal/selfbackup/*`、`logs/lifecycle_http.go` | 无 | P3（建议隔离为 panel-own） | 中 | P4 非目标；若保留，应在命名/模块上与节点 log 域分开，避免被理解为节点操作 |

### 4.5 P4 已声明非目标、但仍属“操作逻辑”的项

| P4 非目标 | 当前实现 | 是否仍是操作逻辑 | 与原则的冲突 | 建议 |
|---|---|---|---|---|
| Docker image build/load | panel `docker/http_images_extra.go:129-175` 接收上传到 `state/images/inbox`，再调 agent tool `docker.image.build/load`；无 v1 路由 | 是：panel 持有上传暂存/文件路径，agent 执行 | panel 进程仍处理 4 GiB 级流式 body，且依赖同机路径 | P6-5：agent v1 流式 build/load（进度/取消），或独立 `dockerhost` 模块；panel 只转发 |
| Docker host status/install | panel `docker/host.go:21-42`、`http_host.go:17-40` 调 agent `docker.host*` tool；无 v1 路由 | 是：宿主安装动作由 panel 编排 | 宿主级操作不在 agent v1 契约内 | P6-5：明确归 agent（v1）或独立 panel-host 模块；不要混在节点 docker 域 |
| cron root（save/toggle/run/root-approval） | panel `cron/rootgate.go:60-170`、`http.go:85-220`：输入任务名 + destructive approval；agent v1 直接接受 `run_as:"root"`（`agentcore/api_cron_write.go:243-255`） | 是，且 v1 缺口造成双策略 | panel 旧路径有二次确认，v1/BFF 无；`POST /api/jobs` 又绕过两者 | P6-2：root 策略进 agent v1（confirm/专用 approval），或 v1 禁止 root；panel job API 移除 root |
| database trash/schema/query | panel `database/trash.go:53-140`、`trash_store.go:23-97`、`sqlite_schema.go`、`remote_schema.go`、`sqlite_query.go`、`remote_query.go`；agent v1 无这些路由 | 是：panel 直接读/写 DB 与 `sp_database_sources` | 事实源/凭据在 panel | P6-4：agent v1 增加 schema/query/trash；panel 退役 |
| file chown | panel `file/service_perm.go:125`、`http_v2.go:82`；agent v1 明确无 chown | 是：panel 直接 `os.Chown` | 写节点文件属主不在 agent | P6-3：agent v1 `files.chown` + 审批；panel 去本地实现 |
| logs lifecycle/panel-backups | panel `loglife/rotate.go:19-263`、`selfbackup/selfbackup.go:190`、`logs/lifecycle_http.go:41-80`、`backup_http.go:19-60` | 是：本地文件删除/重命名/DB 备份 | 属 panel 自身运维，不是节点领域；但与节点 logs 混在同一模块 | 可保留为显式 `panellogs`（P6-6 拆分）；不要作为 agent 节点日志能力 |

## 5. panel 领域表 `sp_*` 仍被哪些操作使用

panel DB 与 agent node DB 使用同名表，但不是同一份数据。下表只列 panel DB 侧的读者/写者；
agent 侧同名表由 `internal/core/{siterepo,cronrepo,appstorerepo,databaserepo}` 使用。

| 表 | panel 侧使用操作 | 当前实现位置 | agent v1 对应 | 备注 |
|---|---|---|---|---|
| `sp_sites` | site 模块 CRUD/版本提交/trash 归档；AI 巡检计数 | `internal/site/store.go:82`、`version_store.go:140`、`archive_store.go:92`；`ai/automation/survey.go:41` | 有 | 默认 HTTP 不挂载，但 site.Start 后台循环仍运行（F10）；AI 计数会偏 |
| `sp_site_versions` | site 变更 pending/commit/rollback；版本历史 | `internal/site/version_store.go:84-252` | 有 | HTTP 默认 410，但后台 reconcile 仍可能写（F10） |
| `sp_site_trash` | 站点删除/恢复/清理 | `internal/site/trash_store.go:59-221`、`service_trash.go` | 有 | HTTP 默认 410，但 trash cleanup 仍运行（F10） |
| `sp_site_certificates` | site 证书元数据；security 证书健康度 | `internal/site/certificate_store.go:46-100`；`security/store.go:20` | 有 | security 读 panel 表；cert renewal 后台仍运行（F10），agent 模式会旧/空 |
| `sp_site_backups` | site 备份 catalog；list extras；AI 巡检计数 | `internal/site/backup.go:134-228`；`site/list_extra.go:89`；`ai/automation/survey.go:59-64` | 有 | panel 侧 job 提交，agent 子进程写 archive；HTTP 默认 410 |
| `sp_site_databases` | site 绑定；数据库服务器注销前置检查 | `internal/site/site_database_store.go:77-94`；`database/server_unregister_store.go:42` | 有 | agent 模式旧模块 410 |
| `sp_appstore_installed` | appstore ledger/状态迁移；StartBoot 恢复 | `internal/appstore/state/state.go:67-86`；`appstore/boot.go:44-85` | 有 | 默认 HTTP 不挂载，但 StartBoot 仍读；有旧行会向 agent 发 app_start job（F10） |
| `sp_cron_tasks` | cron 任务 CRUD/调度/历史；`saopanel cron run` | `internal/cron/store/store.go:224-375`；`cmd/saopanel/cron.go:43-100` | 有 | 无单源开关；双调度器风险 |
| `sp_database_sources` | legacy 只读源注册/probe/注销/trash | `internal/modules/database/store.go:58-109`、`trash_store.go:23-97` | 无 | 只属于 panel legacy 面 |
| `sp_database_servers` | 服务器 first 管理/备份/账号/注销 | `internal/modules/database/server_store.go:59-145` | 有（`sp_database_servers`） | panel/agent 两套 |
| `sp_databases` | server-first 数据库 catalog；AI 巡检计数 | `server_store.go:162-215`；`ai/automation/survey.go:42` | 有（`sp_databases`） | v1 schema create 只写 agent 侧行 |
| `sp_database_server_backups` | server-first 备份 catalog/remote | `server_store.go:235-345`、`server_backup_remote_store.go` | agent 用 `sp_database_backups` | 表结构/主键不同 |
| `sp_api_keys` | API key 存储 | `internal/auth/apikey.go` | 不适用 | panel 身份，保留 |
| `sp_metrics_samples`/`sp_alert_*`/`sp_notification_channels` | monitor/metrics/AI 巡检 | `internal/metrics/*`、`ai/automation/*` | 不适用 | panel 监控，保留 |
| `sp_ai_*` | AI docs/skills/turns/conversations | `internal/ai/*` | 不适用 | panel AI，保留 |
| `jobs`/`job_attempts`/`job_logs` | panel 队列/日志/重试/取消 | `internal/jobs/store.go:75-341`；不是 `sp_` 前缀 | agent v1 有同名表，但不是同一份 | panel `/api/jobs` 是唯一 HTTP 创建入口；agent v1 无 create |

## 6. `internal/api/*` 中非 BFF 的领域读写

| 路径 | 性质 | 当前实现 | 迁移判断 | 风险 |
|---|---|---|---|---|
| `POST /api/jobs`、`GET /api/jobs*`、`cancel`、`retry` | panel 领域写/读：作业队列 | `internal/api/jobs.go:56-190`；`jobSpec` 可带 `run_as=root`/任意 argv/任意备份路径 | **P0/P1**：限制为内部/管理员，或改为 agent 创建 job；领域动作只走 domain v1 | 高 |
| `/api/invoke`、`/api/nodes/{id}/invoke` | 工具分发（AI/浏览器） | `internal/api/invoke.go` → `internal/core/invoke` → 注册 tool；tool 可能是 panel 本地 file/logs/database | P1/P2：tool 必须按域路由到 agent，panel tool 只读或删除 | 高 |
| `/mcp` | MCP JSON-RPC 工具面 | `internal/api/mcp.go`，走同一 registry/invoke + approval | 同上；MCP 不得成为 panel 本地写旁路 | 中 |
| `/api/approvals*` | 审批控制面 | `internal/api/approvals.go` | 保留 | 低 |
| `/api/auth/*`、`/api/auth/sessions`、`/api/auth/users`、`/api/auth/api-keys` | 身份/会话 | `internal/api/auth*.go`、`users.go`、`sessions.go`、`apikeys.go` | 保留 | 低 |
| `/api/security/entrance*` | 入口配置 | `internal/api/entrance*.go` | 保留 | 低 |
| `/api/modules` | 菜单/健康 | `internal/api/modules.go` | 保留 | 低 |
| `/api/stream/metrics` | 面板监控流 | `internal/api/stream.go` | 保留 | 低 |
| `/api/nodes*`、`/agent`、enrollment | 节点注册/生命周期/链路 | `internal/api/nodes*.go`、`internal/core/nodehub/*` | 保留（P5a/P5b） | 低 |
| `/phpmyadmin*` | 外部 UI 代理 | `internal/api/phpmyadmin.go` | 保留；不是 panel 领域写 | 低 |
| `/api/settings/*`、`/api/ai/*`、`/api/monitor/*` | 面板配置/AI/监控 | 对应模块 | 保留 | 低 |

静态检索未发现 `internal/api/*` 除 jobs 之外直接 `database/sql`/`os.Remove`/`exec.Command` 的领域写；
`nodes_*` 文件是 BFF 精确路由/代理。

## 7. 关键发现与风险

1. **F1 panel job API 是绕过审批的根命令入口**：`POST /api/jobs` 接受 `Spec`，`validateRunAs`
   允许 `cron_run` + `run_as=root`（`internal/jobs/validate.go:13-32`、`types.go:273-292`），
   `allowRisk(RiskWrite)` 对 `operator` 放行（`internal/api/jobs.go:56-70`、
   `internal/api/auth_middleware.go:229-252`、`internal/auth/rbac.go:44-55`），执行在 agent
   root scope（`internal/jobs/executor.go:61-87`、`internal/agentcore/scopejob.go:104-107`）。
   旧 cron root 的“输入任务名 + destructive approval”在这里不生效。
2. **F2 agent v1 cron root 也缺二次确认**：`pkg/agentapi/cron.go:23-49` 只有 `run_as`，没有
   `confirm`；`internal/agentcore/api_cron_write.go:243-255` 直接存 `RunAs`；BFF
   `internal/api/nodes_cron.go` 只转发 `cron.write` approval，不补输入名。与 panel
   `rootgate.go` 的策略不一致。
3. **F3 database v1 只覆盖“注册表”，没覆盖引擎 DDL**：`internal/agentcore/api_database_write.go:80-120`
   的 create 只写 `sp_databases`；正常管理员 `CREATE/DROP DATABASE` 只在 panel
   `server_databases.go:283-302`、`users_manage.go:248-316`（agent job 的 clone 失败清理也有
   `DROP`，见 `internal/jobs/database.go:160-180`）。前端 `createServerDatabase`
   已切 v1（`web/src/api/database.ts:713-749`），存在“登记了但没建库”的分叉。
4. **F4 file chown 明确不在 v1**：`internal/agentcore/api_files_write_ops.go:273` 注释
   “chown is not in v1 (§9.6)”；panel `file/service_perm.go:125` 是唯一实现。`file.move`
   也只有 panel tool（`file/tools.go:289-324`），v1 无 move。
5. **F5 security 四个读仍是 panel 宿主事实**：`baseline`/`ports`/`ssh audit`/`firewall status`
   （P4 D15，`docs/evidence/P4-implementation.md:533-542`）前端仍打 `/api/security/*`
   （`web/src/api/security.ts:280-292`）。跨节点时读的是 panel 所在机器。
6. **F6 证书/AI 巡检读的是 panel 旧表**：`security/store.go:20` 读 `sp_site_certificates`，
   `ai/automation/survey.go:41-64` 读 `sp_sites`/`sp_databases`/`sp_site_backups`；
   `site.source=agent` / database v1 下这些表不是事实源。
7. **F7 两套调度器/两套 job 表**：panel `sp_cron_tasks` + scheduler（`cron/module.go:83-138`）
   与 agent `sp_cron_tasks` + scheduler（`agentcore/cron_scheduler.go`）互不可见；panel
   `jobs` 表与 agent `jobs` 表也不是同一份。panel `/api/jobs` 是唯一 HTTP job 创建入口，agent v1 只有
   list/get/logs/cancel（`routes_manifest.go:174-180`）。
8. **F8 Docker build/load/host 仍是 panel 编排 + agent tool**：`docker/images.go:97-141`、
   `http_images_extra.go:129-175`、`host.go:21-42`；没有 v1 路由。上传暂存经 panel
   `state/images/inbox`（4 GiB 上限），依赖 panel/agent 同机路径可读；P4 D2 已记录为非目标。
9. **F9 logs 的本地读/lifecycle 与节点日志混在同一模块**：前端读已 v1，但旧
   `/api/logs/*` 和 AI tool 仍本地读 panel 宿主（`logs/http.go:50-160`、`tail.go:232`）；
   lifecycle/panel-backups 本地文件删除/重命名（`loglife/rotate.go:19-263`、
   `selfbackup/selfbackup.go:190`）。P4 非目标，但建议拆成 `panellogs`。
10. **F10 单源开关不覆盖后台循环**：`cmd/saopanel/serve.go:211-220` 对每个 enabled 模块
    调 `Start`，`migrate.site=agent`/`migrate.appstore=agent` 只让旧 HTTP 返回 410，不阻止
    `site.Start` 的 reconciler/cert renewal/trash cleanup（`site/module.go:292-305`）、
    `appstore.Start` 的索引刷新（`appstore/boot.go:36-39`）和 `StartBoot` 的 app_start
    提交（`appstore/boot.go:44-85`）。若 panel DB 还留有旧行，agent owner 下仍可能被 panel
    后台任务改写/启动。

## 8. P5d → P6 迁移批次建议

原则：每批只处理一个可独立验收的权威面；先“读事实源”，再“写事实源”；panel 只保留认证、审批、
会话、配置、UI 聚合。**以下均为建议，不代表已实施。**

| 批次 | 范围 | 依赖 | 独立验收 | 退出条件（建议） |
|---|---|---|---|---|
| P5d-A（盘点门禁） | 本文件 + 自动检查“panel 不得新增领域写” | 无 | `go run ./internal/tools/lintarch`；`go test ./internal/agentcore -run 'TestRouteManifest'`；`scripts/accept-p5.sh` | 矩阵条目有 owner；新增 panel 本地写必须显式 allowlist；不改变运行时行为 |
| P6-1（只读事实源） | security baseline 的宿主部分/ports/ssh audit/firewall status；AI 巡检；redis backup list；site extras；logs legacy 读 | P5d-A | 双机差异测试：panel 宿主机 `/etc/ssh`、`/proc`、日志与 agent 主机故意不同，API 必须返回 agent 值；`security-ui`/`logs-ui`/`redis-ui`；`scripts/accept-p6-read-authority.sh` | 所有“节点事实”读只经 agent v1；panel 旧读路径 410/只做兼容代理；证书/巡检不再读 panel 旧表 |
| P6-1b（后台循环 owner 化） | site reconciler/证书续期/trash、appstore index/StartBoot、database remote loop、file trash purge 按 owner 跳过；logs 自备份/lifecycle 显式 panel-own | P5d-A；可与 P6-1 并行 | 以 `site.source=agent`/`appstore.source=agent` 启动，强制跑两轮 tick，断言无 panel `sp_*` 写入、无 app_start job；`scripts/accept-p6-background.sh` | `migrate.*` 同时控制 HTTP 与 `Start`；agent owner 下 panel 不再跑对应后台写循环；panel-own 任务有独立命名 |
| P6-2（jobs/cron 权威） | `POST /api/jobs` 收敛；cron root 二次确认；单调度器/单任务表 | P5d-A；可与 P6-1 并行 | 授权矩阵：operator 不能 root/任意 backup；`confirm` 不匹配 422；cron root run/save/toggle E2E；停 panel scheduler 后 agent v1 scheduler 单跑；`scripts/accept-p6-cron-jobs.sh` | panel 不再创建任意 job；root 策略在 agent/BFF 一致；只保留一套 cron 调度器（或明确 panel-only 且 v1 root 关闭） |
| P6-3（file 权威） | `chown`、`move` 进 v1；旧 `/api/file` 与 AI `file.*` 切 agent；panel file 模块只读/BFF 或删除 | P6-1（readiness）；可与 P6-2 并行 | agent 真实 chown/chmod/move 测试；非 root agent 的 EPERM 处理；文件页/上传/trash E2E；`scripts/accept-p6-files.sh` | 所有 file 写都在 agent；panel 不再 `os.Chown`/`os.WriteFile`；v1 有 `files.chown` 审批工具 |
| P6-4（database 权威） | 引擎 DDL create/drop、schema/preview/query、management/DSN、source inventory/probe、trash、clone/import；panel 表迁移/退役 | P6-2（job 创建收敛）；建议 P6-3 后 | 真实 MariaDB/MySQL/PostgreSQL/SQLite 矩阵：create/drop、users/grants/password、schema/query 只读、trash 30 天、backup/restore；DSN 不进日志/响应；`scripts/accept-p6-database.sh` | panel 不再直连数据库/持有唯一 DSN；v1 覆盖 engine DDL 与 schema/query；`sp_database_sources`/`sp_database_server_backups` 有退役计划 |
| P6-5（docker/terminal） | build/load/host 的 v1 流式端点或独立 `dockerhost` 模块；terminal ticket 统一到 agent v1 | P6-2（流式 job/审批基础）；可与 P6-4 并行 | `docker.sock` 真实 build/load/host smoke；容器/镜像/网络/卷/compose 回归；终端 WS + 2/node 限制；`scripts/accept-p6-docker.sh` | 大文件不再经 panel 暂存；panel docker 模块删除或只剩 BFF；terminal 只有一套 ticket |
| P6-6（site/appstore/logs 收口） | site/appstore panel 模块/表退役；logs 拆 `panellogs`（lifecycle/panel-backups）与节点 log；四域单源开关退出或 dev-only | P6-1..P6-5 | 不含旧模块启动；旧 `/api/<module>` 410；`sp_sites`/`sp_appstore_installed` 不存在时健康；lifecycle/panel-backups 仍可用；`scripts/accept-p6-panel-retire.sh` | panel 不再有节点领域权威表；保留的 panel 自备份/日志生命周期显式命名；文档/OpenAPI 更新 |
| P6-7（表/契约清理） | 删除 panel 重复 `sp_*`/job 表；OpenAPI/路由漂移；观测 | P6-6 | `go test ./...`、`go run ./internal/tools/lintarch`、OpenAPI 漂移测试、全量 accept | 数据库 schema 只剩一份权威；无死表/死路由；契约测试通过 |

建议依赖顺序：`P5d-A → P6-1 → P6-1b → P6-2 → P6-3 → P6-4 → P6-5 → P6-6 → P6-7`。
P6-1/P6-1b/P6-2/P6-3 可以并行准备，但合并顺序建议按上表，避免“读已切、写未切”与
“job 创建仍开放”同时存在。

## 9. 各批独立验证建议

| 验证 | 命令/探针 | 覆盖 |
|---|---|---|
| 编译/单测 | `go build ./...`、`go test ./... -count=1` | 全量回归 |
| 架构 lint | `go run ./internal/tools/lintarch` | panel 不得新增本地领域写/跨模块 import |
| 路由/契约 | `go test ./internal/agentcore -run 'TestRouteManifest'`；`scripts/check-openapi` | v1 路由与 OpenAPI 一致 |
| 授权矩阵 | 新增 `internal/api` 表驱动测试 | operator/viewer/API key 对 jobs/cron/file/database 的读写边界 |
| 跨机事实源 | 双容器/双 data dir，panel 与 agent 的 `/etc/ssh`、`/proc`、日志不同 | P6-1 读必须来自 agent |
| 文件属主 | 真实 Linux 用户/组，agent 以 root/非 root 各跑一次 | P6-3 chown/move/EPERM |
| 数据库引擎 | 真实 MariaDB/MySQL/PostgreSQL/SQLite，`docker.sock`/socket DSN | P6-4 DDL/账号/备份/查询/trash |
| Docker/终端 | `docker.sock` smoke + WS 终端 | P6-5 build/load/host/terminal |
| 安全回归 | `scripts/accept-p5.sh` + P6 脚本；token/DSN 不进日志/ps/响应 | 全批 |

## 10. 限制与未验证项

- 本文是静态盘点：未启动 panel/agent，未跑真实 Docker/MySQL/PostgreSQL/nginx，未做跨主机 E2E。
- 基线工作区有未提交改动，行号可能随后续提交漂移；引用以当前工作区为准。
- “agent v1 完整/部分”只按 `internal/agentcore/routes_manifest.go` 的路由声明判断，不代表 E2E 已验证。
- 未覆盖 `monitor`、`dashboard`、`ai` 的非矩阵功能；它们大多属于 panel 自身数据/UI，若其中出现节点事实读，应按 P6-1 同样处理。
- 本文不声称 P5/P5d/P6 完成，也不把“删除 legacy”当作 P5 完成条件（见 `docs/evidence/P5-implementation.md:17-32`）。

---

## 2026-12-06 立即修复

- `POST /api/jobs` 拒绝 `run_as=root`：403 `scope_denied`，不进入 JobService。
- 根因：浏览器/API key 可通过 jobs 提交任意 argv 并以 root 运行，绕过 cron 任务名确认。
- 测试：`TestJobCreateRejectsRootRunAs`。
- 仍待迁移：jobs/cron 权威、database/file 本地副作用、后台 reconciler/index 等。

## 2026-12-06 追加修复

- agent v1 cron root：create/update 需 `confirm=任务名`，run 需 `?confirm=任务名`；缺失 422。
- panel `/api/jobs` root：403 `scope_denied`。
- 计划：`docs/plan/18-P6-操作逻辑Agent化.md`，共 6 批。


## 2026-12-06 只读迁移

- `useShellActivity` 从 `/api/jobs` 切到 `/api/v1/jobs`（agent 节点 job），前端 `web/dist` 重建。
- 面板 `POST /api/jobs` 仍存在但 root 已 403；下一步退役创建面。

## 2026-12-06 面板通用 job 创建退役

- `POST /api/jobs` -> 403 `deprecated_endpoint`，不再进入 `JobService`。
- 创建权归领域端点（cron/app/database/site）与 agent；面板只保留历史 list/get/logs/cancel。
- 测试 `TestJobCreateIsRetired`。

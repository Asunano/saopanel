# P4 实施与 P4e 验收证据（P4a–P4e）

日期：2026-12-05（UTC；本报告 16:15 刷新：Docker v1 收敛后复跑 `docker-ui` 21/21、
`terminal-v1` 3/3；Go 全量（12:57–13:00）、其余 UI（12:55–12:56）与
`saopanel:formal-latest` 24/24（13:02–13:03）沿用上一轮结果，未在本轮重跑）
基线：`9d4a759ac102fda92786378b3b43e53930e3ff33`（HEAD；P4 全部改动仍在工作区，未提交）
阶段：开发阶段，**无旧数据迁移/导入**。只保证新库和空/开发库；不读 panel 旧业务表、
不做回填、不做 in-place 兼容。开发库/开发卷可直接重置。

范围：P4a（动作模块 + 公共基座）、P4b（appstore）、P4c（cron）、P4d（database）、
P4e（Docker/回滚/双节点/1C1G 验收）。本文件是 P4e-4 的总报告，只汇总可复核证据，
不把单测、单容器 smoke 或未执行项说成跨主机 E2E。

> 本轮只改两个文件：本文件与 `docs/plan/16-P4-实施任务.md` 顶部的“P4 实现状态”块。
> 未改代码/迁移/前端/其他 docs，未 `git add`、未 `commit`。验证产生的临时构建目录
> `web/.p4-build-check` 已删除；`web/dist` 未被本轮改写。

> 口径：本文件里的“端到端”是**进程内跨层**（agent `httptest` → BFF `chi` 路由 →
> 前端源码/DOM 断言）加 **单容器 Docker smoke**。不是跨主机、真实 nginx/redis/
> docker.sock 或多节点主机级 E2E；例外会单独注明。

> 2026-12-05 更新：最终源码镜像 `saopanel:formal-latest` 已复跑 1C1G/回滚/双 Agent：`P4E PASS (skips=0)`、`PASS nodes=2`。详见 `P4e-rollback-perf.md` / `P4e-dual-node.md` 末尾。

> 2026-12-05 Docker v1 收敛：容器 list/inspect/logs/stats/start/stop/restart/rename/
> remove/create 与容器终端（terminal v1 ticket `target`）；images list/pull（同步
> `POST /v1/images/pull` + 进度 `pull/start`/`status`/`cancel`）/remove/prune/tag/
> save/export/download/push start/status/cancel；networks/volumes list/create/remove；
> compose list/file/logs/save/apply/up/down/remove。写路径全部经 BFF v1 `adminOK`
> 管理员 gate；`docker-ui` **21/21**。
>
> Docker legacy 只剩 image build/load 与 host/install：按 plan 16 §1.2/§3.7/§3.8 #10
> 属**计划内非目标**，已在 D2 记录，**不计入 P4 未完成**。

> 2026-12-05 重要：`saopanel:formal-latest` 已再次用最终源码重建为 `e7e04e1f6f76`（17:58Z，含 BFF timeout 修复）；24/24、Redis 默认 diskless 33/33、Engine 23/23 均通过。

> 2026-12-05 再增量：真实 Redis E2E 33/33；修复 BFF 固定 5s 导致 Redis 默认 5s diskless 备份 504，Redis backup 15min、同步 image pull 2min。agent 30s WriteTimeout 仍是长同步硬上限。

> 2026-12-05 再增量：真实 MariaDB users/grants/password 30/30；真实 PostgreSQL users/grants/password 34/34（修复 DROP ROLE 依赖：先 DROP OWNED）。DSN/密码不入日志。

> 2026-12-05 真实引擎验收：Docker Engine 23/23、Redis 33/33（默认 diskless）、MariaDB users 30/30、PostgreSQL users 34/34（DROP OWNED 修复）、nginx 站点 35/35（`If-None-Match: *` 建站）。正式镜像 `formal-latest` 已含 BFF timeout 与 PG fix。

## 1. 结论

- **P4a 主路径完成，terminal v1 已补**：node `jobs` 三表 + `jobrepo` + 单 worker
  `JobRunner` + `/v1/jobs`（list/get/logs/cancel，无创建、无 SSE）；system、redis
  （含 RDB 下载）、docker 容器/镜像/网络/卷/compose 项目级、takeover、security 的
  agent v1 + BFF 精确写路由 + 前端切换已落地；terminal 有一次 ticket（60s、一次性、
  内存）+ agent WS + BFF WS + 前端 ticket 会话，2/node 限制由共享
  `terminalManager` 统一执行。Docker 矩阵已全量 v1；仅 build/load/host/install
  留在 legacy，属计划内非目标（D2）；security 仍有四个只读路径在 legacy。
- **P4b 主路径完成（无真实安装 E2E）**：`0007_appstore.sql` + `appstorerepo`；ledger 读、catalog 读、
  `POST /v1/apps/index/refresh`（同步 200，走 `appstore.index` 审批）、六个 202 动作与
  执行器、BFF 精确路由、前端 ledger+catalog 合并与 `update_available` 已落地。
- **P4c 主路径完成**：`0008_cron.sql` + `cronrepo`（CRUD/ETag/due/boot/状态）；
  `/v1/cron/tasks` 与 `/v1/cron/runs`；30s scheduler（@reboot/overlap/catch_up/missed）；
  四类任务执行器；BFF + 前端 v1。**system backend 仍只记录不执行**，root 任务仍走
  panel 旧审批，job spec 与 panel 未统一。
- **P4d 主路径完成，users/grants/password 已迁**：`0009_database.sql` +
  `0010_site_databases.sql` + `databaserepo`；server/database 读写与 ETag；账号/授权/
  改密（`database.user`、`database.user.delete`、`database.password`、
  `database.grant*`）；DSN secret store（0600，**未加密**）；dump/import 202 job；
  backup 列表/删除/下载/restore；site-database 绑定；`include_db` 与 site 备份 restore
  的 DB import/重新绑定（agent+BFF+前端：create 发送 `{include_db}`，按 `db_included`
  提示）；BFF + 前端核心页面。
- **跨切面收口**：`site.source` 单所有者开关（panel/agent 两态、410/503）；
  BFF v1 写路径 `adminOK` 管理员 gate；审计 request 行覆盖全部写（含
  `approval_jti`/`request_id`），action 行覆盖 P4a 五域；redis RDB 下载 v1；
  `scopejob` 的 job 根已从 `etc/agent` 移到 `<root>/jobs`，不再 chmod `etc/agent`。
- **验证（Go/前端为 12:55–13:00 的输出；本轮只复跑 `docker-ui`/`terminal-v1`）**：
  `go build ./...`、`go test ./... -count=1`（95 包：85 ok /
  10 无测试 / 0 FAIL）、`go vet ./...`、`go run ./internal/tools/lintarch`
  （0 violation）全部通过；前端 `pnpm typecheck`、`node scripts/lint-web.mjs`、
  `pnpm build`（临时 outDir）通过；P4 相关 11 个 UI 测试文件 **109/109 pass**（本轮
  只复跑 `docker-ui` 21/21 与 `terminal-v1` 3/3，其余文件仍为上一轮结果）。
- **Docker/P4e（最终源码镜像）**：正式 `deploy/Dockerfile` 用最终工作区构建出
  `saopanel:formal-latest`（`sha256:34c0237e5ef4…`，87,270,163 B ≈ 87.3MB，
  2026-12-05T12:54:16Z；`.dockerignore` 已排除 `.toolchain`/`.tmp-*`），该镜像
  `scripts/accept-p4.sh` **24/24 PASS**；1C1G 档（1 vCPU / 192MiB）通过、无 OOM；
  `site.source` 双向往返通过；双 Agent 同容器 **2 online**，每节点 inventory/
  processes 200，node2 文件 API 200。1C1G、回滚与双 Agent 均已在 `formal-latest`
  复跑（见 `P4e-rollback-perf.md` / `P4e-dual-node.md` 末尾）；双 Agent 仍在
  同一容器/内核，不是主机隔离。
- **不能写“P4 全部完成”**：通用 `migrate.<module>` flag 仍只有 `site.source`（D1）；
  真实 MySQL/PostgreSQL/Redis/nginx 与 docker.sock 未跑（D3/D7）；
  `.sql.gz` 未压缩、site restore 的跨库导入无事务；旧 panel 表/模块仍在；正式镜像
  未覆盖 nginx/site/redis/docker.sock；双节点仍是同容器（跨容器/主机未验证，D8）；
  trash restore 不恢复绑定；jobs 无 SSE；P4b/c/d 无 action 级审计行；DSN 未加密；
  cron system backend 未执行；security 四个读与主机名校验仍在 legacy；OpenAPI 漂移、
  UI 基线 4 条失败、fixture/安全演练无独立证据。Docker build/load/host/install 是
  **计划内非目标**（D2），不计入 P4 未完成。逐项见 §4。

## 2. 模块矩阵

### 2.1 总表

状态取值：完成 = 本阶段承诺的主路径已落地并有测试；部分 = 主路径可用但有明确未迁
端点/未接字段/未验证面；未做 = P4 计划内但本轮没有实现；**计划内非目标 = plan 16
明确不在 P4 验收内、继续走旧路径并已记录（不计入 P4 未完成）**。

| 段 | 模块 | agent v1 | BFF | 前端 | 状态 | 主要证据 |
|---|---|---|---|---|---|---|
| P4a | jobs | `GET /v1/jobs`、`/{id}`、`/{id}/logs`、`POST /{id}/cancel`；三表 + 单 worker runner | `/api/v1/jobs` 与 `/api/nodes/{id}/v1/jobs`；cancel 精确 POST | 无 jobs 页面 | 完成（读/取消；无创建/SSE） | `migrations/node/0006_jobs.sql`、`internal/core/jobrepo/*`、`internal/agentcore/api_jobs.go:32`、`internal/agentcore/job_runner.go`、`internal/api/nodes_jobs.go`、`cmd/agent/main.go:208` |
| P4a | system | services 列表/详情/启停、processes 列表/kill | `nodes_system.go` 精确写路由 | `web/src/api/system.ts` 全 v1 | 完成 | `internal/agentcore/api_system.go`、`internal/api/nodes_system.go`、`web/scripts/system-monitor-ui.test.mjs`（10 pass） |
| P4a | redis | status/keys/key/delete/backups；`GET /v1/redis/backups/{name}/download` | `nodes_redis.go`；下载独立精确路由 | 读/写/下载 v1 | 部分（备份创建仍是同步 200，不是 202 job） | `internal/agentcore/api_redis.go`、`api_redis_download.go:38`、`internal/api/nodes_redis.go:217`、`web/src/api/redis.ts:186`、`redis-ui`（5 pass） |
| P4a | docker 容器 | status/list/get/logs/stats/start/stop/restart/rename/remove；`POST /v1/containers`（create）；容器终端复用 `POST /v1/terminal/tickets`（`target`=容器 id/名，docker 模块校验 allowlist） | `nodes_docker.go` 精确写；`nodes_terminal.go` ticket | 读/动作/create/终端全 v1 | 完成（容器全量） | `internal/agentcore/api_docker.go:36-37`、`internal/api/nodes_docker.go`、`internal/api/nodes_terminal.go:55,73`、`web/src/api/docker.ts:552,653`、`docker-ui`（21 pass） |
| P4a | docker 镜像/网络/卷 | images list/pull（同步 `POST /v1/images/pull` + 进度 `pull/start`/`status`/`cancel`）/remove/prune/tag/save/export 下载/push start/status/cancel；networks list/create/remove；volumes list/create/remove | `nodes_docker_images.go`、`nodes_docker_pull.go`、`nodes_docker_exports.go`、`nodes_docker_push.go` | 上述读写全 v1 | 完成（v1 矩阵） | `internal/agentcore/api_docker_images.go`、`api_docker_pull.go`、`api_docker_exports.go`、`api_docker_push.go`、`internal/api/nodes_docker_images.go`、`nodes_docker_pull.go`、`nodes_docker_exports.go`、`nodes_docker_push.go`、`web/src/api/docker.ts:723,732,776-796,805,834,870,882` |
| P4a | docker 计划内非目标 | image build/load；host status/install（无 v1 端点） | 无 v1（继续 panel legacy） | `getDockerHost`/`installDocker`/`loadImage`/`buildImage` 仍走 `/api/docker` | **计划内非目标**（已记录，不计未完成） | plan 16 §1.2/§3.7/§3.8 #10；`web/src/api/docker.ts:535,540,889,901,918,922`；D2 |
| P4a | docker compose | 项目 list/file/logs/save/apply/up/down/remove | `nodes_compose.go` | 项目级全部 v1（up/down 按 label 范围启停成员，不经单成员路径） | 完成 | `internal/agentcore/api_docker_compose.go`、`internal/api/nodes_compose.go`、`web/src/api/docker.ts:982-1064` |
| P4a | takeover | runtimes；nginx dry-run/apply（plan_token + confirm） | `nodes_takeover.go` | `takeover.ts` 全 v1 | 完成（主机名校验仅前端） | `internal/agentcore/api_takeover.go`、`internal/api/nodes_takeover.go`、`takeover-ui`（9 pass） |
| P4a | security | firewall inspect/plan/changes/undo；ssh dry-run/apply | `nodes_security.go` + firewall body 规范化 | plan/changes/undo/ssh 写 v1；baseline/ports/audit/status 读 legacy | 部分（四个读未迁；主机名校验仍只在前端/BFF 丢弃 confirm） | `internal/agentcore/api_security.go`、`internal/api/nodes_security.go`、`web/src/api/security.ts:280-292` |
| P4a | terminal | `POST /v1/terminal/tickets`（60s 一次性、SHA-256 存储）；`GET /v1/terminal?ticket=` WS；共享 2/node 限制；`target` 区分主机 shell 与容器（容器由 docker 模块校验 allowlist） | `nodes_terminal.go` ticket POST + WS 透传；管理员 gate | `api.ts` ticket + `views/terminal/session.ts` 同源 WS；容器终端复用 ticket（`docker.ts:552`） | 完成（host + 容器终端） | `internal/agentcore/api_terminal.go:36-37`、`terminal_tickets.go:23`、`terminal.go:22`、`internal/api/nodes_terminal.go:54`、`web/src/api.ts:289,517`、`web/src/api/docker.ts:552`、`web/scripts/terminal-v1.test.mjs`（3 pass） |
| P4b | appstore repo | `0007_appstore.sql`；Get/List/Put/SetState/Bump/Delete；`resource_version` | — | — | 完成 | `migrations/node/0007_appstore.sql`、`internal/core/appstorerepo/*`（15 tests） |
| P4b | appstore 读 | `GET /v1/apps`、`/{id}`、`/catalog`、`/index`（状态） | 通用读代理 + `nodes_apps.go` | ledger+catalog 合并 | 完成 | `internal/agentcore/api_apps.go`、`api_apps_catalog.go:32`、`api_apps_index.go`、`web/src/api/appstore.ts:281` |
| P4b | appstore index refresh | `POST /v1/apps/index/refresh`（同步 200；`appstore.index` 审批；无 source 时 503） | `nodes_apps.go:49` 精确路由 + Location 不适用 | 刷新按钮 v1；`update_available` 由 catalog 计算 | 完成（同步，不是 202） | `internal/agentcore/api_apps_index.go:81,115`、`internal/api/nodes_apps.go:49,128`、`web/src/api/appstore.ts:344`、`views/appstore/index.vue:104` |
| P4b | appstore 动作/执行器 | 6 个 `POST /v1/apps/{id}/{action}` → 202；`appstore.*` 六个 job kind | `nodes_apps.go` 精确路由 + Location 重写 | 动作 v1 | 完成（无真实安装 E2E） | `api_apps_write.go:56`、`job_appstore.go:135`、`nodes_apps.go`、`appstore-ui`（12 pass） |
| P4c | cron repo | `0008_cron.sql`；CRUD/ETag/due/boot/状态；rv 只由人工编辑递增 | — | — | 完成 | `migrations/node/0008_cron.sql`、`internal/core/cronrepo/*`（26 tests） |
| P4c | cron HTTP | tasks GET/POST/PUT/DELETE/enable/disable/run；runs；If-Match/428/412/409 | `nodes_cron.go` | `cron.ts` 核心 v1 | 完成（system backend 409） | `api_cron.go`、`api_cron_write.go:165`、`nodes_cron.go`、`cron-ui`（9 pass） |
| P4c | scheduler/executor | 30s tick、@reboot boot_id、overlap、catch_up、missed；四类任务 | — | — | 完成（system 不执行） | `cron_scheduler.go`、`cron_spec.go`、`job_cron.go:55` |
| P4c | cron BFF/前端 | 精确写 + 202 | `nodes_cron.go` | root 审批/元数据仍 legacy | 部分 | `web/src/api/cron.ts:367,397` |
| P4d | database repo | `0009_database.sql`；servers/databases/backups；ETag；父子前置条件（账号是引擎对象，不落 node 表） | — | — | 完成 | `migrations/node/0009_database.sql`、`internal/core/databaserepo/*`（32 tests） |
| P4d | database 读写 | server/database 读、创建/更新/删除；backup 创建/删除 | `nodes_database_write.go` 七种写 + 读代理 | 核心 v1 | 完成 | `api_database.go`、`api_database_write.go`、`nodes_database_write.go`、`database-ui`（23 pass） |
| P4d | database users/grants/password | `GET/POST /servers/{id}/users`、`GET .../users/{user}/grants`、`POST/DELETE .../grants`、`DELETE .../users/{user}`、`PUT .../password`；sqlite 422 `database_unsupported`、readonly 拒绝 | `nodes_database_users.go` 精确写（5 个 mutation） | `database.ts` 账号/授权/改密 v1；页面 `ServerUsersPanel`/`UsersTab` | 完成（sqlite 不支持账号面） | `api_db_users.go:29-32`、`api_db_users_write.go`、`internal/api/nodes_database_users.go:40`、`web/src/api/database.ts:1329,1351,1409,1439,1466,1482`、`database-users` 33 tests |
| P4d | DSN secret | `state/secrets/databases/<id>.dsn`，目录 0700/文件 0600；API 不回显 | 只转发 `dsn` 一次 | 不显示 DSN | 完成（**未加密**） | `internal/agentcore/db_secrets.go:10`、`pkg/agentapi/database.go` |
| P4d | backup/restore/download | backup → 202 `database_dump`；restore → 202 `database_import`；download 流式（Range/HEAD） | `nodes_database_backup.go` 精确 download/restore | v1 create/list/delete/restore/download | 部分（sqlite E2E；MySQL/PG 未跑；`.sql.gz` 未压缩） | `api_database_backup.go`、`db_backup.go:56`、`db_restore.go`、`internal/jobs/database_command.go` |
| P4d | site bindings | `GET/POST/DELETE /v1/sites/{id}/databases`；`0010_site_databases.sql` | `nodes_site_databases.go` 精确写 | `site.ts` 绑定 v1 | 完成 | `api_site_databases.go`、`nodes_site_databases.go`、`web/src/api/site.ts:1074` |
| P4d | include_db / restore DB | 备份 body `include_db`；manifest + dump；restore 按 manifest 导入并重绑 | 写路径原样转发 body | create 发送 `{include_db}`、按 `db_included` 提示；restore 自动带 DB | 完成（备份全链；trash restore 仍不恢复绑定，D10） | `site_backup_db.go:66`、`site_restore_db.go:9-40`、`web/src/api/site.ts:978-991`、`views/site/components/BackupTab.vue:88` |
| 跨切面 | site.source | 配置 `site.source: agent / panel`；agent 模式旧 `/api/site` 410；panel 模式 v1 503 | `gateSiteSource`（读/写同 gate） | 文档计数走 v1 | 完成（仅 site 一键） | `internal/config/site.go:28`、`internal/api/site_source.go:70,84`、`cmd/saopanel/serve.go:240`、`internal/api/site_source_test.go`（5 tests） |
| 跨切面 | BFF admin gate | — | v1 写 handler 内 `adminOK`；16 个写 handler 文件 + 通用 `handleAgentWrite` 入口 | 前端隐藏按钮不再作为唯一防线 | 完成（API key 有 admin 角色可写；交互式限制不在此 gate） | `internal/api/auth_middleware.go:170`、`internal/api/nodes_proxy.go:148`、`internal/api/nodes_admin_gate_test.go`（5 tests / 22 个写入口用例） |
| 跨切面 | 审计 request/action JTI | request 行覆盖所有写方法（2xx/3xx）；action 行 P4a 五域 | — | — | 部分（P4b/c/d 无 action 行） | `internal/agentcore/api_request_audit.go:86,118`、`api_audit.go:51`、`internal/core/audit/nodesink.go:250`、`migrations/node/0003_site_audit.sql:29` |
| 跨切面 | scopejob job 根 | — | — | — | 完成 | `internal/agentcore/scopejob.go:36,134`、`scopejob_test.go:65` |

账号面不落 node 表是设计选择：`api_db_users.go` 的注释明确“账号是引擎对象，不写
`sp_database_users`”。

### 2.2 202 job 类型与执行器

`cmd/agent/main.go:208` 启动一个 `JobRunner`，注册三组执行器；没有执行器的 kind 直接
failed。当前 202 的 job 类型共 **9 种**：

| 触发端点 | job kind | 执行器 | 证据 |
|---|---|---|---|
| `POST /v1/apps/{id}/install` | `appstore.install` | `appstoreExecutor`（app_install） | `api_apps_write.go:72`、`job_appstore.go:135` |
| `POST /v1/apps/{id}/upgrade` | `appstore.upgrade` | 同上（app_install） | 同上 |
| `POST /v1/apps/{id}/start` | `appstore.start` | app_start | 同上 |
| `POST /v1/apps/{id}/stop` | `appstore.stop` | app_stop | 同上 |
| `POST /v1/apps/{id}/reload` | `appstore.reload` | app_reload | 同上 |
| `POST /v1/apps/{id}/uninstall` | `appstore.uninstall` | app_uninstall | 同上 |
| `POST /v1/cron/tasks/{id}/run` | `cron_run` | `cronExecutor`（四类任务） | `api_cron_write.go`、`job_cron.go:55` |
| `POST /v1/database/databases/{id}/backups` | `database_dump` | `databaseDumper.executor` | `api_database_write.go`、`db_backup.go:102` |
| `POST /v1/database/backups/{id}/restore` | `database_import` | `dumper.restoreExecutor` | `api_database_backup.go:161`、`db_backup.go:102` |

另：`POST /v1/jobs/{id}/cancel` 也是 202，但它是取消动作，不是 job 类型。
`GET /v1/jobs/{id}/logs` 提供有界日志；`/v1/jobs/{id}/events`（SSE）仍未实现。
site backup 仍是同步 201，不是 202 job；site restore 的 DB import 在请求内用
`database_import` child 串行执行，不产生 job 行。

### 2.3 审批、ETag/If-Match 与状态码

- **审批**：所有 P4 写走 `runWrite` / 域专用 `run*Write`（方法表 → 幂等 → 审批 →
  handler）。P4a 的 terminal ticket 为 `terminal.open`；P4b 的 index refresh 为
  `appstore.index`；P4d 账号面为 `database.user`、`database.user.delete`、
  `database.password`、`database.grant*`（drop 需 `confirm=<user>`，改密需 body
  `confirm=<user>`，revoke 需 `confirm=<user@db>`）；restore 为
  `database.restore`（destructive）。
- **ETag/If-Match**：
  - apps：每行 `"app:<id>:<rv>"`；动作是队列操作，不做 `If-Match`，用 `409 app_busy`
    /`app_exists` 处理并发。
  - cron：`"cron:<id>:<rv>"`；GET 支持 `If-None-Match` 304；PUT/DELETE/enable/disable
    必须 `If-Match` 或 body `expected_version`，缺 428、旧 412/409。
  - database：server `"db:<id>:<rv>"`，database `"dbserver:<id>:<rv>"`；server 的
    PUT/DELETE 与 schema DELETE 用父 server 的 `If-Match`；backup 无 ETag，用父
    server 的前置条件；账号面是引擎对象，无 node 行 ETag。
  - P4a 的 jobs/system/redis/docker/takeover/security/terminal **没有 ETag**（动作域）。
- **202**：BFF 保留 agent 的 202；appstore 的 BFF 把 `Location: /v1/jobs/{id}`
  改写成 `/api/v1/jobs/{id}`；cron/database 的 202 仍不重写 Location（D19）。
- **site.source**：agent 模式 `/api/site/*` 全部 410 `deprecated_endpoint`，panel 模式
  `/api/v1/sites` 与 `/api/nodes/{id}/v1/sites` 全部 503 `module_source_panel`；两种
  拒绝体都带 `replacement`。gate 只作用于 site，其它 kind 两模式都正常。

### 2.4 前端链路

| 域 | 前端入口 | 走 v1 的部分 | 仍走 legacy 的部分 |
|---|---|---|---|
| system | `web/src/api/system.ts` | services/processes 读与动作 | 无 |
| redis | `web/src/api/redis.ts` | status/keys/key/delete/backups/download | 无 |
| docker | `web/src/api/docker.ts` | 容器读/动作/create/终端 ticket；images 列表/pull（同步 + 进度 start/status/cancel）/remove/prune/tag/save/export 下载/push 三件套；networks/volumes 读写；compose 项目级（含 up/down/remove） | image build/load、host/install（计划内非目标，D2） |
| takeover | `web/src/api/takeover.ts` | runtimes/nginx | 无 |
| security | `web/src/api/security.ts` | firewall plan/changes/undo、ssh 硬化写 | baseline/ports/ssh audit/firewall status 读 |
| appstore | `web/src/api/appstore.ts` | ledger+catalog、index 状态、refresh、六个动作 | 无 |
| cron | `web/src/api/cron.ts` | tasks CRUD/启停/run/runs | root 审批、backends/presets 元数据、root run/enable |
| database | `web/src/api/database.ts` | servers/databases/backups/restore/download、users/grants/password、catalog create/drop | preview/query/management 等非 P4 面 |
| site bindings | `web/src/api/site.ts` | `GET/POST/DELETE /api/v1/sites/{id}/databases` | 无 |
| site backup | `web/src/api/site.ts` | list/create（发送 `include_db`，按 `db_included` 提示）/restore/clone/delete（restore 自动导入 manifest 中的 DB） | trash restore 不恢复绑定 |
| terminal | `web/src/api.ts` + `views/terminal/session.ts` | ticket + `/api/v1/terminal` WS；容器终端与主机终端共用 ticket（`target` 区分，docker 模块 gate allowlist） | 无 |

### 2.5 Docker / P4e 运行摘要

- **正式镜像（最终源码）**：`deploy/Dockerfile` 构建成功，`saopanel:formal-latest`
  `sha256:34c0237e5ef4…`，87,270,163 B（Docker 显示 87.3MB），构建于
  2026-12-05T12:54:16Z；此后工作区 Go/前端/迁移/部署目录无源码改动。
  `.dockerignore` 已排除 `.toolchain` 与 `.tmp-*`，构建上下文不再携带主机工具链。
- **24/24**：`formal-latest` 跑 `scripts/accept-p4.sh`（自管容器、
  `SAOPANEL_ENTRANCE=off`、全新 volume）24/24 PASS；另用 `BASE_URL`+`CONTAINER`
  对同一镜像独立复跑，23/23 探针 PASS、`skips=0`（外部模式不跑 `etc/agent`
  布局断言，故 23 步）。固定步骤覆盖认证、节点/inventory、services/processes/
  jobs/apps/cron/sites 读、cron run、sqlite server→database→backup；**不含**
  terminal ticket/WS、database users/grants/password、appstore index refresh、
  site include_db、MySQL/PG/Redis/nginx。
- **1C1G（`formal-latest` 复跑）**：`--cpus=1 --memory=192m`，
  容器内 `memory.max=201326592`、`cpu.max=100000 100000`；24 项断言全过，
  `memory.peak=85MiB`，`oom_kill=0`；冷启动 4.8s；读探针 240/240 200、
  893 rps、p95 17.6ms。早期 `saopanel:formal`（11:05）的 82MiB/881 rps 保留为历史对比。
- **回滚（`formal-latest` 复跑）**：`site.source=panel` →
  `/api/site/sites` 200、`/api/v1/sites` 503 `module_source_panel`；切回 `agent` →
  `/api/site/sites` 410 `deprecated_endpoint`、`/api/v1/sites` 200；显式节点地址同样
  被 gate；其它代理（`/api/v1/apps`）两模式正常；最终恢复 agent 默认。
- **双 Agent（`formal-latest` 复跑）**：同一容器内面板自带 agent + 第二 agent（共享
  `api.token`）均 online，`GET /api/nodes` 为 2，每节点 inventory/processes 200，
  node2 文件 API 200。复用同一 node ID/DB 的根因是容器 ENV `SAOPANEL_ROOT` 覆盖了
  配置层 `data_dir`；`env -u SAOPANEL_ROOT` 启动后 node ID/DB 才独立，脚本已改用
  该方式、不再传 `-data` workaround。仍是同容器、同内核的注册/路由/文件根验证，
  不是主机隔离。

### 2.6 P4e 验收完成表

| 项 | 状态 | 证据 / 边界 |
|---|---|---|
| Go 全量（build/test/vet/lintarch） | 已完成 | 95 包：85 ok / 10 无测试 / 0 FAIL；lintarch 0 violation（§3.1） |
| 前端 typecheck/lint/build + P4 相关 UI | 已完成 | 11 文件 109/109；`docker-ui` 21/21、`terminal-v1` 3/3 本轮复跑（§3.2） |
| 正式镜像与 24/24 | 已完成 | `saopanel:formal-latest`（`34c0237e5ef4`，87.3MB）；`accept-p4.sh` 24/24（§3.3） |
| 1C1G（1 vCPU / 192MiB） | 已完成 | `formal-latest` 复跑：`memory.max=201326592`、peak 85MiB、`oom_kill=0`（`P4e-rollback-perf.md` 末尾） |
| 回滚（`site.source` 双向） | 已完成 | panel/agent 两态 410/503/200，`formal-latest` 复跑（同上） |
| 双 Agent | 已完成（同容器） | 2 online，每节点 inventory/processes、node2 files 200；同一容器/内核，非主机隔离（`P4e-dual-node.md` 末尾） |
| 真实 MySQL/PostgreSQL/Redis/nginx | 未完成（P4e 剩余） | 只有 sqlite + fake；镜像无这些服务，缺真实 dump/restore/nginx 证据（D3/D7） |
| 跨容器 / 跨主机双节点 | 未完成（P4e 剩余） | 仅同容器双 agent；节点隔离、离线重连、多面板未跑（D8） |
| 通用 `migrate.<module>` flag | 偏差 | 只有 `site.source`；其余八域无 panel/agent 两态（D1） |
| P5：per-node identity / multi-panel / 旧模块删除 | 不在 P4 范围 | plan 16 §0（硬结论 8）/§1.3；旧 panel 表/模块保留到 P5（D6） |
| Docker build/load、host/install | 计划内非目标 | plan 16 §1.2/§3.7/§3.8 #10；继续 legacy，D2 记录，**不计入 P4 未完成** |

## 3. 验证证据

### 3.1 Go

环境：`go1.23.12 linux/amd64`，`GOROOT=.toolchain/go`，`GOCACHE=.toolchain/gocache`，
`GOPATH=.toolchain/gopath`，`umask 022`。

```text
== go version ==   go version go1.23.12 linux/amd64
== go build ==     exit 0，real 0m3.269s
== go test ==      exit 0，95 个包：85 ok、10 [no test files]、0 FAIL，real 1m52.9s
== go vet ==       exit 0，无输出
== lintarch ==     lint-arch: 0 violation(s)，exit 0
```

`umask` 必须是 `022`：`TestBadPrivateKeyPermissionsRejected` 用
`os.WriteFile(..., 0o644)` 造一个“其他用户可读”的 key，若 shell 是 `umask 077`，
文件实际落成 0600，权限检查不再触发，测试就会把“服务接受了越权 key”报成失败
（本轮首跑即因此假失败，`umask 022` 后通过）。

关键包耗时：`internal/modules/database 47.970s`、`internal/site 21.466s`、
`internal/agentcore 21.171s`、`internal/jobs 19.807s`、`internal/auth 13.506s`、
`internal/api 7.617s`、`internal/core/jobrepo 3.212s`、`internal/core/store 1.841s`、
`internal/core/databaserepo 0.839s`、`internal/core/cronrepo 0.559s`、
`internal/core/appstorerepo 0.268s`、`internal/core/audit 0.182s`、`internal/bff 0.138s`。

`func Test` 计数（非断言数）：`internal/agentcore` 781、`internal/api` 361、
`pkg/agentapi` 51、`internal/core/databaserepo` 32、`internal/core/cronrepo` 26、
`internal/bff` 25、`internal/core/jobrepo` 23、`internal/core/audit` 16、
`internal/core/appstorerepo` 15。新增面：terminal 相关 28、database users 33、
appstore catalog/refresh 13、site include_db/restore DB 14、admin gate 5（22 个写入口用例）、
request/action audit 12、scopejob 根 7。

### 3.2 前端

```bash
cd web
pnpm typecheck                    # exit 0
node scripts/lint-web.mjs         # lint-web: 0 violation(s)
pnpm build --outDir .p4-build-check  # exit 0，built in 13.46s
rm -rf .p4-build-check
```

（以上为 12:55–12:56 上一轮输出；本轮未改前端源码，未重跑。）

P4 相关 UI 测试（`node --test scripts/<name>.test.mjs`；本轮只复跑 `docker-ui` 与
`terminal-v1`，其余数字沿用 12:55–12:56 的上一轮结果）：

| 测试 | pass/total | 说明 |
|---|---:|---|
| `appstore-ui` | 12/12 | ledger+catalog/refresh/动作 |
| `cron-ui` | 9/9 | 任务/运行/根审批入口 |
| `database-ui` | 23/23 | server/database/backup/restore/users/grants/password |
| `docker-ui` | 21/21 | 容器（含 create/终端 ticket）/镜像 pull 同步+进度/网络/卷/compose（本轮复跑） |
| `system-monitor-ui` | 10/10 | v1 services/processes |
| `takeover-ui` | 9/9 | nginx plan/apply |
| `redis-ui` | 5/5 | 含 RDB 下载 |
| `terminal-input` | 5/5 | 输入层 |
| `terminal-v1` | 3/3 | ticket/WS/容器终端共用 ticket（本轮复跑） |
| `site-ui` | 9/9 | 站点、备份、restore/clone、绑定 |
| `p3-site-source` | 3/3 | dashboard 走 v1 |
| **合计** | **109/109** | 11 个文件 |

基线（HEAD 即坏、与 P4 无直接关系）：

| 测试 | pass/total | 失败原因 |
|---|---:|---|
| `security-entrance` | 1/4 | 测试引用不存在的 `EntranceSettings.vue` / `EntrancePanel.vue` |
| `p3-layout-refine` | 4/5 | 测试引用不存在的 `DockerAccessCard.vue` |

两文件合计 5/9；P4 前端矩阵不能在“所有 UI 测试全绿”上签字（D16）。

### 3.3 Docker / P4e

- **正式构建（最终源码）**：`docker build -f deploy/Dockerfile --build-arg
  GOPROXY=... -t saopanel:formal-latest .` 成功；镜像 `34c0237e5ef4`，
  87,270,163 B，2026-12-05T12:54:16Z。`.dockerignore` 已排除 `.toolchain` 与
  `.tmp-*`，主机工具链不再进入构建上下文。前一轮 `saopanel:formal`
  （`662222973218`，11:05:47Z）保留作历史对比。
- **正式镜像冒烟**：`docker run -d -p 18080:8080 -e SAOPANEL_ENTRANCE=off -v
  p4-formal-root:/opt/saopanel saopanel:formal-latest` + `CONTAINER=... BASE_URL=...
  bash scripts/accept-p4.sh` → `SMOKE PASS (skips=0)`，24/24；`etc/agent` 1770
  root:saopanel、`api.token` 0640、cron run succeeded、sqlite backup ready 4096。
  另起独立容器（`-p 18084:8080`、全新 volume）用 13:02 的 `formal-latest` 复跑：
  `SMOKE PASS (skips=0)`，23/23 探针 PASS（外部模式不跑布局断言）。
- **1C1G / 回滚**：见 `docs/evidence/P4e-rollback-perf.md` §3–4 与末尾复跑；cgroup
  限额、资源采样、冷启动、限流观察、`site.source` 双向断言均有原始输出。
  `formal-latest` 复跑结果为 `P4E PASS (skips=0)`、peak 85MiB、893 rps、p95 17.6ms；
  早期 `662222973218`/11:05 采样保留为历史对比。
- **双 Agent**：见 `docs/evidence/P4e-dual-node.md`；`scripts/accept-p4-dual-node.sh`
  已改为 `env -u SAOPANEL_ROOT` 启动第二 agent，输出 `PASS node … inventory/
  processes` 两条 + `PASS nodes=2`，node2 文件 API 200（见该文件“修正”节与末尾
  `formal-latest` 复跑）。
- **时间边界（D9，已关闭）**：`formal-latest` 构建于 12:54:16Z，构建后工作区
  `internal`/`cmd`/`pkg`/`migrations`/`web/src`/`deploy` 无更新文件；24/24 即在该
  最终源码镜像上得到。1C1G、回滚与双 Agent 随后也在同一镜像复跑，无时间边界残留。

## 4. 未完成 / 偏差

### 4.1 本轮已关闭

| 原缺口 | 关闭证据 |
|---|---|
| terminal v1 未做 | ticket/WS/BFF/前端 + 2/node + 28 个测试；`terminal-v1` 3/3 |
| database users/grants/password 未迁 | agent 五条写 + 两条读、BFF 精确写、前端账号页；33 个测试 |
| appstore 无 catalog/index refresh | `/v1/apps/catalog`、`/v1/apps/index/refresh`、前端合并与刷新；13 个测试 |
| include_db 未接（D10 前半） | `site_backup_db.go` + manifest/dump；restore 导入并重绑；前端 `createSiteBackup` 发送 `{include_db}`、按 `db_included` 提示（`site.ts:988`、`BackupTab.vue:88`）；trash restore 绑定仍缺（D10） |
| site restore 不恢复绑定（备份恢复） | `site_restore_db.go` 按 manifest 导入并 `BindSiteDatabase`；trash restore 仍未做（D10） |
| BFF 写路径无 admin gate | `adminOK` 覆盖 16 个写 handler 文件/通用写入口；22 个写入口用例 |
| redis RDB 下载 legacy | `GET /v1/redis/backups/{name}/download` + BFF + 前端；redis-ui 5/5 |
| 审计无 `approval_jti`/`request_id` | request 行写入 11 列；action 行也带两字段（P4a 五域） |
| `scopejob` 把 `etc/agent` chmod 成 0711 | job 根改为 `<root>/jobs`，只 chmod jobs 根；`TestPrepareJobDirKeepsDataDirMode` |
| 正式 Dockerfile 构建未完成 | `saopanel:formal` 构建成功并用其跑 24/24；最终源码 `formal-latest` 复验 24/24 |
| Docker 证据镜像早于最后一批源码（D9） | 最终工作区构建 `saopanel:formal-latest`（`34c0237e5ef4`，12:54:16Z，87.3MB），在其上跑 `accept-p4.sh` 24/24；构建后无源码改动；1C1G/回滚/双 Agent 随后也在同一镜像复跑（`P4e-*` 末尾） |
| Docker 容器 create/终端仍 legacy | `POST /v1/containers` + 容器终端复用 `POST /v1/terminal/tickets` 的 `target`（docker 模块校验 allowlist）；BFF 精确写 + `adminOK`；`docker-ui` 21/21、`terminal-v1` 3/3 |
| Docker 镜像 tag/save/export/push、网络/卷 create/remove、compose up/down/remove 仍 legacy | 对应 agent v1 路由 + BFF 精确写 + 前端全切；save/export 下载走 `/api/v1/images/exports/{name}/download`，push 为 202 三件套；`docker-ui` 21/21 |

### D1 通用 `migrate.<module>` flag 仍只有 `site.source`

- **影响**：plan 的“九个模块两态、旧路径 410/新路径 503、不双写”只在 site 上成立；
  redis/docker/system/security/takeover/terminal/appstore/cron/database 仍只能
  panel+agent 同时在线，不能按模块回滚，旧 `/api/<module>` 仍可写。
- **证据**：`internal/config/config.go` 无 `migrate` 字段；全仓无
  `migrate.<module>` 键；唯一 gate 是 `internal/api/site_source.go`（`site.source`），
  `cmd/saopanel/serve.go:240` 只传 `SiteSource`。`moduleAdminWrites`
  （`internal/api/router.go:284`）只是旧模块管理员校验，不是 flag。
- **下一步**：先抽 config 层 `migrate.<module>=panel|agent`，做一个模块（建议 system）
  的 410/503 两态与“agent 模式停 panel ticker”，再复制到其余域；site 键保留兼容。

### D2 Docker build/load/host/install 为计划内非目标（已记录）

- **结论**：按 plan 16 §1.2（“image push/tag/save/load/export 继续走旧路径并在 P4e
  记录，见 §3.8”）、§3.7（build 进度端点若不在 P4 验收，继续旧 `/api/docker` 并
  记录“未迁移端点”）、§3.8 #10（Docker image push/tag/save/load/export 列 P4a
  非目标），Docker **image build/load** 与 **host/install** 继续走 panel legacy。
  它们是 **P4 的计划内非目标**，**不算 P4 未完成**，也不列 P4e blocker；P4e 只负责
  记录边界。
- **v1 矩阵（已完成）**：容器 list/inspect/logs/stats/start/stop/restart/rename/
  remove/create 与容器终端；镜像 list/pull（同步 + 进度 start/status/cancel）/
  remove/prune/tag/save/export 下载/push start/status/cancel；网络/卷
  list/create/remove；compose list/file/logs/save/apply/up/down/remove。写路径经
  BFF v1 `adminOK` gate（`internal/api/nodes_admin_gate_test.go` 覆盖 container
  create/action、compose save）。
- **legacy 证据（仅 6 处）**：`web/src/api/docker.ts` 的 host（`:535`）、install
  （`:540`）、load（`:889`）、build（`:901`）、build status（`:918`）、build cancel
  （`:922`）仍打 `/api/docker`；文件头 `:11` 注释也写明 build/load/host 仍走 panel
  legacy。`docker-ui` 21/21 只覆盖 v1 矩阵；`terminal-v1.test.mjs` 已断言容器终端
  走 ticket，不再匹配 `/api/docker/containers/{id}/terminal`。
- **为何不做**：build/load 是流式 body（构建上下文/镜像归档），需要进度与取消语义，
  不能照搬 JSON 路由；host/install 是面板的宿主编排动作（安装 Docker Engine/宿主
  环境），不是 agent 领域写。两者都需要单独的契约与安全评审。
- **归属**：P5 或独立任务；P4e 记录为计划内非目标，不列 blocker。若后续要做，先补
  流式上传/进度/取消和宿主编排契约。

### D3 真实 MySQL/PostgreSQL/Redis/nginx E2E 未跑

- **影响**：DSN 解析、socket/TCP 认证、`mysqldump`/`pg_dump` 参数、restore 的
  safety dump、download/Range、redis status/keys/backups、nginx 渲染/证书/`nginx -t`
  都没有真实运行记录；“端到端”只到 sqlite + fake 后端。
- **证据**：`docs/evidence/P4-docker-smoke.md` §5.4 只建 sqlite server，§6 明列
  mariadb/postgresql 未验证；`P4e-rollback-perf.md` §6 明列 nginx/redis 未验证；
  `scripts/accept-p4*.sh` 没有 MariaDB/PostgreSQL/Redis 服务。
- **下一步**：用 `mariadb:11`、`postgres:16`、`redis:7`、`nginx:alpine` 起独立容器，
  跑 dump→下载→sha256→restore→查数据，覆盖 socket 与 TCP；nginx 侧跑一次
  site create/reload/证书。

### D4 1C1G 下单 IP 限流 300/min

- **影响**：面板全局限流 `300 请求/分钟/IP`（`internal/api/ratelimit.go`）把单 IP
  的持续 API 吞吐封顶在约 5 rps；1C1G 的 API 路径 CPU 饱和点无法用单 IP 测出。
  400 请求实测 `200:380, 429:20`，与 320 计入限流 − 300 令牌吻合。
- **证据**：`P4e-rollback-perf.md` §3.4、§5.1；429 响应带 `Retry-After`。
- **下一步**：多 IP/多客户端压测，或临时提高限流做容量测试并单列“非产品默认”；
  不要把单 IP 的 881 rps（240 请求突发）当成持续 API 容量。

### D5 `.sql.gz` 未压缩；site restore 的跨库导入无事务

- **影响**：dump 文件名为 `.sql.gz`，字节是明文 SQL；下载按后缀发
  `application/gzip`，客户端 `gunzip` 会失败；restore 按明文读所以内部往返能跑，
  但对外契约错误。site restore 每个 DB 单独 import，前面的库已导入后失败不会回滚，
  只保留 `<dump>.safety`；绑定失败发生在 site commit 之后，返回 500 但站点已恢复。
- **证据**：`databaseArchiveSuffix=".sql.gz"`（`db_backup.go:56`）；
  `internal/jobs/database_command.go` 的 `mysqldump`/`pg_dump` 直接写 stdout，
  没有 gzip writer；`api_database_backup.go:271` 按 `.gz` 发 `application/gzip`；
  `site_restore_db.go` 文件头明确写“partial-failure window is the documented
  simplification”。
- **下一步**：二选一——child 里 `dump | gzip` 且 import 前 `gunzip`，或把后缀改
  `.sql`、Content-Type 改 `text/plain`；site restore 增加“已导入库”清单与补偿/
  重试语义，或明确接受并写进运维手册。

### D6 旧 panel 表/模块仍在

- **影响**：两套事实源并存；没有 D1 的通用 flag，旧路由仍可写；P4e 的“同一口径”
  会同时看到 panel 旧行为和 agent 新行为。
- **证据**：`internal/modules/` 仍有 appstore/cron/database/terminal/docker/redis/
  system/security/takeover；`migrations/` 仍有 `0006_appstore.sql`、`0008_cron.sql`、
  `0025_database_servers.sql` 等；`internal/api/router.go` 仍挂
  `mountModuleHandlers`。
- **下一步**：P5 范围。P5 前先有 D1 的 flag gate，不能让旧路径无标记继续写；删除时
  按模块逐个切，不做一次性大删。

### D7 正式镜像未覆盖 nginx/site/redis/docker.sock

- **影响**：正式镜像只装 `ca-certificates`/`tzdata`/`util-linux`，没有 nginx、
  redis-server，也没有挂 `docker.sock`；site 创建/reload/证书、redis 读写/备份、
  Docker Engine 读写只能证明失败路径（503 `nginx_missing`/`docker_unavailable`）。
- **证据**：`deploy/Dockerfile` 的 runtime stage；`P4e-rollback-perf.md` §5.3 的
  能力子集表；`P4-docker-smoke.md` §6。
- **下一步**：在镜像或 compose 里加 nginx/redis 服务，挂 `docker.sock` 跑
  containers/images/compose 写；把这些做成可选 profile，不改变默认最小镜像。

### D8 双节点仍是同容器；跨容器/跨主机未验证

- **影响**：两个 agent 在同一容器、同一内核，进程列表相同，不能证明主机级隔离；
  跨容器/跨主机、多面板、断线重连、节点退休均未验证。
- **已更正的事实**：第二 agent 复用同一 node ID/DB 的根因不是 `data_dir` 失效，而是
  镜像 ENV `SAOPANEL_ROOT=/opt/saopanel` 覆盖了配置层 `data_dir`。启动第二 agent 时
  `env -u SAOPANEL_ROOT` 后 `/opt/agent2/etc/agent/agent.id` 与
  `/opt/agent2/state/node.db` 独立生成，`/api/nodes`=2，node2 `files` 200（不再
  `outside_zones`）；`scripts/accept-p4-dual-node.sh:42` 已改为该方式，不再传
  `-data` workaround。
- **仍未验证**：两个 agent 仍同容器/同内核（`formal-latest` 已复跑，但镜像与容器
  拓扑未变）；node2 文件 200 只证明各自根可访问，不证明主机隔离；跨容器/跨主机、
  多面板、断线重连、节点退休未跑。
- **证据**：`docs/evidence/P4e-dual-node.md`（“2026-12-05 修正”节与末尾
  `formal-latest` 复跑）、`scripts/accept-p4-dual-node.sh`。
- **下一步**：用两个容器/两台主机重跑；确认只写 `agent.yaml` 的 `data_dir` +
  清掉 `SAOPANEL_ROOT` 即可分离 node ID 与 zones；再测离线重连、节点退休、多面板。

### D9（已关闭）Docker 证据镜像早于最后一批源码

- **关闭证据**：最终工作区构建 `saopanel:formal-latest`（`34c0237e5ef4`，
  2026-12-05T12:54:16Z，87,270,163 B），并在该镜像上跑 `accept-p4.sh` 24/24；
  构建后 `internal`/`cmd`/`pkg`/`migrations`/`web/src`/`deploy` 无更新文件。
- **残留**：无。1C1G 采样、`site.source` 回滚与双 Agent 已在 `formal-latest` 复跑
  （`P4e-rollback-perf.md` / `P4e-dual-node.md` 末尾）；双 Agent 仍是同容器，见 D8。

### D10 trash restore 不恢复绑定（`include_db` 前端已关闭）

- **已关闭（前端接线）**：`createSiteBackup` 发送 `{include_db: includeDB}`，成功提示
  读取响应里的 `db_included`（不是请求参数）；`site.ts` 注释已同步。
- **剩余影响**：站点回收站 restore 只恢复 site 行/配置/root，不恢复
  `sp_site_databases`；前端 `res.bindings_restored ?? 0` 仍只能为 0，回收站恢复后
  站点与数据库的绑定关系丢失。
- **证据**：`web/src/api/site.ts:978-991`、`views/site/components/BackupTab.vue:88`；
  `site_restore_db.go` 只为备份 restore 调 `BindSiteDatabase`；`site_trash_restore.go`
  无 binding 逻辑；`bindings_restored` 只在 panel 旧模块
  `internal/modules/site/service_trash.go:25` 出现。
- **下一步**：trash restore 在同一事务里恢复绑定并返回
  `bindings_restored`/`binding_warnings`。

### D11 jobs 没有 SSE `/v1/jobs/{id}/events`

- **影响**：202 客户端只能轮询；长任务日志/进度没有流。capabilities 的 jobs
  `streaming=[]` 与此一致。
- **证据**：`internal/agentcore/api_jobs.go:9` 注释明确 SSE 未做；全仓无
  `/v1/jobs/{id}/events`。
- **下一步**：按 §10.4 加 SSE（Last-Event-ID/心跳），或把“轮询”写进 P4 契约并
  在 capabilities 里明确。

### D12 P4b/c/d 没有 action 级审计行

- **影响**：所有写都有 `api.write` request 行（含 method/status/request_id/jti），
  但 appstore install、cron run、database restore 这类“发生了什么”的 action 事件
  仍只有 P4a 五域；审计链能回答“有人写了”，不能直接回答“装了什么/恢复了哪个库”。
- **证据**：`emitActionAudit` 调用方只有 `api_system.go`、`api_redis.go`、
  `api_docker.go`、`api_docker_images.go`、`api_docker_compose.go`、
  `api_takeover.go`、`api_security.go`；`api_apps_write.go`/`api_cron_write.go`/
  `api_database_write.go`/`api_db_users_write.go` 无 `Emit`。
- **下一步**：在三个域的成功/失败点补 action 行；先补 destructive
  （appstore.install/uninstall、database.restore、database.user.delete/password）。

### D13 DSN 仍未加密

- **影响**：管理 DSN 以明文存放在 `state/secrets/databases/<id>.dsn`（0600）；
  agent 数据根/卷被复制或 root 被攻破即泄露数据库管理凭据，备份卷同样携带明文。
- **证据**：`internal/agentcore/db_secrets.go:10` 只做 0700/0600 与原子写，没有
  加密；`databaserepo` 只存 `secret_ref`。
- **下一步**：用节点本地密钥（secretbox/age）加密并版本化文件格式；没有密钥管理
  前不要自造加密。P5 前至少把“0600 明文”写进安全例外。

### D14 cron system backend 与统一 spec

- **影响**：`backend=system` 只记录不执行；手动 run 409
  `cron_backend_unsupported`，scheduler 的 `Due` 排除 system；panel 旧 cron 仍可跑
  system crontab，混合模式下 system 任务仍由 panel 执行。agent 的 `cron_run` spec
  与 panel 的 `jobs.Spec` 不是同一 schema，跨模式历史/回放不能互换。
- **证据**：`internal/agentcore/api_cron_write.go:165`、`cron_scheduler.go`、
  `internal/agentcore/cron_spec.go` 与 `internal/jobs/types.go` 两套 spec；
  `web/src/api/cron.ts:367` 仍从 legacy 取 backends。
- **下一步**：若 P5 要迁 system，需单独任务（crontab 写入、root 审计、回滚）；
  统一 spec 建议在 node job 层定义版本化 schema。

### D15 security 四个读仍 legacy；主机名校验仍只在前端

- **影响**：baseline/ports/ssh audit/firewall status 不是 agent 事实源；firewall/SSH
  的 `confirm` 主机名校验只在浏览器，BFF 规范化时仍丢弃 `confirm`/`plan_token`，
  agent 不比对 `os.Hostname()`；绕过前端直接调 BFF 可在不知道主机名时排定变更。
- **证据**：`web/src/api/security.ts:280-292` 仍 `fetch('/api/security/...')`；
  `internal/api/nodes_security.go:217` 丢弃两个字段；agent `api_security.go` 无
  hostname 比较。
- **下一步**：补 v1 只读端点并切前端；agent 用 `os.Hostname()` 比对 `confirm`，
  BFF 不要先丢 `confirm`；`plan_token` 仍可留在前端。

### D16 UI 基线仍有 4 条失败

- **影响**：`security-entrance` 1/4、`p3-layout-refine` 4/5 失败，测试引用已不存在的
  组件（`EntranceSettings.vue`、`EntrancePanel.vue`、`DockerAccessCard.vue`）；
  P4 前端矩阵无法宣称“全部 UI 测试全绿”。
- **证据**：本轮 `node --test` 的 `ENOENT` 输出；这两组测试在 HEAD 就坏，与 P4 无
  直接关系。
- **下一步**：修到现有视图或删除过时测试并记录；不要把 P4 相关 109/109 当成全仓
  109/109。

### D17 OpenAPI 与实现漂移

- **影响**：`docs/design/agent-api.openapi.yaml` 只有少量 P4 路径，且 terminal 仍写
  `POST /v1/terminal/sessions`（实现是 `/tickets`）；database users、appstore
  catalog/refresh、redis download、site include_db 均未补。
- **证据**：`grep '/v1/terminal'` 只命中旧 `sessions` 描述；OpenAPI 无
  `/v1/apps/catalog`、`/v1/apps/index/refresh`、`/users`、`/grants`、`/password`、
  `/v1/redis/backups/{name}/download`。
- **下一步**：用 md 契约补 OpenAPI，或明确“OpenAPI 不是 P4 验收门”并把这句话写进
  P5 入口。

### D18 P4e-3 的 fixture/安全演练没有独立证据

- **影响**：plan P4e-3 要求“删库→迁移→fixture→功能/E2E、两次重置一致、安全矩阵”，
  本轮只有 1C1G/回滚/双节点；fixture CLI 或重置一致性报告、路径逃逸/审批重放/
  terminal ticket 重放/跨节点/Docker allowlist 的演练记录未产出（相关单测存在）。
- **证据**：`docs/evidence/` 无 P4 fixture/security 演练文件；`scripts/` 无
  `accept-p4-fixture*.sh`；P4e-3 的验收项只在 plan 里。
- **下一步**：P5 入口补 fixture 重置两次 sha 对比与安全演练脚本；至少覆盖
  terminal ticket 重放、审批跨节点重放、Docker allowlist、路径逃逸。

### D19 cron/database 的 202 不重写 Location

- **影响**：BFF 返回的 202 里，appstore 的 `Location: /v1/jobs/{id}` 会被改写成
  `/api/v1/jobs/{id}`，cron run 与 database dump/restore 的 202 直接透传 agent
  响应，浏览器拿到的是 agent 路径，不能直接跟随。
- **证据**：`internal/api/nodes_apps.go` 有 `writeAgentAppJobLocation`；
  `nodes_cron.go`/`nodes_database_backup.go` 走 `writeAgentReadResponse`，而
  `bff.Response` 不带 Location。
- **下一步**：把 appstore 的 Location 重写抽成公共函数，在 cron/database 的 202
  分支统一调用；或在 BFF 响应层统一处理。

## 5. 未验证项（环境限制）

- 真实 Docker Engine 的容器/镜像/网络/卷/compose 读写（正式镜像未挂
  `docker.sock`；只有 503 失败路径）；
- 真实 systemd 服务动作（容器无 systemd）；
- 真实 nginx site/证书/`nginx -t` reload（镜像无 nginx）；
- 真实 redis-server 的 status/keys/backups；
- MariaDB/PostgreSQL 的真实 dump/restore/download；
- panel+agent 跨容器/跨主机、home 切换、离线/凭据失败、跨节点代理；
- 浏览器端手测（本轮只有源码级 UI 测试）；
- 多 IP 并发（单 IP 受 300/min 限流）；
- 双 Agent 的主机级隔离（1C1G/回滚/双 Agent 均已在 `formal-latest` 复跑，但两个
  agent 仍在同一容器/内核，见 D8）。

## 6. 文件与复跑

- 修改：`docs/evidence/P4-implementation.md`（本文件）、
  `docs/plan/16-P4-实施任务.md` 顶部“P4 实现状态”块。
- 未改 Go/前端/Docker/迁移/README/其他 docs；未 `git add`、未 `commit`。
- 本轮临时构建目录 `web/.p4-build-check` 已删除；`web/dist` 未被本轮改写。
- 复跑：

```bash
# Go
export PATH="$PWD/.toolchain/go/bin:$PATH" GOCACHE="$PWD/.toolchain/gocache" \
       GOPATH="$PWD/.toolchain/gopath" GOTOOLCHAIN=local
go build ./... && go test ./... -count=1 && go vet ./... && go run ./internal/tools/lintarch

# 前端
cd web
pnpm typecheck && node scripts/lint-web.mjs
pnpm build --outDir .p4-build-check && rm -rf .p4-build-check

# P4 相关 UI（109 项）
node --test scripts/appstore-ui.test.mjs scripts/cron-ui.test.mjs \
  scripts/database-ui.test.mjs scripts/docker-ui.test.mjs \
  scripts/system-monitor-ui.test.mjs scripts/takeover-ui.test.mjs \
  scripts/redis-ui.test.mjs scripts/terminal-input.test.mjs \
  scripts/terminal-v1.test.mjs scripts/site-ui.test.mjs scripts/p3-site-source.test.mjs

# Docker（正式镜像已用最终工作区构建；重建需要 registry/缓存）
docker build -f deploy/Dockerfile --build-arg GOPROXY=https://goproxy.cn,direct \
  -t saopanel:formal-latest .
./scripts/accept-p4.sh
# 对已在运行的最终镜像复跑（不重建、不清理容器）
CONTAINER=p4e-refresh BASE_URL=http://127.0.0.1:18084 ./scripts/accept-p4.sh
ADMIN_PASS='P4e-Rollback-2026!' ./scripts/accept-p4-rollback.sh
IMAGE=saopanel:formal-latest ./scripts/accept-p4-dual-node.sh
```

## 7. 给 P5 的建议

1. **固定最终镜像的证据口径**：`saopanel:formal-latest`（`34c0237e5ef4`）已消掉
   “镜像早于源码”（D9），并在其上完成 24/24、1C1G 采样、`accept-p4-rollback.sh`
   与 `accept-p4-dual-node.sh`；此后任何源码改动都重新构建再复验。
2. **flag 是一号工程**：抽 `migrate.<module>=panel|agent`，先 system 两态（旧 410/
   新 503、agent 模式停 panel ticker），再复制到 appstore/cron/database/docker/
   redis/security/takeover/terminal；有 flag 才删旧模块（D1/D6）。
3. **Docker 按非目标收口**：build/load/host/install 已按 plan 16 §1.2/§3.7/§3.8 #10
   记录为 P4 计划内非目标，继续 legacy；P4e 内的 Docker 剩余是挂 `docker.sock` 跑
   真实 Engine 冒烟（D7），不是端点迁移（D2）。P5 若要做 build/load，先补流式上传/
   进度/取消与宿主编排契约。
4. **真实数据面**：MariaDB/PostgreSQL/Redis/nginx 四个独立容器 E2E；同时决定
   `.sql.gz` 压缩或改后缀、site restore 跨库补偿、DSN 加密（D3/D5/D13）。
5. **双节点升级为跨容器/跨主机**：`SAOPANEL_ROOT` ENV 覆盖已定位为复用 node ID
   的根因，`env -u SAOPANEL_ROOT` 后 node ID/DB 分开；在此基础上用两容器/两主机
   验证“只写 `agent.yaml` 的 `data_dir` + 干净环境”即可分离，再测离线重连、
   节点退休、多面板（D8）。
6. **体验与契约收口**：trash restore 绑定、jobs SSE、security 四读+hostname 校验、
   P4b/c/d action 审计、OpenAPI 对齐、UI 基线测试修/删、fixture 与安全演练脚本
   （D10–D19）。

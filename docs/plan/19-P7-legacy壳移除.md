# P7 legacy 壳移除计划

> **状态（2026-12-06）：P7-0 至 P7-6 已完成。** §0 的“当前事实”是删除前的快照，不再是
> 现状：旧路由已 404、旧表已 drop、panel 作业队列已删除、页面目录已由 `panelnav` 提供。
> 本文件保留为删除过程与决策记录；现行状态以代码与 §3 各阶段验收为准。
>
> 2026-12-06。P6 已完成运行时单源切换，但旧模块、旧路由、旧表仍在。
> 本计划的目标是删除这些壳，不是再改运行时语义。删除是不可逆阶段，必须按证据逐批推进。

## 0. 当前事实

- 运行时权威已是 agent：file/database/cron/site/appstore/redis/system/logs/backups/docker host。
- 旧 HTTP 入口现状：
  - `/api/file`、`/api/database`、`/api/cron`、`/api/site`、`/api/appstore`、`/api/redis`、`/api/system` 返回 410。
  - `/api/logs/lifecycle`、`/api/logs/panel-backups` 返回 503（panel 侧未接线）。
  - `/api/jobs` 的 create/cancel/retry 已 403；历史读仍在。
- panel 后台：`moduleOwnedByAgent` 跳过 site/appstore/redis/system/database/file/cron 的 `Start`；appstore `StartBoot` 跳过。
- panel AI 工具：site/appstore/file/cron/logs/database 在 agent owner 下禁用。
- `migrate.site/appstore/redis/system/database/file/cron` 仍存在，作为过渡开关。
- 旧表仍在 panel DB：`sp_*` 域表、`jobs/job_attempts/job_logs` 等。
- 旧模块仍提供 UI 菜单/路由；这是不能直接删模块的主要原因。

## 1. 原则

1. **先解耦 UI，再删模块**：页面目录不能继续依赖领域模块的 `Routes/Meta`。
2. **先扫引用，再删代码**：开发阶段不做 410 长周期过渡，但必须先扫清路由/表/import 调用方。
3. **旧表直接丢弃**：用户已确认开发阶段不做数据兼容；只保留代码回滚点。
4. **共享类型先搬家**：agent/BFF/API 仍用的类型不能跟着旧模块一起删。
5. **代码可回滚，数据不回滚**：删除前保留 tag/镜像；旧表数据按决策丢弃。
6. **不删除 panel 自身域**：dashboard、auth、RBAC、audit、AI、settings、monitor、terminal 不是本次 legacy。

## 1.1 用户决策（2026-12-06）

- **不保留 dev 回退**：直接删除旧模块，不保留 `-tags legacy`。
- **不做旧数据兼容/导出**：开发阶段旧表直接 drop，能删干净就删干净。
- **不做旧路由 410 过渡**：删除后直接 404。
- **docker build/load 上传迁 agent**：本次一起做，不再保留 panel 上传暂存。
- 页面目录仍必须先解耦，否则删模块会丢 UI。

## 2. 域清单

| 域 | 旧代码 | 旧 HTTP | 旧表 | 主要共享依赖 | 删除前置 |
|---|---|---|---|---|---|
| site | `internal/modules/site` | `/api/site` 410 | `sp_sites`、versions/trash/certs/backups/site_databases/category | BFF types、DB binding、UI | 页面目录、备份/恢复语义确认 |
| appstore | `internal/modules/appstore` | `/api/appstore` 410 | `sp_appstore_installed` | manifest/index 类型、jobs | 页面目录、agent index 状态 |
| database | `internal/modules/database` | `/api/database` 410 | `sp_database_sources/servers/databases/backups` | DSN、site bindings、UI | agent v1 全 parity |
| cron | `internal/modules/cron` | `/api/cron` 410 | `sp_cron_tasks` | `internal/cron`（agent 也用） | agent system backend 验收 |
| file | `internal/modules/file` | `/api/file` 410 | 无（trash 在状态树） | policy/pipeline/trash | 文件页、AI 工具确认 |
| logs | `internal/modules/logs` | lifecycle/backups 503；读已 v1 | 无域表；panel.yaml | audit、lifecycle、selfbackup、UI | 页面目录、audit 读保留 |
| redis | `internal/modules/redis` | `/api/redis` 410 | 无 | 备份目录、UI | 页面目录 |
| system | `internal/modules/system` | `/api/system` 410 | 无 | 服务/进程类型、UI | 页面目录 |
| jobs | `internal/jobs` + `internal/api/jobs.go` | create 403；历史读 | `jobs/job_attempts/job_logs` | AI/审计/UI | 确认无 panel job 生产者 |
| docker | `internal/modules/docker` | build/load/host-install 旧路径 | 无 | UI、agent docker | build/load 上传迁 agent（P7-3.5） |

## 3. 阶段

### P7-0 删除前检查

- 不做 7 天/发布周期兼容；开发阶段直接删。
- 记录删除前 git tag/镜像，作为代码回滚点（不承诺数据回滚）。
- 生成引用清单：旧路由、旧表、旧 import、旧 AI 工具、旧测试。
- 验收：清单完整；所有旧调用方已切 v1。

### P7-1 页面目录解耦

问题：删模块会同时删 UI 菜单/路由。先把“页面”从模块抽出。

- **`panelnav` 是什么**：一个与后端模块无关的静态页面目录。它只描述“用户能打开哪些页面”，
  不持有数据库、不执行任务、不 import 领域模块。建议字段：
  `key/path/component/title/icon/order/group/enabled`。
  这样删除 `internal/modules/database` 后，`/database` 页面仍由 `panelnav` 注册，
  页面内部只调用 BFF/agent API。
- 新增 `internal/panelnav/catalog.go`（或 `internal/panelpages`）：
  - `web/src/router`、侧边栏、`registry.Routes` 改读该目录。
  - 静态注册页面：dashboard、sites、apps、databases、redis、docker、files、logs、cron、system、security、settings、ai、terminal、monitor。
  - 每页：key、path、component、title、icon、order、group、enabled。
- `registry.Module` 不再必须提供 `Routes()`；模块只保留后端能力。
- panel 启动时由 `panelnav` 生成菜单/路由，不再遍历领域模块的 `Routes`。
- 前端 `router`/侧边栏改读该目录；页面组件仍可独立存在。
- 验收：禁用任意领域模块，页面仍可导航；现有 UI 测试全绿。

### P7-2 删除 owner 开关与门禁

- 删除 `migrate.site/appstore/redis/system/database/file/cron` 及 `SiteSource`/`AppstoreSource`/`RedisSource`/`SystemSource`/`DatabaseSource`/`FileSource`/`CronSource`。
- 删除 `internal/api/module_sources.go`、各 `*_source.go` 的 gate、`cmd/saopanel/moduleOwnedByAgent`。
- 旧 410/503 mount 与旧路由处理器直接删除，路径自然 404；不做过渡期。
- 删除 `scripts/accept-p5c-*` 里两态断言，改为单态断言。
- 验收：`grep` 无 `migrate.database|migrate.file|...`；无两态测试。

### P7-3 删除 panel 领域 HTTP/service

按域拆小 PR，每域一个：

1. 删 `Routes()/HTTP()/Tools()` 中旧 surface；保留仍被 BFF/agent 使用的类型。
2. 删模块 `New/Deps` 中 panel 执行依赖（DB writer、pipeline、installer、jobs/queue、approval）。
3. 删模块注册（`internal/modules/registry.go` 一行）与 `modules.Deps` 字段。
4. 删 `cmd/saopanel` 的 deps 构造（`siteDepsFor`、`databaseDepsFor`、`appstoreDeps` 等）。
5. 删 `handOverQueue` 中该域绑定。
6. 删旧 API 路由/处理器/测试；保留 BFF。
7. 旧 410 测试先改成 404，再删除测试。
8. 删模块前修 AI 巡检：`internal/modules/ai/stores.go` 的 `moduleStatus` 不能再用
   `AllMenus()` 推断模块存在；改用注册模块 roster（`Names/Get`），否则被删域会显示 enabled/ok。
9. 页面会继续存在且 enabled=true；如果产品要表达“后端未安装”，给 `panelnav.Page`/API
   加显式状态，不要从模块是否存在反推。

删除顺序建议：

- 先 system/redis（无表、页面简单）。
- 再 file/cron/logs（共享 agent 代码多，先搬 shared）。
- 再 site/appstore（依赖多）。
- 最后 database（DDL/DSN/备份最复杂）。
- jobs 单独最后。

验收每域：

- `go test ./...`、`lintarch`、OpenAPI、web。
- `grep` 无 import；`go list` 无依赖。
- panel 运行时无该域 writer/Start/queue。
- E2E：旧路由 404，新 v1 正常。

### P7-3.5 docker build/load 上传迁 agent

- agent 新增流式归档上传：
  - `POST /v1/images/import`（或 `POST /v1/files/upload` 到 `state/images/inbox`）接收 tar/tar.gz/context；
  - 流式落盘、临时文件、断线清理、审批/幂等；落盘后 build/load 按 inbox 路径执行。
  - 单流默认 8 GiB（可配 64 GiB），1 MiB 帧，不整包进内存。
- panel BFF 只做流式转发，不落本地临时文件、不解析 Dockerfile。
- 前端 build/load 从 panel 上传切 `/api/v1/images/...`。
- 验收：大于内存的 tar 上传、断线清理、审批绑定、真实 docker build/load。

### P7-4 删除 panel jobs 执行

- 确认无 panel job 生产者：appstore/site/database/cron 都已走 agent 202/job。
- 删 `internal/jobs` 的 executor/queue 写入口；保留 audit/history 读？若 UI 只看 agent `/api/v1/jobs`，删表前先切。
- `handOverQueue`、`SetJobs`、module `Queue` 接口删除。
- 删除 `jobs/job_attempts/job_logs` 前先迁移历史；或保留只读归档表。
- 验收：`POST /api/jobs` 不存在；panel 无 job runner；AI/工具不引用。

### P7-5 删除旧表（一次性开发迁移）

- 用户已确认开发阶段不做数据兼容/导出；**不保留长期 `legacy drop` 命令**。
- 用一个一次性开发迁移（或一次性脚本）直接 drop，合并后不再保留维护入口：
  - 建议 `migrations/0044_drop_legacy_panel_domain.sql`。
  - 按 FK 顺序 drop：site_databases -> site_backups/certs/versions/trash -> sites；
    database_backups -> databases -> servers/sources；cron；appstore；panel jobs。
  - `jobs/job_attempts/job_logs` 一并删除；panel 不再有 job 历史表。
- 迁移/脚本只进入开发基线，不进入生产升级路径；开发库升级后表不存在。
- 验收：旧开发库执行后表不存在，panel 启动无查询错误；最终代码无 drop 命令/脚本残留。

### P7-6 清尾

- 删除旧 tests、scripts、docs 中“保留 legacy”的现行描述，保留历史证据。
- 删除 `deploy/config.example.yaml` 旧开关；更新 OpenAPI/README。
- 最终报告：删除清单、保留清单、共享类型去向、迁移窗口、回滚点。

## 4. 共享类型搬家

删除前先决定归属：

- site/appstore/database 的 API 类型：移到 `pkg/` 或 agent/BFF 的 public 包。
- cron：`internal/cron` 保留（agent 使用）。
- file：`policy`/`pipeline`/`trash` 保留（agent 使用）。
- logs：`loglife`/`selfbackup`/`audit` 保留（agent/panel 自身用）。
- `internal/jobs` 类型若仍被 AI/历史页使用，先复制到 `pkg/job` 或只读模型。

禁止：为了删模块把共享类型复制两份；先搬家再删。

## 5. 验证矩阵

| 检查 | 命令/证据 |
|---|---|
| 全量测试 | `go test ./... -count=1` |
| 架构 | `go run ./internal/tools/lintarch` |
| OpenAPI | `scripts/gen-openapi`、`scripts/check-openapi` |
| Web | `pnpm typecheck/lint/build` |
| 旧路由 | 404 断言；旧 handler 不存在 |
| 旧表 | 一次性迁移后表不存在；新库启动正常 |
| E2E | cutover、MariaDB/PostgreSQL、cron、logs、backups、dual-node |
| 回滚 | 上一镜像（代码回滚；开发数据不承诺恢复） |

## 6. 风险

- UI 页面随模块删除消失：P7-1 必须先完成。
- 共享类型误删：P7-4 搬家清单。
- panel 仍有隐藏 writer：P7-2/P7-3 的 grep + E2E。
- 数据不可逆：用户已确认开发阶段直接删，不做导出；只保留代码回滚点。
- 多 panel/跨主机尚未完成：删除 legacy 不会解决 transport；两者独立。

## 7. 已确认决策

1. **不保留 dev 回退**：彻底删除。
2. **旧表**：开发阶段用一次性迁移直接 drop，不导出、不兼容；不保留 drop 命令。
3. **旧路由**：删除后直接 404，不做 410 过渡。
4. **页面目录**：菜单/路由抽到静态 `panelnav`，模块只留后端能力。
5. **jobs**：panel job 历史与执行一并删除；agent job 不受影响。
6. **panelnav**：静态页面目录，模块只保留后端能力。
6. **docker build/load**：上传迁 agent；panel 不再暂存。

## 8. 冻结的默认

1. 一次性旧表迁移只放在**开发基线**；正式 tag 不带该迁移。
2. 不保留旧域名测试 fixture；旧测试随旧代码删除。
3. 不保留 `legacy drop` 命令；迁移执行后代码里没有 drop 入口。
4. 删除顺序按 P7-3 的 system/redis -> file/cron/logs -> site/appstore -> database -> jobs。

## 9. 开工门禁

已满足，可以开工：

- P6 运行时单源已完成，旧 HTTP 面已有 410/503 证据。
- P7-1 `panelnav` 不依赖 P8；可独立先做。
- 旧表一次性迁移可按开发库直接验证。
- 代码回滚点：当前镜像 `b88bc68a1a86`（或删除前最新 tag）。

首批提交建议：

1. `panelnav` 目录 + 菜单/路由切换（无后端删除）。
2. 删除 `moduleOwnedByAgent`/`migrate.*`/`*Source`/410 mount。
3. 删除 system/redis 两个无表域。
4. 删除 file/cron/logs 前先搬 shared 类型。
5. site/appstore/database 逐域删除。
6. 一次性开发迁移 drop 旧表 + 清 tests/scripts。

每个 PR 必须通过：

```text
go test ./...
go run ./internal/tools/lintarch
scripts/gen-openapi / check-openapi
web typecheck/lint/build
```

## 10. 不能开工的情形

- 如果 P7-1 `panelnav` 未完成，不要先删任何提供 UI 菜单的模块。
- 开发库基线已定：一次性迁移只进开发基线；正式 tag 不带该迁移。
- 如果还有旧域名调用方未切 v1，不要删除对应 handler。

# P9-2 M-4 / M-5 implementation evidence

工作树：`/root/work/saopanel-git`（未 `git add`/`commit`、未跑 Docker、未生成 web dist、未改文件/终端/Docker/AI 代码）。

## M-4 数据库导出 / 全实例 dump / 文件导入 / 定时备份

### Agent v1 端点（manifest + OpenAPI 已更新）

| 方法 | 路径 | 工具/风险 | 行为 |
|---|---|---|---|
| `POST` | `/v1/database/databases/{id}/export` | `database.export` / write | 排队单库 SQL dump；202 `{job_id,backup_id,download_path}` |
| `POST` | `/v1/database/servers/{id}/export` | `database.export` / write | 排队全实例 dump；MariaDB `mysqldump --all-databases`，PostgreSQL `pg_dumpall`；202 同上 |
| `GET` | `/v1/database/servers/{id}/backups` | read | 该服务器 `scope=instance` 的备份目录 |
| `GET` | `/v1/database/imports` | read | 返回绝对导入暂存目录（0700） |
| `POST` | `/v1/database/databases/{id}/import` | `database.import` / **destructive** | body `{path,confirm,name?}`；confirm 必须等于数据库 id；202 `{job_id}` |

- 下载仍用 `GET /v1/database/backups/{id}/download` 流式 `http.ServeContent`；删除仍用 `DELETE /v1/database/backups/{id}`。
- 导入使用现有 `database_import` 子进程路径：先做安全 dump，失败回滚，成功后删除暂存文件；`importFile` 按魔数识别 gzip / 明文 SQL。
- 无行编辑器。
- 备份目录新增 `server_id` + `scope`（迁移 `migrations/node/0043_database_backup_scope.sql`，旧行回填 server_id）。全实例归档不允许恢复进单库（`database_restore` 返回“full-instance archive”）。

### Panel BFF

`internal/api/nodes_database_write.go` 增加三条精确写路由：
- `servers/{id}/export`、`databases/{id}/export` → `database.export` (write)
- `databases/{id}/import` → `database.import` (destructive)
读写代理继续覆盖 `GET .../backups` 与 `GET /v1/database/imports`。BFF 测试表新增 3 条路径/工具/风险断言。

### 数据库 UI

- `DatabaseTransferPanel.vue`：每库「导出 SQL」「从文件导入」「定时备份」。
  - 导入：文件先经现有分片/同步流式上传 `api/file.uploadFile` 到 agent 导入目录，显示上传百分比；随后 destructive 导入，1.2s 轮询 `/api/v1/jobs/{id}` 显示 job 进度/终态。
  - 定时：创建 `database_backup` cron 任务，保留份数可填。
- `ServerInstanceBackups.vue`：服务器「整实例导出」按钮、目录列表、下载、按备份 ID 二次确认删除、排队/运行中自动轮询。
- phpMyAdmin 入口未改，仍是详情页。

### 定时任务类型

- `protocol.CronTask` 新增 `app_id/server_id/database_id`；`cron.TypeDatabaseBackup`。
- Agent `job_cron_database.go`：解析目标 → 创建备份目录行 → 复用 `databaseDumper.dumpBackup`（同一 dump 状态机）→ 保留策略只删除名称以 `cron-` 开头且超过 keep 的归档；手动备份绝不被删。
- `RegisterCronExecutors` 增加 `db *store.DB` 参数（`cmd/agent` 已接线）。
- Cron 表单新增「数据库备份」类型与字段。

## M-5 卸载保留 / 删除数据

- `POST /v1/apps/{id}/uninstall` body 新增 `keep_data` 与必填 `confirm`（= app id，422 `args_invalid` details `field=confirm/reason`）。
- `appActionSpec` 持久化 `keep_data`；`appstoreRun` 默认 `keep_data=true`（安全默认），显式 false 才置 `DeleteData=true`。
- 子进程：`UninstallOptions{KeepData,DeleteData}`；`removeDataTree` 只删除 `<data>/<id>`，拒绝 symlink、越界和非目录；缺失视为成功。
- 前端：`ProgramUninstallDialog.vue` 增加「保留数据目录（推荐）」开关、文案区分、仍要求输入程序 ID；`act()` 发送 `{confirm,keep_data}`。
- 审计：agent 队列成功时 `emitActionAudit("apps.<action>", tool, id, {job_id, keep_data})`。

## 验证

```text
go build ./...                                            EXIT 0
go test ./... -count=1 (umask 0022)                        EXIT 0（在最终纯拆分前；拆分后目标包见下）
go test ./internal/agentcore ./internal/jobs ./internal/api ./internal/cron \
        ./internal/core/databaserepo ./internal/core/store \
        -run 'Database|CronDatabase|AppUninstall|NodeP4Database|AgentDatabaseWrites' -count=1
        → 6 包全 ok
go run ./internal/tools/lintarch                          lint-arch: 0 violation(s)
scripts/gen-openapi                                       OpenAPI 已重生成
pnpm --dir web typecheck                                  EXIT 0
node web/scripts/lint-web.mjs                             lint-web: 0 violation(s)
cd web && pnpm build                                      ✓ built
node --test web/scripts/*.test.mjs                        313 tests, 313 pass, 0 fail
```

修复记录：`TaskParamsFields.vue` 的 `v-else` 分支顺序（`log` 改为 `v-else-if`，
`database_backup` 作为最后的 `v-else`）与缺失的闭合 `</div>` 已修正；
`database-ui.test.mjs` 的退役 helper 正则不再误禁 v1 的
`exportServerDatabase` / `exportServerInstance` / `importServerDatabase` /
`deleteDatabaseBackup`，并新增正向断言。
注：`pnpm build` 重新生成了 `web/dist`（未 `git add`/`commit`）。

新增/更新测试：
- `internal/agentcore/api_database_export_test.go`：单库/整实例导出 202+目录行+job spec、busy、SQLite 拒绝、实例列表隔离、导入 202/确认/越界/错误工具。
- `internal/agentcore/db_import_test.go`：实例 planner（AllDatabases/pg_dumpall）、上传导入 planner、SQLite/越界拒绝、导入 spec、实例归档不可 restore。
- `internal/jobs/database_instance_test.go`：子进程全实例命令。
- `internal/agentcore/job_cron_database_test.go`：单库/整实例 cron、保留策略只删 cron 行、缺失目标失败。
- `internal/cron/database_backup_test.go`：参数/ID/keep 校验。
- `internal/jobs/appinstall/keep_data_test.go`：保留数据、显式删除、默认调用不删数据。
- `internal/agentcore/api_apps_write_test.go`：uninstall confirm 必填/不匹配、keep_data spec、Run 的 Keep/Delete 标志。
- `internal/api/nodes_database_write_test.go`：三条 BFF 新写路由路径/工具/风险。
- `internal/core/store/p4d_database_schema_test.go`：新列。

## 剩余 / 未做

1. 最终拆分后未再跑完整 `go test ./...`（按 lead 要求避免长套件）；已跑 build + 目标包 + lintarch 全绿。建议合并前补一次完整套件。
2. 未跑真实 mysqldump/pg_dumpall/psql 与浏览器 E2E（本任务禁止 Docker/真实节点）。
3. Web node 测试未重跑（只要求 typecheck/lint，均通过）。
4. 未提交工作树（按任务要求）。

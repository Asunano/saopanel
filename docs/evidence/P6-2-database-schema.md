# P6-2 database schema DDL（部分）

> 2026-12-06。目标：panel 不再直接连数据库执行 DDL。

## 已完成

- agent v1 `POST /v1/database/servers/{id}/databases`
  - 有 stored DSN 时先执行引擎 `CREATE DATABASE`
  - 再写 registry 行
- agent v1 `DELETE /v1/database/databases/{id}`
  - 有 stored DSN 时先 `DROP DATABASE`
  - 再删 registry 行
- `databaseSchemaBackend`：
  - MariaDB：`CREATE/DROP DATABASE`
  - PostgreSQL：`CREATE/DROP DATABASE`
  - schema 名走既有 normalize
- 无 DSN 的 legacy/row-only 注册保持原行为（测试/开发）
- 前端 schema create/delete 已是 v1，现真正落到引擎
- `GET /v1/database/databases/{id}/schema`：只读表/列 introspection
- 前端 SchemaPanel/PreviewPanel 使用该 v1 endpoint
- v1 服务器数据库页新增“查看 Schema”弹窗（`ServerSchemaModal`）
- 数据库页移除“外部只读源”tab；只保留 v1 server registry
- 删除未使用的 SourceDetail/SourceRegistryPanel/旧 query/preview/schema/backups 组件
- `database-ui.test.mjs` 22/22 通过
- 面板 `/api/database/.../query|preview|query-enabled` -> 410；AI `database.query/preview/set_query_enabled` 工具移除

## 验证

```text
go test ./... -count=1        PASS
go build / go vet / lintarch  PASS
```

## 2026-12-06 SQLite 退役（用户决策）

用户确认 SQLite 不常用，踢出产品：
- panel `/api/database/databases` 注册 SQLite -> 410 `database_sqlite_retired`
- 前端注册对话框/源列表移除 SQLite 选项、tab、提示
- `database.sqlite_allow_dirs` 配置项从 `config.Config` 和 `cmd` 接线移除
- `deploy/config.example.yaml` 已无 `database.sqlite_allow_dirs`
- HTTP list 固定 `sqlite_enabled=false`、`allow_dirs=null`
- 内部 SQLite 代码/测试保留为历史实现，不再有用户入口

## 未完成

- panel database 模块仍直连引擎执行 schema/query/trash/users/DSN；未切 BFF。
- agent v1 无 schema/query 读、trash、源注册、management。
- 跨库/失败回滚：引擎建库后 registry 写失败可能留下空库。
- DSN 指向待删库时 PostgreSQL `DROP DATABASE` 会失败。
- 真实 MariaDB/PostgreSQL DDL/introspection E2E 未跑（此前 users E2E 已有）。
- P6-2 未完成。

## 2026-12-06 database owner 默认 agent

- `migrate.database` 默认 `agent`；`Config.DatabaseSource()`。
- 默认 `/api/database` -> 410 `deprecated_endpoint`，replacement `/api/v1/database`。
- `panel` 模式才保留旧 module，v1 database 503 `module_source_panel`。
- panel `startModules` 在 database owner=agent 时跳过 legacy `Start`。
- Dashboard 数据库卡片从 `/api/database/servers` 切 `listDatabaseServers()` v1。
- 数据库页面只保留 v1 server registry。

验证：`go test ./...`、`go build`、lintarch、web typecheck/lint/build 通过。
新增 `database_source_test.go`：agent 旧 module 410、panel 旧 module 200/v1 503。


## 2026-12-06 database AI 工具

- `database.Deps.DisableTools`，`cmd` 在 `database.source=agent` 时设为 true。
- `database.*` AI 工具不再让 panel 在进程内直连引擎。

## 2026-12-06 真实 MariaDB DDL/introspection E2E

`scripts/accept-p6-db-ddl.sh` 用 `saopanel:formal-latest` + `mariadb:11`：

```text
PASS server adopt
PASS schema create 201 id=p6db:p6_schema
PASS engine CREATE DATABASE
PASS schema introspection table t
PASS schema delete
PASS engine DROP DATABASE
P6 DB DDL PASS (6 checks)
```

覆盖：agent 引擎 CREATE/DROP、真引擎交叉验证、schema introspection 返回表/列。

## 2026-12-06 PostgreSQL DDL/introspection E2E

`scripts/accept-p6-pg-ddl.sh`，最终 `saopanel:formal-latest`（873b8ca884c4）+ `postgres:16-alpine`：

```text
PASS PG server adopt
PASS PG schema create 201 id=p6pg:p6_schema
PASS PG CREATE DATABASE
PASS PG introspection table t
PASS PG schema delete
PASS PG DROP DATABASE
P6 PG DDL PASS (6 checks)
```

修复：PostgreSQL introspection 现在按目标数据库复制 pgx 配置并连接，不再只读 admin DSN 的 public。

# M4-A database read-only inventory: design freeze

> 2026-12-06 更新：SQLite 注册已退役；`database.preview/query/query_enabled` 与面板
> `/api/database/.../query|preview|query-enabled` 已退役。数据库页面只保留 agent
> `/v1/database/databases/{id}/schema` 的只读 introspection。
>

> **历史设计状态（2026-11-29）**：只读纳管仍是外部/无凭据资源的可选模式；当前数据库主路径已改为 server-first，
> 最新实现与验收见 `docs/plan/08-交接说明（新助手接力）.md` 和 `docs/plan/09-方向修正-服务器直接接管.md`。

状态：设计冻结。没有 M4 产品代码；不包含 M4-B container，也不改变 M3
站点、证书、PHP runtime 或备份语义。

## 1. 决策摘要

| 决策 | 结果 |
|---|---|
| 首个垂直切片 | SQLite 只读，真实文件和真实 DB 测试 |
| 后续引擎 | MySQL、Postgres 只读账号 |
| 查询默认状态 | 关闭；每个 DB 显式启用后才允许 preview/query |
| 只读强制 | driver/session 层面只读，不依赖 SQL 关键字解析 |
| DB id | 稳定 slug，注册后不可变；API 只接受 id，不接受任意 DSN |
| secret | 只写入 0600 secret 文件；DB 行、API、日志、审计不出现明文 |
| SQLite 允许目录 | 默认空列表，必须显式配置；panel DB 和 app DB 永远拒绝 |
| 结果上限 | 200 行 / 256 KiB / 5 秒 / 8 KiB SQL / 每 DB 1 个并发查询 |
| 审计 | 注册、注销、schema、preview、query、启用/关闭查询全部审计 |
| 审批 | 只读查询不要求审批；注册/注销/启用查询是 admin-only + 审计 |
| M4-B | 本轮不做 container 检测 |

## 2. 数据模型

独立 migration，不触碰 M3 表。建议表名 `sp_database_sources`：

| 字段 | 说明 |
|---|---|
| `id` | 稳定 slug，`^[a-z0-9][a-z0-9_-]{0,63}$`，唯一、不可变 |
| `engine` | `sqlite` / `mysql` / `postgres` |
| `display_name` | 展示名，来自注册输入，不是 SQL 标识符 |
| `dsn_redacted` | 脱敏 DSN，仅供 UI 展示；不含密码 |
| `secret_ref` | secret 文件名或相对引用；API 不返回其内容 |
| `sqlite_path` | SQLite 的 canonical path；非 secret |
| `query_enabled` | 默认 false |
| `created_at` / `updated_at` | 时间戳 |
| `last_ok_at` / `last_error_code` | 最近一次探测结果，错误只存代码 |

DB id 不参与文件路径拼接；secret 文件使用独立目录，避免 id/path 注入。

## 3. 注册与连接

### 3.1 注册

- 注册是显式操作，不扫描密码文件、shell history、环境变量或数据库 socket。
- 注册接口只接受：engine、display name、SQLite path 或一次性 DSN。
- 一次性 DSN 只在注册请求中出现；服务端立即写入 0600 secret 文件，之后
  API/工具只返回 `dsn_redacted` 和 `has_secret=true`。
- SQLite 没有密码；注册行保存 canonical path。
- 注册和注销是 admin-only，写审计，不需要审批（不写目标数据库）。
- 注销只删除面板的注册行和 secret 文件，不删除、不修改目标数据库。

### 3.2 DSN/secret 存储

- 目录：`<data_dir>/secrets/databases/`，目录 0700，文件 0600，owner 为
  panel 用户。
- secret 文件内容为单行 DSN（MySQL/Postgres）；SQLite 不创建 secret 文件。
- 注册行只保存 `secret_ref`（例如 `<id>.dsn`）和 `dsn_redacted`。
- 日志、API、审计、错误消息不得包含 DSN、密码、secret 文件内容。
- 轮换：覆盖 secret 文件后下一次 probe 使用新值；不把密码写回 DB。

## 4. SQLite 路径规则

- 配置项 `database.sqlite_allow_dirs` 是字符串列表，默认空；空表示 SQLite
  注册关闭。
- 注册时对输入路径做 `filepath.Abs` + `EvalSymlinks`，再检查结果是否位于
  允许目录之一；拒绝 `..`、相对路径逃逸、symlink 逃逸。
- 只接受普通文件；拒绝目录、device、FIFO、socket。
- 拒绝 panel 自己的数据库及其 WAL/SHM：
  - `<data_dir>/saopanel.db`
  - `<data_dir>/saopanel.db-wal`
  - `<data_dir>/saopanel.db-shm`
- 拒绝 agent 数据库和 app 内部数据库（apps root 下的数据库目录默认拒绝）。
- 文件必须可被 panel 用户读取；不要求可写。只读打开失败时返回
  `database_unreadable`，不复制文件、不提升权限。

## 5. 只读强制

### 5.1 SQLite

- 使用 driver 的只读 URI：`file:<canonical>?mode=ro`。
- 每个连接执行 `PRAGMA query_only=ON`。
- 设置 `busy_timeout`；读锁等待有上限。
- 拒绝 `ATTACH`、多语句和写语句作为 defense in depth；即使语句绕过检查，
  只读连接也会拒绝写。
- 不打开 WAL 写入路径；不创建 journal。

### 5.2 MySQL

- 只使用只读账号；连接串不允许 `multiStatements=true`。
- 每个 session 执行 `SET SESSION TRANSACTION READ ONLY`。
- 查询在 `START TRANSACTION READ ONLY` 中执行，结束 rollback。
- 设置 `MAX_EXECUTION_TIME`（毫秒）和连接超时。
- 注册时检查 `SHOW GRANTS`，拒绝包含 `ALL PRIVILEGES`、`INSERT`、`UPDATE`、
  `DELETE`、`CREATE`、`DROP`、`ALTER`、`GRANT OPTION`、`FILE`、`SUPER`
  的账号（目标库范围内）。

### 5.3 Postgres

- 只使用只读角色；连接参数设置 `default_transaction_read_only=on`。
- 每个事务 `BEGIN READ ONLY`，结束 rollback。
- 设置 `statement_timeout` 和 `idle_in_transaction_session_timeout`。
- 注册时检查 `pg_roles`：拒绝 `rolsuper`、`rolcreatedb`、`rolcreaterole`。

### 5.4 查询层

- driver/session 只读是主保证。
- 查询层额外拒绝多语句、非单条语句、`ATTACH`/`COPY`/`LOAD` 等明显危险的
  顶层语句，作为第二道防线。
- 不把“SQL 以 SELECT 开头”当作只读证明。

## 6. MySQL/Postgres 最小权限

### MySQL

```sql
CREATE USER 'saopanel_ro'@'127.0.0.1' IDENTIFIED BY '<secret>';
GRANT SELECT, SHOW VIEW ON `<database>`.* TO 'saopanel_ro'@'127.0.0.1';
```

- 不给全局权限。
- 不授予 `FILE`、`PROCESS`、`RELOAD`、`SUPER`、`GRANT OPTION`。
- `SHOW VIEW` 仅在需要读取视图定义时授予。

### Postgres

```sql
CREATE ROLE saopanel_ro LOGIN PASSWORD '<secret>';
GRANT CONNECT ON DATABASE <database> TO saopanel_ro;
GRANT USAGE ON SCHEMA public TO saopanel_ro;
GRANT SELECT ON ALL TABLES IN SCHEMA public TO saopanel_ro;
ALTER ROLE saopanel_ro SET default_transaction_read_only = on;
ALTER ROLE saopanel_ro SET statement_timeout = '5s';
```

- 不授予 `SUPERUSER`、`CREATEDB`、`CREATEROLE`。
- 新表需要 DB owner 显式配置 default privileges；M4-A 不替用户改权限。

## 7. 查询开关与上限

- `query_enabled` 默认 false。
- `database.schema` 在注册成功后可用；`database.preview` 和
  `database.query` 只有 `query_enabled=true` 才可用。
- 启用/关闭查询是 admin-only，写审计。
- 默认上限：

| 项目 | 上限 |
|---|---|
| 返回行数 | 200 |
| 返回字节 | 256 KiB |
| 查询超时 | 5 s |
| SQL 长度 | 8 KiB |
| 每 DB 并发查询 | 1 |
| preview 行数/字节 | 20 行 / 16 KiB |
| schema 表数 | 500 |
| 每表列数 | 100 |
| 每表索引数 | 100 |

- 截断必须显式返回 `truncated=true`、`returned_rows`、`returned_bytes`。
- 取消使用 request context；超时返回 `database_timeout`。

## 8. 脱敏与错误

- 列名模式：`password`、`passwd`、`secret`、`token`、`api_key`、`apikey`、
  `private_key`、`credential`、`session`、`cookie`、`authorization`。
- 值模式：PEM 私钥块、JWT、常见云 access key、`sk-` 前缀密钥。
- 命中列返回值替换为 `[redacted]`，并在结果元数据列出
  `redacted_columns`。
- 错误只返回稳定代码和通用消息：
  `database_unreachable`、`database_auth_failed`、`database_timeout`、
  `database_read_only`、`database_query_denied`、`database_result_too_large`、
  `database_error`。
- 原始 driver 错误、DSN、主机凭据、secret 路径不进入 API、UI、日志或审计。

## 9. 审计

审计事件：

- `database.register`
- `database.unregister`
- `database.probe`
- `database.schema`
- `database.preview`
- `database.query`
- `database.query_enabled`

字段：actor、tool、DB id、engine、`sql_sha256`、脱敏 SQL 预览（最多 512
字符，字面量替换）、返回行数、字节数、耗时、truncated、错误代码。

- 不保存原始 SQL 中的密码/字面量；不保存结果行。
- 只读查询不要求审批。
- 注册/注销/启用查询是 admin-only + 审计。

## 10. API / tools / UI

### Tools

```text
database.register
database.list
database.unregister
database.schema
database.preview
database.query
database.set_query_enabled
```

### API

```text
GET    /api/database/databases
POST   /api/database/databases
DELETE /api/database/databases/{id}
GET    /api/database/databases/{id}/schema
POST   /api/database/databases/{id}/preview
POST   /api/database/databases/{id}/query
PUT    /api/database/databases/{id}/query-enabled
```

- 查询端点只接受注册 id，不接受 DSN。
- 注册端点一次性接收 DSN，返回脱敏信息。
- 所有端点都做上限、超时、审计。

### UI

- 数据库列表卡片：engine、name、read-only、last probe、query enabled。
- 注册对话框：engine、display name、SQLite 路径或一次性 DSN。
- schema 树：database、table、column、index、row estimate。
- preview 表格：脱敏、截断、redacted 列标记。
- SQL 编辑器：默认禁用；启用后显示只读/无审批/有审计提示。
- 错误卡片：稳定错误代码，不显示 driver 原文。

## 11. 排除项

- panel 自己的 `saopanel.db`、WAL、SHM 永远不可注册。
- agent 数据库、app 内部数据库默认不可注册。
- M3 的 `sp_sites`、`sp_site_versions`、`sp_site_certificates`、
  `sp_site_backups` 不在 M4-A 的读写范围。
- 数据库写操作、DDL、事务提交、建库/删库、用户/权限管理、备份/恢复
  全部不在 M4-A。
- 容器检测/接管是 M4-B，不在本轮。

## 12. 测试矩阵

### SQLite

- 真实文件注册、schema、preview、query。
- `mode=ro` 下写语句失败。
- `query_enabled=false` 时 preview/query 拒绝。
- symlink 逃逸、`..` 逃逸、目录/设备文件拒绝。
- panel DB、WAL/SHM 拒绝。
- 行/字节/时间上限；取消；截断标记。
- 脱敏列和值；错误不带路径/secret。
- 审计记录完整且不含原始 secret。

### MySQL / Postgres

- 只读账号连接、schema、preview、query。
- 写语句、DDL、多语句、`COPY`/`LOAD` 失败。
- session/transaction 只读强制。
- 超时、取消、行/字节截断。
- 脱敏和错误脱敏。
- 注册时拒绝 superuser/写权限账号。

### API / tools / UI

- 未注册 id -> 404 / `database_not_found`。
- 任意 DSN 查询 -> 422 / `database_dsn_not_allowed`。
- 查询关闭 -> 403 / `database_query_disabled`。
- 行/字节/时间上限 -> 明确截断/超时。
- 日志、API、审计、UI 不出现密码、DSN、私钥。

## 13. 交付顺序

1. `feat/m4-database-readonly-sqlite`：SQLite 垂直切片，真实文件和真实
   SQLite DB，完成 API/tools/UI/审计/limits。
2. SQLite 验收通过后再开 MySQL/Postgres 只读。
3. M4-B container 另开设计，不混入 M4-A。

本文件是设计冻结，不包含产品代码。

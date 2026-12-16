# M4 database management and phpMyAdmin design freeze

> 2026-12-06 更新：SQLite 注册已退役；`database.preview/query/query_enabled` 与面板
> `/api/database/.../query|preview|query-enabled` 已退役。数据库页面只保留 agent
> `/v1/database/databases/{id}/schema` 的只读 introspection。
>

> **Superseded（2026-11-28）**：本文的"单库 source / 先注册只读库再开启管理"模型已被
> `docs/plan/09-方向修正-服务器直接接管.md` 取代。当前方向是 `DatabaseServer → Database → DatabaseUser`，
> 商店安装自动初始化/注册，面板自建/接管默认全功能；只读只用于外部/无凭据资源。
> 当前测试阶段不做旧 source 模型兼容。phpMyAdmin 的安全目标仍是 site + HTTPS + auth，而不是裸 8081。
>
> **实现状态（2026-11-29）**：本文只保留历史设计；当前 server-first 数据库已通过真实建删库/账号/授权、
> 站点绑定与删除/恢复绑定、MariaDB/PG managed socket 备份/恢复及删库前安全 dump。最新状态以
> `docs/plan/08-交接说明（新助手接力）.md` 和 `docs/plan/09-方向修正-服务器直接接管.md` 为准。

状态：历史设计冻结，不包含产品代码。基线为 `master=bf8454e`，即 M4-A
SQLite/MySQL/Postgres 只读纳管已完成。本文不改变 M3 站点、证书、PHP
runtime 或备份语义，也不启动 M4-B container。

## 1. 范围

本轮只做数据库级管理：

- 用户列表、grant 列表；
- 改密、授权、撤权；
- dump、导入、导出、备份列表、恢复、保留；
- 创建/删除数据库（审批）；
- 大小、连接数、慢查询摘要；
- job 子进程、磁盘守卫、限速、审计。

不做：

- 表/行编辑器、SQL IDE；
- 任意 SQL 写查询；
- MySQL/Postgres/SQLite 的数据迁移编排；
- M4-B container；
- phpMyAdmin 自动登录或保存数据库密码。

现有只读 `database.query`/`preview` 保持不变。数据库管理是独立能力，
默认关闭；只读 source 永远不能通过既有读接口执行写操作。

### 1.1 引擎范围（已确认）

| 能力 | MySQL / MariaDB | PostgreSQL | SQLite |
|---|---:|---:|---:|
| users / grants / password | 是 | 是 | 否 |
| 创建/删除数据库 | 是 | 是 | 否 |
| backup / restore | 是 | 是 | 是 |
| dump / export | 是 | 是 | 是 |
| import | 是 | 是 | 后置，语义确认后再做 |
| phpMyAdmin 入口 | 是 | 否 | 否 |

MySQL 与 MariaDB 共用现有 MySQL 协议路径；MariaDB 的差异在实现时用能力探测
覆盖，不伪造成同一个版本。PostgreSQL 的本轮能力与 MySQL 相同，但详细编辑
入口不是 phpMyAdmin；Adminer/pgAdmin 只作为后续设计。

## 2. 安全模型

### 2.1 两套凭据

每个 source 最多有两套凭据：

| 凭据 | 文件 | 用途 | API 是否可见 |
|---|---|---|---|
| 只读 DSN | `<data>/secrets/databases/<id>.dsn` | schema/preview/query、统计读取 | 只返回脱敏 DSN |
| 管理 DSN | `<data>/secrets/databases/<id>.admin.dsn` | 用户、grant、改密、dump、导入、DDL | 永不返回 |

两套凭据都要求目录 `0700`、文件 `0600`。管理 DSN 不进入
`sp_database_sources`、日志、审计、job spec、argv 或错误消息。

SQLite 没有用户名/密码。v1 只做 backup/restore/dump/export；import 暂后置，
先确认目标文件不存在、路径 allowlist、字节一致性和失败回滚语义。
用户、grant、改密、创建/删除文件返回 `database_management_unsupported`。
SQLite 不纳入 phpMyAdmin。

### 2.2 开启管理

`sp_database_sources` 增加：

```text
management_enabled  INTEGER NOT NULL DEFAULT 0
admin_secret_ref    TEXT NOT NULL DEFAULT ''
managed_at          INTEGER NOT NULL DEFAULT 0
```

开启接口只接受一次性的 admin DSN：

```text
POST /api/database/databases/{id}/management/enable
{
  "admin_dsn": "...",
  "confirm": "<id>"
}
```

- 仅 `admin` 角色可调用；
- `confirm` 必须逐字等于 source id；
- 连接必须可读，且不能是只读会话/只读角色；
- 探测最小能力并返回能力列表，而不是假设账号拥有全部权限；
- 成功后写 `admin_secret_ref`，并写审计；
- 关闭管理删除 admin secret，写审计；
- 开启/关闭管理都不改变只读 DSN。

管理连接不使用 root/superuser 作为默认。操作员必须显式提供具备所需权限的
账号；缺少权限时返回稳定错误码，不自动提权。

### 2.3 审批

以下操作必须使用现有 approval nonce：

- 改密；
- 授权/撤权；
- 创建数据库；
- 删除数据库；
- 导入/恢复。

审批 nonce 绑定工具名和参数哈希，不能跨 source 或跨参数复用。删除数据库还
要求用户逐字输入数据库名；创建/导入要求确认目标名称。审批、操作者和结果
全部写审计。

只读操作（用户/grant 列表、统计、dump/export 创建）不需要破坏性审批，但仍
要求管理已开启并写审计。

### 2.4 管理员检查

HTTP 和 tool 层都必须检查当前用户 `role=admin`。不能只依赖前端隐藏按钮。
非管理员返回 `database_admin_required`，不暴露 source 是否存在之外的细节。

## 3. 操作矩阵

| 操作 | MySQL | Postgres | SQLite | 审批 | 备注 |
|---|---:|---:|---:|---|---|
| 用户列表 | 是 | 是 | 否 | 否 | 只读 |
| grant 列表 | 是 | 是 | 否 | 否 | 只读 |
| 改密 | 是 | 是 | 否 | 是 | 不回显密码 |
| 授权/撤权 | 是 | 是 | 否 | 是 | 只允许数据库级/对象级 allowlist |
| 创建数据库 | 是 | 是 | 否 | 是 | 名称校验 + 确认 |
| 删除数据库 | 是 | 是 | 否 | 是 | 名称校验 + 手输确认 |
| 大小/连接数 | 是 | 是 | 文件大小 | 否 | 有行数/时间上限 |
| 慢查询摘要 | 是 | 是 | 否 | 否 | 需要性能视图权限时返回 unavailable |
| dump/export | 是 | 是 | 是 | 否 | job 子进程 |
| 导入/恢复 | 是 | 是 | 恢复是，导入后置 | 是 | job 子进程；目标必须手输 |
| 本地备份/保留 | 是 | 是 | 是 | 创建否，恢复是 | 产物独立于站点备份 |

## 4. API 与工具

### 4.1 API

```text
POST /api/database/databases/{id}/management/enable
POST /api/database/databases/{id}/management/disable
GET  /api/database/databases/{id}/management

GET  /api/database/databases/{id}/users
GET  /api/database/databases/{id}/users/{user}/grants
POST /api/database/databases/{id}/users/{user}/password
POST /api/database/databases/{id}/users/{user}/grants
DELETE /api/database/databases/{id}/users/{user}/grants

GET  /api/database/databases/{id}/databases
POST /api/database/databases/{id}/databases
DELETE /api/database/databases/{id}/databases/{database}

GET  /api/database/databases/{id}/stats
GET  /api/database/databases/{id}/backups
POST /api/database/databases/{id}/backups
POST /api/database/databases/{id}/backups/{backup}/restore
POST /api/database/databases/{id}/dump
POST /api/database/databases/{id}/import
```

所有路径只接受注册 source id；不接受任意 DSN、socket 或用户提供的数据库
连接串。管理端点返回稳定错误码，不返回驱动原文。

### 4.2 Tools

```text
database.management_status          read
database.management_enable          write, admin, confirm id
database.management_disable         write, admin
database.users                      read
database.grants                     read
database.password                   write, approval
database.grant                      write, approval
database.revoke                     write, approval
database.create_database            write, approval
database.drop_database              write, approval, confirm name
database.stats                      read
database.dump                       write/read job
database.import                     write, approval
database.backup                     write job
database.restore                    write, approval
```

工具层和 HTTP 层共用同一 service；不能在两个入口复制权限判断。

## 5. 管理与 dump 作业

### 5.1 Job 类型

新增 job kind：

```text
database_dump
database_import
database_backup
database_restore
```

job spec 只保存：

- source id、engine、操作、目标数据库名；
- 备份 id、归档路径、staging 路径；
- 产物格式、期望大小、速率；
- 临时凭据文件路径。

DSN 由 panel 写入 `<data>/tmp/db-jobs/<job-id>.dsn` 或
`<job-id>.admin.dsn`，权限 `0600`；子进程读取后即删除。job spec、日志和
审计不保存 DSN。子进程仍遵守既有 jobs 的 `RunAs`/rlimit/日志隔离。

### 5.2 工具可用性

MySQL/Postgres dump/restore 使用受控的 `mysqldump`/`mysql`/
`pg_dump`/`pg_restore`/`psql` 客户端；bin 路径必须来自固定 allowlist
或专门的 db-tools app，不从 PATH 任意搜索。客户端缺失时返回
`database_dump_tool_missing`，不能静默改写成不完整的手写 dump。

SQLite 使用数据库只读快照/文件复制或 SQLite online backup；不能直接复制
正在写入的 WAL 视图而宣称一致。恢复先 staging、校验、再原子替换，失败保留
当前文件。

### 5.3 磁盘、限速与保留

- 开始前执行 `free >= estimate*1.2` 且 `free >= 5%` 守卫；
- 先写 `.tmp`，完成后 fsync + rename；
- 写入限速 50 MB/s；
- 每个 source 默认保留 7 份数据库备份；
- 失败不删除旧备份、不覆盖现有站点/数据库文件；
- 备份清单独立于 M3 `sp_site_backups`，不复用其语义。

建议 migration：

```text
0021_database_management.sql
0022_database_backups.sql
```

编号在实现分支开工时按最新 master 顺延。

## 6. 统计

### MySQL

- `information_schema.tables` 统计库/表大小；
- `SHOW PROCESSLIST` 或 `performance_schema` 连接摘要；
- `performance_schema.events_statements_summary_by_digest` 慢查询摘要，
  仅返回归一化模板、次数、总/平均耗时，不返回完整 SQL；
- 查询结果有行数/字节/时间上限。

### Postgres

- `pg_database_size`；
- `pg_stat_activity` 连接数/状态摘要；
- `pg_stat_statements` 可用时返回慢查询摘要，不可用时
  `database_slow_query_unavailable`；
- 不把 `pg_stat_activity.query` 原文返回，只返回截断、脱敏后的模板或哈希。

统计只读操作不要求破坏性审批，但要求管理已开启或只读账号具备对应系统视图
权限；没有权限时明确显示 unavailable。

## 7. phpMyAdmin：应用商店 Web App

phpMyAdmin 只适用于 MySQL/MariaDB。它不是 systemd 服务，也不是数据库模块的
嵌入式页面。它作为 saopanel-apps 的 Web App 包安装，数据库模块只保存/返回
跳转 URL；PostgreSQL 和 SQLite 不显示该入口。

### 7.1 App manifest

在现有 tarball manifest 之上增加 `kind` 分支：

```yaml
kind: webapp
web:
  site_id: phpmyadmin
  runtime: php
  domain: ""
  root: /www/phpmyadmin
  tls: required
  auth: basic
  admin_only: true
```

安装时由 appstore 调用 composition-root 提供的 `WebAppInstaller` 接口，
由 site 模块执行站点创建/配置/reload；appstore 不直接导入 site 模块，
也不自己写 nginx 配置。接口至少包含：

```text
EnsureWebApp(ctx, WebAppSpec) (WebAppURL, error)
RemoveWebApp(ctx, siteID) error
```

实际实现可以放在新的 `internal/webapp` service，由 site 模块实现并注入
appstore；模块间仍保持 registry 边界。

### 7.2 安装流程

1. 校验 app tarball、sha256、版本和 PHP-FPM 能力；
2. 生成随机 32 字节以上的 blowfish_secret；
3. 在 `/www/phpmyadmin` 解包 phpMyAdmin；
4. 生成 `config.inc.php`，只包含 host/端口、`auth_type=cookie`、
   blowfish_secret，不包含 DB 用户密码；
5. 通过 site 流程创建 PHP 站点、HTTPS、HTTP -> HTTPS；
6. 默认 `auth_basic` + 随机 basic 凭据，凭据只在安装结果展示一次并落盘
   `0600`；不匿名暴露到公网；
7. `nginx -t` 通过后 reload；失败回滚文件和站点配置；
8. 数据库列表显示“打开 phpMyAdmin”，只跳转 URL，不注入账号/密码。

若 appstore 没有可用的 WebAppInstaller，返回
`webapp_installer_unavailable`，不降级成“复制文件就算安装”。

### 7.3 php-fpm r2

saopanel-apps 的 php-fpm 包增加 phpMyAdmin 运行依赖：

```text
mysqli pdo_mysql mbstring json ctype filter hash iconv openssl
session xml zip gd sodium curl
```

构建脚本必须把扩展实际打进 rootfs，并在 `manifest.json` 的 extensions
中声明。发布新 build tag：

```text
php-fpm-v8.3.36-sao-r2
```

不手写 manifest、不手改 SHA256SUMS；使用 `apps/php-fpm/release.sh` 重新
测量、生成 manifest 和双架构资产。phpMyAdmin 包也不复制数据库密码。

### 7.4 认证和 TLS

- 默认只允许 admin 打开；basic 凭据是站点访问凭据，不是数据库凭据；
- 站点使用现有证书流程，要求 HTTPS；无证书时不允许匿名降级；
- HSTS 默认关闭；
- 不自动登录 phpMyAdmin，不保存 DB 密码；
- 可选 IP allowlist 作为额外限制，不作为唯一认证；
- 不改变 M3 的站点/证书/备份语义。

## 8. UI

- 详情页新增“管理”tab，但只读 source 默认显示“未开启管理”；
- 开启管理使用一次性 admin DSN 对话框，确认文本必须输入 source id；
- 用户/grant、改密、创建/删除库、统计、备份分别有明确状态；
- 删除库按钮必须输入数据库名；审批状态沿用现有 approvals UI；
- 数据库列表卡片只在 MySQL/MariaDB 且 webapp 安装有 URL 时显示
  “打开 phpMyAdmin”；
- 不显示、复制或请求数据库密码；
- 错误只显示稳定错误码和可操作说明。

## 9. 测试矩阵

### 单元/HTTP

- 管理开启：非 admin、错误 confirm、只读账号、错误 DSN 均拒绝；
- 管理关闭后所有写操作 `database_management_disabled`；
- 只读 source 的写操作始终拒绝；
- approval nonce 绑定 tool/args，不能复用；
- secret 文件 0600，API/日志/审计无密码；
- 稳定错误码和脱敏。

### 真实数据库

- MySQL 8.4 / MariaDB 11：用户、grant、改密、授权/撤权、建库/删库、
  dump/import/export、备份/恢复；
- Postgres 16：同一管理矩阵；phpMyAdmin 入口必须不存在；
- SQLite：仅 backup/restore/dump/export；用户/权限/文件建删必须拒绝；
- dump 后 sha256/内容与源一致（允许声明的格式差异）；
- 导入失败保留原库；
- 删除库/恢复库有审批和审计；
- 统计查询超时、连接数、慢查询权限不足时返回 unavailable；
- 磁盘守卫和限速。

### phpMyAdmin

- php-fpm r2 安装后扩展清单包含 mysqli/pdo_mysql 等；
- phpMyAdmin 在 MySQL/MariaDB source 上安装、HTTPS 200、HTTP 301、
  basic 认证，HSTS 默认关闭；
- Postgres/SQLite 不出现 phpMyAdmin 入口；
- 不匿名公网、不自动登录、不在页面或 API 出现 DB 密码；
- blowfish_secret 随机且 0600；
- 卸载/重装不破坏数据库；
- 数据库列表跳转 URL 正确。

## 10. 交付顺序与分支

1. 本文档设计冻结；
2. `feat/m4-database-management-core`：管理 DSN、开启管理、审计、API/UI 门；
3. `feat/m4-database-backup`：dump/export/import/restore/backup jobs；
4. `feat/m4-database-users`：MySQL/Postgres 用户/grant/改密/建库/删库；
5. 并行 `saopanel-apps`：php-fpm r2；
6. 后续 appstore Web App：phpMyAdmin manifest、安装、TLS、basic auth；
7. 最后做真实容器/浏览器验收和正式 release/mirror。

每个切片单独门禁、单独 PR；不在一个 PR 中混入 M4-B、M3 语义或稳定 mirror
发布。前一 slice 合并不阻塞后一 slice 的本地开发，但合并顺序固定。

## 11. 明确不做

- 表/行编辑、SQL IDE、任意 SQL 写查询；
- phpMyAdmin 自动登录、保存 DB 密码、把密码注入前端；
- 匿名公网 phpMyAdmin；
- SQLite users/grants/password/文件建删；
- Postgres phpMyAdmin 入口；
- M4-B container 接管；
- 迁移站点证书/备份逻辑；
- 自动把只读 source 升级成可写；
- 手写 manifest、手改 checksum 或伪造 arm64 条目。

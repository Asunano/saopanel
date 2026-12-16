# 数据库程序自动登记（P9-2 §3.1.1）

本文说明“应用商店安装 MariaDB/PostgreSQL 后自动出现在数据库页并可管理”的实现边界：
安装钩子、凭据生命周期、显式初始化动作、幂等与回滚，以及**明确没有做**的部分。

相关代码：

| 关注点 | 文件 |
|---|---|
| 安装后登记行 / secret / socket 发现 / 回滚 | `internal/agentcore/db_program_register.go` |
| DSN 候选、真实登录验证、DSN 构造 | `internal/agentcore/db_program_admin.go` |
| appstore 执行器钩子（install/upgrade/start 成功后） | `internal/agentcore/job_appstore.go` |
| 显式初始化动作（agent HTTP） | `internal/agentcore/api_database_program_admin.go` |
| 审批 tool 与 confirm | `internal/agentcore/api_approval_tools.go`、`api_approval_program.go` |
| 程序卡片 DTO | `pkg/agentapi/database_programs.go` |
| 面板代理 | `internal/api/nodes_database_programs.go` |
| 卡片 UI | `web/src/views/database/components/ProgramCards.vue`、`ProgramAdminConnectionDialog.vue` |

## 1. 安装钩子

钩子在 **执行器**（agent 进程），不是 scope 子进程：`job_appstore.go` 的
`appstoreExecutor` 在 `runScopedJob` 返回 `res.OK` 之后调用
`appstoreRegisterDatabaseProgram(...)`，只在动作是 `install` / `upgrade` /
`start` 时执行（`start` 用于给“钩子上线前就已安装”的程序补登记）。

- 只处理 manifest 能归类为 `mariadb` / `postgresql` 的应用（`databaseProgramEngine`：
  名称含 mariadb/mysql 或 postgres；phpMyAdmin/pgAdmin 等客户端不算）。
- 钩子的失败**不会**让安装 job 失败，只写一条 job log + agent warn：
  装好且已启动的数据库仍然是可用程序，缺凭据是卡片状态，不是安装失败。
- 数据目录不进注册表行：行的字段是 `id`、`engine`、`name`、`listen`、
  `management_mode=managed`、`version`、`secret_ref`。`data_dir` 由卡片按
  `<root>/data/<id>` 推导并展示（安装目录的唯一事实源是应用树）。这是对
  “行里含 data dir”要求的**有意偏离**：`sp_database_servers` 没有该列，加列需要
  迁移，而文件树已经是答案；卡片字段 `data_dir` 仍然给 UI。

## 2. listen 的发现

按顺序：

1. `<runDir>/<app id>/`：MariaDB 找 `mysqld.sock`（其次任意 `*.sock`），
   PostgreSQL 找 `.s.PGSQL.<port>`；`runDir` 来自 `internal/paths.RunDir()`
   （生产是 `/run/saopanel`，测试注入临时目录）。
2. `<root>/data/<app id>/` 同名规则（部分包把 socket 放在 datadir）。
3. 都没有时退回 manifest 声明的第一个端口 `127.0.0.1:<port>`，再没有就是空。
   安装 job 返回时 systemd 可能刚 fork，钩子最多轮询 10s（`socketWait`，测试设为 0）。

PostgreSQL 的 `listen` 存 socket **文件**路径（`.s.PGSQL.5432`），DSN 用其目录 +
端口构造；MariaDB 存 socket 文件路径。

## 3. 凭据生命周期

**原则：只“获取并验证”，不生成、不重置。** 安装时自动改引擎超级用户密码，在无法
证明包契约的情况下会把正在运行的服务器锁死；plan 09 §2.4 把“生成管理凭据”交给
应用包。因此钩子按顺序尝试，只有**真实登录成功**的 DSN 才会落盘：

1. `<data>/admin.dsn`：包自己写的完整连接串（校验形状 + 登录）。
2. `<data>/root.pass`（MariaDB）/ `<data>/postgres.pass`（PostgreSQL）/ `<data>/admin.pass`：
   包生成的超级用户密码；钩子用发现的 socket/端口构造 DSN 并登录验证。
3. 无密码本地认证候选，按“谁会用到这条 DSN”排序：
   agent 自己的 OS 账号 → `saopanel`（面板/job 服务账号）→ 引擎超级用户
   （MariaDB `unix_socket`，PostgreSQL peer/trust）。
4. 都没有：**不写 secret**，行保持 `secret_ref=""`，卡片
   `admin_connection="required"`，由显式初始化动作补齐。

落盘：`state/secrets/databases/<server id>.dsn`，目录 0700、文件 0600，原子写
（同目录临时文件 + rename；失败删临时文件）。这是既有 `databaseSecrets` 的契约，
**不是** AES-GCM 加密文件：DSN 只在 agent 本地 0600 文件里，兄弟契约（备份/账户/
root 改密）都读同一个文件。要求里“加密 DSN”按此实现为“不落库、不进 API/日志的
本地 secret 文件”；面板侧的 AES-GCM 只用于面板自己创建的**数据库用户密码**展示
（`internal/core/dbpassword`），两者不混用。

不泄漏：

- `secret_ref` 只出现在注册表行；API 只有 `has_secret` / `admin_connection`。
- 日志只写 app id、engine、server id；DSN/密码不进 error 文本（验证失败用固定文案）。
- 程序卡片的列表/详情响应永远不含 DSN。

幂等：

- 行 id = 程序 id（`sp_database_servers` 主键），重复安装/升级不会新增行。
- 已有 row 的定义（engine/name/listen/mode/version/secret_ref）完全一致时不写行，
  `resource_version` 不变（缓存 ETag 不抖动）。
- 已有 secret 文件时**不重写、不轮换**；重装/升级/重启沿用原凭据。
- 行存在且 `management_mode != managed`（adopted/readonly）时完全不动，只让卡片关联
  它——这就是“已有服务器（高级/隐藏）”流程不受影响的原因。显式初始化动作遇到这种
  行返回 409 `database_program_not_managed`。

失败不留孤儿：

- 先写行，再写 secret；secret 写失败 → 删除本次创建的行（`rollbackRow`）。
- secret 写完但回填 `secret_ref` 失败 → 删 secret 文件（以及本次创建的行）。
- 被取消/失败安装不会调用钩子（只在 `res.OK` 后）。

卸载不删行：manifest 可能保留 datadir；行/备份目录属于注册表，由现有
“高级:已有数据库服务器”的删除入口（`database.delete`）负责，避免卸载顺手删掉
catalog/备份元数据。

## 4. 显式“初始化管理连接”

`POST /v1/database/programs/{id}/admin-connection`

```json
{
  "user": "root",
  "password": "…",
  "socket": "/run/saopanel/mariadb/mysqld.sock",
  "confirm": "mariadb"
}
```

或 `{"dsn":"postgres://…","confirm":"mariadb"}`。`socket` 与 `host`/`port` 二选一
（都不给时用 loopback + 引擎默认端口）。规则：

- 程序必须在 app ledger 里且可归类为数据库程序，否则 404
  `database_program_not_found`。
- `confirm` 必须是程序 id（422 `confirm_required`/`confirm_mismatch`）。
- agent 先**真实登录**验证；失败 422 `database_program_credential_refused`，
  不写行、不写 secret。
- 成功后：写 0600 secret → 回填 `secret_ref`、必要时更新 `listen` → 200
  `{id, server_id, admin_connection:"ready", listen}`。
- 审批：destructive `database.program.admin`（面板代理用同一 tool/risk）；同时
  提供 `dsn` 时仍然只做形状校验 + 登录，不做 SQL 执行。
- 幂等：重复调用会用新凭据覆盖 secret 并推进 `resource_version`；这是显式动作，
  和安装钩子“不轮换”不冲突。

面板链路：`/api/v1/database/programs/{id}/admin-connection` →
`internal/api/nodes_database_programs.go`（精确路径表，其他形状 405）→ agent 路径。
UI 在卡片 `admin_connection != ready` 时显示“初始化管理连接”，
`管理库与账号` 在凭据就绪前禁用。

## 5. 测试

Go（`internal/agentcore`）：

- `TestDatabaseProgramHookCreatesManagedRowAndDSN`：行 + 0600 DSN + listen=socket。
- `TestDatabaseProgramHookIsIdempotent`：重装/升级不新增行、不换凭据、
  未变化不 bump `resource_version`。
- `TestDatabaseProgramHookLeavesAdoptedRow`：adopted 行不被改写、不写 secret。
- `TestDatabaseProgramHookWithoutCredentialLinksRow`：无可验证凭据时只登记行。
- `TestDatabaseProgramHookSecretFailureLeavesNoOrphan`：secret 写失败 → 行/secret
  都不留。
- `TestDatabaseProgramHookStoresPackageDSNWithoutLoggingIt`：包 DSN 被采用且密码不
  进日志。
- `TestAppstoreInstallHookRegistersDatabaseProgram`：install 触发、stop 不触发、
  非数据库应用不触发。
- `TestAPIDatabaseProgramAdminConnection*`：初始化成功/被拒/confirm/未知程序/
  adopted 409；`TestAPIDatabaseProgramsCardReportsAdminConnection`：卡片
  `server_id` + `admin_connection`，secret 文件消失后变 `required`。
- `TestDatabaseProgramAdminToolIsDestructive`：审批风险等级。

面板（`internal/api`）：`nodes_database_programs_test.go` 固定路径映射、tool/risk、
405 形状、无 home node 409、4 MiB 上限、GET 仍走读代理；`web_database_contract_test.go`
固定 Web 调用了动作。

## 6. 未完成 / 边界

1. **`data_dir` 不在注册表行**：见 §1；卡片有该字段，行没有。
2. **不生成/重置超级用户密码**：只有“包提供或本地认证可用”时才自动有 DSN。
   要让每个包都能自动就绪，需要包按 §3 的契约落一个 `admin.dsn` 或
   `root.pass`/`postgres.pass`，或在镜像里给 agent 的 OS 账号建同名的
   库账号（`unix_socket`/peer）。
3. **DSN 不是 AES-GCM 文件**：沿用既有 0600 secret 契约；若要加密，需要一次
   跨备份/账户/改密读路径的迁移。
4. **程序来自 app ledger**：本钩子只写 registry，不写
   `sp_appstore_installed`。若安装流程没有把程序写入 ledger，数据库页仍不会出现
   卡片——那是 app 安装结算（panel/BFF 侧）的职责，不在本任务范围。

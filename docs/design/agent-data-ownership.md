# Agent 数据归属与迁移分类（P0）

> **P7 完成后的状态（2026-12-06）**：本文是 P0–P5 的迁移设计记录。P7-2/P7-3/P7-4/P7-5
> 已删除 panel 侧的 site/appstore/cron/file/database/redis/system/logs 模块、`migrate.*`
> 与 `source` 开关、`/api/jobs` 队列和旧域表。下文 §4 的“回滚开关”、`migrate:` 示例与
> panel 旧表描述只作历史参考：当前面板没有这些开关，也没有旧路径可切回，旧路由一律 404。
> 现行事实源是 `docs/plan/19-P7-legacy壳移除.md` 与当前代码；§2 的目标 schema 与数据归属
> 仍然有效。
>
> 状态：草案，2026-12-04，基线 `master` HEAD `9d4a759`。
> 上位文档：`docs/plan/12-面板与Agent职责重构计划.md`（§6 数据与迁移）、
> `docs/plan/11-开发入口与代码地图.md`（§7 多节点现状）、`docs/design/path-model.md`。
> 范围：**只做分类、顺序与回滚设计，不改 schema、不写迁移**。
> 用途：P1–P5 每搬一个模块，照本文的表逐行执行并勾掉。
>
> **2026-12-04 开发阶段决策：不做旧数据迁移**（详见 §0）。本文的表 owner 分类与
> 目标 schema 仍然有效；§4 的“导出 → 导入 → 行数/sha256 校验”只作历史参考，
> 本期用“建新表 + fixture/开发数据重置”替代。

---

## 0. 开发阶段决策（2026-12-04）：不做旧数据迁移

**结论：开发阶段不导入旧数据，不保留 in-place 迁移兼容；开发库/开发卷可重置。**
与 `docs/plan/12-面板与Agent职责重构计划.md` §0.2 同源。本文其余章节照常作为
目标 schema 与切换顺序的依据，只是不再执行“旧行搬迁”。

- **不导入现有 panel DB 行**：`sp_sites`、`sp_site_versions`、`sp_site_certificates`、
  `sp_site_backups`、`sp_site_trash`、`sp_appstore_installed`、`sp_cron_tasks`、
  `sp_database_servers`/`sp_databases`/`sp_site_databases`/`sp_database_server_backups`、
  `approvals`、`audit_logs` 等旧行都不搬。
- **不做 in-place 兼容**：不给旧表补列做过渡、不双写、不写 `node_id` 回填脚本
  （§3.3 的回填顺序仅作历史参考）；开发库/开发卷可直接删掉重建
  （`state/` 下的库文件、站点配置、证书、备份目录都可重置）。
- **表 owner 分类仍是目标 schema 的依据**：§2 的 panel 16 / node 16 / both 2 /
  legacy 2、§2.6 的 40 个迁移去向、§2.8 的 `resource_version`、§2.9 的 10 张新表
  全部保留，评审口径不变。
- **P1 可以新建 `panel.db`/`node.db`**：agent 侧首次 `store.Open` 即为空库并按目标
  schema 建表（§5.1.1 的 inline 做法）；panel 侧重建成空库。现有的 panel 库文件名是
  `state/saopanel.db`（§1.1），`12` §6.1 的计划名是 `panel.db`，落实现以实际路径为准。
  旧表可删/重建，不走 `ALTER` 兼容路径。
- **P2–P4 的“导出 → 导入 → 行数/sha 校验”改为“建新表 + 用 fixture/开发数据重置”**
  （§4.0 的 D1–D4）；保留的只有**新数据的备份/恢复**（§5.2–§5.4）。
- **生产迁移不在本次范围**：若将来要在已有生产数据上升级，另立项目，届时再启用
  §4.0 的历史六步与 §4.8 的行数/哈希校验。
- **`source=panel|agent` 降级为开发期 feature flag**：只用于切回旧调用路径做 A/B
  对比，不是长期兼容层，也不承诺旧表还有数据；P5 删 panel 领域表时一并删掉。

---

## 1. 目标

### 1.1 两个库的边界

| 库 | 文件 | 内容 |
|---|---|---|
| panel DB | `state/saopanel.db` | `users`、`sessions`、`auth_totp`、`auth_recovery_codes`、`sp_api_keys`、`nodes`（新）、`node_enrollments`（新）、`node_credentials`（新）、`panel_client_keys`（新）、`panel_settings`（新）、AI provider/channel/model/conversation、panel 审计链 + 节点审计索引 + 告警事件投影、panel 自备份 |
| agent DB | `state/node.db` | 站点/版本/证书/备份/回收站、`sp_site_databases`、应用、计划任务、数据库 server/database/user/backup、`jobs`/`job_logs`/`job_attempts`、`idempotency_keys`、`approval_consumed`、agent 审计链、metrics/alert 样本与事件 |

同机部署时两个库都在 `state/`，文件名不同；**一张表只属于一个库**，不做“两边都有、各自写”。

### 1.2 不变量

1. **agent 是节点领域唯一事实源**；多 panel 不复制资源表，只缓存 observed state。
2. panel 不再持有节点 DSN、证书私钥、应用密钥；这些随领域表进 agent。
3. 旧版 B panel 在切换前 A 只读/租约；切到客户端模式后 B 不再拥有资源表（`12` §3.1）；
   开发阶段直接重装为客户端，不走数据迁移（§0）。
4. 跨库只靠 **ID 字符串 + 快照 + 冗余字段**，不建跨库外键（SQLite 外键不跨文件）。
5. 每个模块的切换都有 `source=panel|agent` 开关：**开发期只是 feature flag**（§0），
   不承诺旧表还有数据；切换前仍自动备份新库，备份失败不切。
6. **历史/生产迁移约束**：迁移期 panel 侧旧表一律 **只读**，绝不双写。开发阶段无
   旧数据可迁，旧表直接删/重建（§0），不需要“只读过渡”。
7. **并发版本与业务版本分开**：并发用新增的 `resource_version`，现有
   `sp_sites.version`/`sp_appstore_installed.version`/`sp_database_servers.version`
   三列不改名、不重排；API 的 `version` 只映射 `resource_version`（§2.8）。

### 1.3 当前事实（决定了工作量分布）

| 事实 | 证据 | 影响 |
|---|---|---|
| agent 目前**没有任何数据库** | `internal/agentcore` 无 `store.Open`/`sql.Open`；`cmd/agent/main.go` 只用 `paths` | agent DB 是绿地，P1 直接建 `state/node.db`，无需“拆库” |
| 节点表在内存里 | `internal/core/nodehub/roster.go:13`（`h.nodes` map，无 INSERT） | `nodes` 表是全新表，无历史数据 |
| `jobs` 已由 panel 写、agent 执行 | `internal/jobs/store.go`、`executor.go:57`（所有 kind 都 `privileged`） | jobs 迁走是“队列搬家”，不是“补状态” |
| file/logs/redis/docker/system/terminal **零张表** | `internal/modules/{file,logs,redis,docker,system,terminal}` 无 `sp_*` SQL | 前两个阶段的“迁移”是路由切换，无数据搬迁 |
| `security` 只读站点证书表 | `internal/modules/security` → `sp_site_certificates` | 跟随 site 阶段，不单独排期 |
| 版本表有两套 | `migrations/0001_init.sql:8`（`schema_meta`，Go 代码从不读）；`internal/core/store/migrate.go:17`（`schema_migrations`，代码创建） | 每个库必须先定一套，见 §5.1 |

---

## 2. 完整表清单与 owner

### 2.1 统计口径

统计分两层，**不要混用**：

**第一层：现有 `migrations/*.sql` 里的表**

- 扫描全部 40 个文件，共 **38 条 `CREATE TABLE`**。
- 其中 **36 张常驻表**（38 − 2 张迁移内临时表 `auth_totp_v2`/`auth_recovery_codes_v2`，见 `0038_per_user_totp.sql:13,36`；它们被 `DROP`/`RENAME` 掉，不落地）。
- 另有 **1 张代码建表** `schema_migrations`（`internal/core/store/migrate.go:17`），不在 SQL 里。
- owner 分布：**panel 16 / node 16 / both 2 / legacy 2**（合计 36）。

**第二层：按本文新增的表（本文件只登记，不建）**

| owner | 数量 | 表 |
|---|---|---|
| panel | 7 | `nodes`、`node_enrollments`、`node_credentials`、`panel_client_keys`、`panel_settings`、`panel_audit_index`、`panel_alert_events` |
| node | 3 | `idempotency_keys`、`approval_consumed`、`node_alert_rules` |
| 合计 | **10** | 见 §2.9 的集中清单 |

**两层合计：46 张表**，owner 分布 **panel 23 / node 19 / both 2 / legacy 2**。

- 全部 40 个迁移文件的逐条去向见 §2.6。
- 新增表的列、唯一键、落地阶段见 §2.9。

owner 取值：`panel` = 只存 panel 库；`node` = 只存 agent 库；`both` = 两库各一份同名表、**行不共享**；`legacy` = 保留但不再写，随模块下线删除。

### 2.2 panel 表（16）

| 表名 | 当前用途 / 关键列 | owner | 迁移动作 | 备注 |
|---|---|---|---|---|
| `users` | 账号；`id`、`username`、`password_hash`、`role`、`scopes_json`、`disabled`（0002，0037 扩列） | panel | 原库保留，不迁 | 唯一约束在 `username`；`scopes_json` 是 JSON 数组 |
| `sessions` | 会话；`token_hash` PK、`user_id` FK→users、`public_id`、`restricted`（0002，0030，0031） | panel | 原库保留 | `public_id` 有唯一索引 `idx_sessions_public_id` |
| `auth_totp` | 每用户 TOTP；`user_id` PK FK→users、`secret_cipher`、`last_used_step`（0030 → 0038 重建） | panel | 原库保留 | 0038 已重建为 per-user，**不要**把旧 `id=1` 版本带进 agent |
| `auth_recovery_codes` | 恢复码；`(user_id, code_hash)` PK、`used_at`（0030 → 0038 重建） | panel | 原库保留 | 同上 |
| `sp_api_keys` | 脚本 API Key；`id`、`prefix`、`hash`、`role`、`scopes_json`、`revoked_at`（0037） | panel | 原库保留 | **缺口**：无 `user_id`/`created_by`，无法归属到账号，见 §6 |
| `approvals` | 人工审批决策；`id`、`nonce` UNIQUE、`tool`、`args_hash`、`risk`、`actor`、`status`、`expires_at`、`decided_by`、`used_at`（0004） | panel | 原库保留；新增 `node_id`、`client_id`、`jti` | 决策记录归 panel；agent 只消费，见 §2.7.3 |
| `ai_channels` | AI 渠道（endpoint + key）；`id`、`kind`、`base_url`、`key_cipher`、`key_last4`（0040） | panel | 原库保留 | key 加密在 `state/ai/master.key` |
| `ai_models` | 渠道下的模型与旋钮；`channel_id`、`model`、`thinking`、`context_tokens`（0040） | panel | 原库保留 | **无 FK** 到 `ai_channels`，只有唯一索引 `(channel_id, model)` |
| `ai_conversations` | 聊天记录；`id`、`items_json`、`model`、`provider`、`updated_at`（0022） | panel | 原库保留 | |
| `sp_ai_docs` | 项目记忆；`node_id`、`site_id`、`steps_json`、`conv_id`（0035） | panel | 原库保留；`site_id` 改为弱引用 | `node_id`/`site_id` 是上下文，不是授权 |
| `sp_ai_skills` | 场景开关；`id`、`enabled`（0035） | panel | 原库保留 | 5 行种子数据 |
| `sp_ai_turns` | 每轮观测；`conv_id`、`provider_id`、`total_tokens`、`cost_micros`（0035） | panel | 原库保留 | |
| `sp_ai_tool_calls` | 工具调用观测；`turn_id`、`tool`、`risk`、`ok`、`duration_ms`（0035） | panel | 原库保留 | |
| `sp_ai_automation` | 每日巡检配置（单行 `id=1`）；`hour`、`channel_ids`（0035） | panel | 原库保留 | |
| `sp_alert_rules` | 告警规则；`id`、`node_id DEFAULT ''`、`metric`、`operator`、`threshold`、`enabled`（0034） | panel | 原库保留，作为**策略事实源**；agent 只存下发副本 | 理由见 §2.7.2 |
| `sp_notification_channels` | 通知渠道；`id`、`kind`、`url`、`enabled`（0034） | panel | 原库保留 | 含出站凭据，agent 不应持有 |

### 2.3 node 表（16）

> “迁移动作”一列里的“导行/导入旧行”按 §0 **不执行**；该列保留作 schema 溯源与
> 目标唯一键的依据，建表仍照此列执行。

| 表名 | 当前用途 / 关键列 | owner | 迁移动作 | 备注 |
|---|---|---|---|---|
| `sp_sites` | 站点索引；`id` PK、`name`、`domains`(JSON)、`root`、`runtime`、`listen_port`、`version`(配置版本)、`template`、`template_version`、`tls`、`force_https`、`hsts`、`php_version`、`upstream`、`category`（0014/0015/0016/0017/0019/0039）；**新增 `resource_version`** | node | 复制 DDL → `migrations/node/`；加 `node_id` + `resource_version`；导入旧行；panel 侧转只读 → 删表 | 唯一索引 `sp_sites_created(created_at)` 必须处理，见 §3.3；旧 `version` 不改名，见 §2.8 |
| `sp_site_versions` | 配置版本；`(site_id, version)` PK、`status`、`conf`、`sha256`、`base_version`、`approval_id`、`committed_at`（0015） | node | 复制 DDL + 加 `node_id` + 导行 | `WITHOUT ROWID`；部分唯一索引 `sp_site_versions_current(site_id) WHERE status='current'` 必须保留 |
| `sp_site_trash` | 回收站；`id` PK、`site_id`、`site_json`、`conf`、`sha256`、`expires_at`、`bindings_json`（0015，0029） | node | 复制 DDL + 加 `node_id` + 导行 | `WITHOUT ROWID`；`site_json` 是删除时刻的整行快照 |
| `sp_site_certificates` | 证书元数据；`site_id` PK、`primary_domain`、`domains`、`status`、`not_after`、`fingerprint_sha256`（0016）；**新增 `resource_version`** | node | 复制 DDL + 加 `node_id` + `resource_version` + 导行 | `WITHOUT ROWID`；私钥不在表里，在 `state/certs/`；可变状态所以要版本（§2.8） |
| `sp_site_backups` | 备份目录；`id` PK、`site_id`、`node`、`state`、`path`、`sha256`、`config_sha256`、`files_sha256`、`files_count`、`job_id`、`approval_id`、`remote_key`（0018，0036） | node | 复制 DDL；`node` → `node_id`；导行 | `WITHOUT ROWID`；`path` 是 agent 本地路径，panel 不可读 |
| `sp_appstore_installed` | 应用安装态；`id` PK（= manifest id）、`version`(应用版本)、`build`、`version_dir`、`state`、`unit`、`caps_json`（0006）；**新增 `resource_version`** | node | 复制 DDL + 加 `node_id` + `resource_version` + 导行 | 状态机 `installing/running/stopped/removing`；旧 `version` 是应用版本，不改名 |
| `sp_cron_tasks` | 计划任务；`id` PK、`expr`、`command`、`backend`、`enabled`、`overlap`、`next_run_at`、`last_job_id`、`catch_up`、`last_boot_id`、`run_as`、`type`、`params`（0008/0010/0011/0012/0032）；**新增 `resource_version`** | node | 复制 DDL + 加 `node_id` + `resource_version` + 导行 | `last_job_id` 逻辑引用 `jobs.id`（同库，仍不建 FK）；`last_run_at`/`last_status` 是后台写，不递增版本 |
| `sp_database_servers` | 数据库服务器；`id` PK、`node_id DEFAULT 'local'`、`engine`、`version`(引擎版本)、`management_mode`、`app_id`、`admin_secret_ref`、`monitor_secret_ref`、`state`、`auth_mode`（0025，0026）；**新增 `resource_version`** | node | 复制 DDL；**去掉 `node_id` 默认值 `'local'`**；加 `resource_version`；导行 | `admin_secret_ref` 指向 agent 本地 `state/secrets/`；旧 `version` 是引擎版本，不改名 |
| `sp_databases` | 库；`id` PK、`server_id` FK→`sp_database_servers`、`name`、`charset`、`size_bytes`（0025）；**新增 `resource_version`** | node | 复制 DDL + 加 `node_id` + `resource_version` + 导行 | 唯一 `(server_id, name)`；FK 在同库，保留；`size_bytes` 后台刷新不算写 |
| `sp_site_databases` | 站点↔库关联；`(site_id, database_id)` PK、`purpose`（0027） | node | 复制 DDL + 加 `node_id` + 导行 | 两个 FK 都指向 node 表，保留 |
| `sp_database_server_backups` | 逻辑备份目录；`(server_id, database_name, backup_name)` PK、`job_id`、`state`、`sha256`、`remote_key`（0028，0036） | node | 复制 DDL + 加 `node_id` + 导行 | FK→`sp_database_servers` 保留 |
| `jobs` | 任务队列 + 历史；`id` PK、`kind`、`target`、`dest`、`node`、`status`、`priority`、`probe_sec`、`command`、`run_as`、`spec_json`、`log_bytes`、`first_seq`（0003/0007/0009/0013/0018）；**新增 `resource_version`** | node | 复制 DDL；`node` 语义改为“本 agent id”；加 `resource_version`；只导入**未终结**与最近 N 天 | 见 §4.6；`spec_json` 可含整份站点快照；`version` 随状态迁移递增（`agent-api.md` §7.5） |
| `job_logs` | 任务日志行；`(job_id, seq)` PK、`ts`、`level`、`stream`、`line`（0007） | node | 复制 DDL + 导行（按 jobs 过滤） | `WITHOUT ROWID`；行数大，单独估体积 |
| `job_attempts` | 每次尝试；`(job_id, attempt)` PK、`status`、`exit_code`（0003） | node | 复制 DDL + 导行 | |
| `sp_metrics_samples` | 主机指标；`(node_id, ts)` PK、`cpu`、`mem_*`、`disk_*`、`load*`、`net_rx/tx`（0034） | node | 复制 DDL + **不导旧行**（7 天滚动，历史无价值） | `WITHOUT ROWID`；见 §2.7.2 |
| `sp_alert_events` | 告警事件；`id` PK、`rule_id`、`rule_name`、`node_id`、`metric`、`status`、`started_at`、`acknowledged_at`（0034） | node | 复制 DDL + 加 `node_id`（已有）+ 导最近 30 天 | 事件在 node 产生；panel 侧另建投影，见 §2.7.2 |

### 2.4 both（2）

| 表名 | 当前用途 / 关键列 | owner | 迁移动作 | 备注 |
|---|---|---|---|---|
| `schema_meta` | `key` PK、`value`、`updated_at`（0001） | both | 两库各建一份；**先定它和 `schema_migrations` 谁是权威** | 目前只有 0001 写过一次，Go 代码**从不读**它 |
| `audit_logs` | 哈希链；`id` 自增、`ts`、`actor`、`event`、`target`、`detail_json`、`prev_hash`、`hash`（0033） | both | 两库各一条独立链；**不共享行**；panel 另建 `panel_audit_index` | 见 §2.7.4；`id` 是 `AUTOINCREMENT`，两库各自递增 |

### 2.5 legacy（2）

| 表名 | 当前用途 / 关键列 | owner | 迁移动作 | 备注 |
|---|---|---|---|---|
| `ai_providers` | 旧 BYOK 行；`id`、`kind`、`base_url`、`model`、`key_cipher`、`thinking`（0005，0023） | legacy | **不迁**；0040 之后无写入方；随 P5 删表 | 0040 注释明确 “left in place and unread”；降级兼容用 |
| `sp_database_sources` | 旧只读纳管；`id`、`engine`、`dsn_redacted`、`secret_ref`、`sqlite_path`、`management_enabled`、`admin_secret_ref`、`deleted_at`（0020，0021，0024） | legacy | 先映射到 `sp_database_servers`（`management_mode=readonly`），再删表 | 见 §2.7.1 |

### 2.6 40 个迁移文件的去向

| 文件 | 建/改的表 | 目标迁移目录 | 说明 |
|---|---|---|---|
| `0001_init.sql` | `schema_meta` | panel + node | 两边都要；建议直接由代码建，不进 SQL |
| `0002_auth.sql` | `users`、`sessions` | panel | |
| `0003_jobs.sql` | `jobs`、`job_attempts` | node | |
| `0004_approvals.sql` | `approvals` | panel | 列补齐（`node_id`/`client_id`/`jti`）走新文件，**不改 0004**（§5.1.1） |
| `0005_ai_providers.sql` | `ai_providers` | panel（legacy） | 原样保留，不迁 agent |
| `0006_appstore.sql` | `sp_appstore_installed` | node | |
| `0007_job_logs.sql` | `job_logs` + `jobs` 扩列 | node | |
| `0008_cron.sql` | `sp_cron_tasks` | node | |
| `0009_job_command.sql` | `jobs` 扩列 | node | |
| `0010_cron_catch_up.sql` | `sp_cron_tasks` 扩列 | node | |
| `0011_cron_boot.sql` | `sp_cron_tasks` 扩列 | node | |
| `0012_cron_run_as.sql` | `sp_cron_tasks` 扩列 | node | |
| `0013_job_run_as.sql` | `jobs` 扩列 | node | |
| `0014_sites.sql` | `sp_sites` | node | 唯一索引要在 node 版重写 |
| `0015_site_versions.sql` | `sp_site_versions`、`sp_site_trash`、`sp_sites` 扩列 | node | |
| `0016_site_certificates.sql` | `sp_site_certificates`、`sp_sites` 扩列 | node | |
| `0017_site_php_runtime.sql` | `sp_sites` 扩列 | node | |
| `0018_backup_catalog.sql` | `sp_site_backups`、`jobs` 扩列 | node | |
| `0019_site_upstream.sql` | `sp_sites` 扩列 | node | |
| `0020_database_sources.sql` | `sp_database_sources` | panel（legacy） | 不迁 agent |
| `0021_database_management.sql` | `sp_database_sources` 扩列 | panel（legacy） | |
| `0022_ai_conversations.sql` | `ai_conversations` | panel | |
| `0023_ai_model_settings.sql` | `ai_providers` 扩列 | panel（legacy） | |
| `0024_database_trash.sql` | `sp_database_sources` 扩列 | panel（legacy） | |
| `0025_database_servers.sql` | `sp_database_servers`、`sp_databases` | node | |
| `0026_database_server_auth_mode.sql` | `sp_database_servers` 扩列 | node | |
| `0027_site_databases.sql` | `sp_site_databases` | node | 两个 FK 都在 node 内，保留 |
| `0028_database_server_backups.sql` | `sp_database_server_backups` | node | |
| `0029_site_trash_bindings.sql` | `sp_site_trash` 扩列 | node | |
| `0030_auth_totp.sql` | `auth_totp`、`auth_recovery_codes`、`sessions` 扩列 | panel | **不得**进 node 迁移目录 |
| `0031_auth_session_public_id.sql` | `sessions` 扩列 | panel | |
| `0032_cron_task_types.sql` | `sp_cron_tasks` 扩列 | node | |
| `0033_audit_logs.sql` | `audit_logs` | panel + node（**同源 DDL**；node 版追加 `node_id`、`client_id` 两列） | 链不共享；列集合不由两份文件各自演化，见 §2.7.4 |
| `0034_metrics_alerts.sql` | `sp_metrics_samples`、`sp_alert_rules`、`sp_alert_events`、`sp_notification_channels` | 拆分：samples/events→node，rules/channels→panel | 一个文件拆成两个库 |
| `0035_ai_a4a5.sql` | `sp_ai_docs`、`sp_ai_skills`、`sp_ai_turns`、`sp_ai_tool_calls`、`sp_ai_automation` | panel | |
| `0036_backup_remote.sql` | `sp_site_backups`、`sp_database_server_backups` 扩列 | node | |
| `0037_rbac_api_keys.sql` | `users` 扩列、`sp_api_keys` | panel | |
| `0038_per_user_totp.sql` | `auth_totp`/`auth_recovery_codes` 重建（临时表 `_v2`） | panel | 含 `DROP`/`RENAME`，绝不能进 node |
| `0039_site_category.sql` | `sp_sites` 扩列 | node | |
| `0040_ai_channels.sql` | `ai_channels`、`ai_models` | panel | 依赖 `ai_providers` 做数据搬运 |

**结论：40 个文件里 23 个能原样进 `migrations/node/`（0003/0006–0019/0025–0029/0032/0036/0039），2 个两边各一份（0001/0033），1 个必须拆（0034），14 个只进 panel（0002/0004/0005/0020–0024/0030/0031/0035/0037/0038/0040）。**

### 2.7 需要单独裁决的表

#### 2.7.1 `sp_database_sources` vs `sp_database_servers`

两套并存，`0025` 注释写明“old read-only registry stays in place for the legacy endpoints, but new writes and the database page use these tables”。

| 表 | 状态 | 裁决 |
|---|---|---|
| `sp_database_servers` + `sp_databases` | server-first，新页面唯一写入口 | **迁 node，长期保留** |
| `sp_database_sources` | 旧只读纳管，`dsn_redacted` + `secret_ref` | **不迁 node；开发期随旧表废弃**（下面的映射仅历史参考，不执行） |

映射规则（一次性，导入脚本负责，不是运行时双写；**开发阶段不执行**，§0）：

| `sp_database_sources` | → `sp_database_servers` |
|---|---|
| `engine` | `engine` |
| `management_enabled=1` | `management_mode='managed'` |
| `management_enabled=0` | `management_mode='readonly'` |
| `admin_secret_ref` | `admin_secret_ref`（文件随迁，0600） |
| `secret_ref`（只读 DSN） | `admin_secret_ref`，且 `auth_mode='secret'` |
| `sqlite_path` | 不映射（sqlite 只读查询不进 server 模型）→ 留在 panel 导出 JSON |
| `deleted_at>0` | 不导入（回收站行丢弃，导出留档） |

验收（仅历史参考）：映射后 `SELECT count(*) FROM sp_database_servers` ≥ 原 `management_enabled=1` 行数；每条 `admin_secret_ref` 指向的 agent 文件存在且 0600。开发期改验：fixture 建的 server 其 `admin_secret_ref` 文件存在且 0600。

#### 2.7.2 metrics / alert 四张表

| 表 | 归属 | 理由 |
|---|---|---|
| `sp_metrics_samples` | **node** | 60s 一点、7 天滚动的节点本地事实；agent 侧采样不需要网络；panel 聚合多节点时逐 agent 查或做短时缓存，不落长期副本 |
| `sp_alert_events` | **node 产生 + panel 投影** | 事件是“某节点某时刻越线”，事实在 node；panel 为了跨节点列表/审计需要投影表 `panel_alert_events`（`12` §2 “跨节点审计/批量”归 panel） |
| `sp_alert_rules` | **panel（策略）** | 规则是运维策略，`node_id DEFAULT ''` 表示“全部节点”，天然跨节点；放 node 会让“一条全局规则”退化成 N 份要手工同步的副本 |
| `sp_notification_channels` | **panel** | `url` 含 webhook 凭据；agent 是 root 等价面，不应持有出站凭据 |

由此产生一个**已知缺口**（§6 未决 3）：规则在 panel、评估在 node，则 panel 离线时告警不触发。P0 只登记，两种解法（agent 持有只读规则副本 / 评估上移 panel）留待架构确认。本文件按“panel 事实源 + agent 只读副本 `node_alert_rules`”写迁移步骤。

#### 2.7.3 `approvals` 与 agent 侧防重放

`approvals` 归 panel，**agent 不复用这张表**：

| 侧 | 表 | 作用 |
|---|---|---|
| panel | `approvals`（现有） | 决策记录：谁、何时、对哪个 `tool`+`args_hash`、批准/拒绝；`nonce` 一次性 |
| node | `approval_consumed`（**P1 建 DDL、P2 起消费**，本文件只登记） | 本地防重放；列与 `agent-api.md` §4.6.1 逐字一致 |

**表名与列以 `docs/design/agent-api.md` §4.6.1 为准**（该节标题就是 `#### 4.6.1 approval_consumed`）：

| 列 | 类型 | 说明 |
|---|---|---|
| `jti` | TEXT NOT NULL | approval token 的 `jti`；**与 `client_id` 组成主键**（见下） |
| `approval_id` | TEXT NOT NULL | panel `approvals.id`；只做字符串关联，不建跨库外键 |
| `client_id` | TEXT NOT NULL | 消费该 token 的客户端 |
| `node_id` | TEXT NOT NULL | 本节点 id，防跨节点复用 |
| `tool` | TEXT NOT NULL | 领域操作 id（与路由的 `x-saopanel.approval_tool` 对应） |
| `args_hash` | TEXT NOT NULL | `sha256:<hex>`，绑定本次请求原始字节 |
| `consumed_at` | INTEGER NOT NULL | unix 毫秒 |
| `exp` | INTEGER NOT NULL | approval 过期时间；用于清理 |

- 主键：**`PRIMARY KEY (client_id, jti)`**，不用单列 `jti`。理由：`jti` 由各 panel
  自己生成，多 panel 场景下 128 位随机值仍可能撞（尤其是有 panel 用确定性 id）；
  单列主键撞上时会把**另一个客户端**的合法 approval 判成 `approval_replayed`，
  是拒绝服务而不是安全。
- **已对齐**：`agent-api.md` §4.6.1 现在也是 `PRIMARY KEY (client_id, jti)`，并明确
  “同一 client 的 `jti` 冲突 → `approval_replayed`；不同 client 的相同 `jti` 不冲突
  （多 panel 合法）”。两份文档已统一为同一口径，实现按此执行即可。
- 索引：`CREATE INDEX approval_consumed_exp ON approval_consumed(exp)`（`agent-api.md` §4.6.1）。

规则：

1. agent 验签通过后，在第 10 步原子插入 `approval_consumed`；主键冲突即
   `409 approval_replayed`（`agent-api.md` §4.6 第 10 步）。
2. 插入与幂等占位/业务写**同一个事务**；失败回滚，不能留下“已消费但未执行”的行
   ——否则用户重试会被判重放。
3. 清理：删除 `exp < now - skew` 的行；清理不能早于 `exp + skew`，否则同一 jti
   过期后可以重放。
4. `jti` 与 `approval_id` 都由 panel 签发 approval token 时写进 claim：
   `approval_id` 在 `agent-api.md` §4.2 是**必需** claim（“panel 侧 `approvals.id`；
   写审计与 `approval_consumed` 关联”）。**当前 `approvals` 没有 `jti` 列**，
   所以 panel 侧要加列（§3.3）；`approval_id` 已有，直接透传。
5. **不要**把 `approval_consumed` 当成决策表：它不记 `status`/`decided_by`，也不参与
   UI；决策与审计仍在 panel 的 `approvals`。

**`nonce` 与 `jti` 不是一回事**（这是最容易写错的一处）：

| 字段 | 所在 | 是什么 | 谁写、何时写 |
|---|---|---|---|
| `approvals.nonce` | panel DB（现有列） | 旧 `invoke` 路径的一次性 nonce：人工批准后调用方带着它重放同一个调用 | `internal/core/approval` 创建审批时生成；批准/使用后失效（现有行为不变） |
| `approvals.jti`（**新增列**） | panel DB | 签发给 agent 的 **approval token 的一次性 id**，进 token claim（`agent-api.md` §4.2 必需） | panel 签发 token 时生成；一个审批可以对应一次签发，`jti` 不复用 |
| `approvals.used_at` | panel DB（现有列） | 该审批**是否已被用掉**的时间戳 | 由 **approve / consume 两条路径**写：本地 `invoke` 用掉时写；agent 回报消费成功时补写。两条路径都必须 `UPDATE … WHERE used_at IS NULL` 保证幂等，且以**先到者**为准 |
| `approval_consumed.jti` | agent DB | 上述 `jti` 的本地消费记录 | agent 消费第 10 步原子插入 |

关系：**一个 `approvals` 行 = 一个 `nonce`（本地） + 至多一个 `jti`（远程）**。
`nonce` 管 panel 内部重放，`jti` 管 agent 侧重放；两者互不替代，也不能把一个当另一个用。

#### 2.7.4 `audit_logs` 与 panel 索引

| 侧 | 表 | 内容 |
|---|---|---|
| node | `audit_logs` | 节点本地哈希链：`prev_hash` 串起本节点事件，`actor` 记 panel 传入的身份，建议新增 `client_id` 列 |
| panel | `audit_logs` | panel 自己的链：登录、审批决策、节点增删、代理失败 |
| panel | `panel_audit_index`（**新建，P2 起**） | 节点事件投影：`node_id`、`remote_id`、`ts`、`event`、`actor`、`client_id`、`hash`、`received_at`；`(node_id, remote_id)` 唯一 |

**不能共享一张表**：两张链的 `prev_hash` 语义不同；`id` 是 `AUTOINCREMENT`（`0033_audit_logs.sql:7`），跨库合并后无法重算；`internal/core/audit/sqlite.go:78` 用“最后一行 hash”恢复链，混入别节点行会直接断链。projection 只做索引与检索，`hash` 原样存，校验回 node 取原文。

#### 2.7.5 幂等：`idempotency_keys`（**不用 `jobs` 承担**）

**决议：agent DB 新增独立表 `idempotency_keys`；`jobs` 上不加
`(node_id, idempotency_key)` 唯一索引，`idx_jobs_idem` 保持非唯一。**

理由（四条，任一条都足以否掉“放在 jobs 上”）：

1. **幂等覆盖面大于 job**：`POST /v1/sites`、`POST /v1/files/write`、`POST /v1/terminal/sessions`
   都不产生 job，但有创建语义，必须幂等（`agent-api.md` §6.1 必需清单）。
2. **要存响应才能重放**：命中幂等键时要返回**原状态码 + 原响应体**
   （`Idempotent-Replayed: true`），`jobs` 行没有这两列；硬塞会把 job 表变成
   “队列 + 响应缓存”的混合体。
3. **保留期不同**：幂等 24h 到期即删；`jobs` 是历史（7 天 / N 天 / 100k 行封顶）。
   同一张表只能选一个清理策略。
4. **唯一性语义不同**：`jobs.idempotency_key` 只是审计线索（同一 key 可能对应重试），
   唯一性必须挂在“客户端 + 方法 + 目标”上，否则两个 panel 会互相吞请求。

**DDL（登记，不建）**

| 列 | 类型 | 说明 |
|---|---|---|
| `node_id` | TEXT NOT NULL | 本节点 id |
| `client_id` | TEXT NOT NULL | 发起客户端；多 panel 隔离的关键 |
| `method` | TEXT NOT NULL | 规范化为大写（`POST`/`PUT`/`PATCH`/`DELETE`） |
| `request_target` | TEXT NOT NULL | **规范化 path + query**，见下 |
| `idempotency_key` | TEXT NOT NULL | `Idempotency-Key` 头原值，8–128 字符 `[A-Za-z0-9._:-]` |
| `body_sha256` | TEXT NOT NULL | 原始 body 字节的 sha256（空 body 用 `sha256:` + 空串哈希，不要用 NULL） |
| `request_id` | TEXT NOT NULL | 首次请求的 `request_id`；重放时进 `details.original_request_id` |
| `status_code` | INTEGER NOT NULL DEFAULT 0 | 首次响应码；`0` 表示“仍在执行”（202 占位未回填） |
| `response_body` | TEXT NOT NULL DEFAULT '' | 首次响应体（有上限，超限截断并在 `meta` 标 `truncated`） |
| `job_id` | TEXT NOT NULL DEFAULT '' | 首次响应为 202 时记 job id，重放直接返回它 |
| `created_at` | INTEGER NOT NULL | unix 毫秒 |
| `expires_at` | INTEGER NOT NULL | `created_at + 24h`；TTL 与 `agent-api.md` §6.1 一致 |

**唯一键**：

```sql
CREATE UNIQUE INDEX idempotency_keys_scope
    ON idempotency_keys(node_id, client_id, method, request_target, idempotency_key);
CREATE INDEX idempotency_keys_exp ON idempotency_keys(expires_at);
```

作用域 `client_id + method + path` 与 `agent-api.md` §6.1 一致；加 `node_id` 是因为
一个 agent 只服务一个节点、但导出/备份可能被搬到别处，自证比推测便宜。

**`request_target` 规范化规则**（必须写死在实现里，否则同一次重试会算出两个目标）：

1. 取 URL 的 path 部分，**percent-decode 后**再规范化：合并重复 `/`、去掉尾部 `/`
   （根路径 `/` 除外）；不做大小写折叠；最后按 RFC 3986 **统一重新编码**
   （与 `agent-api.md` §6.1 的“统一编码”一致，两边必须算出同一个字符串）。
2. query 参数按 **key 升序**排序；同名 key 保持原有相对顺序；空值（`?a=`）保留，
   不丢弃、不补默认值。
3. 不含 scheme/host/端口，不含 fragment。
4. **不要复用 `args_hash` 的 canonical**：`args_hash` 绑定的是“原始字节”
   （`agent-api.md` §4.3），幂等要的是“同一语义目标”；两者故意不同。

**写入与命中规则**

1. 中间件顺序：**先查幂等，再校验/消费 approval**（`agent-api.md` §6.1）。命中即返回
   原结果，**不消费 `jti`**，否则同 key 重试会被判 `approval_replayed`。
2. 未命中：在**同一个事务**里插入幂等占位（`status_code=0`）与 `approval_consumed`，
   要么都提交、要么都回滚。
3. 执行完成后第二次 `UPDATE` 回填 `status_code`/`response_body`/`job_id`；
   回填失败不能让业务回滚（响应已发出），靠 `expires_at` 兜底。
4. 命中但 `body_sha256` 不同 → `409 idempotency_conflict`，
   `details.original_request_id` 取行里的 `request_id`。
5. 清理：`DELETE FROM idempotency_keys WHERE expires_at < ?`，周期执行；
   不得早于 24h 删除（否则同 key 在窗口内可重复创建资源）。

**落地阶段**：P1 只建 `idempotency_keys`/`approval_consumed` 的 DDL（无写端点、
不写行）；P2（file/logs）起生效/消费，因为 file 写端点就是第一批需要“幂等 + 审批”
的写操作。之后所有阶段复用，不再重建。

#### 2.8 `resource_version`：并发版本列

现有三张表各有一个叫 `version` 的列，语义**都不是**并发版本：

| 表 | 现列 | 实际语义 | 证据 |
|---|---|---|---|
| `sp_sites` | `version INTEGER` | 当前**配置版本**；`sp_site_versions.version` 与它对应，`base_version` 链依赖它 | `0015_site_versions.sql:23`；`internal/site/model.go:44-46` |
| `sp_appstore_installed` | `version TEXT` | **应用版本**（如 `1.27.0`），与 `build` 一起定位 `version_dir` | `0006_appstore.sql:14`；`internal/appstore/state/state.go:32-34` |
| `sp_database_servers` | `version TEXT` | **引擎版本**（如 `10.11`），由探活回读 | `0025_database_servers.sql:12`；`internal/modules/database/server_types.go:28` |

**决策：三列都不改名、不重排；新增独立列 `resource_version INTEGER NOT NULL DEFAULT 1` 承担并发版本。**

| 层 | 字段 | 映射 |
|---|---|---|
| DB 列（新增） | `resource_version` | 唯一并发版本；从 1 开始，每次成功写 +1，只增不减 |
| API（`agent-api.md` §7.1） | `version` | → `resource_version` |
| API | `etag` | `"<kind>:<id>:<resource_version>"`（`agent-api.md` §7.1） |
| API | `config_version` | → `sp_sites.version` |
| API | `app_version` | → `sp_appstore_installed.version` |
| API | `engine_version` | → `sp_database_servers.version` |
| API | `template_version` | → `sp_sites.template_version` |

**为什么不改名**（`agent-api.md` §7.6 只要求 API 层拆分，不要求 DB 改名）：

1. `sp_sites.version` 与 `sp_site_versions.version` 是同一套连续编号，改名要同时改
   `version_store.go`、`base_version` 计算、回滚、`sp_site_trash.version`、以及旧备份
   JSON 里的 `"version"` 字段；任何一处漏改都会让“恢复到一个旧版本”指向错的字节。
2. `sp_appstore_installed.version` 是版本目录名的一部分（`version_dir`），改名会让
   已安装应用的磁盘路径与行描述不一致。
3. `sp_database_servers.version` 由引擎探活写入（`probe.go`），改名要动探活链路和
   `DatabaseServer.Version` 的 JSON tag，收益为零。
4. 迁移期 panel 与 agent 同时存在，改名会让“旧 panel 写的行”与“新 agent 读的列”
   对不上；新增列则两边都能读。

**写路径**（并发控制唯一实现）：

```sql
UPDATE sp_sites SET ..., resource_version = resource_version + 1
 WHERE id = ? AND resource_version = ?;   -- 0 行受影响 → 409 version_conflict
```

`If-Match`/`expected_version` 校验的就是这个值；`agent-api.md` §7.2 的
`428 precondition_required`、`409 version_conflict` 都基于它。

**哪些表加 `resource_version`**（判据：**有独立写端点、且两个客户端可能并发改同一行**才加；纯内容寻址或只有单写者后台任务的子资源不加）：

| 表 | 加 | 理由 |
|---|---|---|
| `sp_sites` | ✅ | 站点主资源；PUT/PATCH/DELETE 全走它，A/B 两个 panel 会并发 |
| `sp_appstore_installed` | ✅ | `POST /apps/{id}/install`、`upgrade`、`stop` 并发下发，两次 install 不能都成功 |
| `sp_cron_tasks` | ✅ | 任务行可被两个客户端同时编辑；`last_run_at` 变化**不应**算写（后台写绕过版本递增，见下） |
| `sp_database_servers` | ✅ | adopt/管理开关/删除是独立端点；`probe.go` 的 `state`/`version` 回读是后台写 |
| `sp_databases` | ✅ | 建库/改 charset/删除有独立端点；`size_bytes` 由后台刷新 |
| `sp_site_certificates` | ✅ | 有独立端点（签发/续期），且 `status`/`not_after` 会被 agent 后台改为 `expired`；不是内容寻址，需要版本 |
| `jobs` | ✅ | `agent-api.md` §7.5 明确“Job 的 `version` 随状态变化递增”；由状态机递增，`cancel`/`retry` 不要求 `If-Match` |
| `sp_site_versions` | ❌ | 不可变记录；`etag` 用 `sha256` 内容哈希（`agent-api.md` §7.5） |
| `sp_site_backups` | ❌ | 创建/删除是父 Site 的子资源操作，用父 `If-Match` + 归档 `sha256`；`0036` 的 `remote_*` 字段是单写者后台任务，无写端点 |
| `sp_site_trash` | ❌ | 只被 restore 从“未恢复”改成“已恢复”一次，用状态检查 + 唯一约束即可，不是并发编辑 |
| `sp_site_databases` | ❌ | 关联行只有增删，走父 Site 的 `If-Match` |
| `sp_database_server_backups` | ❌ | 主键含 `backup_name`，同名重建天然 `409 already_exists`；状态机是单写者 |
| `job_logs` / `job_attempts` | ❌ | 只追加，不可变 |
| `sp_metrics_samples` / `sp_alert_events` / `audit_logs` | ❌ | 只追加 |
| `sp_alert_rules` / `sp_notification_channels` | ✅（条件） | 归 panel 时由 panel 自己的写路径管版本；若将来下移 node（§6.2 问题 3），必须加 |
| `approvals` | ❌ | panel 侧 `status` 是单向状态机（pending→approved/rejected→used），`nonce` 唯一已足够；加版本反而与“一次性”语义重复 |

**后台写不受版本约束**：`state`、`size_bytes`、`last_run_at`、`last_status`、
`remote_error`、`not_after` 这类由 agent 自己观测/任务写入的列，**不**递增
`resource_version`，否则用户每刷新一次列表就会 409。实现上分两条语句：
用户写 → `resource_version+1`；观测写 → 只 `UPDATE` 观测列。

### 2.9 新增表集中清单

本文件**只登记，不建**。列只列要点，类型以落地迁移为准；owner/阶段/唯一键是评审口径。

| 表 | owner | 落地阶段 | 列（要点） | 唯一键 / 索引 |
|---|---|---|---|---|
| `nodes` | panel | P1（节点注册表） | `node_id` TEXT **PK**、`name`、`hostname`、`status`（`pending`/`pending_activation`/`active`/`revoked`/`retired`）、`mode`（**所有权**：`native`/`legacy_dual_source`/`migrating`/`client`）、`transport`（**传输**：`direct`/`forward`/`tunnel`，P6 可空、默认 `direct`）、`os`、`arch`、`agent_version`、`protocol_version` INTEGER、`credential_hash`、`credential_prefix`、`credential_epoch` INTEGER、`credential_issued_at`、`enrolled_at`、`last_seen`、`last_seen_ip`、`revoked_at`、`labels_json`、`created_at`、`updated_at` | PK `node_id`；`UNIQUE(credential_hash) WHERE credential_hash <> ''`；`(status)` 索引；`credential_epoch` 用于“吊销旧凭据后旧 token 立即失效”（验签时比对 `epoch`） |
| `node_enrollments` | panel | P1 | `id` TEXT **PK**（`ne_<random>`，**不是 token 本身**）、`token_hash`（`sha256:<hex>`）、`token_prefix`、`node_id`、`name`、`labels_json`、`created_by`、`created_at`、`expires_at`、`used_at`、`used_ip`、`revoked_at` | `UNIQUE(token_hash)`；`(node_id, used_at)` 索引；**panel 只存哈希**，明文 token 只出现一次 |
| `node_credentials` | panel | P1 | `node_id`、`epoch` INTEGER、`credential_hash`、`status`（`current`/`pending`/`retiring`/`revoked`）、`issued_at`、`not_after`、`revoked_at` | PK `(node_id, epoch)`；`UNIQUE(credential_hash)`；一个节点多代凭据，支撑轮换/退役窗口 |
| `panel_client_keys` | panel | P1 定列、P6 启用 | `client_id` TEXT **PK**、`name`、`kind`（`panel`/`app`/`cli`）、`kid`、`public_key`（Ed25519 raw / base64）、`scopes_json`、`node_ids_json`（空 = 全部节点）、`enabled`、`key_epoch` INTEGER、`created_at`、`revoked_at`、`last_used_at` | PK `client_id`；panel→agent JWT 的**信任锚**（agent 侧的同名副本是 `client_keys`）；**不混进 `nodes`**：节点凭据证明“这是哪台机器”，客户端 key 证明“哪个 panel 在签发”，两者吊销路径不同 |
| `panel_settings` | panel | P1 | **单行表** `id INTEGER PRIMARY KEY CHECK (id = 1)`、`home_node_id` TEXT、`default_client_id` TEXT、**`legacy_global_token_until` TEXT（可空）**、`updated_at` | PK `id`；`home_node_id` 逻辑引用 `nodes.node_id`，**不建 FK**（节点可先删、设置留空）；`legacy_global_token_until` 是 P5/P6 全局 token 的退役截止（到点只读 panel 本地判断，不依赖 agent） |
| `idempotency_keys` | node | P1（DDL）/P2（消费） | 见 §2.7.5 的 12 列 | UNIQUE `(node_id, client_id, method, request_target, idempotency_key)` + `(expires_at)` |
| `approval_consumed` | node | P1（DDL）/P2（消费） | 见 §2.7.3 的 8 列 | PK **`(client_id, jti)`**；普通索引 `(exp)` |
| `panel_audit_index` | panel | P2 | `node_id`、`remote_id`（node `audit_logs.id`）、`ts`、`event`、`actor`、`client_id`、`hash`、`received_at` | UNIQUE `(node_id, remote_id)`；`(ts)`、`(event, ts)` 普通索引 |
| `node_alert_rules` | node | P7 | `rule_id`（= panel `sp_alert_rules.id`）、`node_id`、`metric`、`operator`、`threshold`、`duration_sec`、`severity`、`channel_ids_json`、`enabled`、`synced_at` | PK `(node_id, rule_id)`；只读副本，**agent 不写规则，只评估** |
| `panel_alert_events` | panel | P7 | `node_id`、`remote_id`（node `sp_alert_events.id`）、`rule_id`、`rule_name`、`metric`、`value`、`severity`、`status`、`started_at`、`closed_at`、`received_at` | UNIQUE `(node_id, remote_id)`；`(status, started_at DESC)` |

**五条与 `nodes` 相关的硬性约定**：

1. **列名统一 `node_id`**，不用 `nodes.id`。所有引用点（`jobs.node`、
   `sp_database_servers.node_id`、`sp_metrics_samples.node_id`、`sp_ai_docs.node_id`、
   `audit_logs.node_id`、`panel_audit_index.node_id`…）指向 `nodes.node_id`，
   字符串引用、不建跨库/跨表 FK。
2. **`mode` 是所有权、`transport` 是传输，两个字段不许合并**：
   - `mode`：`native` / `legacy_dual_source` / `migrating` / `client` —— 这台节点
     “谁拥有资源表”，驱动 §4 的迁移阶段与只读/租约判定（`node-identity-enrollment.md` §4.2）。
   - `transport`：`direct` / `forward` / `tunnel` —— 请求怎么到达 agent，
     与事实源无关（`12` §3.2）。P6 前可为空，缺省 `direct`。
   - 反面教材：把 `mode='direct'` 当传输用，会让“这个节点是客户端模式”和
     “这个节点直连”变成同一个值，迁移开关（§4.0）再也无法判断该不该只读。
3. **home node 落在 `panel_settings.home_node_id`**，不在 `nodes` 上加
   `is_home`/`home_of` 这类自引用列。原因：home 是“这个 panel 认哪个节点”的
   **客户端属性**，不是节点属性；同一个 agent 被 A、B 两个 panel 管理时，
   对 A 是 home、对 B 不是（`12` §3.1）。放进 `nodes` 会让两个 panel 争一行。
4. **panel 客户端的签发 key 不放 `nodes`，放 `panel_client_keys`**。两者是不同主体：
   `nodes.credential_*` 证明“这台机器是哪个节点”（panel 验，agent 出示），
   `panel_client_keys.public_key` 证明“这个 panel 有权签发 JWT”（agent 验，panel 出示）。
   合并会让“节点被吊销”和“panel 被吊销”互相牵连，也会让一个 panel 管理 N 个节点时
   复制 N 份同一把公钥。
5. `nodes` **存**准入与审计需要的 `status`/`last_seen`/`last_seen_ip`（`node-identity-enrollment.md`
   §4.2 的 DDL 如此），但**不存**运行时指标（CPU/内存/磁盘/job 数/容器列表）。
   在线判定以 WS 会话为准；`last_seen` 只用于展示与排序，**不得**作为“是否在线”的
   唯一依据，也不得据此选节点（那是 `pick()` 的老问题，`12` §1.2）。

**`sp_database_users` 不存在**：迁移里没有这张表，`internal/modules/database/users.go:11`
的 `User` 是**实时从引擎读的**（`UserList{Source, Users}`，不落库）。所以：

- 用户不是“迁过去”，agent 直接查引擎即可，v1 **不建表**，也就没有 `resource_version`；
- 若后续要为 grants/密码策略落表，那是**新表**，从第一天就带
  `resource_version INTEGER NOT NULL DEFAULT 1`（两个客户端并发改同一 user 的密码/
  grants 是真实场景）；
- **不要**把密码写进这张表：`path-model.md` §4 的“`www-php` 读不到 `state/`”前提
  不适用于引擎账号，但“密码不落 panel”是 `12` §6.3 的硬要求。


---

## 3. 跨库引用

### 3.1 现有引用清单

**数据库层外键（SQLite `FOREIGN KEY`，`store.go` 开了 `foreign_keys(1)`）**

| 子表.列 | 父表.列 | 迁移后 |
|---|---|---|
| `sessions.user_id` | `users.id` | panel 内，不变 |
| `auth_totp.user_id` | `users.id` | panel 内，不变 |
| `auth_recovery_codes.user_id` | `users.id` | panel 内，不变 |
| `sp_databases.server_id` | `sp_database_servers.id` | node 内，不变 |
| `sp_site_databases.site_id` | `sp_sites.id` | node 内，不变 |
| `sp_site_databases.database_id` | `sp_databases.id` | node 内，不变 |
| `sp_database_server_backups.server_id` | `sp_database_servers.id` | node 内，不变 |

**逻辑引用（无 FK，代码里 JOIN 或两次查询）**

| 引用 | 位置 | 迁移后 | 处理 |
|---|---|---|---|
| `sp_site_versions.site_id` → `sp_sites.id` | `internal/site/version_store.go` | 同库 | 保持；建议补 FK 或保留应用层校验（`WITHOUT ROWID` 表加 FK 需重建，本次不做） |
| `sp_site_certificates.site_id` → `sp_sites.id` | `internal/site/certificate_store.go` | 同库 | 同上 |
| `sp_site_backups.site_id` → `sp_sites.id` | `internal/site/backup.go` | 同库 | 同上 |
| `sp_site_trash.site_id` → `sp_sites.id` | `internal/site/trash_store.go` | 同库，且**站点已删** | 靠 `site_json` 快照，不能靠 FK |
| `sp_site_trash.bindings_json` → `sp_site_databases` 快照 | `0029` | 同库 | 快照语义不变 |
| `sp_cron_tasks.last_job_id` → `jobs.id` | `internal/cron` | 同库 | 保留，弱引用（job 会过期清理） |
| `sp_site_backups.job_id` → `jobs.id` | `internal/modules/site/backup.go` | 同库 | 弱引用 |
| `sp_database_server_backups.job_id` → `jobs.id` | `internal/modules/database/server_backups.go` | 同库 | 弱引用 |
| `jobs.target` → site id / app id / cron task id / database | `internal/jobs/types.go` | 同库 | **多态引用**，靠 `kind` 区分；不要加 FK |
| `jobs.spec_json` → 站点整行快照 / argv | `internal/jobs/types.go:168` | 同库 | 快照，自包含 |
| `sp_site_versions.approval_id` → `approvals.id` | `0015` | **跨库** | 只存 ID 字符串，不校验存在性 |
| `sp_site_backups.approval_id` → `approvals.id` | `0018` | **跨库** | 同上 |
| `sp_site_trash.approval_id` → `approvals.id` | `0015` | **跨库** | 同上 |
| `sp_site_versions.actor` / `sp_site_backups.actor` / `sp_site_trash.actor` → `users.username` | `0015/0018` | **跨库** | 冗余存用户名（字符串），不解析成 id |
| `approvals.actor` / `decided_by` → `users.username` | `0004` | panel 内 | 不变 |
| `audit_logs.actor` → `users.username` | `0033` | 跨库（node 侧） | 存字符串快照 |
| `sp_ai_docs.site_id` → `sp_sites.id`；`node_id` → `nodes` | `0035` | **跨库** | 只做上下文，不 JOIN；失效时前端显示“资源已删除” |
| `sp_ai_tool_calls.turn_id` → `sp_ai_turns.id`；`conv_id` → `ai_conversations.id` | `0035` | panel 内 | 无 FK，代码保证 |
| `sp_ai_automation.last_doc_id` → `sp_ai_docs.id` | `0035` | panel 内 | 同上 |
| `ai_models.channel_id` → `ai_channels.id` | `0040` | panel 内 | **无 FK**，删除渠道要靠代码级联 |
| `sp_alert_events.rule_id` → `sp_alert_rules.id` | `0034` | **跨库** | 事件里已冗余 `rule_name`/`metric`/`threshold`，够渲染 |
| `sp_metrics_samples.node_id` / `sp_alert_*.node_id` / `sp_database_servers.node_id` / `jobs.node` | 多处 | → `nodes.node_id` | 字符串 ID，不建 FK |
| `sp_database_servers.admin_secret_ref` / `monitor_secret_ref`、`sp_database_sources.secret_ref` | `0025/0020` | 文件引用 | 迁移后指向 **agent** 的 `state/secrets/`，panel 副本删除 |
| `sp_site_backups.path` | `0018` | agent 本地绝对路径 | panel 不得据此读文件；只展示 |

### 3.2 迁移后必须跨库的引用与替代

| 引用 | 迁移后位置 | 替代方案 |
|---|---|---|
| `*.approval_id` → `approvals.id` | node → panel | 字符串 + `approval_consumed.approval_id`；agent 不查 panel |
| `*.actor` → `users.username` | node → panel | 冗余字符串；改名不回溯 |
| `sp_alert_events.rule_id` → `sp_alert_rules.id` | node → panel | 事件自带 `rule_name`/`metric`/`threshold` 快照 |
| `sp_ai_docs.site_id` → `sp_sites.id` | panel → node | 弱引用 + 前端 “已删除”占位 |
| `sp_ai_tool_calls` → 工具实际执行结果 | panel → node | 只存 `ok`/`duration_ms`，明细看 node 审计 |
| `panel_audit_index.remote_id` → node `audit_logs.id` | panel → node | `(node_id, remote_id)` 唯一；hash 原样存 |
| 节点列表 `nodes.node_id` ← 所有 `node_id` | panel → 各 node | 字符串；`nodes` 删除时禁止（先解绑，并清 `panel_settings.home_node_id`） |

**红线**：不得为了“方便 JOIN”把 `users`、`approvals`、`audit_logs` 复制到 agent；也不得让 agent 反向连 panel DB。

### 3.3 `node_id` 加进哪些表，唯一键怎么改

**先定一个前提**：agent DB 是**每节点一个文件**，所以 `node_id` 在语义上是冗余的。仍然加，理由有三个：导出/导入可自证、错误节点的写入能被拒、panel 侧 observed state 缓存能直接复用同一套 DDL。

> **开发阶段（§0）**：本节描述的是给**旧行**补 `node_id` 的回填流程，**仅历史参考，
> 不执行**。新表建表即 `node_id ... NOT NULL`，写入时由 agent 自报 id；没有旧行需要
> 回填，也不产出 `unresolved.json`。

| 表 | 现状 | 变更 | 唯一键变更 |
|---|---|---|---|
| `sp_sites` | 无节点列 | `+ node_id TEXT NOT NULL` | `sp_sites_created UNIQUE(created_at)` → **降级为普通索引** `(node_id, created_at)`；`created_at` 是 ms 整数，唯一约束会让同毫秒建站直接失败 |
| `sp_site_versions` | 经 `site_id` 间接 | `+ node_id` | PK `(site_id, version)` 不变；`sp_site_versions_current(site_id) WHERE status='current'` 不变（`site_id` 全局唯一） |
| `sp_site_trash` | 经 `site_id` | `+ node_id` | PK `id` 不变 |
| `sp_site_certificates` | 经 `site_id` | `+ node_id` | PK `site_id` 不变 |
| `sp_site_backups` | 已有 `node DEFAULT 'local'` | **改名 `node_id`**，去掉默认值 | PK `id` 不变；索引 `(site_id, created_at)` 不变 |
| `sp_site_databases` | 经两侧 | `+ node_id` | PK `(site_id, database_id)` 不变 |
| `sp_appstore_installed` | 无 | `+ node_id` | PK `id` 不变（`id` = manifest id，全局唯一） |
| `sp_cron_tasks` | 无 | `+ node_id` | PK `id` 不变；`idx_cron_due(enabled, backend, next_run_at)` 建议扩成 `(node_id, enabled, backend, next_run_at)` |
| `sp_database_servers` | 已有 `node_id DEFAULT 'local'` | **去掉默认值**，改成 `NOT NULL` 且启动时断言 = `agent.id` | `sp_database_servers_node_engine(node_id, engine)` 不变 |
| `sp_databases` | 经 `server_id` | `+ node_id` | `sp_databases_server_name UNIQUE(server_id, name)` 不变 |
| `sp_database_server_backups` | 经 `server_id` | `+ node_id` | PK 不变 |
| `jobs` | 已有 `node DEFAULT 'local'` | 语义改为“本 agent id”，去掉 `'local'`；**不改列名**（避免大改 API/`Job` 结构） | **`idx_jobs_idem` 保持非唯一**：幂等改由独立表 `idempotency_keys` 承担（§2.7.5），`jobs.idempotency_key` 降级为审计线索 |
| `job_logs` / `job_attempts` | 经 `job_id` | 不加（省体积） | PK 不变 |
| `sp_metrics_samples` | 已有 `node_id` | 不变 | PK `(node_id, ts)` 不变 |
| `sp_alert_events` | 已有 `node_id` | 不变 | 索引不变 |
| `approvals` | 无节点列 | `+ node_id`、`+ client_id`、`+ jti` | `nonce` 仍 UNIQUE；新增 `jti` UNIQUE |
| `audit_logs`（node 版） | 无节点列 | `+ node_id`、`+ client_id` | 无唯一键变化 |

**`resource_version` 加进哪些表（与 `node_id` 同一批 DDL）**

上表的 `+ node_id` 与下表的 `+ resource_version` 在**同一个迁移文件、同一次 `ALTER`** 里完成，不要分两次发版。

沿用 §2.8 的判据；这里只列 node 侧要**加**的表和唯一键影响；没列的表不加
（`sp_alert_rules`/`sp_notification_channels` 属 panel 侧，见 §2.8 的条件项）。

| 表 | 变更 | 唯一键 / 索引影响 | 备注 |
|---|---|---|---|
| `sp_sites` | `+ resource_version INTEGER NOT NULL DEFAULT 1` | 无新索引：写路径按 PK `id` 定位；`(node_id, created_at)` 普通索引不变 | 新行/播种行一律置 `1`，**不**用 `version` 初始化 |
| `sp_appstore_installed` | `+ resource_version` | PK `id` 不变 | 一个 app 一行，install/upgrade 各 +1 |
| `sp_cron_tasks` | `+ resource_version` | `idx_cron_due` 扩成 `(node_id, enabled, backend, next_run_at)` 与版本无关 | `last_run_at` 等后台写不 +1 |
| `sp_database_servers` | `+ resource_version` | `sp_database_servers_node_engine(node_id, engine)` 不变 | `probe.go` 写 `state`/`version` 不 +1 |
| `sp_databases` | `+ resource_version` | `sp_databases_server_name UNIQUE(server_id, name)` 不变 | `size_bytes` 后台刷新不 +1 |
| `sp_site_certificates` | `+ resource_version` | PK `site_id` 不变 | 签发/续期 +1；`status='expired'` 的自动迁移不 +1 |
| `jobs` | `+ resource_version` | 不动 `idx_jobs_idem`（幂等已移出，见 §2.7.5） | 状态机迁移 +1；`cancel`/`retry` 不要求 `If-Match` |

**唯一键层面 `resource_version` 是纯增量**：不加唯一约束、不进任何复合主键。原因是它是“这一行的写次数”，不是身份的一部分；把它放进唯一键会让每次写都换一个身份。

**不加的表与理由**：`sp_site_versions`/`job_logs`/`job_attempts`/`sp_metrics_samples`/`sp_alert_events`/`audit_logs` 只追加；`sp_site_backups`/`sp_database_server_backups`/`sp_site_databases`/`sp_site_trash` 是父资源的子操作，用父 `If-Match` + 内容哈希；`approvals` 是单向状态机，`nonce` 唯一已足够。完整理由见 §2.8。

**`(node_id, id)` 复合主键要不要？** 单节点 agent DB 里**不要**：它会让所有既有 FK（`sp_databases.server_id` 等）跟着改成复合键，收益为零。只有当 panel 侧需要一张 **observed 缓存表**（多节点同表）时才用 `(node_id, id)`，那张表是新表，不动现有 DDL。

**home node 存在哪、怎么回填（顺序固定；回填仅历史参考，不执行）**

> 开发阶段（§0）没有旧行，`node_id` 直接在 `CREATE TABLE` 里 `NOT NULL`，home node
> 由首次 `--node` 或安装向导写入；下面的 1–6 只在“生产迁移项目”里启用。

`home_node_id` 落在 **`panel_settings.home_node_id`**（单行表，§2.9），**不是**
`nodes` 表的自引用列。原因见 §2.9 约定 2：home 是“这个 panel 认哪个节点”的客户端属性；
同一 agent 被 A、B 两个 panel 管理时，对 A 是 home、对 B 不是。

1. 迁移命令必须显式给 `--node=<agent-id>`；没有就报 `node_id_unresolved`，**不许默认 `'local'`**。
   同一个值同时写进 `panel_settings.home_node_id`（若该 panel 还没有 home）。
2. 该节点上已有 `sp_site_backups.node`、`jobs.node`、`sp_database_servers.node_id` 的行：取**出现次数最多且不等于 `'local'`** 的值；只有 `'local'` 时用 `--node`。
3. 仍无法判定的行（例如从未跑过 job 的站点）：写入 `node_id = --node`，同时输出 `unresolved[]` 清单（表名 + 主键 + 原因）到 `state/migrate/<ts>/unresolved.json`，由人确认。
4. **禁止**用 `Hub.pick()`（`internal/core/nodehub/call.go:35` “最近心跳”）的当前结果做回填——那是本次重构要消灭的不确定性。
5. 回填脚本必须在**同一个事务**里写 `node_id`，中途失败整批回滚。
6. `panel_settings.home_node_id` 指向的节点被删除/吊销时**不级联改数据**，只把该字段置空并
   在 UI 提示“重新选择 home 节点”；已写入各表的 `node_id` 保持原值（它们是历史事实）。

---

## 4. 迁移顺序

> **开发阶段执行口径（§0）**：§4.0 的 S1–S3（导出 / 导入 / 行数+`sha256` 校验）与
> 各阶段表里的“行数、哈希、旧数据导入”**仅历史参考，不执行**。实际流程是
> **建新表 → fixture/开发数据重置 → 切写 → 删旧表**（§4.0 的 D1–D4）。
> 各阶段保留的校验照常执行：`nginx -t`、路径/权限/`0600`、`resource_version` 从 1 起、
> 审批/幂等、capabilities、E2E。

### 4.0 每个模块的固定六步（S1–S3 仅历史参考，不执行）

| 步 | 动作 | 失败处理 |
|---|---|---|
| S1 | **导出**：`SELECT` 旧表 → JSONL + 行数 + 每表 sha256（对排序后的行做） | 中止，不动 agent |
| S2 | **导入**：agent 侧写入 `node.db`（每行补 `node_id`，`resource_version` 一律置 `1`），`source=panel` 期间不对外 | 删 agent 侧本次写入的行（按 `node_id` + 批次 id），不切开关 |
| S3 | **校验**：行数、sha256、业务不变量（§4.8），含 `resource_version=1` 与 etag 口径 | 同上 |
| S4 | **只读切换**：panel 页面读 agent（`/v1`），写仍走旧路径 | 开关回 `panel` |
| S5 | **切写**：`source=agent`，panel 旧表进只读（`INSERT/UPDATE` 全拒）；写路径统一切到 `UPDATE … WHERE id=? AND resource_version=?` | 开关回 `panel`，旧表恢复可写 |
| S6 | **删旧表**：观察一个发布周期后 `DROP`，导出留档 | 只能从导出恢复，所以 S1 的导出必须保留到 S6 之后 |

**`resource_version` 在六步里的位置**：只在 S2 出现一次（初始化为 1），之后全部由 agent 写路径维护；S3 校验它全部为 1；S5 起 `If-Match`/`expected_version` 开始生效。**不要**试图从 panel 旧表推断并发版本——旧表没有这个信息，凭 `version` 猜会把配置版本当成写次数。

**开发期实际流程（D1–D4，替代 S1–S6；P2–P4 每模块照此执行）**

| 步 | 动作 | 口径 |
|---|---|---|
| D1 | **建新表** | agent 侧按目标 schema 在 `migrations/node/` 建表，`node_id`/`resource_version` 直接进 `CREATE TABLE`（§5.1.1）；panel 侧旧表可 `DROP`/重建。**不读 panel 旧表。** |
| D2 | **播种 / 重置** | 用 fixture JSON（或重置脚本 + 开发数据）写典型记录：每表 ≥1 行覆盖主要状态，`resource_version=1`，`node_id` 由 `--node`/agent 自报 id 写入；可反复“删库 → 迁移 → 重置”得到同一状态。 |
| D3 | **切写** | 同 S5：读走开关指向的一侧，写只允许开关指向的一侧；panel 旧 service 删除或只读。`If-Match`/`expected_version` 从此生效。 |
| D4 | **清理** | 删旧表、旧 service、旧领域 SQL；**不实现**旧数据导出工具，也不需要 S1 的导出留档。 |

保留的部分：**新库备份 / 恢复**（§5.2–§5.4）。D1 之前先备份 panel 自备份，D3 之前
先备份 `node.db`；备份失败不切。`resource_version` 的维护规则（写 +1、后台观测不 +1）
与 S5 之后完全一致。

开关建议（**历史，P7-2 已删除**；当前 `panel.yaml` 不再接受这些键，也没有旧路径可切回）。
**开发期当时只是 feature flag，不是长期兼容层（§0）**：

```yaml
migrate:
  file: agent          # 无表，只切路由
  site: panel          # panel|agent，开发期 feature flag
  appstore: panel
  cron: panel
  database: panel
  metrics: panel
```

读取规则：**读走开关指向的一侧；写只允许开关指向的一侧**。开关为 `agent` 时 panel 旧表一律只读，绝不允许“读 agent、写 panel”这种组合。开发阶段（§0）panel 旧表通常已被删掉，开关只为“切回旧调用路径对比行为”存在，P5 随旧代码一起删。

**P1（agent 骨架）不是“迁移阶段”，但必须先落地**：`node.db` 由 `store.Open` 建
`schema_migrations` 后即为空库可用（第一张业务表由 P2 落地）；**P1 可以直接新建
`panel.db`/`node.db`，旧表删/重建（§0）**；panel 侧 `0041` 建
`nodes`、`panel_settings`、`node_enrollments`、`node_credentials`、`panel_client_keys`（§2.9、§5.1.1）。
没有这四张表，下面的阶段 1 连“这个请求属于哪个节点、该不该只读”都判断不了。
本节 7 个阶段从 **P2** 开始计数。

### 4.1 阶段 1：file + logs（0 张领域表 + 2 张基础设施表）

| 项 | 内容 |
|---|---|
| 涉及表 | 无领域表。本阶段启用 **2 张 agent 基础设施表（P1 已建 DDL）**：`approval_consumed`（§2.7.3）与 `idempotency_keys`（§2.7.5）；panel 侧建 `panel_audit_index`（§2.7.4）。`internal/modules/file`、`internal/modules/logs` 不碰 SQL，只读 panel 本机文件 |
| 迁移动作 | 纯路由切换：panel HTTP → `/v1/files/*`、`/v1/logs/*` 代理；`state/` 与 `www/` 的路径策略在 agent 侧重做 |
| 校验 | 同一文件列表在 panel 直读与 agent 返回的条目数/名称/mtime 一致；`tail` 断线重连后 offset 不回退；`approval_consumed` 在 `file.write`/`file.delete` 的审批请求上产生行，重放同一 `jti` 返回 `409 approval_replayed`；同一 `Idempotency-Key` 重试返回 `Idempotent-Replayed: true` 且**不**再消费 `jti` |
| 回滚开关 | 历史（已删除）：`migrate.file: panel` |
| 备注 | 这是第一个“读+写+回滚+审计”闭环（`12` §8 P2）。**本阶段启用 P1 已建 DDL 的 `approval_consumed` + `idempotency_keys`，并开始消费 approval token**（P0 决议：首个消费方是 file/logs，不是 site）；中间件顺序为“先幂等、后审批”，同 key 重试不得返回 `approval_replayed`。agent 审计链同时起链（panel 侧建 `panel_audit_index` 投影，见 §2.7.4）。后续阶段不再重建这些表，只复用 |

### 4.2 阶段 2：redis / docker / system / security / terminal（0 张表）

| 项 | 内容 |
|---|---|
| 涉及表 | 无独立表。`security` 读写 `sp_site_certificates`（属 site 阶段，本阶段不迁） |
| 迁移动作 | 补 `/v1/services`、`/v1/containers`、`/v1/redis/*`、`/v1/security/*`、`/v1/terminal`；panel 只代理。nginx 指针留在 agent |
| 校验 | 容器/unit/redis 列表与 `docker ps`/`systemctl` 直查一致；terminal 会话 `client_id` 进审计；失败不回退到 `pick()` |
| 回滚开关 | 历史（已删除）：每项一个布尔 `migrate.docker: panel` 等 |
| 备注 | 本阶段**没有数据迁移**，风险在执行路径而非数据；可以早做，用来验证 BFF 代理层 |

### 4.3 阶段 3：site（5 张表）

| 项 | 内容 |
|---|---|
| 涉及表 | `sp_sites`、`sp_site_versions`、`sp_site_trash`、`sp_site_certificates`、`sp_site_backups`；`approval_consumed` **P1 已建 DDL、P2（file/logs）起消费**，本阶段只确认存在并复用，不重复建 |
| 迁移动作 | 见 §4.0 的 **D1–D4**（S1–S3 不执行，§0/§4 前言）；fixture 建站点 + 一个 `current` 版本，`sp_site_versions.conf` 与磁盘 `state/site-conf/<id>.conf` 必须逐字节一致后才允许切写 |
| 校验 | ① 行数：5 张表逐表 `count(*)` 相等（**历史导入校验，仅参考，不执行**）；② `sha256`：每个 `status='current'` 版本的 `sha256` == 磁盘文件实际 sha256；③ 站点配置：`nginx -t` 在该节点通过；④ 备份文件：`sp_site_backups.path` 存在、`size_bytes` 相等、`sha256` 相等、`files_count` 与归档内条目数一致；⑤ 证书：`state/certs/<domain>/` 下 `fullchain.pem`/`privkey.pem` 存在且私钥 0600；⑥ `resource_version`：`sp_sites`/`sp_site_certificates` 全部为 `1`，ETag 序列化为 `"site:<id>:1"` / `"cert:<site_id>:1"`；`sp_sites.version`（配置版本）与 `sp_site_versions` 的最大 `version` 一致 |
| 回滚开关 | 历史（已删除）：`migrate.site: panel / agent` |
| 备注 | 版本号**不能重排**：`(site_id, version)` 必须连续且不复用（历史做法是导入时保留原值；开发期虽不导入，fixture/新数据仍须满足），否则 `approval_id`/`base_version` 全部对不上；回收站 30 天过期时间不变 |

### 4.4 阶段 4：appstore（1 张表）

| 项 | 内容 |
|---|---|
| 涉及表 | `sp_appstore_installed` |
| 迁移动作 | 建表 + 播种（D1–D2）：fixture 写已安装记录并带 `node_id`；`version_dir`、`unit` 是节点本地路径，按实际值填。**不导旧行**。manifest 事实源仍在 `share/manifests/`（`path-model.md` §2），不进 DB |
| 校验 | 行数相等（**历史导入校验，仅参考，不执行**）；每个 `state='running'` 的行对应的 `unit` 在节点上 `is-active`；`version_dir` 存在；`caps_json` 可解析；`resource_version` 全部为 `1`，且 `version`（应用版本）未被 `resource_version` 覆盖（抽样比对 `version`+`build` 与 `version_dir` 名字） |
| 回滚开关 | 历史（已删除）：`migrate.appstore: panel / agent` |
| 备注 | 安装/卸载 job 已走 agent（`internal/agentcore/jobs.go`），本阶段是把“装了什么”的账本建在 agent 侧 |

### 4.5 阶段 5：cron（1 张表）

| 项 | 内容 |
|---|---|
| 涉及表 | `sp_cron_tasks` |
| 迁移动作 | 建表 + 播种（D1–D2）：fixture 写任务行并带 `node_id`（**不导旧行**）；**切换前先停 panel 的 ticker**，切换后由 agent 的 scheduler 接管，避免同一任务两边各跑一次 |
| 校验 | 行数相等、`next_run_at` 非 0 行数一致（**历史导入校验，仅参考，不执行**）；`backend='system'` 的行在节点 crontab 中能找到对应条目；切换后一个 `expr` 周期内**没有**重复 job（按 `target` 查 `jobs`）；`resource_version` 全部为 `1`，且切换后仅用户编辑才 +1（`last_run_at`/`last_status` 变化不 +1） |
| 回滚开关 | 历史（已删除）：`migrate.cron: panel / agent` |
| 备注 | `last_boot_id` 语义依赖节点 `/proc/sys/kernel/random/boot_id`；新行按节点当前 boot id 写入，“这次开机是否跑过”继续成立 |

### 4.6 阶段 6：database（5 张表）

| 项 | 内容 |
|---|---|
| 涉及表 | `sp_database_servers`、`sp_databases`、`sp_site_databases`、`sp_database_server_backups`、`sp_database_sources`(legacy→废弃) |
| 迁移动作 | 建表 + 播种（D1–D2）：直接建 server/database/backup/关联并带 `node_id`，DSN 由 agent 首次写入时落 `state/secrets/databases/*.dsn`（0700 目录 + 0600 文件）。**不导旧行**；`sp_database_sources` → `sp_database_servers` 的映射（§2.7.1）仅历史参考，开发期随旧表废弃 |
| 校验 | ① 行数：4 张表逐表相等、映射表 `count(servers) ≥ count(sources where management_enabled=1)`（**历史导入校验，仅参考，不执行**）；② secrets：每个 `admin_secret_ref`/`monitor_secret_ref` 指向的 agent 文件存在、`stat -c %a` = `600`、父目录 `700`；③ 连通性：`auth_mode='socket'` 的 managed server 用 socket 探活，`auth_mode='secret'` 的 adopted server 用 DSN 探活；④ 备份：`sp_database_server_backups` 的归档文件存在且 `sha256` 相等；⑤ 关联：`sp_site_databases` 的两侧 id 都能在本库找到（FK 已保证）；⑥ `resource_version`：`sp_database_servers`/`sp_databases` 全部为 `1`，且 `version`（引擎版本）仍能通过探活复现（`SELECT version` 与 `probe` 结果一致）；`sp_database_users` 无表，不校验行数 |
| 回滚开关 | 历史（已删除）：`migrate.database: panel / agent` |
| 备注 | panel 迁移后**不得**再有任何 DSN 副本；`internal/modules/database/server_types.go:16` 的 `localNodeID = "local"` 必须改成 agent 自报 id（这是代码改动，不在本次范围） |

### 4.7 阶段 7：metrics / audit（4 张现有 + 3 张新增）

| 项 | 内容 |
|---|---|
| 涉及表 | `sp_metrics_samples`、`sp_alert_rules`（panel）、`sp_alert_events`、`sp_notification_channels`（panel）、`audit_logs`（两条链，均已存在）+ 新建 `node_alert_rules`（node 副本）与 `panel_alert_events`（panel 投影）+ `panel_audit_index`（P2 起建；若 P2 缺建则本阶段补） |
| 迁移动作 | ① `sp_metrics_samples` **不导历史**，agent 从切换时刻开始采；② `sp_alert_rules` 留在 panel，向 agent 下发只读副本 `node_alert_rules`（主键 `(node_id, rule_id)`）；③ `sp_alert_events` 导最近 30 天（**历史参考，不执行**；开发期只建表 + fixture 少量事件），并在 panel 建 `panel_alert_events` 投影（`UNIQUE(node_id, remote_id)`）供跨节点列表；④ 审计链**已经在跑**（node 链自 P2 起、panel 链自始），本阶段**不建链、不导链**，只补 panel 侧投影：若 `panel_audit_index` 在 P2 未建则此时建，并把 P2 以来自 node 链的事件按 `(node_id, remote_id)` 幂等回填 |
| 校验 | 样本：切换后 5 分钟内 `count(samples where node_id=<id>)` 单调增长、间隔 ≤ 90s；规则：每个启用规则在 agent 副本中 `id` 一致、`threshold` 一致；审计：`SELECT hash FROM audit_logs ORDER BY id DESC LIMIT 1` 在两边都能取到，链校验（重算 `chainHash`）通过；索引：`panel_audit_index` 行数 = 各 node 上报条数之和 |
| 回滚开关 | 历史（已删除）：`migrate.metrics: panel / agent`；audit 无开关（两库各自写，无需回滚） |
| 备注 | 审计是**双写而非迁移**：panel 链写 panel 事件，node 链自 P2（file/logs）起独立累积（§4.1）。历史 panel 链不搬到 node，避免 `prev_hash` 断裂。本阶段补的是“视图”，不是“链” |

### 4.8 校验总表

> **开发阶段（§0）**：下表“行数”“内容哈希”两行**仅历史参考，不执行**——没有旧行可导。
> 替代口径是“D2 重置可重复 + E2E 通过”（见新增的“可重置”一行）。其余检查（并发版本、
> 审批/幂等、新增表齐备、站点配置、备份文件、机密权限、无跨库 JOIN、无 `'local'`）照常执行。

| 检查 | 命令/口径 | 适用阶段 |
|---|---|---|
| 行数（历史参考，不执行） | `SELECT count(*)` 逐表比对，差异必须为 0 | 旧数据导入时才有意义 |
| 内容哈希（历史参考，不执行） | 导出时对 `ORDER BY pk` 的 JSONL 取 sha256，导入后重算 | 旧数据导入时才有意义 |
| 可重置 | 删库 → `migrations/node/` → D2 重置 → 功能/E2E 通过；两次重置后行数/内容一致 | 所有有表的阶段 |
| 并发版本 | fixture 行 `resource_version` 全为 `1`；切写后“用户写 +1、后台观测写不变”；`etag == "<kind>:<id>:<resource_version>"`；`If-Match` 旧值返回 `409`，缺失返回 `428` | 所有有表的阶段 |
| 业务版本未被顶替 | `sp_sites.version` == `max(sp_site_versions.version)`；`sp_appstore_installed.version` == manifest 版本；`sp_database_servers.version` == 探活结果 | site、appstore、database |
| 审批消费表 | agent 侧 `approval_consumed(jti, approval_id, client_id, node_id, tool, args_hash, consumed_at, exp)`，列与 `agent-api.md` §4.6.1 一致；**主键是 `(client_id, jti)`**（§2.7.3）；索引 `(exp)` 存在 | P2 file/logs 起（首个消费方）；site 及之后只复用 |
| 幂等表 | `idempotency_keys` 的 12 列齐备，唯一索引为 `(node_id, client_id, method, request_target, idempotency_key)`，`(expires_at)` 索引存在；同一 key + 同一 body 只产生一行，重放返回原 `status_code` 且不消费 `jti` | P2 起 |
| 幂等不落在 jobs | `migrations/node/` 里**没有**对 `jobs(idempotency_key)` 的唯一索引；`idx_jobs_idem` 仍是普通索引 | 全部完成后 |
| 节点表命名 | `nodes` 主键是 `node_id`（不是 `id`）；全仓无 `nodes.id` 引用；`panel_settings.home_node_id` 指向存在的 `nodes.node_id` | P1 起 |
| 新增表齐备 | §2.9 的 **10 张表**在对应阶段结束后都存在，且 owner 正确（panel 7：`nodes`/`node_enrollments`/`node_credentials`/`panel_client_keys`/`panel_settings`/`panel_audit_index`/`panel_alert_events`；node 3：`idempotency_keys`/`approval_consumed`/`node_alert_rules`） | 各阶段结束时 |
| 站点配置 | 每个 `current` 版本 `sha256` == `state/site-conf/<id>.conf` 实际值；`nginx -t` | site |
| 备份文件 | `path` 存在、`size_bytes` 相等、归档 `sha256` 相等 | site、database |
| 机密权限 | 文件 `0600`、目录 `0700`/`0750`、属主 `saopanel:saopanel`（`path-model.md` §4） | database、site(证书) |
| 无跨库 JOIN | 迁移后 grep `node.db` 侧代码不得引用 `users`/`approvals` | 全部完成后 |
| 无 `'local'` 残留 | `grep -rn "'local'" migrations/node/` 为空 | 全部完成后 |

---

## 5. 备份 / 恢复 / 升级

### 5.1 两个库各自的版本表

| 项 | panel DB | agent DB |
|---|---|---|
| 文件名 | `state/saopanel.db`（`internal/paths/paths.go:130`） | `state/node.db`（**`internal/paths` 目前没有这个方法，需新增**，见 §6 缺口 1） |
| 版本表 | `schema_migrations(version TEXT PK, applied_at TEXT)`，由 `internal/core/store/migrate.go:17` 建 | 同名同结构，同一个 `store.Open` 逻辑 |
| 迁移目录 | `migrations/panel/` | `migrations/node/` |
| 版本号 | 存量 `0001..0040` **原样保留、不重编号**（`selfbackup` 靠文件名白名单判断兼容性），新表从 **`0041`** 起追加 | 从 `0001` 起独立编号，文件名不得与 panel 冲突语义 |
| `schema_meta` | 建表但**不再写**（当前只有 `0001_init.sql:14` 写过一次，无人读） | 同左 |

**必须先定**：`schema_meta` 与 `schema_migrations` 谁是权威。建议 `schema_migrations` 唯一权威，`schema_meta` 在 P5 删除；在那之前两库都保留空表以免旧代码/旧备份报错。

#### 5.1.1 迁移文件的最终形态（写死，不再讨论）

**panel 侧**

1. 存量 `0001..0040` 一个字节都不改，也不重编号；`0001_init.sql` 里对 `schema_meta` 的
   写入保留（它已经是历史，改它只会让旧备份对不上）。
2. 新表一律追加 `0041_*.sql` 起的新文件；`0041` 建 **`nodes` + `panel_settings` +
   `node_enrollments` + `node_credentials` + `panel_client_keys`**（节点身份与
   panel→agent 信任锚同批落地，`node-identity-enrollment.md` §4.2/§4.6 要求它们同步）；
   `0042` 建 `panel_audit_index`（若 P2 落地时 `nodes` 已存在，顺延编号，不插队）。
3. 给存量表加列（`approvals.node_id/client_id/jti`、`audit_logs.node_id/client_id`）
   也用新文件，不改 `0004`/`0033`。

**node 侧：复制 DDL 时直接带新列（inline），不做“原样复制 + 后续 ALTER”**

- 选定理由：node DB 是**绿地**，没有已安装的旧库要升级；inline 每个表只有一条
  `CREATE TABLE`，可读、可审、可在空库上一次到位。用“原样复制 + ALTER”会得到
  40 个文件之后再来十几个 `ALTER`，却没有任何兼容收益。
- 代价与约束：node 侧的 DDL 与 panel 侧**不再逐字相同**。因此：
  - 每张 node 表的文件头必须写 `-- from panel 00NN_xxx.sql, +node_id +resource_version`，
    保留溯源；
  - §2.6 的对照表是唯一映射来源，改任一侧都要同步这张表；
  - `audit_logs` 是唯一例外：它是**同源 DDL + node 版追加两列**（§2.7.4），
    因为两边都要有这一行，不能各写一份互不知情的 DDL。
- **禁止**在 node 侧出现 `ALTER TABLE ... ADD COLUMN node_id`——出现即说明有人按
  “原样复制”做了，评审直接打回。

### 5.2 备份

| 对象 | 内容 | 位置 |
|---|---|---|
| panel 自备份 | `state/saopanel.db` + `state/secrets/auth.key` + `state/ai/master.key` + 配置 + web 资源；`internal/selfbackup/create.go` 会记录最新 `schema_migrations.version` | 现有 `selfbackup` 渠道 |
| 节点备份 | `state/node.db` + `state/site-conf/` + `state/certs/` + `state/secrets/databases/` + `state/backups/` | agent 本地 + 可选远端（`0036` 的 `remote_key`） |
| 切换前快照 | **新库**备份：`panel.db` 自备份 + `node.db` 备份（§5.2 上面两行）。旧 panel 领域表的 JSONL 导出 + 行数 + sha256 属历史方案，**不执行**（§0） | `state/migrate/<ts>/`（历史方案） |

**顺序**：先 panel 自备份 → 再节点备份（旧表导出不再需要）。反了会出现“节点已切、panel 回不去”。

**一份完整的节点备份必须自带 schema 版本**：`node.db` 里的 `schema_migrations` 就是版本凭据，不需要额外 manifest；脱库的 JSONL 导出**不能**单独用于恢复（没有版本、没有链）。

### 5.3 恢复

| 场景 | 步骤 | 拒绝条件 |
|---|---|---|
| 只恢复 panel | 停 panel → 校验 `schema_migrations` → 替换 `saopanel.db` → 起 panel | 备份含本二进制不认识的迁移名（`selfbackup/restore.go:230-247` 已实现）→ 拒绝；`integrity_check` 失败 → 拒绝 |
| 只恢复 node | 停 agent → 校验 `node.db` 的 `schema_migrations` 全部 ∈ 本 agent 二进制已知集合 → 替换 → 起 agent | 同上；备份里 `node_id` ≠ 本 agent id → 拒绝（防串节点） |
| 两库一起 | 停 panel → 停 agent → 恢复 node → 恢复 panel → 起 agent → 起 panel | 任一库版本高于对端二进制 → 拒绝启动并提示先升级 |
| 恢复到新机 | 新机 `agent.id` 必须沿用旧 id；否则所有 `node_id` 失效 | `node_id` 不匹配 → 拒绝 |

**恢复顺序不能颠倒**：panel 先起会立刻向 agent 拉 inventory，此时 agent 若是旧库，会写入不一致的 observed state。

**恢复会让 `resource_version` 倒退**：备份是某个时刻的快照，恢复后行上的
`resource_version` 小于故障前客户端见过的值。这是可接受的（数据也一起回去了），
但必须满足两条：

1. 恢复后**所有** `etag` 重新生成，panel 侧 observed 缓存整体失效（按 `nodes.node_id` 清一遍，
   不要逐条比版本）；旧 `etag`/`expected_version` 的写请求返回
   **`409 version_conflict`**，且 `details.reason = "server_restored"`，客户端重新 GET。
   与 `agent-api.md` §7.3 统一：`409` 是 agent API 唯一的版本冲突码。
2. 恢复**不回放**旧 `If-Match`：恢复窗口内到达的写请求必须拒绝（客户端拿的是旧版本），
   不能在恢复后“补写”——那会把回滚掉的数据又写回来。
   `412 Precondition Failed` **只允许出现在 BFF 内部**（panel 自己的缓存层用它标记
   “我的副本过期了”），**不得透传给浏览器，也不得作为 agent API 的响应码**；
   agent 只回 `409 version_conflict` / `428 precondition_required`。
3. 恢复行一律 `resource_version=1` 还是保留原值？——**保留备份里的原值**。
   置 1 只用于 §4.0 的 D2（开发期播种；S2 的“从 panel 旧库导入”已不执行，§0）；
   恢复是同一个 agent 库的整库回退，`resource_version` 是库内事实，跟着一起回退。

### 5.4 升级顺序

| 步骤 | 动作 | 回滚条件 |
|---|---|---|
| 1 | 备份两库（§5.2） | — |
| 2 | 升级 **agent**，跑 `migrations/node/` | node 迁移失败 → 停 agent，回滚二进制，库未变更（每个迁移独立事务） |
| 3 | 验证 agent `/v1/health` + `/v1/inventory` | 版本/协议不匹配 → 停在此步，panel 保持旧版 |
| 4 | 升级 **panel**，跑 `migrations/panel/` | panel 迁移失败 → 回滚二进制；`selfbackup` 恢复 |
| 5 | 观察一个发布周期 | 任一模块异常 → 用 `migrate.<module>=panel` 回退该模块，**不回退 schema** |

**为什么 agent 先升**：panel 新版会调 `/v1` 新字段；agent 新版对旧 panel 只多几个字段，向后兼容。反过来会 404。协议版本 `pkg/protocol/protocol.go:21`（`Version = 1`）在破坏性变更时升，panel 启动时比对，低于最低要求直接拒绝启动。

---

## 6. 风险与未决

### 6.1 风险

> **开发阶段（§0）**：下表带“旧数据导入”的几行只描述历史迁移方案，**仅参考、不执行**；
> 开发期真正的风险是“开发库被误当生产依赖”和“重置后数据不一致”，见第 1 行与新增行。

| 风险 | 触发点 | 影响 | 对策 |
|---|---|---|---|
| 开发库被当成生产数据依赖 | 有人期待旧 panel 行还在 / 按旧 §4 试跑导入 | 计划与现实不符，白做功 | §0 明确不导入；删库 + D2 重置即可恢复；评审不接收导入类改动 |
| 导入中断留下半份数据（旧数据导入，仅历史参考） | S2 写 agent 时进程被杀 | 切写后缺行 | 按 `node_id` + 批次 id 记录写入；S2 整体在一个事务；失败按批次删除 |
| 磁盘满 | 节点 1C1G，`node.db` + 备份同盘 | SQLite 写失败，writer 进只读（`internal/store/writer/writer.go` `ErrReadOnly`） | 迁移前检查 free space ≥ 2× 预估；`node.db` 单独限额；`job_logs` 只导最近 N 天 |
| secrets 泄露（旧数据导出，仅历史参考） | 导出 JSONL 里带 `dsn_redacted`/`secret_ref` 之外的字段 | DSN 明文进日志 | 开发期无导出；新数据由 agent 首次写入直接落 0600。若将来恢复导出：白名单列 + 只导引用 + 临时文件 0600 且用完 `shred` |
| 跨库引用断裂 | `approval_id`、`actor`、`site_id` 在对面查不到 | 页面 500 或空白 | 全部按字符串弱引用；前端对“已删除”显示占位；不做 JOIN |
| 旧数据 `node_id` 无法判定（仅历史参考，不执行） | 从未跑过 job 的站点/应用 | 回填到错误节点 | 开发期新表 `node_id NOT NULL` + agent 自报 id，无回填；历史方案见 §3.3（含 `unresolved.json`） |
| 双 panel 旧库冲突（旧数据导入，仅历史参考） | A 和 B 都有同一站点的行，且 id 相同 | 导入时主键冲突 | 开发期不导入；fixture 的 id 由测试固定。历史方案：冲突清单 + 重命名 id + 映射；**不自动合并** |
| `jobs` 体积 | `job_logs` 行数可达百万 | 迁移超时、磁盘爆 | 开发期从空库起、`job_logs` 仍需保留期 prune；历史导入才需“只导未终结 + 最近 7 天” |
| 审计链断裂（旧数据导入，仅历史参考） | 把 panel 历史链导入 node | `prev_hash` 校验失败 | 本来就不导历史审计（§4.7）；node 链自 P2 起独立累积，两链永不合并 |
| 迁移后 panel 仍能跑节点 job | `internal/jobs/executor.go:71` 的 `onAgent` 在 agent 离线时回落本地 | 双写、状态错乱 | 迁移完成后 `agentRequired=true`，离线即 `ErrNoAgent` |
| 旧版 B panel 继续写自己的库 | B 未升级 | 真双源 | A 只读/租约；B 的 agent 侧拒绝未注册 client；见 §6.2 问题 1 |

### 6.2 需要产品/架构确认

| # | 问题 | 现状证据 | 建议 |
|---|---|---|---|
| 1 | 旧版 B panel 的过渡：强制升级 / 只读 / 租约？ | `12` §11.2 未定 | 只读 + 租约（lease 到期自动降级只读） |
| 2 | 是否保留历史导入，还是只保证新装？ | **已定（2026-12-04，§0）**：开发阶段不导入，只保证新装 + fixture/开发数据重置 | 生产迁移另立项目；本期 §4.0 的 S1–S3 仅历史参考 |
| 3 | 告警规则在 panel、评估在 node，panel 离线时是否要触发？ | §2.7.2 | 若必须离线触发，则规则事实源要下移 node，`sp_alert_rules` 改 owner=node |
| 4 | `sp_metrics_samples` 是否需要在 panel 保留聚合副本（跨节点图表）？ | 本文按“不留”写 | 若需要，新建 `panel_metrics_cache`，明确 TTL，不与 node 表同 DDL |
| 5 | `jobs` 迁走后，panel 自己的后台任务（自备份、审计归档）是否也要一张 `panel_jobs`？ | 现在这些走 `selfbackup`/`audit.Archive`，不经 `jobs` | 暂不建；若需要异步面板任务再议 |
| 6 | 一个 agent 同时接受几个 panel 客户端？ | `12` §11.2 建议默认 3 | 默认 3，可配置；切换期强制 1 |
| 7 | 站点 id 在两个旧 panel 冲突时，是否允许改 id？ | §6.1（旧数据导入，仅历史参考） | 开发期不导入、无冲突；将来生产迁移时允许改 id，但须写映射表并保留 `name`/`domains` |
| 8 | `audit_logs` 的保留期在两个库是否一致？ | panel 现按 7 天/月度归档（`internal/core/audit/archive.go`） | node 建议 30 天本地 + panel 投影长期；需确认存储预算 |

### 6.3 已发现的 schema 冲突 / 缺口

| # | 问题 | 位置 | 影响 | 建议 |
|---|---|---|---|---|
| 1 | **`internal/paths` 没有 `NodeDB()`** | `internal/paths/paths.go:130` 只有 `DB() = state/saopanel.db` | agent 无处取库路径，会散落字面量（违反硬约束） | P1 前新增 `Layout.NodeDB()`，与 `DB()` 同槽位 |
| 2 | `schema_meta` 与 `schema_migrations` 两套版本 | `0001_init.sql:8` vs `store/migrate.go:17` | 升级判断口径不一，`schema_meta` 里永远停在 `0001` | 以 `schema_migrations` 为准，`schema_meta` 标废弃 |
| 3 | `sp_sites_created` 是 `UNIQUE(created_at)` | `0014_sites.sql:16` | 同毫秒建两个站直接失败；加 `node_id` 后约束语义更错 | node 版降级为普通索引 |
| 4 | `sp_database_sources_created` 同样是 `UNIQUE(created_at)` | `0020_database_sources.sql:20` | 同上 | 随表废弃，不复制 |
| 5 | `sp_api_keys` 无 `user_id`/`created_by` | `0037_rbac_api_keys.sql:16` | 密钥无法归属账号，吊销/审计只能看 `name` | 加 `user_id`（迁移期可空） |
| 6 | `approvals` 无 `node_id`/`client_id`/`jti` | `0004_approvals.sql:12` | 审批可跨节点、跨客户端重放；agent 无 `jti` 可消费 | 加三列；agent 在 **P1** 建 `approval_consumed` DDL、**P2** 起消费（8 列，见 §2.7.3） |
| 7 | `audit_logs` 无 `node_id`/`client_id` | `0033_audit_logs.sql:6` | node 链无法表达“哪个 panel 发起的” | node 版加两列 |
| 8 | `ai_models` 无 FK → `ai_channels` | `0040_ai_channels.sql:28` | 删渠道留孤儿模型 | 代码级联，或加 FK（需重建表） |
| 9 | `ai_providers` 是死表（0040 后无人写） | `0040_ai_channels.sql:11` 注释 | 占空间、误导后来者 | P5 删 |
| 10 | `jobs.node` / `sp_site_backups.node` / `sp_database_servers.node_id` 三处 `'local'` 语义不同 | `0003_jobs.sql:16`、`0018:14`、`0025:10`；`internal/modules/database/server_types.go:16` | 迁移回填会取到假节点 | 统一改为 agent id，去掉默认值；禁止 `'local'` |
| 11 | **幂等挂在 `jobs` 上不可行** | `0003_jobs.sql:39`（`idx_jobs_idem` 非唯一）；`agent-api.md` §6.1 原写“对 `(node_id, idempotency_key)` 建部分唯一索引”（已同步为独立 `idempotency_keys` 表） | 幂等覆盖面大于 job、要存原响应、24h TTL 与 jobs 保留期不同；在 jobs 上加唯一索引会让两个 panel 互吞请求 | 改独立表 `idempotency_keys`（§2.7.5）；`jobs.idempotency_key` 降级为审计线索；`agent-api.md` §6.1 **已同步**（改为独立表 + 同唯一键） |
| 12 | `sp_site_versions` / `sp_site_certificates` / `sp_site_backups` 对 `sp_sites` **无 FK** | `0015:27`、`0016:17`、`0018:11` | 删站点留孤儿版本/证书/备份行 | 代码清理（`WITHOUT ROWID` 加 FK 需重建，本期不做） |
| 13 | `splitStatements` 不支持触发器 | `internal/core/store/migrate.go:76-79` 注释 | 无法用 trigger 断言 `node_id` 一致性 | 应用层校验 + 启动自检 |
| 14 | `sp_metrics_samples` 7 天保留但**无清理任务**登记 | `0034_metrics_alerts.sql:1` 注释 | 长期运行会涨 | agent 侧加定期 prune（P4） |
| 15 | 迁移目录仍是单一 `migrations/` | `migrations/migrations.go` 的 `//go:embed *.sql` | 拆目录后 embed 需要改 `*.sql` → `panel/*.sql` + `node/*.sql` | P1 改 embed，注意 `List()` 的排序口径 |
| 16 | **现有 `version` 不能直接当并发版本** | `0015_site_versions.sql:23`（配置版本）、`0006_appstore.sql:14`（应用版本）、`0025_database_servers.sql:12`（引擎版本） | 拿它做 `If-Match` 会让“改配置”和“改 TLS 开关”共用一个计数器；`sp_sites.version` 还和 `sp_site_versions` 的连续编号绑定，写一次就把历史编号顶掉 | 新增 `resource_version`；API `version` → `resource_version`，`config_version`/`app_version`/`engine_version` 映射旧列（§2.8） |
| 17 | **`resource_version` 是新增列，不重排旧版本历史** | 同上 | 若把旧列改名成 `resource_version`，`sp_site_versions` 编号会断、`base_version` 链失效、旧备份 JSON 里的 `"version"` 全部错位 | 只加列；旧列名、旧编号、旧 `sp_site_trash.version` 原样保留；新行/播种行 `resource_version=1`（导入不执行，§0） |
| 18 | agent 防重放表的**列集合**容易与契约漂移 | `agent-api.md` §4.6.1 定义 8 列 | 只按表名对齐、漏掉 `approval_id`/`tool`/`args_hash`/`consumed_at` 会让审计与对账断链；反过来自造列名也会让两边互不认账 | 本文 §2.7.3 已按 §4.6.1 逐列登记；实现时以契约为准，不在此处加列 |
| 19 | `sp_database_users` 不存在，但 API 有 `/databases/{id}/users` | `migrations/*.sql` 无此表；`internal/modules/database/users.go:11` 是实时读引擎 | “迁移 database users”无对象可迁；硬造一张表会凭空产生第二事实源 | v1 不落表，agent 直接查引擎；要落表时是**新表**并自带 `resource_version`（§2.8） |
| 20 | `approval_consumed` 主键口径 | `agent-api.md` §4.6.1 | 多 panel 下 `jti` 可能撞，单列主键会把另一个客户端的合法 approval 判成 `approval_replayed`（拒绝服务） | **已对齐**：两份文档均为复合主键 **`(client_id, jti)`**（§2.7.3）；不同 client 的相同 `jti` 合法，不冲突 |
| 21 | `409 version_conflict` 缺 `details.reason`，且 412 无处安放 | `agent-api.md` §7.3 的 `details` 只有 `resource`/`expected_version`/`current_version`/`current_etag`/`current`/`current_url`；全文 grep `412` 为 0 | 恢复后客户端拿旧 etag 会反复撞 409 却不知道原因；若 BFF 把内部 412 透传，浏览器会当网络错误 | `details.reason = "server_restored"`（§5.3）；412 **只在 BFF 内部**，不进 agent API；`agent-api.md` §7.3 需补 `reason` 枚举 |
| 22 | 两份 `audit_logs` DDL 可能各自漂移 | `0033_audit_logs.sql`；§2.7.4 | 两边列集合不同 → 索引/查询/备份校验对不上，且 `prev_hash` 口径可能被“顺手改齐” | 定“同源 DDL + node 版追加 `node_id`/`client_id`”（§2.6、§5.1.1）；改 DDL 必须同时改两处并更新 §2.6 对照表 |

---

## 7. 证据索引

| 事实 | 位置 |
|---|---|
| 40 个迁移、38 条 `CREATE TABLE` | `migrations/*.sql`；`grep -c "CREATE TABLE"` |
| `schema_meta` 只写过一次、无人读 | `migrations/0001_init.sql:8,14`；`grep -rn schema_meta --include=*.go` 无命中 |
| `schema_migrations` 由代码建 | `internal/core/store/migrate.go:17` |
| 恢复时拒绝未知迁移 | `internal/selfbackup/restore.go:230-247` |
| `sp_sites` 唯一索引建在时间戳上 | `migrations/0014_sites.sql:16` |
| `sp_site_versions` 部分唯一索引 | `migrations/0015_site_versions.sql:49-51` |
| 三处 `'local'` | `migrations/0003_jobs.sql:16`、`0018_backup_catalog.sql:14`、`0025_database_servers.sql:10` |
| `database.localNodeID = "local"` | `internal/modules/database/server_types.go:16` |
| 站点备份只接受 `"local"` | `internal/modules/site/backup.go:55` |
| 所有 job kind 都在 agent 跑 | `internal/jobs/executor.go:57` |
| agent 离线时回落本地执行 | `internal/jobs/executor.go:71-85` |
| agent 当前无 DB | `internal/agentcore` 无 `sql.Open`；`cmd/agent/main.go` 只用 `paths` |
| 节点表在内存 | `internal/core/nodehub/roster.go:13` |
| `'local'` 三义不相等 | `docs/plan/11-开发入口与代码地图.md` §7.2 |
| 两库边界与开发期切换路径（建表 + fixture 重置） | `docs/plan/12-面板与Agent职责重构计划.md` §6.1、§6.2 |
| 开发阶段不做旧数据迁移（不导入、不做 in-place 兼容、开发库可重置） | 本文 §0；`docs/plan/12-面板与Agent职责重构计划.md` §0.2 |
| 节点注册表叫 `nodes`、字段用 `node_id` | `docs/plan/12-面板与Agent职责重构计划.md` §5（BFF 保留项） |
| 审计链靠最后一行 hash 续链 | `internal/core/audit/sqlite.go:78,183` |
| 单根布局与 `state/` 权限 | `docs/design/path-model.md` §2、§4 |
| `version` 是并发版本、业务版本另有其名 | `docs/design/agent-api.md` §7.1 |
| `Site.version` → `config_version`、`Server.version` → `engine_version`、app → `app_version` | `docs/design/agent-api.md` §7.6 |
| 写入前置条件 `If-Match`/`expected_version`、`428`/`409` | `docs/design/agent-api.md` §7.2、§7.3 |
| `approval_consumed` 8 列定义与 `approval_consumed_exp(exp)` 索引 | `docs/design/agent-api.md` §4.6.1 |
| `jti` 占位是消费第 10 步、冲突即 `approval_replayed` | `docs/design/agent-api.md` §4.6 |
| approval token 的 `jti` 保留到 `exp + skew` | `docs/design/agent-api.md` §4.2（claim 表） |
| 幂等作用域 `client_id + method + path`、24h 保留、先幂等后审批 | `docs/design/agent-api.md` §6.1 |
| 幂等重放要回原状态码/响应体、`idempotency_conflict` | `docs/design/agent-api.md` §6.1 |
| `409 version_conflict` 的 `details` 字段集合 | `docs/design/agent-api.md` §7.3 |
| agent API 全文无 `412`（该码只属 BFF 内部） | `grep -c 412 docs/design/agent-api.md` = 0 |
| 不可变记录用内容 etag、Job 版本随状态变化 | `docs/design/agent-api.md` §7.5 |
| 数据库用户是实时读引擎，无表 | `internal/modules/database/users.go:11`（`UserList{Source, Users}`）；`migrations/*.sql` 无 `sp_database_users` |

> 引用 `agent-api.md` 一律用**节号**不用行号：该文件与本文件由不同 P0 子任务并行维护，
> 行号会漂移（本文件写作期间其 §7 整体下移约 96 行）。

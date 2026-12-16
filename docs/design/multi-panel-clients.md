# 多面板客户端模型：agent 是唯一事实源

> 状态：P0 草案，2026-12-04，基线 `master@9d4a759`。
> 范围：多面板/多客户端、并发与冲突、直连/转发、批量命令的**语义**。
> 不在这里：端点、字段、错误码全集、token 编码见 `docs/design/agent-api.md`；
> 表归属与迁移分类见 `docs/design/agent-data-ownership.md`（两份均为 P0 同批交付）。
> 本文出现的错误码/字段名是语义约定；最终拼写、信封与状态码以 `docs/design/agent-api.md` 为准。
> 阶段结论：多客户端**并发写**在 P6 才实现；P1–P5 只有一个写客户端，第二个 panel 只读。见 §8。

---

## 0. 结论与术语

**一句话**：节点状态由 agent 拥有；A 主面板、B 本地面板、第三方 app、脚本都是 agent 的客户端。
**可以有多个 panel，不能有多个事实源。**

### 0.1 术语

| 术语 | 定义 | 不是 |
|---|---|---|
| 节点 node | 一台被接管的 Linux 主机，跑一个 `saopanel-agent`；`node_id` 由 agent 在 `<data>/agent.id` 持久化（`internal/agentcore/identity.go:20`） | 不是 panel 表里的一行缓存；不是 panel 所在主机 |
| agent | 节点领域的 server：资源状态、宿主读写、job、终端、本地审计 | 不是 panel 的“执行插件” |
| 客户端 client | 任何调用 agent API 的进程，有稳定 `client_id` | 不是用户；一个 panel 是一个客户端，不是每个浏览器一个 |
| panel | 一种客户端，额外提供用户库、登录、RBAC、2FA、CSRF、UI、跨节点编排 | 不是事实源；不是 agent 的上级 |
| A 主面板 | 部署约定：运维默认入口、批量入口、审计聚合入口 | 不是协议角色，没有“主”权限 |
| B 本地面板 | 与 B 节点同地部署的 panel；可以是完整 panel，也可以不存在 | 不是 A 的从属；不是 A 的代理 |
| home node | panel 的默认节点，用于消除“最近活跃”歧义 | 不是所有权；不阻止别的 panel 管理同一节点 |
| 事实源 | 某资源状态的唯一权威副本 | 不是 panel 缓存；不是两份 DB 的“同步” |
| observed state | panel 侧的只读投影，可随时丢弃重建 | 不是可写回的资源表 |
| 租约 lease | 迁移期节点级写许可，同一时刻只有一个持有者 | 不是目标模型的并发机制 |
| 传输 transport | direct / forward / tunnel，只决定报文怎么走 | 不改变事实源、版本、审批、审计 |

### 0.2 历史术语（已废弃）

早期文档用 `managed` / `federated` 描述“panel 拥有资源库”和“panel 之间联邦”。
这两个词都以 **panel 之间的关系** 为中心，天然暗示“可以有两个源”，是错误抽象；
代码、API、新文档中不再使用。读到旧文档时按下面理解即可：

- 旧 `managed` ≈ “panel 仍拥有资源库的旧版部署”，即本文的 `legacy_dual_source` 过渡态；
- 旧 `federated` ≈ 一次失败的“多源同步”尝试，不是目标形态。

同样，“主/从 panel”只保留为部署称呼（A/B），不进入协议；协议里只有 `client` 和 `node`。

### 0.3 P0 已定决策

1. **版本字段**：现有 DB 的 `version` 语义不改名，新增 `resource_version` 列；
   API 的 `version` = `resource_version`。`config_version` / `app_version` /
   `engine_version` 分别映射站点、应用、数据库 server 的现有版本列。
2. **版本/ETag/If-Match 与审批绑定**：从 P2/P3 起随模块落地，审批绑定
   `client_id + node_id`；P6 只做多写客户端、冲突 UI、批量。P1–P5 仍是单写客户端。
3. **P1 范围**：落最小 `nodes` 表和只读 HTTP；`jobs.node` 的 `local` 默认值改为显式 home node 或必填。
4. **旧版 B panel**：过渡期 A 只读，旧版 B 或迁移执行者持写租约；P6 前不接第二写客户端。

---

## 1. 模型

### 1.1 三个断言

1. **agent 拥有节点状态**：资源清单、资源版本、宿主实际状态、job、终端、本地审计。
   agent 内部用节点库索引 + 它管理的宿主文件/服务；两者不一致时由 reconciler 裁决（见 §3.1 `drift`）。
2. **panel 是客户端**：panel 只做身份、BFF、UI、跨节点编排；不拥有节点资源表，不直接读写宿主。
3. **多 panel 合法，多事实源非法**：A、B、第三方 app 可以同时管理同一节点；
   串行化、版本冲突、审计由 agent 统一裁决。

### 1.2 客户端形态

| 形态 | 节点上跑什么 | 本地用户库 | 本地节点资源库 | A 的管理路径 | 冲突来源 |
|---|---|---|---|---|---|
| A 主面板（home 节点） | agent + panel A | 是（A 自己的） | 否 | A → agent | 与其它客户端并发写 |
| B 只跑 agent | agent | 无 | 无 | A → B agent（direct/tunnel） | 无第二份资源库 |
| B 完整 panel（新版，客户端模式） | agent + panel B | 是（B 自己的） | 否 | A → B agent，**不经过 B panel** | 两个客户端写同一 agent，靠版本 |
| B 完整 panel（旧版，仍拥有资源库） | agent + panel B | 是 | **是** | 迁移前 A 只读（写租约在旧版 B 或迁移执行者手里），不得直接写 B agent | 先迁移，消除双源 |
| 第三方 app 经 A | 无 | 用 A 的用户 | 无 | app → A → agent | app 不是 agent 客户端，agent 只看到 A |
| 第三方 app 直连 agent | 无 | 无 | 无 | app → agent | 需要自己的 `client_id`、scope、审批 |
| CLI / 脚本 | 无 | 无 | 无 | CLI → agent | 静态 token，仅本机/应急，不进浏览器 |

关键性质：

- **panel 之间互不依赖**。A 停机不影响 B 管自己的节点；B 停机不影响 A 管 B 的节点（客户端模式下）。
  旧版 B 停机时 A 仍只能读，因为写租约在 B 手里。
- **A 管理 B 节点时，终点必须是 B 的 agent**。B panel 不是 A 的代理，也不是 A 的必经跳。
  如果网络只允许 A→B panel，那是部署缺口，不是设计路径；把 B panel 变成转发层会重新造出一个控制面。
- **home node 只是 UI 默认值**。它替代 `pick()` 的“最近活跃”，但不产生所有权。

### 1.3 允许与禁止

| 允许 | 禁止 |
|---|---|
| 同一节点多个客户端同时读 | 同一节点两份资源库（旧版 B + A 同时写） |
| 同一节点多个客户端带版本并发写（P6） | panel 之间对表/同步资源行 |
| 每个 panel 有自己的用户库、会话、2FA | 共享用户库或把用户密码下放到 agent |
| panel 保存 UI 覆盖层（标签、收藏、布局） | 覆盖层影响 agent 行为或资源状态 |
| panel 缓存 observed state，按 ETag/TTL 失效 | 把缓存当事实源写回，或删除缓存后页面无法重建 |
| 第三方 app 作为独立客户端接 agent | 第三方 app 复用 panel 会话 Cookie 直连 agent |
| 节点页选择 direct/forward/tunnel | 静默回退传输方式或静默换节点 |
| 单节点批量（每节点独立审批） | 一条审批 token 跨多节点，或“全部批准” |

### 1.4 状态分层

| 层 | 位置 | 键 | 丢失后果 | 可写 |
|---|---|---|---|---|
| L1 权威状态 | agent 节点库 + 宿主实际状态 | `(node_id, resource_id)` | 数据丢失，必须备份/恢复 | 仅 agent 领域服务 |
| L2 observed 缓存 | panel DB/内存 | `(node_id, resource_id, etag)` | 页面重建，无业务影响 | 仅由 agent 响应填充 |
| L3 UI 临时态 | 浏览器内存/localStorage | `(node_id, resource_id, base_version)` | 用户重填 | 用户输入 |
| 覆盖层 | panel DB | `(panel_id, node_id, resource_id)` | 标签/收藏丢失，纯外观 | panel 用户 |
| 用户/会话 | panel DB | `(panel_id, user_id)` | 无法登录 | panel 认证 |

规则：

1. 删掉 L2 后，所有页面必须能从 agent 重建；做不到就说明还有 panel 事实源。
2. L3 永远不能在没有显式写请求 + 审批的情况下变成 L1。
3. 覆盖层不得影响 agent 决策；一旦影响（例如“这个站点特殊处理”），它就是资源字段，归 agent。
4. panel DB 不得出现“agent 启动所必需”的资源表。表归属判据见 `docs/design/agent-data-ownership.md`。

### 1.5 旧版 B panel 的过渡态

旧版 B 的 panel DB 里仍有 `sp_sites`、`sp_appstore_installed`、`sp_cron_tasks` 等资源表
（`migrations/0014_sites.sql`、`0006_appstore.sql`、`0008_cron.sql`）。此时 A 直接写 B 的 agent
会立刻产生两个事实源：B 的 DB 不知道 A 改了什么，B 的页面继续按旧行渲染。

节点在 agent 侧有一个显式模式：

```text
native               agent 拥有资源；允许多客户端（P6 起允许多写）
legacy_dual_source   旧版 B 拥有资源；只有写租约持有者可写；A 只读
migrating            写已静默；迁移者持租约；A、B 都只读
client               B 已切换为客户端；资源库删除；租约退场
```

| 当前 | 动作 | 下一状态 | 谁能触发 |
|---|---|---|---|
| 新装 / 已迁移 | 无 | `native` | — |
| 现有部署（资源仍在 panel） | 登记旧源 | `legacy_dual_source` | 运维，首次接入 |
| `legacy_dual_source` | 导入校验通过 + 切换 | `client` | 运维，双 panel 确认 |
| `legacy_dual_source` | 放弃迁移 | `legacy_dual_source` | 运维 |
| `migrating` | 校验失败回滚 | `legacy_dual_source` | 运维 |
| `client` | 不允许回退到双源 | — | 只允许从备份恢复 |

当前所有“资源表在 panel”的部署都等价于 `legacy_dual_source`，只是代码里还没有模式标记；
P0 先把语义定下来，P6 再落标记和租约，不能因为“现在只有一个 panel”就跳过双源判断。

- 模式切换必须写审计（panel 与 agent 各一条），且要求显式操作，不能由“第一次连接”自动决定。
- `legacy_dual_source` 的写许可就是 §3.6 的租约；没有租约的写一律 `409 lease_required`。
- 迁移完成前，A 的节点页显示“该节点由旧版 B panel 持有写租约”，写按钮禁用，API 同样拒绝。
- **不存在第三种状态**：A 写、B 也写、两边都有资源库。这不是“同步问题”，是数据损坏。

---

## 2. 客户端、身份与审计

### 2.1 `client_id`

- 每个客户端实例一个稳定 id，在注册（enrollment）时分配；吊销后不复用；重装 panel 生成新 id。
- `client_id` 不是用户 id。一个 panel 是一个客户端；同一 panel 的多个用户共享 `client_id`，
  用 `sub`（panel 内用户标识）区分。agent 只能验证 `client_id`，不能验证 `sub` 的真实性。
- agent 侧客户端记录至少包含：`client_id`、kind（panel/app/cli）、公钥或 token 哈希、
  role、scopes、允许的 `node_id` 列表（可空=全部）、连接/并发上限、创建/吊销/最后在线时间。
- `client_id` 必须出现在：token、审批 token、job 行、审计行、限流键、租约持有者。
  没有 `client_id` 的执行记录在 P6 无法回答“是谁改的”。

### 2.2 凭据

| 方式 | 用途 | 生命周期 | 约束 |
|---|---|---|---|
| panel 签发的 Ed25519 JWT | panel/第三方 app 的常规调用 | 短时（建议 ≤5 min），可续签 | agent 只信任已注册公钥；带 `kid`、`jti`、`node_id`、`client_id`、`sub`、`role`、`scopes` |
| 每节点静态 token | agent 启动、应急 CLI、首次引导 | 长期，可单独吊销 | 只存哈希；只走 `Authorization`；禁止浏览器；禁止进 URL |
| mTLS 客户端证书 | direct 模式的可选加固 | 证书有效期 | CN/SAN 映射到 `client_id`；仍需应用层 scope |
| 审批 token | 单次写操作 | 短时、单次消费 | 绑定 `client_id + node_id + tool + args_hash + risk + actor + jti + exp` |

- token 只放 `Authorization` 头（现有 agent 链路已如此，`internal/agentcore/link.go:14-16`），
  不进 URL、不进日志、不进 `ps`。
- agent **不存用户密码**，也没有用户表。`sub` 是 panel 声明的不透明字符串；
  跨 panel 的用户身份不互通：A 的 `alice` 不是 B 的 `alice`，
  agent 审计里是 `(client_id, sub)` 二元组，不是全局用户名。
- 终端 ticket 不是长期凭据：60 s、单次使用、绑定
  `client_id + node_id + target + shell`；agent 只存哈希；`ticket` 只出现在 mint 响应和
  WS 查询串，访问日志必须脱敏为 `ticket=***`，不得写入 `Referer` 或审计原文；
  浏览器 WS 升级必须校验 Origin 白名单（agent-api §11.3/§13.4）。
- 注册（enrollment）必须带外完成：A 生成/确认节点身份与客户端公钥，agent 侧落盘；
  首次连接不做“信任任何出示 token 的人”。旧 token 全部轮换后旧连接失效。
  节点身份与 enrollment 的细节见 `docs/design/node-identity-enrollment.md`（P0 同批交付），
  本文不展开。
- 远程 `local-admin` 能力（管理客户端、轮换公钥、改节点模式）默认不开放给远程客户端；
  只允许本机 CLI / loopback，或 `local-admin` + mTLS + 二次审批。agent-api 明确规定
  panel 签发的 JWT 不得携带 `local-admin`；否则一个被盗 panel token 就能给自己加 scope。

### 2.3 授权

两层，取交集：

1. **panel RBAC**：用户能不能在 UI 里点这个操作；API Key 的 destructive scope 仍由 panel 判。
2. **agent scope**：这个 `client_id` 允不允许这类操作；agent 不读请求体里的 role，只信 token。

| scope | 允许 | 备注 |
|---|---|---|
| `read` | GET/SSE/清单/指标/job 元数据 | 只读客户端只有这一组（wire 值见下） |
| `write` | 普通写、非破坏性 job | 仍需版本前置条件 |
| `destructive` | 删除、卸载、恢复、DDL 等 | 必须另有审批 token；默认不授予第三方 app |
| `job` | 提交/取消/订阅 job | 与 `write` 分开，便于批量单独限流 |
| `terminal` | 打开 PTY | 只读客户端没有；默认不授予第三方 app |
| `local-admin` | 客户端/节点配置 | 只允许 agent local-admin token（per-node 静态 break-glass token）；panel JWT 带它一律拒绝 |

表中的 `read` / `write` / `destructive` / `job` / `terminal` 是 **coarse 策略分类**，
不是 JWT 的 wire 值；wire 值以 `agent-api §3.3` 的 domain scopes 为准
（例如 `sites:read`、`sites:write`、`jobs:write`；`local-admin` 是保留的 wire scope）。
不要向 agent 发 `["read"]`，否则会 `403 scope_denied`。

只读客户端（P1–P5 的第二个 panel）机械定义：`read` 对应的 wire scopes + 订阅事件；
不能提交 job、不能开终端、不能消费审批、不能写任何资源。agent 返回
`403 scope_denied`（`details.reason=read_only_client`），不是“UI 藏起来”。

### 2.4 连接上限、吊销、限流

| 限额 | 建议默认 | 作用域 | 超限 |
|---|---|---|---|
| 同时客户端数 | 3（待定，见 §9） | 每 agent | `503 unavailable`（reason=client_limit） |
| 每客户端连接数 | 4（控制 + 流） | 每 client | `429 rate_limited`（quota=connections） |
| 读请求 | 120 / min | 每 client | `429 rate_limited` |
| 写请求 | 30 / min | 每 client | `429 rate_limited` |
| job 提交 | 10 / min | 每 client | `429 rate_limited` |
| 每客户端并发 job | 4 | 每 client | `429 rate_limited`（quota=jobs） |
| 每客户端终端 | 1（建议） | 每 client；节点总上限 2（`internal/agentcore/terminal.go:22`） | `429 rate_limited` / `409 service_conflict` |
| 请求体 | 1 MiB（现有 `internal/api/invoke.go:18`） | 每请求 | `413 payload_too_large` |
| WS 帧 | 1 MiB（现有 `internal/core/nodehub/hub.go:38`） | 每连接 | 关闭连接 |
| 终端输出缓冲 | 256 KiB（现有 `internal/core/nodehub/terminal.go:17`） | 每终端 | `terminal_backpressure` |
| SSE 并发流 | 8 | 每 client | `429 rate_limited`（quota=streams） |

- 限流键必须是 `(client_id, node_id, route_class)`，不能只按 IP：NAT 后多个 panel 会互相误伤。
- 表中 code 是语义名；最终拼写以 `docs/design/agent-api.md` 的错误码/限流表为准，
  具体限额用 `details.reason` / `details.quota` 区分。
- 吊销：置 `revoked_at`、`epoch++`、关闭活动 socket、拒绝新 token；在途 job 默认**继续执行**
  （中途杀安装会留下半成品，job 自己的回滚更安全），但要写审计
  `client_revoked_during_job`；运维可选择 `cancel_jobs=true` 立即取消。
- 密钥轮换允许 overlap：旧 `kid` 在 `not_after` 前仍可验签，新连接用新 key；
  不允许“先删旧 key 再发新 key”造成全节点掉线。
- 连接上限要区分“读连接”和“写连接”吗？P6 不区分；用 scope 决定能力，用配额决定数量。
- 迁移期（`legacy_dual_source` / `migrating`）强制单客户端：既避免迁移中并发写，
  也避免第二个 panel 读到旧库/租约状态后做出错误判断。

### 2.5 审计

一次操作产生两条记录，各自权威：

| 记录 | 位置 | 权威回答 | 关键字段 |
|---|---|---|---|
| agent 本地审计 | agent（hash chain） | 节点上**发生了什么** | ts、client_id、sub、node_id、tool、args_hash、approval_jti、version_before/after、result、latency、remote_addr、transport |
| panel 审计 | panel（现有 hash chain，`migrations/0033_audit_logs.sql`） | 哪个用户**要求了什么** | actor、role、session、client_id、node_id、request_id、审批决定 |

- 两条记录用 `request_id` 关联，不合并成一条链。agent 不能验证用户，panel 不能验证宿主执行。
- panel 侧保留审批决策行（`approvals`）；agent 侧只落 `(client_id, jti)` 唯一消费
  记录防重放，表归属与字段见 `docs/design/agent-data-ownership.md` §2.7.3。
- `sub` 由 panel 声明，agent 原样记录；跨 panel 查询用 `(client_id, sub)`，不要假设全局唯一。
- 被拒绝的请求也要记：scope 不足、审批不匹配、版本冲突、租约失效、限流、只读客户端写入。
- 参数按 schema 脱敏：密码、DSN、私钥、token 永不进审计；其余记录 `args_hash` + 可公开字段。
- 跨节点查询在 panel 侧按 `(client_id, node_id, request_id)` 聚合；agent 侧只保证本节点可查。
- 现状：agent 没有 hash-chain 审计（`internal/agentcore` 未 import `internal/core/audit`）；
  P1 定 writer/表结构，P2 起落链，P6 做跨客户端聚合。见 §6 #12。

---

## 3. 并发与冲突

### 3.1 版本、ETag 与前置条件

- 每个可变资源有 `resource_version`（API 字段名 `version`，uint64，单调递增，成功变更才 +1，
  不复用）；删除留 tombstone，保留最后版本与 `deleted_at`。
- **版本字段（P0 已定）**：现有 DB 的 `version` 语义不改名，新增 `resource_version` 列；
  API 的 `version` 就是 `resource_version`。站点 `config_version` 映射现有 `sp_sites.version`
  （只增配置版本，`sp_site_versions.base_version` 继续表达基于哪个版本，
  `migrations/0015_site_versions.sql:23-50`）；应用 `app_version` 映射
  `sp_appstore_installed.version`；数据库 `engine_version` 映射 server 的 `version`。
  元数据更新也涨 `resource_version`，所以不要把“应用 2.0”或“站点配置 v8”直接当 ETag；
  两个含义不再共用一个字段。
- 强 ETag：`"<type>:<id>:<resource_version>"`，对客户端不透明；资源路径已含 type/id 时可用 `"v<resource_version>"`。
- 例外（与 agent-api §7.5 一致）：文件用内容哈希做 ETag，不强制单调 `resource_version`；
  目录列表不对目录做 `If-Match`；job 的 API `version` 随状态递增，但 `cancel`/`retry` 不要求前置条件。
- 读响应带 `version`（= `resource_version`）、`etag`、`updated_at`、`updated_by_client`；集合没有集合版本，
  用 `updated_since` 游标 + 逐项版本同步。
- 写请求必须带 `If-Match: "<etag>"` 或 `expected_version`：
  - 更新缺前置条件 → `428 precondition_required`；
  - 创建用 `If-None-Match: *`，已存在 → `409 already_exists`；
  - 版本不匹配 → `409 version_conflict`。
- 409 至少返回 `expected_version`、`current_version`、`current_etag`；`current`（≤64 KiB）
  或 `current_url` 供 UI 做 diff。`changed_by_client` / `changed_fields` 是本文建议的扩展，
  若 agent-api 不提供，panel 从审计/事件里补；完整字段与信封见 `docs/design/agent-api.md` §7.3。
- **409 而不是 412**：这是有意的偏离（RFC 9110 的 `If-Match` 失败是 412）。
  前端按 `error.code` 分支而不是按 status；统一 409 让“并发冲突”在网关、日志、SDK 里只有一个口径。
  该偏离必须在 `agent-api` 里写明。
- **不做 last-write-wins，不做自动合并**。唯一例外是管理员显式 `force`：
  必须带原因、二次确认、写审计 `forced_overwrite=true`，并产生新版本；普通 UI 不暴露。
- 字段级所有权：`resource_version`（API `version`）、`state`、`last_*`、`created_at`、指标、job 状态等由 agent 写；
  客户端写这些字段 → `422 args_invalid`（`details.reason=field_read_only`），不是 409。
- 检查顺序：认证 → schema → 版本前置条件 → 语义校验（域名唯一、端口冲突等）→ 执行 → 提交版本。
  宿主类资源只有执行成功（例如 `nginx -t` + reload 通过）才提交版本；失败不产生新版本。
- **漂移（drift）**：宿主文件/服务被 agent 之外改动，agent 用 sha256/实际状态发现不一致，
  返回 `409 drift_detected`（带当前 sha/摘要）。客户端只能“采纳现状（生成新版本）”或
  “覆盖（审批 + 新版本）”，不能静默覆盖运维的手工修改。

示例（五字段完整信封，字段以 agent-api 为准）：

```http
PATCH /v1/sites/s1
If-Match: "site:s1:7"
Content-Type: application/json

{"domains":["example.com","www.example.com"]}
```

```json
{
  "ok": false,
  "data": null,
  "error": {
    "code": "version_conflict",
    "message": "site s1 changed by another client",
    "details": {
      "resource": "site:s1",
      "expected_version": 7,
      "current_version": 8,
      "current_etag": "\"site:s1:8\""
    },
    "request_id": "req_01J8Z3K4Q9"
  },
  "request_id": "req_01J8Z3K4Q9",
  "meta": {
    "request_id": "req_01J8Z3K4Q9",
    "audit_id": "aud_01J8Z3K4QA",
    "node_id": "n_7f3a",
    "api_version": "v1",
    "elapsed_ms": 12
  }
}
```

### 3.2 冲突场景

| 场景 | 串行化机制 | 冲突结果 | 说明 |
|---|---|---|---|
| 站点配置编辑（域名/root/runtime/conf） | 站点 `resource_version` + `sp_site_versions.base_version` + apply 锁 | `409 version_conflict` | 现有版本表已记录 `base_version`/`approval_id`（`0015`）；`If-Match` 用 `resource_version`，`base_version` 用于审计/冲突解释；版本在 `nginx -t` + reload 成功后才提交 |
| 站点删除 / 回收站恢复 | 站点 `resource_version` + tombstone | `409 version_conflict` / `404 not_found` | 恢复要重新校验域名、root 唯一性；已删除按 `not_found` 处理，不重试 |
| 应用安装/升级/卸载 | 每应用 job 锁（现有内部 `app_busy`，`internal/agentcore/jobs.go:38`） | `409 job_conflict`（reason=app_busy） | 同一应用同时只允许一个 job；这是锁冲突，不是版本冲突 |
| 应用目标版本 | 应用 `resource_version` + 动作 | `409 version_conflict` | 版本保护“意图”，锁保护“执行”；两者都要 |
| 数据库 server 注册/改端口/换认证 | server `resource_version` + `(node, engine, listen)` 唯一 | `409 version_conflict` / `409 already_exists` | DSN/密码只写不读，轮换即新版本 |
| 业务数据库 schema 迁移（用户库 DDL） | 目标库的 `schema_version` + 每库迁移锁 | `409 job_conflict`（reason=migration_in_progress） | 不允许两个客户端同时跑同一库的迁移；不支持降级；agent 自己的库升级不算这一类 |
| 数据库 DDL / 用户授权 | database/user `resource_version` | `409 version_conflict` | 外部客户端改库 → 内省发现 drift（本文建议 `drift_detected`，见下注） |
| cron 定义 | task `resource_version` | `409 version_conflict` | `next_run_at` 在同一事务里重算 |
| cron 运行态（`next_run_at`、`last_*`） | 只读字段 | `422 args_invalid`（reason=field_read_only） | 运行态归 agent，客户端不能写 |
| 证书签发/续期 | 每域名 ACME order 锁 | `409 certificate_pending` | 不是版本冲突；两个订单会互相吊销 |
| 防火墙规则集 | ruleset `resource_version` | `409 version_conflict` / `409 firewall_busy` | 期望态整体 apply；不做增量 LWW；已有变更在窗口内是 busy |
| 文本文件写入 | 内容 sha256 作为 `If-Match` | `409 version_conflict`（file etag） | 返回当前 sha/size；上传默认 `overwrite=false`，已存在 `409 already_exists`（reason=file_exists） |
| job 提交 | 幂等键（§3.4） | 重放返回原结果；同键异参 `409 idempotency_conflict` | 同键同参返回原 job；不同 key 才是新操作 |
| 终端 | 无版本；所有权 + 槽位 | `409 service_conflict` / `429 rate_limited` | `details.reason` 区分 owned/limit；终端不共享，连接断开即关闭，不做“接管” |
| 批量 | 每节点独立 | 部分失败，不是冲突 | 见 §5 |

`drift_detected`、`lease_*`、`terminal_backpressure` 是本文建议的 P6 扩展 code；
落地前需补进 agent-api 的错误码表。其余 code 以 agent-api 为准。

### 3.3 冲突 UI

冲突是一等状态，不是 toast：

- **三方展示**：base（我读到的版本）/ current（agent 现在）/ mine（我改的）。
  文本资源（站点 conf、cron command）给行级 diff；结构化资源给字段级 diff。
- **显示来源**：哪个客户端（显示 panel 标签 + 用户 `sub`，同一 panel 内显示用户名）、什么时候、
  改了哪些字段。跨 panel 时不要假装知道对方用户名，显示 `panel-b / user#…` 即可。
- **动作**：`重新加载（丢弃我的）`、`在最新版本上重做`、`另存为副本`（站点可 clone）、
  `导出我的版本`。默认没有“强行覆盖”；管理员入口要输入原因并二次确认，写 `forced_overwrite`。
- **不自动重试 409**。自动“刷新后重提”就是 last-write-wins，会静默丢掉别人的修改。
- **保留草稿**：按 `(node_id, resource_id, base_version)` 存内存/localStorage；
  刷新、重试、切换 tab 都不丢用户输入。
- **pending 态**：写按钮进入“已提交，等待 agent”状态并显示 job id；agent ACK 前不显示成功。
- **漂移**：`drift_detected` 显示“宿主被 panel 之外修改”，让用户在“采纳现状”和“覆盖”之间选，
  两者都写审计。
- **事件失效**：agent 的 `resource.changed` 带新版本；panel 收到后标记缓存 stale，
  不直接把事件内容当新状态（事件可能乱序/丢失，最终以 GET 的 ETag 为准）。
- **同 panel 多用户**：两个浏览器 tab 也会 409，因为 `client_id` 相同、版本机制相同；
  审计用 `sub` 区分。不要用前端互斥锁假装解决。

### 3.4 幂等

| 情况 | agent 行为 |
|---|---|
| 同 `Idempotency-Key` + 同 body，已完成 | 返回原响应；job 返回 `200 + job`，标记 `Idempotent-Replayed: true` |
| 同 key + 同 body，进行中/并发第二个请求 | 返回原 `job_id`（202）；第二个请求不执行、不再消费 approval |
| 同 key + 不同 body | `409 idempotency_conflict`（`details.original_request_id`） |
| 必需端点缺 key | `400 idempotency_required` |
| 不同 key + 同 body | 新操作（调用方明确要重试） |
| key 超过窗口（24h） | 视为新操作；窗口与 job 保留策略一致 |
| 审批已消费 + 同 key 重试 | **不再要求审批**，返回原结果；见下 |

约束：

- **已对齐**：独立 `idempotency_keys` 表，唯一键
  `(node_id, client_id, method, request_target, idempotency_key)`；`request_target`
  是规范化 path + query（不含 host；query 按 key 排序、统一编码），并记录
  `body_sha256`、`job_id`、`request_id`、`expires_at`（agent-api §6.1）。阶段：P1
  只建 DDL（无写端点、不写行），P2 file/logs 起生效/消费，与 `approval_consumed`
  同批启用（plan 12 §8、ownership §4.1）。
- 同 key 同 body 的并发第二个请求回放第一个请求的 `job_id`，不执行第二次、
  不再消费第二个 approval；同 key 异 body → `409 idempotency_conflict`，同样不消费。
- 键由客户端生成（UUIDv7，8–128 字符），一次表单提交生成一次并存入草稿；
  不能每次渲染/重试重新生成。
- **审批消费与幂等键必须原子绑定**：在同一个事务里写 `idempotency_keys` 占位
  （含 `body_sha256`、目标资源或 job 占位）并消费 `jti`；
  长任务的执行结果异步写入，不要求塞进审批事务。如果响应在网络上丢失，客户端用同 key
  重试，agent 必须返回原 job/结果，而不是再消费一次 approval 或报 `approval_required`。
  否则“执行成功 + 客户端以为失败 + 重试被拒”会变成运维事故。
- 重试一个**已失败**的操作要用新 key + `retry_of`，不能复用旧 key 期待“再跑一次”。
- 批量用 `batch_id` 做整体幂等；每节点键由 `(batch_id, node_id, attempt)` 派生；见 §5。
- job id 全局唯一，但 agent 内部按 `(client_id, job_id)` 存；客户端复用别人的 job id →
  `409 job_conflict`（`details.reason=job_id_reused`）。取消/读日志要校验所有权：
  非 owner 且非 admin → `404 job_not_found`（不泄露存在性）。
- job 元数据（id、kind、target、状态、owner client_id）对同节点有 `job` scope 的客户端可见，
  用于“应用忙”提示；日志、参数、stdout 只对 owner + admin 可见。否则 B 能看到 A 的全部操作。

现状差异（重要）：panel 现在的幂等是**面板本地、只按 key、不绑节点/客户端**；
而且 key 命中一个已结束的 job 时会换一个新 key 再建 job（`internal/jobs/submit.go:40-52`），
这不是严格幂等。目标模型要求“同 key 永远返回首次结果（窗口内）”，重试显式用新 key。
`jobs` 表的 `idx_jobs_idem` 也不是唯一索引（`migrations/0003_jobs.sql:39`）；
agent 不复用它，只认 `idempotency_keys` 的唯一键。

### 3.5 长任务与重复提交

- 写请求返回 `202 + job_id`，进度/日志走事件流；取消是独立操作。
- 页面刷新/换 panel 后按 job id 重新订阅；job 必须持久化，不能因为原连接断开就取消
  （现状是反例，见 §6）。
- 重复点击由幂等键吸收；按钮的 pending 态只是 UX，不是正确性保证。
- 取消语义：`cancel_requested` ≠ `canceled`。只有 agent 确认进程结束才写 `canceled`；
  超时未确认写 `canceling`/`unknown`，不能假装成功。
- 同一应用/同一站点/同一数据库的互斥由 agent 的 job 闸门保证，不能只靠 panel 队列。

### 3.6 旧版 B panel 的写租约

租约是**迁移工具**，不是目标并发模型；它的存在是为了在“旧版 B 仍拥有资源库”时
让 A 安全地只读，而不是让两个源同时写。**A 永远不持有写租约**：A 只读，租约只属于
旧版 B panel（资源库持有者）或迁移执行者（`migrating` 期间）。

| 字段 | 含义 |
|---|---|
| `lease_id` | 本次租约标识 |
| `node_id` | 节点级，不按资源细分（旧版 B 拥有全部资源） |
| `holder_client_id` | 只允许旧版 B panel（资源库持有者）或迁移执行者；A 永远不是持有者 |
| `scope` | `all`（legacy 模式只支持这一个） |
| `fencing_token` | 单调递增；agent 持久化最大值，拒绝更小的 token |
| `acquired_at` / `renewed_at` / `expires_at` | agent 时钟；客户端不能自己判过期 |
| `state` | `held` / `expiring` / `expired` / `broken` |

规则：

1. 同一节点同时只有一个写租约；legacy 模式下没有有效租约的写 → `409 lease_required`。
2. TTL 建议 60s，续约 20s；`expires_at` 前未续约 → `expiring`，过期 → `expired`；
   新租约在过期后经过一个 grace（建议 2×TTL）才可由旧版 B/迁移执行者获取，
   避免网络抖动导致反复抢锁。
3. 每次写带 `X-Node-Lease: <lease_id>:<fencing_token>`；token 小于 agent 记录值 →
   `409 lease_lost`。这防止旧持有者在暂停后“复活”继续写。
4. 获取/续约租约只能由旧版 B 或迁移执行者发起；A 只做双 panel 见证/确认，
   不获取、不持有、不续约。break-glass 强制转交也要 admin + 原因 + 审计，
   并通知旧持有者。**不允许自动抢锁，也不允许 A 接管。**
5. 持有者收到 `lease_lost` 必须立刻停写、把 UI 降级为只读、丢弃待发写请求；
   不能重试、不能排队等租约恢复。恢复后由用户重新发起。
6. A 在 legacy 模式下：所有写按钮禁用，顶部横幅显示持有者与到期时间；
   直接调用 API 也返回 `409 lease_held`，UI 与 API 不能只有一边拦。
7. 租约与版本同时存在：租约决定“谁能写”，版本决定“写的顺序”。不要用租约替代版本。
8. 迁移流程：B 停止写 → 进入 `migrating` → 导出 B 资源库 → 导入 agent →
   校验行数/sha256/站点配置 → 切 `source=agent` → 释放租约 → B 以客户端模式重启。
   校验失败：释放租约、B 恢复旧源、A 保持只读，数据不丢。
9. legacy 模式必须有 sunset：建议下一个 minor 版本后 agent 拒绝以 legacy 模式启动
   （需显式 override + 告警），否则“过渡态”会永久化。
10. P6 之前没有租约实现：legacy 节点不要接入第二个写客户端；只读接入也没有 agent 资源可读，
    不建议。只能靠部署约束保持“A 不写”，不能声称“已经支持 A 只读管理旧版 B”。

---

## 4. 直连与转发

### 4.1 三种传输

| 模式 | 谁发起 | 路径 | 适用 | 失败时 |
|---|---|---|---|---|
| `direct` | 客户端/浏览器 → agent | client → `2.2.2.2:<agent-port>` | A/B 能路由到节点；第三方 app 直连 | `transport_unavailable`（路径不可达） |
| `forward` | panel（自己的 BFF）→ agent | client → panel → agent | 客户端只暴露 panel；agent 不对外 | `transport_unavailable` / `node_offline` |
| `tunnel` | agent → A | agent 出站 WSS 到 A，A 在同一条连接上复用 HTTP/SSE/WS | 节点在 NAT 后；agent 只能出站 | `tunnel_down` |
| `loopback` | 同机进程 | `127.0.0.1` | panel 与 agent 同机（现状） | — |

`forward` 与 `tunnel` 都是“客户端只访问 A”，区别是谁拨号；对外语义完全一样。
表中的失败名是语义名：BFF 层最终用 agent-api 的 `proxy_failed` / `upstream_timeout` /
`node_offline`，具体路径放在 `details.transport=direct|forward|tunnel`。
目标模型里 agent 允许**多个控制端点**（例如同时连 B panel 和 A），每个端点是一个 `client_id`；
否则 B 的 agent 永远只能连 B，A 无法管理它。单 `Server` 是现状限制，不是目标。

### 4.2 不变量

1. 传输不改变事实源、版本、审批、审计；同一 `/v1` 语义在三种传输下一致。
2. `client_id` 在三种传输下不变；token 绑定 `node_id`，换传输不换身份。
3. 节点页按节点选 direct/forward/tunnel；这是**路由偏好**，不是数据模型差异。
4. **禁止静默回退**：配置了 `prefer=direct, fallback=tunnel` 才允许回退，并且 UI 显示
   “当前走 tunnel”，审计写 `transport_fallback`。否则 direct 坏了却悄悄走 A，会掩盖故障、
   改变流量路径和限流口径。
5. `pick()` 不能选节点，也不能选传输；两者都必须显式。
6. 区分“节点离线”和“路径不可达”：节点心跳正常但 direct TLS 失败是传输故障，
   UI 要能看出来，不能一律显示离线。
7. **B panel 不是 A 的代理**：A 的 BFF 只代理 A 注册的节点，B 的 BFF 只代理 B 注册的节点，
   两者不互相代理。A 管理 B 节点时，A 只连 B 的 agent；B panel 停机不影响 A。
   如果 A 只能通过 B panel 到达 B 节点，应该在网络层修，而不是把 B panel 加进控制面。

### 4.3 direct 的要求

- 默认只监听 loopback；远程 direct 必须显式开启监听地址/端口，并同时开启 TLS。
- TLS 1.2+（优先 1.3）；证书来自公共 CA，或固定指纹的自签证书（指纹存在 panel 节点配置里）；
  禁止 `InsecureSkipVerify`。
- 认证：短时 JWT，推荐叠加 mTLS；静态 token 只用于引导/应急。
- 网络：防火墙按源 IP 允许 panel/管理网；不要默认 `0.0.0.0`；若必须，强制 TLS + auth +
  限流 + 失败封禁。
- 端口：不复用 panel 的 80/443；agent 自己的端口由部署决定，节点页展示并允许“测试连接”。
- 浏览器直连要额外处理：
  - token 只放内存，不落 Cookie/localStorage 长期存储；
  - CORS 精确到 panel origin，不允许 `*` + credentials；
  - CSP `connect-src` 加入 agent origin（或仍走 BFF，保持 `'self'`）；
  - 只读/受限 scope，默认不给 destructive；root 等价 token 不进浏览器。
- 第三方 app：独立 `client_id` + scope + 审批；不共享 panel 会话 Cookie；
  agent 只信任已注册签发者。
- B panel 的 UI 也可以监听 `2.2.2.2`，但那是 panel 自己的 TLS/登录/CSRF 边界，
  不是 agent direct；两条信任边界不要混用同一套 token。

### 4.4 转发的规则

**路由**

- 只代理节点注册表里的节点；上游 URL 由节点配置拼出，**不能来自请求路径/查询参数**。
- 路径/方法白名单：只允许 `/v1/*` 与明确的流式路由；不允许 `CONNECT`、任意 host、任意 scheme。
- 禁止跟随上游 3xx（SSRF）；上游只应是 agent，不应重定向。

**SSRF**

- 解析一次 DNS，校验目标 IP 后直接连该 IP（防 DNS rebinding）；SNI/Host 保留原主机名。
- 拒绝：loopback（除非节点标记为本机）、link-local、multicast、unspecified、
  云元数据地址（`169.254.169.254`、`fd00:ec2::254` 等）；私网只允许节点配置显式声明的网段。
- 不允许用户控制端口；端口来自节点配置。
- 代理进程的出站策略与 agent 的入站 allowlist 双向收紧，不能只靠一边。

**头**

| 类别 | 处理 |
|---|---|
| 跳数头 | 删除 `Connection`、`Proxy-Connection`、`Keep-Alive`、`TE`、`Trailer`、`Transfer-Encoding`、`Upgrade`（除显式 WS）、`Proxy-Authenticate`、`Proxy-Authorization` |
| 认证 | 删除浏览器 `Cookie`、用户 `Authorization`、`Origin`/`Referer`；换成 panel 的 client 凭据；agent 不应看到 panel 会话 |
| 转发链 | 删除客户端自带的 `X-Forwarded-*`、`X-Real-IP`；由 A 追加；agent 只信任配置的代理 |
| 关联 | 透传/生成 `X-Request-Id`；透传 `Idempotency-Key`、`If-Match`、`If-None-Match`、`Last-Event-ID`、`Range` |
| 响应 | 过滤 `Set-Cookie`（agent 不应设 Cookie）、`Server` 细节；保留 `ETag`、`Retry-After`、`Content-Range` |

**Cookie / CSRF / CSP / WS Origin**

- agent API 不使用 Cookie，因此 agent 侧没有 CSRF；CSRF 留在 panel BFF（现有会话体系）。
- 转发绝不能把 panel 会话 Cookie 带给 agent；也不要把 agent 的 token 回写给浏览器。
- CSP：BFF 模式保持 `connect-src 'self'`；只有浏览器直连 agent 时才加 agent origin。
  终端 WS 优先经 BFF，避免放宽 CSP。
- WS Origin：节点链路（agent→panel）不是浏览器，可继续用 token 认证；
  **浏览器发起的 WS 必须校验 Origin 白名单**。现状 `checkOrigin` 恒真
  （`internal/core/nodehub/ws.go:18`），对节点链路可以，对浏览器终端不行，P6 要区分这两类入口。

**超时、大小、背压**

| 项 | 建议 |
|---|---|
| 连接/TLS | 5s / 5s |
| 响应头 | 10s |
| 普通请求总时长 | 30s |
| SSE 空闲 | 60s，带心跳 |
| WS ping | 30s |
| job 流 | job 运行时长 + 30s |
| 非流响应缓冲 | 8 MiB 上限，超出转流式或拒绝 |
| SSE/WS 队列 | 有界（如 64 事件）；慢消费者关闭并返回 `stream_backpressure` |
| 文件下载/上传 | 流式，不整包进内存；独立大小上限 |

- 背压必须逐流传播：A 的浏览器慢，不能拖住 agent 或其它客户端；tunnel 复用要有每流窗口，
  不能一条慢流阻塞整条连接。
- 取消：读请求/SSE/WS 在浏览器断开时向上游传播取消；**job 提交一旦返回 202，浏览器断开不取消 job**，
  job 继续跑，panel 之后按 job id 重新订阅。终端相反：浏览器断开即关闭 PTY（现状行为，保留）。
- 错误映射：`node_not_found`、`node_offline`、`proxy_failed`、`upstream_timeout` 要分开；
  传输细节放 `details.transport=direct|forward|tunnel`，`tunnel_down` 只作为 reason；
  不要把上游 502 一律翻译成“节点离线”。

**审计与限流**

- A 记录代理尝试：用户、`client_id`、`node_id`、`request_id`、路径类别、结果、耗时；
  agent 记录自己的执行审计。两边用 `request_id` 关联。
- 限流在 A 按用户 + 节点 + 路径类别；在 agent 按 `client_id`；两层都要，不能只信一层。
- 转发层不能成为绕过审批的旁路：审批 token 由 panel 决策后签发，agent 校验；
  转发只搬运，不代签、不缓存、不复用。

### 4.5 节点页

节点页是多节点操作的唯一入口（批量也在这里，见 §5）：

- 列表：节点、状态、agent 版本、协议版本、传输方式、延迟、最后错误、能力摘要、当前客户端数、租约状态。
- 操作：添加节点（endpoint + 模式 + 凭据）、测试连接、轮换凭据、吊销客户端、
  设置 home node、删除节点（不卸载 agent）。
- 每个节点显示“当前哪些客户端连着、谁在写、有没有冲突”；这是排查双源/双写的第一现场。
- 切换传输后必须重新测试并展示结果；不要保存一个从未连通的 direct 配置就当成功。

---

## 5. 批量命令

### 5.1 入口与拓扑

- **唯一入口是节点页**（多选节点 + 选命令），不散落到各模块页面；模块页面只提供“单节点”操作。
- **A → 各节点 agent**，直连或隧道；**不经过 B panel**。B panel 的批量功能是同一 agent API 的
  另一个客户端，有自己的 `client_id`、审批、审计，A 不替它执行，也不聚合它的结果（除非做审计索引）。
- 第三方 app 有 `jobs:write` 等 wire scope（对应 §2.3 的 `job` + `write`）时可以批量；
  规则相同，没有特殊通道。
- 节点筛选按 capability：不支持该命令的节点置灰并给出原因，不能“跑了才知道”。

### 5.2 命令形态

优先固定工具；通用命令只能是受控的 `host.exec`：

- `argv []string`，**无 shell**；禁止 `sh -c`、禁止字符串拼接、禁止把参数模板拼进命令。
- 可执行文件 allowlist；参数 allowlist/正则；cwd 限制在允许根内；`run_as` 受限；
  超时、输出上限、环境变量 allowlist（不继承 agent 的敏感环境）；无 TTY、无 stdin。
- 每节点解析出最终 argv 并在执行前预览；参数是类型化字段，不是自由文本插值。
- allowlist 不匹配 → 该节点 `skipped` + `unsupported_command`，不是执行失败。
- destructive 命令每节点单独审批；v1 不做“全部批准”，也不做“一个 token 多节点”。

### 5.3 审批

每个节点一个 approval token，claims 必须绑定：

```text
client_id + node_id + tool + args_hash + risk + actor + jti + exp (+ batch_id 可选)
```

- 创建：节点页为每个选中节点创建一条 approval；UI 展示该节点的最终 argv、risk、超时。
- 决策：逐节点批准/拒绝；拒绝的节点 `skipped`，其它节点继续；部分批准是正常结果。
- 消费：agent 单次消费 `jti`；跨节点 → `403 approval_node_mismatch`；
  跨客户端 → `403 approval_client_mismatch`；工具变了 → `403 approval_tool_mismatch`；
  参数变了 → `403 approval_args_mismatch`；risk 不符 → `403 approval_risk_mismatch`；
  已用过 → `409 approval_replayed`（agent 侧 `(client_id, jti)` 唯一冲突）；过期 →
  `409 approval_expired`。
- 审批 token **可以跨传输**复用（direct 签的 token 拿到 forward 用没问题）：绑定的是
  `node_id + client_id`，传输不改变这两者；但换节点（`approval_node_mismatch`）或
  换客户端（`approval_client_mismatch`）不行。
- TTL：agent-api 当前默认 5 分钟、最大 10 分钟（见 agent-api 未决项里的 approval TTL），
  `internal/core/approval/approval.go:40` 也是 5 分钟。多节点人工审批可能不够；
  是否给批量放宽到 15 分钟见 §9。定稿前按 5–10 分钟拆批，不能超时后默默重签。
- **审批 + 幂等原子性**：同一幂等键的网络重试不得再次要求审批，也不得二次执行；
  见 §3.4。不同幂等键不能复用已消费的 approval。
- `args_hash` 按 agent-api §4.3 绑定 `method + path + raw body`，不要重新序列化 JSON；
  批量每节点的最终 argv/请求字节必须和签名时一致。
- 审批 UI 不显示完整敏感参数；显示脱敏参数 + 短 hash，agent 用完整 `args_hash` 校验。

### 5.4 执行、聚合与取消

| 维度 | 规则 |
|---|---|
| 并发 | 批量默认 3、最大 8（可配 1–8）；每节点仍受 job 闸门限制（重任务 1 个；现有规则在 panel 的 `internal/jobs`，目标要下沉到 agent） |
| 排队 | 每节点 FIFO；批量不抢占交互式操作；需要优先级时显式设置并审计 |
| 顺序 | 跨节点无顺序保证；不要假设“先 A 后 B” |
| 超时 | 每节点工具超时 + 批量总 deadline；到点先请求取消，确认后才写 `canceled` |
| 取消 | 单节点取消；全部取消 = 逐节点取消；`cancel_requested` 与 `canceled` 分开 |
| 部分失败 | 聚合结果是计数 + `partial=true`，不是简单 `failed`；每个失败节点有 code/message |
| 重试 | 只重试失败节点，生成新 batch + `retry_of`；不要复用已成功节点的审批/job |
| 离线节点 | `unreachable`，不静默换节点、不无限重试 |
| 结果 | 每节点：status、exit_code、duration、job_id、stdout/stderr（截断并标记）、error.code、approval_id、client_id、node_id |
| 审计 | 一条 batch 审计 + 每节点一条执行审计 + 每条审批决定；用 `batch_id`/`request_id` 关联 |

状态枚举建议：`queued`、`running`、`canceling`、`succeeded`、`failed`、`timeout`、
`canceled`、`skipped`、`unreachable`、`unknown`（失联，不能判定）。
`partial=true` 只表示“有成功也有失败”；全失败是 `all_failed`，不要用 `partial` 掩盖。
聚合不要发明“半成功”这种不可查询的状态；用计数 + `partial`。

输出截断：每节点 stdout/stderr 各保留尾部 N KiB（建议 64 KiB），标记 `truncated=true`；
完整输出进 job 日志，按权限读取。不要把全部输出塞进批量响应。

### 5.5 与单节点操作的关系

- 批量不是新执行通道：它调用的是和单节点相同的 agent 工具/job API，审批/版本/审计规则相同。
- 批量不绕过版本：如果命令是“改站点配置”，仍要带每节点的 `If-Match`；
  批量只是把 N 个单节点请求编排起来。
- 批量不聚合“需要人工看 diff”的冲突：某节点 409 就标该节点冲突，让用户单独处理，
  不要替用户选一个版本重试。

---

## 6. 当前代码差距

**以下差距都还没有解决。P1–P6 才逐步实现，本文不假装已经可用。**

| # | 断言 | 现状（证据） | 影响 | 阶段 |
|---|---|---|---|---|
| 1 | agent 只接受一个控制端 | `Options.Server` 单值（`internal/agentcore/agent.go:41`）；`Run` 串行重连一个 `session`（`:173-206`）；没有入站 HTTP server | 一个 agent 只能连一个 panel；B 跑完整 panel 时 agent 只连 B，A 无法同时接入 | P6（P1 起先有只读 HTTP） |
| 2 | 链路结束就杀 job | `a.jobs.cancelAll()`、`a.terminals.closeAll()`（`internal/agentcore/agent.go:265-266`） | panel 重启/断链会终止安装/备份；多客户端下会互相杀 | P1/P6 |
| 3 | job 只在内存 | `jobRegistry` 是 `map`（`internal/agentcore/jobs.go:25-29`）；spec 目录结束后删除（`scopejob.go`） | 无持久队列、无断点恢复、无跨客户端查询 | P1/P6 |
| 4 | `pick()` 选最近活跃 | `Call`（`internal/core/nodehub/call.go:39`）、`pick` 定义（`:119`）、`RunJob`（`job.go:26`）、`TerminalNode`/`dialTerminal`（`terminal.go:26,48`） | 双节点会写错机器；终端由后端猜节点 | P1 去掉写路径 fallback |
| 5 | `jobs.node` 默认 `local` 又回落到 `pick()` | `migrations/0003_jobs.sql:16`；`protocol.DefaultNodeID`（`pkg/protocol/node.go:15`）；`internal/jobs/executor.go:132-144` | “local”不是 panel 主机，也不等于任何显式节点 | P1 |
| 6 | 审批不绑节点/客户端 | `Approval` 无 node/client 字段（`internal/core/approval/approval.go:61-75`）；`HashArgs(tool,args)` 只含工具+参数（`context.go:15`）；创建时无 node（`internal/api/approvals.go:55`）；消费时无 node（`internal/core/invoke/invoke.go:200`） | 同参数审批可跨节点/跨客户端重放 | P2/P3 起（不晚于首个节点写） |
| 7 | 资源表没有 `node_id` | `sp_sites`（`0014_sites.sql`）、`sp_appstore_installed`（`0006_appstore.sql`）、`sp_cron_tasks`（`0008_cron.sql`）、`approvals`（`0004`）、`audit_logs`（`0033`）无 node 列；`sp_site_backups.node` 只允许 `local`（`internal/modules/site/backup.go:55`） | 资源天然单节点；双节点必串 | P2–P4 随模块迁移 |
| 8 | 节点表只在内存 | `Hub.nodes` map + `attach`（`internal/core/nodehub/roster.go:15`）；`GET /api/nodes` 只读（`internal/api/router.go:187`，`nodes.go:26`），没有增删/持久化 | panel 重启丢 roster；无法配置 home node/direct 模式 | P1 持久化，P6 扩展 |
| 9 | 全局 token + 自报 `node_id` | 单 token 文件（`internal/core/nodehub/token.go:20`）；`Hello.NodeID` 由 agent 自报（`pkg/protocol/protocol.go:73`） | 拿到 token 就能冒充任意节点；没有 per-node 身份 | P1/P6（enrollment 见 `docs/design/node-identity-enrollment.md`） |
| 10 | 没有 `resource_version`/ETag/409 | 站点已有配置版本 `sp_sites.version` + `sp_site_versions.base_version`（`0015_site_versions.sql:23-50`），但只用于配置历史/恢复；应用 `version` 是应用版本字符串，cron/审批/审计没有并发版本；代码/迁移里没有 `resource_version` 列、`ETag`/`If-Match`/`version_conflict` | 并发写仍只能 LWW；冲突不可见 | 已定：新增 `resource_version`，API `version` 用它；P2 起随模块（站点 P3），P6 多写 |
| 11 | 没有租约/双源模式 | 代码/迁移里没有 lease 字段/表；没有 `legacy_dual_source` | 旧版 B + A 无法安全共存 | P0 设计，P6 实现 |
| 12 | 没有 `client_id` 与 agent 审计 | `grep client_id` 为空；`internal/agentcore` 未 import `internal/core/audit` | 无法回答“哪个 panel 改的”；跨客户端重放无记录 | P1 设计/P2 落链，P6 聚合 |
| 13 | 终端按节点限流、不按客户端 | panel 侧 `MaxPerNode=2`（`internal/modules/terminal/module.go:23`）；agent 侧 `defaultTerminalMax=2`（`internal/agentcore/terminal.go:22`）；没有 client 配额 | 一个客户端可占满所有槽位；无法区分 A/B | P6 |
| 14 | 没有批量入口 | `jobs.Spec.Node` 单节点；没有 `/fleet/*`；`router.go` 无批量路由 | 只能逐节点手工调用 | P6 |
| 15 | 模块仍假设本机/单节点 | 站点备份只接受 `local`（`internal/modules/site/backup.go:55`）；数据库写死 `localNodeID`（`internal/modules/database/server_types.go:16`）；Docker/Redis 注释明确 co-located（`docker/module.go:9`、`redis/module.go:8`）；文件/日志读 panel 本机 | “A 管理 B”在这些模块上尚不成立 | P2–P4 |
| 16 | 前端一个全局 chip，页面大多不读 | `useNodeContext.ts` 空 id = “最近活跃”；终端侧栏明说“由后端选择最近活跃的在线节点”（`web/src/views/terminal/components/TerminalSidePanel.vue:28`） | 切换节点不一定影响当前页面；批量/节点页不存在 | P5/P6 |
| 17 | 幂等是 panel 本地、只按 key | `FindIdem` 只按 key（`internal/jobs/store.go:133`）；已结束 job 会换 key 重建（`submit.go:40-52`）；`idx_jobs_idem` 非唯一（`0003_jobs.sql:39`） | 多客户端会互相吞请求；重试语义不严格 | P2（P1 仅 DDL） |
| 18 | 没有 job 所有权 | panel 的 `jobs` 行没有 client 列；`session.expectJob` 只按 job id（`internal/core/nodehub/session.go:150`） | 两个客户端同 job id 会冲突；取消可能打到别人的 job | P6 |
| 19 | 协议没有客户端字段 | `protocol.Version = 1`（`pkg/protocol/protocol.go:21`）；`Hello` 只有节点/版本信息（`:69-80`），`Welcome` 没有 client/lease 协商（`:84`） | 多客户端握手、scope、租约都无处表达 | P1/P6 |
| 20 | 没有传输抽象 | 只有 agent→panel 的 `/agent` WS（`router.go:140`）；没有 agent HTTP 监听、没有 direct/forward/tunnel | 外部客户端只能经 panel 的 `/api/invoke`，不是 agent API | P1/P6 |

---

## 7. 验收场景

以下场景必须能作为 E2E 用例复现；未通过就不算完成对应阶段。

### 7.1 两个节点 A/B：资源隔离

- 节点 1 有站点 `s1`，节点 2 没有；A 同时连接两个 agent。
- 断言：节点 2 的 inventory 不含 `s1`；对节点 1 的写不会出现在节点 2；
  `jobs.node` 是显式 node_id；审计含 `node_id`；`GET /api/nodes` 不因刷新而丢节点。
- 反例：不带 node 的请求落到 `pick()` → 必须失败（`node_required`），不能猜。

### 7.2 同一节点、两个 panel 并发改站点 → 409，重试成功，审计含 client_id

1. A、B 都读到站点 `v7`。
2. A 写 `If-Match: "site:s1:7"` → 200，`v8`。
3. B 写 `If-Match: "site:s1:7"` → `409 version_conflict`，返回 `current_version=8`；
   `changed_by_client=panel-a` 从错误详情（若提供）或审计/事件里取；B 的 UI 显示行级 diff，草稿保留。
4. B 在 `v8` 上重做 → 200，`v9`。
5. 审计：A/B 两条执行记录分别带 `client_id=panel-a/panel-b` 和各自 `sub`；
   B 的冲突尝试也有一条 `version_conflict` 记录；`request_id` 能串起 panel 决策与 agent 执行。
- 反例：B 的客户端自动刷新后重提 → 视为 LWW，用例失败。

### 7.3 B 只跑 agent vs B 跑完整 panel（客户端模式）都能被 A 管理

- 形态 1：B 无 panel，B 的 agent 只注册到 A（direct 或 tunnel）；A 能建站/改配置/看 job。
- 形态 2：B 跑完整 panel（客户端模式），B 有自己用户；A 和 B 同时连 B 的 agent；
  A 的写不经过 B panel；B panel 停机，A 仍能读能写；A 停机，B 仍能管自己的节点。
- 断言：两种形态下 agent 侧只有一份资源；B panel 的 DB 没有 `sp_sites` 等资源表；
  A、B 的审计分别有 `client_id`；B panel 重启后不出现“第二份站点”。

### 7.4 旧版 B panel：A 只读，B/迁移执行者持租约；迁移后切换

1. 节点进入 `legacy_dual_source`，B 获取写租约（`lease_id`/`fencing_token`）。
2. A 尝试写 → `409 lease_held`；A 的 UI 显示只读横幅；A 的“强制写”入口不存在。
3. B 续约失败/过期 → A 仍只读（不会自动获得写权）；B 收到 `lease_lost` 后停止写。
4. 迁移：B 停止写（静默）→ 导出 → 导入 → 校验 → 切 `client` → 释放租约 → B 以客户端模式重启。
5. 迁移后 A 写成功；B panel 不再拥有资源表；校验失败回滚时 B 恢复写、A 回到只读，数据不丢。
- 反例：A 在 legacy 模式下绕过租约写成功 → 用例失败（agent 必须拒绝）。

### 7.5 直连/转发/隧道各跑通；B 离线/重启/升级不串数据

- direct：A → agent TLS + token；forward：浏览器 → A → agent；tunnel：agent 出站 → A。
- 三种方式下同一请求的版本/审批/审计语义一致；节点页显示当前传输。
- 拔掉 direct 路径：节点心跳可能仍在，UI 显示“路径不可达”而不是“节点离线”；
  未配置 fallback 时**不**自动改走 tunnel；配置了则显示 fallback 并写审计。
- B panel 重启/升级：A 对该节点的读写不受影响（客户端模式）；B 的 agent 重连后 `node_id` 不变，
  不产生重复节点；B 重启前提交的 job 仍可查询（P6 持久 job 后）。
- B 离线：A 仍可管理（direct/tunnel 独立于 B panel）；legacy 模式下 A 仍只读。

### 7.6 批量命令部分失败可解释；跨节点/跨客户端审批重放被拒

- 选 3 个节点：1 个离线、1 个命令 exit 1、1 个成功。
- 断言：聚合 `partial=true`，计数为 1 成功 / 1 失败 / 1 不可达；离线节点 `unreachable`；失败节点有 exit code 和
  stderr 尾部；成功节点有 job id；整体不显示“成功”。
- 取消其中一个正在跑的节点：该节点 `canceled`（agent 确认后），其它不受影响。
- 把节点 1 的 approval token 拿到节点 2 用 → `approval_node_mismatch`；
  把 A 的 token 拿到 B 客户端用 → `approval_client_mismatch`；重复使用 → `approval_replayed`。
- 某一节点 409：该节点标冲突，不自动选版本重试；其它节点继续。
- 审计：一条 batch + 每节点执行 + 每条审批决定；能按 `batch_id` 查全链路。

### 7.7 同一 panel 两个用户并发写

- A 的 alice 和 bob 同时改同一站点，`client_id` 相同、`sub` 不同。
- 断言：仍然 409；审计能区分 alice/bob；UI 不因“同一个 panel”而跳过版本检查。

### 7.8 旧版 B 与 A 同时在线但不双写

- B 持租约，A 只读；A 的所有写路径（UI、`/api/invoke`、AI、批量）都被拒。
- B 的写正常；agent 审计只出现 B 的 `client_id`；A 的拒绝也入审计。
- 迁移完成后，租约消失，A/B 都成为普通客户端，版本冲突生效。

---

## 8. 阶段边界

| 阶段 | 多客户端 | 写权限 | 版本/409 | 传输 | 批量 |
|---|---|---|---|---|---|
| P0 | 只设计 | 单客户端 | 定义语义 | 定义 direct/forward/tunnel | 定义语义 |
| P1 | 只读 HTTP + 多读连接；一个写客户端；落最小 `nodes` 表；`jobs.node` 改显式 home/必填 | 单写 | 读路径带 ETag，写路径先不做并发 | loopback + 只读 HTTP | 无 |
| P2–P5 | 仍单写；第二 panel 只读 | 单写 | **`resource_version` + ETag/409 随模块落地（P2 起）** | 仍以 loopback/现有链路为主 | 无 |
| P6 | N 个客户端并发写 | 多写 | **只做多写 + 冲突 UI；版本/审批已在 P2/P3** | direct/forward/tunnel | 节点页批量 |
| P7 | 稳定化 | 多写 | 浸泡/限流/安全测试 | 全路径 | 并发上限实测 |

**P1–P5 的“第二 panel 只读”要落到机制，不是口号：**

- agent 只允许一个 `write` 客户端（coarse 分类；wire 值按 §2.3 / agent-api §3.3 映射）；
  其它客户端拿 `read` 对应的 `*:read`。
- 只读客户端不能提交 job、不能开终端、不能消费审批；写请求 `403 scope_denied`
  （`details.reason=read_only_client`）。
- agent 在 capabilities 里公布 `clients.write_clients`（P1–P5 为 1，P6 再放大）；
  panel 接入第二个客户端前先读这个值，不要靠版本号猜。
- 如果 P1 的 agent 还不支持多连接，那就在部署上禁止第二 panel 接入；不要声称“支持只读多面板”。
- 只读第二 panel 只适用于 `native` 节点；`legacy_dual_source` 节点在 P6 前不接第二写客户端；
  只读接入也没有 agent 资源可读，不建议。
- UI 只读态由 agent 的能力/scope 决定，不能只靠前端隐藏按钮。

**P6 的进入条件：**

- 每个已迁移模块都有 `resource_version`/ETag/409，而不是 P6 才补。
- 审批已绑定 `client_id + node_id`（见 §8.1），否则多写一开就有重放窗口。
- agent 有本地持久 job 和 `client_id` 审计，否则冲突无法归因。
- 节点表已持久化，能配置 home node、传输方式、客户端凭据。

### 8.1 与 plan 12 的阶段对齐

1. **版本/ETag 不再等 P6（已对齐）**。plan 12 §0.1/§8 已把 ETag/409 放到 P2 起
   随模块落地；P6 只做多写客户端、冲突 UI、批量。
2. **审批绑定提前（已对齐）**。plan 12 §0.1 第 4/7 条与 P2/P3 绑定
   `client_id + node_id` 一致；P6 只消费已绑定审批。
3. **P1 只读多客户端（已对齐）**。plan 12 P1 已包含只读 HTTP/多读连接、最小 `nodes` 表。
4. **`jobs.node` 默认值（已对齐）**。plan 12 P1 已写去掉 `local` 默认值、显式 home/必填。
5. **agent 本地审计（已对齐）**。plan 12 P1 定结构、P2 起落链。
6. **多客户端上限（待定）**。plan 12 §11.2 仍待定；本文按 3 写，P6 前实测。
7. **审批 TTL（待定）**。agent-api 当前 5/10 分钟；批量是否放宽到 15 见 §9。
8. **`host.exec`（待定）**。plan 12 §11.2 未定；本文按受控 argv 白名单设计，
   不开放则删 §5.2 的通用部分。
9. **节点身份（已对齐）**。P0 已出 `docs/design/node-identity-enrollment.md`；P1 落列/
   建表，P5 落地（P6 前门禁）。

---

## 9. 未决问题

1. **客户端上限**：默认 3 是否足够？B + A + 第三方 app 就已经 3 个；是否按部署档位（tiny/standard）区分？
2. **每客户端连接数**：当前契约是 HTTP/1.1 keep-alive；“连接数”是否改成“并发流数”更适合未来？
3. **批量审批 TTL**：agent-api 当前 5 分钟默认、10 分钟最大；放宽到 15 是否够 20 节点人工审核？
   是否需要“按批次一次性预览 + 逐节点确认”的两段式？
4. **租约 sunset**：legacy 模式保留多久？下一个 minor 强制失败，还是允许 override 但告警？
5. **`host.exec`**：是否开放？allowlist 由谁维护（panel 配置 / agent 本地 / manifest）？默认空 allowlist 是否等于关闭？
6. **job 可见性**：同节点其它客户端能看到多少 job 元数据？只看到“某应用忙”是否足够？
7. **跨 panel 用户身份**：确认不做 SSO；如果以后要做，是 panel 之间联邦，还是 agent 只认 `client_id` + 外部 IdP？
8. **覆盖层同步**：A 的站点标签/收藏要不要同步到 B？如果同步，走什么通道？本文建议不同步，纯本地。
9. **传输 fallback 默认值**：默认关闭还是默认 `direct→tunnel`？关闭更可预测，开启更方便。
10. **agent 审计保留**：1C1G 节点上 hash-chain 审计保留多久？是否需要采样/轮转？
11. **旧版 B 的识别**：如何判定 B 是 legacy？靠 agent 模式标记、B 的版本探测，还是人工声明？
    建议人工声明 + 启动时校验，不做自动猜测。

---

## 附录 A · 与 plan 12 / 代码的差异与处置

| # | 位置 | 差异 | 处置 |
|---|---|---|---|
| 1 | plan 12 §8 P6 | 版本/ETag 放到 P6 | 已整合：plan 12 P2 起 |
| 2 | plan 12 §8 P6 | 审批绑定放到 P6 | 已整合：plan 12 P2/P3 |
| 3 | plan 12 §3.1 | “P1–P5 第二 panel 只读”无实现载体（agent 单 `Server`） | 已整合：plan 12 P1 |
| 4 | plan 12 §8 P1 vs `executor.go:132-144` | 说去掉 `pick()`，但 `jobs.node=local` 仍回落 | 已整合：plan 12 P1 |
| 5 | plan 12 §2 矩阵 | “agent 本地审计”被当作既有 | 已整合：plan 12 P1/P2 |
| 6 | plan 12 §8 P6 | 节点注册表 P6 才持久化 | 已整合：plan 12 P1 |
| 7 | plan 12 §11.2 | 多客户端上限待定（建议 3） | 待定：P6 前实测 |
| 8 | plan 12 §11.2 | `host.exec` 待定 | 待定：默认关闭，开放则严格 allowlist |
| 9 | plan 12 §4.4 vs `nodehub/token.go` | 假设 per-node 凭据，实际全局 token + 自报 node_id | 已整合：plan 12 引用 `node-identity-enrollment.md` |
| 10 | `internal/jobs/submit.go:40-52` | 同 key 在 job 结束后会新建 job，不是严格幂等 | 已采纳：窗口内重放首次结果 |
| 11 | `internal/core/approval/approval.go:40-47` | 只有 `approval_required`/`approval_expired` | 已采纳：补六类错误码 |
| 12 | `internal/core/nodehub/ws.go:18` | `checkOrigin` 恒真 | 已采纳：浏览器 WS 校验 Origin |
| 13 | `internal/api/router.go:187` | `/api/nodes` 只有 GET | 已采纳：P1 add/remove/test |
| 14 | `web/src/composables/useNodeContext.ts` | 空 node = “最近活跃” | 已采纳：P1 显式 home node |
| 15 | `migrations/0015_site_versions.sql:23-50` | 站点已有只增配置版本和 `base_version`，但元数据更新不移动它（`internal/site/store.go:64-70`） | 已采纳：新增 `resource_version`；`config_version` 映射现有列 |
| 16 | `agent-api` §4.1/§6.1 | 幂等重试要求返回原结果，但若中间件先校验 approval，会被 `approval_replayed` 挡住 | 已采纳：幂等查找先于 approval |

## 附录 B · 证据索引

- 单 Server / 单 session：`internal/agentcore/agent.go:41`、`:173-206`
- 断链取消 job/终端：`internal/agentcore/agent.go:265-266`
- job 内存注册表：`internal/agentcore/jobs.go:25-29`
- 每应用 job 锁：`internal/agentcore/jobs.go:38`
- freshest 选择：`internal/core/nodehub/call.go:39`、`:119`；`job.go:26`；`terminal.go:26,48`
- `jobs.node` 默认：`migrations/0003_jobs.sql:16`；`pkg/protocol/node.go:15`；`internal/jobs/executor.go:132-144`
- 审批无节点：`internal/core/approval/approval.go:61-75`；`context.go:15`；`internal/api/approvals.go:55`；`internal/core/invoke/invoke.go:200`
- 资源无 node：`migrations/0014_sites.sql`、`0006_appstore.sql`、`0008_cron.sql`、`0004_approvals.sql`、`0033_audit_logs.sql`
- 站点版本历史：`migrations/0015_site_versions.sql:23-50`；`internal/site/model.go:44-51`
- 有 node 的表：`jobs.node`（`0003_jobs.sql:16`）、`sp_site_backups.node`（`0018`）、`sp_database_servers.node_id`（`0025_database_servers.sql:8`）、`0034_metrics_alerts.sql`
- roster 内存：`internal/core/nodehub/roster.go:15`；`GET /api/nodes`：`internal/api/router.go:187`
- 全局 token：`internal/core/nodehub/token.go:20`
- WS 入口与 Origin：`internal/core/nodehub/ws.go:18`、`:31`
- session job 映射：`internal/core/nodehub/session.go:27`、`:150`
- 终端上限：`internal/agentcore/terminal.go:22`；`internal/modules/terminal/module.go:23`
- 幂等：`internal/jobs/submit.go:40-52`；`internal/jobs/store.go:133`；`migrations/0003_jobs.sql:39`
- 模块本机假设：`internal/modules/site/backup.go:55`；`internal/modules/database/server_types.go:16`；`internal/modules/docker/module.go:9`；`internal/modules/redis/module.go:8`
- 前端：`web/src/composables/useNodeContext.ts`；`web/src/views/terminal/components/TerminalSidePanel.vue:28`
- 协议版本：`pkg/protocol/protocol.go:21`、`:69-84`、`:223`

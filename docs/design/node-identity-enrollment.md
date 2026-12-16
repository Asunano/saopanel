# 节点身份、Enrollment 与凭据轮换/吊销（P0 设计）

> 状态：**P0 设计草案，未实现**。本文只定义契约、表结构、流程和验收，不改代码。
> 基线：`master` HEAD `9d4a759`，2026-12-04。
> 范围：agent → panel 的 `/agent` WSS 节点身份；一次性 enrollment；节点凭据的轮换/吊销；
> panel → agent `/v1` 的客户端身份只做边界说明，不重复 `docs/design/agent-api.md` 的端点全集。
> 关系：plan 12 的 P0 交付之一（`docs/plan/12-面板与Agent职责重构计划.md:44-47`、
> `:287-291`、`:497-501`、`:597-599`）；表归属沿用 `docs/design/agent-data-ownership.md`；
> 多客户端语义沿用 `docs/design/multi-panel-clients.md`。
> **本文不声称任何一项已经可用**；所有“现状”都有代码/文档证据，所有“目标”都标了阶段。

---

## 0. 结论先行

1. **两个凭据必须分开**：节点链路凭据证明“这是哪个节点”，只用于 agent → panel 的
   `/agent` WSS；面板客户端 JWT 证明“这是哪个 panel/client”，只用于 panel → agent 的
   `/v1` HTTP。第三方 app 的凭据由 panel 签发，既不是节点凭据，也不是 panel 自己的私钥。
2. **`node_id` 由 agent 本地生成并持久化**（沿用 `agent.id`），panel 不分配、不改写。
   panel 只在 enrollment 时确认“这个 `node_id` 属于这个凭据”，并用 `nodes` 表持久化。
3. **Enrollment 带外完成**：管理员在节点页生成一次性 token（默认 20 min、单次、绑定
   `node_id`、只存哈希）；安装时写入 `etc/agent/enroll`（0600）；首次连接用
   `Authorization: Bearer enr_...`，成功后换发 `nct_<epoch>_...` 节点凭据，token 立即作废。
4. **节点凭据推荐静态随机 token + 可选 mTLS**：panel 只存 SHA-256 哈希和 epoch；
   轮换用“当前 + pending + 退役窗口”，吊销立即断开并拒绝重连。公钥签名留作后续选项。
5. **每个 panel 一份节点凭据**：节点凭据的作用域是 `(node_id, panel_id)`，不是全节点共享。
   A、B 两个 panel 各自在自己的 `nodes` 行里存自己的哈希；agent 的 `node.json` 按 panel
   保存多条。双 panel 不共享 secret。

---

## 1. 两个凭据，不要混

### 1.1 五个对象

| 对象 | 方向 | 证明什么 | 持有者 | 验证者 | 存储 | 生命周期 | 用在哪 |
|---|---|---|---|---|---|---|---|
| **节点链路凭据** `nct_*` | agent → panel | 这是哪个已 enrollment 的节点 | agent | panel | panel 存 `sha256` + epoch；agent 存明文 `node.json` 0600 | 长期，可轮换/吊销 | 只用于 `/agent` WSS |
| **Enrollment token** `enr_*` | agent → panel | 一次性的接入许可 | 安装者/管理员转交 agent | panel | panel 只存 `sha256`；agent 存 `etc/agent/enroll` 0600 | 单次，默认 20 min | 只用于首次 enrollment |
| **面板客户端 JWT** | panel/app → agent | 这是哪个 panel/client、什么 scope | panel（私钥）/app（panel 签发） | agent | agent 存 panel 公钥；panel 存私钥 | 短时（建议 5 min） | 只用于 `/v1` HTTP |
| **Agent 本地 break-glass token** | 本机 CLI → agent | 本机应急管理 | 节点管理员 | agent | agent 存哈希；文件 0600 | 长期，可替换 | 只允许 loopback 的 `/v1` |
| **Approval token** | panel → agent | 某次写操作已被人批准 | panel | agent | agent 存 `approval_consumed(jti)` | 单次、短时 | 只用于 `/v1` 写端点 |

> 命名区分（已对齐）：`agent-api.md` §3.4 的 “agent local-admin token（per-node 静态
> break-glass token）”是**上表第 4 行**，用于 panel/CLI 调 agent `/v1`，只允许 loopback；
> 本文的“节点凭据”是**第 1 行**，用于 agent 连 panel `/agent`。两者方向、验证者、存储都不同，
> 不能复用同一个名字或同一个文件。plan 12 与 `agent-api.md` 现已同名。

### 1.2 硬不变量

| # | 不变量 | 违反后的后果 |
|---|---|---|
| I1 | 节点凭据只出现在 `/agent` 的 `Authorization` 头；不得用于 `/v1` | 节点 secret 变成 panel API 万能钥匙 |
| I2 | 面板 JWT 只出现在 `/v1`；不得用于 `/agent` | panel 被攻破后可冒充任意节点上线 |
| I3 | 第三方 app 的 token 由 panel 签发；app 永远拿不到节点凭据 | app 可绕过 panel 的 RBAC/审批/审计 |
| I4 | 节点凭据按 `(node_id, panel_id)` 隔离；A 的凭据在 B 上无效 | 一个 panel 泄露导致所有 panel 的节点被接管 |
| I5 | panel 只存节点凭据哈希；明文只在签发响应/轮换帧中出现一次 | panel DB 泄露即可冒充所有节点 |
| I6 | enrollment token 不进 URL、不进日志、不进 argv/env；panel 只存哈希 | 代理日志/`ps`/shell history 泄露接入许可 |
| I7 | agent 不信任未注册的 panel 公钥；`kid` 不在信任列表即拒绝 | 任意人能对 agent `/v1` 签发 JWT |

### 1.3 与现状的差距

| 现状 | 证据 | 问题 |
|---|---|---|
| panel 生成一个全局 `state/node.token` | `internal/core/nodehub/token.go:20-44`；`cmd/saopanel/serve.go:179` | 所有节点共用一个 secret；泄露即全节点可冒充 |
| agent 从 `etc/agent/token` 读同一个 token | `internal/paths/paths.go:132`；`cmd/agent/main.go:185-221` | token 是全局的，不是 per-node |
| `/agent` 只比较这一个 token | `internal/core/nodehub/ws.go:160-167` | 没有节点身份，只有“知道全局 token 的人” |
| `Hello.NodeID` 由 agent 自报 | `pkg/protocol/protocol.go:71-81`；`internal/core/nodehub/roster.go:15-39` | 拿到全局 token 就能冒充任意 `node_id` |
| roster 只在内存 | `internal/core/nodehub/roster.go:15`；`internal/api/nodes.go:26-37` | panel 重启丢节点；无法持久化 enrollment/吊销 |
| 没有 `nodes` 表 | `migrations/0001_init.sql:4-8` 明确业务表后续里程碑再加 | 没有地方存凭据摘要、epoch、enrolled_at |

---

## 2. 节点身份

### 2.1 推荐：agent 生成并持久化 `node_id`

| 方案 | 优点 | 缺点 | 结论 |
|---|---|---|---|
| **agent 生成**（现有 `agent.id`） | agent 是事实源；panel 重建/迁移不改变节点身份；多 panel 可共享同一个 `node_id`；沿用现有代码 | 管理员在生成 enrollment token 前需要拿到 `node_id`（安装器打印/CLI 输出） | **推荐** |
| panel 分配 | 管理员不需要先读 agent | panel 成为身份源；换 panel/重建 DB 会改身份；与“agent 是唯一事实源”冲突；现有 `agent.id` 要迁移 | 不推荐 |

**迁移影响**：

| 对象 | 影响 | 动作 |
|---|---|---|
| 现有 `agent.id`（8 字节/16 hex） | 继续有效；不强制改写 | 新节点用 16 字节；旧 id 原样进 `nodes.node_id` |
| 现有内存 roster | 无历史可迁；panel 重启后为空 | P1 首次 Hello upsert；不伪造历史行 |
| 现有全局 token | 仍可用直到兼容窗口结束 | 见 §6.4；不因引入 `node_id` 规则而立即断链 |
| panel DB | 新增 `nodes`/enrollment/credential 表；无旧行 | `0041` 迁移；不导入 roster 内存 |
| 安装/运维 | 需要把 `node_id` 交给管理员签 token | 安装器打印公开指纹；本机/容器用 `node enroll-local` |

**格式**：16 字节随机值的 hex（32 字符），满足 `protocol.NormalizeNodeID`
（`pkg/protocol/node.go:24-46`，允许字母/数字开头，后续 `. _ : -`，最长 128）。
现有 `randomID()` 只生成 8 字节（`internal/agentcore/identity.go:41-46`，16 hex）；
**新节点用 16 字节，旧 16 hex 继续接受**，不强制改写。`node_id` 不是 secret，但必须防篡改。

**持久化**：`<data>/etc/agent/agent.id`，0600 root:root，目录 0700（现有布局见
`internal/paths/paths.go:118-132`、`deploy/install.sh:1501-1504`）。写入用临时文件 +
`rename` + fsync，不能半写。

**失败策略**（行为变更，需在 P1/P5 明确）：

| 场景 | 现状 | 目标 |
|---|---|---|
| `agent.id` 不存在，首次启动 | 生成 | 生成；记录 `identity_created` 审计/日志 |
| `agent.id` 存在但不可读 | 退化为“每次启动新 id”（`internal/agentcore/identity.go:18-38`） | **fail closed**，拒绝启动；否则每次重启都变成新节点 |
| `agent.id` 存在但 `node.json` 的 `node_id` 不一致 | 无此文件 | **fail closed**（`identity_mismatch`），要求管理员处理；不得静默选一个 |
| 数据目录整体丢失/重装 | 生成新 id，旧 roster 行残留 | 生成新 id；旧 `nodes` 行保留为 `offline`/`revoked`；新 enrollment 建新行；**不静默复用旧行** |

### 2.2 节点字段

| 字段 | 来源 | 存 panel `nodes` | 进 `Hello` | 说明 |
|---|---|---|---|---|
| `node_id` | agent `agent.id` | 是（PK） | 是 | 稳定身份；panel 只确认，不分配 |
| `name` | panel 管理员 | 是 | 兼容字段 `Name` | **panel 拥有的显示名**；首次 enrollment 从 token 的 `name` 或 hostname 初始化；重连不覆盖 |
| `hostname` | agent `os.Hostname()` | 是 | 是（新增） | 机器事实；每次 Hello 更新 |
| `os` / `arch` | agent `runtime.GOOS/GOARCH` | 是 | 是 | 只读事实 |
| `agent_version` | agent 构建版本 | 是 | 是 | 用于兼容判断 |
| `protocol_version` | `protocol.Version` | 是 | 是（`Protocol`） | 与 API 版本分开（`docs/design/agent-api.md:120`） |
| `credential_hash` | panel 生成 | 是 | 否 | `sha256:<hex>`；只存哈希 |
| `credential_epoch` | panel 生成 | 是 | 是（新增） | 单调递增；token 内含 epoch |
| `enrolled_at` | panel | 是 | 否 | 首次成功 enrollment 的时间 |
| `last_seen` | panel | 是 | 否 | 心跳/快照节流持久化；在线状态由它计算 |
| `status` | panel | 是 | 否 | `pending`/`pending_activation`/`active`/`revoked`/`retired` |
| `mode` | panel | 是 | 否 | `native`/`legacy_dual_source`/`migrating`/`client`；只表所有权 |
| `transport` | panel | 是 | 否 | `direct`/`forward`/`tunnel`；只表传输，P6 完整化，缺省 `direct` |
| `labels_json` | enrollment token/管理员 | 是 | 可选（enrollment 请求） | 只做分组/策略，不做授权 |
| `revoked_at` | panel | 是 | 否 | 吊销时间；NULL 表示未吊销 |

**标签/名称的信任边界**：`Hello.Enrollment.requested_name`/`labels` 只是 agent 的请求提示；
panel 以 `node_enrollments.name`/`labels_json`（管理员签发 token 时填写）为准，不能由 agent
自报标签影响分组或策略。`nodes.name` 首次从 token 的 `name` 初始化，之后只由管理员改。

**`name` 与 `hostname` 必须分开**：现有 `attach` 每次 Hello 都用 `hello.Name` 覆盖节点名
（`internal/core/nodehub/roster.go:29`），管理员改的名会被机器名冲掉。目标：

- `Hello.Name` 保留为兼容字段，agent 填 hostname；
- 新 panel 首次 enrollment 后只更新 `hostname`/`os`/`arch`/`agent_version`/`protocol_version`；
- `nodes.name` 只由 panel 管理员改；API 返回两者，UI 显示 `name`，副标题显示 `hostname`。

### 2.3 防止 `node_id` 冒充

panel 的验证顺序固定为“先凭据，后 `node_id`”：

| # | 请求 | panel 检查 | 结果 |
|---|---|---|---|
| 1 | `Authorization: Bearer nct_<epoch>_...` | 哈希命中 `nodes.credential_hash`，或 `node_credentials` 的 `pending`/`retiring` 行 | 进入第 2 步 |
| 2 | `Hello.NodeID` | 必须等于该凭据绑定的 `nodes.node_id` | 不等 → `409 node_id_conflict`，关闭，审计 |
| 3 | `Hello.CredentialEpoch`（可选） | 若携带，必须等于 token 内 epoch；旧 epoch 只在退役窗口内接受 | 过期旧 epoch → `401 credential_rotated` |
| 4 | `nodes.status` | `active`/`pending_activation` 接受；`revoked`/`retired` 拒绝 | `403 node_revoked` |
| 5 | 同一 `node_id` 已有活动会话 | 同一凭据：替换旧 socket；不同凭据：拒绝 | 替换写 `node.session.replaced` 审计；不同凭据 → `409 node_id_conflict` |

**重复 `node_id` 规则**：

| 场景 | 行为 |
|---|---|
| 同一凭据重连（agent 重启/网络抖动） | 接受；关闭旧 socket（沿用 `internal/core/nodehub/roster.go:22-28` 的单写者语义）；审计 `node.session.replaced` |
| 不同凭据、同一 `node_id`，节点 `active` | 拒绝新连接 `node_id_conflict`；旧凭据继续有效 |
| 不同凭据、同一 `node_id`，节点 `revoked`/`retired` | 只有管理员 `replace=true` 重新 enrollment 才接受；旧行保留审计 |
| 两个 agent 克隆了同一 `agent.id` + `node.json` | 都通过凭据校验，后连接替换先连接；记录 `machine_id`/hostname 变化告警；残余风险见 §7 |
| enrollment token 绑定的 `node_id` 与 Hello 不同 | 拒绝 `node_id_conflict`；token 不消费，允许管理员修正后重试 |

---

## 3. Enrollment 流程（推荐带外）

### 3.1 一次性 token

| 属性 | 推荐值 | 说明 |
|---|---|---|
| 格式 | `enr_` + base64url(32 随机字节) | 47 字符；前缀便于识别，不携带权限信息 |
| 熵 | 256 bit | 防暴力/枚举 |
| TTL | 默认 1200 s（20 min）；允许 300–1800 s | 任务建议 15–30 min；默认 20 |
| 次数 | 单次 | `used_at` 非空即 `enrollment_replayed` |
| 绑定 | `node_id` 必填；`name`/`labels` 可选 | v1 只支持绑定 `node_id`；`first_use` 见 §8 Q7 |
| 存储 | 只存 `sha256:<hex>` + 前缀 | 不存明文；不写日志/审计 detail |
| 撤销 | `revoked_at` | 管理员可在使用前撤销 |
| 并发 | 每个 `node_id` 同时最多一个未使用 token | 新 token 使旧 token 失效，或返回冲突 |

**管理员如何拿到 `node_id`**：

1. 远程 `--agent-only`：安装器/`saopanel-agent identity show` 打印 `node_id` + hostname +
   agent 版本（这些都不是 secret）；管理员复制到节点页。
2. 本机/容器：`saopanel node enroll-local` 直接读 `agent.id`，不需要人工复制。
3. 不接受“panel 先随便分配一个 id，agent 再改”的方案；`node_id` 必须来自 agent。

### 3.2 流程

| 步 | 谁 | 动作 | 失败/回滚 |
|---|---|---|---|
| 1 | 管理员 | `POST /api/nodes/enroll`，提交 `node_id`、`name`、`labels`、`ttl_sec`、`replace` | 已存在 active 同 id 且 `replace=false` → `409 node_id_conflict`；`replace=true` 只允许 `revoked`/`pending_activation` 行；参数错 → `422` |
| 2 | panel | 生成 `enr_*`，存哈希/绑定/过期/创建人；返回明文一次 | 不写 `nodes` 行；只写 `node_enrollments`；审计 `node.enrollment.created` |
| 3 | 安装器 | 把 token 写入 `etc/agent/enroll` 0600 root:root；**不打印、不进 argv** | 写失败 → 不启动 agent；保留原 token 文件 |
| 4 | agent | 首次连接：`Authorization: Bearer enr_...`；`Hello` 带 `node_id`、hostname、OS/arch、版本、`features`、可选 `public_key`/`machine_id` | 连接失败按指数退避；token 文件保留 |
| 5 | panel | 哈希查 `node_enrollments`；校验未撤销/未使用/未过期/`node_id` 匹配 | 失败返回 §5.6 错误；不写 `nodes` |
| 6 | panel | 生成节点凭据（`nct_1_...`）并算哈希；事务：标记 token `used_at/used_ip`；插入 `nodes`（`status=pending_activation`，epoch=1，credential_hash/prefix/issued_at=新凭据）；插入 `node_credentials(epoch=1,status=current)`；审计 | 任一步失败整体回滚；token 仍未使用 |
| 7 | panel | `Welcome.enrollment = {status:"enrolled", credential:"nct_1_...", credential_epoch:1}` | 响应丢失：token 已用，节点 `pending_activation`；管理员重新签发（`replace=true`） |
| 8 | agent | 原子写 `etc/agent/node.json`（0600），删除 `etc/agent/enroll`；立即用 `nct_1_...` 重连 | 写盘失败：不删 enroll；重试会 `enrollment_replayed`，需管理员重签 |
| 9 | panel | 校验节点凭据，`status` 从 `pending_activation` → `active`，更新 `last_seen` | 失败按 §5.6；节点保持 pending_activation |
| 10 | panel | 审计 `node.enrollment.activated`；之后正常 Welcome/心跳 | — |

**为什么用 `Authorization` 而不是 `Hello.enrollment_token`**：

- 现有 `/agent` 在 upgrade 前就校验凭据（`internal/core/nodehub/ws.go:19-31`）；
  把 token 放 header 可以保持“先认证、再 upgrade”，不新增未认证的 upgrade 面。
- header 是现有 agent 已使用的通道（`internal/agentcore/link.go:17-20`），不需要新字段；
  token 不进 frame，降低被 frame 日志/调试输出捕获的概率。
- `Hello` 只带 `node_id`/`public_key`/`machine_id`/`features`；`enr_` 与 `nct_` 用前缀区分。

### 3.3 校验顺序（panel 侧）

1. 取 `Authorization`，必须是 `Bearer `；否则 `enrollment_required`/`unauthenticated`。
2. 按前缀分流：`enr_` → enrollment；`nct_` → 节点凭据；其他 → `credential_invalid`。
3. `enr_`：对完整 token 做 SHA-256，查 `node_enrollments.token_hash`（唯一索引）。
4. 检查 `revoked_at IS NULL`、`used_at IS NULL`、`expires_at > now`。
5. upgrade 后读 `Hello`；`Hello.NodeID` 必须等于 enrollment 的 `node_id`。
6. 以上全部通过才进入 §3.2 第 6 步事务；任何失败都不写 `nodes`。
7. `nct_`：解析 epoch，查 `nodes`/`node_credentials`；校验哈希、epoch、status、
   `Hello.NodeID`；再决定接受/替换/拒绝。

**时间**：TTL 用 panel 时间判断；agent 时钟不参与。panel 返回 `server_time`（现有
`Welcome.ServerTime`，`pkg/protocol/protocol.go:83-96`）供 agent 诊断偏差；不自动改时钟。

### 3.4 防 MITM

| 威胁 | 要求 | 落地 |
|---|---|---|
| 明文/降级 | 远程只允许 `wss://`；`ws://` 只允许 loopback | agent 启动时校验 URL；非 loopback + `ws://` 拒绝启动 |
| 伪造 panel | 默认用系统 CA 校验；私有部署可配 `panel_ca` 文件或 SPKI pin；TLS 1.2+ | 禁止 `InsecureSkipVerify`；pin 变更要显式配置 |
| 双向认证 | 可选 mTLS：agent 持客户端证书，panel 校验 CN/SAN 映射到 `node_id` | P5 可选；证书生命周期见 §8 |
| token 泄露 | 只放 `Authorization`；不进 URL/query；不进日志；panel 只存哈希 | 代理/访问日志脱敏 `Authorization`；agent 日志不打印 token |
| 重放 | enrollment token 单次 + 短 TTL + 绑定 `node_id` | `used_at` 原子更新；第二次 `enrollment_replayed` |
| 抢注 | token 绑定 `node_id`；同一 `node_id` active 时拒绝新 enrollment | `node_id_conflict`；管理员 `replace=true` 才可替换 |
| 暴力枚举 | 256-bit token + `/agent` 按 IP/节点限速 | 失败计数；不因未知 token 返回“存在/不存在”的细节 |

### 3.5 重放与抢注

| 场景 | 结果 |
|---|---|
| 同一 token 第二次使用（同 node 或不同 node） | `409 enrollment_replayed`；不写 nodes |
| token 过期 | `401 enrollment_expired`；不写 nodes |
| token 被撤销 | `401 enrollment_invalid`；不写 nodes |
| token 绑定 A，Hello 报 B | `409 node_id_conflict`；token 不消费 |
| 两个 agent 同时用同一 token | 事务/唯一索引只允许一个成功；另一个 `enrollment_replayed` |
| token 已用但节点 `pending_activation`，响应丢失 | 管理员用 `replace=true` 重签；旧 pending 行/凭据被撤销并审计 |
| 攻击者先拿到 token 并抢注 | 绑定 `node_id` 时只能冒充该 id；panel 拒绝重复 active；管理员看到审计后吊销并重签 |

### 3.6 没有 token / 旧全局 token

- **新节点没有 token 不能注册**：`/agent` 返回 `401 enrollment_required`；agent 不生成
  “临时节点”，不自动 trust。
- **旧全局 token 兼容窗口**：
  - P1：`nodes` 表落地，但 `/agent` 仍接受 `state/node.token`；首次 Hello 用
    `upsert nodes(status=active, mode=legacy_dual_source, credential_hash='', epoch=0)`。
  - P5：enrollment 可用；新节点必须 enrollment；旧节点可继续用全局 token，但
    `GET /api/nodes` 以 `mode=legacy_dual_source`/`credential_epoch=0` 标出，UI 持续提示。
  - 截止日：`panel_settings.legacy_global_token_until`（建议 P5 后 30 天）。到期后
    全局 token 只允许 loopback（本机/容器 agent），远程一律 `enrollment_required`。
  - P6：删除 `state/node.token`、`nodehub.Options.Token`、`config.Token`、
    `-token`/`-token-file`；旧 agent 无法连接。关闭前必须确认所有节点已 enrollment。
- **全局 token 泄露的应急**：立即把 `legacy_global_token_until` 设为 now，吊销所有
  `legacy_dual_source` 行，强制逐节点 enrollment；不要只“换一个全局 token”继续共享。

### 3.7 离线/重装

| 场景 | 处理 |
|---|---|
| agent 离线，panel 重启 | `nodes` 行保留；`last_seen` 旧值；`presence=offline`；agent 回来用原凭据重连 |
| agent 数据目录丢失 | `agent.id` 重新生成 → 新 `node_id`；旧行保留 `offline`/`revoked`；新 enrollment 建新行；**不静默复用旧行** |
| 整机重装但保留 `agent.id`/`node.json` | 可继续用原凭据；但建议管理员轮换一次（新机器/新系统镜像视为凭据可能泄露） |
| 旧节点记录清理 | 管理员显式 `DELETE /api/nodes/{id}`（软删/retired）；不自动删除，避免把“离线”误判成“换机” |
| 节点迁移到新主机 | 复制 `agent.id` + `node.json` 并重新 enrollment（`replace=true`）；旧主机上的 agent 必须先停/吊销，避免克隆同时在线 |

---

## 4. 凭据轮换与吊销

### 4.1 节点凭据格式

**推荐：静态随机 token + 可选 mTLS。**

| 方案 | 优点 | 缺点 | 结论 |
|---|---|---|---|
| **静态随机 token** `nct_<epoch>_<base64url(32B)>` | 改动最小；沿用 `/agent` 的 `Authorization`；panel 只存哈希；实现/排障简单 | bearer secret；被偷后可冒充该节点；依赖 TLS 防窃听 | **推荐 v1** |
| 客户端证书 / mTLS | 私钥不出 agent；可绑定 CN/SAN；防 bearer 重放 | PKI/签发/轮换/过期/容器挂载复杂；仍要应用层授权 | **可选第二因子**（P5+） |
| 公钥签名 / challenge-response | 无共享 secret；panel 只存公钥；可证明私钥持有 | 需要 nonce/challenge 帧、时钟/重放处理；WSS 头签名改造大 | 后续选项，不进 v1 |

**格式细节**：

```text
nct_<epoch>_<base64url(32 random bytes)>
例：nct_3_7fJ...（epoch=3）
```

- `epoch` 十进制、从 1 开始、单调递增；token 内 epoch 必须等于 panel 行上的 epoch
  （退役窗口内的旧 epoch 例外）。
- 哈希：`sha256:<64 hex>`，对**完整 token 字符串**计算；高熵随机值不需要 bcrypt/argon2。
- 比较：先按哈希索引查行，再用 `subtle.ConstantTimeCompare` 比较哈希；不要逐字符比较。
- 存储：panel `nodes.credential_hash` + `node_credentials` 历史；agent `node.json` 明文 0600。
- 展示：API 只返回 `credential_prefix`（如 `nct_3_7fJ`）和 `credential_epoch`，永不返回哈希/明文。

### 4.2 panel 侧表

`nodes` 至少包含任务要求的列；下面是建议的完整 DDL（SQLite，文本时间统一 RFC3339 UTC）：

```sql
CREATE TABLE IF NOT EXISTS nodes (
    node_id             TEXT PRIMARY KEY,
    name                TEXT NOT NULL,
    hostname            TEXT NOT NULL DEFAULT '',
    status              TEXT NOT NULL DEFAULT 'pending', -- pending|pending_activation|active|revoked|retired
    mode                TEXT NOT NULL DEFAULT 'native',  -- native|legacy_dual_source|migrating|client
    transport           TEXT NOT NULL DEFAULT 'direct',  -- direct|forward|tunnel；只表传输
    os                  TEXT NOT NULL DEFAULT '',
    arch                TEXT NOT NULL DEFAULT '',
    agent_version       TEXT NOT NULL DEFAULT '',
    protocol_version    INTEGER NOT NULL DEFAULT 0,
    credential_hash     TEXT NOT NULL DEFAULT '',        -- sha256:<hex>，空=legacy 未 enrollment
    credential_prefix   TEXT NOT NULL DEFAULT '',
    credential_epoch    INTEGER NOT NULL DEFAULT 0,
    credential_issued_at TEXT,
    enrolled_at         TEXT,
    last_seen           TEXT,
    last_seen_ip        TEXT NOT NULL DEFAULT '',
    revoked_at          TEXT,
    labels_json         TEXT NOT NULL DEFAULT '{}',
    created_at          TEXT NOT NULL,
    updated_at          TEXT NOT NULL
);

CREATE UNIQUE INDEX IF NOT EXISTS nodes_credential_hash
    ON nodes(credential_hash) WHERE credential_hash <> '';
CREATE INDEX IF NOT EXISTS nodes_status ON nodes(status);
```

`status` 取值：

| 值 | 含义 | 是否接受 `/agent` |
|---|---|---|
| `pending` | 管理员预留/尚未签发凭据（可选，默认不建行） | 否 |
| `pending_activation` | enrollment 已消费、凭据已签发，等待首次凭据重连 | 是（接受后提升为 `active`） |
| `active` | 正常在线/离线节点 | 是 |
| `revoked` | 已吊销，保留行/审计 | 否 |
| `retired` | 软删除，保留审计 | 否 |

```sql
-- 一个节点多代凭据：当前 + 退役窗口 + 吊销历史
CREATE TABLE IF NOT EXISTS node_credentials (
    node_id         TEXT NOT NULL,
    epoch           INTEGER NOT NULL,
    credential_hash TEXT NOT NULL,
    status          TEXT NOT NULL DEFAULT 'current', -- current|pending|retiring|revoked
    issued_at       TEXT NOT NULL,
    not_after       TEXT,              -- pending：等待推送截止；retiring：旧 token 可用截止；current 为 NULL
    revoked_at      TEXT,
    PRIMARY KEY (node_id, epoch)
);
CREATE UNIQUE INDEX IF NOT EXISTS node_credentials_hash
    ON node_credentials(credential_hash);
```

```sql
-- 一次性 enrollment token；panel 只存哈希
CREATE TABLE IF NOT EXISTS node_enrollments (
    id           TEXT PRIMARY KEY,     -- ne_<random>，不是 token
    token_hash   TEXT NOT NULL UNIQUE, -- sha256:<hex>
    token_prefix TEXT NOT NULL,
    node_id      TEXT NOT NULL,
    name         TEXT NOT NULL DEFAULT '',
    labels_json  TEXT NOT NULL DEFAULT '{}',
    created_by   TEXT NOT NULL,
    created_at   TEXT NOT NULL,
    expires_at   TEXT NOT NULL,
    used_at      TEXT,
    used_ip      TEXT NOT NULL DEFAULT '',
    revoked_at   TEXT
);
CREATE INDEX IF NOT EXISTS node_enrollments_node
    ON node_enrollments(node_id, used_at);
```

> 迁移编号按 `docs/design/agent-data-ownership.md:726-727`：`0041` 建 `nodes` +
> `panel_settings`；本文的 `node_enrollments`/`node_credentials` 优先同批 `0041`，否则用
> 下一个未占用编号；`0042` 已被 `panel_audit_index` 预留（`docs/design/agent-data-ownership.md:727`），
> **不要插队**。`nodes` 的 owner 是 panel，不进 agent 库。

### 4.3 轮换状态机

| 状态 | `nodes.credential_hash` | `node_credentials` | 接受哪些 token |
|---|---|---|---|
| `active` | 当前哈希 | `current` + 可能的 `retiring` | 当前；退役窗口内的旧 epoch |
| `rotating` | 当前哈希 | `current` + `pending`（新 epoch） | 当前 + pending；退役窗口 |
| `revoked` | 清空 | 全部 `revoked_at` | 无 |
| `retired` | 清空 | 全部 `revoked_at` | 无 |

**在线轮换（推荐 v1）**：

| 步 | 动作 | 失败处理 |
|---|---|---|
| 1 | 管理员 `POST /api/nodes/{id}/rotate` | 节点离线 → `409 node_offline`；已有未过期的 pending → `409 rotation_in_progress`（过期 pending 可清理后重试）；已吊销 → `403 node_revoked` |
| 2 | panel 生成新 token（epoch+1），写 `node_credentials(epoch=new, status='pending', not_after=now+10min)`；`nodes.credential_hash` 仍是当前 | 写库失败 → 不推送，保持 active |
| 3 | panel 在现有 WSS 推送 `credential.rotate {epoch, credential}` | 推送失败 → 旧 token 继续有效；pending 过期后清理 |
| 4 | agent 原子写 `node.json` 的 `pending` 条目，回 `credential.rotate_ack {epoch}`，然后主动关闭并用 pending 重连；current 保留作 fallback | 写盘失败 → 不 ack；继续用旧 token；管理员重试 |
| 5 | panel 收到 ack 或看到 agent 用 pending token 重连 → 提升：新行 `status='current'`、`not_after=NULL`；旧行 `status='retiring'`、`not_after=now+overlap`（建议 10 min）；`nodes.credential_hash`/`credential_epoch` 更新为 new | 提升失败 → pending 仍可识别；旧 token 继续用 |
| 6 | panel 关闭当前 socket；agent 已用 pending 重连（若仍用 current，overlap 内可用，之后 `credential_rotated`） | 重连失败 → 旧 token 在 overlap 内仍可用；超时后需管理员处理 |
| 7 | 审计 `node.credential.rotated`（旧/新 epoch、actor、request_id） | — |

**为什么需要 pending/overlap**：

- 避免“先删旧 token 再发新 token”造成节点掉线；旧 epoch 在 `not_after` 前仍可验。
- ack 丢失/panel 重启不会锁死：pending 哈希已持久化，agent 用新 token 重连即可提升；
  agent 若仍用旧 token，旧 token 在 overlap 内有效，pending 过期后清理。
- `credential_epoch` 防止旧 token 复活：token 内 epoch < 当前且不在退役窗口 → `credential_rotated`；
  DB 回滚场景见 §7/§8。
- `retiring` 行至少保留 30 天（或审计保留期），过期后仍返回 `credential_rotated`；
  清理任务只删 `revoked`/`retired` 且超过保留期的行，不能把“过期”变成“未知 token”。

**离线轮换**：v1 不支持。节点离线时只能 `revoke` + 重新 enrollment；不要为了离线轮换
把新 token 明文存 panel DB。

**过期 pending 清理**：`status='pending'` 且 `not_after <= now` 的行先标为
`status='revoked'`/`revoked_at`，再生成下一个 epoch；不能直接复用同一 epoch，
否则 `(node_id, epoch)` 主键冲突。

### 4.4 吊销

| 操作 | 语义 | 副作用 |
|---|---|---|
| `POST /api/nodes/{id}/revoke` | 吊销节点链路凭据，保留行/审计/数据 | `status=revoked`、`revoked_at`、`credential_epoch++`、所有 `node_credentials.revoked_at`、关闭 WSS（close 4403 `node_revoked`）；审计 `node.revoked` |
| `DELETE /api/nodes/{id}` | 软删除/退役；必须 `?confirm=<node_id>` | 先执行 revoke，再 `status=retired`；不删除 agent 数据、job、审计；home node 需先改 |
| 硬删除（CLI，另行设计） | 仅清理 panel 行 | 保留审计；不触碰节点；需保留期/双人确认 |

**Agent 侧行为**：

- 收到 close 4403 / `node_revoked`：停止重连，记录一次本地审计/日志，进入 `revoked` 状态；
  不自动删除 `node.json`（便于管理员取证/恢复），但不再发送心跳。
- 收到 401 `credential_rotated`/`credential_invalid`：指数退避；若持续失败，停止并提示
  重新 enrollment；不要用旧全局 token 自动回退（除非仍在兼容窗口且明确配置）。
- 吊销不影响节点上的站点/应用/数据库/文件；重新 enrollment 同一 `node_id` 后可继续管理。

**Panel 审计事件**（写入现有 `audit_logs`，`migrations/0033_audit_logs.sql:1-15`）：

| event | 关键 detail（不含 secret） |
|---|---|
| `node.enrollment.created` | enrollment_id、node_id、created_by、expires_at |
| `node.enrollment.consumed` | enrollment_id、node_id、remote_ip |
| `node.enrollment.activated` | node_id、epoch |
| `node.enrollment.failed` | reason_code、node_id（若有）、remote_ip |
| `node.enrollment.local` | node_id、created_by=local-root、remote=loopback |
| `node.credential.rotated` | node_id、old_epoch、new_epoch、actor |
| `node.revoked` | node_id、actor、reason、cancel_jobs |
| `node.retired` | node_id、actor、reason |
| `node.session.replaced` | node_id、remote_ip、old_remote_ip |
| `node.id_conflict` | claimed_node_id、credential_prefix、remote_ip |

### 4.5 agent 侧存储

| 文件 | 内容 | 权限 | 生命周期 |
|---|---|---|---|
| `etc/agent/agent.id` | `node_id`（hex + 换行） | 0600 root:root；目录 0700 | 永久；丢失=新身份 |
| `etc/agent/node.json` | `node_id` + 每个 panel 的 `{panel_id,url,token,epoch,issued_at}` | 0600 root:root | 永久；原子写 |
| `etc/agent/enroll` | 一次性 `enr_*` | 0600 root:root | 成功 enrollment 后删除；失败保留 |
| `etc/agent/token`（旧） | 全局 token | 0600 root:root | 仅兼容窗口；P6 删除 |

**启动优先级**（避免“有凭据又重复 enrollment”）：

| 优先级 | 条件 | 行为 |
|---|---|---|
| 1 | `node.json` 有效且 `node_id` == `agent.id` | 用对应 panel 的 `nct_*` 连接；`enroll` 文件保留但不自动消费 |
| 2 | `node.json` 不存在/无可用凭据，且 `etc/agent/enroll` 存在 | 走 enrollment；成功后写 `node.json`，删除 `enroll` |
| 3 | 仅 `etc/agent/token` 存在 | 兼容窗口内走 legacy 全局 token；P5 后提示 enrollment |
| 4 | 都没有 | `enrollment_required`；指数退避，不自动生成临时节点 |

- `node.json` 有效时优先用它，避免“enroll 已消费但文件未删”导致 `enrollment_replayed` 死循环。
- 管理员要强制重新 enrollment：先停 agent，删除/移走 `node.json`，再放 `enroll`；或使用
  显式 `saopanel-agent enroll --force`（P5 定义），不能靠“文件存在”隐式覆盖。
- `node.json` 存在但 `node_id` 不匹配：fail closed（`identity_mismatch`），不要用 `enroll`
  静默覆盖；管理员先确认身份。

```json
{
  "version": 1,
  "node_id": "8f3c...",
  "credentials": [
    {
      "panel_id": "panel-a",
      "url": "wss://panel-a.example/agent",
      "token": "nct_3_...",
      "epoch": 3,
      "state": "current",
      "issued_at": "2026-12-04T04:00:00Z"
    },
    {
      "panel_id": "panel-a",
      "url": "wss://panel-a.example/agent",
      "token": "nct_4_...",
      "epoch": 4,
      "state": "pending",
      "issued_at": "2026-12-04T05:00:00Z"
    }
  ]
}
```

- 轮换期间同一 panel 允许 `current` + `pending` 两条；收到 `credential.rotate` 先写 pending，
  发送 `rotate_ack` 并收到 `Welcome` 后把 pending 提升为 current，并删除旧 current 或保留到
  overlap 结束。启动时优先 current；current 被 401/close 拒绝且 pending 存在时尝试 pending。
- v1 单 panel 可用固定 `panel_id=default`；P6 多 panel 时由 panel 分配稳定 id（建议等于
  panel 的 `client_id`），agent 按 `panel_id` 选择凭据，不能只按 URL 猜。

- **不把 token 放 argv/env/config 明文**：`-token`（dev only，`cmd/agent/token_dev.go`）、
  `-token-file`、`config.Token` 都进入废弃流程；新代码只读 `node.json`/`enroll`。
- 启动时检查权限：`perm&0077 != 0` 拒绝启动（沿用 `cmd/agent/main.go:190-195` 的做法）。
- 原子写：同目录临时文件 0600 → `fsync` → `rename` → `fsync(dir)`；崩溃不能留下半个 JSON。
- 日志只打印 `panel_id`、`epoch`、`credential_prefix`；永不打印 token/哈希。
- `Welcome.enrollment.credential`/`credential.rotate` 帧不得进访问日志或调试日志；
  需要排障时只记录 `credential_prefix`/`epoch`。

### 4.6 面板客户端 JWT（只做边界）

| 项 | 节点链路凭据 | 面板客户端 JWT |
|---|---|---|
| 签发者 | panel | panel 自己（每个 panel 一把 Ed25519 key） |
| 验证者 | panel | agent |
| 传输 | `/agent` WSS `Authorization` | `/v1` HTTP `Authorization` |
| 证明 | 节点身份 | `client_id` + scope + `aud=agent:<node_id>` |
| 存储 | panel 哈希；agent 明文 | panel 存私钥 + `panel_client_keys.public_key`；agent 存 `client_keys`（P1 为 `etc/agent/client_keys.json` 0600） |
| 轮换 | epoch + pending/overlap | `kid` 重叠；旧 key 保留到旧 token 过期 |
| 吊销 | `nodes.status=revoked` | agent 侧 `client_keys.enabled=0`/删除 key |

- Panel 侧 `panel_client_keys` **以 `docs/design/agent-data-ownership.md` §2.9 为准**：
  `client_id` TEXT **PK**、`name`、`kind`（`panel`/`app`/`cli`）、`kid`、
  `public_key`（Ed25519 raw / base64；不另设 `credential_digest`，二选一统一为
  `public_key`）、`scopes_json`、`node_ids_json`（空=全部节点）、`enabled`、
  `key_epoch` INTEGER、`created_at`、`revoked_at`、`last_used_at`。P1 定列、P6 启用。
- Agent 的 `client_keys`：**P1 用 `etc/agent/client_keys.json`（0600）配置文件，不建表**；
  P6 如需多客户端再评估入库（届时按 ownership 表清单新增，不在 P1 凭空建表）。
  文件内容是上述公钥的信任副本，至少：`client_id`、`kind`、`kid`、`public_key`、
  `scopes_json`、`node_ids_json`（空=全部）、`enabled`、`created_at`、`revoked_at`。
  未注册 `kid` → `401 unknown_issuer`（`docs/design/agent-api.md` §3.5）。
- 第三方 app：panel 用自己的 key 签发 `client_id=app:<id>` 的短时 JWT；agent 只认 panel
  这个 issuer。app 不接触节点凭据，也不接触 panel 私钥。
- `local-admin` scope 只允许 agent 本地 break-glass token；panel JWT 带它一律拒绝
  （`docs/design/agent-api.md` §3.3）。节点凭据不是 JWT，不能用于 `/v1`。

---

## 5. 协议/API

### 5.1 `Hello` / `Welcome` 变更

| 结构 | 字段 | 类型 | 阶段 | 说明 |
|---|---|---|---|---|
| `Hello` | `Protocol` | int | 现有 | `protocol.Version`；见 §5.2 |
| `Hello` | `NodeID` | string | 现有 | agent 自报；panel 必须与凭据绑定值比对 |
| `Hello` | `Name` | string | 现有 | 兼容字段；agent 填 hostname；新 panel enrollment 后不覆盖 `nodes.name` |
| `Hello` | `Hostname` | string | 新增 | `os.Hostname()`；每次更新 |
| `Hello` | `OS` / `Arch` / `AgentVersion` / `StartedAt` | 现有 | 现有 | 不变 |
| `Hello` | `Features` | []string | 新增 | 如 `["enrollment.v1","node-credential.v1"]`；旧 panel 忽略 |
| `Hello` | `CredentialEpoch` | uint64 | 新增 | 0=legacy 全局 token；>=1=节点凭据 epoch |
| `Hello` | `Enrollment` | object | 新增，可空 | `{public_key?, requested_name?, labels?, machine_id?}`；只在 `enr_` 连接时出现 |
| `Hello` | `EnrollmentToken` | — | **不加** | token 只放 `Authorization`；避免 frame/日志重复 secret |
| `Welcome` | `NodeID` / `ServerTime` / `HeartbeatSec` / `SampleSec` | 现有 | 现有 | 不变 |
| `Welcome` | `Features` | []string | 新增 | panel 支持的 feature；旧 agent 忽略 |
| `Welcome` | `CredentialEpoch` | uint64 | 新增 | 当前 epoch；agent 可校验 |
| `Welcome` | `Enrollment` | object | 新增，可空 | `{status, credential?, credential_epoch?, expires_at?}`；`credential` 只出现一次 |

**帧类型新增**（`pkg/protocol/protocol.go` 的 `Frame` 增加可选字段；未知类型旧端忽略）：

| type | 方向 | 载荷 | 用途 |
|---|---|---|---|
| `credential.rotate` | panel → agent | `{epoch, credential}` | 在线轮换推送新 token |
| `credential.rotate_ack` | agent → panel | `{epoch, ok, error?}` | agent 已落盘/失败 |
| `node.revoked` | panel → agent（也可用 close frame） | `{reason}` | 吊销通知；建议同时用 close 4403 |

**兼容**：`Frame` 已有 `Raw`/未知 type 忽略语义（`pkg/protocol/protocol.go:9-10`、`:24-60`）；
新增字段对旧端是未知 JSON 字段，按 Go `encoding/json` 默认忽略。不要复用已有字段名表达新语义。

### 5.2 是否升 `protocol.Version`

**P1/P5：不升，保持 `Version = 1`。** 理由：

- 新增 `Hostname`/`Features`/`CredentialEpoch`/`Enrollment` 是纯增量；旧端忽略未知字段。
- 当前 `internal/core/nodehub/ws.go:82-87` 对 `hello.Protocol != protocol.Version` 直接拒绝；一旦升 2，旧 agent
  全部掉线，和“双读窗口”冲突。
- enrollment 是**认证策略**变化，不是帧形状破坏；用 `features`/配置门控，不用版本号硬切。

**P6：可以升 2，但 panel 仍接受 1 的 legacy 模式。** 触发条件（满足任一）：

1. 删除 `state/node.token`/`Options.Token`，旧 agent 不再被支持；
2. `Hello.Name` 语义改变（不再作为 hostname）或删除；
3. `Welcome` 的必填字段/帧结构发生破坏性变化。

升级时：`Hello.Protocol` 仍保留；panel 对 1 只开 `legacy_global_token` 路径，对 2 要求
`features` 含 `enrollment.v1`；`agent-api.md` 的 `protocol_version` 继续映射
`protocol.Version`（`docs/design/agent-api.md:120`、`:1963`）。

### 5.3 Panel 管理端点（不是 agent API）

| 方法/路径 | 鉴权 | 请求 | 响应 | 错误 | 审计 |
|---|---|---|---|---|---|
| `GET /api/nodes` | panel 登录 + 读权限 | — | `{nodes:[...],count,offline_after_sec}`；每项含 `node_id,name,hostname,status,presence,mode,transport,os,arch,agent_version,protocol_version,credential_prefix,credential_epoch,enrolled_at,last_seen,revoked_at,labels` | `503` hub 未接 | 读不审计 |
| `POST /api/nodes/enroll` | admin + CSRF | `{node_id,name?,labels?,ttl_sec?,replace?}` | `201 {enrollment_id,token,node_id,expires_at}`；token 只返回一次，`Cache-Control: no-store` | `409 node_id_conflict`、`422 args_invalid` | `node.enrollment.created` |
| `POST /api/nodes/{id}/rotate` | admin + CSRF | `{reason?}` | `202 {node_id,epoch,status:"pending",expires_at}` | `409 node_offline`、`409 rotation_in_progress`、`403 node_revoked` | `node.credential.rotated`（完成时） |
| `POST /api/nodes/{id}/revoke` | admin + CSRF | `{reason,cancel_jobs?}` | `200 {node_id,status:"revoked",revoked_at,epoch}` | `404 node_not_found`、`409 already_revoked` | `node.revoked` |
| `DELETE /api/nodes/{id}?confirm={id}` | admin + CSRF | — | `200 {node_id,status:"retired"}` | `400 confirm_required`、`409 node_is_home` | `node.revoked` + `node.retired` |

- 这些端点只操作 panel DB/roster，**不是 agent `/v1` 端点**；不要把它们写进 OpenAPI 的
  agent API 路径。
- `GET /api/nodes` 不返回 `credential_hash`/token；只返回前缀和 epoch。
- `POST /api/nodes/enroll` 不创建 `nodes` 行（只建 `node_enrollments`）；成功 Hello 后才写
  `nodes`，满足“enrollment 失败不写 nodes”。
- `DELETE` 不卸载 agent、不删节点数据；只让 panel 忘记/吊销该节点。

### 5.4 Agent API 的分离

| 检查 | `/agent` WSS | `/v1` HTTP |
|---|---|---|
| 凭据 | `nct_*` 节点链路凭据 | Ed25519 JWT（panel/app 签发） |
| 验证者 | panel | agent |
| 失败码 | `enrollment_*`/`node_*`/`credential_*` | `unauthenticated`/`token_*`/`unknown_issuer`/`node_mismatch`/`scope_denied` |
| `node_id` | 必须等于凭据绑定值 | `aud=agent:<node_id>` 且 `node_id` claim 等于本机 |
| 轮换 | epoch/pending/overlap | `kid` 重叠 |
| 吊销 | `nodes.status=revoked` | agent `client_keys` 删除/禁用 |

- Agent 不信任未注册 panel 公钥；panel 也不信任 agent 自报的 `node_id` 作为身份（只作为
  被凭据绑定的断言）。
- 第三方 app 用 panel 签发的 JWT 调 `/v1`；agent 看到的是 panel 的 `client_id`/issuer，
  不是节点凭据。

### 5.5 错误码

| code | HTTP | WSS close | 含义 | 可重试 |
|---|---|---|---|---|
| `enrollment_required` | 401 | 4401 | 没有节点凭据，也没有 enrollment token | 否，先 enrollment |
| `enrollment_invalid` | 401 | 4401 | token 格式错/未知/已撤销/绑定不符（不泄露细节） | 否 |
| `enrollment_expired` | 401 | 4401 | token 哈希命中但已过期 | 是，换新 token |
| `enrollment_replayed` | 409 | 4409 | token 已被使用 | 否，换新 token |
| `node_id_conflict` | 409 | 4409 | `Hello.NodeID` 与凭据/enrollment 绑定不符；或重复 active id | 否 |
| `node_revoked` | 403 | 4403 | 节点已吊销/退役 | 否，需管理员 |
| `credential_rotated` | 401 | 4401 | 旧 epoch 已过退役窗口 | 是，用新 token |
| `credential_invalid` | 401 | 4401 | 哈希不匹配/未知（补充码，便于排障） | 是（有限） |
| `node_offline` | 409 | — | 管理端点：节点不在线，不能 rotate | 是，等上线 |
| `rotation_in_progress` | 409 | — | 已有 pending 轮换 | 是，等完成/过期 |
| `protocol_mismatch` | 400 | 4400 | 协议版本不接受（现有行为，`internal/core/nodehub/ws.go:82-87`） | 否，升级 |
| `identity_mismatch` | — | — | agent 本地：`agent.id` 与 `node.json` 不一致 | 否，管理员处理 |

- 预升级错误体沿用统一信封：`{ok:false,error:{code,message,request_id}}`。现有 `/agent`
  写的是 `error.msg`（`internal/core/nodehub/ws.go:29`）；新代码用 `message`，BFF 兼容旧字段。
- 未知 token 统一 `enrollment_invalid`，不区分“不存在/哈希不匹配”；只有哈希命中才返回
  `expired`/`replayed`，避免枚举。
- 所有失败写 panel 审计（`node.enrollment.failed`/`node.id_conflict`），detail 不含 token/哈希全文。

---

## 6. 迁移

### 6.1 当前事实

| 事实 | 证据 |
|---|---|
| panel 启动时生成/读取一个全局 token | `internal/core/nodehub/token.go:20-44`；`cmd/saopanel/serve.go:179` |
| agent 从 `etc/agent/token` 读 token | `internal/paths/paths.go:132`；`cmd/agent/main.go:185-221` |
| 安装器把 panel 的 `state/node.token` 复制给 agent | `deploy/install.sh:2337-2373` |
| agent-only 安装等待 token | `deploy/install.sh:2654-2697`（`:2687-2695` 提示复制 token） |
| 容器 entrypoint 等 `state/node.token` 后启动 agent | `deploy/entrypoint.sh:20`、`:137-150` |
| `/agent` 只校验全局 token | `internal/core/nodehub/ws.go:160-167` |
| `Hello.NodeID` 由 agent 自报 | `pkg/protocol/protocol.go:71-81`；`internal/agentcore/link.go:54-63` |
| roster 只在内存，无 `nodes` 表 | `internal/core/nodehub/roster.go:15`；`migrations/0001_init.sql:4-8` |
| `nodes` 表设计已登记 | `docs/design/agent-data-ownership.md:430`、`:440-460` |

### 6.2 阶段

| 阶段 | 交付 | 不做什么 | 退出条件 |
|---|---|---|---|
| **P1** | `0041_nodes.sql`（`nodes` + `panel_settings`；可同批 `node_enrollments`/`node_credentials`）；`nodehub` 在 Hello 时 upsert `nodes`；`GET /api/nodes` 读 DB + 实时 presence；`last_seen` 节流持久化；`mode=legacy_dual_source`、`credential_hash=''`、`epoch=0` | 不强制 enrollment；不轮换/吊销；不改 install/entrypoint | panel 重启不丢节点；同 `node_id` 只一行；全局 token 仍可用；`nodes` 行有 `enrolled_at/last_seen/status` |
| **P5** | `POST /api/nodes/enroll`、`rotate`、`revoke`、`DELETE`；agent `enroll`/`node.json`/凭据认证；install.sh/entrypoint 改造；`legacy_global_token_until`；全局 token 退役 | 不做多 panel 客户端 key/JWT（P6）；不做 direct/forward 完整化 | 新节点无 token 不能注册；首次/重复/过期/错 id/轮换/吊销/重装全部通过；全局 token 到期后远程拒绝 |
| **P6** | 多 panel 客户端：每个 panel 自己的 Ed25519 key、agent `client_keys`、第三方 app token；每 panel 自己的节点凭据；direct/forward/tunnel | 不再改 enrollment 基本流程 | A/B 两 panel 各自连接/各自凭据；A 的节点凭据在 B 无效；app token 不越权 |
| **P7** | 安全测试/浸泡/时钟偏差/DB 恢复演练 | — | §7 验收全过；无 token 进日志/argv/URL |

### 6.3 双读算法

`/agent` 认证按以下顺序（伪代码，不是实现）：

```text
auth = Authorization bearer
if auth starts "enr_":
    row = enrollments.by_hash(sha256(auth))
    if row == nil: reject enrollment_invalid
    if row.revoked_at != nil: reject enrollment_invalid
    if row.used_at != nil: reject enrollment_replayed
    if row.expires_at <= now: reject enrollment_expired
    hello = read_hello_after_upgrade()
    if hello.NodeID != row.node_id: reject node_id_conflict
    return enroll(row, hello)          // 事务；写 nodes(pending_activation)+credentials
if auth starts "nct_":
    epoch = parse_epoch(auth)
    row = nodes.by_credential_hash(sha256(auth))
    hist = nil
    if row == nil:
        hist = node_credentials.by_hash(sha256(auth))
        if hist == nil: reject credential_invalid
        if hist.status == 'revoked' || hist.revoked_at != nil: reject node_revoked
        if hist.status == 'pending':
            if hist.not_after == nil || hist.not_after <= now: reject credential_invalid
        elif hist.status == 'retiring':
            if hist.not_after == nil || hist.not_after <= now: reject credential_rotated
        else:
            reject credential_invalid
        row = nodes.by_id(hist.node_id)
    if row == nil: reject credential_invalid
    if row.status in ("revoked","retired"): reject node_revoked
    if epoch != row.credential_epoch:
        if hist == nil || epoch != hist.epoch: reject credential_rotated
        // hist 是 pending/retiring 的旧/新代；pending 在下面提升，retiring 已在上面的窗口检查
    hello = read_hello_after_upgrade()
    if hello.NodeID != row.node_id: reject node_id_conflict
    return accept_or_promote(row, hist, hello)
if auth == legacy_global_token && compat_window_open:
    hello = read_hello_after_upgrade()
    return legacy_upsert(hello)           // mode=legacy_dual_source; epoch=0
reject enrollment_required
```

**`legacy_upsert` 规则**：

- 按 `Hello.NodeID` upsert；已存在则更新 hostname/os/arch/version/protocol/last_seen，
  不改 `name`/labels/status（`revoked`/`retired` → 拒绝）。
- 新行：`status=active`、`mode=legacy_dual_source`、`enrolled_at=now`、
  `credential_hash=''`、`credential_epoch=0`、`labels_json='{}'`。
- 同一 `node_id` 不同来源同时连接：沿用现有“后连接替换旧 socket”，审计
  `node.session.replaced`；这是迁移期已知弱点，P5 后必须 enrollment。

### 6.4 全局 token 时间线

| 时间点 | panel | agent | 结果 |
|---|---|---|---|
| T0（P1） | 生成 `state/node.token`；接受全局 token；写 `nodes` | 读 `etc/agent/token` | 兼容，节点持久化 |
| T1（P5 开始） | enrollment 可用；新节点必须 token；旧节点标 legacy | 升级后支持 `enroll`/`node.json`；旧 agent 仍用全局 token | 双读 |
| T2（P5 + 30 天） | 全局 token 只允许 loopback + legacy 行；远程拒绝 | 未 enrollment 的远程节点 `enrollment_required` | 强制迁移 |
| T3（P6） | 删除 `state/node.token`/`Options.Token`/`config.Token` | 删除 `etc/agent/token`/`-token-file` | 只接受 per-node 凭据 |
| 应急 | 设 `legacy_global_token_until=now`；吊销所有 legacy 行 | 收到 `node_revoked`/`enrollment_required` | 全局 token 泄露止损 |

**关闭前检查清单**：

- [ ] `SELECT count(*) FROM nodes WHERE status='active' AND credential_hash=''` = 0；
- [ ] 所有远程 agent 版本 >= 支持 enrollment 的版本；
- [ ] `state/node.token` 不再被任何 unit/脚本引用（`grep` install/entrypoint/unit）；
- [ ] 回滚窗口已过；旧 panel/agent 二进制不再需要全局 token；
- [ ] 审计保留 `node.enrollment.*`/`node.revoked`。

### 6.5 install.sh / 容器

| 现状 | 目标 | 注意 |
|---|---|---|
| `AGENT_TOKEN=$AGENT_ETC_DIR/token`（`deploy/install.sh:646`） | `AGENT_ENROLL=$AGENT_ETC_DIR/enroll`、`AGENT_NODE=$AGENT_ETC_DIR/node.json` | 旧 `token` 保留到 P6 |
| `panel_token_file`/`wire_agent` 复制 token（`:2337-2373`） | 本机：`saopanel node enroll-local` 生成 enrollment 并写 `enroll`；不再复制 token | CLI 以 root 运行，读 `agent.id`，只写 0600 |
| `install_agent_only` 提示复制 token（`:2654-2697`） | `--enroll-token-file <path>`（0600）；无 token 时打印 `node_id`/hostname 并等待管理员 | **不要**加 `--enroll-token <value>`（argv 泄露）；支持 stdin 可选 |
| `agent_unit` ExecStart `-token-file`（`:1867`） | `-config` only；agent 读 `node.json`/`enroll` | 旧 unit 升级时保留 `-token-file` 兼容一版 |
| `write_agent_config` 注释 token（`:1746-1747`） | 改为 `node.json`/`enroll` 说明 | 不写 secret 到 YAML |
| `entrypoint.sh` 等 `state/node.token`（`:137-150`） | 启动前跑 `saopanel node enroll-local`；再起 panel/agent | 见下 |
| `config.example.yaml` token 注释（`deploy/config.example.yaml:34`、`:90`） | 标 deprecated；P6 删除 | 不再引导用户手填 token |
| `cmd/agent` `-token-file`/`-token`（`:99`、`:185-221`） | 隐藏/废弃；dev `-token` 仅测试；生产拒绝 argv token | 保留一版用于回滚 |

**容器自动 enrollment（推荐）**：

```text
entrypoint (root)
  1. ensure etc/agent/agent.id (0600)          # saopanel-agent identity ensure
  2. saopanel node enroll-local \
       --data-dir "$ROOT" --agent-dir "$ROOT/etc/agent" --name "$(hostname)"
     # 打开 panel DB，插入 node_enrollments（绑定 agent.id），写 etc/agent/enroll 0600
  3. start panel (saopanel serve ...)
  4. start agent (saopanel-agent -config ...)
     # agent 读 enroll → Hello → 写 node.json → 删 enroll
  5. healthcheck: /api/health nodes_online >= 1
```

- `node enroll-local` 只允许 root、只允许本机路径；拒绝远程 URL；写审计
  `node.enrollment.local`；不打印 token。
- 如果 panel DB 尚未迁移，CLI 先 `store.Open` 应用迁移；panel 随后启动看到同一 DB。
- `SAOPANEL_AGENT=off` 时跳过 1–2/4，不创建 enrollment。
- 不要把 enrollment token 写进 compose 环境变量/镜像层；容器内文件 0600，volume 持久化。

### 6.6 回滚

| 失败点 | 回滚 | 数据/审计 |
|---|---|---|
| `POST /api/nodes/enroll` 参数/冲突 | 不写 `nodes`；只留失败审计 | token 未使用，可重试 |
| 首次 Hello 校验失败 | 不写 `nodes`；token 未使用 | `node.enrollment.failed` |
| 事务写 `nodes` 失败 | 整体回滚；token 未使用 | 无半行 |
| 响应丢失（token 已用） | 节点 `pending_activation`；管理员 `replace=true` 重签 | 旧 pending 凭据撤销并审计 |
| panel 回滚到旧版 | 旧版忽略新表；保留 `state/node.token` 和 `Options.Token` 直到 P6 | 旧 agent 仍可用全局 token；新 agent 的 `node.json` 不被旧版识别，需保留 `etc/agent/token` |
| agent 回滚到旧版 | 旧版读 `etc/agent/token`；保留该文件到 P6 | 旧版不认 `node.json`；不要删除 |
| 全局 token 关闭后发现漏迁 | 临时把 `legacy_global_token_until` 延后（需审计+告警），只对 loopback/指定 IP 开放 | 不要恢复“所有远程共享 token” |

---

## 7. 威胁模型与验收

### 7.1 威胁模型

| # | 威胁 | 攻击路径 | 缓解 | 残余风险 |
|---|---|---|---|---|
| T1 | 偷全局 token | 读 `state/node.token`/`etc/agent/token` | P5 前短窗口；P6 删除；泄露应急吊销所有 legacy | 窗口内可冒充任意 legacy 节点 |
| T2 | 偷节点凭据 | 读 agent `node.json`/内存/日志 | 0600、目录 0700、不打印；TLS；轮换；吊销；可选 mTLS | 有 root/磁盘访问即可冒充该节点；按主机失陷处理 |
| T3 | 偷 enrollment token | 读安装介质/日志/代理 | 单次、短 TTL、绑定 node_id、只存哈希、不进 URL/argv | 抢在真实节点前使用；审计+重复 id 拒绝 |
| T4 | 重放 enrollment token | 重发同一 `enr_` | `used_at` 原子更新；`enrollment_replayed` | 响应丢失需重签（可用性代价） |
| T5 | 冒充 node_id | 用 A 的凭据报 B 的 id | 凭据绑定 node_id；Hello 比对；`node_id_conflict` | 凭据+id 一起偷走则等同 T2 |
| T6 | MITM | 假 panel/降级 ws | 远程只 wss；CA/pin；可选 mTLS；禁止 InsecureSkipVerify | 终端信任根被攻破；pin 配置错误 |
| T7 | panel 被攻破 | 读 panel DB/签发 JWT | DB 只有哈希；节点凭据不可逆；panel 私钥在 panel；agent 可吊销 client key | 攻击者可向所管节点发合法 JWT/job；需 panel 加固/审计/2FA |
| T8 | agent 被攻破 | root on node | 只能冒充本节点；panel 吊销；不影响其他节点；审计 | 本机数据/密钥已失陷；需重装/轮换 |
| T9 | 吊销后重连 | agent 忽略 close 继续连 | close 4403 + 403；agent 停止重连；panel 拒绝 | 恶意 agent 可无限重试；限速/防火墙 |
| T10 | 时钟偏差 | agent 时钟错导致 TLS/过期误判 | enrollment TTL 用 panel 时间；JWT ±60s；`server_time` 诊断；要求 NTP | 严重偏差导致 TLS 失败；需运维 |
| T11 | 日志/argv/env 泄露 | token 进 `ps`/journal/代理日志 | 只读 0600 文件；不打印；`install(1)` 不 echo；日志脱敏 | root 可读文件；崩溃转储 |
| T12 | DB 泄露/恢复 | 读 panel DB/回滚旧备份 | 只存 SHA-256；高熵；恢复后建议全量 rotate/revoke | 哈希不能直接还原 token；但若旧 epoch 与 agent 上旧 token 同时复活，可能重新可用，直到轮换 |
| T13 | 克隆 VM | 复制 `agent.id`+`node.json` | 后连接替换先连接；hostname/machine_id 变化告警；可选 mTLS 每机证书 | 无法完全阻止克隆；需资产/网络侧检测 |
| T14 | 暴力/枚举 | 扫 `/agent` | 256-bit token；按 IP/节点限速；统一 `enrollment_invalid` | 资源耗尽；需限流 |

### 7.2 验收场景

| # | 场景 | 步骤 | 期望 | 阶段 |
|---|---|---|---|---|
| A1 | 首次接入 | 管理员建 token（绑定 node_id）→ 写 `enroll` → 启 agent | 首次 Hello 后 `pending_activation`；凭据重连后 `active`；token `used_at` 非空；`node.json` 0600；`nct_` 重连成功 | P5 |
| A2 | 重复 token | 第二个 agent 用同一 `enr_` | `409 enrollment_replayed`；不新增/不改 `nodes` | P5 |
| A3 | 过期 token | TTL 过后使用 | `401 enrollment_expired`；不写 `nodes` | P5 |
| A4 | 错误 node_id | token 绑 A，agent 报 B | `409 node_id_conflict`；token 未消费；审计 | P5 |
| A5 | 轮换 | 在线节点 rotate → 收新 token → 重连 | epoch+1；旧 token 在 overlap 内可用；过期后 `credential_rotated`；新 token 正常 | P5 |
| A6 | 吊销 | `POST revoke` | 当前 WSS 关闭；重连 `403 node_revoked`；`nodes` 行保留；节点数据不变；审计 | P5 |
| A7 | 重装 | 删除 `agent.id`/`node.json` 后重装 | 新 `node_id`；旧行保留 `offline`/`revoked`；新 enrollment 新行；不静默复用 | P5 |
| A8 | 双 panel 客户端 | A、B 各自 enroll 同一节点；各自 `/v1` JWT | A、B 各自 DB 一行/各自凭据；A 的 `nct_` 在 B 上 `credential_invalid`；A/B 的 JWT 各自被 agent 信任 | P6 |
| A9 | 离线重连 | panel 重启/网络断后 agent 重连 | `nodes` 行不丢；`last_seen` 更新；不产生重复行；`presence=online` | P1/P5 |
| A10 | 全局 token 迁移 | legacy agent 用全局 token 上线 → enroll → 截止 | P1 行 `legacy_dual_source`；P5 后切 `nct_`；截止后全局 token 远程拒绝 | P1/P5 |
| A11 | MITM | 自签 panel 证书，无 pin；再配 pin | 无 pin 拒绝；配 pin 成功；远程 `ws://` 拒绝启动 | P5 |
| A12 | 时钟偏差 | panel/agent 时钟差 ±5 min | enrollment 以 panel 时间为准；JWT 按 ±60s；不误吊销；`server_time` 可见 | P5/P7 |
| A13 | 审计无 secret | 跑 A1–A6 后查 panel 日志/审计/`ps` | 无 token/哈希全文；只有前缀/epoch/enrollment_id | P5 |
| A14 | 第三方 app | panel 签发 app JWT 调 `/v1` 读；尝试 `/agent` | 读成功（有 scope）；`/agent` 用 app JWT 失败；app 无节点凭据 | P6 |
| A15 | DB 恢复 | 恢复旧 panel 备份后连接 | 旧凭据若仍有效则按备份状态；建议恢复后 revoke-all/rotate；审计可见 | P7 |

**验收查询/检查（示例，不是实现）**：

```sql
-- panel DB：节点生命周期与凭据代际
SELECT node_id, status, mode, credential_epoch, enrolled_at, last_seen, revoked_at
  FROM nodes ORDER BY node_id;
-- 凭据历史：current/pending/retiring/revoked
SELECT node_id, epoch, status, not_after, revoked_at
  FROM node_credentials ORDER BY node_id, epoch;
-- enrollment token 只应有哈希，没有明文
SELECT id, node_id, token_prefix, expires_at, used_at, revoked_at
  FROM node_enrollments ORDER BY created_at DESC;
```

- `grep -R "nct_\|enr_" <log dir>` 应无命中；`ps`/`/proc/<pid>/cmdline` 不应出现 token。
- `stat -c '%a %U:%G' etc/agent/node.json etc/agent/enroll etc/agent/agent.id` 应为 `600 root:root`。

### 7.3 与 P1/P5/P6 的对应

| 能力 | P1 | P5 | P6 | P7 |
|---|---|---|---|---|
| `nodes` 表/持久化 | P1 计划：最小列 + upsert | P5 计划：扩展 enrollment/credential 列 | P6 计划：多 panel 行/transport | P7：恢复演练 |
| 节点凭据 | P1：设计；全局 token 兼容 | P5 计划：落地；轮换/吊销 | P6 计划：每 panel 独立凭据 | P7：安全测试 |
| Enrollment | P1：设计/端点可先不开放 | P5 计划：开放 + 强制新节点 | P6 计划：app/client enrollment | P7：渗透 |
| Panel 客户端 JWT | P1：agent-api 已定义 | P5：仍单写 | P6 计划：多 panel key/JWT | P7：轮换演练 |
| 全局 token | P1：兼容 | P5：退役窗口 | P6：删除 | — |
| install/容器 | P1：不改 | P5 计划：enrollment 流程 | P6：多 panel 配置 | P7：升级演练 |

---

## 8. 未决问题

| # | 问题 | 选项 | 建议 | 阻塞 |
|---|---|---|---|---|
| Q1 | 静态 token vs mTLS vs 公钥签名 | 静态 / mTLS / challenge-response / 组合 | v1 静态 32B + 可选 mTLS；公钥签名后续 | 否，v1 可先静态 |
| Q2 | token 长度/哈希 | 16/32/64 字节；SHA-256/argon2 | 32 字节；SHA-256；高熵不需要慢哈希 | 否 |
| Q3 | enrollment TTL | 5/15/20/30 min | 默认 20，允许 5–30 | 否 |
| Q4 | 双 panel 是否共享节点凭据 | 共享 / 每 panel 独立 | **每 `(node_id,panel_id)` 独立**；agent `node.json` 多条 | 否，P6 前定 |
| Q5 | 节点迁移/换机 | 保留 id / 新 id | 保留 `agent.id` 但重新 enrollment；丢盘=新 id，旧行保留 | 否 |
| Q6 | 集群化 panel | 共享 DB + 逻辑 panel_id / 每副本独立 | 共享 DB、一个逻辑 `panel_id`、WSS sticky；轮换用 DB 锁 | P6 前 |
| Q7 | 是否引入 `first_use`（不绑定 `node_id` 的 token） | 禁止 / 仅本机 / 允许远程 | v1 不引入；本机/容器用 `node enroll-local` 先读 `agent.id` 再绑定 | 否 |
| Q8 | 离线轮换 | 在线 only / 加密 pending | v1 在线 only；离线 revoke+re-enroll | 否 |
| Q9 | `nodes.name` 是否唯一 | 唯一 / 不唯一 | 不唯一；用 labels + hostname 区分；UI 提示重名 | 否 |
| Q10 | DB 恢复后的凭据 | 保留 / 全量吊销 | 恢复后 revoke-all + 逐节点 rotate；审计 | P7 |
| Q11 | panel 客户端公钥如何 enrollment | 配置文件 / agent CLI / 一次性 token | P6 定；倾向 agent `local-admin` CLI + 公钥指纹确认 | P6 |
| Q12 | mTLS 证书生命周期 | panel CA / 自签 pin / 外部 CA | P6 前定；v1 不阻塞 | P6 |
| Q13 | 全局 token 截止日 | 固定 30 天 / 配置 | P5 + 30 天，可配置但需审计 | P5 |
| Q14 | 旧 8 字节 `agent.id` 是否升级 | 保持 / 重写 | 保持；新节点 16 字节；不强制迁移 | 否 |
| Q15 | 第三方 app token TTL/scope | 5 min / 更长；默认只读 | 沿用 panel JWT 5 min；默认 `*:read`；写要显式 | P6 |

---

## 附录 A · 与现有代码/其他文档的冲突

> 本附录只登记，不改 plan 12/其他 design 文档。实现前逐条确认。

| # | 冲突/歧义 | 证据 | 本文建议 |
|---|---|---|---|
| C1 | `agent-api.md` 的 break-glass token 与本文节点凭据是否同名 | 已对齐：`agent-api.md` §3.4 已改称 “agent local-admin token（per-node 静态 break-glass token）”，并明确它**不是** `/agent` 的节点链路凭据 | 无需改动；节点凭据仍用 `nct_*`/`enr_*`（本文 §4） |
| C2 | 节点链路凭据与 panel 客户端凭据的列名/归属 | 已对齐：plan 12 用 `nodes.credential_hash`/`credential_epoch`，panel 客户端凭据在 `panel_client_keys`；证据 `docs/plan/12-面板与Agent职责重构计划.md:287-291`、`:355-360`、`:467-472`、`:497-501`、`:652` | 本文 §4.2/§4.6 与 plan 一致，无需改动 |
| C3 | `nodes.mode` 语义与传输字段 | 已对齐：`docs/design/agent-data-ownership.md:430`、`:446-452` 与 plan 12 `:310`、`:356-358` 都规定 `mode` 只表所有权、`transport` 单独表 direct/forward/tunnel | 本文 §4.2 的 `mode`/`transport` 与此一致，无需改动 |
| C4 | `nodes` 是否存 `status`/`last_seen` | 已对齐：`docs/design/agent-data-ownership.md:457-460` 明确 `nodes` 存 `status`/`last_seen`/`last_seen_ip`，不存运行时指标；本文 §2.2/§4.2 同 | 无需改动 |
| C5 | 现有 `attach` 每次 Hello 覆盖 `name` | `internal/core/nodehub/roster.go:29` | 新 panel 不覆盖 `nodes.name`；只更新 hostname/OS/arch/version |
| C6 | 现有 `ensureNodeID` 在数据目录不可写时退化为每进程新 id | `internal/agentcore/identity.go:18-38` | 已 enrollment 节点 fail closed；首次启动才生成 |
| C7 | 现有 `/agent` 先认证再 upgrade，只有一个全局 token | `internal/core/nodehub/ws.go:19-31`、`:160-167` | 保持先认证；按 `enr_`/`nct_` 前缀分流；不新增未认证 upgrade |
| C8 | `protocol.Version=1` 且 `ws.go` 精确比较；新增字段会改变 Hello | `pkg/protocol/protocol.go:21`；`internal/core/nodehub/ws.go:82-87` | P1/P5 不升版本；P6 删除全局 token 时升 2，并保留 1 的 legacy 模式 |
| C9 | install.sh 复制 `state/node.token`；entrypoint 等该文件 | `deploy/install.sh:2337-2373`；`deploy/entrypoint.sh:137-150` | 改 `enroll`/`node.json` + `node enroll-local`；旧 token 保留到 P6 |
| C10 | `config.Token` / `-token-file` 允许 token 进 config/argv | `internal/config/config.go:24-33`；`cmd/agent/main.go:99`、`:185-221` | 废弃；生产只读 0600 文件；`-token` 仅 dev |
| C11 | `agent-api.md` 的 panel JWT 与本文节点凭据都叫 “token”，容易混 | `docs/design/agent-api.md:161-173` | 文档/代码命名分离：`nct_` vs `jwt`；`/agent` vs `/v1` 两个验证器 |
| C12 | `multi-panel-clients.md` 说 enrollment 带外，但没有节点凭据流程 | `multi-panel-clients.md` §2.2（enrollment 带外）、§8.1 #9 | 本文补全（P0 已交付）；P1 落列/建表、P5 落地 |
| C13 | `nodes` 扩展列（`hostname`/`os`/`arch`/`last_seen_ip`/`credential_prefix`） | 已对齐：`docs/design/agent-data-ownership.md:430` 已列这些列；plan 12 `:355-360`、`:467-472` 同 | 无需改动 |
| C14 | `nodes` 表删除与 `home_node_id` 的逻辑引用 | `docs/design/agent-data-ownership.md:430`、`:453-456` | `DELETE` 前检查 home node；不建 FK；删除后清空/改 home |
| C15 | 现有 `GET /api/nodes` 只读内存 roster | `internal/api/nodes.go:26-37` | P1 改为 DB + presence；响应新增字段但保留旧字段 |
| C16 | panel 表清单与 `panel_client_keys` | 已对齐：见 agent-data-ownership §2.9 | 无需改动 |
| C17 | `panel_settings` 是否含 `legacy_global_token_until` | 已对齐：见 agent-data-ownership §2.9 | 无需改动 |

---

## 附录 B · 最小落地清单（供 P1/P5 拆任务）

| # | 任务 | 产物 | 验收 |
|---|---|---|---|
| B1 | `0041_nodes.sql` | `nodes`、`node_enrollments`、`node_credentials`、`panel_settings` | 迁移可回滚（新库/旧库各跑一次）；`nodes` 行持久化 |
| B2 | panel 认证分流 | `nodehub` 的 `authenticate` 返回 `authKind`/`node` | `enr_`/`nct_`/legacy 三路单测；错误码正确 |
| B3 | enrollment 事务 | `POST /api/nodes/enroll` + Hello 消费 | 重复/过期/错 id/回滚测试 |
| B4 | agent 存储 | `agent.id`、`node.json`、`enroll` | 0600/原子写/权限拒绝测试 |
| B5 | 轮换/吊销 | rotate/revoke/delete + 帧 | pending/overlap/epoch/close 测试 |
| B6 | install/容器 | `--enroll-token-file`、`node enroll-local` | 无 token 不进 argv；容器自动上线 |
| B7 | 全局 token 退役 | `legacy_global_token_until` + 检查清单 | 截止后远程拒绝；回滚演练 |
| B8 | 文档/审计 | 事件表、错误码、运维手册 | 审计无 secret；验收 A1–A15 |

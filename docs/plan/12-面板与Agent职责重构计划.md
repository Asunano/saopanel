# 12 · 面板与 Agent 职责重构计划（草案）

> 状态：草案（P0 审核后修订），2026-12-04，基线 `master` HEAD `9d4a759`。
> 2026-12-04 P0 审核：多节点模型定为「agent 是唯一事实源，多个 panel 是客户端」。
> **历史术语 `managed` / `federated` 二分已废弃**，只在解释旧草案时出现，不再作为
> 目标模型；目标模型下 B 跑完整面板或只跑 agent 都可以被 A 管理。
> 本轮修订把版本/ETag、审批绑定、agent 本地审计、`nodes` 表、严格幂等和 per-node
> 身份从 P6 前移或拆散到 P1–P5；P6 只保留多写客户端、冲突 UI、批量和 direct/forward
> 完整化。
> 目标：让 **agent 拥有节点领域逻辑、状态和读写**，panel 退化为 **BFF + UI**；
> 用一个稳定的 agent API 支撑后续 app、脚本和二次开发。
>
> **2026-12-04 开发阶段决策：不做旧数据迁移**（详见 §0.2）。现有 panel DB 的行
> 不导入、不做 in-place 兼容，开发库/开发卷可随时重置；表 owner 分类仍是目标
> schema 的依据。
>
> 先纠正一个说法：**不是把 panel 做成纯静态前端**。如果 panel 只发静态文件，
> 浏览器就得直接访问 agent，登录、2FA、RBAC、CSRF、限流、审计都要在每台 agent
> 上重复实现，攻击面反而更大。可行的目标是「panel 不拥有节点领域状态、不直接执行
> 宿主操作，只做身份、路由、展示和跨节点编排」；这已经能让二次开发只依赖 agent API。

---

## 0. 结论先行

- 现在 panel 是「业务后端 + 控制面 + UI」，agent 是「特权执行器」。`internal/modules`
  约 6.2 万行（含测试）、`internal/agentcore` 约 1.6 万行（含测试）；生产代码约
  3.86 万 / 0.97 万行。节点领域逻辑的 80% 在 panel。
- 这导致每加一个功能要改四处：panel 模块/DB/API、agent 工具、前端页面、迁移。
  agent 没有资源清单，panel 仍然自己存站点/应用/数据库/计划任务，无法“只读 agent”。
- 目标不是重写，而是 **strangler**：先定义 agent API 契约，再按模块把状态和逻辑
  从 panel 搬到 agent；panel 保留身份/BFF/UI，逐步删除领域表和领域代码。
- 先做三件不写业务代码的事：职责矩阵、OpenAPI 契约、迁移分类。没有这三样，
  直接搬模块会把双写、双源和版本漂移一起搬进去。

### 0.1 P0 决议（2026-12-04 审核）

以下七条是 P1–P6 的硬约束；详细契约见 `docs/design/agent-api.md`、
`docs/design/agent-data-ownership.md`、`docs/design/multi-panel-clients.md`、
`docs/design/node-identity-enrollment.md`。
文档里不再使用 `managed`/`federated` 作为目标模型（历史说明已标废弃）。

1. **唯一事实源与多 panel 客户端**：agent 拥有节点领域状态和读写；panel 是 BFF/UI
   客户端。允许多个 panel/第三方 app，但禁止多个事实源；P1–P5 第二 panel 只读，
   P6 才开多写。
2. **传输与契约**：HTTP/JSON + OpenAPI 3.1 是长期契约；P1 只做 loopback HTTP；
   远程直连必须显式 TLS，NAT/转发走 WSS 隧道；SSE 做事件/日志，WS 做终端。
3. **身份**：panel 签发短时 Ed25519 JWT，agent 只信任已注册公钥；
   agent local-admin token（per-node 静态 break-glass token）仅用于启动/应急，
   且只允许 loopback。
   P0 已出 `docs/design/node-identity-enrollment.md`；P1 落列/建表，P5 落地并轮换掉
   全局共享 token。
4. **审批与幂等**：panel 决策并签 approval token；agent 用 `approval_consumed`
   （`client_id + jti` 唯一）一次性消费。**幂等查找先于审批消费**：先查
   `idempotency_keys` 表，命中直接返回首次结果，未命中才验/消费 approval；窗口内
   同 key 永远返回首次结果，不因 job 完成而换 key 新建。
5. **并发版本**：每个可变资源有并发版本（API `version`，存储 `resource_version`）
   与强 ETag；写请求必须带 `If-Match`/`expected_version`，冲突返回
   `409 version_conflict`。业务版本用专门字段（站点 `config_version`、应用
   `app_version`、数据库 `engine_version`），不与并发版本共用；`sp_sites.version`
   保留为配置版本，新增 `resource_version`。文件/不可变记录按 agent-api §7.5
   用内容哈希 ETag，不强制单调 `version`。
6. **旧版 B panel**：迁移前按 `legacy_dual_source` 处理，**A 只读；租约只由旧版 B
   或迁移执行者持有**；不得 A、B 同时写同一节点的同一资源。迁移完成后 B 切客户端
   模式，租约退场。
7. **首个纵切**：file + logs。P2 起同时交付读写、ETag/If-Match/409、
   `client_id + node_id` 审批绑定和 agent 本地审计链，作为后续模块的模板。

### 0.2 开发阶段决策（2026-12-04）：不做旧数据迁移

**结论：开发阶段不做旧数据迁移，不保留 in-place 迁移兼容。** 这一条覆盖本文所有
“导出旧表 → 导入 agent → 行数/sha 校验”的描述；那些步骤只作生产迁移的历史参考，
不在本期执行。

- **不导入**：不读现有 panel DB 的行，不把 `sp_sites`/`sp_site_versions`/证书/备份/
  `sp_appstore_installed`/`sp_cron_tasks`/`sp_database_*`/`approvals`/`audit_logs`
  等旧数据搬进 agent。
- **不做 in-place 兼容**：不给旧表补列做过渡、不做旧表与新表双写、不做 `node_id`
  回填脚本。开发库/开发卷可直接删掉重建（`state/` 下的 `panel.db`/`node.db` 以及
  站点配置、证书、备份目录都可重置）。
- **分类仍是依据**：`docs/design/agent-data-ownership.md` §2 的表 owner 分类
  （panel 16 / node 16 / both 2 / legacy 2）仍是目标 schema 的依据；变的只是
  “旧行怎么搬”，不是“表归谁、表长什么样”。
- **P1 直接建新库**：P1 可以新建空的 `node.db`（agent）并重建 `panel.db`（panel），
  旧表可删/重建；node 侧按目标 schema 一次性建表（ownership §5.1.1 的 inline 做法），
  不需要“原样复制 + 后续 `ALTER`”。
- **P2–P4 的迁移动作**：把“导出 → 导入 → 行数/sha256 校验”换成
  **“建新表 + 用 fixture/开发数据重置”**。模块完成标准是 API/契约/E2E 通过，
  不是行数对齐；`resource_version` 从 1 起（新行本就没有历史）。
- **只保留新数据的备份/恢复**：`panel.db`/`node.db` 的备份、恢复、升级顺序
  （ownership §5.2–§5.4）不变；不保留旧数据导入路径，也不写旧数据导出工具。
- **生产迁移不在本次范围**：将来若要在已有生产数据上升级，另立项目评估
  “in-place 迁移”还是“只保证新装 + 手工迁移”，届时再补导出/校验/回滚方案。
- **回滚开关降级**：`source=panel|agent` 只作开发期 feature flag（快速切回旧调用
  路径做 A/B 对比），不是长期兼容层，也不承诺旧表还有数据；P5 删 panel 领域表时
  一并删掉。

### 0.3 非目标

- 不把用户/会话/RBAC/2FA/CSRF/入口门禁下放到 agent。
- 不把每个模块拆成独立微服务；仍然每节点一个 agent，panel 可以有多个，但都是客户端。
- 不引入任意 shell；批量命令也必须是固定工具或 argv 白名单。
- 不做多租户、Windows、Kubernetes 编排。
- 不在本期重写前端页面；先换后端所有权和 API，UI 尽量保持。

---

## 1. 现状与问题

### 1.1 当前职责

| | panel | agent |
|---|---|---|
| 状态 | SQLite 里的站点、版本、证书、备份、应用安装、数据库、计划任务、指标、审批、审计 | 只有 `agent.id`、job 暂存、防火墙 pending 等少量本地状态 |
| 读 | 文件/日志/资源列表大多直接读 panel 本机 | `/proc` 快照、nginx -T、systemd/Docker/Redis 实时状态 |
| 写 | 写自己的 DB；通过工具让 agent 落盘 | nginx/systemd/Docker/Redis/PTY/job |
| 连接 | 接受 agent WSS；全局一个 node token | 主动连一个 panel；断链取消运行中的 job |

### 1.2 具体错位

1. **panel 是事实源**：`sp_sites`、`sp_appstore_installed`、`sp_cron_tasks`、
   `sp_database_servers` 等都在 panel；agent 只执行，不拥有。
2. **agent 没有 inventory**：`Hello` 只有版本/OS/架构，`Snapshot` 只有 CPU/内存/磁盘，
   没有站点、应用、容器、数据库、计划任务清单；panel 无法只靠 agent 渲染页面。
3. **agent 没有能力清单**：panel 的 registry 有 131 个工具，agent 只实现其中一部分；
   panel 不知道某节点支持什么，只能运行到一半拿到 `tool_not_found`。
4. **panel 本地模块无法远程化**：file/logs 直接读 panel 本机，database 直接连 DSN，
   appstore/cron 的状态在 panel DB；B 只有 agent 时这些模块没有远程路径。
5. **agent 不独立**：`internal/agentcore/agent.go:265` 在链路结束时 `cancelAll()`，
   没有持久 job 队列、没有断点恢复；panel 重启会终止节点上的安装/备份。
6. **多节点语义不清**：`Hub.pick()` 在无选择器时选最近心跳节点；
   `jobs.node` 默认 `local`；审批 `HashArgs` 不包含节点。双节点下会写错机器，
   审批也可跨节点重放。

### 1.3 为什么现在适合改

- 站点、应用、数据库、Docker、Redis 等模块的 service 逻辑已经相对独立，
  `agentcore` 已经复用 `internal/site`、`internal/jobs`、`internal/archive`、
  `internal/dockerctl`、`internal/redisctl`、`internal/paths`；
  把这些包编进 agent 的阻力小于从零重写。
- 前端已经是「模块注册表 + 组件」，菜单由后端投影；panel 收缩后前端不需要重做。
- 当前是开发阶段：**不做旧数据迁移**（§0.2），开发库/开发卷可重置；仍要用
  fixture 重置 + 新库备份/恢复演练保证“删了能重建”。

---

## 2. 目标职责矩阵

| 能力 | 目标 owner | 说明 |
|---|---|---|
| 节点资源状态 | **agent** | 站点、应用、计划任务、数据库元数据、证书、备份、回收站 |
| 宿主读写 | **agent** | nginx、systemd、Docker、Redis、文件、PTY、证书 |
| 读取/清单 | **agent** | `/v1/inventory`、资源列表、状态、指标 |
| 本地 job/调度/回滚 | **agent** | 持久 job、快照、校验、回滚、本地审计 |
| 本地审计 | **agent** | hash chain；P1 定 writer/表结构，P2 起首个写模块落链；panel 只做聚合索引 |
| 用户/会话/RBAC/2FA/CSRF/入口 | **panel** | 不能下放；否则每台 agent 都要一份用户库 |
| 节点注册/路由/代理 | **panel** | 多面板客户端、direct/forward |
| UI/SSE/WS 展示 | **panel** | 纯展示与交互 |
| 审批 UI/决策 | **panel** | 决策后签发 approval token，agent 校验并执行 |
| AI 编排 | **panel（客户端）** | 通过 agent API 调工具；后续可拆独立服务 |
| 面板自更新/自备份 | **panel** | 与节点领域无关 |
| 跨节点审计/批量 | **panel** | 聚合与编排，不拥有节点资源 |

一句话：**agent 是节点领域的 server，panel 是面向用户的 BFF/UI**。

---

## 3. 目标架构

**agent 是节点领域的唯一事实源；panel 是客户端。** 可以有多个 panel（A 主面板、
B 本地面板、第三方 app），它们不互相复制资源数据库；同步靠 agent 的版本和事件，
不靠 panel 之间对表。

```text
浏览器 / 第三方 App / AI
        │ HTTPS / SSE / WS
        ├──────────── 直连 ────────────┐
        ▼                              ▼
Panel A BFF（主面板）          Panel B BFF（可选本地面板）
        │ 转发                         │ 直连/转发
        └──────────────┬───────────────┘
                       ▼
                 Agent API（每节点一个）
                   ├─ 节点状态库（唯一事实源）
                   ├─ 领域服务（站点/应用/数据库/任务/文件/日志）
                   ├─ 执行层（nginx/systemd/docker/redis/PTY/证书）
                   └─ capabilities / inventory / events
```

### 3.1 一个 agent、多个 panel 客户端

> 术语：下文的 `read`/`write` 作为策略分类时，不是 JWT 里的字面 scope；wire 值以
> `agent-api.md` §3.3 为准（如 `sites:read`/`sites:write`，不是 `read`/`write`）。

- agent 拥有节点资源状态；panel 只缓存 observed state，不拥有资源表。
- 同一个 agent 可以同时接受 A、B、第三方 app 的连接；每个客户端有自己的
  token、身份和 scope，agent 用 `client_id` 审计。
- A 的默认页面面向 home 节点；B 可以是 agent-only，也可以是完整 panel。
  **B 的完整 panel 只是另一个客户端，不是第二个事实源。**
- 并发写由 agent 统一裁决：每个资源带并发版本（API 字段 `version`，存储列
  `resource_version`）与强 `ETag`，写请求带 `If-Match`（或 `expected_version`）；
  不匹配返回 `409 version_conflict`，面板展示差异让用户重试，不做 last-write-wins。
  版本/ETag 从 P2 起随每个模块交付，不等到 P6。
- 旧版 B panel（资源仍存在 B 的 panel DB）是过渡态：先升级为客户端模式，
  或在迁移完成前让 A 只读、租约由旧版 B 或迁移执行者持有；否则才是真正的双源。
  开发阶段没有需要保留的旧库，旧版 B 直接重装为客户端模式（§0.2），不走数据迁移。

| B 的形态 | B 本地 UI | A 的管理路径 | 冲突/同步 |
|---|---|---|---|
| 只跑 agent | 无 | A → B agent（直连或转发） | 无第二份资源库 |
| 完整 panel（新版，客户端模式） | 有 | A → B agent（直连或转发） | 两个客户端写同一 agent，靠版本/ETag |
| 完整 panel（旧版，仍拥有 DB） | 有 | 迁移前 A 只读；租约由旧版 B/迁移执行者持有；不得直接写 B agent | 先迁移，消除双源 |

**禁止的不是“多个面板”，而是“多个事实源”。** 只要资源只在 agent 上，
A 和 B 同时管理同一个节点是允许的；agent 负责串行化、版本冲突和审计。

多客户端并发是 P6 的目标；P1–P5 是「多读 + 单写」，不是口号：

- P1 同时交付只读 HTTP（health/capabilities/inventory）+ 多读连接 + 单写客户端。
  第二个 panel 只有 `read` scope：不能提交 job、不能开终端、不能消费审批；写请求
  返回 `403 scope_denied`（`details.reason=read_only_client`），不能只靠前端隐藏按钮。
- capabilities 公布 `clients.write_clients=1`、`multi_client=false`（`multi_client`
  指多写开关，不是禁止多读）；panel 接入第二个客户端前先读这个值。P1 若底层连接
  模型暂不支持多连接，就在部署上禁止第二 panel 接入，不把“只读多面板”写成已支持。
- P1 的只读 HTTP 默认 loopback；跨机第二 panel 需要 WSS 隧道/direct TLS（P6
  完整化）。隧道可用前，远程节点不接第二 panel，避免把“本机多读”当成
  “跨机多面板”。
- 只读第二 panel 只适用于 `native` 节点；`legacy_dual_source` 节点在租约/迁移完成前
  不接第二 panel（租约在旧版 B/迁移执行者手里，A 只读）。
- P6 才把 `write_clients` 放大到 N，并交付冲突 UI/批量；这样迁移期不会同时引入
  “状态搬迁 + 多客户端写”两类风险。

### 3.2 直连/转发

- **直连**：客户端/浏览器直接访问 `2.2.2.2` 上的 agent API 或 B panel；
  需要 TLS/鉴权/端口可达。
- **转发**：客户端/浏览器只访问 A，A 访问 `2.2.2.2` 后把响应/流式数据转给用户；
  agent 也可以主动连 A，在 WSS 上开 HTTP 隧道。
- A 的节点页可以按节点选择 `direct` 或 `forward`；B panel 的直连/转发同理。
- 两者共用同一套 `/v1` API；**直连/转发是传输方式，不改变事实源**。

### 3.3 批量命令

当前没有批量入口：`jobs.Spec.Node` 是单节点，`/fleet/invoke` 未实现，
`system.*`/`site.*` 只能通过 `/api/invoke` + 单个 `node_id` 调用。

目标放在节点页，而不是散落到各模块：

- 选择节点 → 选择命令/工具 → 每节点审批 → 并发执行 → 按节点聚合结果。
- **批量始终面向 agent**：A 直接调各节点 agent 的 `/v1/jobs` 或同步工具；
  B 的完整 panel 不拦截 A 的批量请求，它自己也可以作为另一个客户端发批量。
- 命令形态仍是固定工具或 `argv` 白名单，不允许 shell 字符串；通用命令需要新增
  受限的 `host.exec`（argv、超时、输出上限、allowlist）。
- 审批 token 绑定 `client_id + node_id + tool + args_hash + jti`，跨节点/跨客户端
  重放必须失败；v1 不做“全部批准”，每节点单独确认。
- 结果字段：`ok/failed/timeout/canceled`、exit code、stdout/stderr 截断、耗时；
  支持单节点取消；并发默认 3、最大 8，每节点仍受 job 闸门限制。



---

## 4. Agent API 设计

### 4.1 形态

- HTTP/1.1 + JSON，OpenAPI 3.1；SSE 用于事件/日志，WebSocket 用于终端。
- 版本前缀 `/v1`；破坏性变更升 `/v2`，不原地改字段。
- 默认只监听 `127.0.0.1`；远程直连必须显式开启 TLS（推荐 mTLS）并配置 token。
- Panel 与 agent 同机时走 loopback；远程节点优先走 WSS 隧道，或显式开启 direct TLS。

### 4.2 资源与端点（按 agent-api 最终形状）

| 领域 | 端点 |
|---|---|
| 健康/能力/清单 | `GET /v1/health`、`GET /v1/capabilities`、`GET /v1/inventory` |
| 站点 | `/v1/sites`、`/v1/sites/{id}`、`/v1/sites/{id}/versions`、`/v1/sites/{id}/backups`、`/v1/sites/{id}/certificates` |
| 应用 | `/v1/apps`、`/v1/apps/{id}`、`/v1/apps/index`、`/v1/apps/index/refresh`、`/v1/apps/{id}/install`、`/v1/apps/{id}/upgrade`、`/v1/apps/{id}/start`、`/v1/apps/{id}/stop`、`/v1/apps/{id}/reload`、`/v1/apps/{id}/uninstall`、`/v1/apps/{id}/config` |
| 数据库 | `/v1/databases/servers`、`/v1/databases/servers/{server_id}`、`/v1/databases/servers/{server_id}/databases`、`/v1/databases/servers/{server_id}/users`、`/v1/databases/servers/{server_id}/databases/{database}/backups` |
| 计划任务 | `/v1/cron/tasks`、`/v1/cron/tasks/{id}/runs` |
| 文件 | `GET/DELETE /v1/files?path=`、`GET/PUT /v1/files/content?path=`、`POST /v1/files/directories`、`POST /v1/files/move`、`POST /v1/files/copy`、`POST /v1/files/chmod`、`POST /v1/files/archives`、`POST /v1/files/extracts`、`POST /v1/files/uploads`、`PUT /v1/files/uploads/{upload_id}`、`GET /v1/files/download?path=`、`GET /v1/files/trash`、`POST /v1/files/trash/{trash_id}/restore`、`DELETE /v1/files/trash/{trash_id}` |
| 日志 | `/v1/logs/sources`、`/v1/logs/tail`（SSE）、`/v1/logs/query`、`/v1/logs/errors`、`/v1/logs/summary`、`/v1/logs/audit` |
| 服务/容器/Redis | `/v1/services`、`/v1/containers`、`/v1/redis/*` |
| 安全 | `/v1/security/baseline`、`/v1/security/ssh`、`/v1/security/firewall` |
| 任务 | `/v1/jobs`、`/v1/jobs/{id}`、`/v1/jobs/{id}/events`（SSE） |
| 终端 | `/v1/terminal`（WS） |

> 历史/差异：旧草案把文件操作写成扁平 verbs 列表
> `/v1/files/list|read|write|mkdir|chmod|archive|trash`，并假设
> `/v1/databases/{id}/users`；这两类旧形状均已废弃，只作对照。最终形状以
> `agent-api.md` §9.4/§9.6 的资源化/server-first 路径为准（`/v1/files/chmod`
> 仍作为独立 action 端点保留）。

### 4.3 契约纪律

- 每个写端点声明 `risk`、`idempotency`、`confirm` 字段和错误码。
- 统一信封：`{ok,data,error:{code,message,details},request_id}`。
- 严格幂等：`Idempotency-Key` 作用域 `client_id + method + request_target`
  （`request_target` 为规范化 path+query：不含 host，query 按 key 排序、统一编码），
  窗口 24h；agent 用 `idempotency_keys` 表落地，唯一键
  `(node_id, client_id, method, request_target, idempotency_key)`，
  `body_sha256` 判断同 key 异参。同 key 同 body：进行中 job 返回 202 + 原 job，
  已完成 job 返回 200 + 原 job，非 job 创建/动作返回原 201/200，均带
  `Idempotent-Replayed: true`；同 key 不同 body 返回 `409 idempotency_conflict`
  （`details.original_request_id`）。禁止“完成后换 key 新建”；幂等查找必须先于
  approval 消费。
- 写端点声明并发版本：响应带 `version`/`etag`；`PUT`/`PATCH`/`DELETE` 必须带
  `If-Match`/`expected_version`，缺失 `428 precondition_required`，不匹配
  `409 version_conflict`；版本从模块交付第一天生效（P2 起；文件用内容哈希 `etag`，
  按 agent-api §7.5 例外）。
- 并发版本统一叫 `resource_version`（存储/内部），API 暴露为 `version`；业务版本
  用 `config_version`/`app_version`/`engine_version`，不与并发版本共用。
- 长任务返回 `202 + job_id`；进度/日志走 SSE；取消是独立端点。
- 所有路径/命令参数有 schema；agent 侧再做一次白名单和路径校验。
- 生成 TypeScript 客户端给 panel，生成 Go 客户端给测试/第三方；不手写两套。

### 4.4 认证与审批

- 每个 panel/client 有自己的签发 key；agent 配置信任的 panel 公钥列表。
- Panel 向 agent 出示 **短时签名 token**（Ed25519 JWT）：
  `client_id/sub/role/scopes/node_id/exp/jti`；agent 用对应公钥验签并记录 client_id。
- per-node 身份：节点链路凭据用 `nodes.credential_hash` + `credential_epoch`
  （+ `credential_prefix` 展示）；panel 客户端公钥另表 `panel_client_keys`
  （agent 侧对应 `client_keys`，见 node-identity §4.6），不要混在 `nodes` 列里。
  P0 已出 `docs/design/node-identity-enrollment.md`；P1 落列/建表，P5 落地。全局共享
  token 只作为迁移期兼容，P6 前轮换淘汰。
- 审批：panel 完成用户决策后签发 approval token，从 P2 起绑定
  `client_id + node_id + tool + args_hash + risk + actor + exp + jti`；
  agent 先做幂等查找，再验/消费 `approval_consumed(client_id, jti)`；跨节点、跨客户端、
  跨 tool、改参数、重复使用分别返回 `approval_node_mismatch` /
  `approval_client_mismatch` / `approval_tool_mismatch` / `approval_args_mismatch` /
  `approval_replayed`。
- 本地 CLI/应急使用 agent local-admin token（per-node 静态 break-glass token），
  可单独吊销；不能用于浏览器；只允许 loopback，并写 `severity=critical` 审计。
- 直连模式下第三方 app 用某个 panel 签发的 API token，不共享 panel 会话 Cookie；
  agent 不信任未注册的签发者。

---

## 5. Panel BFF 设计

Panel 保留：

- 登录、会话、RBAC、每用户 2FA、恢复码、API Key、CSRF、限流、入口门禁、面板 TLS。
- 节点注册表（`nodes`）：P1 落最小列（`node_id`、`name`、`hostname` 可空、`status`、
  `mode`、`transport` 可空、`credential_hash`、`credential_prefix`、
  `credential_epoch`、`credential_issued_at`、`enrolled_at`、`last_seen`、时间戳）；
  `mode` 只表所有权状态
  `native|legacy_dual_source|migrating|client`，`transport` 单列
  `direct|forward|tunnel`，不要用 `mode` 表示传输。home node 作为 panel 的默认节点
  持久化（`home_node` 列或 `panel_settings.home_node_id`，实现时二选一），它只是 UI
  默认值，不产生所有权。panel 客户端公钥另表 `panel_client_keys`，P6 再扩
  多客户端/租约字段；不要等 P6 才持久化。
- 连接模式（direct/forward）、多客户端凭据、版本/能力缓存。
- P1–P5 第二 panel 只读：BFF 只给它 `read` scope；写按钮/路由禁用，但 agent 仍
  返回 `scope_denied`，不能只靠前端隐藏。
- 每个 panel 有自己的用户/会话库；多 panel 不共享 session，agent 只认签发 token。
  B 的完整 panel 是另一个 BFF/UI 客户端，不是 A 的代理所有者。
- `/api/*` 作为 BFF 外观：鉴权后按当前节点转发到 agent `/v1/*`；
  SSE/WS 透传；错误码统一。
- 前端模块注册表可以保留为「页面清单」，但不再是业务逻辑；菜单按 agent
  capabilities 过滤。
- 跨节点 dashboard、节点页、批量命令、审计聚合、AI 编排。
- 面板自更新/自备份/自身设置。

Panel 不再保留：

- 站点/应用/计划任务/数据库/证书/备份/回收站的领域表和领域 service。
- 直接读节点文件、直接连节点数据库 DSN、直接执行宿主命令。
- 模块之间的业务调用；改为调用 agent API。

推荐新增：

```text
internal/bff/            # 节点路由、代理、SSE/WS 转发
internal/client/agent/   # 由 OpenAPI 生成的 Go client
pkg/api/                 # 生成的 DTO/错误码/枚举
```

---

## 6. 数据与迁移

### 6.1 两个数据库

| 库 | 内容 |
|---|---|
| panel DB | users、sessions、api_keys、totp、nodes、node_enrollments、node_credentials、panel_client_keys、panel_settings、AI provider/channel、panel 审计索引、panel 自备份 |
| agent DB | sites、site_versions、site_certificates、site_backups、site_trash、apps、cron_tasks、database_servers/databases/users、jobs、job_logs、audit_logs、approval_consumed、idempotency_keys、metrics_samples（可选） |

- `nodes` 在 P1 建最小表：`node_id`、`name`、`hostname`（可空）、`status`、`mode`、
  `transport`（可空）、`credential_hash`、`credential_prefix`、`credential_epoch`、
  `credential_issued_at`、`enrolled_at`、`last_seen`、`last_seen_ip`、`created_at`、
  `updated_at`；
  `mode` 只表所有权状态
  （`native|legacy_dual_source|migrating|client`），`transport` 取
  `direct|forward|tunnel`。home node 用 `home_node` 列或
  `panel_settings.home_node_id` 持久化；P6 再扩多客户端/租约字段。panel 客户端
  公钥放 `panel_client_keys`，不混入 `nodes`。home node 只是 UI 默认值，不靠
  “最近心跳”。enrollment/轮换表见 node-identity §4.2；P1 可同批建
  `node_enrollments`/`node_credentials`（panel DB）。
- `approval_consumed`：P1 只建 DDL，`PRIMARY KEY (client_id, jti)`、`approval_id`、
  `node_id`、`tool`、`args_hash`、`consumed_at`、`exp`；P2 file/logs 起消费，先插
  `(client_id, jti)` 再执行，唯一冲突即 `approval_replayed`。ownership §2.7.3 同口径
  （P1 建 DDL、P2 起消费）。
- `idempotency_keys` 在 P1 建 DDL：唯一键
  `(node_id, client_id, method, request_target, idempotency_key)`；行内保存
  `body_sha256`、状态、响应/`job_id`、`request_id`、`expires_at`，用于 24h 内回放
  与异参冲突判断。P1 只有只读端点，不产生行；P2 file/logs 起生效/消费，之后所有
  写端点使用（ownership §4.1 的 P2 指首个领域写模块）。
- 同机部署时两个库都在 `state/`，但文件名不同：`panel.db` / `node.db`；
  不要把一张表同时放进两个库。
- 开发阶段直接新建两个空库（§0.2）：agent 首次 `store.Open` 即为空库，panel 侧
  重建；旧表可删/重建，不做 in-place 升级，也不从旧表导行。
- 多 panel 不复制资源表；每个 panel 只缓存 observed state，靠 agent 的
  `resource_version`/events 失效。B 的完整 panel 与 A 是同一 agent 的两个客户端。
- 迁移目录拆成 `migrations/panel/` 与 `migrations/node/`；现有 40 个迁移需要逐条
  分类，不能直接复制。
- `schema_meta` 各自维护；升级时两个二进制各自迁移。

### 6.2 迁移路径（开发阶段）

> 本节已按 §0.2 改为“建新表 + fixture 重置”；旧草案的“导出 → 导入 → 行数/sha
> 校验 → 删旧表”只作生产迁移的历史参考，不执行（ownership §4.0 保留了原六步并
> 标注为历史）。

1. **先分类**：给 40 个迁移和所有表打 owner（panel/node），列出跨库外键。分类是
   目标 schema 的依据，不随“是否导数据”改变。
2. **建新表**：agent 按目标 schema 在 `migrations/node/` 一次性建表（`node_id`、
   `resource_version` 直接进 `CREATE TABLE`）；panel 新表走 `0041+`。旧表在这之后
   可以直接删/重建，不需要 `ALTER` 兼容路径。
3. **播种/重置**：用 fixture（或重置脚本 + 开发数据）写入每模块的典型记录，覆盖各
   状态；`resource_version` 从 1 起。这是“迁移”在开发阶段的替代品，不再从旧
   panel 表导出，也不做行数与 sha256 比对。
4. **逐模块切写**：模块的 agent DB 成为唯一写入口；panel 旧表/旧 service 直接删
   （或留一个发布周期只读）。每个模块从切写第一天起带并发版本/ETag（文件用内容
   哈希）和 `client_id + node_id` 审批绑定，不“切完再补”。
5. **回滚**：`source=panel|agent` 降级为开发期 feature flag，用于 A/B 对比调用路径，
   不承诺旧表还有数据；开发期回滚 = 切 flag，或按新库备份重建。
6. **备份/恢复（保留）**：`panel.db`/`node.db` 的备份、恢复、升级顺序按 ownership
   §5.2–§5.4 执行；备份失败不切模块。旧数据导入/导出路径不实现。
7. **旧版 B panel**：部署形态问题，与数据迁移解耦。开发阶段不提供“旧库 → 新库”
   迁移脚本；旧版 B 要么重装成客户端模式，要么独立运行到 P6。

### 6.3 机密

- DSN、数据库密码、应用密钥、证书私钥、AI provider key 全部归 agent 或 panel
  各自领域；panel 不再持有节点 DSN。
- 迁移时通过临时 0600 文件/加密通道传输，不写日志、不回显（**历史参考**：开发阶段
  不导旧数据，见 §0.2；新数据由 agent 首次写入时直接落 0600，不经传输通道）。
- 备份/恢复要同时覆盖 panel 库和 agent 库，且记录两者的 schema 版本。

---

## 7. 安全模型

Agent API 是 root 等价能力，必须按“默认拒绝”设计：

- 默认只监听 loopback；远程直连要显式开启，TLS 1.2+，推荐 mTLS。
- 所有写端点要求签名 token + approval token；token 绑定节点、工具、参数哈希、jti。
- 审批消费与幂等：先查 `Idempotency-Key`，命中直接返回首次结果；未命中才验/消费
  `approval_consumed(client_id, jti)`，再执行。同 key 重放不重复消费审批，也不换
  key 新建。
- 节点链路凭据：每节点独立 `credential_hash`/`credential_epoch`，可单独吊销/
  轮换；panel 客户端公钥单独管理（`panel_client_keys`/agent `client_keys`），
  不混入 `nodes`；全局共享 token 只作迁移期兼容，P6 前淘汰。
- 第二 panel 只读由 agent scope 强制（`read`），不能只靠 UI 隐藏；写请求
  `403 scope_denied`。
- 路径三环、argv 白名单、无 shell、容器白名单、unit 白名单继续在 agent 侧执行。
- 限流/大小上限/超时/审计在 agent 侧也做一遍，不能只信 panel。
- Panel BFF 只允许代理已注册节点；禁止任意 URL 代理（SSRF）。
- 代理要处理 Cookie/CSRF/CSP/WS Origin/跳数头；直连和转发不能绕过 B 的登录。
- 第三方 app 的 token 有 scope、过期、可吊销；默认禁止 destructive。

---

## 8. 分阶段计划

### P0 · 契约与分类（先做，不写业务代码）

交付：

- 本文职责矩阵 + §0.1 P0 决议定稿；`docs/design/agent-api.md` + OpenAPI 3.1 初稿；
  `docs/design/agent-data-ownership.md` 表/迁移分类；`docs/design/multi-panel-clients.md`
  多客户端/租约/批量语义；`docs/design/node-identity-enrollment.md` 节点身份/注册设计。
- 40 个迁移/表的 owner 分类表；跨库外键清单。
- 认证/审批 token 格式、错误码、严格幂等、job/SSE 约定；`approval_consumed` 与
  “幂等先于审批”的消费顺序；`idempotency_keys` 唯一键与并发/异参语义。
- 多客户端身份、`resource_version`/ETag/`409 version_conflict`、`client_id` 审计。
- 旧版 B panel 的过渡方案（A 只读、租约归旧版 B/迁移执行者、强制升级）；
  per-node token/enrollment 设计。
- 模块切换顺序 + “建表 + fixture 重置”步骤（§0.2、§6.2）；`source=panel|agent`
  仅作开发期 feature flag，不设计旧数据导出/导入工具。

验收（P0 文稿验收）：OpenAPI YAML 可解析、`$ref`/operation 结构检查通过；
职责矩阵经确认，不再出现“panel 也写、agent 也写”的模块；§0.1 七条决议在本计划
中逐条落到阶段/验收，四份 P0 文档作为契约依据（差异在 §12 标注）。§0.2 的
“不做旧数据迁移”已落进 P1–P4 与 §9 验收，全文不再把“旧数据导入/行数校验”写成
待交付项。OpenAPI lint 与 mock health/inventory 契约测试放到 P1 CI，不以 P0
完成为条件。

### P1 · Agent 只读骨架 + 最小节点表

交付：

- agent 新增 loopback HTTP：`GET /v1/health`、`GET /v1/capabilities`、
  `GET /v1/inventory`（主机指标、服务数、已安装应用/站点，能读多少读多少）。
- **多读连接 + 单写客户端**：P1–P5 第二 panel 只读。agent 至少支持多个并发
  只读客户端；capabilities 公布 `clients.write_clients=1`、`multi_client=false`
  （`multi_client` 指多写开关，不是禁止多读）；只读客户端只有 `read` scope，
  不能提交 job/开终端/消费审批，写请求返回 `403 scope_denied`
  （`details.reason=read_only_client`）。若底层连接模型暂不支持多连接，部署上禁止
  第二 panel 接入，不能声称已支持。
- 最小 `nodes` 表落在 panel DB：`node_id`、`name`、`hostname`（可空）、`status`、
  `mode`、`transport`（可空）、`credential_hash`、`credential_prefix`、
  `credential_epoch`、`credential_issued_at`、`enrolled_at`、`last_seen`、
  `last_seen_ip`、`created_at`、`updated_at`。
  `mode` 只表所有权状态，取 `native|legacy_dual_source|migrating|client`；
  `status` 取 `pending|pending_activation|active|revoked|retired`；
  `transport` 先落可空列（`direct|forward|tunnel`），P6 再完整化；不要用 `mode`
  表示 direct/forward。
  `legacy_dual_source` 在 P1 只登记并让 A 只读；租约实现留 P6，租约只由旧版 B/
  迁移执行者持有。home node 同步持久化（`home_node` 列或
  `panel_settings.home_node_id`）。home node 只是 UI 默认值，不产生所有权，也不靠
  “最近心跳”。`os`/`arch`/`agent_version`/`protocol_version`/`labels_json`/
  `revoked_at` 按 node-identity §2.2 同批补可空列。enrollment/凭据轮换表见
  node-identity §4.2；P1 可同批建 `node_enrollments`/`node_credentials`（panel DB）。
- agent SQLite 骨架 + `migrations/node/`：**开发期直接建空库**，P1 可新建
  `node.db` 并重建 `panel.db`，旧表可删/重建，不迁旧表、不导旧行（§0.2）；节点侧
  按目标 schema 一次性建表。建 `idempotency_keys` 与 `approval_consumed` 的 DDL、
  定 `audit_logs`（node 链）writer 接口（P1 只建结构，P2 起落链/消费）。
- `jobs.node` 去掉 `local` 默认值（迁移默认值与 `pkg/protocol` 的 `Job.Node` 默认
  一起改）：提交必须显式 `node_id` 或解析到显式 home node；缺失返回
  `node_required`（BFF 错误码；开发期没有遗留行需要回填，`unresolved` 清单只是
  历史方案，不再产出）。
  `RunJob`/`executor.go` 的 freshest fallback 从写路径移除（`Hub.pick()` 只能用于
  只读诊断，不得决定 job 落点）。
- **严格幂等（P1 只建 DDL）**：P1 只建 `idempotency_keys` 与 `approval_consumed`
  的 DDL（列与唯一键见 §6.1），**没有写端点，不落地消费**；P1 的 API 全是只读。
  P2 file/logs 起才生效/消费：所有创建/提交类写端点以 `Idempotency-Key` 为准，
  唯一键 `(node_id, client_id, method, request_target, idempotency_key)`。同 key
  同 body：进行中返回 202 + 原 job，已完成返回 200 + 原 job，均带
  `Idempotent-Replayed: true`，不重新入队、不重复消费 approval；同 key 不同 body
  返回 `409 idempotency_conflict`（`details.original_request_id`）；不再“完成后换
  key 新建”。
- **per-node token/enrollment 落列/建表（P0 已出设计）**：节点链路凭据用
  `credential_hash`/`credential_prefix`/`credential_epoch`；panel 客户端公钥
  另表 `panel_client_keys`（agent 侧 `client_keys`，见 node-identity §4.6），不混入
  `nodes`。`nodes.credential_hash`/`credential_epoch` 先落列；实现最迟 P5 完成，
  P6 前必须生效。
- panel BFF 增加 `/api/nodes/{id}/inventory` 代理；dashboard 改为读 agent；
  `/api/nodes` 增加 add/remove/test（最小）。

验收：单节点、双节点 inventory 正确；第二 panel 只读由 scope 强制（写 403）；
P1 的多读连接先在 loopback/同机验证，跨机第二 panel 明确不在 P1 范围；
**无旧数据导入**：`node.db` 为空库可用、可由 fixture 写入，旧表删/重建后 P1 仍
跑通；panel 不再靠“最近心跳”猜节点；`jobs.node` 无 `local` 默认值；
`approval_consumed` DDL 存在且主键为 `(client_id, jti)`，`idempotency_keys` DDL
存在且唯一键为 `(node_id, client_id, method, request_target, idempotency_key)`
（幂等/消费语义 P2 起生效）；`nodes` 表在 panel 重启后不丢；OpenAPI lint 与 mock
health/inventory 契约测试在 P1 CI 跑通。

### P2 · file + logs 纵切（首个完整模板）

交付：

- agent 提供文件读写/列表/回收站/压缩/日志 tail/query；策略、快照、审计在 agent。
- **版本从第一天起**：文件用内容哈希 `etag`（`"file:<sha256>"`），写用 `If-Match`
  或 `If-None-Match: *`；目录列表是快照，不对目录做 `If-Match`；冲突返回
  `409 version_conflict`（内容冲突带当前 sha/size）。日志 tail/query 只读：
  tail 用 `Last-Event-ID`/`after_seq` 重连，query 带 `etag` 缓存，不改文件。
- **审批从 P2 起绑定 `client_id + node_id`**：approval token claims 为
  `client_id + node_id + tool + args_hash + risk + actor + exp + jti`；agent 启用
  `approval_consumed(client_id, jti)`（P1 已定 DDL），跨节点/跨客户端重放分别返回
  `approval_node_mismatch`/`approval_client_mismatch`。
- **agent 本地审计链从 P2 起落**：文件/日志的敏感读与所有写都写 node `audit_logs`
  （`client_id`、`node_id`、`approval_jti`、`request_id`、结果、耗时）；panel 只做
  投影索引，不复制链。
- **幂等顺序**：先查 `Idempotency-Key`，命中返回首次结果且不再消费 approval；
  未命中才验/消费 approval，再执行。
- panel 删除本机文件/日志业务逻辑，改为代理；前端页面基本不变。
- 这是第一个完整的“读 + 写 + 回滚 + 审计”闭环。

验收：浏览器新建/上传/chmod/压缩/回收站恢复经 agent；panel 进程不再直接读写
节点文件；agent 重启后状态正确；日志 tail 断线重连；并发写冲突返回 409；
跨节点/跨客户端 approval 重放被拒；node 审计链可校验且带 `client_id`。

### P3 · site 纵切

交付：

- 站点表、版本、证书、备份、回收站按目标 schema 建在 agent DB；六步协议和
  reconciler 在 agent。**不导入旧 panel 行**（§0.2）。
- **版本拆分**：`sp_sites.version` 仍是配置版本（API `config_version`）；新增
  `sp_sites.resource_version` 作为并发版本（API `version`），
  `etag = "site:<id>:<resource_version>"`。每次成功写 `resource_version` +1；
  `sp_site_versions.version`/`base_version` 的配置历史语义不变。BFF 把 panel 旧
  JSON 的 `version` 映射为 API `config_version`，不要原地改名。
- 站点写从 P3 起带 `If-Match`/`expected_version`：更新/删除/恢复缺失前置条件
  返回 `428 precondition_required`，不匹配 `409 version_conflict`；创建用
  `If-None-Match: *`，已存在 `409 already_exists`。
- 审批从 P3 起继续绑定 `client_id + node_id`（`approval_consumed` P1 已建 DDL、P2 起消费）；
  站点创建/改配置/删除/恢复/证书/备份动作全部走该绑定。
- panel 只发“期望站点”与操作，不再持有 pending/version 状态。
- 建表 + 播种：用 fixture/开发数据重置（站点 + 一个版本 + 证书 + 备份各一条典型
  记录，`(site_id, version)` 连续、`config_version` 从 1 起、`resource_version`
  从 1 起）；**不导出旧表、不做行数/sha256 比对**，改为“重置后配置与
  `state/site-conf/<id>.conf` 一致 + `nginx -t` + E2E 通过”。
- 回滚开关：`site.source=panel|agent`，开发期 feature flag（§0.2），P5 随旧 service
  一起删。

验收：建站/改配置/失败回滚/版本恢复/回收站/备份恢复全部经 agent；panel 重启不丢
pending；双节点下站点不串；**fixture 重置后可重建，flag 切回旧调用路径可回滚**；
并发改同一站点返回 409；API 的
`version` 随写递增而 `config_version` 仍对应配置版本；跨节点/跨客户端审批重放被拒。

### P4 · 其余节点模块

按风险从低到高：

1. redis、docker、takeover、system、security、terminal（已经 agent 执行，补 API/状态）。
2. appstore（agent 拥有 manifest/index/安装状态；panel 只触发/展示）。
3. cron（agent 本地 scheduler + job；panel 只定义/展示）。
4. database（agent 拥有 DSN/元数据/备份；panel 不再接触密码）。

每个模块的完成定义（缺一不可）：

- 读、写、长任务、**建表 + fixture/开发数据重置**、回滚（feature flag）、E2E；
  不做旧数据导入与行数/sha 校验（§0.2、ownership §4.0）；
- `resource_version`/ETag/`If-Match`/`409 version_conflict`；文件/不可变记录按
  agent-api §7.5 的例外处理，动作端点用状态机 + approval，不假装有资源版本；
- 审批绑定 `client_id + node_id + tool + args_hash + risk + actor + jti`；
- agent 本地审计落链（含 `client_id`/`node_id`/`approval_jti`）；
- capabilities 声明 read/write/long_tasks/streaming/features/approval；
- 业务版本字段独立：appstore 的 `version` 映射 `app_version`，database 的 `version`
  映射 `engine_version`，各自新增 `resource_version`；cron 没有历史版本列，新增
  `resource_version` 计数器。

不是“只补 API”：没有上述版本/审批/审计/能力声明，模块不算完成。动作型模块
（terminal、services/container 动作）没有资源 body，按 agent-api §7.5 用状态机 +
approval 处理；但审批绑定、审计、capabilities 不可省。

验收：每个模块按完成定义逐项勾选；至少抽 database 与 cron 各跑一次并发写 409、
跨节点/跨客户端审批重放拒绝、审计按 `client_id + node_id` 查询、capabilities 过滤；
每模块能从空库 + fixture 重置后跑通；旧路径在切写后删除或只读（开发期可直接删）。

### P5 · Panel 收缩、AI 与 per-node 身份落地

交付：

- 删除 panel 领域表和领域 service；`internal/modules` 只保留页面/菜单元数据，
  或改为生成的前端路由。同步删除 `migrate.<module>` 的 `source=panel|agent`
  开发 feature flag（§0.2）。
- AI 改为 agent API 的客户端；工具目录按节点 capabilities 生成。
- 前端 API client 走 BFF；节点上下文显式；不再有“全局 chip 但页面不读”的错位。
- **per-node token/enrollment 落地**（P0 已出设计、P1 落列/建表）：每节点独立凭据，
  可吊销/轮换；`nodes` 表记录 `credential_hash`/`credential_prefix`/`credential_epoch`/
  `credential_issued_at`；panel 客户端公钥另表 `panel_client_keys`。全局共享
  token 进入退役流程，P6 前关闭。
- 旧版 B panel 按 P0 决议执行：A 只读，租约只由旧版 B/迁移执行者持有；B 完成
  迁移后切客户端模式。

验收：panel 进程无节点领域写路径；AI 能通过 agent API 完成原有工具调用；
`make lint-arch` 新增“panel 不得 import 节点领域包”规则；per-node 凭据生效且
全局 token 不再可用于新连接；旧版 B 在迁移前不能写。

### P6 · 多写客户端、冲突 UI、批量与 direct/forward 完整化

**只做四类交付**；版本/审批绑定/审计已在 P2–P4 交付，不在本阶段补。

交付：

- **多写客户端**：agent 接受多个 `write` 客户端；客户端注册/scope/吊销；
  `legacy_dual_source`/`migrating` 模式标记与写租约（租约只由旧版 B/迁移执行者
  持有），`client` 模式租约退场；旧版 B 迁移前 A 只读。
- **冲突 UI**：409 三方展示（base/current/mine）、字段级/行级 diff、来源
  （`client_id`/panel 标签/`sub`/时间）、重新加载/在最新版重做/另存副本；
  不自动重试、不 LWW；管理员 `force` 要原因 + 二次确认 + 审计 `forced_overwrite`。
- **批量**：节点页选择节点/固定操作 → 每节点审批 → 并发（默认 3、最大 8）→ 按节点
  聚合/取消；部分失败可解释；没有 `/v1/fleet`。
- **direct/forward 完整化**：节点页配置 direct/forward/tunnel；远程 TLS/mTLS；
  WSS 隧道帧格式、多路复用、背压、超时定稿；BFF 代理不绕过 JWT/approval/scope。

进入条件（P2–P5 已满足才可开工）：

- 每个已迁移模块都有 `resource_version`/ETag/409（文件/不可变记录按 agent-api
  §7.5 例外），不是 P6 才补。
- 审批已绑定 `client_id + node_id`，`approval_consumed` 已运行。
- agent 有本地持久 job、`client_id` 审计链、per-node token/enrollment。
- `nodes` 表已持久化，能配置 home node、`transport`（direct/forward/tunnel）和
  节点链路凭据；panel 客户端凭据在 `panel_client_keys`，不混入 `nodes`。

验收：A、B 两个 panel 同时连接同一 agent，并发修改同一站点得到 409 并可重试；
B 只跑 agent 与 B 跑完整 panel 两种形态都能被 A 管理；批量部分失败可解释；
B 离线/重启/升级不串数据；冲突 UI 能展示来源与字段差异；direct/forward/tunnel
各跑通；P2–P4 已交付的审批/审计在并发写下仍成立（回归）。

### P7 · 稳定化

- 备份/恢复演练、fixture 清库重建演练、panel/agent 独立升级、版本协商、24h 浸泡。
- 1C1G 内存/CPU 测量；agent API 延迟；批量并发上限。
- 安全测试：路径逃逸、SSRF、token 重放、跨节点/跨客户端审批、per-node 凭据
  轮换/吊销、幂等窗口边界、WS Origin。
- 文档：agent API、部署模式、备份/恢复与开发数据重置手册、二次开发示例。
  （生产数据迁移手册不在本期范围，见 §0.2。）

---

## 9. 验收清单（跨阶段）

- [ ] P1 `nodes` 表持久化：`node_id`/`name`/`hostname`/`status`/`mode`/`transport`/`credential_hash`/`credential_prefix`/`credential_epoch`/`last_seen`/`last_seen_ip` 齐全；`mode` 只表所有权，`transport` 取 direct/forward/tunnel；panel 客户端凭据在 `panel_client_keys`，不混入 `nodes`；home node 显式持久化；panel 重启不丢节点。
- [ ] P1 agent 只读 HTTP 可用；多个只读客户端可并发；只有一个写客户端；第二 panel 写请求返回 `403 scope_denied`。
- [ ] `jobs.node` 无 `local` 默认值；缺节点返回 `node_required`；`RunJob`/`executor.go` 不对写路径做 freshest fallback。
- [ ] 严格幂等（`idempotency_keys` P1 建 DDL，语义 P2 起生效）：唯一键 `(node_id, client_id, method, request_target, idempotency_key)`；同 key 同 body 进行中 202/原 job、完成 200/原 job，同 key 异参 409；不重复消费 approval、不换 key 新建。
- [ ] per-node token/enrollment 在 P6 前落地，全局共享 token 退役；吊销后旧连接失效。
- [ ] P2 file/logs 从第一天带 ETag/If-Match/409；审批绑定 `client_id + node_id`，`approval_consumed` 按 `(client_id, jti)` 一次性消费（P1 仅 DDL）；agent 审计链落链且可校验。
- [ ] P3 站点 API `version` = `resource_version`，`config_version` 是独立配置版本（开发期新数据从 1 起）；并发写 409。
- [ ] P4 每个模块完成定义包含 `resource_version`/ETag、审批绑定、审计、capabilities；不是只补 API。
- [ ] agent 在 panel 停止时仍能完成已接受的 job（持久 job + 恢复）。
- [ ] panel 重启不取消 agent 上的安装/备份；重连后能读取结果。
- [ ] panel 进程不再直接读写节点文件；所有节点读走 `/v1/inventory` 或资源 API。
- [ ] 不同节点资源隔离：A 的站点/应用/任务不出现在 B 的 agent 上；同一节点的 A/B 两个 panel 看到同一份 agent 状态；写操作只落到显式节点。
- [ ] 审批 token 在另一个节点或另一个客户端重放返回 `approval_node_mismatch` / `approval_client_mismatch`（P2 起生效）。
- [ ] agent 审计可按 `client_id + node_id` 查询；panel 只做投影索引。
- [ ] 同一个 agent 被 A、B 两个 panel 同时管理时，并发写返回 409，不出现 last-write-wins 丢更新；冲突 UI 可重试。
- [ ] B 的完整 panel 在客户端模式下不产生第二份资源数据库；旧版 B panel 迁移前 A 只读，租约只由旧版 B/迁移执行者持有。
- [ ] agent 重启后 inventory 与资源列表一致；旧 job 有明确状态。
- [ ] 开发期不做旧数据迁移：P1 新建空 `node.db`/`panel.db` 可用；每模块能“删库 → 迁移 → fixture/开发数据重置 → 功能/E2E 通过”；旧表可删/重建；不产出旧数据导出/导入工具。
- [ ] 新库备份/恢复可用：`schema_migrations` 与 `node_id` 校验生效；恢复后 `resource_version` 按备份原值回退，旧 etag 的写请求返回 `409 version_conflict`（`details.reason=server_restored`）。
- [ ] 第三方 app 仅凭 agent API + token 完成一次读和一次写（含审批）。
- [ ] `make ci` 在干净树通过；lint-arch 新增边界规则。

---

## 10. 风险与对策

| 风险 | 对策 |
|---|---|
| agent 变成 root 网络服务，攻击面扩大 | 默认 loopback；远程 TLS/mTLS；签名 token；限流；审计；三环策略仍在 agent |
| 开发数据丢失、环境无法复现 | fixture/重置脚本 + 新库备份/恢复；开发库可重置，不承诺旧数据（§0.2）；评审不接收旧数据导入类改动 |
| 有人按旧草案试跑“导出 → 导入 → 行数校验” | §0.2/§6.2 明确不执行；ownership §4.0 已标历史参考；不实现导出工具 |
| panel/agent 版本漂移 | `/v1` 版本、capabilities 协商、最低版本拒绝、升级顺序 |
| 6 万行模块搬迁回归 | 纵切、一次一个模块、旧路径只读保留、契约测试、E2E |
| agent 内存上涨（1C1G） | 分阶段测量；agent DB 只存元数据；大文件流式；Tiny 档 |
| 旧版 B panel 仍拥有资源 DB / 多 panel 并发写 | agent 作为唯一事实源；资源 ETag/If-Match；旧版 B 迁移前 A 只读、租约由旧版 B/迁移执行者持有 |
| `jobs.node` 仍回落 `local` / freshest | P1 去掉默认值，提交必须显式节点；写路径禁止 `Hub.pick()`；契约测试覆盖 |
| 严格幂等实现不完整 | `idempotency_keys` 唯一键 `(node_id, client_id, method, request_target, idempotency_key)` + 结果行；同 key 并发/完成/异参都有回归用例 |
| per-node 身份未落地 | P0 已出设计（node-identity）、P1 落列/建表、P5 落地、P6 门禁；全局 token 只作迁移期兼容并强制轮换 |
| 第二 panel 只读只靠 UI | agent scope 强制 `read`，写返回 `scope_denied`；capabilities 公布 `write_clients=1` |
| 审批/审计语义变化 | panel 决策 + 签名 token + agent 本地审计；`approval_consumed` 先于执行；跨节点索引 |
| AI 工具目录失效 | 由 agent capabilities 生成；按节点过滤；契约测试 |

---

## 11. 决策

### 11.1 已定（2026-12-04 P0 审核）

与 §0.1 同源，下面是决策记录：

1. **事实源/客户端**：agent 是节点领域唯一事实源；多个 panel/第三方 app 是客户端；
   不复制资源表，不做 panel 之间的对表。
2. **传输**：HTTP/JSON + OpenAPI 3.1 为长期契约；P1 只做 loopback HTTP；远程直连
   要求 TLS，NAT/转发走 WSS 隧道；SSE/WS 做流式。
3. **认证**：panel 签发短时 Ed25519 JWT；agent local-admin token（per-node 静态
   break-glass token）仅应急且只允许 loopback；P0 已出 per-node token/enrollment
   设计（`docs/design/node-identity-enrollment.md`），P1 落列/建表，P5 落地。
4. **审批/幂等**：`approval_consumed` 一次性消费 `jti`；先查 `idempotency_keys`
   再验/消费 approval；窗口内同 key 永远返回首次结果，不因 job 完成换 key 新建。
5. **并发版本**：`resource_version` + 强 ETag + `If-Match` + 409；站点
   `sp_sites.version` 保留为 `config_version`，不原地改名，新增 `resource_version`。
6. **多面板**：P1–P5 多读单写，第二 panel 只读；P6 多写 + 冲突 UI + 批量；
   旧版 B 迁移前 A 只读、租约只由旧版 B/迁移执行者持有。
7. **审计**：P1 定 writer/表结构，P2 起首个写模块落链；panel 只做聚合索引。
8. **AI 位置**：本期留在 panel，作为 agent API 的客户端；是否拆独立服务另议。
9. **首个纵切**：file + logs；之后 site。
10. **Panel 形态**：保留 Go BFF + 静态 SPA；先把领域逻辑搬走，不额外引入网关。

### 11.2 仍待定

1. **生产迁移策略（本次不做）**：开发阶段已定不做旧数据迁移（§0.2），只保证新装 +
   fixture/开发数据重置；生产环境将来若要在已有数据上升级，另立项目决定
   in-place 迁移还是只保证新装。
2. **旧版 B 租约细节**：租约 TTL、sunset、强制升级时点；“A 只读、租约归旧版
   B/迁移执行者”的方向已定。
3. **Agent 多客户端上限**：默认 3 是否足够；P6 前用实测定稿。
4. **通用批量命令**：是否新增受限 `host.exec`，还是只开放固定工具；默认关闭，
   开放则必须 argv + allowlist + 超时 + 输出上限。
5. **审批/批量 TTL**：5 分钟默认/10 分钟最大是否够；批量是否放宽到 15。
6. **隧道细节**：WSS 帧格式、多路复用、背压、超时；定稿前远程优先 direct TLS。
7. **`resource_version` 的 PATCH 语义**：哪些资源支持字段级 PATCH，冲突如何合并；
   默认仍用 `PUT` 全量替换。
8. **旧版 B 的识别方式**：人工声明还是版本探测；建议人工声明 + 启动时校验。
9. **job/审计保留期**：7 天/100k 行/10 MiB 等草案值需与 1C1G 存储预算一起定。
10. **AI 是否拆独立服务**：本期不拆，后续按部署形态评估。
11. **Agent API 监听/端口/TLS**：`127.0.0.1:7443` 只是草案；证书签发/轮换/pin
    未定，需要和 install.sh/systemd/firewall 一起定。
12. **客户端生成**：OpenAPI → Go/TS 生成器、CI 校验、版本固定尚未选型。

---

## 12. 当前证据索引

**P0 文档（本轮决策依据）**

- Agent API 契约：[`docs/design/agent-api.md`](../design/agent-api.md)（§3 认证、
  §4 审批、§6.1 幂等、§7 版本/ETag、§8 capabilities/inventory、§16 差异、§17 未决）；
  机器可读契约：[`docs/design/agent-api.openapi.yaml`](../design/agent-api.openapi.yaml)。
- 数据归属/迁移分类：[`docs/design/agent-data-ownership.md`](../design/agent-data-ownership.md)
  （§0 开发阶段不做旧数据迁移、§2 表 owner、§3.3 `node_id`、§4 切换顺序（S1–S3 仅历史参考）、
  §6 缺口；`approval_consumed` 消费阶段已统一为 P2）。
- 多面板/租约/批量：[`docs/design/multi-panel-clients.md`](../design/multi-panel-clients.md)
  （§1.5 旧版 B、§3 并发与租约、§5 批量、§8 阶段边界、附录 A 差异清单）。
- 节点身份/注册：[`docs/design/node-identity-enrollment.md`](../design/node-identity-enrollment.md)
  （P0 已出的 per-node token/enrollment 与凭据轮换/吊销设计，P1 落列/建表、P5 落地）。

**与 P0 文档的对齐说明**

- `approval_consumed`：ownership §2.7.3 与本计划同口径（P1 建 DDL、P2 起消费；复合主键
  `(client_id, jti)`），不再是差异。
- `agent-api.md` §4.6 列出的是审批校验步骤；本计划按多面板文档附录 A #16 明确
  “幂等查找先于审批消费”。实现时以“先查幂等、命中即返回；未命中才验/消费
  approval”为准。
- `agent-api.md` §18 的 P0 lint/mock 验收按本计划拆到 P1 CI；P0 只做 YAML 解析/
  结构检查。
- 批量并发已统一为默认 3、最大 8（`agent-api.md` §14.7/§16、`multi-panel-clients.md`
  §5.4 均已同步，不再是本计划单方口径）。
- `§4.2` 端点表已按 `agent-api.md` §9.4/§9.6 的最终形状；旧 files 动词子路径和
  `/v1/databases/{id}/users` 仅作历史对照。
- `nodes` 字段按 node-identity §2.2/§4.2 对齐：节点链路凭据用
  `credential_hash`/`credential_prefix`/`credential_epoch`，`mode` 表所有权、
  `transport` 表单传输；panel 客户端公钥在 `panel_client_keys`。
- **旧数据迁移**：本计划 §0.2/§6.2 与 ownership §0 同口径——开发阶段不做旧数据
  迁移，只建新表 + fixture/开发数据重置；ownership §4 的导出/导入/行数校验步骤
  只作历史参考，不执行。

**代码与文档证据**

- 模块规模：`internal/modules` 约 62,599 行、`internal/agentcore` 约 16,116 行
  （均含测试；生产代码约 38,608 / 9,740 行，口径为排除 `_test.go`，不含生成代码）。
- agent 只有一个 server：`internal/agentcore/agent.go:41`、`:173-206`；
  断链取消 job：`:265-266`。
- agent 无 inventory：`pkg/protocol/protocol.go:71`（Hello）、`:118`（Snapshot）。
- 远程能力上报缺失：`internal/modules/appstore/hostprobe.go:6` 注释。
- freshest fallback：`internal/core/nodehub/call.go:35`、`:119`；`job.go:26`。
- `jobs.node` 默认 `local`：`migrations/0003_jobs.sql:16`；`pkg/protocol/node.go:15`；
  `internal/jobs/executor.go:132-144`。
- 幂等非严格：`internal/jobs/submit.go:40-52`；索引
  `migrations/0003_jobs.sql:39`。
- 审批不绑节点：`internal/core/approval/context.go:15`；
  `internal/core/approval/approval.go:61-75`；`Approval` 无 node 字段。
- 资源无 node：`migrations/0014_sites.sql`、`0006_appstore.sql`、`0008_cron.sql`。
- 站点 `Site.version` 是配置版本：`internal/site/model.go:46`；元数据更新不移动
  版本：`internal/site/store.go:64-70`；`sp_site_versions`：
  `migrations/0015_site_versions.sql:23-50`。
- 全局 token：`internal/core/nodehub/token.go:20`；roster 在内存：
  `internal/core/nodehub/roster.go:15`；`GET /api/nodes`：
  `internal/api/router.go:187`。
- panel 本地文件/日志：`internal/modules/file`、`internal/modules/logs`。
- 单根共享假设：`docs/design/path-model.md`。
- 现有完成度：`docs/plan/10-完成状态矩阵.md`。
- 开发入口：`docs/plan/11-开发入口与代码地图.md`。

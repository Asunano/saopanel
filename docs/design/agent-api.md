# Agent API 契约（P0 草案）

> 状态：**草案 / 未实现**。基线 `master` HEAD `9d4a759`，2026-12-04。
> 配套机器可读契约：`docs/design/agent-api.openapi.yaml`（OpenAPI 3.1，draft）。
> OpenAPI 只展开代表性端点（health/capabilities/inventory/sites/apps/databases/
> cron/files/jobs/events/terminal），不穷举所有领域动作；端点全貌以本文 §9 为准。
>
> 本文定义 **agent 作为节点领域 server** 的长期 HTTP 契约，不是当前代码的现状描述。
> 当前 agent 只有出站 WSS（`internal/agentcore/agent.go`），没有 HTTP listener；
> 文中的端点、字段、错误码都是 P0 契约，落地按 `docs/plan/12-面板与Agent职责重构计划.md`
> 的 P1–P4 分阶段进行。任何“已实现”的判断以 `GET /v1/capabilities` 和代码为准，
> 不以本文为准。

---

## 0. 一句话

**agent 是节点领域的唯一事实源；panel / 第三方 app 是客户端。**

panel 不再拥有站点、应用、数据库、计划任务等资源表，只做身份、路由、代理、UI
和跨节点编排。多个 panel 可以同时连接同一个 agent；它们不互相复制资源数据库，
靠 agent 的 `version`/`etag` 和事件失效缓存。**禁止的不是“多个面板”，而是
“多个事实源”。**

本文只定义 **agent API**。panel 自己的 `/api/*` 是 BFF 外观，不是本契约的一部分；
BFF 如何鉴权、如何映射错误见 §14。

---

## 1. 设计原则

1. **agent 拥有节点资源状态和读写。**
   站点、应用、计划任务、数据库元数据、证书、备份、回收站、job、审计都在 agent；
   panel 只缓存 observed state。
2. **panel 是 BFF，不是第二个后端。**
   panel 保留登录、会话、RBAC、2FA、CSRF、限流、入口门禁、面板 TLS；
   它不直接读写节点文件、不直接连节点数据库 DSN、不直接执行宿主命令。
3. **多客户端是一等公民。**
   每个 panel / 第三方 app 有自己的 `client_id`、签名 key 和 scope；
   agent 用 `client_id` 审计，用 `version`/`etag` 串行化并发写。
4. **默认 loopback，默认拒绝。**
   agent API 默认只监听 `127.0.0.1`；远程直连必须显式开启 TLS；
   所有写操作要求签名 token + approval token；agent 侧再做一次白名单和路径校验。
5. **契约优先。**
   先有 OpenAPI，再生成 Go/TypeScript 客户端；不手写两套 DTO。
   未知字段、未知端点、未知事件必须有明确的降级规则（§12）。
6. **不把安全边界下放。**
   用户/会话/RBAC/2FA/CSRF 永远在 panel；agent 只认“已注册签发者签的短时 token”
   和“panel 已决策的 approval token”。agent 不做用户管理，也不做审批 UI。

---

## 2. 传输、版本与部署边界

### 2.1 HTTP/1.1 + JSON

- 协议：HTTP/1.1，`Content-Type: application/json; charset=utf-8`。
- 路径前缀：`/v1`。所有端点都在 `/v1` 下；`/v1` 之外不提供业务端点。
- 请求/响应体：UTF-8 JSON；字段名 `snake_case`；时间用 RFC 3339（`2026-12-04T02:54:44Z`）。
- 不使用 HTTP/2 作为契约要求；HTTP/1.1 keep-alive 即可。反向代理不得缓冲 SSE
  （见 §2.2）。
- 二进制端点（文件下载、备份下载、镜像导出）返回 `application/octet-stream`，
  不使用 JSON 信封；错误仍用 JSON 信封（§5.3）。
- 所有 JSON 端点返回统一信封（§5）；SSE/WS 是显式例外（§5.3）。

### 2.2 流式：SSE 与 WebSocket

| 用途 | 传输 | 端点 |
|---|---|---|
| job 进度/日志 | SSE | `GET /v1/jobs/{id}/events` |
| 节点事件（资源变更、job 状态） | SSE | `GET /v1/events` |
| 日志 tail | SSE | `GET /v1/logs/tail` |
| 容器日志 follow | SSE | `GET /v1/containers/{id}/logs/stream` |
| 终端 PTY | WebSocket | `GET /v1/terminal?ticket=…` |

SSE 约定：

- `Content-Type: text/event-stream; charset=utf-8`
- `Cache-Control: no-cache`
- `Connection: keep-alive`
- `X-Accel-Buffering: no`（告诉 nginx 不要缓冲）
- 每条事件：`id: <int64>`、`event: <name>`、`data: <json>`，空行结束。
- 心跳：每 15 秒一行 `: ping`。
- 断线重连：客户端带 `Last-Event-ID`（浏览器 `EventSource` 自动带）或
  `?after_seq=`；agent 从下一条开始补发。游标过期时发 `event: reset`，客户端必须
  重新拉取资源/清单，不能假装连续。
- SSE 的 HTTP 状态在流建立时已经发出；流中错误用 `event: error`，随后关闭。
  客户端必须同时检查 HTTP 状态和流内 `error` 事件。

WebSocket 只用于终端（§11.3）。不在 WS 上承载普通 CRUD；不要用 WS 替代 SSE。

### 2.3 直连 TLS 与转发 WSS 隧道

三种部署形态：

| 形态 | 路径 | 要求 |
|---|---|---|
| 同机 loopback | panel → `http://127.0.0.1:<port>/v1` | 默认；不要求 TLS；token 仍必须 |
| 远程直连 | 客户端 → `https://<node>:<port>/v1` | 显式开启；TLS 1.2+（优先 1.3）；推荐 mTLS |
| 远程转发 | 客户端 → panel BFF → WSS 隧道 → agent | panel 已登录；隧道只做传输 |

规则：

- agent 默认只 bind `127.0.0.1`。配置为非 loopback 地址时，**没有 TLS 配置就拒绝启动**，
  不允许“先明文跑起来再补证书”。
- 直连 TLS 的证书校验必须开启；禁止 `InsecureSkipVerify`。mTLS 是可选项，
  但推荐用于 panel ↔ agent 的机器身份。
- 转发 WSS 隧道：agent 主动连 panel（现有方向），panel 在已认证的 WSS 上多路复用
  HTTP 请求/响应/流。隧道是**传输方式**，不改变 `/v1` 语义、不绕过 JWT/approval、
  不改变事实源。隧道帧格式不在本文定稿（§17 Q2）。
- 直连和转发共用同一套 `/v1`；客户端不需要两套 API。

### 2.4 版本

三个版本号，不要混：

| 名称 | 示例 | 含义 |
|---|---|---|
| `api_version` | `v1` | HTTP 契约版本；路径前缀 |
| `protocol_version` | `1` | agent ↔ panel 的 WSS 帧协议（`pkg/protocol.Version`） |
| `agent_version` | `0.2.0` | agent 二进制 semver |

- 破坏性变更升 `/v2`；**不得在 `/v1` 原地删除、改名、改类型、改语义**。
- 允许的 `/v1` 变更：新增可选字段、新增端点、新增事件类型、新增错误码、
  新增 enum 值（客户端必须容忍未知 enum 值，安全决策除外）。
- 弃用：响应头 `Deprecation: true`、`Sunset: <HTTP-date>`、
  `Link: <successor>; rel="deprecation"`；至少保留 6 个月或 2 个 minor release。
- `GET /v1/capabilities` 返回 `api_version`、`protocol_version`、`agent_version`、
  `min_client_version`；panel 先读 capabilities，再决定是否调用（§12）。

### 2.5 监听与端口（草案）

- 默认：`127.0.0.1:7443`。端口是**草案值**，实现时由 `agent.api.listen` 配置覆盖；
  不要把它写死到 panel。
- 远程直连：显式配置 `agent.api.listen: 0.0.0.0:7443` + TLS 证书/key；
  或只 bind 具体网卡地址。`listen` 是实际 bind，Hello/panel 使用的对外地址由
  `agent.api.advertise`（host:port 或 https URL）给出；wildcard bind 必须配置
  advertise，否则启动失败。
- 同机 panel 走 loopback；远程节点优先 WSS 隧道，确实需要直连才开 TLS。
- P1 之前 agent 不监听任何端口；本文的端点从 P1 开始逐个出现。

### 2.6 请求/响应大小与超时（默认值）

| 项 | 默认 | 备注 |
|---|---|---|
| JSON 请求体 | 1 MiB | 文件上传/写入走专门端点 |
| JSON 响应体 | 4 MiB | 超过必须分页/截断，不能静默截断 |
| 文件读 | 16 MiB | `max_bytes` 可降到更小；更大走下载 |
| 文件写 | 4 MiB | 更大走两阶段上传（§11.2） |
| 文件上传 | 2 GiB | 流式；两阶段 |
| 日志查询 | 2000 行 / 4 MiB | `truncated` 标记 |
| SSE 单事件 | 64 KiB | 超长日志行截断并标记 |
| 终端单帧 | 64 KiB | 超过拒绝 |
| 普通请求超时 | 30 s | 长任务返回 202，不占请求 |
| 终端 idle / lifetime | 10 min / 30 min | 与现有 terminal 模块一致 |

这些值由 capabilities 的 `limits` 公布；客户端不得假设。

---

## 3. 认证

### 3.1 Panel 签发短时 Ed25519 JWT

- 算法：Ed25519（`alg=Ed25519`，JWT header `typ=JWT`，`kid` 指向 panel 的公钥 id）。
- 签发者：已注册的 panel / 第三方 app。每个客户端有自己的 key pair。
- agent 配置**信任的 panel 公钥列表**：`client_id`、`kid`、`public_key`、允许的 scope、
  `enabled`、可选的 `node_ids`（空 = 全部节点）。agent 不信任未注册的签发者。
- 密钥轮换：允许多个 `kid` 重叠；新 token 用新 `kid`，旧 key 至少保留到旧 token
  全部过期（`exp` + skew）后再移除。移除旧 key 不需要改 API 版本。
- mTLS 可选：启用时证书 CN/SAN 映射到 `client_id`，作为机器身份的第二因子；
  仍需 JWT + scope，不能用 mTLS 替代应用层 token。
- **节点凭据与 panel 客户端凭据分离**：agent 的 node token/enrollment 不是 panel
  客户端 JWT；enrollment 流程见 `docs/design/node-identity-enrollment.md`，本文不展开。
- 传输：`Authorization: Bearer <compact JWT>`。
- 有效期：`exp - iat <= 15 min`；推荐 5 min。panel 每次请求前签发或复用短时 token。
- 时钟偏差：±60 s；`iat` 不得晚于当前时间 +60 s。

### 3.2 Claims

| claim | 必需 | 含义 |
|---|---|---|
| `iss` | 是 | panel 的 issuer id（已注册） |
| `aud` | 是 | `agent:<node_id>`；agent 必须匹配自己的 node id |
| `client_id` | 是 | 客户端 id；审计和多客户端隔离的主键 |
| `sub` | 是 | 用户/服务主体；panel 的用户名或 `service:<name>` |
| `role` | 是 | `admin` / `operator` / `viewer` / `service`；**仅审计，agent 不用它做授权** |
| `scopes` | 是 | 字符串数组；agent 真正执行的粗粒度能力检查 |
| `node_id` | 是 | 目标节点；必须等于 agent 的 node id |
| `iat` | 是 | 签发时间（unix 秒） |
| `exp` | 是 | 过期时间（unix 秒） |
| `jti` | 是 | 唯一 id；用于审计/关联，不是一次性消费 |
| `client_version` | 否 | 客户端版本，便于排障；不用于安全决策 |

**为什么 `role` 不授权**：RBAC 是 panel 的职责。panel 在签发时把 role 映射成 scopes；
agent 只检查“这个客户端有没有这个能力”，不重新实现“admin 能不能改站点”。
否则每台 agent 都要维护一份角色矩阵，和 plan 12 的非目标冲突。

### 3.3 Scope 词表

| scope | 覆盖 |
|---|---|
| `inventory:read` | `/v1/inventory`、主机摘要 |
| `sites:read` / `sites:write` | 站点、版本、证书、备份、回收站 |
| `apps:read` / `apps:write` | 应用目录、安装/升级/启停/卸载 |
| `databases:read` / `databases:write` | server/database/user/backup |
| `cron:read` / `cron:write` | 计划任务与运行历史 |
| `files:read` / `files:write` | 文件浏览/读写/上传/压缩/回收站 |
| `logs:read` | 日志 source/tail/query |
| `services:read` / `services:write` | systemd 服务与进程 |
| `containers:read` / `containers:write` | Docker 容器/镜像/网络/卷/compose |
| `redis:read` | Redis 状态 / keyspace / key 只读详情（无写 scope） |
| `security:read` / `security:write` | 基线/SSH/防火墙/端口 |
| `jobs:read` / `jobs:write` / `jobs:cancel` | job 查询/提交/取消 |
| `events:read` | `/v1/events` |
| `audit:read` | 本地审计查询 |
| `terminal` | 终端 ticket + WS |

- 不使用 `*` 通配符。第三方 app 默认只给 `*:read`；`*:write` 要显式授予；
  destructive 默认不授予。
- `local-admin` 是保留 scope，只允许 agent local-admin token（per-node 静态
  break-glass token）使用（§3.4）；
  panel 签发的 JWT 带 `local-admin` 一律拒绝（`scope_denied`）。
- scope 检查在路由匹配后、body 解析前做；没有 scope 的请求不进入审批流程。

**与 `multi-panel-clients.md` §2.3 的 coarse scope 对应**（wire value 以本表为准；
coarse 名称只是策略分类，不直接出现在 JWT 的 `scopes` 数组里）：

| multi-panel coarse | agent-api wire scopes |
|---|---|
| `read` | 所有 `*:read` + `inventory:read` + `events:read` + `jobs:read` |
| `write` | 对应领域的 `*:write` + `jobs:write`（非破坏性）；仍需 approval |
| `destructive` | destructive 端点：`*:write` + `jobs:write` + approval + `confirm` |
| `job` | `jobs:read` + `jobs:write` + `jobs:cancel` |
| `terminal` | `terminal` |
| `local-admin` | 仅 local-admin token（per-node 静态 break-glass）；panel JWT 不得携带 |

只读客户端（P1–P5 第二 panel）拿 `read` 映射的集合；写请求返回
`403 scope_denied`，`details.reason=read_only_client`。agent 不按 `role` 猜权限。

### 3.4 Agent local-admin token（per-node 静态 break-glass token）

- 用途：agent 启动/应急/本地 CLI；不用于浏览器，不用于日常 panel 请求。
- **它不是 `/agent` 的节点链路凭据**：节点 enrollment 与凭据见
  `docs/design/node-identity-enrollment.md`；两者主体、传输和吊销路径都不同。
- 形态：至少 32 字节随机值；引导文件是 `etc/agent/api.token`（目录 `1770（sticky）root:saopanel`，
  文件 `0640 root:saopanel`），启动时读入内存后做常量时间比较，
  `Authorization: Bearer <token>`。不写日志、不进 URL。
- 权限口径（`docs/design/path-model.md` §4）：`saopanel` 组只能**读**这个文件，写权限在
  agent（root）手上；面板需要它才能调用本节点 API，所以它必须组可读。同目录的
  `agent.yaml` 与节点凭据 `token` 是 `0600 root:root`，面板既不可读也不可写；面板
  在 `etc/agent/` 里唯一能写的文件是自己的审批公钥 `panel_ed25519.pub`（`0644`）。
  目录的 sticky 位把这份授权封在这里：面板能建自己的公钥、能读 token，但**不能**
  rename/unlink root 所有的 `agent.yaml` 与 `token`（`0770` 做不到这一点，等于把
  节点身份交给面板替换）。`api.token` 本身仍由 agent 在加载时 chmod 0640 兜底。
- 只接受来自 loopback 的请求；通过隧道/非 loopback 使用一律拒绝。
- 映射为 `client_id=local`、`sub=static`、`role=admin`、`scopes=[local-admin]`。
- 为了应急可用，local-admin token **跳过 approval token**，但每次使用写一条
  `severity=critical` 的审计事件；审计里带 `auth=static`。
- 可单独吊销（删除/替换文件 + 重启或 SIGHUP）；panel 的 node token 与它不是一个东西。
- local-admin token 不能用于浏览器；终端也必须用 panel 签发的 ticket/JWT。它本身是 root
  等价秘密，泄露应按主机失陷处理。
- local-admin token 与节点 enrollment 凭据分离；enrollment 见
  `docs/design/node-identity-enrollment.md`。

### 3.5 认证失败码

| code | HTTP | 含义 |
|---|---|---|
| `unauthenticated` | 401 | 没有 `Authorization` |
| `token_invalid` | 401 | 签名/格式/`kid`/`iss` 不合法 |
| `token_expired` | 401 | `exp` 已过或 `iat` 太远 |
| `unknown_issuer` | 401 | `iss`/`kid` 不在信任列表 |
| `node_mismatch` | 403 | `aud`/`node_id` 不是本节点 |
| `scope_denied` | 403 | token 有效但缺 scope |

请求 JWT 的 `jti` **不是一次性**的：一个 token 在 5 分钟内会承载多个请求，
把它做成一次性会破坏正常并发。防重放靠短过期、TLS/loopback、`client_id` 审计。
一次性的是 approval token 的 `jti`（§4）。

---

## 4. 审批（Approval）

### 4.1 流程

```text
浏览器/AI/第三方
  → panel 鉴权 + RBAC + 2FA + CSRF
  → panel 展示“将要做什么”（argv/路径/影响）
  → 人批准
  → panel 签 approval token（Ed25519 JWT）
  → panel 用同一个 client key 签请求 JWT
  → 请求带 Authorization + X-Approval-Token + Idempotency-Key
  → agent 先按 Idempotency-Key 查找：命中直接回放，不校验/不消费 approval
  → 未命中才验签、绑参数、一次性消费 jti、执行、写本地审计
```

- **审批决策永远在 panel**。agent 不提供“待审批列表”，不提供“批准/拒绝”端点，
  也不判断用户角色。agent 只验证“这张 approval token 是否由可信 panel 签发、
  是否绑定这次请求、是否没用过”。
- 一个 approval token 只授权**一次请求**；重试应复用同一个 `Idempotency-Key`
  （job/资源创建强制；带 `If-Match` 的 `PUT`/`DELETE` 可用版本前置条件），
  否则重新审批。
- 不做“全部批准”。批量操作由 panel 逐节点、逐操作审批；agent 没有 batch approve。

#### 4.1.1 中间件顺序：幂等先于审批

写路径的固定顺序（顺序错了就会出现“同 key 重试返回 `approval_replayed`”）：

1. 认证请求 JWT，检查 `client_id` 与 scope。
2. 解析 method/path/body，计算 body SHA-256 与 approval 的 `args_hash` 候选值。
3. **按 `Idempotency-Key` 查找**，作用域 `client_id + method + request_target`：
   - 命中且 body 相同：直接返回首次结果；job 返回 `200 + job`，加
     `Idempotent-Replayed: true`。**不校验、不消费 approval**。
   - 命中但 body 不同：`409 idempotency_conflict`，同样不消费 approval。
   - 未命中：继续第 4 步。
4. 校验 approval token：签名、`client_id`/`node_id`/`tool`/`risk`/`args_hash`/`exp`；
   记录 `approval_id` 供审计与 `approval_consumed` 关联。
5. 在**同一个 SQLite 事务**里：
   - `INSERT INTO approval_consumed(...)`；同一 `client_id` 的 `(client_id, jti)`
     主键冲突 → 回滚并返回 `409 approval_replayed`；
   - 有 key 时写入 `idempotency_keys` 行（key、`body_sha256`、`request_id`、目标资源
     或 job 占位）；长任务同时写 `jobs` 行（`status=queued`）。
     无 key 时省略幂等占位，只做 approval 消费 + 业务写。
   两者要么都成功，要么都回滚；不允许“approval 已消费但幂等键没落”或反过来。
6. 事务提交后执行；执行结果写回幂等行和 job 行。
7. 如果进程在第 5 步之后、执行之前崩溃：幂等行是 `pending`，同 key 重试返回原
   job/占位（`202` 或 `200`），**不会再次消费 approval**；恢复任务把 `pending`
   标成 `interrupted` 或继续执行，由 job kind 的恢复能力决定。

没有 `Idempotency-Key` 的端点（例如带 `If-Match` 的 `PUT`/`DELETE`）：approval
消费、版本前置条件检查和业务写必须在同一个事务里；如果响应丢失，客户端重试会因
版本已移动得到 `409 version_conflict`，需要重新读取版本并重新审批。这也是 job
创建端点强制 `Idempotency-Key` 的原因。

`approval_replayed` 只用于：同一 `client_id` 下，不同 `Idempotency-Key` 复用了
同一 approval token，或没有幂等命中却再次消费同一个 `jti`。**同 key 重试不得返回
`approval_replayed`。**

同一 `Idempotency-Key` 带着两个不同 approval 并发到达时：第一个事务插入
`idempotency_keys` 成功并消费自己的 approval；第二个事务唯一键冲突后回读首行，
返回首个结果/原 job，**第二个 approval 不消费**（保持未使用直到过期/吊销）。

### 4.2 Approval token claims

| claim | 必需 | 含义 |
|---|---|---|
| `iss` | 是 | 签发 panel |
| `aud` | 是 | `agent:<node_id>` |
| `client_id` | 是 | 必须与请求 JWT 的 `client_id` 相同 |
| `approval_id` | 是 | panel 侧 `approvals.id`；写审计与 `approval_consumed` 关联 |
| `tool` | 是 | 操作 id，例如 `sites.update`（§4.5） |
| `args_hash` | 是 | `sha256:<hex>`，绑定 method + path + 原始 body（§4.3） |
| `node_id` | 是 | 必须等于 agent 的 node id |
| `actor` | 是 | 最终用户/服务主体，写审计 |
| `role` | 否 | 审计用 |
| `risk` | 是 | `write` / `destructive`，必须与操作声明一致 |
| `iat` | 是 | 签发时间 |
| `exp` | 是 | 过期时间；默认 5 min，最大 10 min |
| `jti` | 是 | 一次性消费 id；在 `client_id` 范围内唯一；agent 存到 `exp + skew` 之后 |
| `reason` | 否 | 审批理由，审计用 |

签名算法同样是 Ed25519；agent 用同一个 panel 信任列表验签。approval token 不是
session，不能拿它调用第二个端点。它绑定 `client_id + node_id`，**不绑定传输方式**：
同一 client/node 通过 direct、forward 或 tunnel 都可以使用同一张 token。

### 4.3 `args_hash`：绑定原始字节，不重新序列化

```text
canonical = method + "\n" + path_with_query + "\n" + raw_body_bytes
args_hash = "sha256:" + hex(SHA-256(canonical))
```

- `path_with_query` 是请求行里的 path + `?query`（原样，不做排序）。
- `raw_body_bytes` 是 HTTP body 的原始字节；GET/DELETE 无 body 时为空。
- **不重新序列化 JSON**。panel 必须对“将要发送的同一份字节”计算哈希；
  重试时字节必须完全一致，否则 approval 不匹配。
- 这样做的理由：JSON key 顺序、数字精度、空白都可能被不同语言重新编码；
  用原始字节最不容易出现“panel 算的哈希和 agent 算的不一样”。
- 与现有 `internal/core/approval.HashArgs` 的差异见 §16；旧 approval 不能直接用于
  agent API，panel 需要新增一个 agent 专用 hasher。

### 4.4 传递方式：统一用 header

**全文统一：approval token 放在 `X-Approval-Token` 请求头。**

- 不接受 body 里的 `approval` 字段；出现即 `args_invalid`，`details.field=approval`。
- BFF 如果收到旧客户端的 body `approval`，由 BFF 提取并改放到 header，再转发给 agent。
- 文件上传/两阶段上传：approval 绑定上传元数据（path/size/sha256），不绑定 2 GiB body；
  见 §11.2。
- SSE/WS 建立后不再重复带 approval；approval 只作用于建立流的那次请求。

### 4.5 `tool` 命名

`tool` 是**领域操作 id**，不是 131 个 panel 工具名的镜像。命名规则：
`<domain>.<verb>` 或 `<domain>.<subresource>.<verb>`，例如：

```text
sites.create            sites.update             sites.delete
sites.version.restore   sites.certificate.issue  sites.backup.create
apps.install            apps.upgrade             apps.uninstall
databases.server.create databases.user.create    databases.backup.restore
cron.create             cron.run                 files.write
files.upload            files.delete             services.restart
containers.delete       images.pull              redis.key.delete
security.ssh.harden     security.firewall.apply  terminal.open
jobs.create             jobs.retry
```

端点与 `tool` 的对应关系写在每个端点的 `x-saopanel.approval_tool` 里（OpenAPI）。
agent 必须校验 `tool` 与路由匹配；不匹配返回 `approval_tool_mismatch`。

### 4.6 消费与重放

agent 按顺序校验，任何一步失败都返回对应 code，不执行：

1. 请求 JWT 有效，且 `client_id` 已认证。
2. 请求 JWT 的 scope 覆盖该操作；否则 `scope_denied`（在消费 approval 之前）。
3. approval token 签名有效，`iss`/`kid` 在信任列表。
4. `aud`/`node_id` == 本节点；否则 `approval_node_mismatch`。
5. `client_id` == 请求 JWT 的 `client_id`；否则 `approval_client_mismatch`。
6. `tool` == 当前路由的操作 id；否则 `approval_tool_mismatch`。
7. `risk` == 当前操作声明；否则 `approval_risk_mismatch`。
8. `args_hash` == 对本次请求原始字节计算的哈希；否则 `approval_args_mismatch`。
9. `exp` 未过；否则 `approval_expired`。
10. `(client_id, jti)` 未消费；原子插入 `approval_consumed`；复合主键冲突则
    `approval_replayed`。表结构见 §4.6.1。

第 10 步必须在执行前完成，且与幂等占位/业务写在同一事务边界内（§4.1.1）。
**跨节点、跨客户端（用别人的 approval token）、跨 tool、改参数、重复使用同一
`client_id` 的 `jti` 都必须失败**；不同 client 各自签发的相同 `jti` 不冲突。
同 key 重试在 §4.1.1 第 3 步已命中，不会走到第 10 步，因此不会返回 `approval_replayed`。

#### 4.6.1 `approval_consumed`

agent DB 表，只用于本地防重放；不复制 panel 的 `approvals` 决策表。
表名与列名以 `docs/design/agent-data-ownership.md` §2.7.3 为准。

| 列 | 类型 | 说明 |
|---|---|---|
| `jti` | TEXT NOT NULL | approval token 的 `jti`；与 `client_id` 组成主键 |
| `approval_id` | TEXT NOT NULL | panel `approvals.id`；用于审计/对账 |
| `client_id` | TEXT NOT NULL | 消费该 token 的客户端；与 `jti` 组成主键 |
| `node_id` | TEXT NOT NULL | 本节点 id；防止跨节点复用 |
| `tool` | TEXT NOT NULL | 领域操作 id |
| `args_hash` | TEXT NOT NULL | `sha256:<hex>`，绑定本次请求字节 |
| `consumed_at` | INTEGER NOT NULL | unix 毫秒 |
| `exp` | INTEGER NOT NULL | approval 的过期时间；用于清理 |

- 主键：`PRIMARY KEY (client_id, jti)`。同一 client 的 `jti` 冲突 → `approval_replayed`；
  不同 client 的相同 `jti` 不冲突（多 panel 合法）。
- 建议索引：`CREATE INDEX approval_consumed_exp ON approval_consumed(exp)`；
  定期删除 `exp < now - skew` 的行。
- 插入与幂等占位/业务写在同一个事务；失败回滚，不能留下“已消费但未执行”的行。
- `approval_id` 只做字符串关联，不建跨库外键（panel 库与 agent 库分离）。

### 4.7 哪些端点需要 approval

默认规则：

- `risk=read`：不需要。
- `risk=write`：需要 approval token。
- `risk=destructive`：需要 approval token，且请求必须带 `confirm` 字段；
  `confirm` 等于目标名（site id、database name、container id、unit、path 等），
  并参与 `args_hash`。
- 例外（必须显式写在端点表里）：
  - `POST /v1/jobs/{id}/cancel`：不需要 approval。取消是降低风险的动作；
    要求审批会延迟止损。仍需 `jobs:cancel` scope。
  - `POST /v1/security/firewall/changes/{id}/undo`：不需要 approval。
    撤销防火墙变更同样是止损动作；仍需 `security:write`。
  - agent local-admin token（per-node 静态 break-glass token）：跳过 approval，但只允许
    loopback（§3.4）。
  - `GET`/SSE/WS 读流：不需要 approval。
- 终端：`POST /v1/terminal/sessions` 需要 approval（`tool=terminal.open`），
  因为它是 root 等价交互；ticket 本身是一次性的，但审批绑定 target/shell。
  它是 destructive 的例外：需要 approval，但不要求 `confirm`（审批 UI 已展示
  target/shell）。这是本契约的选择，和现有 panel“admin 直接开终端”不同（§16）。

每个 destructive 端点的 `confirm` 目标在 §9 的边界说明里给出；没有特别说明时，
`confirm` 等于路径/查询里的资源 id 或 name（例如 site id、backup id、trash id）。
对于没有单一目标 id 的动作（如 image prune、firewall apply），`confirm` 是固定字符串
或 dry-run 返回的 token；实现必须在端点 schema 里写清楚，不能省略。

---

## 5. 统一信封与错误码

### 5.1 信封

```json
{
  "ok": false,
  "data": null,
  "error": {
    "code": "version_conflict",
    "message": "site blog is at version 8, expected 7",
    "details": {
      "resource": "site:blog",
      "expected_version": 7,
      "current_version": 8,
      "current_etag": "\"site:blog:8\"",
      "current": { "id": "blog", "version": 8 }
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

约定：

- `ok`、`data`、`error`、`request_id`、`meta` 五个字段**总是存在**。
- 成功：`ok=true`，`error=null`，`data` 是结果。
- 失败：`ok=false`，`data=null`，`error` 非空。
- `request_id` 顶层和 `error.request_id` 必须相同：
  - 顶层给成功响应和通用日志；
  - `error.request_id` 给“只记录 error 对象”的客户端/网关。
- `meta.audit_id` 是本次请求在 agent 本地审计链里的 id；只读请求也有。
- `meta.elapsed_ms` 是服务端处理时间；不包含网络。
- `error.message` 是给人看的，可能本地化；客户端**只按 `code` 分支**。
- `error.details` 是机器可读的补充；不得包含密码、DSN、私钥、token 原文。

### 5.2 成功/失败示例

```json
{ "ok": true, "data": { "id": "blog" }, "error": null,
  "request_id": "req_01J8Z3K4Q9",
  "meta": { "request_id": "req_01J8Z3K4Q9", "audit_id": "aud_01J8Z3K4QA",
            "node_id": "n_7f3a", "api_version": "v1", "elapsed_ms": 3 } }
```

```json
{ "ok": false, "data": null,
  "error": { "code": "approval_required", "message": "sites.update needs an approval token",
             "details": { "tool": "sites.update", "risk": "write" },
             "request_id": "req_01J8Z3K4Q9" },
  "request_id": "req_01J8Z3K4Q9",
  "meta": { "request_id": "req_01J8Z3K4Q9", "audit_id": "aud_01J8Z3K4QA",
            "node_id": "n_7f3a", "api_version": "v1", "elapsed_ms": 1 } }
```

### 5.3 非 JSON 响应

- 文件/备份/镜像下载：成功时是 `application/octet-stream`，没有信封；
  失败时仍是 JSON 信封。
- SSE：建立流之前失败 → JSON 信封 + 4xx/5xx；建立之后失败 → `event: error`。
- WS：升级之前失败 → JSON 信封 + 4xx；升级之后失败 → `{"type":"error",...}` 帧，
  然后 close code 1011/1008。
- `204 No Content` 只用于没有返回体的动作；本契约尽量返回 200 + 小对象，
  避免客户端分叉。

### 5.4 稳定错误码

以下是 **agent API 的稳定 code 列表**。新增 code 是兼容变更；删除/改名是破坏变更。
HTTP status 是默认映射；个别端点可在 `x-saopanel` 里覆盖，但必须有理由。

| code | HTTP | 可重试 | 含义 |
|---|---|---|---|
| `unauthenticated` | 401 | 否 | 缺少凭据 |
| `token_invalid` | 401 | 否 | 请求 JWT 无效 |
| `token_expired` | 401 | 是（换新 token） | 请求 JWT 过期 |
| `unknown_issuer` | 401 | 否 | 签发者未注册 |
| `node_mismatch` | 403 | 否 | token 不是给本节点的 |
| `scope_denied` | 403 | 否 | 缺 scope |
| `terminal_ticket_invalid` | 401 | 否 | 终端 ticket 无效/过期/已用 |
| `approval_required` | 403 | 否 | 写操作缺 approval token |
| `approval_invalid` | 403 | 否 | approval token 签名/格式无效 |
| `approval_expired` | 409 | 是（重新审批） | approval 过期 |
| `approval_node_mismatch` | 403 | 否 | approval 绑定了别的节点 |
| `approval_client_mismatch` | 403 | 否 | approval 绑定了别的 client |
| `approval_tool_mismatch` | 403 | 否 | approval 绑定了别的操作 |
| `approval_risk_mismatch` | 403 | 否 | approval 的 risk 与操作不符 |
| `approval_args_mismatch` | 403 | 否 | 参数/路径/body 与 approval 不符 |
| `approval_replayed` | 409 | 否 | 同一 `client_id` 的 `(client_id, jti)` 已被消费（且没有同 key 幂等命中） |
| `args_invalid` | 422 | 否 | 字段/枚举/格式不合法 |
| `not_found` | 404 | 否 | 资源不存在 |
| `method_not_allowed` | 405 | 否 | 方法不支持 |
| `unsupported_api_version` | 400 | 否 | 请求了不支持的 `/vN` |
| `payload_too_large` | 413 | 否 | 超过 body/帧/事件上限 |
| `precondition_required` | 428 | 否 | 写已有资源缺 `If-Match`/`expected_version` |
| `idempotency_required` | 400 | 否 | 该端点必须带 `Idempotency-Key` |
| `idempotency_conflict` | 409 | 否 | 同一 key 换了 body |
| `version_conflict` | 409 | 是（读新版本后重试） | 资源版本不匹配 |
| `already_exists` | 409 | 否 | 创建时已存在 |
| `capability_disabled` | 403 | 否 | 功能被配置关闭（如 docker） |
| `capability_unavailable` | 503 | 是 | 依赖不可用（socket/systemd） |
| `path_denied` | 403 | 否 | 三环策略拒绝；`details.reason` 细分 |
| `path_not_found` | 404 | 否 | 路径不存在 |
| `unit_not_allowed` | 403 | 否 | unit 不在允许清单 |
| `container_not_allowed` | 403 | 否 | 容器不在允许清单 |
| `service_conflict` | 409 | 是 | 服务状态冲突 |
| `job_conflict` | 409 | 是 | 同资源已有 job / 闸门忙 |
| `job_not_found` | 404 | 否 | job 不存在或已过保留期 |
| `job_not_cancelable` | 409 | 否 | job 已到终态 |
| `app_not_compatible` | 409 | 否 | 应用/主机不兼容 |
| `certificate_pending` | 409 | 是 | 证书签发中 |
| `firewall_busy` | 409 | 是 | 已有防火墙变更在窗口内 |
| `ssh_busy` | 409 | 是 | 已有 SSH 加固在跑 |
| `rate_limited` | 429 | 是 | 限流/队列满；看 `Retry-After` |
| `timeout` | 504 | 是 | 同步操作超时 |
| `unavailable` | 503 | 是 | agent 子系统未就绪 |
| `internal` | 500 | 是（有限） | 未分类内部错误 |
| `not_implemented` | 501 | 否 | 契约已定义、实现未提供 |
| `tool_not_found` | 404 | 否 | 旧 `tool.call` 兼容路径 |
| `outside_tool_roots` | 403 | 否 | 旧 invoke 路径越界（映射到 `path_denied`） |
| `node_offline` | 503 | 是 | **BFF 层**：节点离线，不是 agent 返回 |
| `node_not_found` | 404 | 否 | **BFF 层**：节点未注册 |

`path_denied.details.reason` 的稳定值：

```text
outside_roots | symlink_leaf | mountinfo_unavailable | not_writable_extension
too_large | dot_entry | protected_path | grant_required | not_writable
```

`details` 的常用键（不是全部）：

| key | 用于 | 说明 |
|---|---|---|
| `field` | `args_invalid` | 哪个字段不合法 |
| `reason=field_read_only` | `args_invalid` | 客户端写了 agent 所有的字段（`version`/`state`/`last_*` 等） |
| `reason` | 多数 403/409 | 机器可读细分；见各 code |
| `resource` | `version_conflict`/`job_conflict` | 例如 `site:blog` |
| `expected_version` / `current_version` / `current_etag` | `version_conflict` | 冲突上下文 |
| `current` / `current_url` | `version_conflict` | 当前资源（≤64 KiB）或读取地址 |
| `quota` / `limit` / `window_sec` / `retry_after_sec` | `rate_limited` | 限流维度；`quota` 是兼容 multi-panel 的可选名 |
| `transport` | BFF 错误 | `direct` / `forward` / `tunnel` |
| `job_id` / `holder_job_id` | `job_conflict` | 冲突 job |
| `reason=read_only_client` | `scope_denied` | P1–P5 第二 panel 只读 |
| `reason=client_limit` | `unavailable` | 客户端数达到上限（multi-panel §2.4） |

### 5.5 与现有 invoke 信封的映射

| 现有 invoke | agent API | 说明 |
|---|---|---|
| `error.msg` | `error.message` | 字段改名；BFF 负责映射回旧 UI |
| `meta.request_id` | 顶层 `request_id` + `meta.request_id` | agent 两处都放 |
| `meta.tool` / `meta.module` | `meta` 里可选的 `tool` / `domain` | 不作为契约必需 |
| `outside_tool_roots` | `path_denied` | 语义相同，code 更通用 |
| `node_offline` / `node_not_found` | 不在 agent code 列表 | 由 BFF 在选节点时返回 |
| `approval_required` / `approval_expired` | 保留 | 但 approval token 格式不同（§4） |

BFF 对旧客户端可以继续返回 `{ok,data,error:{code,msg},meta}`；这是 BFF 的兼容层，
不是 agent API 的形状。

### 5.6 跨文档候选错误码（P6，待定）

`docs/design/multi-panel-clients.md` 还使用了一些 **v1 稳定列表之外**的语义 code。
本契约不静默接受它们；在实现前必须先补进 §5.4，否则只能放在 `details.reason`：

| 候选 code | 建议 HTTP | 来源 | 当前处理 |
|---|---|---|---|
| `drift_detected` | 409 | multi-panel §3.1/§3.3 | 未实现；放 `details.reason` 或 P6 补表 |
| `lease_required` / `lease_held` / `lease_lost` | 409 | multi-panel §3.6 | P6 租约；v1 不返回 |
| `terminal_backpressure` / `stream_backpressure` | 429 / 503 | multi-panel §4.4 | P6 背压；v1 用 `rate_limited` 或关闭连接 |
| `transport_unavailable` / `tunnel_down` | 503 | multi-panel §4.1/§4.4 | BFF 传输层；v1 用 `unavailable`/`proxy_failed` + `details.reason` |
| `unsupported_command` | 422 | multi-panel §5.2 | 批量节点 skipped 的 reason；不是 agent 顶层 code |
| `read_only_client` | — | multi-panel §2.3 | 作为 `scope_denied.details.reason`，不新增顶层 code |

`multi-panel` 的 `force` 覆盖（管理员显式覆盖 + 审计 `forced_overwrite`）不在 v1；
v1 只有 `version_conflict`，没有“强行覆盖”入口（§17 Q14）。

---

## 6. 幂等、分页、限流、超时、上限、ID

### 6.1 幂等

- Header：`Idempotency-Key: <8–128 chars>`，字符集 `[A-Za-z0-9._:-]`。
- 作用域：`client_id + method + request_target`（`request_target` 是规范化 path+query）；
  同时记录 body 的 SHA-256。
- 保留：24 小时（与 plan 01 §4.5 一致）。
- **中间件顺序**：先按 `Idempotency-Key` 查找；命中直接返回原结果，不校验/不消费
  approval；未命中才校验 approval 并消费 `jti`（§4.1.1）。**同 key 重试不得返回
  `approval_replayed`**。
- 相同 key + 相同 body：
  - 第一次：正常执行，返回原状态码（创建 201、job 202、动作 200）。
  - 重放：返回相同状态/体，加 `Idempotent-Replayed: true`。
  - 已完成的 job：返回 200 + job（不是 202），加 `Idempotent-Replayed: true`。
  - 仍在执行的 job：返回 202 + 原 job id，不重新入队、不重新消费 approval。
- 相同 key + 不同 body：`409 idempotency_conflict`，`details.original_request_id`。
- 不同 key + 相同 body：视为新操作（调用方明确要重试）；新 key 需要新的 approval。
- 必需：
  - 所有 `POST` 创建资源；
  - 所有创建 job 的端点（202）；
  - `POST /v1/terminal/sessions`（同一 key 在 ticket 过期前返回同一 ticket）。
- 可选：
  - `PUT`/`DELETE` 已有 `If-Match` 时；有版本前置条件已经能防重复。
- 缺失必需 key：`400 idempotency_required`。
- 超过 24h 后同 key 可能创建新资源；客户端不要用它做长期去重。
- agent DB 使用**独立表** `idempotency_keys`，不再把唯一索引挂在 `jobs` 上：
  `idempotency_keys(node_id, client_id, method, request_target, idempotency_key,
  body_sha256, request_id, status_code, response_body, job_id, created_at, expires_at)`；
  主键/唯一键 `(node_id, client_id, method, request_target, idempotency_key)`。
  `request_target` 是规范化 path+query（不含 host；query 按 key 排序、统一编码），
  `body_sha256` 用于同 key 异参判定；24h TTL，过期行定期清理。
- **并发同 key**：第一个请求插入幂等行并消费 approval；第二个请求插入唯一键冲突后
  重新读取首行，返回首个结果/原 job（`202` 或 `200`），**不消费第二个 approval**。
  同一 key 两个不同 approval 并发到达时，第二个 approval 保持未消费直到过期/吊销。
- **落地阶段**：P1 只建 `idempotency_keys` 与 `approval_consumed` 的 DDL（无写端点、
  不写行）；P2（file/logs 是首批需要“幂等 + 审批”的写端点）起生效/消费；之后所有
  阶段复用。
- **幂等占位与 approval 消费的原子关系**：创建 job/资源的写，在第 5 步的同一个
  SQLite 事务里插入 `approval_consumed` 与 `idempotency_keys` 行（含 `body_sha256`、
  `request_id`、job/resource 占位）；两者要么都提交，要么都回滚。
  执行结果异步写回 `idempotency_keys` 和 job 行。响应丢失时同 key 重试返回原
  job/结果，不会二次消费 approval。

### 6.2 分页

- 查询参数：`limit`（默认 50，最大 200）、`cursor`（不透明字符串）。
- 响应：`data.items`、`data.next_cursor`（最后一页为 `null`）、`data.has_more`。
- 排序稳定：默认 `created_at desc, id desc`；日志用 `seq`，job 用 `seq`。
- 不支持 offset；不要用页码，资源会变。
- `cursor` 由 agent 生成和校验；客户端不得解析。非法 cursor → `422 args_invalid`，
  `details.field=cursor`。
- 列表端点可以额外返回 `data.total`（可选；大表可能不返回）。

### 6.3 限流

默认值（capabilities 公布，按 `client_id + node` 维度）：

批量并发是 panel 编排层的上限：默认 3、最大 8，由
`capabilities.limits.max_batch_concurrency` 公布；它不替代每节点 job 闸门（§10.5）。

| 类别 | 默认 |
|---|---|
| 读请求 | 120 / min |
| 写请求 | 30 / min |
| job 提交 | 10 / min |
| 并发 job | 4（按 kind 还有闸门，§10.5） |
| SSE 并发 | 8 / client |
| 终端 | 2 / node（现有 terminal 限制） |
| 请求体 | 1 MiB（文件端点除外） |

- 超限：`429 rate_limited`，`Retry-After: <seconds>`，
  `details.limit`、`details.window_sec`、`details.retry_after_sec`。
- 响应头（可选）：`X-RateLimit-Limit`、`X-RateLimit-Remaining`、`X-RateLimit-Reset`。
- agent 侧限流不能只信 panel；panel 也要限，但 agent 是最后一道。

### 6.4 超时

- 同步请求默认 30 s；端点可在 capabilities/`x-saopanel.timeout_ms` 声明更短/更长。
- 超过 30 s 的操作必须改成 202 + job，不允许“HTTP 挂着等”。
- SSE 心跳 15 s；客户端 45 s 没收到任何字节可以重连。
- 终端 idle 10 min、lifetime 30 min；到点 agent 主动 close。
- job 默认 `runtime_max_sec` 2 h（与现有 scope 一致）；单 job 最大 24 h；
  超过用 `timeout` 终态。

### 6.5 输出上限与截断

- 列表分页；单页最多 200 项。
- 文本/日志：`data.truncated=true`、`data.lines_returned`、`data.next_cursor`。
- 文件读：`data.truncated=true`、`data.bytes_returned`、`data.etag`；
  超过 `max_bytes` 不报错，截断并标记；需要完整内容走下载。
- JSON 响应超过 4 MiB：端点必须分页/截断；不能返回半个 JSON。
- SSE 单事件超过 64 KiB：日志行截断，`data.truncated=true`，不拆成多条。
- 终端单帧超过 64 KiB：`payload_too_large`，关闭会话（防止内存放大）。

### 6.6 请求 ID 与审计 ID

- 请求 ID：客户端可带 `X-Request-Id`（16–64 字符，`[A-Za-z0-9._:-]`）；
  不带则 agent 生成 `req_<ULID>`。响应头 `X-Request-Id` 与信封 `request_id` 一致。
- 审计 ID：`aud_<ULID>`，每次请求一个；`meta.audit_id` 返回。
- job 继承提交请求的 `request_id` 和 `audit_id`；job 事件里带 `job_id` + `request_id`。
- 审计事件至少包含：
  `request_id`、`audit_id`、`client_id`、`sub`、`role`、`node_id`、`method`、`path`、
  `resource`、`version_before`、`version_after`、`approval_jti`、`result`、`error_code`、
  `elapsed_ms`、`transport`（`http` / `wss` / `tunnel`）、`remote_addr`。
- 读敏感数据（文件内容、日志、审计）也写审计；不是只有写才审计。

---

## 7. 资源版本与并发

### 7.1 `version` / `etag`

每个**可写资源**带：

```json
{
  "version": 8,
  "etag": "\"site:blog:8\"",
  "created_at": "2026-12-01T10:00:00Z",
  "updated_at": "2026-12-04T02:00:00Z"
}
```

- `version`：该资源的单调递增整数，从 1 开始；每次成功写 +1。
- `updated_by_client`：最后一次成功写的 `client_id`；用于冲突 UI/审计，可选但推荐。
- `etag`：强校验器，格式 `"<kind>:<id>:<version>"`；必须带双引号。
  同一 version 的 etag 稳定；不要用弱 etag（`W/`）。
- **API `version` 是 agent DB 新增列 `resource_version` 的投影**；不是现有 DB 的
  `version` 列。现有列名不改：`sp_sites.version`（配置版本）、
  `sp_appstore_installed.version`（应用版本）、`sp_database_servers.version`
  （引擎版本）。
- API 的业务版本字段映射现有 DB 列：
  - 站点：`config_version` ← `sp_sites.version`；
  - 应用：`app_version` ← `sp_appstore_installed.version`；
  - 数据库：`engine_version` ← `sp_database_servers.version`；
  - 模板：`template_version` 不变。
- agent DB 为每个可写资源加 `resource_version`（整数，默认 1），每次成功写 +1；
  API `version` 与 `etag` 的数字部分都来自它。现有行导入时 `resource_version=1`，
  不复用配置/应用/引擎版本号。
- 资源列表项也带 `version`/`etag`，便于 panel 缓存和条件请求。
- `version`、`state`、`last_*`、`created_at`、`updated_at` 等由 agent 写；
  客户端在写 body 里带这些字段 → `422 args_invalid`，
  `details.reason=field_read_only`，不是 409。
- 文件用内容哈希 `etag`，不提供单调 `version`；job 用状态版本；不可变记录用内容
  `etag`。这些是 §7.5 的显式例外，不是遗漏。
- 事件（§9.13）带变更后的 `version`/`etag`；客户端按版本失效缓存。

### 7.2 写请求的前置条件

对**已存在**资源的 `PUT`/`PATCH`/`DELETE`：

- 必须带 `If-Match: "<etag>"`，或 body 里的 `expected_version: <int>`。
- 两者都给时，必须指向同一版本；不一致 → `422 args_invalid`。
- 都不给 → `428 precondition_required`。
- `If-Match: *` **不接受**。写必须给具体版本；否则就退化成 last-write-wins 的
  存在性检查。需要“先读再删”的客户端请先 GET 拿 `etag`。
- 弱 etag、多个 etag、非法格式 → `422 args_invalid`。
- 创建（`POST` 集合）必须带 `If-None-Match: *`；缺失 → `428 precondition_required`，
  目标已存在 → `409 already_exists`。`PUT` 创建同一规则。

### 7.3 冲突：409 `version_conflict`

agent 不做 last-write-wins，也不做自动 merge。版本不匹配返回：

```json
{
  "ok": false,
  "data": null,
  "error": {
    "code": "version_conflict",
    "message": "site blog is at version 8, expected 7",
    "details": {
      "resource": "site:blog",
      "expected_version": 7,
      "current_version": 8,
      "current_etag": "\"site:blog:8\"",
      "current": { "...": "当前完整资源，<=64 KiB 时返回" },
      "current_url": "/v1/sites/blog"
    },
    "request_id": "req_..."
  },
  "request_id": "req_...",
  "meta": { "...": "..." }
}
```

- `current` 在资源序列化 <=64 KiB 时返回；否则只给 `current_url`，panel 自己 GET。
- panel 展示差异（自己的期望 vs `current`），让用户合并/重试；不要静默重试。
- 重试必须用新的 `etag`/`version` 和**新的 approval token**（因为 body 变了）。
- 同一资源上的写由 agent 串行化；不同资源可以并发。

### 7.4 删除

- `DELETE` 也要求 `If-Match`/`expected_version`（版本化资源；动作删除见 §7.5）。
- 破坏性删除还要求 `confirm`（§4.7）。
- 站点/文件/数据库等删除进入回收站（trash），返回 `trash_id` + `expires_at`；
  不是立即物理删除。物理清理由 `purge` 端点或过期任务做。
- 删除已删除资源：`404 not_found`；如果带旧 etag，可能先 `version_conflict`，
  取决于资源是否还在。客户端以 404 为“已经没了”，不要重试。

### 7.5 例外

- **文件**：`etag = "file:<sha256>"`，用内容哈希做校验；不提供单调 `version`。
  目录列表是快照，不对目录做 `If-Match`。这是内容寻址资源的合理例外。
- **不可变记录**：site version、job log、audit row、已完成的 backup 内容不可变；
  `etag` 由内容哈希派生；恢复/删除操作使用父资源（Site/DatabaseServer）的 `If-Match`。
- **Job**：`version` 随状态变化递增，但 `cancel`/`retry` 不要求 `If-Match`；
  状态机自己处理并发（已终态 → `job_not_cancelable`）。
- **动作端点**：`POST /services/{unit}/{action}`、`POST /containers/{id}/{action}`、
  `DELETE /processes/{pid}`、镜像/网络/卷/compose 的删除
  不是对资源 body 的全量替换；它们不要求 `If-Match`，而是靠 approval + `confirm`
  + 状态机（`service_conflict` / `job_conflict` / `not_found`）。
  这是动作语义的例外，不是“可以绕过版本”。
- **Terminal session**：一次性 ticket，不是可写资源；没有 version。
- **Capabilities / inventory**：只读；用 `etag` 做 HTTP 缓存，不用 version。

### 7.6 命名与 DB 映射：API `version` 不是 DB `version`

现有 DB 的 `version` 列都保留原义，**不改列名**；agent DB 另加 `resource_version`
作为并发版本。API 的 `version` 是 `resource_version` 的投影，业务版本用专门字段。

| 资源 | 现有 DB 列（不改名） | agent DB 新增 | API 业务字段 | API 并发字段 |
|---|---|---|---|---|
| Site | `sp_sites.version` | `sp_sites.resource_version` | `config_version` | `version` |
| App | `sp_appstore_installed.version` | `sp_appstore_installed.resource_version` | `app_version` | `version` |
| DatabaseServer | `sp_database_servers.version` | `sp_database_servers.resource_version` | `engine_version` | `version` |

规则：

- `etag = "<kind>:<id>:<resource_version>"`；API `version` 等于 `resource_version`。
- 现有 panel JSON 的 `Site.version` 仍是配置版本；BFF 把它映射为 API
  `config_version`，把 API `version` 映射为 `resource_version`。
- `sp_sites.version` 只在配置提交时 +1（现有语义）；`resource_version` 在任何成功
  写（包括改名、分类等元数据）时 +1。两个计数器触发条件不同，不能合并。
- `sp_appstore_installed.version` 是应用版本字符串；`resource_version` 在安装/升级/
  启停/配置变更成功时 +1。
- `sp_database_servers.version` 是引擎版本；`resource_version` 在 server 注册/改端口/
  换认证等成功写时 +1。
- 导入旧数据时 `resource_version=1`；不把配置/应用/引擎版本号写进 `resource_version`，
  否则会跳号或与 `etag` 语义混淆。
- 这采纳了 `docs/design/multi-panel-clients.md` §3.1 的 `resource_version` 建议：
  领域版本与并发版本分开，不允许“一边说 version 是并发版本，一边让改名不涨版本”。

### 7.7 子资源写的前置条件

子资源不单独定义一套并发协议；**默认用父资源的 `If-Match`**。子资源响应里的
`version`/`etag` 只用于展示/读取，不作为写前置条件，避免客户端不知道该拿哪个版本。

| 资源 | 子资源写 | 写前置条件 |
|---|---|---|
| Site | certificate issue/renew/delete/settings | 父 Site `If-Match`（`"site:<id>:<resource_version>"`） |
| Site | version restore | 父 Site `If-Match` |
| Site | backup create | 父 Site `If-Match` |
| Site | backup delete/restore/clone | 父 Site `If-Match` |
| Site | trash restore/purge | 父 Site 不存在；用 trash 记录自己的 `etag`（`"trash:<id>:<version>"`） |
| DatabaseServer | database create/delete | 父 server `If-Match`（`"db:<server_id>:<resource_version>"`） |
| DatabaseServer | user create/delete/password/grants | 父 server `If-Match` |
| DatabaseServer | backup create | 父 server `If-Match` |
| DatabaseServer | backup delete/restore | 父 server `If-Match` |
| File | content write | 文件内容 `etag`（`"file:<sha256>"`） |
| File | trash restore/purge | trash 记录自己的 `etag` |

- `confirm` 仍按 §4.7：destructive 操作等于目标名；它和 `If-Match` 是两件事。
- 父资源版本冲突时返回 `409 version_conflict`，`details.resource` 指父资源；
  panel 先重读父资源，再决定是否重试子资源操作。
- 子资源自己的 `version`/`etag` 若存在，只用于列表缓存/条件 GET；不要用它做写前置条件。

---

## 8. 能力与清单

### 8.1 `GET /v1/capabilities`

返回节点身份、版本、领域能力、限制、认证能力。panel 启动/重连/agent 升级后拉一次，
按 `etag` 缓存（`If-None-Match` 可 304）。

```json
{
  "ok": true,
  "data": {
    "node_id": "n_7f3a",
    "agent_version": "0.2.0",
    "api_version": "v1",
    "protocol_version": 1,
    "min_client_version": "0.2.0",
    "generated_at": "2026-12-04T02:54:44Z",
    "etag": "\"caps:n_7f3a:12\"",
    "domains": {
      "sites": {
        "read": true, "write": true, "long_tasks": true,
        "streaming": [],
        "features": ["versions", "certificates", "backups", "trash", "tls"],
        "approval": "required_for_write"
      },
      "containers": {
        "read": true, "write": false, "long_tasks": true,
        "streaming": ["sse"],
        "features": ["docker"],
        "approval": "required_for_write",
        "reason": "docker.enabled is false"
      }
    },
    "limits": {
      "max_request_bytes": 1048576,
      "max_json_response_bytes": 4194304,
      "max_file_read_bytes": 16777216,
      "max_file_write_bytes": 4194304,
      "max_upload_bytes": 2147483648,
      "max_log_lines": 2000,
      "max_sse_event_bytes": 65536,
      "max_terminal_frame_bytes": 65536,
      "default_timeout_ms": 30000,
      "max_job_runtime_sec": 86400,
      "max_concurrent_jobs": 4,
      "max_batch_concurrency": 3,
      "max_terminals_per_node": 2
    },
    "auth": {
      "algorithms": ["Ed25519"],
      "approval": true,
      "static_token": true,
      "mtls": false
    },
    "clients": {
      "max_clients": 3,
      "write_clients": 1,
      "multi_client": false
    },
    "legacy_tools": ["site.read", "site.apply"],
    "deprecated": []
  },
  "error": null,
  "request_id": "req_...",
  "meta": { "...": "..." }
}
```

- `domains` 是**领域能力**，不是 131 个工具清单，也不是 `internal/modules` 16 个菜单
  的一一映射。每个领域给 read/write/long_tasks/streaming/features/approval。
- `clients.write_clients` 表达阶段限制：plan 12 §3.1 说 P1–P5 第二客户端只读；
  契约形状不变，只是 `write_clients=1`、`multi_client=false`。
- `legacy_tools` 只列“暂时只能走 WSS tool.call”的例外，不是 registry 镜像；
  迁移完成后应为空。
- `deprecated` 列已弃用端点/字段/版本及 `sunset`。
- panel 必须按 capabilities 过滤页面：
  - `read=false` → 隐藏页面或只显示“该节点不支持”；
  - `write=false` → 只读；
  - 缺 feature → 隐藏对应 tab/按钮；
  - 缺 scope → 禁用操作并提示。
  不要“先点，再等 `tool_not_found`/`not_implemented`”。

### 8.2 `GET /v1/inventory`

节点资源摘要，给 dashboard/节点页用；不是全量列表的替代。

查询参数：

- `include=sites,apps,databases,cron,services,containers`（逗号分隔，可重复；
  默认只返回 counts + host + warnings）。
- `fresh=1`：跳过缓存，强制重新采集；默认缓存 10 s。
- `If-None-Match`：按 `etag` 返回 304。

```json
{
  "ok": true,
  "data": {
    "node_id": "n_7f3a",
    "agent_version": "0.2.0",
    "protocol_version": 1,
    "generated_at": "2026-12-04T02:54:44Z",
    "etag": "\"inv:n_7f3a:88\"",
    "host": {
      "hostname": "web-1", "os": "linux", "arch": "amd64",
      "uptime_sec": 86400,
      "cpu": { "model": "...", "cores": 4, "usage_pct": 12.5 },
      "mem": { "total_kb": 2097152, "used_kb": 1048576, "used_pct": 50.0 },
      "load": { "one": 0.4, "five": 0.5, "fifteen": 0.6 },
      "disk": { "total_kb": 41943040, "used_kb": 20971520, "used_pct": 50.0 }
    },
    "counts": {
      "sites": 3, "apps": 5, "databases": 2,
      "cron_tasks": 4, "services": 42, "containers": 7
    },
    "sites": [
      { "id": "blog", "name": "Blog", "domains": ["blog.example.com"],
        "runtime": "static", "config_version": 7, "version": 8,
        "etag": "\"site:blog:8\"", "state": "current" }
    ],
    "apps": [
      { "id": "nginx", "app_version": "1.27.0", "state": "running",
        "unit": "saopanel-nginx.service", "version": 4, "etag": "\"app:nginx:4\"" }
    ],
    "databases": [
      { "id": "db1", "engine": "mysql", "engine_version": "10.11",
        "state": "ready", "database_count": 4, "version": 2, "etag": "\"db:db1:2\"" }
    ],
    "cron_tasks": [
      { "id": "backup-nightly", "name": "nightly", "expr": "0 3 * * *",
        "enabled": true, "next_run_at": "2026-12-05T03:00:00Z",
        "last_status": "succeeded", "version": 3, "etag": "\"cron:backup-nightly:3\"" }
    ],
    "services": { "systemd": true, "total": 42, "failed": 1 },
    "containers": { "total": 7, "running": 5, "stopped": 2 },
    "warnings": [
      { "code": "docker_unavailable", "message": "docker socket is not readable" }
    ]
  },
  "error": null,
  "request_id": "req_...",
  "meta": { "...": "..." }
}
```

- 采集失败的部分放 `warnings`，不把整个 inventory 变成 500；panel 显示降级。
- `inventory` 是只读快照，不是事实源；写操作仍走资源端点 + 版本。
- inventory 里的 `version` 是 `resource_version`；`config_version`/`app_version`/
  `engine_version` 分别映射现有 DB 的 `version` 列（§7.6）。
- 不允许 panel 用 inventory 代替列表做写决策；写前必须 GET 单个资源拿 `etag`。

---

## 9. 端点目录

### 9.0 通用约定

- 路径参数只放稳定 id（site id、job id、server id、unit、container id）；
  文件路径放 query（`?path=`），避免 URL 编码和 `..` 歧义。
- 集合端点：`GET` 列表、`POST` 创建。
- 单资源：`GET`、`PUT`（全量替换，带前置条件）、`PATCH`（仅明确声明的端点）、
  `DELETE`（版本化资源带前置条件 + confirm；动作删除见 §7.5）。
- 动作端点：`POST /{id}/<verb>`，只用于 HTTP 语义表达不了的状态转换
  （install/start/stop/restore/rotate…）。
- 每个端点在下表标注：
  **Kind**（read/write/long-task/stream）、**Risk**、**Approval**、**Idempotent**、**Scope**。
- `Approval` 的 `yes` 表示必须带 `X-Approval-Token`；`yes (ticket)` 表示审批发生在
  mint ticket 时，升级 WS 用一次性 ticket；`no (upload ticket)` 表示审批发生在
  创建 upload 时，PUT body 用一次性 upload token；`no` 表示不需要；`-` 表示不适用
  （如 SSE 读流）。
- `Idempotent` 的 `yes` 表示重复请求安全；`required` 表示必须带 `Idempotency-Key`；
  `conditional` 表示有 `If-Match` 时安全；`no` 表示不要盲目重试。

### 9.1 总表

| 领域 | 基础路径 | 读 | 写 | 长任务 | 流式 |
|---|---|---|---|---|---|
| 系统 | `/v1/health`、`/v1/capabilities`、`/v1/inventory` | ✓ | — | — | — |
| 站点 | `/v1/sites` | ✓ | ✓ | 备份/证书/恢复 | — |
| 应用 | `/v1/apps` | ✓ | ✓ | 安装/升级/卸载/启停 | — |
| 数据库 | `/v1/databases` | ✓ | ✓ | dump/restore | 下载 |
| 计划任务 | `/v1/cron` | ✓ | ✓ | run | — |
| 文件 | `/v1/files` | ✓ | ✓ | 压缩/解压 | 上传/下载 |
| 日志 | `/v1/logs` | ✓ | — | — | tail SSE |
| 服务 | `/v1/services`、`/v1/processes` | ✓ | ✓ | — | — |
| 容器 | `/v1/containers`、`/v1/images`、`/v1/compose` | ✓ | ✓ | pull/build/up/down | logs SSE |
| Redis | `/v1/redis` | ✓ | — | — | — |
| 安全 | `/v1/security` | ✓ | ✓ | ssh harden / firewall | — |
| 任务 | `/v1/jobs` | ✓ | ✓ | ✓ | events SSE |
| 事件 | `/v1/events` | ✓ | — | — | SSE |
| 终端 | `/v1/terminal` | — | ✓ | — | WS |
| 审计 | `/v1/audit`、`/v1/whoami` | ✓ | — | — | — |

### 9.2 站点 `sites`

| Method | Path | Kind | Risk | Approval | Idempotent | Scope |
|---|---|---|---|---|---|---|
| GET | `/v1/sites` | read | read | no | yes | `sites:read` |
| POST | `/v1/sites` | write | write | yes | required | `sites:write` |
| GET | `/v1/sites/{id}` | read | read | no | yes | `sites:read` |
| PUT | `/v1/sites/{id}` | write | write | yes | conditional | `sites:write` |
| DELETE | `/v1/sites/{id}` | write | destructive | yes | conditional | `sites:write` |
| POST | `/v1/sites/{id}/probe` | read | read | no | yes | `sites:read` |
| POST | `/v1/sites/{id}/reload` | write | write | yes | yes | `sites:write` |
| GET | `/v1/sites/{id}/versions` | read | read | no | yes | `sites:read` |
| GET | `/v1/sites/{id}/versions/{version}` | read | read | no | yes | `sites:read` |
| POST | `/v1/sites/{id}/versions/{version}/restore` | write | write | yes | conditional | `sites:write` |
| GET | `/v1/sites/{id}/certificates` | read | read | no | yes | `sites:read` |
| POST | `/v1/sites/{id}/certificates` | long-task | write | yes | required | `sites:write` |
| DELETE | `/v1/sites/{id}/certificates` | write | destructive | yes | conditional | `sites:write` |
| GET | `/v1/sites/{id}/backups` | read | read | no | yes | `sites:read` |
| POST | `/v1/sites/{id}/backups` | long-task | write | yes | required | `sites:write` |
| GET | `/v1/sites/{id}/backups/{backup_id}` | read | read | no | yes | `sites:read` |
| DELETE | `/v1/sites/{id}/backups/{backup_id}` | write | destructive | yes | conditional | `sites:write` |
| POST | `/v1/sites/{id}/backups/{backup_id}/restore` | long-task | destructive | yes | required | `sites:write` |
| POST | `/v1/sites/{id}/backups/{backup_id}/clone` | long-task | write | yes | required | `sites:write` |
| GET | `/v1/sites/trash` | read | read | no | yes | `sites:read` |
| POST | `/v1/sites/trash/{trash_id}/restore` | write | write | yes | required | `sites:write` |
| DELETE | `/v1/sites/trash/{trash_id}` | write | destructive | yes | conditional | `sites:write` |

边界：

- **读**：列表/详情/版本/证书/备份/回收站；只读，不产生宿主写。
- **写**：创建/更新/删除/恢复版本/重载 nginx；同步执行，默认 30 s 超时。
  站点 apply 是“渲染 → `nginx -t` → reload → 校验”的短事务；超过 30 s 才考虑 job。
- **长任务**：证书签发/续期（ACME 网络）、备份/恢复/克隆（tar + 数据库 dump）；
  返回 202 + `job_id`，进度/日志走 job SSE。
- **流式**：站点本身没有流；站点日志走 `/v1/logs`。
- `POST /v1/sites/{id}/probe` 是读语义但用 POST，因为它发起一次本地 HTTP 请求；
  不写状态，不需要 approval。
- `DELETE` 的 `confirm` = site id；返回 `trash_id` + `expires_at`（默认 30 天）。
- 证书端点用复数 `/certificates`（现有 panel 用 `/cert` 单数，BFF 映射，§16）。
- 站点配置版本是 `config_version`（映射 `sp_sites.version`）；并发版本是 `version`
  （映射 `sp_sites.resource_version`，§7.6）。
- 版本/证书/备份/回收站的写前置条件用**父 Site** 的 `If-Match`；子资源自己的
  `version`/`etag` 只用于展示/读取（§7.7）。

### 9.3 应用 `apps`

| Method | Path | Kind | Risk | Approval | Idempotent | Scope |
|---|---|---|---|---|---|---|
| GET | `/v1/apps` | read | read | no | yes | `apps:read` |
| GET | `/v1/apps/{id}` | read | read | no | yes | `apps:read` |
| GET | `/v1/apps/index` | read | read | no | yes | `apps:read` |
| POST | `/v1/apps/index/refresh` | write | write | yes | required | `apps:write` |
| POST | `/v1/apps/{id}/install` | long-task | write | yes | required | `apps:write` |
| POST | `/v1/apps/{id}/upgrade` | long-task | write | yes | required | `apps:write` |
| POST | `/v1/apps/{id}/start` | long-task | write | yes | required | `apps:write` |
| POST | `/v1/apps/{id}/stop` | long-task | write | yes | required | `apps:write` |
| POST | `/v1/apps/{id}/reload` | long-task | write | yes | required | `apps:write` |
| POST | `/v1/apps/{id}/uninstall` | long-task | destructive | yes | required | `apps:write` |
| GET | `/v1/apps/{id}/config` | read | read | no | yes | `apps:read` |
| PUT | `/v1/apps/{id}/config` | write | write | yes | conditional | `apps:write` |

边界：

- **读**：已安装应用、目录/index、配置。
- **写**：index 刷新（验签后更新本地目录）、配置更新。
- **长任务**：install/upgrade/start/stop/reload/uninstall 统一 202 + job；
  应用安装可能几分钟，不能占 HTTP 请求。
- 同一 app 的变更由 agent 串行化；并发提交返回 `409 job_conflict`，
  `details.holder_job_id`。
- 卸载是 destructive：`confirm` = app id；数据保留策略由 app manifest 决定，
  agent 不删站点/数据库数据（与现有“卸载不丢数据”约束一致）。
- `app_version` 映射 `sp_appstore_installed.version`；`version` 映射
  `sp_appstore_installed.resource_version`。
- `POST /v1/apps/index/refresh` 需要 approval，因为它改变后续可安装内容；
  验签失败 → `409 app_not_compatible` / `422 args_invalid`。

### 9.4 数据库 `databases`

| Method | Path | Kind | Risk | Approval | Idempotent | Scope |
|---|---|---|---|---|---|---|
| GET | `/v1/databases/servers` | read | read | no | yes | `databases:read` |
| POST | `/v1/databases/servers` | write | write | yes | required | `databases:write` |
| GET | `/v1/databases/servers/{server_id}` | read | read | no | yes | `databases:read` |
| DELETE | `/v1/databases/servers/{server_id}` | write | destructive | yes | conditional | `databases:write` |
| GET | `/v1/databases/servers/{server_id}/databases` | read | read | no | yes | `databases:read` |
| POST | `/v1/databases/servers/{server_id}/databases` | write | write | yes | required | `databases:write` |
| DELETE | `/v1/databases/servers/{server_id}/databases/{database}` | write | destructive | yes | conditional | `databases:write` |
| GET | `/v1/databases/servers/{server_id}/users` | read | read | no | yes | `databases:read` |
| POST | `/v1/databases/servers/{server_id}/users` | write | write | yes | required | `databases:write` |
| DELETE | `/v1/databases/servers/{server_id}/users/{user}` | write | destructive | yes | conditional | `databases:write` |
| POST | `/v1/databases/servers/{server_id}/users/{user}/password` | write | destructive | yes | required | `databases:write` |
| GET | `/v1/databases/servers/{server_id}/users/{user}/grants` | read | read | no | yes | `databases:read` |
| POST | `/v1/databases/servers/{server_id}/users/{user}/grants` | write | write | yes | required | `databases:write` |
| DELETE | `/v1/databases/servers/{server_id}/users/{user}/grants` | write | destructive | yes | conditional | `databases:write` |
| GET | `/v1/databases/servers/{server_id}/databases/{database}/backups` | read | read | no | yes | `databases:read` |
| POST | `/v1/databases/servers/{server_id}/databases/{database}/backups` | long-task | write | yes | required | `databases:write` |
| GET | `/v1/databases/servers/{server_id}/databases/{database}/backups/{backup}` | read | read | no | yes | `databases:read` |
| POST | `/v1/databases/servers/{server_id}/databases/{database}/backups/{backup}/restore` | long-task | destructive | yes | required | `databases:write` |
| DELETE | `/v1/databases/servers/{server_id}/databases/{database}/backups/{backup}` | write | destructive | yes | conditional | `databases:write` |
| GET | `/v1/databases/servers/{server_id}/databases/{database}/backups/{backup}/download` | stream | read | no | yes | `databases:read` |

边界：

- **读**：server/database/user/grants/backup 元数据；DSN 和密码永远不返回。
  `has_admin_secret` 是布尔，`admin_secret_ref` 是内部引用，不出现在 API。
- **写**：注册/adopt server、建库、建用户、改密码、grant/revoke；密码通过
  `POST .../password`，请求体只出现一次，不落日志、不回显。
- **长任务**：dump/restore；返回 202 + job，进度/日志走 job SSE。
- **流式**：备份下载是二进制流；不是 JSON 信封。
- `confirm`：删 server = server id；删库 = database 名；删用户 = user 名；
  改密码 = user 名；revoke = user 名 + database（用 `confirm` 字符串拼 `user@db`）。
- 同一 server 的 dump/restore 串行；并发返回 `409 job_conflict`。
- **v1 不提供任意 SQL 查询/写入端点**。只读 schema/introspection 是否开放见 §17 Q9；
  任意 SQL 代理会把 agent 变成数据库跳板，和“无任意 shell”同一类风险。
- `engine_version` 映射 `sp_database_servers.version`；`version` 映射
  `sp_database_servers.resource_version`。
- database/user/grant/backup 的写前置条件用**父 server** 的 `If-Match`；
  子资源自己的 `etag` 只用于下载/展示（§7.7）。
- managed server 的 `node_id` 由 agent 自己填，不接受客户端指定（agent 就是节点）。

#### 9.4.1 P9-2 数据库程序卡片

数据库页的主模型是“应用商店安装的 MariaDB/PostgreSQL 程序”，不是注册表行。
程序卡片的读写入口如下（`/v1/database/...` 是当前 agent 路径，上面的表沿用旧
`/v1/databases` 拼写）：

| Method | Path | Kind | Risk | Approval | Scope |
|---|---|---|---|---|---|
| GET | `/v1/database/programs` | read | read | no | `databases:read` |
| GET | `/v1/database/programs/{id}` | read | read | no | `databases:read` |
| POST | `/v1/database/programs/{id}/admin-connection` | write | destructive | `database.program.admin`（confirm = 程序 id） | `databases:write` |

- 安装/升级/启动成功后，agent 的 appstore 执行器自动为该程序登记 `managed`
  server（id = 程序 id），并在能验证的情况下保存管理员 DSN；细节见
  `docs/design/database-program-registration.md`。
- `GET /v1/database/programs` 的 `server_id` 是关联的注册表行，
  `admin_connection` 是 `ready` / `required` / 空；任何接口都不返回 DSN 或密码。
- `admin-connection` 是“凭据缺失时的显式初始化”：agent 先用真实登录验证，
  失败 422，成功才写入 0600 secret 并回填 `secret_ref`；不伪造连接。
- 已有 adopted/readonly 行不会被安装钩子或该动作改写（409
  `database_program_not_managed`）。

### 9.5 计划任务 `cron`

| Method | Path | Kind | Risk | Approval | Idempotent | Scope |
|---|---|---|---|---|---|---|
| GET | `/v1/cron/tasks` | read | read | no | yes | `cron:read` |
| POST | `/v1/cron/tasks` | write | write | yes | required | `cron:write` |
| GET | `/v1/cron/tasks/{id}` | read | read | no | yes | `cron:read` |
| PUT | `/v1/cron/tasks/{id}` | write | write | yes | conditional | `cron:write` |
| DELETE | `/v1/cron/tasks/{id}` | write | destructive | yes | conditional | `cron:write` |
| POST | `/v1/cron/tasks/{id}/enable` | write | write | yes | yes | `cron:write` |
| POST | `/v1/cron/tasks/{id}/disable` | write | write | yes | yes | `cron:write` |
| POST | `/v1/cron/tasks/{id}/run` | long-task | write | yes | required | `cron:write` |
| GET | `/v1/cron/tasks/{id}/runs` | read | read | no | yes | `cron:read` |
| GET | `/v1/cron/runs` | read | read | no | yes | `cron:read` |

边界：

- **读**：任务、下次运行、最近状态、运行历史。
- **写**：创建/更新/删除/启停；`command` 永远是 `argv []string`，不是 shell 字符串。
- **长任务**：手动 `run` 返回 202 + job；scheduler 自己触发的 run 也创建 job，
  可以在 `/v1/jobs` 查到。
- 任务类型（shell/backup/url/log）由 agent 校验；`root` 任务需要额外确认
  （现有 `root-approval` 语义），在 agent API 里用 `confirm` + approval 表达。
- 同一 task 的 run 按 `overlap` 策略（skip/queue/cancel）处理；默认 skip，
  返回 `409 job_conflict` 或 `200 skipped`，在 `data.skipped_reason` 说明。
- `next_run_at` 是 agent 本地 scheduler 的事实，panel 不计算。

### 9.6 文件 `files`

| Method | Path | Kind | Risk | Approval | Idempotent | Scope |
|---|---|---|---|---|---|---|
| GET | `/v1/files?path=` | read | read | no | yes | `files:read` |
| GET | `/v1/files/content?path=` | read | read | no | yes | `files:read` |
| PUT | `/v1/files/content?path=` | write | write | yes | conditional | `files:write` |
| POST | `/v1/files/directories` | write | write | yes | required | `files:write` |
| POST | `/v1/files/move` | write | write | yes | required | `files:write` |
| POST | `/v1/files/copy` | write | write | yes | required | `files:write` |
| POST | `/v1/files/chmod` | write | write | yes | required | `files:write` |
| DELETE | `/v1/files?path=` | write | destructive | yes | conditional | `files:write` |
| POST | `/v1/files/archives` | long-task | write | yes | required | `files:write` |
| POST | `/v1/files/extracts` | long-task | write | yes | required | `files:write` |
| POST | `/v1/files/uploads` | write | write | yes | required | `files:write` |
| PUT | `/v1/files/uploads/{upload_id}/chunks/{index}` | stream | write | no (upload session) | required | `files:write` |
| POST | `/v1/files/uploads/{upload_id}/complete` | write | write | no (upload session) | required | `files:write` |
| DELETE | `/v1/files/uploads/{upload_id}` | write | write | no (stop-loss) | conditional | `files:write` |
| GET | `/v1/files/download?path=` | stream | read | no | yes | `files:read` |
| GET | `/v1/files/trash` | read | read | no | yes | `files:read` |
| POST | `/v1/files/trash/{trash_id}/restore` | write | write | yes | required | `files:write` |
| DELETE | `/v1/files/trash/{trash_id}` | write | destructive | yes | conditional | `files:write` |

边界：

- 所有路径走 agent 侧三环策略（§11.1）；panel 的 roots 只是提示，不是授权。
- `path` 必须是绝对路径；相对路径/空/含 NUL → `422 args_invalid`。
- 读：列表/内容/下载；内容默认 JSON + base64 或文本，`Accept: application/octet-stream`
  可拿二进制；大文件用下载。
- 写：小文件 `PUT /content`（<=4 MiB）；大文件分片上传（§11.2）。
  approval 只在 `POST /v1/files/uploads` 时花费，绑定 path/size/sha256/mode；
  分片、complete 和 cancel 用 init 返回的 upload session id 授权，不再逐个 approval。
- 删除进入 trash，默认 7 天；`confirm` = path。
- 压缩/解压是 202 job；防 zip-slip，限制解压后总大小/文件数。
- `chmod` 只接受 mode 字符串（`0644`），不接受任意 chown；chown 不在 v1。
- 文件 `etag` 是内容哈希；目录列表不做 `If-Match`。
- 不提供“读整个文件”“读任意路径”：读有 `max_bytes`，路径受三环约束。

### 9.7 日志 `logs`

| Method | Path | Kind | Risk | Approval | Idempotent | Scope |
|---|---|---|---|---|---|---|
| GET | `/v1/logs/sources` | read | read | no | yes | `logs:read` |
| GET | `/v1/logs/tail?source=` | stream | read | no | yes | `logs:read` |
| GET | `/v1/logs/query?source=` | read | read | no | yes | `logs:read` |
| GET | `/v1/logs/errors?source=` | read | read | no | yes | `logs:read` |
| GET | `/v1/logs/summary` | read | read | no | yes | `logs:read` |
| GET | `/v1/logs/audit` | read | read | no | yes | `audit:read` |

边界：

- **source 是注册 id，不是任意路径**。agent 只暴露自己登记的 file/journal source
  （站点日志、面板日志、允许的 systemd unit）；panel 不能传 `/etc/shadow`。
- **tail 是 SSE**：`Last-Event-ID`/`offset` 断线重连；首次默认最后 200 行。
- **query 是有界查询**：`since`/`until`/`lines`/`q`；最多 2000 行 / 4 MiB；
  `truncated` 标记。
- **写**：v1 不提供日志写入/删除；日志轮转/保留是 agent 本地策略，不是 API。
- `audit` 读本地哈希链；panel 只做聚合索引，不复制链。

### 9.8 服务 `services` / 进程 `processes`

| Method | Path | Kind | Risk | Approval | Idempotent | Scope |
|---|---|---|---|---|---|---|
| GET | `/v1/services` | read | read | no | yes | `services:read` |
| GET | `/v1/services/{unit}` | read | read | no | yes | `services:read` |
| POST | `/v1/services/{unit}/start` | write | write | yes | yes | `services:write` |
| POST | `/v1/services/{unit}/stop` | write | destructive | yes | yes | `services:write` |
| POST | `/v1/services/{unit}/restart` | write | write | yes | no | `services:write` |
| POST | `/v1/services/{unit}/reload` | write | write | yes | yes | `services:write` |
| POST | `/v1/services/{unit}/enable` | write | write | yes | yes | `services:write` |
| POST | `/v1/services/{unit}/disable` | write | destructive | yes | yes | `services:write` |
| GET | `/v1/processes` | read | read | no | yes | `services:read` |
| DELETE | `/v1/processes/{pid}` | write | destructive | yes | no | `services:write` |

边界：

- unit 必须在 agent 的允许清单内；`sshd`/`network`/`saopanel`/`saopanel-agent`
  等关键 unit 默认不在清单，不是“被禁止”，而是“从未加入”。
- `stop`/`disable` 是 destructive：`confirm` = unit；关键 unit 额外拒绝。
- `start`/`stop`/`enable`/`disable` 对“已经在目标状态”返回 200 + `changed:false`，
  不报错；`restart`/`reload` 不是幂等。
- `kill` 进程是 destructive：`confirm` = pid；不允许 kill pid 1/agent 自己/面板自己。
- 服务日志走 `/v1/logs/tail?source=unit:<unit>`，不单独做服务日志端点。

### 9.9 容器 `containers` / 镜像 / compose

| Method | Path | Kind | Risk | Approval | Idempotent | Scope |
|---|---|---|---|---|---|---|
| GET | `/v1/containers` | read | read | no | yes | `containers:read` |
| GET | `/v1/containers/{id}` | read | read | no | yes | `containers:read` |
| POST | `/v1/containers/{id}/start` | write | write | yes | yes | `containers:write` |
| POST | `/v1/containers/{id}/stop` | write | destructive | yes | yes | `containers:write` |
| POST | `/v1/containers/{id}/restart` | write | write | yes | no | `containers:write` |
| DELETE | `/v1/containers/{id}` | write | destructive | yes | no | `containers:write` |
| GET | `/v1/containers/{id}/logs` | read | read | no | yes | `containers:read` |
| GET | `/v1/containers/{id}/logs/stream` | stream | read | no | yes | `containers:read` |
| GET | `/v1/containers/{id}/stats` | read | read | no | yes | `containers:read` |
| POST | `/v1/containers/{id}/terminal` | write | destructive | yes | required | `terminal` |
| GET | `/v1/images` | read | read | no | yes | `containers:read` |
| POST | `/v1/images/pull` | long-task | write | yes | required | `containers:write` |
| POST | `/v1/images/build` | long-task | write | yes | required | `containers:write` |
| DELETE | `/v1/images/{id}` | write | destructive | yes | no | `containers:write` |
| POST | `/v1/images/prune` | long-task | destructive | yes | required | `containers:write` |
| GET | `/v1/networks` | read | read | no | yes | `containers:read` |
| POST | `/v1/networks` | write | write | yes | required | `containers:write` |
| DELETE | `/v1/networks/{id}` | write | destructive | yes | no | `containers:write` |
| GET | `/v1/volumes` | read | read | no | yes | `containers:read` |
| POST | `/v1/volumes` | write | write | yes | required | `containers:write` |
| DELETE | `/v1/volumes/{name}` | write | destructive | yes | no | `containers:write` |
| GET | `/v1/compose` | read | read | no | yes | `containers:read` |
| POST | `/v1/compose/{project}/up` | long-task | write | yes | required | `containers:write` |
| POST | `/v1/compose/{project}/down` | long-task | destructive | yes | required | `containers:write` |
| DELETE | `/v1/compose/{project}` | write | destructive | yes | no | `containers:write` |

边界：

- 容器必须在允许清单内（`allowed_containers` / `allow_all_containers`）；
  不在清单 → `403 container_not_allowed`，不是“找不到”。
- `DELETE` 容器/卷/网络/compose 是 destructive：`confirm` = id/name/project。
- `pull`/`build`/`prune`/compose `up|down` 是 202 job；日志/进度走 job SSE。
  `prune` 的 `confirm` 是固定字符串 `prune`；compose `down` 的 `confirm` 是 project。
- `containers/{id}/logs` 是 JSON 快照；`containers/{id}/logs/stream` 是 SSE，`tail` 控制首次行数（`0` 表示只要新行），`timestamps=1` 让 daemon 给每行加时间戳，`follow=0` 读完窗口后关闭。`event: log` 的 data 是 `{stream,line,truncated,ts?}`；`ts` 在 `timestamps=1` 时是 daemon 的 RFC3339Nano 时间戳。容器退出发 `event: end`，daemon 失败发 `event: error`。
- 该 follow 流空闲时每 15 秒发一条 `: keepalive` 注释帧，防止反向代理按“长时间无字节”关闭连接。
- 暂停/断线重连使用时间游标：客户端把最后渲染的 `ts` 作为 `?since=` 传回；agent 校验后转成 daemon 需要的 Unix 纳秒时间戳，并让 daemon 从该点重放。Docker 的 `since` 包含边界行，客户端必须丢弃与最后一行相同的重复边界行（agent 不猜测文本）。`since` 存在且 `tail=0` 时 agent 不发送 `?tail=`，否则 Docker 会按“无历史”处理而跳过要重放的部分。
- 没有 `ts` 的旧客户端重连可用 `tail=0` 从当前尾部开始：可能缺少断线期间的输出，但不会重复。panel 的旧 `/api/docker/containers/{id}/logs` 保持 JSON 快照语义，不提供 SSE。
- `containers/{id}/terminal` 只 mint ticket（§11.3），不直接升级 WS；
  ticket 绑定 container id + shell；容器必须 running 且在允许清单。
- 镜像导出/导入是二进制流；导出走 `GET /v1/images/{id}/export`（stream），
  导入走两阶段上传或 `POST /v1/images/load`（multipart）。v1 先保留 panel 现有能力，
  agent API 只承诺 pull/build/rm/prune + 列表；导出/导入是否进 v1 见 §17 Q8。

### 9.10 Redis

P9-2 起 Redis 域**只读**：页面是总体状态 + key 浏览器，删除 key、RDB 备份、
修改配置和命令控制台全部移除（21 §3.2）。

| Method | Path | Kind | Risk | Approval | Idempotent | Scope |
|---|---|---|---|---|---|---|
| GET | `/v1/redis/status` | read | read | no | yes | `redis:read` |
| GET | `/v1/redis/keys?match=&cursor=&count=` | read | read | no | yes | `redis:read` |
| GET | `/v1/redis/keys/{key}` | read | read | no | yes | `redis:read` |

边界：

- 只支持固定读动作 status/scan/value；**不提供任意 Redis 命令**，也不提供写 key、
  删除 key、备份或修改配置（`POST /v1/redis/command`、`/v1/redis/backups` 明确不存在）。
- status 只执行 INFO + DBSIZE：版本、`tcp_port`、agent 固定布局的 socket、内存、
  连接数、命中率与 INFO 的 `dbN` keyspace；不执行 CONFIG GET 或 SLOWLOG——配置和
  慢日志交给 `redis.conf` / `redis-cli`。
- 连接信息（socket/密码）由 agent 持有；API 不返回密码。
- 一页 SCAN 最多 100 个 key；含控制字符或超长 key 只计 `skipped`，不作为可操作对象。
- 写方法打到只读路径返回 **405**（`method_not_allowed`）；已删除的写路径返回 **404**。
- v1 Redis 仍 co-located；agent API 让它变成节点能力，但实现上不承诺远程 Redis。

### 9.11 安全 `security`

| Method | Path | Kind | Risk | Approval | Idempotent | Scope |
|---|---|---|---|---|---|---|
| GET | `/v1/security/baseline` | read | read | no | yes | `security:read` |
| GET | `/v1/security/ports` | read | read | no | yes | `security:read` |
| GET | `/v1/security/ssh` | read | read | no | yes | `security:read` |
| POST | `/v1/security/ssh/harden` | long-task | destructive | yes | required | `security:write` |
| GET | `/v1/security/firewall` | read | read | no | yes | `security:read` |
| GET | `/v1/security/firewall/rules` | read | read | no | yes | `security:read` |
| POST | `/v1/security/firewall/changes` | long-task | destructive | yes | required | `security:write` |
| GET | `/v1/security/firewall/changes/{id}` | read | read | no | yes | `security:read` |
| POST | `/v1/security/firewall/changes/{id}/undo` | write | write | no | yes | `security:write` |

边界：

- **SSH harden**：先 dry-run（`dry_run=true`，不写）拿 hostname/ports/public key 状态，
  再 apply；`confirm` = dry-run 返回的 hostname；202 job。
  失败必须回滚；如果回滚也失败，返回 `internal`，
  `details.reason=ssh_rollback_failed`。
- **Firewall**：`POST /changes` 创建变更（规则 + guard ports），进入 pending；
  agent 在窗口内应用并自检，失败自动回滚；`undo` 在 `undo_deadline` 前有效。
  返回 202 + `change_id`；`GET /changes/{id}` 查状态。`confirm` 用 dry-run 返回的
  plan token（或固定 `apply`），不能省略。
- `undo` 不需要 approval（止损），但仍需 `security:write`，并写审计。
- 防火墙只支持 ufw 的受管规则；其他后端返回 `capability_unavailable`，
  `details.reason=firewall_backend_unsupported`。
- 所有安全写都必须保留旧配置备份路径，并在响应里返回 `backup_files`；
  不返回文件内容。

### 9.12 任务 `jobs`

| Method | Path | Kind | Risk | Approval | Idempotent | Scope |
|---|---|---|---|---|---|---|
| GET | `/v1/jobs` | read | read | no | yes | `jobs:read` |
| POST | `/v1/jobs` | long-task | write | yes | required | `jobs:write` |
| GET | `/v1/jobs/{id}` | read | read | no | yes | `jobs:read` |
| GET | `/v1/jobs/{id}/events` | stream | read | no | yes | `jobs:read` |
| GET | `/v1/jobs/{id}/logs` | read | read | no | yes | `jobs:read` |
| POST | `/v1/jobs/{id}/cancel` | write | write | no | yes | `jobs:cancel` |
| POST | `/v1/jobs/{id}/retry` | long-task | write | yes | required | `jobs:write` |

边界：

- 领域端点（sites/apps/...）是首选；`POST /v1/jobs` 是底层入口，只接受固定 kind +
  kind-specific params，**不接受任意 argv/shell**。
- 202 返回 `Location: /v1/jobs/{id}`；body 里也有 `job`。
- `cancel` 不需要 approval（§4.7），但需要 `jobs:cancel`；已终态返回
  `409 job_not_cancelable`，重复 cancel 返回 200 + `already_canceled:true`。
- `retry` 创建新 job（新 id，`retry_of` 指向旧 job），需要 approval + idempotency。
- `GET /logs` 是轮询兜底；`GET /events` 是 SSE 主路径。
- 详见 §10。

### 9.13 事件 `events`

| Method | Path | Kind | Risk | Approval | Idempotent | Scope |
|---|---|---|---|---|---|---|
| GET | `/v1/events` | stream | read | no | yes | `events:read` |

- SSE 全局事件流：`resource.changed`、`job.status`、`agent.status`、`config.changed`。
- 事件是**缓存失效通知**，不是事务日志；客户端收到后按 `resource` + `version` 重新 GET。
- `id` 是节点内单调 seq；`Last-Event-ID` 断线重连；太旧发 `event: reset`。
- 事件保留 10k 条 / 24h（草案）；过期后客户端必须全量 inventory。
- 不推送敏感内容（密码/DSN/文件内容）；只推 id/type/version/actor。

### 9.14 终端 `terminal`

| Method | Path | Kind | Risk | Approval | Idempotent | Scope |
|---|---|---|---|---|---|---|
| POST | `/v1/terminal/sessions` | write | destructive | yes | required | `terminal` |
| GET | `/v1/terminal?ticket=` | stream | destructive | yes (ticket) | no | `terminal` |

- 先 mint 一次性 ticket，再升级 WS；ticket 60 s、单次使用、绑定
  `client_id + node_id + target + shell`。
- WS 帧：二进制 = PTY 字节；文本 = JSON 控制帧（`opened`/`resize`/`close`/`exit`/`error`）。
- 不提供 `command`/`argv`/`shell path`；`shell` 是闭集 `sh|bash|ash`。
- 限制：2 session/node、idle 10 min、lifetime 30 min；超过 `429`/close。
- 详见 §11.3。

### 9.15 审计与 whoami

| Method | Path | Kind | Risk | Approval | Idempotent | Scope |
|---|---|---|---|---|---|---|
| GET | `/v1/whoami` | read | read | no | yes | 任意有效 token |
| GET | `/v1/audit` | read | read | no | yes | `audit:read` |

- `whoami` 返回当前 token 的 `client_id/sub/role/scopes/node_id/exp/jti`，
  用于排障；不返回签名/key。
- `audit` 查询本地哈希链：`since`/`until`/`actor`/`client_id`/`event`/`limit`/`cursor`；
  返回 `prev_hash`/`hash`，panel 可验证链。
- agent 不提供审计写入/删除端点。

### 9.16 `/health` 的鉴权

- `/v1/health` **需要 bearer token**，和其余端点一致；不设 loopback 免鉴权口子。
- 理由：agent 是 root 等价面，未认证端点即使只 bind loopback，也会被本机低权进程
  探测/放大攻击面；安装/探活使用 local-admin token 或 systemd 本地检查，
  不靠匿名 HTTP。
- OpenAPI 使用全局 `bearerAuth`，`/health` 不写 `security: []`。
- 如果部署确实需要匿名 liveness，应另开只返回 `200 ok` 的 `/healthz`，不暴露
  `node_id`/版本/DB 状态；本契约不定义该端点。

---

## 10. Job 与 SSE 约定

### 10.1 状态机

```text
queued ──▶ running ──▶ succeeded
  │           │
  │           ├──▶ failed
  │           ├──▶ canceled
  │           ├──▶ timeout
  │           └──▶ interrupted   （agent 重启/崩溃）
  └──▶ canceled
```

- 终态：`succeeded`、`failed`、`canceled`、`timeout`、`interrupted`。
- `cancel_requested` 是 running 期间的布尔；`canceled` 是终态。
- `interrupted` 是诚实的状态：agent 重启后不假装成功，也不自动重跑；
  需要人/panel 决定 `retry`。
- job 的 `version` 随状态变化 +1；`updated_at` 同步。

### 10.2 提交

`POST /v1/jobs` 或领域端点：

```json
{
  "kind": "site_backup",
  "resource": "site:blog",
  "params": { "site_id": "blog", "dest": "/opt/saopanel/state/backups" },
  "timeout_sec": 7200,
  "priority": 1
}
```

- `kind` 是闭集（见下）；`params` 按 kind 校验，多余字段拒绝。
- `resource` 用于并发闸门和审计；领域端点自动填。
- `timeout_sec` 默认按 kind；最大 86400。
- 返回 `202` + `Location` + `data.job`。
- 同一 `Idempotency-Key` 由独立 `idempotency_keys` 表判定（唯一键含
  `client_id + method + request_target`）；返回同一 job；已完成则 200 +
  `Idempotent-Replayed: true`。并发第二个请求返回 202 + 原 job，不消费第二个 approval。

允许的 kind（v1）：

```text
site_backup site_restore site_clone site_cert_issue site_cert_renew
app_install app_upgrade app_uninstall app_start app_stop app_reload
db_backup db_restore cron_run file_archive file_extract
image_pull image_build image_prune compose_up compose_down
ssh_harden firewall_apply
```

- **没有 `host.exec`**。plan 12 §11.2 仍未决定是否新增受限 `host.exec`；
  本契约不提供任意命令入口。批量命令由 panel 选择固定 kind/工具，逐节点审批。
- `cron_run` 的 `params.command` 是 `argv []string`，不是 shell 字符串；
  agent 仍按 cron task 的类型/允许清单校验。

### 10.3 查询

- `GET /v1/jobs/{id}`：返回 job；终态后保留 7 天（草案），过期
  `404 job_not_found` + `details.expired=true`。
- `GET /v1/jobs`：过滤 `status`、`kind`、`resource`、`since`、`limit`、`cursor`。
- `GET /v1/jobs/{id}/logs?after_seq=&limit=`：轮询兜底；返回 `items` + `next_cursor`。
- `GET /v1/jobs/{id}/events`：SSE 主路径（§10.4）。
- **job 所有权**：job 行记录 `client_id`。同节点有 `jobs:read` 的客户端可见元数据
  （id/kind/resource/status），但日志、参数、stdout/stderr 只对 owner + admin 可见。
  复用别人的 job id → `409 job_conflict`（`details.reason=job_id_reused`）；
  非 owner 取消/读日志 → `404 job_not_found`（不泄露存在性）。

### 10.4 SSE

```http
GET /v1/jobs/01J8.../events HTTP/1.1
Authorization: Bearer <jwt>
Last-Event-ID: 41
Accept: text/event-stream
```

```text
retry: 3000

id: 42
event: progress
data: {"job_id":"01J8...","percent":40,"message":"copying files","at":"2026-12-04T02:54:44Z"}

id: 43
event: log
data: {"job_id":"01J8...","seq":17,"level":"info","stream":"stdout","line":"...","at":"..."}

id: 44
event: status
data: {"job_id":"01J8...","status":"succeeded","exit_code":0,"at":"..."}

id: 45
event: done
data: {"job_id":"01J8...","status":"succeeded","exit_code":0,"at":"..."}
```

- `id` 是 job 事件 seq（单调，从 1 开始）；`Last-Event-ID`/`after_seq` 续传。
- `event` 类型：`status`、`progress`、`log`、`done`、`reset`、`error`。
- `done` 后服务端关闭；客户端不要继续等。
- 游标过期：`event: reset`，`data: {"reason":"cursor_expired","oldest_seq":N}`；
  客户端重新 `GET /v1/jobs/{id}` 和 `/logs`。
- 流中错误：`event: error`，`data: {code,message,request_id}`，然后关闭。
- 同一 job 允许多个 SSE 订阅者；agent 不因为一个订阅者断开而取消 job。
- 事件保留：与 job 同生命周期；日志行单独保留 7 天/100k 行/10 MiB（草案）。

### 10.5 取消与并发闸门

- `POST /v1/jobs/{id}/cancel`：
  - `queued` → 直接 `canceled`；
  - `running` → 设 `cancel_requested=true`，尽力 kill 子进程/scope；
  - 终态 → `409 job_not_cancelable`；
  - 重复 cancel → 200 + `already_canceled:true`。
- 并发：默认 4；这是每节点 job 闸门，不是 panel 批量并发（后者默认 3/最大 8，§14.7）。
  按 kind 还有闸门：
  - `site_backup` / `db_backup`：每节点 1；
  - `app_*`：每 app 1；
  - `db_restore`：每 server 1；
  - `site_cert_*`：每 site 1；
  - `ssh_harden` / `firewall_apply`：全局 1。
- 闸门忙：`409 job_conflict`，`details.holder_job_id`、`details.resource`。
- 队列上限 100；满 → `429 rate_limited`，`details.reason=queue_full`。
- 取消/重试也要遵守闸门；重试在旧 job 终态后才能提交。

### 10.6 持久化

- job 元数据、事件、日志写 agent SQLite；不是内存 map。
- agent 重启：
  - `queued` 且未开始的 job 可以继续排队（如果实现支持）；v1 先标记 `interrupted`；
  - `running` → `interrupted`，`code=agent_restarted`，不自动重跑；
  - 终态 job 保留，可查询/重试。
- panel 断开/重启不影响已接受 job；这是与现状最大的差异（§16）。
- job 执行进程与 agent 生命周期解耦：agent 重启不应留下孤儿 scope；
  启动时清理 `interrupted` job 的 scope/临时目录。

---

## 11. 文件与终端

### 11.1 文件三环策略

所有文件端点必须走 agent 侧三环策略（`internal/core/policy`，plan 01 §7.3）：

| 环 | 范围 | 规则 |
|---|---|---|
| 系统区 | `/etc`（除代管）、`/usr`、`/bin`、`/boot`、`/proc`、`/sys`、`/dev`、`/root` | 写永不；读仅限只读组 |
| 面板代管区 | `/opt/saopanel/www`、`state/site-conf`、`state/{acme,certs,snapshots,backups,site-trash}`、`log`、`apps`、`data` | 可读可写（自动登记） |
| 用户工作区 | `/data`、`/srv`、`/mnt`、`/opt/projects`、`/home/<user>/<非点目录>` | 默认 ro，授权后 rw |

判定顺序（不能省）：

```text
Clean → Abs → EvalSymlinks（不跟随最后一级）
→ 命中不可授权底？拒绝
→ 逐级 mountinfo 检查嵌套挂载
→ 落在哪个环、条目 ro/rw → 命中才通过
→ 写：O_NOFOLLOW、扩展名白名单、大小上限
```

- 拒绝原因放 `details.reason`（§5.4）。
- `mountinfo` 读失败时写操作 fail closed（`mountinfo_unavailable`），读可用上一份快照。
- 点目录（`.ssh`、`.aws`、`.gnupg`、`.kube`、`.docker`、`.git-credentials`）
  不继承父级授权。
- 叶子软链：写拒绝（`symlink_leaf`）；读解析目标后按目标所在环复查。
- 不提供“警告后继续”；越界就是拒绝。
- panel 不能通过 API 传 roots 来放宽策略；roots 是 agent 配置/策略状态。

### 11.2 上传/下载/大文件

**小文件写**：`PUT /v1/files/content?path=`，body <=4 MiB，`Content-Type` 文本/JSON；
approval 绑定 path + 原始 body；`If-Match` 覆盖，`If-None-Match: *` 创建。

**大文件上传（分片，P8 upload sessions）**：

1. `POST /v1/files/uploads`
   ```json
   { "path": "/data/www/app.tar.gz", "size": 104857600, "sha256": "...", "mode": "0644" }
   ```
   - 需要 approval（`tool=files.upload`），args_hash 绑定这份 JSON；`sha256`/`mode` 可省略；
   - 同时接受 `If-None-Match: *`（只能新建）或 `If-Match: "file:<sha256>"`（覆盖必须
     带当前 etag）；init 时的判断写进 session，complete 时再校验一次；
   - 返回 `201`：
     ```json
     { "upload_id": "0123...", "upload_url": "/v1/files/uploads/0123...",
       "chunk_size": 8388608, "chunks": 13, "max_bytes": 8589934592,
       "expires_at": "2026-12-08T07:00:00Z" }
     ```
2. `PUT /v1/files/uploads/{upload_id}/chunks/{index}`，body 是原始字节
   （`application/octet-stream`），每个 index 的大小由 `chunk_size` 和 `size` 决定：
   - 只接受 `index == 已提交分片数`；`index` 已提交且字节相同 → 200（重试幂等），
     字节不同 → `409 upload_chunk_conflict`；跳跃 → `409 upload_out_of_order`；
   - 长度不符 → `422 upload_size_mismatch`，agent 把临时文件截回已提交前缀；
   - 不需要 approval；upload session id（128-bit 随机）就是授权。
3. `POST /v1/files/uploads/{upload_id}/complete`
   - 单写者：并发 complete 只有一个 200，另一个 `409 upload_conflict` 或 `404`；
   - 校验临时文件 size 与 `sha256`，再按 init 记录的 precondition 复查目标；
   - 通过同一条写 pipeline 流式写入目标（snapshot → 目标目录临时文件 → fsync →
     原子 rename → 回读校验 → audit），返回与同步 upload 相同的 `FileWriteResult`；
   - `sha256` 不符 → `422 upload_hash_mismatch`，目标不被触碰；
   - 成功后结果保留 1h，complete 重试返回同一结果（`state=done`），不会再次写目标；
   - complete 失败/取消/过期都会删除临时文件，session 不可续传。
4. `DELETE /v1/files/uploads/{upload_id}` 取消并删除临时文件（stop-loss，不需 approval）。

- 限制：单文件 8 GiB、分片 8 MiB、每节点 8 个并发 session、临时文件配额 16 GiB
  （按声明的 size 预留）、24h 过期、5 分钟清理循环；启动时清空上次进程的 session。
- 临时文件在 `<root>/state/uploads/<id>.part`，目录 0700、文件 0600；只允许
  `<id>.part` 形状的孤儿文件被清理。
- 断点续传不在 v1；分片重试只覆盖“最后一个已提交分片”的幂等重传，重启后必须整文件重传。

**下载**：`GET /v1/files/download?path=` / 备份下载 / 镜像导出：
- 成功：`application/octet-stream`，`Content-Length`、`Content-Disposition`、`ETag`；
- 支持 `Range`（可选）；不支持时返回 200 全量；
- 失败：JSON 信封；
- 读不需要 approval，但需要 scope，且写审计。

### 11.3 终端

**Ticket**：

```http
POST /v1/terminal/sessions
Authorization: Bearer <jwt>
X-Approval-Token: <approval jwt>
Content-Type: application/json

{ "target": "container:web-1", "shell": "bash", "cols": 120, "rows": 32 }
```

```json
{
  "ok": true,
  "data": {
    "ticket": "tk_...",
    "expires_in": 60,
    "ws_path": "/v1/terminal?ticket=tk_...",
    "target": "container:web-1",
    "shell": "bash"
  },
  "error": null,
  "request_id": "req_...",
  "meta": { "...": "..." }
}
```

- ticket 60 s、单次使用、绑定 `client_id + node_id + target + shell`；
  agent 只存哈希，不落明文。
- ticket 在 URL query（浏览器 WS 不能自定义 header），因此必须：
  - access log/审计脱敏 `ticket` 参数（记 `ticket=***`，不记完整 URL）；
  - ticket 响应 `Cache-Control: no-store`、`Referrer-Policy: no-referrer`；
  - 不在页面/JS 日志/错误上报里回显 ticket；
  - WS 升级校验 `Origin` 白名单（浏览器入口）；BFF 代理 WS 时由 BFF 校验，
    agent 只接受 BFF 的已认证连接。
- `target` 空 = 宿主 shell；`container:<id>` = 容器 exec，容器必须在允许清单且 running。
- `shell` 闭集：`sh`、`bash`、`ash`；空 = agent 默认。
- 需要 approval（`tool=terminal.open`，args_hash 绑定 target/shell/cols/rows）。
- 一个 ticket 只能升级一次 WS；重放 → `401 terminal_ticket_invalid`（WS 升级前）。

**WebSocket**：

```http
GET /v1/terminal?ticket=tk_... HTTP/1.1
Upgrade: websocket
Sec-WebSocket-Protocol: saopanel.terminal.v1
```

- 子协议 `saopanel.terminal.v1`；不接受则 400。
- 帧：
  - 二进制：PTY 原始字节（输入/输出）；
  - 文本 JSON 控制：
    - agent → client：`{"type":"opened","user":"root","root":true,"shell":"bash","cols":120,"rows":32,"target":"..."}`
    - agent → client：`{"type":"exit","code":0,"reason":"..."}`
    - agent → client：`{"type":"error","code":"...","message":"..."}`
    - client → agent：`{"type":"resize","cols":120,"rows":32}`
    - client → agent：`{"type":"close","reason":"..."}`
- 未知文本控制帧：忽略并记 debug；未知二进制帧按输入处理（PTY 字节）。
- 限制：2 session/node、idle 10 min、lifetime 30 min、单帧 64 KiB。
- **不提供任意 shell**：没有 `command`/`argv`/`shell path` 字段；agent 拥有 shell
  二进制和参数；容器 exec 也只接受允许清单里的容器。
- 终端输入输出不写审计内容（避免记录密码/密钥），只记 session 元数据：
  `client_id`、`actor`、`target`、`shell`、开始/结束、字节数、exit code。
- 现有 WSS terminal 帧（`pkg/protocol/terminal.go`）保留给旧 panel；与 HTTP WS
  共享 terminal manager 和 2/node 限制，避免双开绕过。

---

## 12. 兼容与降级

### 12.1 协商顺序

panel 连接/重连/agent 升级后：

1. `GET /v1/capabilities`（带 `If-None-Match`）。
2. 检查 `api_version` 是否支持；不支持 → 不调用业务端点，显示“agent 版本不兼容”。
3. 检查 `min_client_version`；panel 低于它 → 提示升级 panel。
4. 按 `domains` 过滤页面/按钮；`write=false` 只读；缺 feature 隐藏 tab。
5. 缓存 capabilities，按 `etag` 失效；agent 重启/升级后重新拉。

不要“先调用，失败再隐藏”。capabilities 是 UI 投影的数据源，不是可选优化。

### 12.2 未知字段/端点/事件

- 读请求的未知 query/JSON 字段：忽略（向前兼容）。
- 写请求 body：严格校验（`additionalProperties: false`），未知字段 → `422 args_invalid`；
  避免 `confirm`、`risk`、`expected_version` 拼错后被静默忽略。
- 响应未知字段：客户端忽略。
- 未知 enum 值：客户端必须容忍（显示 raw 值 + “未知状态”），不能崩溃；
  安全决策（risk/approval）不适用“容忍未知”，未知 risk 一律拒绝。
- 未知端点：`404 not_found`，`details.supported_api_versions=["v1"]`。
- 未知 SSE event：客户端忽略。
- 未知 WS 文本控制帧：忽略；未知二进制按 PTY 输入处理。
- 未知 `/vN`：`400 unsupported_api_version`，`details.supported_api_versions`。

### 12.3 最低版本与拒绝

- agent 不接受 `api_version` 之外的 `/vN`；`/v1` 内不按客户端版本拒绝请求。
- panel 负责“最低 panel 版本”判断；agent 不信任 `User-Agent`/`X-Client-Version`。
- agent 可以在 capabilities 里给 `deprecated`，panel 显示升级提示。
- 旧 panel 仍走 WSS `tool.call`；agent 不因为 HTTP API 上线就关掉 WSS（§13）。

### 12.4 弃用

- 字段/端点弃用：`Deprecation`/`Sunset` 头 + capabilities `deprecated` + 文档。
- 至少 6 个月或 2 个 minor release；安全漏洞可以缩短，但要在 release notes 说明。
- 删除只在 `/v2`；`/v1` 保留到 sunset。
- 生成客户端按 OpenAPI 版本固定；升级客户端是显式动作，不静默漂移。

---

## 13. 与现有 WSS 的关系

### 13.1 WSS 仍负责什么

现有链路：agent 主动连 panel `/agent`，帧类型见 `pkg/protocol/protocol.go`：
`hello/welcome/heartbeat/snapshot/tool.call/tool.result/job.*/terminal.*`。

长期保留：

1. **存在/心跳**：agent → panel 的在线状态、最后心跳、快照；节点页/离线判定继续用。
2. **事件推送（迁移期）**：`/v1/events` SSE 上线前，WSS 可以推事件；上线后 panel
   优先 SSE，WSS 事件作为兜底。
3. **反向 HTTP 隧道**：agent 在 NAT 后、panel 不能直连时，panel 在 WSS 上发 HTTP
   请求；这是传输，不是第二套 API。

不再长期保留：

- `tool.call` 作为领域操作的主路径；新功能只加 HTTP 端点，不再加 WSS 工具。
- `job.run` 作为新 job 的主路径；新 job 走 `/v1/jobs` 或领域端点。
- `terminal.*` 作为新客户端的主路径；新客户端走 `/v1/terminal` ticket + WS。

### 13.2 HTTP 是长期契约

- OpenAPI 是唯一契约；WSS 帧不是公开 API。
- 第三方 app/脚本只依赖 `/v1`；不要求他们实现 WSS。
- panel 的 BFF 也优先 `/v1`；WSS 只用于 presence/隧道/旧工具兜底。
- 新领域能力必须先有 HTTP 契约，再有 WSS 兼容（如果需要）。

### 13.3 迁移期并存

| 阶段 | HTTP | WSS |
|---|---|---|
| P1 | health/capabilities/inventory 只读 | 不变；tool.call 继续 |
| P2 | file/logs 读写 | file/logs 的 tool.call 逐步弃用 |
| P3 | site 读写 | site tool.call 逐步弃用 |
| P4 | app/db/cron/docker/redis/security | 旧工具保留只读/兼容 |
| P5+ | 全部领域 | presence/events/tunnel；tool.call 仅旧 panel |

- 同一个资源在迁移期只能有一个写路径。panel 用 `source=panel|agent` 开关决定；
  切换后旧路径只读，不能双写。
- agent 侧 HTTP 和 WSS 调同一套 domain service；审计都写同一个 sink；
  不允许两套实现各写各的。
- job：HTTP 和 WSS 共用一个 job store；WSS 创建的 job 在 `/v1/jobs/{id}` 可见，
  取消/重试两边都生效。
- terminal：HTTP WS 和 WSS terminal 共用一个 terminal manager；2/node 限制共享。
- 迁移期 panel 可以同时持有 WSS 和 HTTP 连接；不要因为 HTTP 可用就假定所有工具都已迁移。

### 13.4 隧道边界

- 隧道只转发已认证的 HTTP 请求；不绕过 JWT/approval/scope。
- 隧道必须保留 method/path/query/headers/body/streaming；SSE 要逐块 flush。
- 隧道不改变 `client_id`：agent 看到的仍是 panel 签的 JWT。
- 隧道帧格式、多路复用、背压、超时未定稿（§17 Q2）；在定稿前，远程节点优先直连 TLS。
- 不允许 panel 把任意 URL 塞进隧道（SSRF）；只允许已注册节点的 agent API。

---

## 14. Panel BFF 的职责

### 14.1 保留

- 登录、会话、RBAC、每用户 2FA、恢复码、API Key、CSRF、限流、入口门禁、面板 TLS。
- 节点注册表、连接模式（direct/forward）、多客户端凭据、版本/能力缓存。
- `/api/*` BFF 外观：鉴权后按当前节点转发到 agent `/v1/*`；SSE/WS 透传；错误码统一。
- 跨节点 dashboard、节点页、批量命令、审计聚合、AI 编排。
- 面板自更新/自备份/自身设置。

### 14.2 不再保留

- 站点/应用/计划任务/数据库/证书/备份/回收站的领域表和领域 service。
- 直接读节点文件、直接连节点数据库 DSN、直接执行宿主命令。
- 模块之间的业务调用；改为调用 agent API。

### 14.3 路由与转发

- 显式节点：`/api/nodes/{node_id}/v1/...` → `http(s)://agent/v1/...`。
- 当前节点：`/api/v1/...` → 会话选中的节点；没有选中 → `409 node_required`，
  不允许 `pick()` 猜。
- 写路径**禁止** fallback 到“最近心跳节点”；节点必须显式。
- BFF 只代理已注册节点；目标 URL 来自节点注册表，不接受请求参数里的 URL。
- 转发时：
  - 去掉 `Cookie`、`X-CSRF-Token`、`Origin`、`Referer`、`X-Real-IP`；
  - 设置 `Authorization: Bearer <agent JWT>`；
  - 透传 `X-Request-Id`、`Idempotency-Key`、`If-Match`、`If-None-Match`、
    `X-Approval-Token`、`Last-Event-ID`、`Range`；
  - 不转发任意 `X-Forwarded-*`；需要时由 BFF 自己加并校验；
  - 过滤响应 `Set-Cookie`；保留 `ETag`、`Retry-After`、`Content-Range`。
- TLS 校验开启；不允许 `InsecureSkipVerify`；mTLS 可选。
- 浏览器发起的 WS 必须校验 `Origin` 白名单；agent↔panel 的节点链路不是浏览器，
  可继续用 token 认证。终端 WS 优先经 BFF，避免放宽 CSP。

### 14.4 多 panel

- 每个 panel 有自己的 `client_id`、key pair、用户库；不共享 session。
- agent 信任多个 panel 公钥；每个 key 有独立 scope/吊销。
- 审计按 `client_id + node_id` 查询；panel 聚合时保留 `client_id`。
- P1–P5 第二 panel 只读（plan 12 §3.1）：capabilities `clients.write_clients=1`；
  P6 再打开多写，靠 `version`/`etag` 冲突。
- 旧版 B panel 仍拥有资源 DB 时：迁移前 A 只读/租约；不得 A、B 同时写同一 agent
  的同一资源。迁移完成后 B 切客户端模式，不再拥有资源表。

### 14.5 缓存与失效

- panel 只缓存 observed state：key = `(node_id, resource, etag)`；不是事实源。
- 失效：
  - `/v1/events` 收到 `resource.changed` → 按 resource 失效；
  - 写返回新 `etag` → 更新缓存；
  - `409 version_conflict` → 立即失效并重读；
  - 重连/agent 升级 → 清空该节点缓存 + 重新拉 inventory。
- 缓存不能用于写决策；写前必须 GET 单个资源拿当前 `etag`。
- 跨节点 dashboard 可以聚合缓存，但每个卡片标明 `node_id` + `observed_at`；
  不把 A 的站点显示在 B 的节点页。

### 14.6 错误映射

- agent `error.code` 尽量 1:1 透传；BFF 加 `details.node_id`、`details.client_id`。
- 旧 UI 需要 `msg` 的，BFF 把 `message` 映射成 `msg`；新 UI 用 `message`。
- `request_id` 原样保留；BFF 自己生成的请求也要有 `request_id`。
- 多节点聚合：每个节点一个结果对象；`partial=true` + `summary`；
  不允许把部分失败伪装成整体成功。
- BFF 层错误码：`node_required`、`node_unresolved`、`node_offline`、`node_not_found`、
  `proxy_failed`、`upstream_timeout`、`transport_unavailable`、`tunnel_down`；这些不出现在
  agent code 列表里。传输细节放 `details.transport=direct|forward|tunnel`，
  `tunnel_down` 只作为 reason，不把上游 502 一律翻译成“节点离线”。

### 14.7 批量

- 批量在 panel 节点页/编排层，不在 agent。
- 选择节点 → 选择固定操作 → 每节点审批 → 并发执行（默认 3，最大 8）→ 按节点聚合；
  每节点仍受 §10.5 的 job 闸门（默认 4）约束。
- 部分失败显式；每节点结果独立，不把部分失败伪装成整体成功。
- 没有 `/v1/fleet`、`/v1/fanout`；agent 只处理本节点。

---

## 15. 非目标

明确不做：

1. **不把用户/会话/RBAC/2FA/CSRF 下放 agent。** agent 没有用户表、没有登录页、
   没有角色矩阵；它只验证签名 token 和 scope。
2. **不做任意 shell。** 没有 `sh -c`、没有 `command` 字符串、没有 `host.exec`
   （v1）；终端只开固定 shell/容器 exec，批量命令只走固定 kind/argv 白名单。
3. **不做任意 SQL 代理。** v1 不提供 `POST /query`；数据库 API 只做元数据/用户/备份。
4. **不做任意 Redis 命令。** 只有固定动作。
5. **不做每模块微服务。** 每节点一个 agent；panel 可以有多个，但都是客户端。
6. **不做 panel 之间的资源表同步。** 不复制站点/应用/数据库；靠 agent 版本/事件。
7. **不做 agent 之间的 mesh。** 没有 agent-to-agent 调用；跨节点由 panel 编排。
8. **不做 agent 侧审批 UI/决策。** approval 由 panel 决策、agent 校验。
9. **不做默认公网暴露。** 默认 loopback；远程必须显式 TLS/隧道。
10. **不做 last-write-wins。** 写必须带版本前置条件；冲突返回 409。
11. **不做 node 注册 API。** 节点注册表在 panel；agent 的 `node_id` 是本地身份。
12. **不做 Windows/Kubernetes/多租户。** 与 plan 12 一致。

---

## 16. 与 plan 12 / 现有代码的差异

> 这一节是 P0 的“对齐清单”。发现冲突不改 plan 12，只在这里记录；实现时逐条确认。

### 16.1 与 plan 12 的差异/细化

| # | plan 12 / 现状 | 本契约 | 处理 |
|---|---|---|---|
| 1 | plan 12 §4.3 信封 `{ok,data,error:{code,message,details},request_id}`（`request_id` 在顶层） | 顶层 `request_id` + `error.request_id` 同时存在，值相同 | 兼容两种读法；见 §5.1 |
| 2 | plan 12 §4.2 files 写成 `/list\|read\|write\|mkdir\|chmod\|archive\|trash` 动词子路径 | 改为 `/v1/files` + `/content` + `/directories` 等资源化路径 | 初稿细化；如果坚持动词路径，按 plan 12 改回，语义不变 |
| 3 | plan 12 §3.1：P1–P5 第二客户端只读，P6 才多写 | 契约从第一天支持多客户端；用 `capabilities.clients.write_clients` 表达阶段限制 | 契约形状不变，阶段由配置/能力控制 |
| 4 | plan 12 §4.2 证书 `/v1/sites/{id}/certificates`，现有模块 `/cert` 单数 | 用复数 `/certificates` | BFF 映射；agent 新 API 用复数 |
| 5 | plan 12 §4.2 数据库 `/v1/databases`、`/v1/databases/{id}/users` | 嵌套到 `/v1/databases/servers/{server_id}/...` | 明确 server-first；避免 `{id}` 歧义 |
| 6 | plan 12 §7 “所有写端点要求 approval” | `jobs.cancel`、`firewall.undo` 例外；终端需要 approval | 止损动作免审批；见 §4.7 |
| 7 | plan 12 §4.2 `/v1/terminal`（WS） | 增加 `POST /v1/terminal/sessions` mint ticket | 一次性 ticket 的必要前置；不改变 WS 端点 |
| 8 | plan 12 §11.2 未决定 `host.exec` | v1 不提供；job kind 闭集 | 与“未决”一致；需要时另开契约 |
| 9 | plan 12 §4.1 “默认只监听 127.0.0.1；远程 TLS” | 同；增加“非 loopback 无 TLS 拒绝启动” | 更严格的落地约束 |
| 10 | plan 12 §4.3 “生成 TypeScript/Go 客户端” | 同；OpenAPI 是唯一源 | P0 只出契约，不生成代码 |

### 16.2 与现有代码的差异

| # | 现有代码 | 本契约 | 影响 |
|---|---|---|---|
| 1 | `internal/core/invoke/invoke.go:50` 信封 `{ok,data,error:{code,msg},meta}` | `{ok,data,error:{code,message,details,request_id},meta}` | BFF 映射；旧客户端继续用旧形状 |
| 2 | `internal/core/approval/context.go:15` `HashArgs(tool, compact JSON)` | `sha256(method+path+raw body)` | panel 需要新的 agent hasher；旧 approval 不能用于 agent |
| 3 | `internal/core/approval/approval.go:61` `Approval` 无 `node_id`/`client_id`；agent 无消费表 | approval token 绑定 `client_id + node_id + approval_id + tool + args_hash + actor + exp + jti`；agent 建 `approval_consumed` | panel DB 加列；agent P1 建 DDL、P2 起消费（§4.6.1） |
| 4 | `sp_sites.version` / `internal/site/model.go:46` `Site.Version` 是配置版本 | API `config_version` 映射该列；agent DB 新增 `resource_version`，API `version` 映射它 | 不改 DB 列名；BFF/DAO 映射 |
| 5 | `sp_database_servers.version` / `server_types.go:28` 是引擎版本 | API `engine_version` 映射该列；`resource_version` 另加 | 不改 DB 列名；BFF/DAO 映射 |
| 6 | `sp_appstore_installed.version` 是应用版本 | API `app_version` 映射该列；`resource_version` 另加 | 不改 DB 列名；BFF/DAO 映射 |
| 7 | `internal/core/nodehub/call.go:35` 无选择器走 `pick()`（最近心跳） | agent API 没有节点选择器；BFF 必须显式节点 | 写路径禁止 `pick()` fallback；P1 先去掉写路径 fallback |
| 8 | `internal/agentcore/agent.go:265` 链路结束 `cancelAll()` | job 持久化；panel 断开不取消 | 目标态与现状相反；实现要改 job 生命周期 |
| 9 | `internal/modules/terminal/ticket.go:19` ticket TTL 10 min；`http.go:33` 仅 admin，无 approval | agent ticket 60 s + approval + 绑定 target/shell | 更严格；BFF 负责用户体验 |
| 10 | `internal/modules/logs` 读 panel 本机文件 | agent 只暴露注册 source，不接任意 path | panel 日志页改为代理；旧本机路径删除 |
| 11 | `internal/modules/file` 读 panel 本机；`MaxUpload=2 GiB` | agent 三环 + 两阶段上传 | panel 文件页改为代理；路径策略只在 agent |
| 12 | `internal/modules/docker/module.go:9`、`redis/module.go` 明确 co-located | agent API 让它们成为节点能力 | 实现仍可 co-located，但契约按节点寻址；`pick()` 不能用于写 |
| 13 | `internal/api/jobs.go:178` 只有 `/api/jobs` 轮询，无 SSE（panel 侧 jobs 已在 P7-4 删除，现只有 agent `/v1/jobs`） | agent 提供 `/v1/jobs/{id}/events` SSE | 页面直接轮询 agent，后续切 SSE |
| 14 | `internal/api/health.go` 健康响应不是信封 | agent health 用信封 | BFF 映射；`/healthz` 保持简单 |
| 15 | `pkg/protocol.Version = 1` | `protocol_version` 从 1 开始；与 `api_version` 分开 | 不要用 `protocol.Version` 当 API 版本 |
| 16 | `internal/modules/site/http.go:158` 错误 `{ok:false,error:{code,message}}` | agent 错误多 `details/request_id` | BFF 映射；旧模块 HTTP 最终删除 |
| 17 | `internal/modules/logs/http.go:134` tail SSE 用 offset | agent SSE 用 `id`/`Last-Event-ID` + `after_seq` | 语义兼容；agent 重新实现 |
| 18 | 现有 `docker`/`redis`/`system` 工具有自己的错误码（`docker_*`、`redis_*`） | agent API 收敛到稳定 code 列表；domain-specific 放 `details.reason` | 不要直接把 131 个工具的错误码搬进契约 |
| 19 | 现有 `site` 备份只接受 `"local"` 节点 | agent API 的节点就是 agent 自己 | 迁移后 `node_id` 由 agent 填，不接受客户端指定 |
| 20 | 现有 panel 的 `sp_sites` 等表无 `node_id` | agent 库每节点独立；panel 只缓存 | 迁移分类另做（P0 另一份交付） |
| 21 | 现有 panel 幂等只按 key；job 结束后换 key 重建（`internal/jobs/submit.go:40-52`）；`jobs.idx_jobs_idem` 非唯一 | agent 用独立 `idempotency_keys` 表，唯一键含 `client_id/method/request_target`；24h 回放；不改 `jobs` 唯一索引 | 旧行为迁移时替换 |

### 16.3 跨文档待定/已对齐

| 主题 | 其他文档 | 本契约 | 状态 |
|---|---|---|---|
| scope 词表 | `multi-panel` §2.3 用 coarse `read/write/destructive/job/terminal` | domain scopes；§3.3 给映射 | 已对齐；wire value 以本契约为准 |
| 并发版本列 | `multi-panel` §3.1 建议 `resource_version` | 采纳；§7.6 | 已对齐 |
| 审批消费表 | `agent-data-ownership` §2.7.3 `approval_consumed`（P1 建 DDL、P2 起消费；复合主键 `(client_id, jti)`） | 采纳；§4.6.1 | 已对齐：P2 起消费（P1 仅 DDL） |
| 幂等先于审批 | `multi-panel` 附录 A #16 | 采纳；§4.1.1/§6.1 | 已对齐 |
| 幂等唯一键 | `multi-panel` §3.4 已改为独立 `idempotency_keys` | 采纳；§6.1 独立表，唯一键 `(node_id, client_id, method, request_target, idempotency_key)` | 已对齐：独立 `idempotency_keys` |
| `idempotency_keys` 列 | `multi-panel` §3.4 不含 `approval_jti` | 本契约同样不含；approval 关联走 `approval_consumed`/`request_id` | 已对齐：均不含 `approval_jti`，approval 关联走 `approval_consumed`/`request_id` |
| job 所有权 | `multi-panel` §3.4 | 采纳；§10.3 | 已对齐 |
| 节点身份/enrollment | `docs/design/node-identity-enrollment.md`（P0 已交付） | 本契约只引用，不定义 node token/enrollment | 已对齐：外部设计 `docs/design/node-identity-enrollment.md`；本契约只引用 |
| job 状态 | `multi-panel` §3.5 有 `canceling`/`unknown` | v1 用 `cancel_requested` + `interrupted` | 待定 |
| 终端配额 | `multi-panel` §2.4 建议每客户端 1 个 | v1 只规定 2/node | 待定 |
| 终端帧/缓冲 | `multi-panel` §2.4 1 MiB WS 帧 / 256 KiB 缓冲 | v1 64 KiB 单帧 | 待定（更保守） |
| 非流响应缓冲 | `multi-panel` §4.4 8 MiB | v1 4 MiB | 待定 |
| `host.exec` | `multi-panel` §5.2 按受控 argv 设计 | v1 不提供 | 待定（plan 12 §11.2） |
| 批量 approval TTL | `multi-panel` §9 建议 15 min | v1 默认 5 / 最大 10 min | 待定 |
| `force` 覆盖 | `multi-panel` §3.1 管理员强制覆盖 | v1 无强制覆盖入口 | 待定 |
| `drift_detected` / `lease_*` / backpressure | `multi-panel` §3.1/§3.6/§4.4 | §5.6 列为 P6 候选 code | 待定 |
| `changed_by_client` / `changed_fields` | `multi-panel` §3.1 建议扩展 | 未定义；panel 从审计/事件补 | 待定/可选 |
| `PATCH` 语义 | `multi-panel` §3.1 示例用 PATCH | v1 主要用 PUT | 待定（§17 Q14） |
| 传输命名 | `multi-panel` §4.1 分开 `forward`/`tunnel` | §2.3 合并为“远程转发”，`details.transport` 区分 | 语义对齐，命名不同 |

---

## 17. 未决问题

1. **默认端口**：`127.0.0.1:7443` 只是草案；需要和 install.sh/systemd/firewall 一起定。
2. **WSS 隧道帧格式**：HTTP/1.1 over WSS 的多路复用、流式、背压、超时；
   在定稿前远程节点优先直连 TLS。
3. **agent DB 与 job 保留**：job 事件/日志保留 7 天、100k 行、10 MiB 是草案；
   需要和 1C1G 内存/磁盘预算一起定。
4. **终端审批 UX**：每次开终端都要 approval 是否可接受？是否允许 panel 发“会话级”
   approval（仍然绑定 target/shell，但覆盖多次 ticket）？当前契约是一次一审批。
5. **`jobs.cancel` 免审批**：是否所有 cancel 都免，还是 destructive job 的 cancel
   仍需审批？当前契约全部免。
6. **多客户端阶段开关**：`write_clients=1` 是配置还是编译期？P6 打开时如何通知 panel？
7. **`resource_version` 的回填与映射**：agent DB 新增 `resource_version`，API `version`
   映射它；现有行导入时统一置 1，还是按 `updated_at` 派生？BFF 的 `Site.version` ↔
   `config_version` 映射是否足够，还是 panel 内部也改名？
8. **文件 API 形状**：资源化路径 vs plan 12 的动词子路径；大文件两阶段上传是否 v1
   必须，还是先只支持 <=4 MiB。
9. **数据库只读 schema/query**：v1 不提供任意 SQL；是否提供只读 `schema`/`explain`
   端点，需要单独威胁建模。
10. **事件保留**：10k/24h 是否够；是否需要持久化到 agent DB 并支持更长回放。
11. **local-admin token 免审批**：break-glass 是否应该只允许“启动/诊断”白名单，而不是全部
   写操作？当前契约是全部 + critical 审计。
12. **TLS/mTLS 证书生命周期**：agent 直连证书由谁签发/轮换；panel 如何 pin。
13. **客户端生成**：OpenAPI → Go/TS 的生成器、CI 校验、版本固定；P0 未选型。
14. **PATCH 语义**：本契约大部分用 `PUT` 全量替换；是否需要对 Site/App 配置提供
   字段级 `PATCH`，以及冲突合并规则。
15. **错误码弃用策略**：新增容易，删除难；是否需要 `code` 的 `deprecated` 列表和
    迁移窗口。
16. **`host.exec`**：plan 12 §11.2 未决；如果新增，必须是 argv + allowlist + 超时 +
    输出上限 + 单独 scope，不能变成 shell。
17. **approval TTL**：5 min 默认/10 min 最大是否够用；ACME/长操作是否需要更长。
18. **agent API 默认开关**：P1 是否默认启用 loopback HTTP，还是需要显式配置；
    默认启用会增加攻击面，默认关闭会增加迁移摩擦。

---

## 18. 验收与下一步

P0 本文的验收：

- [ ] 本文与 `agent-api.openapi.yaml` 评审通过；OpenAPI 能被 YAML 解析器加载。
      当前环境没有 PyYAML/OpenAPI linter；P0 只做 YAML 解析 + `$ref`/operation 结构检查，
      lint 在 CI 里补。
- [ ] 职责矩阵不再出现“panel 也写、agent 也写”的模块。
- [ ] 认证/approval token 的 claims、哈希、重放语义经安全评审。
- [ ] 错误码列表冻结；panel/agent 双方按 code 分支的测试用例列出。
- [ ] `version`/`etag`/`409 version_conflict` 的并发写场景有 mock 测试计划。
- [ ] job/SSE 的断线重连、取消、agent 重启语义有测试计划。
- [ ] 文件三环、终端 ticket、无任意 shell 的边界经安全评审。
- [ ] 与 plan 12 的差异逐条确认（§16），不默默改 plan。

P1 的第一步（不在本文实现）：

1. agent 增加 loopback HTTP listener + `/v1/health`、`/v1/capabilities`、`/v1/inventory`。
2. panel BFF 增加 `/api/nodes/{id}/inventory` 代理；dashboard 改读 agent。
3. 写路径去掉 `pick()` fallback；home node 显式化。
4. 用 mock agent 跑通 health/inventory 契约测试；再谈 file/logs 纵切。

---

## 附录 A：请求示例

### A.1 读 capabilities

```bash
curl -sS http://127.0.0.1:7443/v1/capabilities \
  -H "Authorization: Bearer $AGENT_JWT" \
  -H "X-Request-Id: req_demo_1"
```

### A.2 更新站点（带版本 + 审批）

```bash
BODY='{"name":"Blog","domains":["blog.example.com"],"root":"/opt/saopanel/www/blog","runtime":"static","expected_version":8}'
# approval token 的 args_hash 由 panel 对 method+path+BODY 原始字节计算；
# 这里不展示签名，避免把密钥/签名写进示例。

curl -sS -X PUT http://127.0.0.1:7443/v1/sites/blog \
  -H "Authorization: Bearer $AGENT_JWT" \
  -H "X-Approval-Token: $APPROVAL_JWT" \
  -H "If-Match: \"site:blog:8\"" \
  -H "Idempotency-Key: site-blog-20261204-1" \
  -H "Content-Type: application/json" \
  --data-binary "$BODY"
```

> 实际 approval token 的 `args_hash` 必须由 panel 对同一份原始字节计算，
> 不能手拼。

### A.3 创建备份 job

```bash
curl -sS -X POST http://127.0.0.1:7443/v1/sites/blog/backups \
  -H "Authorization: Bearer $AGENT_JWT" \
  -H "X-Approval-Token: $APPROVAL_JWT" \
  -H "Idempotency-Key: site-blog-backup-20261204" \
  -H "Content-Type: application/json" \
  -d '{"dest":"/opt/saopanel/state/backups","note":"before upgrade"}'
```

```json
{
  "ok": true,
  "data": {
    "job": {
      "id": "01J8Z3K4Q9",
      "kind": "site_backup",
      "resource": "site:blog",
      "status": "queued",
      "version": 1,
      "created_at": "2026-12-04T02:54:44Z"
    }
  },
  "error": null,
  "request_id": "req_demo_3",
  "meta": { "request_id": "req_demo_3", "audit_id": "aud_demo_3",
            "node_id": "n_7f3a", "api_version": "v1", "elapsed_ms": 4 }
}
```

### A.4 订阅 job 事件

```bash
curl -N http://127.0.0.1:7443/v1/jobs/01J8Z3K4Q9/events \
  -H "Authorization: Bearer $AGENT_JWT" \
  -H "Accept: text/event-stream" \
  -H "Last-Event-ID: 0"
```

### A.5 打开终端

```bash
# 1) mint ticket（需要 approval）
curl -sS -X POST http://127.0.0.1:7443/v1/terminal/sessions \
  -H "Authorization: Bearer $AGENT_JWT" \
  -H "X-Approval-Token: $APPROVAL_JWT" \
  -H "Content-Type: application/json" \
  -d '{"shell":"bash","cols":120,"rows":32}'

# 2) 用返回的 ws_path 升级 WS
#    GET /v1/terminal?ticket=tk_...
```

---

## 附录 B：术语

| 术语 | 含义 |
|---|---|
| agent | 每节点一个的节点执行面/领域 server |
| panel | 控制面/BFF/UI；可以有多个 |
| client | 持有 `client_id` 和签名 key 的 panel/第三方 app |
| approval token | panel 决策后签发的、绑定一次请求的 Ed25519 JWT |
| `version` | API 并发版本；映射 agent DB `resource_version` |
| `resource_version` | agent DB 新增列；并发版本，API `version` 的来源 |
| `etag` | 强校验器，`"<kind>:<id>:<version>"` |
| `config_version` | 站点配置版本（业务） |
| `job` | agent 持久化的长任务 |
| `SSE` | Server-Sent Events；job/events/logs 流 |
| `WSS` | panel ↔ agent 的现有 WebSocket 链路 |
| BFF | Backend for Frontend；panel 的鉴权/代理层 |

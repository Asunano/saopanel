# Agent 传输层设计（tunnel / mTLS / Host relay / direct overview）

> 2026-12-07。P8-0 要求的传输设计记录。实现已在工作树落地；本文描述**已实现**的
> 契约、边界和证据索引，不改代码。基线 HEAD `9d4a759`（P8 工作未提交）。
> 计划与冻结默认：`docs/plan/20-P8-跨主机多节点.md` §3、§9、§10；运行手册：
> `docs/ops/P8-rollout.md`；证据索引见 §8。

## 0. 一句话

agent 始终是节点领域的 server；panel 只是 BFF 和用户入口。跨主机只增加**数据面
传输**，不改变 `/v1` 的认证、审批、审计、幂等和错误语义。

## 1. 四层，不能混

| 层 | 通路 | 身份 | 选择方式 | 生效 |
|---|---|---|---|---|
| control plane | agent → panel `WSS /agent` | 每节点 `nct_` | agent `server:` | 重连 |
| data plane | panel → agent `/v1` | loopback：local-admin token；tunnel：`nct_`；mTLS：客户端证书 + local-admin token | 节点行 `api_transport=loopback\|tunnel\|mtls` | 下一次调用 |
| user entry | 浏览器 → panel | panel 会话 | 节点行 `entry_mode=relay\|direct` + `relay_host`/`public_url` | 立即 |
| control anchor | agent 出站连哪个 panel | `nct_` | `control_panel_id` + agent 重启 | 重启后 |

不变式：

1. tunnel/mTLS 只是 transport；agent 仍执行 `/v1` 的认证、审批、审计，panel relay
   不重写响应。
2. panel 不信任请求里的 NodeID；tunnel 绑定已认证节点，请求 NodeID 必须等于该节点。
3. 写权限由节点写 lease 决定（TTL 90 s、续租 30 s、冲突 `423`），与入口和 transport
   无关。
4. 跨主机部署不允许明文：`ws://` 只用于同机 loopback/开发；mTLS 不回退明文。
5. 远程节点不回退 loopback：tunnel/mTLS 不可用就 `503`，绝不把节点地址解析到
   panel 自己。
6. 每个 panel 用自己的 `nct_` 登记节点；`nct_` 不能跨 panel 复用，panel 的全局
   `state/node.token` 不是节点凭据。

## 2. 反向 tunnel（主数据面）

### 2.1 连接与身份

- panel 端点 `WSS /agent/tunnel`；agent 出站连接，不需要入站端口，NAT/防火墙友好。
- 只接受每节点 `nct_`。panel 全局 token 被拒：`401 unauthenticated`，日志
  `agent tunnel rejected ... err="bearer is not a node credential"`。
- 凭据只在 `Authorization` 头，不进 URL、日志或 argv。
- 一个节点只保留当前 socket；新连接替换旧 socket（`agent tunnel replaced`），旧
  socket 上的流随连接关闭而失败/取消。
- 首次成功连接把节点 `api_transport` 记为 `tunnel`；home loopback 节点保持 loopback。
- tunnel 要求的节点断线时返回 `503 agent_api_unavailable`，日志
  `agent tunnel required but not live; refusing loopback`；不做 loopback 回退。

### 2.2 帧格式

固定 8 字节头（version 1、frame type、flags、stream id 长度、payload 长度大端），
后接 ASCII stream id 和 payload；一条连接多路复用多个 stream。实现：
`internal/tunnel/frame.go`、`codec.go`、`meta.go`。

| 帧 | 方向 | 内容 |
|---|---|---|
| `REQUEST` | panel → agent | `RequestMeta`：method/path/query/headers/body_len |
| `BODY` | 双向 | 原始 body 块；flag 区分 request/response body |
| `END` | 双向 | body 结束；请求无 body 也必须发 |
| `RESPONSE` | agent → panel | `ResponseMeta`：status/headers/body_len |
| `ERROR` | 双向 | `ErrorMeta`：code/message；终止流 |
| `CANCEL` | 双向 | 放弃流；幂等，可与正常结束竞争 |

`body_len=-1` 表示长度未知（chunked 上传、SSE、无 `Content-Length` 的下载）。
metadata 上限：整包 64 KiB、头 128 个、单头名 256 B、单头值 8 KiB、method 16 B、
path/query 各 8 KiB；所有长度在分配 buffer 前校验。

### 2.3 代理与授权

- agent 只把 REQUEST 转发到自己的 `/v1`：路径必须以 `/v1` 开头，并拒绝 `..`、
  `?`、`#`、`\`；被攻破的 panel 也不能让 tunnel 触达非 API 路由。
- agent 用本机 local-admin token 覆盖 `Authorization`；方法、路径、query、头和
  approval 头原样保留。代理层不再做一次授权决定：用户认证、RBAC、CSRF 和审批在
  panel 侧完成，审批绑定 NodeID/tool/body 的规则不变。
- 响应状态、头和 body 原样回到 panel；relay 不改写。

### 2.4 流、背压与上限

| 限制 | 值 |
|---|---|
| 单帧 payload | 1 MiB（`MaxFramePayload`） |
| body chunk | 64 KiB |
| 单流单向字节 | 8 GiB（panel/agent 默认） |
| 单连接并发流 | 16 |
| 流空闲 / 总时长 | 2 min / 4 h |
| 连接空闲 / ping | 5 min / 30 s |
| 帧队列 | 64 帧/连接 |
| 拨号 / 写超时 | 5 s / 10 s |

- 背压端到端传递：浏览器或网络慢 → 帧队列满 → 阻塞 stream copy → 反压到上游；
  大流预算 2 条/节点是运维策略，代码允许 16 条并发。
- SSE 按帧 flush，不整体缓冲；文件按 chunk 转发，panel/agent 只持有当前 chunk。
- **没有 `nodes.tunnel.*` YAML 块**；改 8 GiB/1 MiB 需要改代码重编译。
- 端点限制不被 tunnel 放大：`PUT /v1/files/content` 4 MiB、`POST /v1/files/upload`
  64 MiB 缓冲；大下载走流式，是已证明的大传输路径。
- 未覆盖：真实 WAN/NAT、公网 CA、浏览器 HTTPS、超大/并发 WSS 压测（§9）。

## 3. mTLS（备用数据面）

### 3.1 agent 侧

```yaml
agent:
  api:
    transport: mtls            # loopback | mtls；tls 等未知值启动失败
    listen: "0.0.0.0:7443"     # loopback 时必须是 127.0.0.1/::1/localhost
    advertise: node.example.com:7443
    cert_file: /opt/saopanel/etc/agent/api.crt
    key_file: /opt/saopanel/etc/agent/api.key
    client_ca_file: /opt/saopanel/etc/agent/panel-ca.crt
```

- listener 使用 `RequireAndVerifyClientCert`、TLS 最低 1.2；缺文件、keypair 不匹配
  或 CA 不可解析都启动失败，不回退明文。
- `loopback` + TLS 文件 = 启动失败；`mtls` 缺任一文件 = 启动失败。
- 通配符 bind（`0.0.0.0`/`[::]`）必须配置 `advertise`；`advertise` 只影响 Hello 的
  `api_addr`，不改变 bind；scheme 必须匹配 transport（mTLS 必须 `https`），不允许
  path/query/fragment/userinfo 或通配符 host。
- `transport: mtls` 时 agent 不启动 tunnel client（tunnel proxy 是本机明文
  loopback，与 mTLS listener 不兼容），启动日志
  `agent tunnel disabled reason=agent.api.transport=mtls`。

### 3.2 panel 侧

```yaml
nodes:
  mtls:
    cert_file: /opt/saopanel/state/secrets/panel-mtls.crt
    key_file: /opt/saopanel/state/secrets/panel-mtls.key
    ca_file: /opt/saopanel/state/secrets/agent-ca.crt
```

- 三个路径必须同时设置；证书在第一次调用 `api_transport=mtls` 节点时才加载。
- 只接受 `https://` 地址；loopback 只接受 `http://`；`InsecureSkipVerify` 永远关闭，
  服务端证书按 `nodes.mtls.ca_file` 校验。
- 未配置客户端证书或握手失败 → `503 agent_api_unavailable`，**不回退** loopback
  或 tunnel。
- mTLS 只是机器身份；每次 `/v1` 请求仍带 local-admin Bearer（或只读 panel 的
  client JWT），写请求仍带 panel 签名的 approval token。
- 轮换：mTLS cert/key/CA 文件按 `(mtime,size)` 或 SIGHUP 热加载，下一次握手生效；
  已建立连接保留旧 TLS 会话直到关闭。`panel_tls` 本身仍需重启。
- 未覆盖：证书签发、per-node 客户端证书、CRL/OCSP、过期监控；一个 panel 客户端
  身份被所有 mTLS 节点共享（§9）。

## 4. Host-based Relay-Panel（用户入口，不是数据面）

Relay-Panel 代理的是次 panel 的 UI/API，不是 agent API；数据面仍是 tunnel/loopback。

- `relay_host` 存节点行（migration 0045，部分唯一索引）；匹配时去端口、小写。
- 命中 relay Host 的请求整条路径/query 原样反代到该节点的 `public_url`；保留上游
  `Host`，响应 `Location`/`Set-Cookie`/CSP 不改写，SSE 立即 flush，WebSocket 由
  `httputil.ReverseProxy` 透传。
- `X-Forwarded-Host`/`X-Forwarded-Proto` 由 panel 重算；客户端伪造的
  `X-Forwarded-For`/`Host` 被丢弃；`Authorization` 和 cookie 原样转发，因为它们是
  次 panel 自己 origin 的凭据。
- 命中 relay Host 的请求**不经过** master 的 IP/entrance/CSRF/security-header/admin
  门禁；B 必须自己登录、2FA、RBAC。B 应以 relay Host 为 canonical public origin，
  否则绝对链接会指向内网 target。
- 未知 Host 走 master 原路由，不代理；目标只来自节点行，请求头不能改变上游地址。
- 旧 `/relay/{id}/` 已退役：`404 relay_path_proxy_removed`，不访问上游。
- 错误：`404 relay_panel_unavailable`（行不是 relay/无 `public_url`）、
  `422 invalid_public_url`、`502 relay_panel_unreachable`。
- 部署输入：`relay_host` 的 DNS 和覆盖该 Host 的证书；HTTPS 终止在 master 或前置
  反代，panel 不做 ACME。

## 5. Direct 入口与只读总览

Direct 指用户浏览器直连次 **panel**；浏览器永远不直连 agent API。

- `entry_mode=direct` + `public_url`；保存时清空 `relay_host`，不允许同一节点同时
  暴露两种入口。
- 冻结不变量：`relay` ↔ anchor=master，`direct` ↔ anchor=次 panel；panel 不强制
  配对，由运行手册保证。
- `GET /api/nodes/{id}/overview`（admin 会话；GET-only，写方法 `405`）：
  - 只对 `entry_mode=direct` 且保存了 `public_url` 的节点生效，否则
    `409 overview_requires_direct` / `409 overview_public_url_missing`。
  - panel 服务端携带**当前** `sp_session` Cookie 读取 B 的 `/api/nodes`；只发
    `Cookie`、`Accept`、`User-Agent`（Go 自动加 `Accept-Encoding`），不发明
    Authorization/CSRF/approval/forwarded 头，也不伪造 panel-to-panel 凭据。
  - 返回 `{node,health,counts}` 投影：不返回 B 的 Cookie/HTML/public_url/lease；
    状态是 B 的判定（B 说 offline 就是 offline），不拿 A 的缓存覆盖。
  - 不跟随重定向（`502 secondary_panel_redirected`）、5 s 超时
    （`504 secondary_panel_timeout`）、响应体 1 MiB 上限；DNS 解析后拒绝
    metadata/link-local 目标。
  - 依赖共享 panel DB 的 users/sessions/auth key；独立 DB 或 B 拒绝会话时 fail
    closed `503 secondary_panel_auth_failed`，不合成 roster。
  - registry 是启动时加载：A 启动后 B 新建的行不会热加载，A 需重启或由 A 导入。
- 共享 DB 是一个管理域：A 的会话在 B 有效，overview 是**只读便利**，不是租户边界。
  单主机、本地块存储；SQLite WAL 不支持 NFS/SMB。

## 6. 选择与回退

| 场景 | 选择 | 允许的回退 |
|---|---|---|
| 同机 home 节点 | loopback `http://127.0.0.1:7443` | 仅 home 可从 tunnel 回 loopback |
| 远程节点，默认 | tunnel（无入站端口） | mTLS（证书就绪时）；绝不 loopback |
| 远程节点，tunnel 不可用 | mTLS（入站 7443 + 客户端证书） | 修网络/panel；绝不 loopback |
| 用户只访问 master | Relay-Agent（agent 数据面走 tunnel） | 修 tunnel；无 loopback |
| 用户需要次 panel UI | Relay-Panel（Host 反代到 B） | direct（B 的 URL/TLS 可用时） |
| 用户直连 B | direct + B 自己的登录 | relay（DNS/TLS 就绪时） |
| 控制锚点迁移 | `PUT /control-anchor` 落库 + agent 重启 | 反向改回 + 重启；无在线双活 |

## 7. 审计与可观测

- 日志（panel/agent 结构化日志）：`agent tunnel connected/replaced/disconnected/
  rejected`、`agent tunnel response`、`agent tunnel stream opened`、
  `agent tunnel required but not live`、`agent mtls request/response/stream`、
  `relay-panel: upstream failed`、`writer lease ...`。
- 审计事件：`node.entry_mode`、`node.control_anchor`、`node.api_transport`、
  `node.writer_lease_force`、`node.enrollment.created`、`node.credential.rotated`、
  `node.revoked`。approval 只记 `approval_id`/`jti`，不记 token。
- 没有 Prometheus 端点；告警从上述日志和 `GET /api/nodes` 构造。

## 8. 证据索引

| 主题 | 证据 |
|---|---|
| tunnel 主路径（50 PASS） | `docs/evidence/P8-6-tunnel-e2e.md`；`scripts/accept-p8-tunnel.sh` |
| WSS/TLS 入口（35 PASS） | `docs/evidence/P8-6-wss-e2e.md`；`scripts/accept-p8-wss.sh` |
| mTLS 数据面（33 PASS） | `docs/evidence/P8-5-mtls.md`；`docs/evidence/P8-6-mtls-e2e.md` |
| mTLS 热轮换（44 PASS，`cert-reload-e2e` 矩阵步骤） | `docs/evidence/P8-6-cert-reload-e2e.md`；`scripts/accept-p8-cert-reload.sh` |
| Relay-Panel / anchor | `docs/evidence/P8-4b2b-relay-panel.md`；`docs/evidence/P8-6-two-panel-e2e.md`（34 PASS + 1 SKIP） |
| 共享 DB lease（31 + 5 = 36 PASS） | `docs/evidence/P8-6-shared-db-lease.md`；`P8-acceptance.md` §4.10 |
| Direct overview（26 PASS） | `docs/evidence/P8-6-direct-overview-e2e.md`；`P8-acceptance.md` §4.11 |
| 运行手册与静态门禁 | `docs/ops/P8-rollout.md`；`scripts/accept-p8-rollout.sh`（172 checks） |
| 计划与冻结默认 | `docs/plan/20-P8-跨主机多节点.md` §3、§9、§10 |

## 9. 非目标与未覆盖

- 不做 panel HA/数据库主从、跨主机共享文件系统，也不在代码里集成
  WireGuard/Tailscale overlay（可作为部署选项）。
- 不提供 DNS、ACME、证书签发/CRL/OCSP；这些是部署输入。
- 证据没有真实 WAN/NAT、公网 CA、浏览器 E2E；"两主机"是同一 Docker daemon 上的
  两个容器/命名空间。
- 共享 panel DB 只支持单主机本地块存储（SQLite WAL 限制）；跨主机多 panel 写需要
  外部 DB 和真正的 lease 表，本实现没有。
- 一个 panel 客户端证书被所有 mTLS 节点共享；没有 per-node 客户端证书。
- tunnel 帧协议没有 WebSocket 升级；终端连接按节点地址直拨（loopback/mTLS），
  不在本协议内。
- `panel_tls` 证书替换仍需重启；mTLS 数据面文件可热加载。

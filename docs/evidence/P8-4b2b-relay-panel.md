# P8-4b2b Relay-Panel（Host/子域反代）与 operational control anchor

> 2026-12-07，用户决策修订。原切片把次 panel 代理在 `/relay/{nodeID}/` 路径下；
> 用户明确改为**独立 Host/子域反代**，避免次 panel SPA base path 与 CSRF cookie 重写。
> control-anchor 切换明确为**运维重启**：只落库期望 panel、释放本面板写租约并返回
> `restart_required`，不做在线多链路。
>
> 不包含：DNS/证书自动签发、跨 panel force 操作流、真实两 panel / 两主机 E2E（P8-6）。

## 1. 结果

| 项 | 状态 | 落点 |
|---|---|---|
| `nodes.relay_host`（0045，可空、无回填） | 完成 | `migrations/0045_node_relay_host.sql` |
| `relay_host` 部分唯一索引（NULL/'' 不冲突） | 完成 | 同上，`nodes_relay_host` |
| `NodeRecord`/`NodeView` 暴露 `relay_host` | 完成 | `internal/core/nodehub/{registry.go,registry_load.go,roster.go}` |
| `PUT /entry-mode` 接受 `relay_host` | 完成 | `internal/api/nodes_entry_mode.go` |
| relay + Host = Relay-Panel；relay 无 Host = Relay-Agent，清 URL | 完成 | 同上 |
| direct：URL 必填，`relay_host` 清空/忽略 | 完成 | 同上 |
| `relay_host` 校验：纯 DNS/ host:port、小写、无 scheme/path/userinfo/query | 完成 | `validateOptionalRelayHost` |
| `relay_host` 跨节点唯一（按去端口 key） | 完成 | 仓库事务 + 409 `relay_host_conflict` |
| Host 命中 → 整条路径原样反代到 `public_url` | 完成 | `internal/api/relay_host.go` |
| 保留 Host、Location、cookie/CSRF、SPA 根路径、SSE/WebSocket | 完成 | 同上（不重写响应） |
| 无 `/relay/{id}` 前缀、无 master admin 门禁、只代理已配置 Host | 完成 | `relayHostMiddleware`、`mountRelayPathRetired` |
| 旧 `/relay/{id}/` 路由只返回 404，不再代理 | 完成 | `relay_path_proxy_removed` |
| 节点卡片 relay_host 输入 + `https://<relay_host>/` + DNS/证书提示 | 完成 | `NodeEntryModeCard.vue`、`DashboardNodes.vue` |
| `PUT /api/nodes/{id}/control-anchor` | 完成 | `internal/api/nodes_control_anchor.go` |
| confirm = node id；panel_id 必填；404/422/423 typed | 完成 | 同上 |
| 释放本面板租约；他 panel 持有 → 423 | 完成 | `nodehub.Hub.SetControlAnchor` |
| 持久化 `control_panel_id`，响应 `restart_required:true`，审计 `node.control_anchor` | 完成 | 同上 |
| UI 显示期望 panel + “重启 agent 后生效” | 完成 | `NodeControlAnchorCard.vue` |

## 2. 入口语义

- `entry_mode=relay` + `relay_host` + `public_url`：Relay-Panel。master 在该 Host 上
  反代到 `public_url`；该 Host 的 DNS 与 TLS 证书是部署输入。
- `entry_mode=relay` + 空 `relay_host`：Relay-Agent。保存会清空 `public_url`：
  路径前缀退役后，URL 本身不再构成入口。
- `entry_mode=direct` + `public_url`：用户浏览器直接打开 B；`relay_host` 被清空，
  master 不会为同一节点保留第二条入口。
- `public_url` 仍是绝对 http(s)、有 host、无凭据/query/fragment；relay 目标可以是
  内网地址（如 `http://10.0.0.2:8080`），它不要求与 relay Host 相同。
- 保存 relay 时 `control_panel_id`、`api_transport`、writer lease 均不变；控制锚点只由
  单独的管理端点修改。

## 3. Host 反代行为

- 匹配：`Host` 去端口、小写（`nodehub.RelayHostMatchKey`）；`relay_host` 可带端口但
  端口不参与匹配，因此两个只差端口的 Host 在保存时就是冲突。
- 分派位置：`api.New` 在 `RequestID`/`Recoverer` 之后、master 其它中间件之前安装
  `relayHostMiddleware`。命中 relay Host 的请求不会经过 master 的 IP/entrance/CSRF/
  security-header/admin 会话门禁；次 panel 自己做登录、2FA、RBAC。
- 未知 Host：完全走 master 原路由，不代理。目标只来自节点行，请求头不能改变上游地址。
- 上游 URL：`public_url` 的 scheme/host/path 前缀 + 原路径（`path.Clean` 防 `..`
  逃出前缀），query 原样；不添加/删除 `/relay` 前缀。
- 上游 `Host`：保留浏览器请求的 relay Host（含端口）；`X-Forwarded-Host`、`X-Forwarded-
  Proto` 由 master 重算，客户端伪造的 `X-Forwarded-For/Host` 被丢弃；`X-Forwarded-Prefix`
  不设置。`Authorization` 与 cookie 原样转发，因为它们是次 panel 自己 origin 的凭据。
- 响应：Location、Set-Cookie、CSP 等全部由次 panel 决定，master 不改写、不叠加自己的
  CSP/X-Frame-Options。次 panel 应以 relay Host 为 canonical public origin，否则它生成
  的绝对链接会指向内网 target。
- SSE `FlushInterval=-1`；WebSocket 由 `httputil.ReverseProxy` hijack 透传。
- 旧路径：`/relay`、`/relay/*` 返回 404 `relay_path_proxy_removed`，不访问上游，也不
  回落到 SPA。

## 4. Control anchor（运维重启）

- `PUT /api/nodes/{id}/control-anchor`，body `{"panel_id":"panel-b","confirm":"<node id>"}`。
- admin 会话门禁；`panel_id` 非空；`confirm` 必须等于 URL 中的 node id。
- 先读 `node_writer_leases`：
  - 无租约：直接落库。
  - 本面板（`api.Options.PanelID`）持有：`ReleaseWriterLease` 后落库。
  - 其他面板持有：423 `node_write_lease_conflict`，body 带 holder/epoch/expires，
    `control_panel_id` 不变。
  - 本面板持有但已过期：没有活跃写者，允许继续（不返回冲突）。
- 落库 `nodes.control_panel_id`（期望值），`entry_mode`/`public_url`/`relay_host` 不变。
- 响应 `{node, restart_required:true}`；审计 `node.control_anchor`（node_id、panel_id、
  旧值、lease_released、restart_required）。
- **不重启、不重绑 agent**：一个 agent 只有一条 control link；UI 明确“重启 agent 后
  生效”，不提供“已切换”的假成功。

## 5. 测试与验证

新增/更新：

- `internal/core/nodehub/p8b2b_relay_control_test.go`：relay_host 规范化/持久化/重启、
  去端口唯一、direct/Relay-Agent 清字段；Host 查询；control anchor 释放本面板租约、
  他 panel 冲突、无租约落库、未知节点/空 panel。
- `internal/core/store/p8b2b_relay_host_schema_test.go`：0045 列/部分唯一索引、NULL 默认、
  两个未配置行可共存、重复 Host 被数据库拒绝。
- `internal/api/nodes_entry_mode_test.go`：relay+Host 保存、Relay-Agent 清 URL、direct
  忽略 Host、Host 格式/端口校验、409 冲突、403/404。
- `internal/api/relay_host_test.go`：Host 大小写/端口匹配、路径/query 原样、Host 保留、
  XFF/XFH/XFP、无 X-Forwarded-Prefix、Authorization/cookie 透传、响应 Location/cookie
  不改写、无 master 门禁、未知 Host 正常路由、只代理已配置 Host、旧 `/relay` 404、
  非法 target 422、direct 行/缺 target 404、`..` 不越出目标前缀。
- `internal/api/relay_host_stream_test.go`：SSE 逐帧、WebSocket 升级与回显、路径 `/ws`。
- `internal/api/nodes_control_anchor_test.go`：admin 门禁、confirm/panel_id 校验、
  404、423 持有者/epoch、`restart_required`、control_panel_id 持久化、本面板租约释放。
- `web/scripts/node-entry-mode.test.mjs`、`node-control-anchor.test.mjs`：Host 链接、
  relay_host 输入、DNS/证书提示、无路径前缀、控制锚点“重启后生效”。

验证命令与结果：

```text
umask 0022; go test ./internal/api ./internal/core/nodehub ./cmd/saopanel -count=1
go test ./... -count=1
go run ./internal/tools/lintarch
cd web && pnpm -s typecheck && pnpm -s lint && pnpm -s build \
  && node scripts/lint-web.mjs && node --test scripts/*.test.mjs
```

全部通过（Go 全量、lint-arch 0 violation、web typecheck/lint/build/lint-web 0 violation、
`node --test` 全绿）。

## 6. 限制与 P8-6 输入

- **DNS/证书**：每个 `relay_host` 必须由部署方解析到 master（或前置反代），并提供覆盖
  该 Host 的 TLS 证书。面板不签发 ACME 证书、不修改 DNS；`https://<relay_host>/` 在证书
  缺失时浏览器会直接拒绝。
- **次 panel canonical origin**：B 必须配置为以 relay Host 作为公开 origin（cookie
  domain、绝对链接、CSRF cookie 名都依赖它）。这不再是 master 的路径/cookie 重写问题，
  但仍是 B 的部署配置。master 与 B 必须保持 host-only cookie（不要设置
  `Domain=.example.com`），否则同一父域下的两个面板仍会共享/覆盖 cookie。
- **Host 头信任**：master 只按 `Host` 路由；前置反代必须原样转发 Host，不能改写成
  master 自己的地址，否则 relay 不会命中。
- **master 访问控制**：relay Host 是次 panel 的公开入口，分派发生在 master 的 IP
  allowlist、限速、entrance 与 CSRF 之前，因此这些 master 策略不作用于 B。B 必须用
  防火墙/前置反代/自身登录策略保护自己；master 只决定“哪些 Host 可被代理”。
- **mTLS / panel-to-panel 认证**：未实现；relay 是普通 HTTP(S) 反代，次 panel 用自己
  的登录体系。
- **跨 panel force 操作流**：需要真实两 panel 环境；本切片只覆盖同库的 lease 读写。
- **control anchor 生效**：必须重启 agent；未做自动重启、未做未完成任务 interrupted 标记、
  未做“重启后验证已连到目标 panel”。
- **旧路径书签**：`/relay/{id}/...` 只返回 404，不重定向（不知道旧 URL 对应的 relay Host
  时无法安全跳转）。
- **大文件**：Relay-Panel 只走小请求；大文件/备份仍应提供 direct 链接。
- **P8-6 E2E**：两 panel 实例、真实域名/证书、B 写/A 只读、relay 断开后 direct 回退、
  agent 重启后 control anchor 生效，均未在本切片联调。

# P5 身份/多客户端/收尾报告

> 2026-12-06。P5 基础/验收在本决策范围内完成；跨主机与自动触发列为后续。

## 1. 完成

### P5a 身份

- `enr_`/`nct_` 一次性 enrollment、SHA-256 存储、60s retiring。
- panel API enroll/rotate/revoke/retire；审计不含 secret。
- `/agent` global/nct/enr 三路；enrollment 发 Welcome nct；agent 原子写 token。
- E2E：enr -> nct -> 持久化 -> 重启重连；重放同 enr_ -> 4401。
- 结果：`P5 SECURITY PASS`（P5a）。

### P5b 多客户端只读

- `panel_client_keys` 仓储、`pkg/clientjwt`。
- agent `client_keys.json` + 只读 JWT；非 GET/HEAD 403。
- BFF `ProxyRequest.NodeID`、只读 client 写 403。
- E2E：
  - JWT GET capabilities 200
  - JWT POST redis 403 scope_denied
  - wrong aud/expired 401
  - static token 写路由 405（break-glass 仍在）
- 结果：`P5b client_keys.json + read-only JWT acceptance passed`。

### P5b 部署接口

- agent `GET/PUT /v1/client-keys`：static local-admin、原子写 0600、热加载。
- panel `GET/PUT /api/nodes/{id}/v1/client-keys`。
- panel `POST /api/nodes/{id}/client-keys/sync`：从 `panel_client_keys` 推送。
- `client_keys.json` 热加载（mtime/size）。

### P5d 证据

- OpenAPI：agent route manifest 生成，漂移测试。
- 双节点：同容器 2 agent，`PASS nodes=2`，两节点 inventory/processes 按 NodeID 路由。
- 多 panel：`P5b second-panel read-only JWT acceptance passed`。
- fixture reset：`saopanel fixture --reset --yes`（dev build）。
- 安全：`P5 SECURITY PASS`（P5a enrollment/reuse + P5b JWT + P5b second panel）。

## 2. 按用户决策保留

- legacy 模块/旧表不删除。
- docker build/load 保留 panel 上传暂存。
- 单机优先，跨主机 transport 延后。

## 3. 未完成

- `client_keys` 自动触发：sync 是显式接口，尚未在 key create/rotate/revoke 后自动调用（接口已就绪）。
- 跨主机 transport/TLS/隧道。
- 多 panel 同时写同一节点的租约/冲突策略。
- 主机级隔离双节点未验；当前是同容器/同内核。

## 4. 口径

P5a/P5b 完成；P5c 按用户决策部分收口；P5d 主要证据已跑（P5 SECURITY PASS）。
跨主机 transport、client_keys 自动触发列为后续。

# P6 多节点接口预留

> 2026-12-06。当前仍单机 loopback；本文件只记录已存在的多节点接口，不声称跨主机可用。

## 已有

- 每个 agent 有稳定 `node_id`；节点表持久化 `api_addr`（migration 0042）。
- BFF 读/写都按请求解析节点：`/api/nodes/{id}/v1/...` 与 home-node 的 `/api/v1/...` 两种形态。
- `bff.ProxyRequest` 携带 `NodeID`，审批 token 绑定节点。
- agent v1 路由清单/OpenAPI 与节点无关，跨主机可复用。
- client_keys 信任副本支持热加载，多 panel 切换不需要 agent 重启。
- 各域（file/database/cron/logs/backups/docker/system/site/appstore）的 v1 API 已按 node 作用域设计。

## 尚未实现

- 跨主机 transport：当前 agent API 只听 loopback；BFF 的 `addr` 来自本机节点地址。
- 远端 TLS/直连/隧道与证书轮换。
- 多 panel 同时写同一节点的冲突/租约策略。

## 结论

接口形状已预留；跨主机 transport 是独立 P6 工作，未完成。

# P5d 安全/回滚证据

> 2026-12-06。按用户决策保留 legacy；本文件只汇总 P5 身份/只读相关的安全与回滚演练，不包含删除恢复。

## 1. 安全控制与证据

| 控制 | 验证 | 证据 |
|---|---|---|
| enrollment 一次性 | 同一 `enr_` 第二个 agent -> 4401；`used_at` 已写 | `P5a-enroll.md` |
| nct 节点绑定 | 错 node_id -> 4401 | `P5a-nct.md` |
| revoke fail closed | 节点 offline/revoked；agent 收到 4401；无重连成功 | `P5a-nct.md` |
| 只读 JWT scope | write scope 在 `clientjwt.Verify` 拒绝；agent JWT POST 403 | `P5b-jwt.md` |
| 第二 panel 只读 | B inventory/apps 200、refresh 403；B 无 `/agent` 会话 | `P5b-second-panel.md` |
| secret 不落日志 | panel/agent 日志扫描无 token/JWT/私钥/DSN | `P5a-enroll.md`、`P5b-jwt.md`、`P5b-second-panel.md` |
| 静态 token 仍 break-glass | static GET 200，写路径可达 | `P5b-jwt.md` |
| capability 声明 | algorithms ed25519、write_clients=1 | `api_capabilities` 测试 |

## 2. 回滚边界

| 变更 | 回滚方式 | 证据 |
|---|---|---|
| `site.source` | 写回 `panel`，重启；旧 module 恢复、v1 503 | `P4e-rollback-perf.md` |
| `appstore.source` | panel/agent 往返 | `P5c-appstore.md` |
| `migrate.site/appstore/redis/system` | 删除键或改 panel；冲突 fail fast | `P5c-implementation.md` |
| BFF 只读 | 移除 `SAOPANEL_READ_ONLY`，恢复 static token | `P5b-second-panel.md` |
| enrollment/nct | 重新 enroll/rotate；旧 nct retiring 60s | `P5a-nct.md` |

## 3. 未演练

- 跨主机/非 loopback 的 MITM/TLS。
- nct 在线 rotate 帧/ack（未实现）。
- `client_keys.json` 热加载/自动下发。
- 旧模块删除恢复（按决策取消）。
- 真实 Redis/DB/nginx 的只读客户端贯通（agent 路径已单测/E2E，BFF 只覆盖通用读）。

## 4. 口径

P5 安全面按当前范围通过；不写“P5 完成”。

---

## 2026-12-06 自动化安全演练

`scripts/accept-p5-security.sh` 串联：

- `accept-p5a-enroll.sh`：enr 一次性/重放 4401、nct 持久化/重连
- `accept-p5b-jwt.sh`：client_keys/JWT、写 403、错误 aud/exp 401
- `accept-p5b-second-panel.sh`：第二 panel 只读、B 无 `/agent`、日志无 secret

运行：

```text
bash scripts/accept-p5-security.sh
P5 SECURITY PASS
exit=0
```

证据日志：`.tmp-p5-security.log`。

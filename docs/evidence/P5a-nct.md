# P5a 逐节点 `nct_` 凭据验收

日期：2026-12-05
镜像：`saopanel:p5a-nct`（`FROM saopanel:formal-latest`，替换为当前工作树编译的
`saopanel` / `saopanel-agent`）
基础镜像：`saopanel:formal-latest`，ID `sha256:1dbb243d579a83dd860bc2b96169cf352eccd012cc4f269a5eaad8c5723ffd59`，未改动
容器：`p5a-nct`，端口 `18098:8080`，volume `p5a-nct-root`
环境：`SAOPANEL_ENTRANCE=off`、`SAOPANEL_AGENT=off`、`SAOPANEL_LOG_LEVEL=debug`
范围：单容器、单节点、loopback；验证 rotate → 替换 token 文件 → 重启 agent → revoke。
脚本：`scripts/accept-p5a-nct.sh`，可重复执行；默认清理容器/volume/镜像，`KEEP=1` 保留。

## 结论

全部通过。`POST /api/nodes/{id}/rotate` 返回 `nct_` + 43 字符的 token、`prefix` 和
`epoch`；数据库投影 `nodes.credential_prefix` / `credential_epoch` 同步更新；把该
token 写入 `state/node.token` 并重启 agent 后，面板日志出现
`agent credential verified ... epoch=1 status=current`，证明走的是逐节点凭据路径，
而不是 agent 启动时留在面板内存里的旧全局 token。`POST /api/nodes/{id}/revoke`
返回 204，节点转为 offline/revoked，agent 后续重连被 `4401 invalid node credential`
拒绝，没有再出现 `link up`。

## 运行时形状（重要）

生产 entrypoint 只启动一个 agent，并在 agent 退出时把 panel 一起关掉（容器退出），
因此不能在不重启面板的情况下“只重启 agent”。本次验收按以下方式保留面板进程：

- entrypoint 以 `SAOPANEL_AGENT=off` 只启动 panel；
- agent 由脚本用镜像内同一条命令手动启动/重启：
  `/usr/local/bin/saopanel-agent -config /opt/saopanel/etc/agent/agent.yaml -token-file /opt/saopanel/state/node.token`
- 因此 rotate/替换 token 后，面板仍持有启动时读入的旧全局 token；agent 使用新
  `nct_` 连接，面板日志的 `agent credential verified` 是逐节点凭据被接受的直接证据。

没有修改 entrypoint、Dockerfile 或其他产品代码。

## 结果

| 检查 | 结果 |
| --- | --- |
| 当前树编译 panel + agent，构建临时镜像 | PASS |
| `/healthz`、`/api/auth/setup`、`/api/auth/login` | PASS |
| `GET /api/nodes` 单节点 online、home=true、lifecycle=active | PASS |
| rotate 200；`nct_` 长度 47；prefix/epoch 正确 | PASS |
| `GET /api/nodes` 投影 `credential_prefix`/`credential_epoch` 与 rotate 一致 | PASS |
| `state/node.token` 替换为 rotate token；0600；哈希与 rotate 响应一致 | PASS |
| 重启 agent；节点重新 online；日志出现 `agent credential verified` | PASS |
| revoke 204；节点 offline/revoked；agent 重连被 4401 拒绝且无成功 `link up` | PASS |

默认清理那次运行的完整输出（token 明文已从所有输出中排除）：

```text
== 1. build the current tree and the temporary image ==
PASS built saopanel and saopanel-agent from the current checkout
PASS built saopanel:p5a-nct from saopanel:formal-latest (base image unchanged)
PASS prepared p5a-nct-root for the panel-only entrypoint

== 2. start the panel and wait for health/setup/login ==
PASS panel healthy at http://127.0.0.1:18098/healthz (container p5a-nct)
PASS administrator created via /api/auth/setup
PASS login as admin succeeded

== 3. register the home node ==
PASS GET /api/nodes: id=a26e1aa0158a35aa status=online lifecycle=active home=true
PASS before rotate: credential_prefix=<empty> credential_epoch=0
PASS old token file: sha256=21d2929b196ce1bf5ae3f427ad5fa9224f3623ee942b702da50681555cba3311 prefix=2978160d93d7 mode=-rw------- saopanel:saopanel

== 4. rotate to a per-node nct_ credential ==
PASS POST /api/nodes/a26e1aa0158a35aa/rotate -> 200 node=a26e1aa0158a35aa prefix=nct_malevzt6 epoch=1 len=47
PASS rotate token sha256=6ca6196c9fa8316652d9268d6a41153e523866f0c055623241a97266df49913d (plaintext withheld)
PASS GET /api/nodes after rotate: credential_prefix=nct_malevzt6 credential_epoch=1
INFO node_credentials history has no readable API/sqlite in the image; only the current projection above is recorded

== 5. replace the agent token file ==
PASS state/node.token replaced: sha256=6ca6196c9fa8316652d9268d6a41153e523866f0c055623241a97266df49913d mode=-rw------- saopanel:saopanel (matches rotate response)

== 6. restart the agent and require the nct_ path ==
PASS killed old agent pid=34 (entrypoint does not respawn it; agent is supervised here)
PASS agent restarted pid=34 -> 119; node a26e1aa0158a35aa online
PASS panel log: time=2026-12-05T19:41:32.174Z level=DEBUG msg="agent credential verified" node=a26e1aa0158a35aa epoch=1 status=current
PASS agent log: time=2026-12-05T19:41:32.177Z level=INFO msg="link up" node_id=a26e1aa0158a35aa heartbeat=10s sample_every=10s server=ws://127.0.0.1:8080/agent

== 7. revoke and require the node to stay offline ==
PASS POST /api/nodes/a26e1aa0158a35aa/revoke -> 204
PASS GET /api/nodes after revoke: status=offline lifecycle=revoked revoked_at=2026-12-05T19:41:33Z
PASS panel log: time=2026-12-05T19:41:33.687Z level=WARN msg="agent credential rejected" node=a26e1aa0158a35aa remote=127.0.0.1:39388 err="node identity: credential revoked"
INFO agent retry after revoke: time=2026-12-05T19:41:34.696Z level=WARN msg="link down" err="welcome: websocket: close 4401: invalid node credential" retry_in=3.724s server=ws://127.0.0.1:8080/agent
PASS no successful reconnect: agent link_up count 1 -> 1; panel agent_connected count 2 -> 2

== result ==
PASS P5a nct_ rotate/restart/revoke acceptance passed
```

同脚本在 `KEEP=1` 下也完整通过了一次（node `81c64c2233ede8e8`，rotate
`prefix=nct_Y_o8Du4W epoch=1`，重启后同样出现 `agent credential verified`，revoke
后 `link_up` 1 -> 1）；说明脚本可重跑，默认清理那次是干净起点。

## 凭据记录（无明文）

| 项 | 值 |
| --- | --- |
| rotate 前 token（旧 panel-wide token）SHA-256 | `21d2929b196ce1bf5ae3f427ad5fa9224f3623ee942b702da50681555cba3311` |
| rotate 前 token 前缀（前 12 字符） | `2978160d93d7` |
| rotate 前文件模式/属主 | `-rw------- saopanel:saopanel` |
| rotate 后 token SHA-256 | `6ca6196c9fa8316652d9268d6a41153e523866f0c055623241a97266df49913d` |
| rotate 后 prefix / epoch / 长度 | `nct_malevzt6` / `1` / `47` |
| rotate 后文件模式/属主 | `-rw------- saopanel:saopanel` |
| 写入后文件哈希 | 与 rotate 响应 SHA-256 一致 |
| `nodes.credential_prefix` / `credential_epoch`（rotate 前） | 空 / `0` |
| `nodes.credential_prefix` / `credential_epoch`（rotate 后） | `nct_malevzt6` / `1` |

token 明文没有出现在脚本输出、panel 日志、agent 日志或本文档中；面板只记录
`prefix`、`epoch`、`status`。

## 未验证 / 限制

1. 镜像内没有 `sqlite3`，`node_credentials` 历史表没有被直接读取；证据只包含
   `GET /api/nodes` 暴露的当前投影 `credential_prefix` / `credential_epoch`，以及
   rotate 响应。哈希列和表内 `retiring` 行未在本验收中核对。
2. 生产 entrypoint 不会在 agent 退出后单独重启 agent（它会让 panel 一起退出），
   所以本次用 `SAOPANEL_AGENT=off` + 手动监管 agent 的方式验证“只重启 agent”。
   这是运行时编排差异，不是产品代码路径差异；entrypoint/Dockerfile 未修改。
3. 面板进程没有重启，内存里仍保留 rotate 前的 panel-wide token。本次没有验证该
   旧全局 token 在 rotate 后是否仍可用于 `/agent`，也没有验证最终移除全局 token
   的迁移策略；逐节点路径由 `agent credential verified` 日志单独证明。
4. 仅单节点、同容器 loopback、`ENTRANCE=off`；未验证远程节点、TLS/WSS、多节点、
   2FA、以及 revoke 后旧全局 token 的行为。
5. revoke 后 agent 仍在按退避重试（最后一行为 4401，`retry_in=3.724s`）；验收只
   证明它没有再次成功 `link up`，没有要求进程退出。

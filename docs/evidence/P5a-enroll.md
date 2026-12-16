# P5a Enrollment 验收：`enr_` → Welcome `nct_` → 持久化 → 重连

日期：2026-12-05
镜像：`saopanel:p5a-enroll`（`FROM saopanel:formal-latest`，替换为当前工作树编译的
`saopanel` / `saopanel-agent`）
基础镜像：`saopanel:formal-latest`，ID `sha256:1dbb243d579a83dd860bc2b96169cf352eccd012cc4f269a5eaad8c5723ffd59`，验收前后 ID 一致，未改动
容器：`p5a-enroll`，端口 `18099:8080`，volume `p5a-enroll-root`
环境：`SAOPANEL_ENTRANCE=off`、`SAOPANEL_AGENT=off`、`SAOPANEL_LOG_LEVEL=debug`
范围：单容器、单 panel、单节点、loopback；节点 id 固定为 `agent-enroll-1`
脚本：`scripts/accept-p5a-enroll.sh`，可重复执行；默认清理容器/volume/派生镜像，
`KEEP=1` 保留现场。未修改产品代码、Dockerfile、迁移或 entrypoint，未执行 `git add/commit`。

## 结论

全部通过。`POST /api/nodes/enroll` 返回一次性 `enr_` token（47 字符），且此时
`GET /api/nodes` 的 `count=0`，说明 enrollment 本身不写 `nodes` 行。第一个 agent 用
`enr_` 连接后，节点变为 `online` / `active`，面板在 `Welcome` 中签发 `nct_` 凭据
（`credential_prefix=nct_LbARAdP4`、`credential_epoch=1`）；agent 把 token 文件原子替换为
该 `nct_`（长度 47、模式 0600、父目录 0700），并记录 `persisted node credential`。

第二个 agent 使用不同的 `data_dir` 和 API 端口 `7445`，持同一个 `enr_` 连接：面板返回
`enrollment already used` 并以 close code `4401` 拒绝；第二个 agent 的 token 文件仍是
`enr_`，节点当前凭据未被改写，面板也没有新增 `agent connected` 会话。

杀掉第一个 agent 后节点转为 offline；用持久化的 `nct_` 重启，节点恢复
`online/active`，token 文件哈希保持不变（没有重新签发凭据），面板日志出现
`agent credential verified node=agent-enroll-1 epoch=1 status=current`，agent 日志出现
`link up`。这就是“持久化凭据重连”的直接证据，而不是首次 `enr_` 会话的延续。

## 运行时形状（重要）

生产 entrypoint 在 agent 退出时会连同 panel 一起退出容器，无法在 panel 不重启的前提下
单独重启 agent。本次按以下形状验证：

- entrypoint 以 `SAOPANEL_AGENT=off` 只启动 panel（panel 以 `saopanel` 用户运行）；
- agent 由脚本用镜像内同一条命令手动启动：
  `env -u SAOPANEL_ROOT /usr/local/bin/saopanel-agent -config <dir>/etc/agent/agent.yaml -token-file <dir>/token`
- agent 使用独立数据目录 `/opt/agent-enroll`，不共享 panel 的 `/opt/saopanel`；
- 因为 enrollment token 在签发时必须绑定 `node_id`，脚本在启动 agent 前把
  `agent-enroll-1` 写入 agent 自己的身份文件
  `/opt/agent-enroll/etc/agent/agent.id`（0600）。这正是 agent 的持久化身份来源
  （`internal/agentcore/identity.go` 启动时读取该文件），不是面板分配 id。

没有修改 entrypoint、Dockerfile 或其他产品代码。

## 结果

| 检查 | 结果 |
| --- | --- |
| 当前树编译 panel + agent；构建 `saopanel:p5a-enroll`；基础镜像 ID 不变 | PASS |
| `/healthz`、`/api/auth/setup`、`/api/auth/login` | PASS |
| `POST /api/nodes/enroll` → 201，`enr_` 47 字符，绑定 `agent-enroll-1`，TTL 600s | PASS |
| enroll 后 `GET /api/nodes` `count=0`（尚未写 nodes 行） | PASS |
| agent 树创建；`token` 写入 `enr_`，0600；`/opt/agent-enroll` 0700 | PASS |
| agent #1 用 `enr_` 连接；节点 `online` / `lifecycle=active` | PASS |
| 面板签发 `nct_`：`credential_prefix=nct_LbARAdP4`、`credential_epoch=1` | PASS |
| token 文件替换为 `nct_`：长度 47、0600、父目录 0700、前缀与 API 投影一致 | PASS |
| agent 日志 `persisted node credential` | PASS |
| 第二个 agent（不同 data_dir / API 7445）重放同一 `enr_`：4401 拒绝 | PASS |
| 重放后第二个 token 文件仍为 `enr_`；节点凭据 prefix/epoch 未变；无新会话 | PASS |
| 杀掉 agent #1：节点 offline；用持久化 `nct_` 重启：节点 online/active | PASS |
| 重启后 token 文件哈希不变（未重新签发）；面板日志 `agent credential verified epoch=1 status=current` | PASS |
| 重启后 agent 日志 `link up` | PASS |

## 默认清理那次运行的完整输出

token 明文已从所有输出中排除；这里只出现 `enr_`/`nct_` 前缀和 SHA-256。

```text
== 1. build the current tree and the temporary image ==
PASS built saopanel and saopanel-agent from the current checkout
PASS built saopanel:p5a-enroll from saopanel:formal-latest (base image unchanged, ID 1dbb243d579a83dd860bc2b96169cf352eccd012cc4f269a5eaad8c5723ffd59)
PASS prepared p5a-enroll-root for the panel-only entrypoint

== 2. start the panel and wait for health/setup/login ==
PASS panel healthy at http://127.0.0.1:18099/healthz (container p5a-enroll)
PASS administrator created via /api/auth/setup
PASS login as admin succeeded

== 3. mint a one-shot enrollment token bound to agent-enroll-1 ==
PASS POST /api/nodes/enroll -> 201 enrollment_id=ne_6f3068cb166ebe21a469af82c0d93bf0 node=agent-enroll-1 expires_at=2026-12-05T20:05:28Z
PASS enrollment token prefix=enr_qgKYUw7U length=47 sha256=42640cc4f51938a3a244ce0722d0806dc9d9cb1dc4cc0dd09267c8a53a1aa37f (plaintext withheld)
PASS GET /api/nodes after enroll: count=0 (the row is written only by the Hello)

== 4. create the agent tree and write the enr_ token file ==
PASS wrote /opt/agent-enroll/token: prefix=enr_qgKYUw7U sha256=42640cc4f51938a3a244ce0722d0806dc9d9cb1dc4cc0dd09267c8a53a1aa37f mode=600 root:root dir=700 root:root

== 5. start agent #1 with enr_ and wait for online/active ==
PASS GET /api/nodes: id=agent-enroll-1 status=online lifecycle=active mode=legacy_dual_source home=true
PASS panel issued credential_prefix=nct_LbARAdP4 epoch=1
PASS token file replaced: prefix=nct_LbARAdP4 length=47 sha256=c1f809caa753081fe847397fa4ff9d5f7c6b45fe1c83337740b1db1ab5877428 mode=600 root:root dir=700 root:root
PASS agent log: time=2026-12-05T19:55:29.171Z level=INFO msg="persisted node credential" path=/opt/agent-enroll/token

== 6. replay the same enr_ from a second agent ==
PASS agent #2 log: time=2026-12-05T19:55:30.888Z level=WARN msg="link down" err="welcome: websocket: close 4401: invalid node credential" retry_in=926ms server=ws://127.0.0.1:8080/agent
PASS second token file unchanged: prefix=enr_qgKYUw7U (still enr_)
PASS panel log: time=2026-12-05T19:55:30.887Z level=WARN msg="agent enrollment rejected" node=agent-enroll-1 remote=127.0.0.1:52122 err="node identity: enrollment already used"
PASS node credential unchanged after replay: credential_prefix=nct_LbARAdP4 epoch=1
PASS no new agent session: panel agent_connected count 1 -> 1
PASS stopped agent #2 pid=153 (it keeps retrying by design; the acceptance only requires the rejection)

== 7. kill agent #1 and restart it on the persisted nct_ ==
PASS agent #1 stopped pid=63; node presence is offline
PASS agent #1 restarted pid=63 -> 222; node agent-enroll-1 online/active
PASS persisted token unchanged: prefix=nct_LbARAdP4 sha256=c1f809caa753081fe847397fa4ff9d5f7c6b45fe1c83337740b1db1ab5877428 mode=600 root:root
PASS panel log: time=2026-12-05T19:55:31.828Z level=DEBUG msg="agent credential verified" node=agent-enroll-1 epoch=1 status=current
PASS agent log: time=2026-12-05T19:55:31.830Z level=INFO msg="link up" node_id=agent-enroll-1 heartbeat=10s sample_every=10s server=ws://127.0.0.1:8080/agent

== result ==
PASS P5a enrollment -> Welcome nct_ -> persisted token -> reconnect acceptance passed
```

## 凭据记录（无明文）

| 项 | 值 |
| --- | --- |
| enrollment id | `ne_6f3068cb166ebe21a469af82c0d93bf0` |
| enrollment 绑定 node_id | `agent-enroll-1` |
| enrollment 过期时间 | `2026-12-05T20:05:28Z` |
| `enr_` 前缀（前 12 字符） | `enr_qgKYUw7U` |
| `enr_` 长度 | `47`（`enr_` + 43） |
| `enr_` SHA-256 | `42640cc4f51938a3a244ce0722d0806dc9d9cb1dc4cc0dd09267c8a53a1aa37f` |
| 写入后 token 文件模式 / 父目录模式 | `0600 root:root` / `0700 root:root` |
| `nodes.credential_prefix` / `credential_epoch` | `nct_LbARAdP4` / `1` |
| 持久化 `nct_` 前缀 / 长度 | `nct_LbARAdP4` / `47` |
| 持久化 `nct_` SHA-256 | `c1f809caa753081fe847397fa4ff9d5f7c6b45fe1c83337740b1db1ab5877428` |
| 持久化 token 文件模式 / 属主 | `0600 root:root` |
| 重启后 token 文件哈希 | 与持久化值一致（未重新签发） |

token 明文没有出现在脚本输出、panel 日志、agent 日志或本文档中；面板只记录
`prefix`、`epoch`、`status`。agent 的 `-token-file` 是路径，`enr_`/`nct_` 都不进 argv。

## 可重跑性

脚本连续执行了两次（均为默认清理，`EXIT=0`）：

- 第一次：`enr_qgKYUw7U` → `nct_LbARAdP4`，agent pid `63` → `222`；
- 第二次：`enr_R6rQ_n_U` → `nct_5aaz7LxO`，agent pid `66` → `227`，同样出现
  `close 4401` / `enrollment already used`、`agent credential verified epoch=1 status=current`
  和重启后的 `link up`。

第二次运行开始前和结束后，`docker ps -a --filter name=p5a-enroll`、volume
`p5a-enroll-root`、镜像 `saopanel:p5a-enroll` 均为空；说明默认清理生效，脚本可以从干净
起点重跑。

## 失败处理

脚本在非零退出时会把 panel 最后 60 行日志、agent #1/#2 的最后日志打印到 stderr，再执行
清理；本次两次运行均未触发。失败时仍遵守“不打印 token 明文”，日志里只有前缀/哈希。

## 未验证 / 限制

1. 生产 entrypoint 的“自动 local enrollment”路径（`saopanel node enroll-local` /
   install.sh / 容器自动上线）未覆盖；本次直接调用 `POST /api/nodes/enroll`，并手动启动
   agent。验证的是 panel 的 enrollment 消费、Welcome 签发和 agent 的持久化/重连代码路径。
2. `node_id` 由脚本预先写入 `agent.id`。这是 agent 持久化身份的正常读取路径，但真实安装
   时该文件通常由安装器/首次启动生成；本验收为了让 enrollment 绑定 `agent-enroll-1`
   而固定了它。
3. 仅 loopback `ws://`，没有 TLS/WSS、MITM、pin、mTLS；也没有验证远程节点。
4. 仅单 panel、单节点；没有验证多 panel 下 `(node_id, panel_id)` 隔离（P6）。
5. 镜像内没有 `sqlite3`，未直接读取 `node_enrollments.used_at/token_hash` 或
   `node_credentials` 历史表；“一次性”由第二次连接被 `enrollment already used` 拒绝来
   证明，“凭据 epoch”由 `GET /api/nodes` 投影和 `agent credential verified` 日志证明。
6. 第二个 agent 使用与第一个相同的 `node_id`，用于确认重放本身被拒绝；没有单独验证
   “token 绑定 A、Hello 报 B”的 `node_id_conflict` 分支。
7. 观察到 enrollment 后 `GET /api/nodes` 的 `mode` 仍是 `legacy_dual_source`（节点行由
   Hello 插入时固定为该值）。本次验收只要求 `online`/`active` 和 `nct_` 凭据路径，未把
   `mode` 语义纳入断言；如果 P5 要求 enrollment 节点标为 `native`，这是一个待确认的
   产品行为差异。
8. 没有测试 enrollment 过期（A3）、错误 `node_id`（A4）、轮换/吊销（见
   `docs/evidence/P5a-nct.md`）、agent 重装/新身份（A7）、审计表内容。
9. 第二个 agent 被拒绝后仍在按退避重试，脚本在拿到第一条 `4401` 后主动停掉它；验收只要
   求“连接失败”，不要求进程自行退出。

---

## 2026-12-05 enrollment 节点 mode 修复

验收发现 enrollment 新节点 `mode` 仍为 `legacy_dual_source`。已修：
enrollment 签发首枚 `nct_` 后调用 `SetNodeMode(..., "native")`；`AttachHello` 的
legacy 默认不再污染新注册节点。测试 `TestAgentEnrollmentIssuesCredential` 断言
`rec.Mode == "native"`。

---

## 2026-12-05 发布镜像复跑

`saopanel:formal-latest` 重建为 `9d0a66352b45`（22:17Z，含 P5a/P5b/P5c 代码）。

- `accept-p4.sh`：24/24 PASS
- `accept-p5a-enroll.sh`（基于该镜像）：enr -> nct -> 持久化 -> 重连 PASS

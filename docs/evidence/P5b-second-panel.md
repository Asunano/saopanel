# P5b 验收证据：第二 panel 只读 JWT

日期：2026-12-05（UTC）
基线：`9d4a759` + P5 未提交工作区（`git status` dirty）
命令：`bash scripts/accept-p5b-second-panel.sh`
环境：x86_64、Docker 29.10.1、`.toolchain/go` 1.23.12
结果：**未通过（阻塞）**。未修改流程下 panel B 的 inventory、apps、refresh
全部返回 `503 agent_api_unavailable`，根因是 panel 数据库没有
`node_api_addrs` 表。只读 JWT 路径本身在脚本的 `DIAGNOSTIC` 分支中通过：
补上该行后 B 的 inventory/apps 为 200、refresh 为 403，且 B 在静态 token
不可读时仍能读，证明它用的是 client JWT。

> 本轮只新增 `scripts/accept-p5b-second-panel.sh` 与本文；未修改代码、Docker
> 源或迁移，未 `git add`、未 `commit`。`saopanel:formal-latest` 的 ID 在
> 构建前后均为 `1dbb243d…ffd59`，未被修改。

## 1. 验收目标

按 P5b 的“多读 + 单写”形状验证第二个 panel：

1. panel A 用静态 `local-admin` token 读节点 inventory；
2. panel B 与 A 共享同一 volume（同一 SQLite、同一 panel Ed25519 key、同一
   `state/node.token`），以 `SAOPANEL_READ_ONLY=1` +
   `SAOPANEL_READ_ONLY_CLIENT_ID=pc_second` 启动；
3. B 没有自己的 agent 连接，只能通过 A 在 Hello 中上报并持久化的
   `agent_api_addr` 找到 agent；
4. B 的读请求带 panel key 签发的短时 client JWT，agent 按
   `etc/agent/client_keys.json` 验证；写请求在 panel 侧被 `ErrReadOnly`
   拒绝（403 `scope_denied`）；
5. B 的日志不出现 JWT、私钥或 token。

## 2. 运行形状

- 起始镜像 `saopanel:formal-latest`，ID
  `1dbb243d579a83dd860bc2b96169cf352eccd012cc4f269a5eaad8c5723ffd59`；
  临时镜像 `saopanel:p5b-second` 由当前工作区编译的 `saopanel`、
  `saopanel-agent` 和两个临时 helper 叠加而成，最后一次运行 ID
  `ad7ee14a9e0308362acdec934c71d520744db488746ca0bf98e446950522a189`。
- 三个容器都用 `--network host`，共享宿主 loopback：
  - panel A：`127.0.0.1:18102`，`SAOPANEL_AGENT=off`；
  - agent：`127.0.0.1:17444`，`ws://127.0.0.1:18102/agent`；
  - panel B：`127.0.0.1:18103`，`SAOPANEL_AGENT=off`、
    `SAOPANEL_READ_ONLY=1`、`SAOPANEL_READ_ONLY_CLIENT_ID=pc_second`。
- 共享 volume `p5b-second-root` 挂到三个容器的 `/opt/saopanel`。agent 使用
  生产布局的同一 root，因此它的 loopback API token 正好落在 panel BFF
  读取的 `etc/agent/api.token`（0640 root:saopanel），信任副本落在
  `etc/agent/client_keys.json`。
- 脚本先启动 agent 拿到 node id，再停 agent、写信任副本、重启 agent，确保
  `client_keys.json` 在 agent 启动时被一次性加载。

最后一次运行的关键身份：

```text
node id             84d53aa6a1ceca00
panel node token    prefix=12e72497d784 sha256=21207821…788f6b mode=600 saopanel:saopanel
panel signing key   sha256=be7ce678…6492f mode=600 saopanel:saopanel (seed never printed)
agent api.token     mode=640 root:saopanel sha256=52933579…5b41b8 (plaintext withheld)
agent.id            mode=600 root:root，内容 = 84d53aa6a1ceca00
client_keys.json    kid=pk_307c1c1f38b1dbb7 client_id=pc_second
                    node_ids=["84d53aa6a1ceca00"] mode=600 root:root
                    sha256=75738ff84409833c212a87fcec0fe1f5f5c62c40aa54f151eed129d3508748a6
                    public_key=32-byte unpadded base64url
```

`kid` 由 `clientjwt` 的派生规则产生（`pk_` + 公钥 SHA-256 前 16 hex），与
helper 输出的 `public_key_sha256=307c1c1f38b1dbb7ac5eea571f023dfe66bdc5a57121d5841f0011ba6fdc64f0`
一致；公钥由 panel 私钥导出，并和 `etc/agent/panel_ed25519.pub` 逐字节比较
通过。helper 只打印 kid、公钥摘要、JWT prefix/SHA-256，私钥 seed 和 JWT
明文都没有进入 stdout。

## 3. 未修改流程的结果：FAIL

### 3.1 panel A 静态读通过

```text
PASS panel A GET /api/nodes/84d53aa6a1ceca00/inventory -> 200 (static agent token)
INFO panel A inventory body: {"ok":true,"request_id":"req_0c07a3d060f919db","node_id":"84d53aa6a1ceca00","host":"localhost","counts":{"sites":0,"apps":0,"databases":0,"cron_tasks":0,"services":0,"containers":0}}
```

### 3.2 panel B 三个断言全部失败

panel B 自己的 `/api/nodes` 视图符合“无 live agent 会话”的预期：

```text
PASS panel B GET /api/nodes: id=84d53aa6a1ceca00 presence=offline lifecycle=active home=true has_agent_api=false
PASS panel B log has no 'agent connected' line (no live agent session of its own)
```

因此 B 必须走持久化地址。实际结果：

```text
FAIL panel B inventory -> 503 (agent_api_unavailable: the node agent is not connected), want 200
INFO panel B inventory body: {"ok":false,"error":{"code":"agent_api_unavailable","message":"the node agent is not connected"}}
FAIL panel B GET /api/v1/apps -> 503 (agent_api_unavailable: the node agent is not connected), want 200
INFO panel B apps body: {"ok":false,"error":{"code":"agent_api_unavailable","message":"the node agent is not connected"}}
FAIL panel B POST /api/v1/apps/index/refresh -> 503 ({"ok":false,"error":{"code":"agent_api_unavailable","message":"the node agent is not connected"}}), want 403 scope_denied
INFO panel B refresh body: {"ok":false,"error":{"code":"agent_api_unavailable","message":"the node agent is not connected"}}
```

`refresh` 不是 403 而是 503：`handleAgentAppWrite` 先调用
`agentReadNode`/`homeAgentReadNode`，地址解析在 BFF 的只读门之前失败，所以
请求根本到不了 `bff.Client.checkReadOnly`。

### 3.3 路由名说明

任务文本写的是 `GET /api/v1/inventory`。当前树的 panel 路由表没有这个路径；
inventory 的实际读路由是 `GET /api/nodes/{id}/inventory`（agent 的
`/v1/inventory` 由它代理，前端也是这个路径：`web/src/api.ts:507`）。脚本
额外探测了一次字面路径，记录为 INFO，而不是把它伪装成 200：

```text
INFO route note: GET /api/v1/inventory -> 404 (not a panel route; inventory is /api/nodes/{id}/inventory)
```

### 3.4 根因：panel DB 没有 `node_api_addrs`

panel A 在 agent 第一次 Hello 时就记录了写持久化地址失败：

```text
WARN panel A durable address write failed: time=2026-12-05T22:01:48.279Z level=WARN msg="persist agent api address" node=84d53aa6a1ceca00 err="SQL logic error: no such table: node_api_addrs (1)"
```

脚本用与 panel 相同的纯 Go SQLite 驱动检查两个库：

```text
INFO panel database state/saopanel.db: table=missing
INFO agent database state/node.db: table=present rows=0
FAIL panel DB has no node_api_addrs table: migrations/node/0042_node_api_addrs.sql is applied to the agent DB (store.OpenNode) but not to the panel DB (store.Open embeds only migrations/*.sql); internal/core/nodehub/registry_apiaddr.go writes it in the panel DB
```

代码落点：

- `migrations/node/0042_node_api_addrs.sql:4` 创建 `node_api_addrs`；
- `migrations/migrations.go:13` 的 `//go:embed *.sql` 只嵌入根目录，
  `migrations.go:18-24` 的 `fs.ReadDir` 还显式跳过子目录；
- panel 的 `store.Open` 用 `migrations.List`（`internal/core/store/store.go:34`），
  agent 的 `store.OpenNode` 才用 `nodemigrations.List`
  （`internal/core/store/store.go:47`）；
- panel 侧的 `Registry.SetAgentAPIAddr` 把行写进 panel DB
  （`internal/core/nodehub/registry_apiaddr.go:22`、`:34`），读也在 panel DB
  （`:54`）；
- `Hub.AgentAPIAddr` 在没有 live session 时回退到 registry
  （`internal/core/nodehub/hub.go:206`），而 registry 的查询因表不存在失败，
  `inventoryTarget` 把它映射成 503
  （`internal/api/nodes_inventory.go:89-92`）。

结论：这是当前树的 P5b 实现缺陷，不是验收脚本或 Docker 形状的问题。只读
JWT、client_keys、BFF 只读门本身没有失败；失败发生在它们之前的地址解析。

本轮没有出现 `database is locked`：panel B 的启动迁移没有新的 schema 变更
（A 已建好），B 的 `/api/auth/session`、登录和审计写入都在共享库上成功。
失败不是两个 panel 同时写 SQLite 的锁问题，而是 panel 库缺表。

## 4. DIAGNOSTIC：只读 JWT 路径本身可用

脚本在记录 FAIL 之后，用临时 `p5b-second-db` helper 在 panel DB 里创建
`node_api_addrs` 并插入 B 需要的行。这一步是 **test-only**，只用于隔离
根因，不代表未修改流程通过；脚本仍以 1 退出。插入后：

```text
PASS DIAGNOSTIC panel B GET /api/nodes/84d53aa6a1ceca00/inventory -> 200 after the missing row is supplied
INFO DIAGNOSTIC panel B inventory body: {"ok":true,"request_id":"req_602a10043b2b0f13","node_id":"84d53aa6a1ceca00","error":null}
PASS DIAGNOSTIC panel B GET /api/v1/apps -> 200 after the missing row is supplied
INFO DIAGNOSTIC panel B apps body: {"ok":true,"request_id":"req_ca66604421ae2e02","items":0,"error":null}
PASS DIAGNOSTIC panel B POST /api/v1/apps/index/refresh -> 403 scope_denied (read-only panel client)
INFO DIAGNOSTIC panel B refresh body: {"ok":false,"error":{"code":"scope_denied","message":"read-only panel client"}}
```

B 的 debug 日志同时出现成功的 agent 调用，地址正是持久化的 loopback 地址：

```text
PASS DIAGNOSTIC panel B log: time=2026-12-05T22:01:53.861Z level=DEBUG msg="agent api response" addr=http://127.0.0.1:17444 request_id=localhost/GC54t8I4n6-000012 status=200
```

### 4.1 B 确实没有使用静态 token

把 `etc/agent/api.token` chmod 0000 后，panel A 的静态读立刻失败，panel B
仍然 200；随后恢复 0640 root:saopanel：

```text
PASS DIAGNOSTIC with etc/agent/api.token mode 0000: panel A inventory -> 503, panel B inventory -> 200 (B does not use the static token)
PASS DIAGNOSTIC static agent token restored (0640 root:saopanel)
```

这排除了“B 其实读到了 A 的静态 token”的解释。

### 4.2 agent 侧的只读方法门

panel 的 POST 在 BFF 内被拒绝，agent 不会收到。为了单独证明 agent 的
JWT 方法门，脚本用 helper 用同一 panel key 签了一个只读 JWT（只记录
prefix/SHA-256），直接调用 agent：

```text
PASS DIAGNOSTIC agent GET /v1/capabilities with the client JWT -> 200 (no static token sent)
PASS DIAGNOSTIC agent POST /v1/apps/index/refresh with the client JWT -> 403 scope_denied details.reason=read_only_client
INFO DIAGNOSTIC agent POST body: {"ok":false,"data":null,"error":{"code":"scope_denied","message":"read-only client","details":{"reason":"read_only_client"},"request_id":"req_149c18d3abe526ab"},"request_id":"req_149c18d3abe526ab"}
```

JWT 证据：

```text
PASS signed diagnostic client JWT: prefix=eyJhbGciOiJF length=476 sha256=a2967ada8a83fc25aef4af5e2abecfa9e877c33acb75164985ec2cb927c357f8 (plaintext withheld)
```

### 4.3 日志卫生

```text
PASS panel B log carries no JWT, private key, panel key path or seed marker
```

脚本对 B 的完整日志匹配 compact JWT、PEM 私钥、`panel_ed25519.key`、
`private_key`、`seed=`，均无命中。B 的日志只有请求行、只读模式行和
`agent api response` 的地址/状态。

## 5. 结论与后续

- **P5b 第二 panel 验收未通过**：未修改流程下 B 的 inventory/apps/refresh
  全部 503；A 的静态 inventory 200。
- **阻塞点**：panel DB 缺 `node_api_addrs`。迁移文件放在
  `migrations/node/`，只被 agent 的 `OpenNode` 应用；panel 的 `Open` 不会
  应用它，而 panel 的 `registry_apiaddr.go` 又在 panel DB 里读写该表。
- **只读 JWT 路径本身可用**：补上地址行后，B inventory/apps 200、refresh
  403，且 B 在静态 token 不可读时仍能读；agent 对 JWT 的 POST 返回
  `scope_denied`/`read_only_client`。
- **建议修复（本轮未做，超出“只新增脚本/证据”的范围）**：把
  `node_api_addrs` 的建表迁移放进 panel 的迁移集合（例如根目录
  `migrations/0042_node_api_addrs.sql`），或让 panel 的 `store.Open` 同时
  应用 node 迁移；并加一个覆盖“panel DB 持久化地址跨进程读取”的测试。
  当前 `registry_hub_test.go` 只验证了同一进程的 in-memory 地址，未覆盖
  持久化回退。
- 修复后重跑本脚本应走 PASS 路径；所有 primary 断言通过时脚本不会进入
  DIAGNOSTIC，直接以 0 退出。脚本的 PASS 路径已用一个临时副本自检过：
  在 panel A 启动前由同一临时 helper 预建 `node_api_addrs`，B 的
  inventory/apps 为 200、refresh 为 403，脚本退出 0；该临时副本未保留，
  不属于本仓库改动。
- 任务文本中的 `/api/v1/inventory` 在当前树是 404；实际路由是
  `/api/nodes/{id}/inventory`。本验收按实际路由执行，并把字面路径的 404
  记录在 §3.3。

## 6. 清理与可重跑

最后一次运行结束后脚本自行删除了 `p5b-second-a`、`p5b-second-b`、
`p5b-second-agent`、`p5b-second-root` 和 `saopanel:p5b-second`；
`saopanel:formal-latest` 保持原 ID。脚本每次重建 volume、panel key、node
token、agent id 和 client_keys，因此可重复运行。`KEEP=1` 保留现场，
`DIAGNOSTIC=0` 跳过诊断插入（primary 断言仍会全部记录）。

证据中只出现 token 的前缀/SHA-256、JWT 的前缀/SHA-256、公钥摘要和文件
mode；私钥 seed、完整 node token、完整 agent API token、完整 JWT 均未打印。

---

## 2026-12-05 修复后复跑（PASS）

根因：`node_api_addrs` 迁移只在 `migrations/node/`，panel 的 `store.Open` 只嵌入根
`migrations/`，所以 panel B 查不到地址。

修复：新增 panel 迁移 `migrations/0042_node_api_addrs.sql`（与 node 版同 schema）。

复跑：

```text
DIAGNOSTIC=0 bash scripts/accept-p5b-second-panel.sh
PASS P5b second-panel read-only JWT acceptance passed
exit=0
```

断言：
- A inventory 200（static）
- B inventory 200（持久化 addr + client JWT）
- B GET /v1/apps 200
- B POST /v1/apps/index/refresh 403 `scope_denied` / `read-only panel client`
- B 日志无 JWT/私钥/token

B 仍无自己的 `/agent` 会话，只使用 DB 地址。

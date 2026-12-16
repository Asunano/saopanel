# P1 实施证据（Agent 只读骨架 + 最小节点表）

日期：2026-12-04
基线：`9d4a759ac102fda92786378b3b43e53930e3ff33`
阶段：开发阶段，**无旧数据迁移/导入**。只保证新库、以及已有 `0001–0040` 的空/开发库能升级。

本文件记录 P1-1..P1-8 的实际落地、可复现的构建/测试证据，以及尚存的偏差。
P1 的目标仍是单 panel + 单节点/home 的只读 agent HTTP 骨架，不是完整多节点，也不是多节点 Docker。

## 1. 范围与结论

P1 实际落地四块：

1. agent 只读 HTTP：`GET /v1/health`、`/v1/capabilities`、`/v1/inventory`，loopback + 静态 Bearer。
2. panel 节点表与 home：`nodes` 等五张表、持久化 registry、`/api/nodes` 读写、home 单节点自动设置。
3. agent 自己的 SQLite 骨架：`state/node.db` + `migrations/node/`，三张基础设施表，P1 不写入。
4. jobs/cron 显式节点：无节点时解析 home，没有 home 返回 `node_required`；不再按最近心跳选节点。

P1-1..P1-8 的主路径均已落地，构建、目标包测试、全量测试和 lintarch 均通过。
原先记录的三个缺口——P1-8 的 terminal 仍走 freshest、invoke 的 `node_required` 映射成 500、
agent DB 文件权限 0644——已于 2026-12-04 修复并补测，见 §4.8、§4.10、§4.11 与 §3.6。
其余偏差是范围或兼容壳性质（§4.1–§4.7、§4.9、§4.11 的其它条目）：P1 仍只保证单 panel +
单节点/home，不能据此宣称“完整多节点/旧模块全部走 home 的完整实现”。

## 2. P1-1..P1-8 完成情况

| ID | 完成情况 | 主要文件 | 关键行为与测试 |
|---|---|---|---|
| P1-1 | 完成（迁移目录有偏差，见 §4.1） | `migrations/0041_nodes.sql`、`internal/core/store/p1_nodes_schema_test.go` | 建 `nodes`、`node_enrollments`、`node_credentials`、`panel_client_keys`、`panel_settings`；`nodes_credential_hash` 是带 `WHERE credential_hash <> ''` 的部分唯一索引；`panel_settings` 单行；`nodes` 无 FK；`transport` 可空。测试：`TestP1NodesSchema*`、`TestP1NodesSchemaMigrationApplied`。 |
| P1-2 | 完成 | `internal/config/agent_api.go`、`internal/agentcore/api_server.go`、`api_auth.go`、`cmd/agent/api.go`、`cmd/agent/main.go` | 默认 `agent.api.enabled=true`、`127.0.0.1:7443`；非 loopback 拒绝启动；静态 local-admin Bearer（常量时间比较），token 缺失时生成 32 字节 hex 并强制 0600；`X-Request-Id`、JSON 错误信封、1 MiB 请求上限、方法限制、优雅关闭；`Hello.APIAddr` 上报实际监听地址。测试：`TestAPI*`、`TestAgentAPIAddrPrecedence`、`TestAgentAPI*`。 |
| P1-3 | 完成（inventory 范围见 §4.3） | `pkg/agentapi/types.go`、`inventory.go`、`internal/agentcore/api_health.go`、`api_capabilities.go`、`api_inventory.go`、`inventory_cache.go`、`inventory_sources.go` | `health` 不含路径/token；`capabilities` 只声明 `host` 域，`auth.static_token=true`、`algorithms=[]`、`max_clients=1`、`multi_client=false`；`inventory` 只有 host/sites/apps 实际采集，databases/cron 记 0 + warning，services/containers 请求时返回零值 + warning；10s 缓存、ETag、`If-None-Match` 304、`fresh=1` 刷新；响应 ≤4 MiB。测试：`pkg/agentapi` 的 JSON golden、`TestAPIInventory*`、`TestAPICapabilities*`。 |
| P1-4 | 完成 | `internal/bff/agentclient.go`、`internal/api/nodes_inventory.go`、`internal/api/nodes_routes.go`、`internal/api/router.go`、`cmd/saopanel/bff_wire.go`、`cmd/saopanel/serve.go`、`web/src/api.ts`、`web/src/views/dashboard/*`、`web/dist/**` | `GET /api/nodes/{id}/inventory` 先鉴权/查 registry，再从 `Hello.APIAddr` 取 loopback 地址；Bearer 读同一份 `etc/agent/api.token`；透传 `include`/`fresh`/`If-None-Match`，保留 `ETag`/304/`Retry-After`；不转发 Cookie/Origin/Referer；未知/退休节点 404，agent 不可达 503，超时 504，超限 502。dashboard 优先读 inventory host，失败时回退 snapshot 并显示“节点清单”告警。测试：`TestNodeInventory*`、`internal/bff` 全包测试。 |
| P1-5 | 完成 | `internal/core/nodehub/registry*.go`、`roster.go`、`hub.go`、`ws.go`、`internal/api/nodes.go`、`nodes_routes.go`、`pkg/protocol/protocol.go`、`cmd/saopanel/node_registry.go`、`serve.go` | panel 启动 `Load` 全部节点和 home；Hello upsert 只更新机器事实，不覆盖 `name/labels/mode/credential_*`；retired/revoked 拒绝重连；`status` 保留 online/offline，新增 `presence`/`lifecycle`；单节点首次 Hello 自动 home，多节点不猜；`POST/DELETE/PUT home` 仅管理员；`AgentAPIAddr` 只存内存且只接受 loopback。测试：`TestRegistry*`、`TestHub*`、`TestNodesAPI*`。 |
| P1-6 | 完成（DB 默认值见 §4.5） | `internal/jobs/types.go`、`submit.go`、`executor.go`、`service.go`、`worker.go`、`dispatch.go`、`internal/api/jobs.go`、`cmd/saopanel/background.go`、`cron.go`、`cmd/saopanel/cron_test.go` | `Submit` 先把空节点/`local` 解析到 home；没有 home 返回 `ErrNodeRequired`，HTTP 409 `node_required`；`autoKey` 纳入 node；queue 只走 `RunJobNode`，不按 freshest 选节点；备份 manifest 写实际 `spec.Node`；cron 子进程从持久化 registry 读 home。测试：`TestSubmit*`、`TestRunAgentJob*`、`TestAutoKeyIncludesNode`、`TestCronRun*`、`TestJobCreateMapsNodeRequired`。 |
| P1-7 | 完成（DB 文件 0600 已强制，见 §4.10） | `migrations/node/0001_init.sql`、`migrations/node/node.go`、`internal/core/store/store.go`、`migrate.go`、`internal/core/store/node_test.go`、`cmd/agent/main.go` | 独立 `state/node.db` 和独立 `schema_migrations`；`OpenNode` 使用与 panel 相同的 WAL/busy_timeout/single-connection pragma；建 `audit_logs`、`approval_consumed`、`idempotency_keys`；P1 运行期不写入，启动失败 fail closed。测试：`TestOpenNode*`（含 `TestOpenNodeFileModes`）、`TestApprovalConsumedPrimaryKey`、`TestIdempotencyKeysUniqueScope`、`TestOpenDoesNotCreateAgentTables`。 |
| P1-8 | 完成（Call/home 主路径；terminal 同走 home，见 §4.8） | `internal/core/nodehub/call.go` | `Hub.Call` 无显式节点时走 `CallHome`；没有 home 返回 `node_required`；显式节点仍严格路由，不 fallback；`host.info`、AI 工具和旧模块的无节点调用落 home。测试：`TestCallUsesHomeNode`、`TestCallWithoutHomeRefusesFreshest`、`TestCallHomeOfflineIsNodeOffline`、`TestCallNodeStrictRouting`、`TestTerminalUsesHomeNotFreshest`、`TestTerminalRequiresHome`、`TestTerminalHomeOfflineIsNodeOffline`。 |

## 3. 验证证据

环境：

```text
go version go1.23.12 linux/amd64
GOROOT=/root/work/saopanel-git/.toolchain/go
GOPATH=/root/work/saopanel-git/.toolchain/gopath
GOCACHE=/root/work/saopanel-git/.toolchain/gocache
GOMODCACHE=/root/work/saopanel-git/.toolchain/gopath/pkg/mod
GOPROXY=https://goproxy.cn,direct
umask 022
```

### 3.1 构建

```bash
go build ./...
# exit 0，无输出
```

### 3.2 目标包测试

```bash
go test ./internal/core/store ./internal/paths ./internal/config ./pkg/agentapi \
  ./internal/agentcore ./internal/core/nodehub ./internal/jobs ./internal/api \
  ./internal/bff ./cmd/saopanel -count=1
```

结果（全部 ok）：

```text
ok  saopanel/internal/core/store      0.819s
ok  saopanel/internal/paths           0.007s
ok  saopanel/internal/config          0.025s
ok  saopanel/pkg/agentapi             0.004s
ok  saopanel/internal/agentcore      10.709s
ok  saopanel/internal/core/nodehub    1.583s
ok  saopanel/internal/jobs           19.677s
ok  saopanel/internal/api             2.853s
ok  saopanel/internal/bff             0.087s
ok  saopanel/cmd/saopanel             0.486s
```

### 3.3 全量测试与架构检查

```bash
go run ./internal/tools/lintarch
# lint-arch: 0 violation(s)，exit 0

go test ./... -count=1
# exit 0；所有包 ok，无 FAIL。
# 较长项：internal/modules/database 48.113s、internal/site 21.214s、
# internal/jobs 20.265s、internal/agentcore 10.709s。
```

`go test ./...` 中 `internal/modules/database`、`internal/site` 等与 P1 无关的包也通过；
P1 没有新增前端依赖，`go.mod`/`go.sum` 无改动。

### 3.4 工作区

本文件与 `docs/plan/13-P1-实施任务.md` 顶部状态块写入**之前**：

```text
git status --porcelain=v1 | awk '{c[substr($0,1,2)]++} END {for (k in c) print k, c[k]}'
 D  73     # 旧 web/dist 资源
 M  47
?? 125     # 新代码、迁移、web/dist 新资源等
合计 245 项

git diff --stat
120 files changed, 1704 insertions(+), 611 deletions(-)

git diff --check
# exit 0，无空白错误
```

写入本文件后只多一个未跟踪文件（`docs/evidence/P1-implementation.md`），工作区仍 dirty；
没有 `git add`/`commit`。

### 3.5 Docker 手工 smoke（实现会话，本次未重跑）

以下结果是 P1 实现阶段在 **host + alpine 容器**中手工跑出的；本次证据整理只重跑了 Go
构建/测试与只读检查，**没有重跑 Docker、也没有重跑前端 build**。原始日志未保留，故这里记录可复核的结果，
不写成自动化回归。

- 使用 `-tags dev` 的 panel/agent 二进制（工作区 `bin/saopanel-dev`、`bin/saopanel-agent-dev`），
  同容器同一个 root；agent 用 panel 生成的 node token 连 `ws://127.0.0.1:18094/agent`。
- 容器内 panel dev listener：`127.0.0.1:18094`（dev 模式关闭鉴权/入口门，强制 loopback）。
- `GET /api/nodes`：1 个节点，`status=online`、`home_node_id` 等于该节点 id、`has_agent_api=true`。
- `GET /api/nodes/{id}/inventory`：HTTP 200，返回 agent 信封，`data.host` 有主机指标，
  `data.counts.sites/apps` 来自容器内目录，`data.warnings` 含未迁移项。
- agent HTTP：带 Bearer 请求 `GET http://127.0.0.1:7443/v1/health`、`/v1/inventory` 均 200；
  `state/node.db` 被创建，三张表和 `schema_migrations` 存在。
- 该 smoke 只验证单节点/home 与同机 BFF，不验证多节点 Docker、终端 home 或第二 panel。

### 3.6 三个缺口的修复复验（2026-12-04 补）

修复范围：`internal/core/nodehub/{call,terminal}.go` + `terminal_test.go`、
`internal/core/invoke/invoke.go` + `invoke_test.go`、`internal/core/store/store.go` +
`node_test.go`。没有 Docker/Redis/site 业务改动，没有 `git add`/`commit`。

```bash
go test ./internal/core/nodehub ./internal/core/store ./internal/core/invoke ./cmd/saopanel -count=1
```

```text
ok  saopanel/internal/core/nodehub    2.592s
ok  saopanel/internal/core/store      0.864s
ok  saopanel/internal/core/invoke     0.152s
ok  saopanel/cmd/saopanel             0.489s
```

```bash
go build ./...
# exit 0，无输出
go run ./internal/tools/lintarch
# lint-arch: 0 violation(s)，exit 0
```

权限断言不是靠 umask：`TestOpenNodeFileModes/creates_state_0700_and_db_0600` 直接
`os.Stat` 断 `0700`/`0600`，`TestOpenNodeFileModes/reopen_tightens_an_existing_db` 先造
一个 0644 文件再打开，确认被收紧到 0600。

## 4. 已知偏差与边界

### 4.1 panel 迁移目录未拆

`migrations/0041_nodes.sql` 仍在 `migrations/` 根目录，没有 `migrations/panel/`；
`migrations/migrations.go` 仍是 `//go:embed *.sql`。agent 侧已独立为 `migrations/node/`
（`0001_init.sql` + `node.go`，独立 `embed.FS` 和 `schema_migrations`）。实际没有建 plan 中的
`internal/core/nodestore` 包和 `cmd/agent/nodedb.go`，agent 直接复用 `store.OpenNode`
（`internal/core/store/store.go:36`、`cmd/agent/main.go:189`）。
后果：P1 的“panel 迁移目录切换”没有完成，P1-6 也没有 `0043` 重建 `jobs` 的迁移；
`selfbackup` 的版本名仍是 `0041_nodes.sql` 这种 basename，不会带 `panel/` 前缀。

### 4.2 agent HTTP 只做静态 local-admin token

P1 只有 per-node 静态 Bearer token（`etc/agent/api.token`，0600），身份固定为
`client_id=local`、`role=admin`、`scopes=[local-admin]`；没有 Ed25519 JWT、没有第二 panel
只读 scope、没有 `scope_denied`、没有 `client_keys.json`。capabilities 如实声明
`algorithms=[]`、`static_token=true`、`max_clients=1`、`multi_client=false`。
P5/P6 必须替换为 panel 签发 JWT/per-node 凭据；不能把静态 token 带进浏览器或写路径。

### 4.3 inventory 只做 host/sites/apps

实际采集：

- `host`：来自 agent 的 `Collector.Snapshot()`（CPU/内存/负载/根盘/uptime）。
- `sites`：`SiteConf()` 下 `*.conf` 计数（排除 `00-common.conf`），只给 id。
- `apps`：`Apps()` 下目录计数，只给 id。

未迁移：

- `databases`、`cron_tasks` 固定 0 + `database_not_migrated` / `cron_not_migrated` warning。
- `services`、`containers` 只在 `include` 请求时返回零值对象 +
  `services_not_implemented` / `containers_not_implemented` warning；P1 不 fork `systemctl`、
  不打开 Docker socket。
- 不返回完整站点/应用/数据库列表，不伪造 `config_version`/`app_version`/`engine_version`。

### 4.4 旧模块只是 home fallback，不是完整多节点

`Hub.Call` 无显式节点时落到 home，单节点首次 Hello 自动 home；多节点需要管理员显式设置。
没有 home 时返回 `node_required`，不回落 freshest。Docker 仍是 co-located，多节点 Docker、
按容器所在节点路由、direct/forward/tunnel 都没有做。home 是“默认值”，不是所有权、不是负载均衡，
也不能据此宣称多节点已支持。

### 4.5 jobs/cron 显式 home；`jobs.node` DB 默认仍在

- 提交/执行路径已经显式：空节点或 legacy `local` 先解析 home，没有 home 拒绝；queue 只走
  `RunJobNode`；`autoKey` 含 node；cron 子进程也读 registry 的 home。
- `migrations/0003_jobs.sql:16` 的 `node TEXT NOT NULL DEFAULT 'local'` **没有改**，也没有
  `0043` 重建表。写路径不会省略 node，所以提交时不会用到这个默认值；但直接 SQL 插入或旧行
  仍可能带 `local`，运行时会以 `node_required` 失败，不做回填。
- 兼容壳 `Hub.RunJob`/`Hub.Online` 仍保留（见 §4.9）。

### 4.6 `web/dist` 已重建，`web/node_modules` 不在提交

- `web/dist` 已由前端构建重建：旧 hash 资源删除 73 个、新 hash 资源新增 73 个，`index.html`
  同步更新；`web/dist` 约 2.2 MiB。
- `web/node_modules/` 在工作区存在（约 113 MiB），但被 `.gitignore` 忽略，不在提交中。
- 本次证据整理**没有**重新跑前端 build；不能把 §3.5 的 smoke 当作前端构建验证。

### 4.7 未提交，工作区 dirty

本文件、plan 13 顶部状态块和 P1 实现改动都未提交；没有 `git add`/`commit`。
工作区包含 47 个已跟踪修改、73 个旧 `web/dist` 删除、126 个未跟踪文件（含本文件）。
这与“开发阶段、无旧数据迁移”的口径一致，但不构成可发布提交。

### 4.8 P1-8 的 terminal 已改为 home（已修复）

修复前 `internal/core/nodehub/terminal.go` 的 `TerminalNode`、`DialTerminal`、
`DialContainerTerminal` 调用 `h.pick()`（最近心跳的在线节点），多节点下可能落到非 home 节点。

现在四个入口（`TerminalNode`、`DialTerminal`、`DialContainerTerminal`、内部 `dialTerminal`）
统一走 `Hub.homeSession()`——与 `CallHome` 同一段解析：

- 没有 home：`LinkError{code: node_required}`；
- home 在 registry 里但无活动会话、或心跳超过 `OfflineAfter`：`node_offline`；
- 有 home 且在线：在该节点打开 PTY，不再看“谁最新”。

`pick()` 只剩 `Online()`（执行器就绪判断）一个调用点，见 §4.9。
测试：`TestTerminalUsesHomeNotFreshest`（两个节点在线、非 home 心跳更新，仍在 home 开）、
`TestTerminalRequiresHome`（三个入口都答 `node_required`）、
`TestTerminalHomeOfflineIsNodeOffline`（未连接/心跳过期都答 `node_offline`）。
落地位置：`internal/core/nodehub/call.go` 的 `homeSession`、`terminal.go`。

边界：terminal 模块的 HTTP 层仍把所有 `TerminalNode` 失败统一回
`terminal_agent_unavailable`/503（`internal/modules/terminal/http.go`），即浏览器看到的不是
`node_required` 这个 code；语义在 hub 层已正确，HTTP 文案留给 P2 统一。

### 4.9 P1-6/P1-8 的兼容壳未删除

`internal/core/nodehub/job.go` 仍保留 `Hub.RunJob` 和 `Hub.Online`（`job.go:26`、`:111`）；
`jobs.AgentRunner` 仍包含 `RunJob`/`Online`。实际 job 路由已经只走 `RunJobNode`，
`Hub.RunJob` 现在解析 home；
`Hub.Online`/`ExecutorReady`/`onAgent` 仍用 `pick()` 判断“是否有任何在线节点”，这只用于
就绪判断，不决定具体节点。plan 13 的“删除 RunJob/Online”没有完成，属于兼容壳而非活动路由。

### 4.10 agent DB 文件权限已强制 0600（已修复）

修复前 `store.OpenNode` 没有 `chmod`：在 `umask 022` 下新建的 `state/node.db` 是 `0644`，
审计/幂等数据对同机其他用户可读。

现在 `store.OpenNode` 在 open + migrate 之后把 DB 文件 `chmod 0600`，并对已存在的
`node.db-wal`/`node.db-shm` 同步收紧；父目录缺失时由 `OpenNode` 以 `0700` 创建，父目录**已存在**
则完全不改（`state/` 常是 0750，agent 不得收窄 panel 的目录）。`store.Open`（panel DB）的行为
没有改动。测试：`TestOpenNodeFileModes`（新建 0700 + 0600、已存在 0750 目录保持 0750、
已存在 0644 DB 重开后被收紧到 0600；Windows 跳过）。

### 4.11 其它与 plan 的细节差异

- `0041_nodes.sql` 的 `transport` 是“可空但 DB 默认 `'direct'`”；新写入路径（Create/Hello）
  显式写 NULL，但直接 SQL 省略该列会得到 `direct`，与 plan “P1 可为 NULL”不完全一致。
- `api_server.go` 实际超时为 `ReadHeaderTimeout=5s`、`ReadTimeout=30s`、`IdleTimeout=60s`；
  plan 写的是 10s/30s/120s。P1 只读端点下影响很小，但部署/验收文档应按实际值写。
- capabilities 的 `host.features` 实际是 `["metrics"]`，不是 plan 示例的
  `["health","capabilities","inventory","legacy-wss"]`；端点本身都存在，但能力声明比 plan 窄。
- `invoke.StatusFor("node_required")` 曾落到 default 500；已修复：`internal/core/invoke/invoke.go`
  新增 `CodeNodeRequired = "node_required"` 并映射为 409（与 `/api/jobs` 一致）。nodehub 的
  `LinkError` 通过 `interface{ Code() string }` 把 code 带进 invoke 的 `run()`，因此无 home 时
  `/api/invoke` 现在回 `{code:"node_required"}` + 409，而不是 500。测试：
  `TestNodeRequiredFromLinkError`（`nodehub.LinkError` → 409；`node_offline` 仍 503）、
  `TestStatusForMatchesDocTable` 增加该分支。

## 5. 下一步（P2：file/logs 纵切）建议

1. **P1 差距收口状态**：§4.8（terminal home）、§4.10（node.db 0600）、§4.11 的 invoke 409
   已修复（见 §3.6）；仍未定的有 panel 迁移目录是否在 P2 拆到 `migrations/panel/`、
   `jobs.node` 默认值是否用 `0043` 去掉、地址/超时/capabilities 文案，应一次定稿，避免 P2 再改。
2. **agent 侧先做只读 file/logs**：按 `docs/design/agent-api.md` 的 `/v1/files`、
   `/v1/files/content`、`/v1/logs/sources`、`/v1/logs/tail`、`/v1/logs/query` 契约实现
   read scope；capabilities 增加 `files`/`logs` 域；先不做写/上传/删除/解压。
3. **路径与流式边界**：file 端点必须做 allowlist、`..`/symlink escape、类型/大小/range 限制；
   logs tail 是 SSE，要设首屏行数、内存/连接上限、断线/轮转处理；所有错误进稳定 code + 信封。
4. **BFF 泛化**：把 `internal/bff` 从 inventory 单方法扩展到通用的 node agent GET/SSE 客户端；
   `/api/nodes/{id}/files...`、`/api/nodes/{id}/logs...` 仍只从 registry 取 loopback 地址，
   保持鉴权、ETag/304、超时和“不转发 Cookie”的规则；不要允许 URL 来自请求参数。
5. **前端与旧模块切换**：file/logs 页面先读新 BFF；未迁移的 Docker/Redis/site 继续走
   `Hub.Call` 的 home fallback；不要借 P2 引入多节点 Docker 或第二 panel。
6. **认证不要扩大静态 token**：P2 的写路径（files.write 等）必须等 panel 签发 JWT/审批/幂等
   方案；如果 P2 就要写，需单独立项，不能把 `local-admin` 静态 token 带进浏览器。
7. **验证**：为 file/logs 加 agent handler 单测、BFF 代理单测、host+alpine 手工 smoke
   （path traversal/symlink/大文件/日志轮转），并保留原始命令输出；P2 不应重复 P1 的
   “只有口头 smoke、无日志”问题。

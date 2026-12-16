# P4a 实施证据（动作模块 + 公共基座）

日期：2026-12-05
基线：`9d4a759ac102fda92786378b3b43e53930e3ff33`（HEAD；P4a 改动仍在工作区，未提交）
阶段：开发阶段，**无旧数据迁移/导入**。只保证新库和空/开发库；不读 panel 旧业务表、
不做回填、不做 in-place 兼容。开发库/开发卷可直接重置。

P4a 是“动作模块 + 公共基座”段：node `jobs` 三表与 job 运行器、capabilities 域、
BFF 域路由，以及 redis、system（services/processes）、docker（容器面）、takeover、
security 五域的 agent HTTP、审批与前端切换。terminal 未做。

> 本文件是本次证据整理任务新增的唯一交付物（另在 `docs/plan/16-P4-实施任务.md`
> 顶部加“P4a 实现状态”块）。未改代码/迁移/README/其他 docs，未 `git add`、未 `commit`。

## 1. 结论

- **jobs 基座完成**：`migrations/node/0006_jobs.sql` 三表（`jobs`/`job_attempts`/`job_logs`）
  与四个索引；`internal/core/jobrepo` 的状态机、日志环与保留策略；单 worker 的
  `JobRunner`；agent 侧 `GET /v1/jobs`、`GET /v1/jobs/{id}`、`GET /v1/jobs/{id}/logs`、
  `POST /v1/jobs/{id}/cancel`，并在 `cmd/agent` 启动时接线。重启时 `running → interrupted`。
  **没有** job 创建入口（`POST /v1/jobs` 是 405）、没有 SSE events、没有注册执行器。
- **五个动作域的 agent HTTP 完成**：system（services/processes）、redis、docker（仅容器面）、
  takeover（runtimes/nginx dry-run/apply）、security（firewall/ssh）。写操作统一走
  `runWrite`（方法表 → 幂等 → 审批 → handler），审批工具 id 与 risk 已在
  `api_approval.go` 登记；停止/撤销类路由（firewall plan/undo、ssh dry-run、takeover
  dry-run、jobs cancel）不消耗审批。
- **BFF 完成**：`agentReadKinds` 增加 `jobs/services/processes/redis/docker/containers/
  security/takeover`，两种地址形状（`/api/v1/<kind>` 与 `/api/nodes/{id}/v1/<kind>`）
  统一代理；六域各有精确 method+path 写路由表，未登记的写一律 405，不会退化成读转发；
  BFF 为写路径铸造审批 token，body/query 原样转发以保住审批哈希。firewall 请求体在
  BFF 做规范化（两种浏览器形状 → agent 的闭合形状）。
- **前端切换完成（docker 仅容器面）**：`web/src/api/{redis,system,docker,security,
  takeover}.ts` 的读写走 `/api/v1/...`；镜像/网络/卷/compose/pull/build/容器 create
  仍走 legacy `/api/docker/*`，代码里有逐条注释说明原因。
- **本次验证**：`go build ./...`、`go test ./... -count=1`（82 包 ok / 10 包无测试 /
  0 FAIL）、`go run ./internal/tools/lintarch`（0 violation）全部通过。
- **前端**：`pnpm typecheck`、`node scripts/lint-web.mjs`、`pnpm build` 本次重跑通过
  （build 输出到临时目录，避免改写 `web/dist`），takeover-ui 9 pass。
  但复核发现 `web/scripts/system-monitor-ui.test.mjs` 仍断言旧 `/api/system/*`，在
  切换到 v1 后失败——这是 P4a 前端切换漏改的回归守卫，见 §5 S1。
- **没有真实 Docker / 防火墙 / SSH E2E，Docker smoke 未跑**：本文件里的“端到端”指
  进程内跨层（agent `httptest` + BFF `chi` 路由 + 前端源码断言），不是跨主机/跨容器。

## 2. 实现盘点

### 2.1 任务总表

| 任务 | 状态 | 完成内容 | 主要证据 |
|---|---|---|---|
| P4a-1 node job 三表 + 仓储 | 完成 | `0006_jobs.sql`：`jobs`（`node_id`/`interrupted`/`result_json`/日志字节与 `first_seq`）、`job_attempts`、`job_logs`；`jobrepo`：`Create`/`Get`/`List`/`ClaimNext`/`RequestCancel`/`MarkInterrupted`/`AppendLog`/`Logs`/`Retain` | `migrations/node/0006_jobs.sql:31,71,86`、`internal/core/jobrepo/*`、`internal/core/store/p4a_jobs_schema_test.go` |
| P4a-2 job 运行器 + `/v1/jobs` | 完成（读侧 + cancel；无创建/SSE） | `routeJobs` 四路由；cancel 202、终态 409 `job_conflict`、未知 404 `job_not_found`；runner 单 worker、`ClaimNext` 即队列、无执行器即 failed、panic/failed、`runtime_max` 默认 300s、关停不擅改状态、启动 `MarkInterrupted` | `internal/agentcore/api_jobs.go:54,266`、`job_runner.go:131,227,278`、`cmd/agent/main.go:206` |
| P4a-3 公共写语义/审批/审计 | **部分** | 审批工具/risk 表新增 8 项；`0003_site_audit.sql` 已有 `approval_jti`/`request_id` 列；**通用 ETag/动作状态机未单独落地**，**NodeSink 未写这两列**，**新域写不产生审计事件**（§5 S2/S3） | `internal/agentcore/api_approval.go:91`、`internal/core/audit/nodesink.go:247` |
| P4a-4 capabilities + BFF 域路由 | **部分** | capabilities 增 `jobs/system/redis/docker/takeover/security` 六域（共 10 域）；BFF kind 表 + 精确写路由 + 与模块名解耦的两种地址形状。**`migrate.<module>` flag、旧路径 410、新路径 503 全部未做**（§4.3） | `internal/agentcore/api_capabilities.go:96`、`internal/api/nodes_proxy.go:22,60,79`、`internal/api/router.go:194,199` |
| P4a-5 system services/processes | 完成 | `GET /v1/services`、`GET /v1/services/{unit}`、`POST /v1/services/{unit}/{start,stop,restart,reload,enable,disable}`、`GET /v1/processes`、`DELETE /v1/processes/{pid}?confirm=` | `internal/agentcore/api_system.go:30,31,53`、`internal/api/nodes_system.go`、`web/src/api/system.ts:116,129,147,157` |
| P4a-6 redis | 完成（备份同步 200） | `GET /v1/redis/status`、`GET /v1/redis/keys`、`GET /v1/redis/keys/{key}`、`DELETE ...?confirm=`、`GET/POST /v1/redis/backups`；`key` 单段解码（`%2F` 留在 key 内） | `internal/agentcore/api_redis.go:28,29,30,41`、`internal/api/nodes_redis.go:25`、`web/src/api/redis.ts:8` |
| P4a-7 docker 容器面 | **部分** | `GET /v1/docker/status`、`GET /v1/containers`、`GET /v1/containers/{id}`、`GET .../logs?tail=`、`GET .../stats`、`POST .../{start,stop,restart}`、`POST .../rename`、`DELETE ...?confirm=&force=&remove_volumes=`。镜像/网络/卷/compose/pull/build/create 未切（§4.2） | `internal/agentcore/api_docker.go:34,35,51`、`internal/api/nodes_docker.go:28`、`web/src/api/docker.ts:557,609,635,646,665,674,682` |
| P4a-8 takeover | 完成 | `GET /v1/takeover/runtimes`、`POST /v1/takeover/nginx`（`dry_run` 免审批 + `plan_token`；apply 走 `takeover.nginx`，审批绑定原始 body，`confirm` 是主机名） | `internal/agentcore/api_takeover.go:29,30,44`、`internal/api/nodes_takeover.go:27,31,36`、`web/src/api/takeover.ts:110` |
| P4a-9 security | 完成（主机名校验只在前端） | `GET /v1/security/firewall`、`POST .../firewall/plan`、`POST .../firewall/changes`、`GET .../changes/{id}`、`POST .../changes/{id}/undo`、`POST /v1/security/ssh`；firewall 请求体 BFF 规范化 | `internal/agentcore/api_security.go:34,37,100`、`internal/api/nodes_security.go:159,364`、`web/src/api/security.ts:350,366,371,379,387,393` |
| P4a-10 terminal ticket/WS | **未做** | 无 `/v1/terminal`、无 ticket、无 BFF WS；panel 终端仍走 nodehub（§4.1） | `internal/api/router.go:273` 仍把 `terminal` 列为模块路由 |
| P4a-11 六模块前端切换 | **部分** | redis/system/security/takeover 全 v1；docker 仅容器读写；jobs 无前端页面；1 个 UI 测试漏改 | §2.2、§5 S1 |
| P4a-12 P4a 验收 | **未做** | 无 `scripts/accept-p4a.sh`；Docker smoke 未跑；无真实 Docker/防火墙/SSH E2E | 本次未产出运行记录（§3.4） |

> 编号差异：代码注释把 system 记为 P4a-5、redis 记为 P4a-6、takeover 记为 P4a-8、
> security 记为 P4a-9；plan 16 的顺序是 redis=5、system=6、security=8、takeover=9。
> 功能不受影响，但 P4e 对账时按功能名而不是编号（§5 S9）。

### 2.2 能力明细

| 能力 | 状态 | 落点与行为 | 测试 |
|---|---|---|---|
| node job schema | 完成 | 三表 + 四索引；`jobs` 由仓储盖 `node_id`，`status` 含 `interrupted`；`first_seq` 记录裁剪后的起点，`after_seq=0` 不会假装日志从 1 开始 | `internal/core/store/p4a_jobs_schema_test.go`（`TestNodeP4aJobs*`、`TestNodeP4aJobChildColumns`、`TestNodeP4aJobsMigrationIsIdempotent`） |
| job 状态机/日志/保留 | 完成 | `ClaimNext` 一条 guarded UPDATE，二次 claim 不可能；`RequestCancel` 与 `MarkInterrupted` 分开；日志按 seq 单调、单行/总量有界；`Retain` 只删终态旧 job 并同事务删子行 | `internal/core/jobrepo/repo_test.go`、`logs_test.go`、`state_test.go`、`retain_test.go` |
| job runner | 完成 | 单 worker、1s 轮询、无内存队列；无执行器 → failed（不留在队列）；executor panic → failed；`runtime_max` 0 → 300s；agent 停止时运行中的 job 保持 running，下次启动 `MarkInterrupted` | `internal/agentcore/job_runner_test.go`、`job_runner_fixture_test.go`（真实 node.db + `jobrepo` 写入） |
| `/v1/jobs` API | 完成（读+cancel） | 列表 50/上限 200，日志 200/上限 1000；`ETag` 无；`POST /v1/jobs` 405；cancel 免审批（§4.7 止损例外），已终态 409 | `internal/agentcore/api_jobs_test.go`（9 个）、`internal/api/nodes_jobs_test.go`（10 个） |
| system | 完成 | 服务列表 `state/query/limit` 校验；详情按精确名匹配（子串命中 404 `service_not_found`）；动作走 `system.service`（write）；kill 走 `system.process.kill`（destructive，PID 既作目标也作 `confirm`，PID 1/内核线程/面板与 agent 进程拒绝） | `internal/agentcore/api_system_test.go`（8 个）、`internal/api/nodes_system_test.go`（9 个） |
| redis | 完成 | status/keys（一页 SCAN）/key/backups；`DELETE` 需要 `?confirm=<key>`；`POST backups` 是同步 200（不是 202 job，§5 S4）；无 manager 时 503 `redis_unavailable` | `internal/agentcore/api_redis_test.go`（10 个）、`internal/api/nodes_redis_test.go`（6 个）、`web/scripts/redis-ui.test.mjs`（4 pass） |
| docker 容器面 | 部分 | 状态/列表/详情/日志（有界 tail，不是 SSE follow，§5 S5）/stats；start/stop/restart/rename 共 `docker.container`（write）；remove 是 `docker.container.remove`（destructive），路径目标与 `?confirm=` 必须同名 | `internal/agentcore/api_docker_test.go`（8 个）、`api_docker_approval_test.go`（3 个）、`internal/api/nodes_docker_test.go`（6 个）、`web/scripts/docker-ui.test.mjs`（12 pass / 1 条基线即失败，§5 S8） |
| takeover | 完成 | runtimes 探测；nginx `dry_run` 发 `plan_token` 且免审批；apply 校验 `plan_token` 与 `confirm`（主机名），审批哈希绑定原始 body；错误码透传 | `internal/agentcore/api_takeover_test.go`（7 个）、`api_takeover_approval_test.go`（4 个）、`internal/api/nodes_takeover_test.go`（5 个）、`web/scripts/takeover-ui.test.mjs`（9 pass） |
| security | 完成（前端校验主机名） | firewall inspect/plan/schedule/get/undo；schedule 花 `security.firewall.apply`（write），plan/undo 不花；ssh `dry_run` 免审批、apply 花 `security.ssh.harden`；BFF 规范化扁平/嵌套两种 firewall body（补 `rule.id`、默认 `guard_ports`=面板端口+22/80/443、丢 `confirm`/`plan_token`），规范化后的字节同时用于审批哈希 | `internal/agentcore/api_security_test.go`（12 个）、`api_security_approval_test.go`（4 个）、`internal/api/nodes_security_test.go`（10 个）、`nodes_security_firewall_test.go`（6 个） |
| capabilities | 完成 | 10 个域：host/files/logs/sites + jobs/system/redis/docker/takeover/security；域内 `read/write/long_tasks/features` 反映实际端点（docker 未宣称 images/compose） | `internal/agentcore/api_capabilities_test.go`、各域 `*CapabilityDomain` 测试 |
| BFF 读/写 | 完成（无 flag/RBAC gate） | 读：两形状 + header 白名单（Cookie/Origin/审批 token 不转发）+ ETag/304 透传；写：六域精确 method+path 表、4 MiB body 上限、BFF 铸 token；失败映射 404/409/503/504/502 与 inventory 一致 | `internal/api/nodes_{jobs,system,redis,docker,security,takeover}_test.go` 共 52 个测试 |

## 3. 验证证据

### 3.1 环境

```text
go version go1.23.12 linux/amd64
GOROOT=/root/work/saopanel-git/.toolchain/go
GOPATH=/root/work/saopanel-git/.toolchain/gopath
GOCACHE=/root/work/saopanel-git/.toolchain/gocache
umask 022
```

### 3.2 Go 构建、测试、架构检查（本次重跑）

```bash
export PATH="$PWD/.toolchain/go/bin:$PATH"
export GOCACHE="$PWD/.toolchain/gocache"
export GOPATH="$PWD/.toolchain/gopath"
umask 022

go build ./...
# exit 0，无输出

go test ./... -count=1
# exit 0；82 个包 ok、10 个包 [no test files]、0 FAIL。
# 较长项：internal/modules/database 48.300s、internal/site 21.309s、
# internal/jobs 19.997s、internal/agentcore 17.446s、internal/auth 13.791s。
# P4a 相关：internal/agentcore 17.446s、internal/api 4.456s、
# internal/core/jobrepo 2.972s、internal/core/store 1.123s、
# internal/bff 0.127s、pkg/agentapi 0.007s。

go run ./internal/tools/lintarch
# lint-arch: 0 violation(s)，exit 0
```

首次全量测试（实现会话）曾有一次未复现的失败；本次重跑与三命令全绿，失败项无留存
输出，故只能标注“未复现”，不能当作已修复（§4.8）。

### 3.3 前端

实现会话记录的四个命令，本次重跑三条（build 改为输出到临时目录）：

```bash
cd web
pnpm typecheck                      # exit 0
node scripts/lint-web.mjs           # lint-web: 0 violation(s)
pnpm build --outDir .p4a-build-check  # exit 0，built in 13.78s；产物 hash 与现有
                                      # web/dist 一致（如 docker-CMAc-meJ.js）
rm -rf .p4a-build-check
```

`takeover-ui` 实现会话记录为 9 pass，本次复核仍是 9 pass。`--outDir` 的产物核对后
已删除，`web/dist` 未被本次操作改写；本轮新增复核的 UI 测试如下：

```text
node --test scripts/takeover-ui.test.mjs    # pass 9  / fail 0
node --test scripts/redis-ui.test.mjs       # pass 4  / fail 0
node --test scripts/terminal-input.test.mjs # pass 5  / fail 0
node --test scripts/docker-ui.test.mjs      # pass 12 / fail 1（基线即失败，§5 S8）
node --test scripts/system-monitor-ui.test.mjs # pass 0 / fail 4（§5 S1）
node --test scripts/security-entrance.test.mjs # pass 1 / fail 3（基线即失败，§5 S8）
node --test scripts/p3-layout-refine.test.mjs  # pass 4 / fail 1（基线即失败，§5 S8）
```

`web/dist` 有重建产物的增删（新 hash 资源 + `index.html`），是构建产物，不是源文件改动。

### 3.4 “端到端”的口径与未跑项

P4a 证据里的“端到端”是**进程内跨层**：

- **system 端到端**：agent `httptest` 驱动真实 `APIServer` 路由 + 注入的 systemd 后端
  （`api_system_test.go`），再叠加 panel BFF `chi` 路由 + fake agent 响应
  （`nodes_system_test.go`），最后前端 `web/src/api/system.ts` 的 URL/确认参数断言。
- **redis 端到端**：同上，后端是注入的 `redisctl` fake（`api_redis_test.go`），
  BFF 侧覆盖两种地址形状与 key 段解码（`nodes_redis_test.go`）。
- **jobs/docker/takeover/security**：同一套三层证据（agent handler → BFF 精确路由 →
  前端源码断言）。

**未跑**（因此没有可复核的运行输出）：

- 真实 Docker daemon：容器动作/日志/删除、Docker smoke、`allowlist` 与 Engine 错误；
- 真实 ufw/firewalld + 真实 `sshd_config` 改写与 reload；
- 真实 PTY/WebSocket（terminal v1 未做，也没有旧路径的 P4a 回归）；
- panel+agent 双进程/双节点、agent 重启后的 job `interrupted` 与前端 202 轮询；
- 浏览器端手测（本轮只有源码级 UI 测试）。

## 4. 已知缺口（逐条）

1. **terminal v1 未做**。没有 `/v1/terminal`、一次性 ticket、PTY/WS、2/node 限制与
   BFF WS；`internal/api/router.go:273` 仍把 `terminal` 当普通模块路由，panel 的
   终端/容器终端仍经 nodehub（`cmd/saopanel/terminal_wire.go`、`docker_wire.go`）。
   影响：P4e 的“agent 是唯一执行者”在终端这一项不成立。
2. **Docker 镜像/compose/网络/卷/pull/build/terminal 未切**。agent 只发布
   status/containers 容器面；`web/src/api/docker.ts` 里 images（688-751）、networks
   （757-767）、volumes/compose、pull/build（716,837）、容器终端（546）、容器 create
   （627，agent 无 create 端点）仍是 legacy `/api/docker/*`。影响：P4e 不能宣称 Docker
   全部写路径归 agent。
3. **`migrate.<module>` flag 未引入**；旧路径未 410、新路径未 503。`internal/config`
   只有 `agent.api`（`internal/config/agent_api.go`），全仓没有 `migrate.` 配置键，也
   没有 `deprecated_endpoint`/`module_source_panel`/`module_sources` 代码。影响：P4a-4
   的“开关决定读写走哪一侧”没有落地，panel/agent 只能同时在线，不能回滚到 panel 侧。
4. **新 BFF 写路径未加 admin/RBAC gate**。`mountAgentReadRoutes` 挂在
   `requireAuth` 组（`internal/api/router.go:194,199`），写 handler 由同一个读入口
   分派，没有 `requireAdminSession` 或 scope 检查；只有前端页面自己按 `isAdmin` 隐藏
   按钮。影响：viewer/operator 账号可直接调用新写端点，agent 端只验证审批 token，
   不验证操作者角色。
5. **安全 firewall/SSH 的主机名校验只在 panel/前端；BFF 不校验，agent 也不校验**。
   前端比较 `confirm === plan.hostname`（`SecurityFirewallRules.vue:50`、
   `SecuritySSHHarden.vue:62`）；BFF 规范化时直接丢掉 `confirm`/`plan_token`
   （`internal/api/nodes_security.go:211`）；agent 的 firewall `confirm` 只要求非空。
   影响：绕过前端直接调 BFF 即可在不知道主机名的情况下排定 firewall 变更。
6. **无真实 Docker/防火墙/SSH E2E**；Docker smoke 未跑，`scripts/accept-p4a.sh` 不存在。
   影响：P4a-12 的验收（动作模块 + jobs + flag + Docker smoke）只有 fake 证据。
7. **部分 `web/dist` 共享构建**。本轮 `web/dist/assets` 里既有 P3 站点/日志产物，也有
   P4a 的新 hash；没有“一模块一次干净构建”的记录，不能从 dist 反推某个模块是否单独
   构建过。
8. **首次全量测试曾有一次未复现失败**。实现会话的第一次 `go test ./...` 有一次失败，
   未保留失败包名/输出，随后与本次重跑均全绿。影响：不能判定为已修复，P4e 入口必须
   再跑一次全量并保存原始日志。

## 5. 本次核对补充发现（不在上述 8 条内）

| # | 发现 | 位置/证据 | 影响 |
|---|---|---|---|
| S1 | `web/scripts/system-monitor-ui.test.mjs` 仍断言旧 `/api/system/services`、`/api/system/processes`；`web/src/api/system.ts` 已切 `/api/v1/services`、`/api/v1/processes`，测试 4 条断言全失败 | `web/scripts/system-monitor-ui.test.mjs:16-20`；本次 `node --test` 复现（实际源码见断言输出） | P4a-11 的“前端切换”漏改回归守卫；`pnpm build`/typecheck 不覆盖 node 测试，所以记录里的“前端通过”不等于 UI 测试全绿 |
| S2 | 新域写路径不产生审计事件：`runWrite` 只做方法/幂等/审批，docker/redis/system/security/takeover 后端没有 `audit.Emit`；`NodeSink` 的 INSERT 仍是 9 列，`approval_jti`/`request_id` 只有列没有写入 | `internal/agentcore/api_files_write.go:173`、`internal/core/audit/nodesink.go:247`、`migrations/node/0003_site_audit.sql:29` | P4a-3 的“给 P4 所有模块接审计”未完成；审计链看不到这五域的写 |
| S3 | node job 没有生产者：`jobrepo.Create` 只在测试里调用，`cmd/agent` 注册的 runner 没有 executor；`POST /v1/jobs` 405 | `cmd/agent/main.go:201`、`internal/agentcore/job_runner.go:278`、`internal/agentcore/api_jobs.go:54` | jobs 目前只是基座；域动作仍是同步执行，长任务语义（202+轮询）没有真实使用者 |
| S4 | redis backup 是同步 200，不是 spec 的 202 + job_id | `internal/agentcore/api_redis.go:141,165` | 大 RDB 会占满 30s 请求预算；P4e 的 202 契约对不上 |
| S5 | 容器日志是有界 JSON tail（`?tail=`），不是 `logs?follow=1` SSE；容器 create 无 v1 端点 | `internal/agentcore/api_docker.go:176`、`web/src/api/docker.ts:627` | 与 agent-api §9.9 的 logs SSE 不一致；前端 create 仍 legacy |
| S6 | 新域读端点不发 `ETag`（jobs/services/redis/docker/security/takeover 的列表与详情都没有） | `internal/agentcore/api_{jobs,system,redis,docker,security,takeover}.go` 无 ETag 写入 | BFF 会透传 ETag（`nodes_*_test.go` 用 fake 证明），但 agent 不给 → 浏览器拿不到 304，缓存收益为零 |
| S7 | `system.service` 的 stop/disable 与 start/restart 同一个 tool、同一个 write 风险；agent-api §9.8 表把 stop/disable 标为 destructive | `internal/agentcore/api_system.go:48,105`、`api_approval.go:91` | 停一个服务不需要 destructive 的确认语义；若按 spec 收紧，BFF 的 risk 表要同步 |
| S8 | 三个前端测试在基线（HEAD，相关视图与脚本自 HEAD 未改）就失败：`docker-ui` 1 条（`DockerImagesTab.vue` 缺镜像删除确认 `:expected="removeReference"`，只保留清理用的 `PRUNE`）、`security-entrance` 3 条（仍期望 `EntrancePanel`/`EntranceSettings`）、`p3-layout-refine` 1 条（docker 危险设置确认） | `git show HEAD:web/scripts/docker-ui.test.mjs:84`、`web/scripts/security-entrance.test.mjs` | 不归因 P4a，但“前端全绿”不成立；P4e 需要先决定这些测试是修还是删 |
| S9 | 代码注释的阶段编号与 plan 16 不一致：system=P4a-5、redis=P4a-6、takeover=P4a-8、security=P4a-9；plan 是 redis=5、system=6、security=8、takeover=9 | `internal/agentcore/api_system.go:3`、`api_redis.go:3`、`api_takeover.go:3`、`api_security.go:3` | 证据/验收按功能名对账，避免引用编号时指错任务 |
| S10 | `docs/design/agent-api.openapi.yaml` 未补 P4a 五域路径（只有 `/jobs`、`/terminal` 等旧条目），md 契约 §9.8/§9.9/§9.11 有表 | `docs/design/agent-api.openapi.yaml`（无 `/services`、`/redis`、`/containers`、`/security`、`/takeover`） | OpenAPI 与实现漂移，P4e 的契约核对会卡住 |

## 6. 下一步

### 6.1 P4a 收尾（建议顺序）

1. **先修回归守卫**：更新 `web/scripts/system-monitor-ui.test.mjs` 到 v1（S1）；
   对 S8 的 5 条基线失败做“修/删”决策并落记录，否则 P4e 前端矩阵无法全绿。
2. **补审计两列与新域事件**（S2）：`audit.Event` 增 `ApprovalJTI`/`RequestID`，
   `NodeSink` INSERT 扩列，五个域的写 handler 在成功/失败处 `Emit`；用
   `approval_consumed` 的 jti 关联“谁批的”。
3. **落 `migrate.<module>` flag 与两侧 gate**（§4.3）：先做一个模块（建议 system）的
   panel/agent 两态与 410/503，再复制到其余域；同时保留 P3 的 `site` 键位。
4. **BFF 写路径接 admin/RBAC gate**（§4.4）：`requireAdminSession` 或按工具映射 scope，
   至少覆盖 destructive 与 firewall/SSH。
5. **firewall/SSH 主机名校验下沉**（§4.5）：agent 用 `os.Hostname()` 比对 `confirm`，
   BFF 不要先丢掉 `confirm`；`plan_token` 仍可留在前端，但 server 必须自己能判定。
6. **terminal v1**（§4.1）：ticket（60s 一次性、内存）+ agent WS + BFF WS + 2/node +
   Origin 校验；完成后把 panel 旧终端路径切过去。
7. **Docker 收口**（§4.2）：按 §9.9 补 images/networks/volumes/compose/pull/build 与
   logs SSE，容器 create 要有 v1 端点；这些完成后才能跑 Docker smoke。
8. **P4a-12**：写 `scripts/accept-p4a.sh`（fake 后端 + 可选 Docker smoke），把三条 Go
   命令、前端命令、UI 测试的原始输出存进 `docs/evidence/`。

### 6.2 P4b（appstore）建议

- 先复用 P4a 的 job 生产者模式：把 appstore 的 install/upgrade 等做成真正的
  `jobrepo.Create` + executor，而不是再写一套内存队列（S3 的缺口正好在 P4b 第一次被
  真实使用）。
- `sp_appstore_installed` 按 plan 16 §4.1.1 用 `0007_appstore.sql` 顺延；`version` =
  `resource_version`、`app_version` = 旧 `version`，不要改旧列名。
- BFF 侧照抄 P4a 的精确写路由 + 审批铸造，但**先加 admin/RBAC gate**（§4.4），
  不要把 P4a 的缺口复制到第二个域。
- 若 P4a 的 flag 框架仍未落地，P4b 不要自造第二套开关；先把 flag 抽到 config 层。

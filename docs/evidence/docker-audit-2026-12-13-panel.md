# Docker 审查（阶段 A）— 切片 `panel`

日期：2026-12-13。审查员：`audit-panel`（队长 `lead` 调度）。
工作树：`/root/work/docker-audit-worktrees/panel`（分支 `audit/panel`，基线 = 用户工作树 2026-12-13 14:04Z 快照）。
模式：阶段 A，只读产品代码 + 临时验证测试。未改任何产品代码，未提交 git。

## 1. 范围与方法

### 1.1 读全的拥有文件

- `internal/modules/docker/`（非 compose / host / service.go）：`agent.go`、`allowlist.go`、`create.go`、`http.go`、
  `http_containers.go`、`http_images.go`、`http_images_extra.go`、`http_storage.go`、`images.go`、`module.go`、`pull.go`、
  `storage.go`、`terminal.go`、`tools.go` 及对应 `_test.go`（`allowlist*_test`、`create_test`、`http_test`、`images_extra_test`、
  `managed_test`、`pull_test`、`storage_test`、`terminal_test`、`tools_test`）。`service.go` 只读（上下文）。
- `internal/api/nodes_docker*.go`（非 backup / exports / host）：`nodes_docker.go`、`nodes_docker_images.go`、
  `nodes_docker_objects.go`、`nodes_docker_policy.go`、`nodes_docker_prune.go`、`nodes_docker_pull.go`、`nodes_docker_push.go`、
  `nodes_docker_status.go`、`nodes_docker_stream.go` 及全部对应 `_test.go`。
- `internal/api/{nodes_proxy,nodes_proxy_read,nodes_terminal_policy,router}.go` 及 `nodes_terminal_policy_test.go`、
  `nodes_image_upload_test.go`、`web_docker_contract_test.go`。
- `cmd/saopanel/{docker_wire,services}.go`（docker 相关行）。

### 1.2 顺着数据流读到的相邻层（只读）

`internal/bff/{agentclient,loopback,agentcall,agentclient_target,approval}.go`；
`internal/agentcore/api_docker*.go`、`api_approval*.go`、`api_server.go`、`api_write_deadline.go`、`docker_tool.go`、
`api_terminal.go`、`api_docker_logs_stream.go`；`internal/dockerctl/{errors,allowlist,normalize,status,stats_batch}.go`；
`pkg/protocol/docker*.go`、`pkg/agentapi/terminal.go`；`web/src/api/docker.ts`（路由与查询参数）；
`internal/jobs/appinstall/docker_lifecycle.go`；`internal/core/registry`；`cmd/saopanel/serve.go`（Docker 策略接线）;
`internal/api/{nodes_terminal,nodes_file_gate,nodes_inventory,nodes_upload,nodes_redis,auth_middleware,docker_registry_inject}.go`；
`internal/api/nodes_docker_exports.go`、`nodes_upload_chunked.go`（只看门禁，供跨切片请求引用）。

### 1.3 验证方式

- 代码路径推导（所有发现都给出 `file:line` 与触发条件）。
- 临时测试（阶段 A 允许；**阶段 B 结束前删除，或按批准转为正式回归测试**）：
  - `internal/api/zz_panel_audit_temp_test.go`：`TestAuditTempPullPushStatusRole`、`TestAuditTempPullPushDisabled`、
    `TestAuditTempManagedAppContainerV1`、`TestAuditTempAllowlistIDPrefixBypass`、`TestAuditTempExportDownloadRole`、
    `TestAuditTempSlowListRead`。
  - `internal/modules/docker/zz_panel_audit_temp_test.go`：`TestAuditTempModuleInspectAllowlist`、
    `TestAuditTempModuleManagedAppContainer`、`TestAuditTempModuleDisabledRoutes`。
  - 命令（真实退出码 0）：
    `go vet ./internal/api ./internal/modules/docker`；
    `go test ./internal/api -run 'TestAuditTemp' -count=1 -v`；
    `go test ./internal/modules/docker -run 'TestAuditTemp' -count=1 -v`；
    `go test ./internal/api ./internal/modules/docker -count=1`（`ok api 130.196s`、`ok modules/docker 0.135s`，含临时测试）。
- 未做：未启动真实 agent / Docker daemon，未跑前端测试，未做破坏性 Docker 操作（按 BRIEF）。

## 2. 发现表

| ID | 严重度 | 位置 | 问题 | 证据 | 修复方案 | 回归测试 |
|---|---|---|---|---|---|---|
| PN-1 | medium | `internal/api/nodes_docker_pull.go:109-138`、`internal/api/nodes_docker_push.go:106-135` | 异步拉取/推送的 **status 读路由没有管理员门，也没有 `docker.enabled` 门**。任何登录用户（viewer / operator）都能读到正在拉取/推送的镜像引用、进度和 registry 错误串。其它 Docker v1 读都走 `dockerReadGate`（`nodes_proxy_read.go:31`），路由组只挂了 `requireAuth`（`router.go:266,273`）。这是旧 D7 修好之后新路由又漏掉门禁。 | 临时测试（policy Enabled+AllowAll）：`role=viewer/operator` 对 `/api/v1/images/pull/status`、`/api/v1/images/push/status` 及两个 `/api/nodes/n1/...` 形状都是 **200**，`bff_calls=1`，响应体含 `"reference":"registry.example.com/team/app:1.0"` 与 `"error":"unauthorized: authentication required"`；对照组 `viewer GET /api/v1/images` = **403**，`bff_calls=0`。 | 两个 status 处理器在方法检查之后、节点解析之前各加 `if !o.adminOK(w, r) { return }` 与 `if !o.dockerEnabledGate(w) { return }`。 | `nodes_docker_pull_test.go` / `nodes_docker_push_test.go` 各加 `TestAgentDockerPullStatusNeedsAdminAndEnabled`（viewer/operator → 403 `admin_required`、0 次 BFF；`Enabled:false` → 503 `docker_disabled`、0 次 BFF）。现有 `TestAgentDockerPullStatus` 用 DevMode 管理员，不受影响。 |
| PN-2 | medium | `internal/api/nodes_docker_pull.go:57-105,143-179`、`internal/api/nodes_docker_push.go:54-102,139-175` | 异步拉取/推送的 **start 与 cancel 没有 `docker.enabled` 门**（只有 `adminOK`）。`docker.enabled: false` 时管理员仍可经 API 拉镜像、取消拉取、把本机镜像连同面板解密后的仓库凭据推出去。同步 `POST /api/v1/images/pull`（`nodes_docker_images.go:95`）和所有容器写（`nodes_docker.go:104`）都有门，所以是四条路由漏网。 | 临时测试（`DockerPolicy{Enabled:false}`，admin）：`POST /api/v1/images/pull/start`、`/pull/cancel`、`/images/push`、`/images/push/cancel` 全部 **202** 且 `bff_calls=1`；对照组同步 `/images/pull` 与 `/containers/web/stop` = **503 `docker_disabled`**、`bff_calls=0`。 | 四个处理器在 `adminOK` 之后加 `if !o.dockerEnabledGate(w) { return }`。 | `nodes_docker_policy_test.go` 的 `TestDockerV1DisabledGatesEverything` 增加这四条路由（503 `docker_disabled`，`client.calls == 0`）。 |
| PN-3 | medium | `internal/modules/docker/http_containers.go:30-35`、`internal/modules/docker/service.go:71-79,311-312`、`internal/modules/docker/tools.go:102-103` | 宿主模块路径的**容器详情不做白名单校验**：`GET /api/docker/containers/{id}` 直接 `inspectContainer`，AI 工具 `docker.inspect` 也走同一条路。同一模块的 logs / stats / start / stop / restart / remove / terminal 都先 `managedContainer`（`service.go:129-138`），v1 路径的 inspect 也校验（`nodes_docker_policy.go:112-119`）。白名单外的容器会泄漏挂载源、掩码后的环境变量、网络、用户、退出码等。 | 临时测试（模块 `enabledModule(agent, "web")`）：`GET /containers/db` → **200**，响应含 `"mounts":[{"source":"/srv/secret",...}]`、`"env":[{"name":"DB_PASSWORD",...}]`；同容器 `/logs`、`/stats` → **403 `permission_denied`**。工具 `docker.inspect {"id":"db"}` → `err=<nil>`，返回完整 detail。 | `handleInspect` 改为 `m.managedContainer(ctx, id)`；`executeRequest` 的 `DockerActionInspect` 分支同样改为 `m.managedContainer`（`containerAction` 等内部调用仍用 `inspectContainer`，不会重复 inspect；`AppContainer` 不受影响）。 | `allowlist_http_test.go` 加 `TestDockerInspectUsesAllowlist`（`/containers/db` 403 `docker_not_allowed`；`/containers/web` 200）；`tools_test.go` 加 `docker.inspect` 对白名单外 id 返回 `permission_denied`。 |
| PN-4 | medium | `internal/api/nodes_docker_policy.go:30-34,126-145,149-174`、`internal/api/nodes_terminal_policy.go:49-65` 对比 `internal/modules/docker/allowlist.go:21-26` | v1 策略只认**名字白名单**，没有模块的“面板为应用创建的托管容器”豁免（`Managed && AppID != ""`）。配置了限制性 `allowed_containers` 时，应用商店装的容器会出现在 v1 列表里（列表不过滤），但 inspect / logs / stats / start / stop / restart / rename / remove / 终端全部 403“不在白名单”；模块路径对同一容器放行。前端拿到矛盾状态，管理员只能绕回旧模块接口。 | 临时测试（inspect 返回 `{"name":"saopanel-demo","managed":true,"app_id":"demo"}`，policy `AllowedContainers:["web"]`）：v1 的 `GET /containers/abc/logs`、`GET /containers/abc`、`POST .../start`、`.../stop`、`.../rename`、`DELETE ...?confirm=saopanel-demo`、`POST /api/v1/terminal/tickets` 全部 **403**，只发出 1 次 `GET /v1/containers/abc`；模块路径同一容器 `GET /containers/abc/logs` **200**、`POST /containers/abc/start` **200**。 | `dockerContainerName` 改为 `dockerContainerDetail`（多解 `managed`、`app_id`）；`dockerContainerAllowed` 与 `dockerTerminalTargetGate` 在名字不命中时接受 `Managed && AppID != ""`（与 `allowedDetail` 同规则）。 | `nodes_docker_policy_test.go` 加 `TestDockerV1ManagedAppContainer`（托管容器 start/logs/终端 → 200；非托管白名单外 → 仍 403）；`nodes_terminal_policy_test.go` 加托管容器出票用例。 |
| PN-5 | low | `internal/api/nodes_docker_policy.go:202-212` 对比 `internal/modules/docker/create.go:60-63` | v1 的 rename 不拒绝应用托管容器，模块路径拒绝（“由应用托管，不能重命名”）。经 UI（v1）改名后，应用容器名与应用商店句柄脱节；`appinstall` 靠标签兜底（`docker_lifecycle.go:213-222`）掩盖了大部分后果，但改成别的应用的最终名会让那个应用安装/升级报 `docker_conflict`。 | 代码路径 + 临时测试：模块 `POST /containers/abc/rename`（managed）→ **403**；v1 侧在 `allow_all` 或名字命中时没有任何 managed 检查，直接把 rename 转发给 agent。 | 与 PN-4 一起做：`dockerContainerAllowed` 返回已解析的 detail，`dockerWriteBodyAllowed` 的 rename 分支在 `detail.Managed && detail.AppID != ""` 时 403。 | `nodes_docker_policy_test.go` 加 `TestDockerV1RenameManagedAppRefused`（403 `permission_denied`、0 次写转发）。 |
| PN-6 | medium | 面板 `internal/api/nodes_docker.go:52-60`；agent `internal/agentcore/api_docker_host_mirror.go:62-80`、`api_docker_host_uninstall.go:27-46`、`api_docker_host_service.go:14-37` | 宿主 mirror / uninstall / service 三个写：**面板预算 150s / 330s / 150s，但 agent 的 HTTP 响应受 30s `WriteTimeout` 限制**（`api_server.go:212-213`），这三个处理器既不调 `extendDockerWriteDeadline`（`api_write_deadline.go:29-52` 没有 host 动作），也不用 `dockerActionContext`，而是 `mgr.Do(r.Context(), ...)`。操作超过 30s（daemon 重启 + `docker info` 校验、apt/dnf purge、start/restart 后等 socket）时 agent 在写响应时断连，面板 BFF 读到 EOF → **503 `agent_api_unavailable`**，而操作仍在节点上继续；用户重试会叠加执行。面板注释“premature 504 would hide a running removal”描述的预算实际上被 agent 的 30s 截断。 | 代码路径推导（未实跑 30s 慢操作，见 §5）。agent 侧三个处理器全文已读，均无 deadline 扩展调用；`api_write_deadline.go` 的 switch 只覆盖 compose / image save / pull / remove / prune / create / lifecycle / logs。 | **跨切片（host）**：三个 agent 处理器在 `mgr.Do` 前 `extendWriteDeadline(w, dockerctl.Timeout(action, verb)+writeDeadlineMargin)`，并用 `dockerActionContext(r.Context(), action, verb)` 取代 `r.Context()`。面板侧无需改动（预算已大于 agent）。 | agentcore：用一个检查 `ctx.Deadline()` 存在且不超过 `Timeout+margin` 的 fake `dockerManager` 断言三个处理器；再断言 handler 调用了 `SetWriteDeadline`（自定义 ResponseWriter 记录）。 |
| PN-7 | medium | `internal/api/nodes_proxy_read.go:64-86`、`internal/api/nodes_docker_status.go:100-108` | 读预算仍只覆盖了 logs / stats（35s）和批量 stats（12s）。`GET /v1/containers`、`/v1/containers/{id}`、`/v1/images`、`/v1/networks`、`/v1/volumes`、`/v1/compose*`、`/v1/docker/host` 和合并状态里的 `GET /v1/docker/status` 都用 BFF 默认 **5s**，而 agent 对这些动作的上下文是 **20s**（`docker_tool.go:129-132` + `dockerctl/errors.go:82-84`）。daemon 慢或负载高时面板先 504 `upstream_timeout`（状态页则误报 `available:false`“Docker daemon 不可达”），agent 其实还会正常回答。属于旧 D2/D3 的漏网读。 | 临时测试（真实 `bff.Client` + 5.3s 慢上游）：`GET /api/v1/containers`、`/containers/web`、`/images`、`/networks`、`/volumes` 全部 **504 `upstream_timeout` @5s**；`GET /api/v1/docker/status` → 200 但 `available:false, reason="Docker daemon 不可达或节点 agent 未响应"`；对照组 `/containers/web/logs` → **200 @5.4s**（35s 预算）。agent 侧 `Status` = Probe + ListContainers + ListImages 三次 daemon 调用（`dockerctl/status.go:13-36`）。 | `agentReadTimeout` 对 `dockerV1Kind(kind)` 的读返回 `dockerctl.Timeout(动作)+5s`（=25s；logs/stats 保持 35s，批量 stats 保持 12s）；`fetchDockerRuntime` 的 `ProxyRequest` 加 `Timeout: 25s`。非 Docker kind 保持默认。 | `nodes_docker_budget_test.go` 的 `TestAgentDockerReadTimeouts` 增加：`/api/v1/containers`、`/containers/web`、`/images`、`/networks`、`/volumes` 期望 25s；非 Docker kind 仍为 0。 |
| PN-8 | **high** | `internal/api/nodes_docker_policy.go:132-134`、`internal/api/nodes_terminal_policy.go:50-52`（配合 `internal/dockerctl/allowlist.go:26-28`） | v1 白名单的“路径已是允许的名字就跳过 inspect”捷径把**容器 ID 当名字**比：白名单里有纯十六进制前缀条目（如 `db*`、`abc*`、`a*`）时，ID 以该前缀开头的**任何**容器（哪怕名字是 `secret`）都直接放行，不做名字解析。容器列表不过滤且显示 ID，管理员可以挑一个 ID 命中前缀的容器，读日志 / inspect / stats / start / stop / rename / 删除 / 开终端。模块路径先 inspect 再比名字，不受影响。这是白名单（安全控制）在 v1 路径上的绕过。 | 临时测试（policy `AllowedContainers:["db*"]`，agent inspect 对 `db1234567890` 返回 `{"name":"secret"}`）：`GET /api/v1/containers/db1234567890` → **200**、`DELETE /api/v1/containers/db1234567890?confirm=secret` → **200**、`POST /api/v1/terminal/tickets {"target":"db1234567890"}` → **201**，`GET .../logs`、`.../stats`、`POST .../stop`、`.../rename` 都被转发到 agent（`paths=[POST /v1/containers/db1234567890/stop]` 等），**没有任何 `GET /v1/containers/db1234567890` 名字解析调用**。daemon 解析引用时先精确名字后 ID 前缀，所以“总是解析”是安全的。 | 捷径只在引用**不可能是 ID** 时保留：新增 `isHexOnly(ref)`（不分大小写），`dockerContainerAllowed` 与 `dockerTerminalTargetGate` 在 `isHexOnly(ref)` 为真时跳过 `policy.Allows(ref)` 捷径，改为解析名字后再比。纯十六进制的名字（如 `db`）多一次 inspect，可接受。 | `nodes_docker_policy_test.go` 加 `TestDockerV1AllowlistIDPrefixIsResolved`：policy `["db*"]`、inspect 返回 `secret` → 读 / 写 / 终端全部 403 `permission_denied` 且只发出 1 次 inspect；现有“allowed name skips inspect”（`web`，非十六进制）保持 1 次调用。 |
| PN-9 | low | `internal/modules/docker/http_images_extra.go:108-111`（对比 `internal/modules/docker/module.go:85-86`） | `GET /api/docker/images/export?name=…` 只校验 `dockerAdmin`，不校验 `m.enabled()`。模块关闭后仍能下载以前导出的镜像 tar，违背模块自己声明的“除 status 外每条路由都回 `docker_disabled`”。 | 临时测试（`New(Deps{})`，无文件）：`GET /images/export?name=x.tar` → **404 `docker_image_not_found`**，而不是 503 `docker_disabled`；文件存在时 `TestDockerImageExportDownload` 已证明会直接 200 返回内容（该测试只用 `dockerAdmin`）。 | `handleImageExport` 的 `dockerAdmin(w, r)` 换成 `m.ready(w, r)`。 | `images_extra_test.go` 加：禁用模块 + 存在的 tar → 503 `docker_disabled`；启用模块仍 200。 |
| PN-10 | low | `internal/api/nodes_terminal_policy.go:38-65` 对比 `internal/modules/docker/terminal.go:85-89` | v1 终端票据不检查容器是否运行中，模块路径对停止的容器回 409。v1 会为已停止容器出票，失败推迟到 WebSocket 阶段变成 error 帧。 | 代码路径（未写测试）：`dockerTerminalTargetGate` 只解名字并比白名单，不读 `state`；agent 的 ticket 处理器（`api_terminal.go:106-132`）也不校验，容器状态在会话启动时才失败。 | `dockerContainerDetail` 多解 `state`；`dockerTerminalTargetGate` 在 `state != "running"` 时回 409 `docker_conflict`。 | `nodes_terminal_policy_test.go` 加 `TestTerminalTicketStoppedContainerRefused`（409、不出票）。 |
| PN-11 | low | `cmd/saopanel/serve.go:268-273`、`internal/core/registry/registry.go:262-274`、`cmd/saopanel/services.go:107` | `disabled_modules: ["docker"]` 只关掉模块（页面、工具、`/api/docker/*` 不挂载），**v1 BFF 的 Docker 面仍然全开**，因为 `api.Options.Docker.Enabled` 只读 `docker.enabled`。两种“关 Docker”的配置开关效果不一致。 | 代码路径（未跑完整面板）：`HTTPHandlers()` 跳过 `r.disabled[name]`；`serve.go` 的 `DockerPolicy` 与 registry 状态无关。 | **跨切片（无人拥有 `serve.go`，请队长决定）**：`Enabled: b.cfg.DockerEnabled() && !a.reg.IsDisabled("docker")`。 | `cmd/saopanel` 无现成测试夹具；建议在 `internal/api` 加一个 `Options{Docker: &DockerPolicy{Enabled:false}}` 的 `TestDockerV1DisabledGatesEverything` 已有覆盖，接线层只能靠集成验证。 |

### 2.1 备注（不作为发现）

- `internal/api/nodes_docker_images.go:58-64` 的注释“agent 的 HTTP WriteTimeout (30s) 是今天的约束”已过时：agent 对 `pull` 调了 `extendDockerWriteDeadline`（`api_write_deadline.go:37-38`，2m30s）。同步 pull 的 2 分钟面板预算是对齐的。
- 读代理对带 `%2F` 的容器引用会再转义一次（`agentReadProxyPath` 原样追加 chi 通配符，BFF `url.URL` 再转义），agent 收到 `a%2Fb` → 404。属于 redis 注释里已知的限制，无越权。

## 3. 跨切片请求

| 编号 | 目标切片 | 文件 | 精确改动 | 理由 |
|---|---|---|---|---|
| XS-1 | backup-glue | `internal/api/nodes_docker_exports.go:116-158`（`handleAgentDockerExportDownload`） | 在方法检查之后加 `if !o.adminOK(w, r) { return }` 与 `if !o.dockerEnabledGate(w) { return }`。 | 镜像导出下载**没有管理员门，也没有 `docker.enabled` 门**。临时测试：viewer / operator / admin 在 `Enabled:true` 与 `Enabled:false` 下 `GET /api/v1/images/exports/alpine_3.20-1.tar/download` 全部 **200** 且打开了上游流（`stream_calls=1`）。导出名由 save 返回且可猜（`<repo>_<tag>-<n>.tar`）。与 PN-1 同类。回归：`nodes_docker_exports_test.go` 加角色 / 禁用用例（403 / 503，0 次流）。 |
| XS-2 | agentcore（`nodes_upload_chunked.go` 的所有者） | `internal/api/nodes_upload_chunked.go:113-260` | 镜像上传面（`/v1/images/uploads` init / chunk / complete / cancel）加 `o.dockerEnabledGate(w)`。 | 这四条路由只有 `adminOK`。`docker.enabled: false` 时管理员仍可把镜像归档传进 agent 收件箱（load / build 走模块路径，有门）。仅代码路径，未写测试。 |
| XS-3 | host | `internal/agentcore/api_docker_host_{mirror,uninstall,service}.go` | 见 PN-6：加 `extendWriteDeadline` + `dockerActionContext`。 | 面板预算被 agent 的 30s 写超时截断。 |
| XS-4 | 队长（`cmd/saopanel/serve.go` 无人拥有） | `cmd/saopanel/serve.go:268-273` | 见 PN-11。 | `disabled_modules` 与 v1 策略不一致。 |

## 4. 已验证为已修复 / 不成立的旧发现

| 旧 ID | 结论 | 依据 |
|---|---|---|
| D1（v1 无策略门） | **主体已修**，残留 PN-1 / PN-2 / PN-8 / XS-1 / XS-2 | 通用读走 `dockerReadGate`（admin + enabled + 容器白名单）；容器 / 镜像 / 网络 / 卷 / compose 写都有 `adminOK` + `dockerEnabledGate`；`/v1/docker/status` 合并面板策略；终端票据有 `dockerTerminalTargetGate` 且无法解析时拒绝。`TestDockerV1*` 全绿。 |
| D2（compose 写 5s 504） | 已修 | `TestAgentComposeWriteTimeouts`（`agentComposeWriteTimeout` = 2m5s）；agent 侧 `extendDockerWriteDeadline` 覆盖 compose。 |
| D3（image save/remove/prune 预算） | 已修（save 仍同步，见旧报告） | `agentDockerImageSaveTimeout` 5m5s、remove/prune 95s、tag 25s；`TestAgentDockerImageWriteTimeouts`。 |
| D7（v1 读任何登录用户可读） | **通用读已修**，新精确路由漏网：PN-1、XS-1 | `TestDockerV1ReadsAreAdminOnly`；pull/push status 与导出下载是后加的精确路由，未走 `dockerReadGate`。 |
| 旧报告遗留 1（终端票据无白名单） | 已修，残留 PN-8（ID 前缀）与 PN-10（运行状态） | `nodes_terminal_policy.go` + `nodes_terminal_policy_test.go`。 |
| D17（列表分页参数） | 不成立（当前代码） | agent 读 `query` / `limit` / `offset`（`api_docker_lists.go`），web 发 `query`（`web/src/api/docker.ts:707-723`），面板原样转发 `RawQuery`。 |
| D13（幂等键） | 面板侧不成立 | `agentWriteHeaders` 已含 `Idempotency-Key`（`nodes_proxy.go:31`），BFF `proxyForwardHeader` 转发；前端是否发送属 web 切片。 |

## 5. 未能验证项

- **PN-6 / XS-3**：未实跑 30s 以上的 host 操作（需要真实 daemon 重启 / 包卸载），结论来自 agent 处理器与 `api_server.go` 的静态推导。
- **PN-10、PN-11、XS-2**：仅代码路径，未写临时测试。
- 未启动真实 agent / Docker daemon；所有面板行为用 `proxyBFF` / `ticketBFF` / `streamBFF` 假上游和 `httptest` 慢上游验证。
- 未验证远程节点（tunnel 传输）下的预算与流式行为；未跑前端测试。
- compose / backup / exports / host 的面板文件只读了门禁与预算，没有做完整审查（属其他切片）。
- 临时测试文件 `internal/api/zz_panel_audit_temp_test.go`、`internal/modules/docker/zz_panel_audit_temp_test.go` 仍在工作树里，阶段 B 结束前需删除或转正。

## 6. 阶段 A 产物

- 本报告：`docs/evidence/docker-audit-2026-12-13-panel.md`。
- 阶段 A 的两个临时测试文件（`internal/api/zz_panel_audit_temp_test.go`、
  `internal/modules/docker/zz_panel_audit_temp_test.go`）已在阶段 B 删除，断言并入现有 `*_test.go`（见 §7.3）。

## 7. 阶段 B：修复状态（2026-12-13，队长批准后）

### 7.1 状态

| ID | 状态 | 改动 |
|---|---|---|
| PN-1 | 已修复 | `nodes_docker_pull.go` / `nodes_docker_push.go`：status 处理器在方法检查后加 `adminOK` + `dockerEnabledGate`。 |
| PN-2 | 已修复 | 同上两文件：start / cancel 在 `adminOK` 后加 `dockerEnabledGate`。 |
| PN-3 | 已修复 | `modules/docker/http_containers.go`：`handleInspect` 改用 `m.managedContainer`；`modules/docker/tools.go`：`docker.inspect` 工具在 `toolDescriptor.Call` 里改用 `m.managedContainer`（`service.go` 不归本切片，未动；`executeRequest` 的 Inspect 分支现在从工具路径不可达）。 |
| PN-4 | 已修复 | `nodes_docker_policy.go`：新增 `dockerContainerDetail{name,managed,app_id,state}` 与 `managedApp()`，`dockerContainerResolved` 接受 `Managed && AppID != ""`；`nodes_terminal_policy.go` 同样接受。列表不过滤的行为未变。 |
| PN-5 | 已修复 | `nodes_docker_policy.go`：新增 `dockerRenameAllowed`，先解析再判断，应用托管容器 403；新名字仍按白名单校验。 |
| PN-7 | 已修复 | `nodes_proxy_read.go`：新增 `dockerReadTimeout = 22s`，`dockerV1Kind` 的读（containers / images / networks / volumes / compose / docker，含 `/v1/docker/host`）用它；logs / stats 仍 35s，批量 stats 仍 12s，其它 kind 不变。`nodes_docker_status.go`：`Timeout: dockerReadTimeout`，`bff.ErrUpstreamTimeout` 映射为 `docker_timeout`“Docker daemon 响应超时，请稍后重试”。 |
| PN-8 | 已修复 | `nodes_docker_policy.go`：新增 `dockerRefMayBeID`，纯十六进制引用（可能是 ID）不再走“已是允许的名字”捷径，读 / 写 / 删除 / 终端都先解析名字再比白名单。解析失败不再放行：agent 的非 2xx 回答原样转发（陈旧 ID 得到 agent 自己的 404），传输失败按 inventory 规则映射（504 / 503）；解析用调用方自己的预算。 |
| PN-9 | 已修复 | `modules/docker/http_images_extra.go`：`handleImageExport` 改用 `m.ready`。 |
| PN-10 | 已修复 | `nodes_terminal_policy.go`：票据总是先解析（多一次 inspect），`state != "running"` → 409 `docker_conflict`。限制性白名单下解析失败仍 403；`allow_all` 下解析失败保持原来的放行（没有白名单可执行）。 |
| PN-11 | 已修复（一行，仅代码审查验证） | `cmd/saopanel/serve.go:270`：`Enabled: b.cfg.DockerEnabled() && !a.reg.IsDisabled("docker")`。无自动化测试。 |
| XS-2 | 已修复 | `nodes_upload_chunked.go`：新增 `imageUploadAllowed`，四个处理器在 `adminOK` 后调用；文件上传面不受影响。 |
| AG-10（追加） | 已修复 | `nodes_docker_objects.go`：写路由按动作设 `dockerctl.Timeout(action)+dockerAgentWriteMargin`（`agentDockerObjectsTimeout`），路由表改回 `dockerWriteRoute`。 |
| HO-6（追加） | 已覆盖 | `GET /api/v1/docker/host` 由 PN-7 的 22s 覆盖（≥ 15s）。 |
| HO-13（追加） | 已修复 | `nodes_docker.go`：`agentDockerHostUninstallTimeout = 370s`。 |
| 批量 stats 白名单（追加） | 已修复 | `nodes_docker_policy.go`：新增 `dockerBatchStatsAllowed`，`ids` 逐个按单容器策略解析，任一被拒整条 403；空 `ids`（agent 侧等于“所有运行中容器”）在限制性白名单下 403。 |
| X-7 / CP-10（追加） | 已修复 | `nodes_compose.go`：PUT 保存的 body 带 `pull: true` 时用 `dockerctl.Timeout(compose.pull)+margin`（6m05s），否则仍 2m05s；body 仍原样转发。 |
| DC-3 跟随（追加） | 已修复 | `nodes_docker_timeout_test.go`：`TestAgentDockerWriteTimeouts` 的 start / stop / restart / rename 期望改为 `dockerctl.Timeout(verb)+dockerAgentWriteMargin` 推导，不再写死 25s。本工作树的 `internal/dockerctl` 仍是基线（动词落 20s 默认 → 25s）；合并 dockerctl 分支后自动变为 35s / 65s / 95s（rename 仍 25s）。面板产品代码未改（本来就按 `dockerctl.Timeout(verb)+margin` 计算）。 |
| BG-10（追加，backup-glue 提出） | 已修复 | `internal/api/nodes_download.go`：`agentDownloadResponseHeaders` 增加 `Cache-Control`、`X-Content-Type-Options`（agent 侧已设置这两个头）；`internal/api/nodes_download_test.go`：新增 `TestAgentDownloadKeepsNoStoreAndNosniff`（直接调 `copyAgentDownload`），既有注释的 “seven” 改为 “nine”。验证：去掉白名单两项时该测试 FAIL，恢复后 `go test ./internal/api -run TestAgentDownload -count=1` → 10 个 PASS（`ok saopanel/internal/api 0.094s`，exit 0）。 |
| PN-6 / XS-3 | 不在本切片 | host 三个处理器的写超时由 host 切片修；面板预算保持（mirror 150s、service 150s、uninstall 370s）。 |
| XS-1 | 不在本切片 | 导出下载补 admin / enabled 门，由 backup-glue 实施。 |

### 7.2 需要队长留意的行为变化

1. v1 容器读 / 写在**名字解析失败时不再放行**（原设计是放行）：陈旧 ID 得到 agent 的 404，agent 不可达得到 503 / 504；不会发出未决的写。
2. 终端票据与 rename 现在总是先 inspect（各多一次 agent 调用）；停止的容器不再出票（409）。
3. 限制性白名单下 `GET /api/v1/docker/stats` 不带 `ids` 现在 403（总览卡片墙需要显式 `ids` 或 `allow_all`）。
4. 模块路径 `GET /api/docker/containers/{id}` 对白名单外容器 403（与 v1 一致）；禁用模块不再能下载导出的 tar。
5. Docker 列表读预算从 5s 提到 22s：daemon 卡死时要等 22s 才 504。

### 7.3 改动文件

产品代码（14 个）：`cmd/saopanel/serve.go`、`internal/api/nodes_compose.go`、`internal/api/nodes_docker.go`、
`internal/api/nodes_docker_objects.go`、`internal/api/nodes_docker_policy.go`、`internal/api/nodes_docker_pull.go`、
`internal/api/nodes_docker_push.go`、`internal/api/nodes_docker_status.go`、`internal/api/nodes_proxy_read.go`、
`internal/api/nodes_terminal_policy.go`、`internal/api/nodes_upload_chunked.go`、
`internal/modules/docker/http_containers.go`、`internal/modules/docker/http_images_extra.go`、`internal/modules/docker/tools.go`。

测试（12 个，其中 1 个新文件）：`internal/api/nodes_docker_budget_test.go`（`TestAgentDockerReadTimeouts` 重写 + `TestAgentComposeSavePullTimeout`）、
`nodes_docker_objects_test.go`（`TestAgentDockerObjectsWriteTimeouts`）、`nodes_docker_policy_test.go`（门禁 + 状态）、
**新文件** `nodes_docker_policy_allowlist_test.go`（白名单 / ID / 托管容器 / rename / 批量 stats；为满足 400 行预算从 policy_test 拆出）、
`nodes_docker_pull_test.go`、`nodes_docker_push_test.go`（`…StatusNeedsAdmin`、`…NeedsDockerEnabled`）、
`nodes_docker_test.go`（rename 子用例改为带 inspect 的假上游）、`nodes_image_upload_test.go`（`TestAgentImageUploadNeedsDockerEnabled`）、
`nodes_terminal_policy_test.go`（ID 前缀 / 托管 / 停止容器）、`internal/modules/docker/allowlist_http_test.go`、
`tools_test.go`、`images_extra_test.go`。

跨切片请求（阶段 B 新增）：`internal/modules/docker/service.go:311-312` 的 `executeRequest` Inspect 分支现在从工具路径不可达；
拥有该文件的人可顺手改成 `m.managedContainer` 作为纵深防御。

### 7.4 验证（真实退出码）

| 命令 | 结果 |
|---|---|
| `gofmt -l <27 个改动的 .go 文件>` | 无输出，exit 0 |
| `go vet ./internal/api ./internal/modules/docker ./cmd/saopanel` | exit 0 |
| `go test ./internal/api ./internal/modules/docker -count=1` | `ok saopanel/internal/api 36.149s`、`ok saopanel/internal/modules/docker 0.043s`，exit 0 |
| `go test ./internal/api -count=1`（DC-3 跟随后复跑） | `ok saopanel/internal/api 39.721s`，exit 0 |
| `flock … go build ./...` | exit 0 |
| `go run ./internal/tools/lintarch` | `lint-arch: 0 violation(s)`，exit 0 |
| 前端 | 未跑（未改前端） |

未做：未起真实 agent / Docker daemon；未做破坏性 Docker 操作；未 `git add` / `commit`。

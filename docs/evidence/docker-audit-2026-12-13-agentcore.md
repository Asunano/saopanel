# Docker 审查报告 · agentcore（2026-12-13）

切片 `agentcore`，工作树 `/root/work/docker-audit-worktrees/agentcore`（分支 `audit/agentcore`）。
第 1–5 节是阶段 A（只读审查），只列**有触发路径**的缺陷；第 6 节是阶段 B 的实施结果（只修队长批准的 ID）。

## 1. 范围与方法

**完整读过的自有文件**（约 13.5k 行）：

- `internal/agentcore/`：`api_docker.go`、`api_docker_confirm.go`、`api_docker_create.go`、`api_docker_images.go`、`api_docker_lists.go`、
  `api_docker_logs_stream.go`、`api_docker_name.go`、`api_docker_objects.go`、`api_docker_prune.go`、`api_docker_pull.go`、
  `api_docker_push.go`、`api_docker_stats_batch.go`、`api_image_uploads.go`、`docker_build.go`、`docker_create_binds.go`、
  `docker_images.go`、`docker_pull.go`、`docker_push.go`、`docker_stats_cache.go`、`docker_tool.go`、`image_upload.go`、
  `image_upload_session.go`、`terminal_container.go`、`routes_manifest.go`、`routes_manifest_validate.go`、`api_approval.go`、
  `api_approval_tools.go`、`api_idem.go`、`api_write_deadline.go`，以及 `agent.go` / `api_server.go` / `api_capabilities.go` /
  `terminal.go` / `terminal_session.go` 中与 Docker / 容器终端相关的部分；对应 `_test.go` 全部读过（测试函数清单 + 关键用例全文）。
- `pkg/protocol/docker{,_container,_storage,_images,_network,_pull,_stats,_create}.go`、`pkg/agentapi/{docker,images_upload}.go`。

**顺数据流只读核对的相邻层**：`internal/dockerctl`（`Timeout`、`NormalizeManageRequest`、`normalize*`、`pull/push/exec/logs_stream/stats_batch/user_create_binds`、
`errors.go`、`client.go`）、`internal/api/nodes_docker*.go`、`nodes_upload_chunked.go`、`nodes_compose.go`、`nodes_proxy*.go`、`internal/bff`（`DefaultTimeout`、
`ProxyRequest.Timeout`）、`internal/modules/docker`（旧 WS 工具通道）、`web/src/api/docker.ts`、容器统计/清理/确认弹窗组件、
`internal/agentcore/api_docker_exports.go` / `api_docker_host*.go` / `api_terminal.go` / `terminal_tickets.go`（非自有，仅读）。

**方法**：七环逐条比对（协议常量 → `dockerctl.Timeout` → `normalize*` → `docker_tool.go` 分派 → `api_docker*.go` 路由 →
`routes_manifest.go` → 面板路由表 → `web/src/api/*.ts`）；审批工具 id / 风险类 / 类型化确认逐路由核对；
写截止时间与面板预算逐路由核对；异步单槽位（pull/push/build）状态机走查；上传会话与日志流的泄漏走查；
旧审计 D1–D19 逐条对照。

**临时验证代码**（阶段 A 允许；已在阶段 B 删除，其中可保留的断言改写成了正式回归测试，见第 6 节）：

- `internal/agentcore/zz_audit_agentcore_tmp_test.go`（`TestAuditDeadlineTable`、`TestAuditIdemCaptureDropsDeadline`）
- `internal/agentcore/zz_audit_agentcore_tmp2_test.go`（`TestAuditControllerOnCapture`）
- `internal/api/zz_audit_agentcore_tmp_test.go`（`TestAuditDockerDisabledGaps`）
- `internal/api/zz_audit_agentcore_tmp2_test.go`（`TestAuditExportDownloadGates`）

运行命令（均通过 `flock /root/work/docker-audit-worktrees/.heavy.lock`）：
`go test ./internal/agentcore/ -run 'TestAudit' -count=1 -v`、`go test ./internal/api/ -run 'TestAudit' -count=1 -v`；
另用一个一次性 `go run` 小程序（已删除）确认 Go `http.Server.WriteTimeout` 到期后写响应得到 `EOF`。

## 2. 发现表

| ID | 严重度 | 位置 | 问题 | 证据 | 修复方案 | 回归测试 |
|---|---|---|---|---|---|---|
| AG-1 | medium | `internal/agentcore/api_write_deadline.go:29-51` | `extendDockerWriteDeadline` 漏了 compose pull/rebuild/restart/backup；这些动作超过 30s 时响应被服务器 `WriteTimeout` 截断（面板预算 125s、dockerctl 60s–6min） | 临时测试 `TestAuditDeadlineTable` 通过（未扩展的动作：`compose.pull/rebuild/restart/backup`）；`go run` 实验：1s `WriteTimeout` + 1.5s 处理 → 客户端 `EOF` | 在 `extendDockerWriteDeadline` 增加这四个动作，各自 `dockerctl.Timeout(action)+writeDeadlineMargin` | 新建 `api_write_deadline_test.go`：对每个 `dockerctl.Timeout(action) >= apiRequestTimeout` 的动作断言 deadline 被设置 |
| AG-2 | medium | `internal/agentcore/api_docker_exports.go:113-153`、`:198-211`（backup-glue） | 镜像导出 save 不延长写截止（5min 预算 vs 30s 套接字）；导出 download 也不延长（远程节点大 tar 30s 被截断） | 代码路径：`handleDockerImageSave` 直接 `dockerActionContext`，未调 `extendDockerWriteDeadline`；面板预算 305s（`nodes_docker_exports.go:46`） | save：decode 后加 `extendDockerWriteDeadline(w, req.Action)`；download：加 `extendWriteDeadline`（参考 `api_docker_backups.go:233`） | `api_docker_exports_test.go`：慢 fake manager（>WriteTimeout）仍能写出响应 |
| AG-3 | low | `internal/agentcore/api_docker_create.go:55-78` | 容器创建不延长写截止；`api_write_deadline.go:43-44` 的 `DockerActionCreate` 分支没有任何 HTTP 调用方（死代码），60s 预算实际只有 30s | 代码路径 | 在 `handleDockerContainerCreate` 的 `dockerActionContext` 之前加 `extendDockerWriteDeadline(w, req.Action)` | 同 AG-1 的表驱动测试覆盖 `create` |
| AG-4 | low | `internal/agentcore/api_idem.go:286-321` + `api_files_write.go:207` | 带 `Idempotency-Key` 时处理器的 ResponseWriter 是 `idemCapture`，它既无 `SetWriteDeadline` 也无 `Unwrap`，`extendDockerWriteDeadline` 静默失败（`errNotSupported`），长动作退回 30s 上限 | 临时测试 `TestAuditIdemCaptureDropsDeadline`：1s `WriteTimeout`、1.5s 处理——无 key 200，带 key `EOF`；`TestAuditControllerOnCapture`：`err=feature not supported` | `newIdemCapture(w)` 保存底层 writer，`idemCapture` 实现 `SetWriteDeadline(time.Time) error` 委托给 `http.NewResponseController(base)`；`runWrite` 传 `w`（`api_files_write.go` 无归属，需队长指派） | `api_idem_test.go`：带 key 的慢写仍能在 `WriteTimeout` 之后写出响应 |
| AG-5 | low | `internal/agentcore/api_docker.go:368-389` | `docker_network_not_found` 落到 default → 502；创建容器时指定了已删除的网络返回 502 而非 404 | `dockerHTTPStatus` 的 404 分支（`:376-378`）不含 `CodeDockerNetworkNotFound`；来源 `dockerctl/normalize_create_limits.go:72,77` | 404 分支加 `protocol.CodeDockerNetworkNotFound` | `TestAPIDockerErrorMapping` 加 `{CodeDockerNetworkNotFound, 404}` |
| AG-6 | low | `internal/agentcore/docker_stats_cache.go:117-137`、`api_docker.go:140-144` | 单容器 stats 缓存 60s 且无刷新参数，UI「刷新」按钮拿到同一份样本（旧 D15 仍成立） | 代码路径 + `ContainerStatsModal.vue:36,67-68`（按钮调 `getContainerStats(id)`，无 refresh） | `GET /v1/containers/{id}/stats?refresh=1` 时绕过缓存（处理器用可选接口调 `agentDocker` 的非缓存采样，避免改 dockerctl）；前端按钮带 `refresh=1`（web-containers） | `docker_tool_test.go`/`api_docker_test.go`：`refresh=1` 两次采样 `read_at` 不同，无参数时相同 |
| AG-7 | low | `internal/agentcore/docker_pull.go:69`、`docker_push.go:50` | 异步 pull/push 用 `context.WithCancel(context.Background())`，无总超时；注册表挂死时槽位一直占用到人工取消（旧 D11 仍成立；取消路径可用） | 代码路径；`docker_pull_test.go` 现有用例证明取消/失败会释放槽位 | 改为 `context.WithTimeout(context.Background(), asyncTransferTimeout)`（如 2h），`run` 把 `DeadlineExceeded` 归入 canceled/超时文案 | `docker_pull_test.go`：puller 阻塞超过（可注入的）超时后状态 `Running=false` 且 `Canceled=true` |
| AG-8 | **high** | `internal/api/nodes_docker_pull.go:57-179`、`nodes_docker_push.go:54-175`、`nodes_upload_chunked.go:113-256`（panel） | `docker.enabled=false` 时 pull start/cancel/status、push start/cancel/status、镜像上传 init/chunk/complete/cancel 仍直达 agent（旧 D1 残留）；push start 还会解密面板保存的仓库凭据下发 | 临时测试 `TestAuditDockerDisabledGaps`：`Enabled:false` 下这 9 个路由 `calls=1`；save/tag/networks/volumes/prune 均为 503 `docker_disabled` | 三个 handler 家族在 `adminOK` 之后加 `dockerEnabledGate`（与 `nodes_docker_images.go:95` 一致）；status 两个读路由同时补 `adminOK` | `nodes_docker_pull_test.go` / `push_test.go` / `nodes_image_upload_test.go`：`Enabled:false` → 503 `docker_disabled` 且 `client.calls==0` |
| AG-9 | **high** | `internal/api/nodes_docker_exports.go:116-158`（panel） | 镜像导出下载 `GET /api/v1/images/exports/{name}/download` 既无 `adminOK` 也无 `dockerEnabledGate`：任意已登录用户（含 viewer）可下载镜像 tar，禁用 Docker 时也可下载 | 临时测试 `TestAuditExportDownloadGates`：`role=viewer` → 200 且 `streams=1`；`Enabled:false` → 200；对比备份下载 `nodes_docker_backups.go:68,77` 有双闸门 | 在方法检查后加 `adminOK` + `dockerEnabledGate` | `nodes_docker_exports_test.go`：viewer → 403；`Enabled:false` → 503 |
| AG-10 | medium | `internal/api/nodes_docker_objects.go:73-83`（panel） | 网络/存储卷写未设 `Timeout`，用 BFF 默认 5s，而 agent 预算 20s；大存储卷删除 5–20s 时面板 504、agent 继续删除 | `bff/agentclient.go:50-53`（`DefaultTimeout=5s`）；`nodes_docker_budget_test.go` 未覆盖 objects；agent 侧 `dockerctl.Timeout` 默认 20s | `Timeout: dockerctl.Timeout(action)+dockerAgentWriteMargin`（action 按 create/remove 取 `volume.create`/`volume.rm` 等） | `nodes_docker_budget_test.go` 加四个 objects 写用例，断言 `client.req.Timeout > bff.DefaultTimeout` |
| AG-11 | **high** | `internal/agentcore/api_docker_host_uninstall.go:25-46`、`api_docker_host_mirror.go:61-83`、`api_docker_host_service.go:16-36`（host） | 三个 host 写不延长写截止：uninstall 同步跑包卸载（5min 预算）几乎必然 >30s，响应写不出去，面板（预算 330s）得到 EOF/502，而卸载其实已完成；mirror（2min）、service（90s+30s 等待）同理 | 代码路径 + `go run` 实验证明 `WriteTimeout` 到期后写响应失败；`docker_host_uninstall.go:65` 用自己的 background 预算 | 每个 handler 开头加 `extendWriteDeadline(w, dockerctl.Timeout(action)+writeDeadlineMargin)`（helper 在 `api_write_deadline.go:20`） | host 各 `_test.go`：把服务器 `WriteTimeout` 调小、fake runner 慢于它，断言仍返回 200 |
| AG-12 | — | `internal/api/nodes_compose.go:76`（panel / compose） | **不成立**（阶段 B 由队长核对并确认）：`composeVerbRoute`（`nodes_compose.go:179-214`）已按动作给预算，pull/rebuild = `Timeout(动作)+5s`（6m05s），`agentComposeWriteTimeout`（125s）只用于 save/apply/up/down/remove。阶段 A 我只读了第 76 行的共享常量和 `nodes_docker_budget_test.go`，漏看了按动作的路由表 | 队长核对代码 | — | — |
| AG-13 | low（暂缓） | `web/src/api/docker.ts:1356,2107`（web-containers） | 旧 D13 仍成立：Docker 变更请求不带 `Idempotency-Key`（只有上传 init 带），504 后用户重试会再次执行；与 AG-4 必须一起修。**阶段 B 队长决定暂缓**：收益取决于 UI 是否复用同一 key，需要产品层定义重试语义 | 代码路径 | 为每个用户动作生成一个 key 并在重试时复用；前提是 AG-4 已修（已修） | `web/scripts/docker-ui.test.mjs`：写操作请求头含 `Idempotency-Key` |

**阶段 B 状态**：AG-1、AG-3、AG-4、AG-5、AG-6、AG-7 已修复（见第 6 节）；AG-12 不成立；AG-13 暂缓；
AG-2（backup-glue）、AG-8 / AG-9 / AG-10（panel）、AG-11（host）由队长派给对应切片，本切片未改。

### 2.1 详细证据与触发条件

**AG-1**（agent 侧，文件自有）。`api_server.go:48,213` 把 `WriteTimeout` 设为 30s；Go 在读完请求头时设绝对写截止（`net/http/server.go:1036-1040`），
到期后处理器的 `Write` 失败、连接关闭，客户端看到 `EOF`。`extendDockerWriteDeadline` 覆盖 create/remove/start/stop/restart/logs/pull/image.save/prune*/compose save·apply·up·down·remove，
没有 `compose.pull`（6min）、`compose.rebuild`（6min）、`compose.restart`（2min）、`compose.backup`（60s）。
触发：任何超过 30s 的这四个动作（例如带大镜像的 `compose pull`、重启多个慢停容器、备份含大 bind 目录的项目）→ 面板得到 502/连接断开，操作却已成功。
`TestAuditDeadlineTable` 输出（节选）：`compose.pull: deadline extended = false, want false (dockerctl.Timeout = 6m0s)`。

**AG-4**。`runWrite`（`api_files_write.go:207-209`）在有 key 时把 `cap := newIdemCapture()` 传给处理器；`idemCapture` 只有 `Header/WriteHeader/Write`。
`http.NewResponseController(cap).SetWriteDeadline` → `errNotSupported`（临时测试 `TestAuditControllerOnCapture`），而 `extendWriteDeadline` 忽略错误（`api_write_deadline.go:24`）。
`TestAuditIdemCaptureDropsDeadline`（`WriteTimeout=1s`、fake manager 1.5s、`DisableKeepAlives`）：无 key → 200；带 key → `EOF`。
附带观察：Go `http.Transport` 会自动重试带 `Idempotency-Key` 的请求，第二次命中幂等重放（测试日志里多出一条 `api.write` 行），所以**是否表现为错误取决于客户端**；面板 BFF 的错误分类未验证。
现状影响有限：前端只在上传 init（快）带 key。

**AG-8 / AG-9**（面板，只读验证）。`TestAuditDockerDisabledGaps` 输出：

```
POST /api/v1/images/pull/start   -> 200 calls=1      POST /api/v1/images/save   -> 503 docker_disabled
POST /api/v1/images/pull/cancel  -> 200 calls=1      POST /api/v1/images/tag    -> 503 docker_disabled
GET  /api/v1/images/pull/status  -> 200 calls=1      POST /api/v1/networks      -> 503 docker_disabled
POST /api/v1/images/push         -> 200 calls=1      POST /api/v1/volumes       -> 503 docker_disabled
POST /api/v1/images/push/cancel  -> 200 calls=1      DELETE /api/v1/volumes/v1  -> 503 docker_disabled
GET  /api/v1/images/push/status  -> 200 calls=1      POST /api/v1/containers/prune -> 503 docker_disabled
POST /api/v1/images/uploads      -> 200 calls=1
PUT  .../chunks/0                -> 200 calls=1
POST .../complete                -> 200 calls=1
```

`TestAuditExportDownloadGates`：`role=viewer policy=enabled -> 200 streams=1 body="tar-bytes"`；`role=admin policy=disabled -> 200 streams=1`。
导出文件名由 `exportFileName`（`docker_images.go:84-90`）生成：`<ref 把 / : @ 换成 _>-<UTC yyyyMMddTHHmmssZ>.tar`，知道镜像名和大概时间即可猜中。

**AG-11**（host，只读验证）。`handleDockerHostUninstall` → `mgr.Do(r.Context(), …)` → `dockerInstaller.Uninstall` 用 5min 的 background 预算同步执行，
HTTP 处理器在结束后才写响应；此时 30s 写截止早已过期。面板预算 `agentDockerHostUninstallTimeout = 5m30s`（`nodes_docker.go:57`）。
`dockerHostInstall` 例外（202 立即返回），但它用 `json.NewDecoder(http.MaxBytesReader(...)).Decode`（`api_docker_host_install.go:38`）而非 `decodeStrict`，未知字段被静默接受（低，附带的跨切片备注）。

### 2.2 已核对且**不成立**的疑点（避免重复排查）

- 容器终端 20s ctx 不会在 20s 后掐断 exec 流：Go transport 在 101 之后不再监听请求 ctx（`net/http/transport.go:2254-2282`、`roundTrip` 的 `ctxDoneChan` 循环已退出）。
- 日志 SSE 流不会被 `ReadTimeout` 取消：`startBackgroundRead` 先清掉读截止（`net/http/server.go:675-687`）；写截止由 `api_docker_logs_stream.go:128` 清零；reader goroutine 由 `stop` + `stream.Close()` 释放，无泄漏。
- 异步 pull/push 槽位在成功/失败/取消后都释放（`finish`）；`progress()` 的快照带 `Running:true`，不会提前把槽位让给第二个 pull。
- `pull.start` 的 20s `dockerActionContext` 不影响后台 pull（`StartWithAuth` 用 `context.Background()`）。
- 路由清单与实际路由一致：`TestRouteManifestRouterCoverage` / `TestRouteManifestCoversPathConstants` 覆盖；方法、审批工具 id、风险类与处理器一致；破坏性工具全部有确认规则（`requireToolConfirm` → `requireDestructiveConfirm` → `requireDockerConfirm` / `requireDockerStorageConfirm` / compose / host）。
- 镜像上传：文件名无路径穿越（拒绝 `/`、`\`、`.`、`..`、控制字符）、临时文件 0600、收件目录 0700、`inboxFile` 用 `Lstat` 要求普通文件且非隐藏文件、分片重试逐字节比对、complete 校验大小与 sha256 后 `os.Link`、失败/取消/过期清理。
- build：`docker build` 的 `-t`/`-f`/上下文目录都经过校验（tag 必带显式 tag、Dockerfile 名正则、上下文由安全解压器解到 0700 临时目录）；30min 超时后槽位释放。
- `dockerHTTPStatus` 其余映射、`writeDockerError`、容器删除的 id→name 确认流程、stats 批量缓存键（含 `refresh`）均正确。
- 幂等：2xx 存响应、非 2xx 删占位（可重试）、in-progress 409；面板不自动重试，故现状不会重复执行。

## 3. 跨切片请求

| # | 目标切片 | 文件:行 | 精确改动 | 理由 |
|---|---|---|---|---|
| X-1 | panel | `internal/api/nodes_docker_pull.go:57,109,143`；`nodes_docker_push.go:54,106,139`；`nodes_upload_chunked.go:113,151,189,225` | 在 `adminOK` 之后加 `if !o.dockerEnabledGate(w) { return }`；两个 status 读路由另加 `adminOK` | AG-8：`docker.enabled=false` 仍可拉/推镜像、写 4GiB 收件目录 |
| X-2 | panel | `internal/api/nodes_docker_exports.go:116` | 方法检查后加 `adminOK` + `dockerEnabledGate` | AG-9：viewer 可下载镜像 tar |
| X-3 | panel | `internal/api/nodes_docker_objects.go:73-83` | `ProxyRequest` 加 `Timeout: dockerctl.Timeout(action)+dockerAgentWriteMargin` | AG-10：5s 默认预算 vs agent 20s |
| X-4 | host | `internal/agentcore/api_docker_host_uninstall.go:25`、`api_docker_host_mirror.go:61`、`api_docker_host_service.go:16` | 处理器开头加 `extendWriteDeadline(w, dockerctl.Timeout(action)+writeDeadlineMargin)` | AG-11：30s 写截止吞掉分钟级 host 操作的响应 |
| X-5 | backup-glue | `internal/agentcore/api_docker_exports.go:124`、`:200` | save 加 `extendDockerWriteDeadline(w, req.Action)`；download 加 `extendWriteDeadline(w, …)` | AG-2 |
| X-6 | ~~panel / compose~~ | — | **撤回**：AG-12 不成立，`composeVerbRoute` 已按动作给预算 | — |
| X-7 | web-containers | `ContainerStatsModal.vue:36`（刷新按钮带 `refresh=1`） | 刷新按钮调 `getContainerStats(id, refresh)` | AG-6 已修，agent 已接受 `?refresh=1`；AG-13（幂等 key）暂缓 |
| X-8 | 队长指派 → **已完成** | `internal/agentcore/api_files_write.go:207` | `cap := newIdemCapture(w)`（阶段 B 由本切片实施） | AG-4 的调用点 |
| X-9 | dockerctl（备注） | `internal/dockerctl/normalize_create_limits.go:72,77` | 无需改动；agent 侧 AG-5 已映射 404 | 仅说明来源 |
| X-10 | host（备注，低） | `internal/agentcore/api_docker_host_install.go:38` | 改用 `decodeDockerJSON`（`decodeStrict`） | 未知字段被静默接受，与其他写路由不一致 |

## 4. 旧发现对照

**已验证为已修复 / 不成立**：

- D4 日志保留错误的一端：已修（`dockerctl/logs.go` 改为滚动 tail）。
- D6 端口冲突丢原因：已修（`httpErrorFor` 的 `dockerConflictDetail` → `docker_conflict`/409）。
- D7 读 RBAC：通用读已修（`dockerReadGate` → `adminOK`）；**残留**见 AG-9（导出下载）。
- D8 网络缓存：已修（`storage.go:240,286` 失效缓存）。
- D10 compose「仅保存」仍启动：已修（`Up *bool`，`docker_tool.go:345`）。
- D18 uninstall 默认删数据：已修（`KeepData *bool` + `dockerUninstallKeepData`）。
- D19 create 不能接网络/限额：已修（`DockerCreateSpec.Network/MemoryBytes/NanoCPUs`）。
- D1 策略绕过：**部分修复**，残留 AG-8。
- D2 compose 写 5s 超时：面板已修；agent 侧残留 AG-1（AG-12 经核对不成立）。
- D3 save/remove/prune 预算：面板与 `dockerctl.Timeout` 已修；agent 写截止残留 AG-2。

**仍成立（已并入本报告或属其他切片）**：

- D11 异步 pull/push 无超时 → AG-7。
- D13 变更无幂等 key → AG-13。
- D15 stats「刷新」无效 → AG-6。
- D9 创建时缺镜像报 `docker_container_not_found`（`dockerctl/containers_create.go:71`）——属 dockerctl 切片。
- D12 inspect 无端口（`dockerctl/containers.go` 的 `projectInspect` 不填 `Ports`）——属 dockerctl 切片。
- D16 存储卷 `Count` 是页长（`dockerctl/storage.go:158`）——属 dockerctl 切片。

**未核对**（不在本切片范围）：D5、D14、D17，以及 `docker-audit-ui.md` 全部条目。

## 5. 未能验证项

1. **面板 BFF 在 agent 响应被写截止截断时的错误分类**（502 还是 504、是否自动重试带 key 的请求）——需要真实 BFF + 慢 agent；本报告只验证了 Go `http.Server` 侧行为。
2. **pull/push 进度流 16MiB 上限**（`dockerctl/images.go:142`、`images_extra.go:130` 的 `io.LimitReader(resp.Body, 16<<20)`）：进度行总数超过上限时，若恰好切在行边界会被当作正常 EOF（提前报成功）。未在真实 daemon 上复现（禁止 pull/push），触发条件是超长/超多层的拉推；属 dockerctl 切片。
3. **拉取失败信息未做凭据脱敏**（pull 没有 push 的 `sanitizeDockerPush*`）：未找到 daemon 错误串包含凭据的实际路径，不作为发现。
4. **AG-10 的真实耗时**：未在真实 daemon 上删除大存储卷（只读约束），按代码推导面板 5s / agent 20s。
5. 旧 D5 / D14 / D17 未核对。

## 6. 阶段 B：实施结果（2026-12-13）

### 6.1 状态

| ID | 状态 | 改动 | 回归测试 |
|---|---|---|---|
| AG-1 | 已修复 | `api_write_deadline.go` +5：`compose.pull / rebuild / restart / backup` 各自 `dockerctl.Timeout(action)+writeDeadlineMargin` | `api_write_deadline_test.go`：`TestExtendDockerWriteDeadlineCoversLongActions`（14 个预算 >30s 的动作 + 9 个共享预算动作）、`TestExtendDockerWriteDeadlineLeavesShortActionsAlone` |
| AG-3 | 已修复 | `api_docker_create.go` +4：创建处理器调 `extendDockerWriteDeadline` | `TestCreateContainerExtendsWriteDeadline` |
| AG-4 | 已修复 | `api_idem_capture.go`（新，87 行：`idemCapture` 整块移出 + `base` 字段 + `Unwrap`）、`api_idem.go` −59、`api_files_write.go:207` 改 `newIdemCapture(w)` | `api_idem_capture_test.go`：`TestIdemCaptureUnwrapsToTheRealWriter`、`TestIdempotentWriteKeepsWriteDeadline`（`WriteTimeout` 300ms、处理 600ms：无 key 与带 key 都 200） |
| AG-5 | 已修复 | `api_docker.go` +1：`docker_network_not_found` → 404 | `TestAPIDockerErrorMapping` 增加 `{CodeDockerNetworkNotFound, 404}` |
| AG-6 | 已修复 | `api_docker.go`（stats 路由改走 `handleDockerStats`）、`api_docker_stats_batch.go` +63（`dockerStatsRefresher`、`handleDockerStats`、`dockerRefreshArg`）、`docker_stats_cache.go` +17（`StatsNow`） | `TestAPIDockerStatsRefresh`、`TestAPIDockerStatsRefreshWithoutSampler`、`TestAgentDockerStatsNowReplacesCache` |
| AG-7 | 已修复 | `docker_pull.go` +31/−4（`asyncTransferTimeout = 60m`、`transferContext`、到点置 Failed）、`docker_push.go` +13/−4 | `TestPullManagerTotalBudgetFreesSlot`、`TestPullManagerDefaultBudgetIsBounded`、`TestPushManagerTotalBudgetFreesSlot`、`TestPushManagerDefaultBudgetIsBounded` |
| CP-5 / DC-17 | 已修复 | `docker_tool.go`（`composeDo` 调 `composeMemberAction`）、`docker_tool_helpers.go`（新，41 行） | `TestAgentDockerComposeMemberFallback`（up 回退 `Apply`、down 空结果、无文件仍 404、无 compose 管理器仍 404） |
| CP-10 | 已修复 | `docker_tool.go:120` 改用 `dockerBudgetAction(req)`（helper 在 `docker_tool_helpers.go`） | `TestDockerToolComposeSavePullUsesPullBudget`（save+pull = 6min、save = 2min、compose.pull = 6min） |
| BG-2 | 已修复 | `internal/tunnel/meta.go` +32、`internal/bff/tunnel.go` +24/−2、`internal/core/nodehub/tunnel_stream.go` +6/−3、`internal/agentcore/tunnel_stream.go` +4/−1、`internal/core/nodehub/tunnel_conn.go` ±1（调用点） | `internal/tunnel/meta_test.go`（边界 + `IdleWindow`）、`internal/bff/tunnel_idle_test.go`（meta 取值）、`internal/core/nodehub/tunnel_idle_test.go`、`internal/agentcore/tunnel_idle_test.go`（覆盖值内不出现 `idle_timeout`，无覆盖仍按默认） |
| X6（dockerctl 审查员的跨切片请求，阶段 B 后追加） | 已修复 | `docker_stats_cache.go`：`dockerStatsBatchCacheMax = 64`、`storeStatsBatchLocked`（插入前清掉已过 10s TTL 的条目，仍超限则丢最旧）；命中判定未改 | `TestStatsBatchCacheIsBounded`（TTL 命中不变；74 个不同 id 集合后条目数恒 ≤ 64；TTL 过后再插入只剩 1 条） |
| AG-12 | 不成立 | — | — |
| AG-13 | 暂缓 | — | — |
| AG-2 / AG-8 / AG-9 / AG-10 / AG-11 | 派给 backup-glue / panel / host | — | — |

### 6.2 与批准范围的偏差（均已核对影响）

1. **`internal/core/nodehub/tunnel_conn.go:201` 一行调用点**不在批准的四个文件里，但"面板侧 `newTunnelStream` 用 meta 的值"必须改签名，调用点无法回避：`newTunnelStream(c, ctx, id, meta)`。
2. **bff 封顶**：`tunnelIdleOverride` = `pr.Timeout + 30s`，超过 4 小时封顶到 `tunnel.MaxIdleTimeout`，否则 >4h 的预算会让 agent 的元数据校验拒绝整条 REQUEST。现有调用最大 40m30s，取值不变。
3. **AG-4 的构造函数用可变参数** `newIdemCapture(base ...http.ResponseWriter)`：只有 `api_files_write.go:207` 传 `w`；另外三个调用点（`api_database_write.go:54`、`api_cron_write.go:46`、`api_docker_compose.go:206`）保持 `newIdemCapture()`（base 为 nil，`Unwrap` 返回 nil，`ResponseController` 报 unsupported），行为与今天一致。
4. **两个文件到 400 行预算**：`idemCapture` 整块移到新文件 `api_idem_capture.go`；compose 成员动作与预算 helper 移到 `docker_tool_helpers.go`（`docker_tool.go` 仍为 400 行）。

### 6.3 行为说明与风险

- **BG-2 风险**：idle 窗口从固定 2 分钟变为"调用预算 + 30s（封顶 4h）"后，卡死（不响应也不断连）的 agent 会占用一个 stream 槽位直到调用预算结束，而不是 2 分钟后释放。16 条 stream 上限、4 小时总时长、8 GiB/stream 上限不变。
- **CP-5 响应形状**：`compose.up` 回退返回 `DockerComposeSaveResult`（`started: true` + `output`），与 `apply` 相同；前端 `composeAction` 按 `DockerComposeResult` 读 `started.length`，回退时提示"共变更 0 个成员"。建议 web-compose 跟进（不属本切片）。
- **AG-6**：`refresh` 只接受缺省与 `1`，其它值 422（按批准）；后端未实现 `StatsNow` 时回退到缓存读。前端刷新按钮需带 `refresh=1`（web-containers）。
- **AG-7**：总预算 60 分钟（`asyncTransferTimeout`），到点置 `Failed`（文案含预算）并释放槽位；操作员取消仍优先；同步 pull 的 2 分钟预算未动。
- **AG-4**：capture 暴露 `Unwrap` 后，`ResponseController` 的所有方法都能到达真实 writer；`runWrite` 下的处理器只写一个缓冲的 JSON 信封、不 Flush。

### 6.4 验证（真实退出码）

| 命令（均加 `flock /root/work/docker-audit-worktrees/.heavy.lock`） | 退出码 |
|---|---|
| `gofmt -l internal/agentcore internal/tunnel internal/bff internal/core/nodehub pkg/protocol pkg/agentapi` | 0（无输出） |
| `go vet ./internal/agentcore ./pkg/protocol ./pkg/agentapi ./internal/tunnel ./internal/bff ./internal/core/nodehub` | 0 |
| `go test ./internal/agentcore ./pkg/protocol ./pkg/agentapi ./internal/tunnel ./internal/bff ./internal/core/nodehub -count=1` | 0（见下方说明） |
| `go build ./...` | 0 |
| `go run ./internal/tools/lintarch` | 0（0 violations） |
| 追加 X6 后：`gofmt -l internal/agentcore` | 0（无输出） |
| 追加 X6 后：`go vet ./internal/agentcore` | 0 |
| 追加 X6 后：`go test ./internal/agentcore -count=1` | 0 |

说明：第一次合并测试运行时 `internal/agentcore` 的 `TestPTYCreatesDirectoriesAndFiles`（`terminal_root_test.go`，真实 PTY + root shell）失败一次
（`root shell did not report uid 0: "SAOPUID_OK\r\n\x1b[?2004hsh-5.2# "`）。该文件与终端代码本阶段未改动，失败是输出分帧时序问题（`id -u` 的 "0" 行被前一个 `waitTermOutput` 读走）；
单独重跑 10 次全部通过，随后重跑整组六个包退出码 0。前端未改动，未跑 web 检查。

### 6.5 改动文件清单（`git diff --numstat`，新文件为行数）

下表是相对基线快照 `d83f28f` 的阶段 B 改动（队长已在 `a3cbb85` 提交）；最后的 X6 两行是相对 `a3cbb85` 的追加改动，尚未提交。

| 文件 | +/− |
|---|---|
| `internal/agentcore/api_docker.go` | +3 −3 |
| `internal/agentcore/api_docker_approval_test.go` | +1 |
| `internal/agentcore/api_docker_create.go` | +4 |
| `internal/agentcore/api_docker_stats_batch.go` | +63 |
| `internal/agentcore/api_docker_stats_batch_test.go` | +73 |
| `internal/agentcore/api_files_write.go` | +3 −1 |
| `internal/agentcore/api_idem.go` | +1 −59 |
| `internal/agentcore/api_write_deadline.go` | +5 |
| `internal/agentcore/docker_pull.go` | +31 −4 |
| `internal/agentcore/docker_pull_test.go` | +30 |
| `internal/agentcore/docker_push.go` | +13 −4 |
| `internal/agentcore/docker_stats_cache.go` | +17 |
| `internal/agentcore/docker_tool.go` | +4 −4 |
| `internal/agentcore/docker_tool_test.go` | +149 |
| `internal/agentcore/tunnel_stream.go` | +4 −1 |
| `internal/bff/tunnel.go` | +24 −2 |
| `internal/core/nodehub/tunnel_conn.go` | +1 −1 |
| `internal/core/nodehub/tunnel_stream.go` | +6 −3 |
| `internal/tunnel/meta.go` | +32 |
| `internal/agentcore/api_idem_capture.go`（新） | 87 |
| `internal/agentcore/api_idem_capture_test.go`（新） | 76 |
| `internal/agentcore/api_write_deadline_test.go`（新） | 124 |
| `internal/agentcore/docker_push_test.go`（新） | 78 |
| `internal/agentcore/docker_tool_helpers.go`（新） | 41 |
| `internal/agentcore/tunnel_idle_test.go`（新） | 49 |
| `internal/bff/tunnel_idle_test.go`（新） | 47 |
| `internal/core/nodehub/tunnel_idle_test.go`（新） | 90 |
| `internal/tunnel/meta_test.go`（新） | 74 |

| 追加 X6：`internal/agentcore/docker_stats_cache.go` | +28 −2 |
| 追加 X6：`internal/agentcore/api_docker_stats_batch_test.go` | +55 |

阶段 A 的临时测试（`zz_audit_agentcore_tmp*_test.go`，agentcore 与 internal/api 各两个）已全部删除。

# Docker 审查报告 — 切片 `dockerctl`（阶段 A + 阶段 B）

日期：2026-12-13 · 审查员：`audit-dockerctl` · 工作树：`/root/work/docker-audit-worktrees/dockerctl`（分支 `audit/dockerctl`）

> **阶段 B 已完成**（队长 14:46Z 批准）。批准范围：DC-1…DC-11、DC-13、DC-14、DC-16；DC-12 只改注释；DC-15 / DC-17 / DC-18 不做（见第 6 节）。结果与验证见**第 6 节**。

## 1. 范围与方法

- **范围**：`internal/dockerctl/*.go` 全部 51 个文件（30 个源文件 + 21 个测试文件，约 10 071 行，其中源码约 5 300 行）。全部逐行读完，没有抽样。
- **顺着数据流读到相邻层**（只读，不改）：`pkg/protocol/docker*.go`（请求/响应形状、错误码、动作常量）、`internal/agentcore/docker_*.go` + `api_docker*.go`（v1 路由、`dockerActionContext`、`pullManager`、stats 缓存、SSE 日志泵）、`internal/api/nodes_docker*.go` / `nodes_compose.go`（面板预算表）、`web/src/api/docker.ts` 与 `web/src/views/docker/**`（`usePagedList`、创建表单端口提示、inspect 端口兜底、日志游标去重）。
- **验证方式**：
  1. 代码路径推导（每条都给出精确 `file:line`）。
  2. 在本工作树写了临时探针 `internal/dockerctl/zz_audit_probe_test.go`（14 个 `TestAudit*`），用 `httptest` 假守护进程 + 临时目录实测。**这些测试按设计是失败的**（它们断言的是"期望行为"，用来证明当前行为不满足），所以在删除它之前 `go test ./internal/dockerctl` 是红的。**阶段 B 已删除该文件**，每个发现改由并入 `*_test.go` 的正式回归测试覆盖（见第 6 节）。
  3. 只读 `docker` 命令：未使用（本机无容器，且需要的都是写操作）。涉及真实 Engine 响应形状的结论见第 5 节"未能验证项"。
- **未做任何修改**：除新增的探针测试和本报告外，工作树没有任何产品代码改动（`git status` 只有这两个文件）。

## 2. 发现表

| ID | 严重度 | 位置 | 问题 | 证据 | 修复方案 | 回归测试 |
|---|---|---|---|---|---|---|
| DC-1 | high | `images.go:142`、`images_extra.go:130`（`io.LimitReader(resp.Body, 16<<20)`） | pull/push 的进度流被硬性截断在 16 MiB。守护进程每下载约 32 KiB 就写一行进度 JSON（约 110 B），所以累计下载约 4.5 GiB（慢链路下读更小、写得更多，几百 MiB 即可）就会撞上限；之后 `json.Decoder` 拿到截断的流，返回 `docker_error`「Docker 拉取响应无法解析」，拉取被中止，镜像停在半拉状态。 | 临时测试：假守护进程写 17 MiB 进度行 + 最后一行 `Status: Downloaded newer image …`，`Pull()` 返回 `code=docker_error`「Docker 拉取响应无法解析」，最后一行的 `aux.ID` 永远读不到。 | 去掉这两个 `LimitReader`（循环每次只解码一条消息并丢弃，内存本来就由单行 JSON 界定）；若要保留上限，改成计数 reader，超限时返回 `docker_error`「镜像拉取进度流过大」而不是伪装成解析失败。 | `internal/dockerctl/zz_audit_probe_test.go` 的 `TestAuditPullStreamCap` 改成正式测试：>16 MiB 进度流后必须读到最终状态行且 `err == nil`。 |
| DC-2 | high | `errors.go:45-84`（`Timeout` 无 `DockerActionComposeRemove` 分支 → 落 20 s 默认）；`internal/agentcore/api_docker_compose_remove.go:58-70`；`internal/api/nodes_compose.go:76`（面板 125 s） | `compose.remove` 是破坏性动作（`docker compose down --remove-orphans [--volumes]`），但 agent 侧预算只有 20 s，而面板等 125 s。20 s 到点后 `runIn` 的 `exec.CommandContext` 直接杀掉 CLI，项目停在"部分容器已停/已删、部分还在"的状态，接口回 `docker_error`。任何 `stop_grace_period` 较长或服务较多的项目都会踩到。 | 代码路径：`dockerActionContext` → `Timeout("compose.remove")` = 20 s（`errors.go:82`）；`runIn` 用 `exec.CommandContext(runCtx, …)`（`docker_compose_store.go:221-243`）；面板 `agentComposeWriteTimeout = Timeout(ComposeUp)+5s = 125s` 证明意图是长预算。 | `errors.go` 增加 `case protocol.DockerActionComposeRemove: return 2 * time.Minute`（与 up/down 对齐）；跨切片：让 `nodes_compose.go:169` 的 remove 路由用 `dockerctl.Timeout(DockerActionComposeRemove)+margin`，否则面板会先 504。 | `errors_test.go`（新增）：表驱动断言 `Timeout(ComposeRemove) >= 2*time.Minute` 且 ≤ 面板预算。 |
| DC-3 | medium | `errors.go:82-83`（默认 20 s）；`containers.go:230`（`Lifecycle` 不带 `t`）；`internal/api/nodes_docker.go:230`（面板 25 s） | start/stop/restart 没有自己的预算，落到 20 s 默认；而 `POST /containers/{id}/stop` 不带 `t` 时守护进程按容器自己的 `StopTimeout`（compose `stop_grace_period`、`--stop-timeout`）等待。grace > ~20 s 的容器，stop/restart 必然回 `docker_timeout`，而守护进程随后照样把它停掉——面板报错、实际成功。 | 代码路径 + Docker 语义（无 `t` → 容器 `StopTimeout`，默认 10 s）。本机无容器，未做实测（见第 5 节）。 | `errors.go` 显式给出 `start=30s / stop=60s / restart=90s`；`Lifecycle` 仍不传 `t`（保留容器自己的 grace，避免提前 SIGKILL 丢数据）。面板预算已按 `dockerctl.Timeout(verb)+5s` 推导，会自动跟随。 | `errors_test.go`：断言三个动作的预算 ≥ 30/60/90 s。 |
| DC-4 | medium | `containers_create.go:71`（notFound 传 `CodeDockerContainerNotFound`）；`client.go:249-284`（404 不保留 daemon detail） | 旧审计 D9 **仍然成立**：`POST /containers/create` 遇到镜像不存在时守护进程回 404 `{"message":"No such image: x"}`，被映射成 `docker_container_not_found`「Docker 对象不存在」，daemon 的原因整条被丢掉。操作员看到"容器不存在"，既不知道是镜像写错了，也看不到是哪个引用。 | 临时测试：假守护进程 404 + `No such image: nginx:typo` → `code=docker_container_not_found`、消息 `Docker 对象不存在`（无 `No such image`）。 | `/containers/create` 改用 `doKeepDetail(..., true)`，并按 detail 选码：含 `No such image` → `docker_image_not_found`；含 `network` → `docker_network_not_found`；其余保持 `docker_container_not_found`。 | 两个测试：镜像缺失 → `docker_image_not_found` 且消息含 `No such image: nginx:typo`；网络缺失 → `docker_network_not_found`。 |
| DC-5 | medium | `containers_create.go:92-104`（`if port.HostPort > 0` 才写 `PortBindings`）；`ports.go:18-19`；`web/src/views/docker/components/SingleContainerForm.vue:192` | 只写容器端口的映射（`80`、`80/udp`——创建表单提示里明确列出的第三种写法）只进 `ExposedPorts`，不进 `PortBindings`，守护进程因此**不会**发布到宿主端口。`ports.go` 的注释写着"空宿主端口 = 让 Docker 挑"，实现却做不到；`docker run -p 80` 的等价写法是 `{"HostIp":"","HostPort":""}`。结果是静默失败：容器起来了，没有宿主端口。 | 临时测试：`containerCreateBody` 对 `ContainerPort:80` 产出 `ExposedPorts{80/tcp}` + `PortBindings{}`。 | `HostPort == 0` 时也追加一条 `{"HostIp": port.HostIP, "HostPort": ""}` 绑定。 | `create_limits_test.go` 追加：`HostPort==0` 的端口在 `PortBindings["80/tcp"][0].HostPort == ""`。 |
| DC-6 | medium | `logs_stream.go:315-324`（`emit` 在缓冲为空时直接 return） | 实时日志流**丢弃所有空行**：`feed` 遇到 `\n` 调 `emit`，而 `emit` 在 `len(buf)==0 && !over` 时不产生任何行。`a\n\nb\n` 只得到 `a`、`b`。JSON 尾部视图（`Logs`）保留空行，所以同一容器两种视图内容不一致；堆栈之间的空行、脚本的空输出都会消失。 | 临时测试（直接喂 `logLineBuffer` 与经假守护进程的 `LogsStream` 两条路径）：`lines=["a" "b"]`，期望 3 行。 | `feed` 里消费到换行时必须无条件产出一行：给 `emit` 加一个 `force bool`（或在 `logLineBuffer` 加 `ready [2]bool`），`flush()` 仍只在缓冲非空时产出。 | `logs_stream_test.go`：`a\n\nb\n` → 3 行且第二行为 `""`。 |
| DC-7 | medium | `user_create.go:205-211`（回滚用同一个 `ctx`，且 `_ =` 丢弃结果） | 启动失败后的回滚用**同一个** context，且错误被丢弃。当启动是因为预算到期/面板断开而失败时，回滚的 `DELETE` 根本发不出去，容器成为占名孤儿；而返回给用户的文案仍然写着"已回滚"。回滚也不带 `v=1`，镜像声明的匿名卷会留下。 | 临时测试：ctx 100 ms、start 慢 300 ms → `code=docker_timeout`，消息含"已回滚"，但假守护进程**没有收到任何 DELETE**。 | 回滚用 `context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)`；回滚失败时把结果写进消息（"已创建但启动失败，且回滚失败，请手动删除 <id>"），并把容器 ID 放进 `DockerCreateResult`；回滚带 `v=1`。 | `user_create_test.go`：预算到期后必须发出 DELETE；回滚失败时消息不得含"已回滚"。 |
| DC-8 | medium | `user_create_binds.go:155-188`（`materializeBinds`）、`268-286`（`ensureBindDir`）、`290-306`（`verifyResolvedBind`） | 相对挂载先 `MkdirAll` 再做符号链接校验：中间路径组件若是符号链接，目录会先被创建在 root 之外，然后请求才被拒绝（拒绝是对的，副作用已经发生）。原语 = "以 root 身份在任意路径创建 0755 空目录"。前提是 bind root 内已有符号链接——任何已经拿到该目录 rw 挂载的容器，或对面板 data 树有写权限的人都能种。 | 临时测试：root 内 `link -> /tmp/outside`，请求 `link/planted:/data` → 返回 `越出 bind_root`（正确），但 `/tmp/outside/planted` 已被创建。 | `ensureBindDir` 之前先 `resolveExistingPrefix(target)`，要求解析后的前缀仍在解析后的 root 内且不在 `/var/run /proc /sys /dev`；`verifyResolvedBind` 保留为第二道。 | `user_create_binds_test.go`：同样的场景断言 root 之外**没有**被创建目录。 |
| DC-9 | medium | `images_extra.go:276-301`（`parseLoadStream` 对任何 decode 错误都 `break`） | `LoadImage` 把截断的守护进程流当成功：只有 `io.EOF` 才是正常结束，`context deadline exceeded`、连接中断、半条 JSON 全部 `break` 后返回 `nil`，并把已解析到的镜像名当作"已导入"。5 分钟预算到点的镜像导入会回 200，而镜像其实没导完。 | 临时测试：一条合法 `Loaded image: app:1.0` + 半条 JSON → `err=nil`、`loaded=[app:1.0]`。 | 只在 `errors.Is(err, io.EOF)` 时 `break`，其余走 `pullStreamError(ctx)` 同样的映射（超时 / 取消 / 解析失败）。 | `images_extra_test.go`：截断流必须返回带码错误。 |
| DC-10 | low | `normalize.go:241-266`（`usedFields`）；`pkg/protocol/docker.go:102`、`:146` | 关闭词表漏了两个请求字段：`env` 和 `timestamps` 不在 `usedFields` 里，所以任何动作带上它们都不会 422（`{"action":"ps","env":"A=1"}`、`{"action":"status","timestamps":true}` 都被接受）。词表控制对 35 个字段里的 2 个失效。 | 临时测试：`ps+env`、`ps+timestamps`、`images+env`、`status+env` 全部 `err=nil`；对照组 `ps+id` 正确 422。 | `usedFields` 增加 `"env": req.Env != ""` 与 `"timestamps": req.Timestamps`。 | `normalize` 测试：四个组合都必须是 `docker_request_invalid`。 |
| DC-11 | low | `storage.go:145-161`（`pageVolumes`）；对照 `pages.go:126-139`（`paginate`） | 旧审计 D16 **仍然成立**：带 `limit` 时 `Count` 是当前页长度，其它列表（容器/镜像/网络）的 `Count` 都是过滤后的总数。当前前端读的是 `total`（`DockerVolumesTab.vue:52`），所以现网 UI 无影响，但 API 字段语义在四类列表间不一致。 | 临时测试：10 行 `limit=4` → `Count=4, Total=10`；同一批数据走 `paginate` → `total=10`。 | `out.Count = len(rows)`（与 `Total` 相同）。 | `storage_test.go`：`limit=4, offset=0` 时 `Count == Total == 10`。 |
| DC-12 | low | `storage.go:202-203`、`volumes_inspect.go:16-33` | 存储卷 404 回 `docker_container_not_found`；`volumes_inspect.go` 的注释承诺 `docker_volume_not_found`，而协议里根本没有这个码。卷不存在时用户看到的是"Docker 对象不存在"。 | 临时测试：`RemoveVolume` / `InspectVolume` 的 404 → `docker_container_not_found`。 | 跨切片：协议加 `CodeDockerVolumeNotFound` 并在这两处使用；在此之前至少把注释改成实际返回的码。 | 404 → `docker_volume_not_found`（协议加码后）。 |
| DC-13 | low | `stats_batch.go:35-36`、`63-71`、`81-89` | 批量预算（8 s）没有约束在途采样：`sample` 的 ctx 派生自**父** ctx 而不是 `batchCtx`，所以预算到点后已发出的采样还能再跑 3 s；而且调度循环会给**每个**剩余容器各追加一条无名错误 `batch: context deadline exceeded`（最多 60 条），与文件头"失败按名字上报"的说法不符。 | 临时测试：20 个容器、每次采样 3.5 s → 耗时 9.0 s，12 条无名错误 + 8 条具名超时。 | `sample` 用 `context.WithTimeout(batch, statsSampleBudget)`；调度循环在 `batchCtx.Done()` 时追加**一条**错误并 `break`。 | `stats_batch_test.go`：慢采样下总耗时 ≤ 8 s + ε，且无名错误 ≤ 1 条。 |
| DC-14 | low | `status.go:29-33`（只数 `running`）；`pages.go:36-45`（running/restarting/paused）；`compose.go:45`、`:137-142`（running/paused） | "运行中"有三套定义：总览卡只数 `running`，列表筛选把 `restarting`/`paused` 也算运行中，compose 把 `paused` 算运行中。同一时刻总览写"运行中 3"、点筛选却出 5 行。 | 代码路径（三个函数的字面量不同）。 | 抽一个 `containerIsRunning(state)` 供三处使用（`restarting`/`paused` 归运行中）。 | `pagination_test.go` + `dockerctl_test.go`：paused 容器在总览计数与列表筛选里一致。 |
| DC-15 | low | `info.go:79-105` | `EngineInfo` 的卷/网络计数用**外层** ctx，且任何失败都静默返回 0；`/system/df` 有 `SystemDFError`，这两个计数没有。守护进程慢时总览卡显示"0 个存储卷 / 0 个网络"，与真的 0 个无法区分；最坏情况 `EngineInfo` 会跑 8+20+20+5 s。 | 代码路径：`countVolumes(ctx)`/`countNetworks(ctx)` 收到的是 `ctx` 而不是 `infoCtx`，错误分支 `return 0`。 | 两个计数改用 `infoCtx`；跨切片：协议给 `Volumes/Networks` 配 `*_error` 字段（照 `SystemDFError`）。 | 假守护进程让 `/volumes` 500 → `SystemDFError` 风格的错误字段非空且计数不被当作 0 展示（协议加字段后）。 |
| DC-16 | low | `containers.go:168-208`（`projectInspect` 不填 `Ports`）；`web/src/views/docker/components/ContainerInspectModal.vue:107` | 旧审计 D12 **仍然成立**：inspect 投影没有端口，`GET /v1/containers/{id}` 的 `ports` 永远是空；前端用列表行的端口兜底，所以现网 UI 正常，但详情不自洽，其他调用方拿不到端口。 | 代码路径 + 前端兜底行。 | `dockerInspect` 增加 `NetworkSettings.Ports`（`map[string][]{HostIp,HostPort}`），`projectInspect` 投影成 `DockerPort`（按 IP/宿主端口排序）。 | `dockerctl_test.go`：inspect 返回的 `Ports` 与列表一致。 |
| DC-17 | medium | `compose.go:96-104`（`findComposeProject` 只认标签）；`web/src/views/docker/components/ComposeDetail.vue:67` | 旧审计 D14 **仍然成立**：标签级 `compose.up` 只能启动"已经有容器"的项目；面板存了文件但还没有容器的项目（"仅保存"或容器被删）点"启动项目（up）"必然回 `docker_compose_not_found`「未找到该 Compose 项目」，而按钮仍然显示（`ComposeDetail` 只按 `applyBusy` 禁用）。用户必须改用"应用"。 | 代码路径：`ComposeAction` → `ComposeProjects`（只由容器标签聚合）→ `findComposeProject` 为 nil → 404；UI 按钮无 `containers.length` 条件。 | 跨切片（首选）：`containers.length === 0` 时不显示 up/down，只留"应用"；或 agent 把 up 路由到存储文件。本切片最小改动：把错误文案改成"该项目还没有容器，请用『应用』启动存储的 compose 文件"。 | `compose` 测试：空项目 up 的错误码不变但文案指向 apply。 |
| DC-18 | low | `normalize.go:99-104`（`stats` 与 inspect/start/stop/restart 共用只允许 `id` 的分支）；`internal/agentcore/docker_stats_cache.go:117-137`；`web/src/views/docker/components/ContainerStatsModal.vue:68` | 旧审计 D15 **仍然成立**：`cachedStats` 缓存 60 s 且没有绕过开关，弹窗的"刷新"按钮在 60 s 内只是重放同一份 `read_at`。`normalize` 不允许 `stats` 带 `force`，所以链路里没有地方能表达"强制刷新"。 | 代码路径 + 前端按钮仍在（`:68`，`@click="load"`）。 | 跨切片：`stats` 动作允许 `force`（本切片 `normalize.go` 单独给 `DockerActionStats` 一个 `onlyEmptyExcept(req,"id","force")` 分支），agent `cachedStats(ctx,id,force)`，v1 路由读 `?refresh=1`，前端刷新按钮带上。 | `normalize` 测试：`{action:stats,id:x,force:true}` 通过；agent 侧缓存测试：force 时重新采样。 |

## 3. 跨切片请求

| # | 目标切片 | 文件 | 精确改动 | 理由 |
|---|---|---|---|---|
| X1 | compose | `internal/api/nodes_compose.go:165-171` | remove 路由的 `timeout` 改成 `dockerctl.Timeout(protocol.DockerActionComposeRemove) + dockerAgentWriteMargin` | 配合 DC-2；否则 agent 侧调到 2 分钟后面板仍会在 125 s 先 504。 |
| X2 | compose / web-compose | `web/src/views/docker/components/ComposeDetail.vue:67` 或 agent 的 up 路由 | `project.containers.length === 0` 时不渲染 up/down（或把 up 落到存储文件的 CLI） | DC-17：按钮当前必然失败。 |
| X3 | agentcore / panel | `pkg/protocol/docker.go` 错误码表 + `internal/agentcore/docker_stats_cache.go` + `internal/agentcore/api_docker.go` + `web/src/views/docker/components/ContainerStatsModal.vue` | 加 `CodeDockerVolumeNotFound`（DC-12）；给 `stats` 加 `force/refresh` 通路（DC-18） | 两处都卡在协议/agent，本切片只能改 normalize。 |
| X4 | agentcore | `internal/agentcore/docker_pull.go:69`、`docker_push.go` | 异步 pull/push 仍无总超时（旧审计 D11 未修）：建议加一个可配置的总预算（例如 30 min）并在超时后释放槽位 | 与 DC-1 同源：拉取链路目前既没有总预算，进度流又有 16 MiB 上限。 |
| X5 | web / panel | `web/src/api/docker.ts`（仅 1356、2107 两处带 `Idempotency-Key`）、`internal/api/nodes_docker.go` | 旧审计 D13 未修：create/rm/compose.remove 等破坏性写仍无幂等键 | DC-2/DC-3 的超时会让"重试"变成第二次执行。 |
| X6 | agentcore | `internal/agentcore/docker_stats_cache.go:47-78` | `d.batches` 以 id 集合为键且无上限；每次新键都要真实采样，但键集合可由客户端枚举（每键最多 64 个样本） | 内存上界建议加 LRU 或按 `all` 之外的固定键集限制。 |

## 4. 已验证为已修复 / 不成立的旧发现（2026-12-09）

| 旧 ID | 结论 | 依据 |
|---|---|---|
| D2（compose 写 5 s 超时） | 已修复 | 面板 `agentComposeWriteTimeout = Timeout(ComposeUp)+5s = 125s`（`nodes_compose.go:76`）；agent `compose.save/apply/up/down = 2 min`、`pull/rebuild = 6 min`（`errors.go:47-55`）。**但 `compose.remove` 仍是 20 s → DC-2。** |
| D3（镜像 save/remove/prune 预算） | 已修复 | `errors.go:58-65` 给出 save/load 5 min、remove/prune 90 s；面板从 `dockerctl.Timeout(...)+5s` 推导（`nodes_docker_exports.go:46`、`nodes_docker_images.go:70-72`）。 |
| D4（长日志保留错的一端） | 已修复 | `logs.go:134-155` 的 `rollingTail` 保留最新字节并置 `truncated`，`trimPartialHeadLine` 去掉头部半行；旧实现 `readCapped`（`client.go:221`）现已无人调用。现有 `TestLogsAreCappedAt512KiB` 覆盖。 |
| D6（端口冲突回通用 502、丢 daemon 原因） | 已修复 | `client.go:254-256` + `dockerConflictDetail`（`client.go:290-304`）把 500 + 冲突短语映射成 `docker_conflict` 并保留 daemon 原文；`CreateUserContainer` 用 `%w` 包装，`CodeOf` 经 `errors.As` 仍能取到码。 |
| D8（创建网络后列表不刷新） | 已修复 | `CreateNetwork`（`storage.go:240`）、`RemoveNetwork`（`:286`）、`PruneNetworks`（`prune_objects.go:119`）都调 `invalidateNetworkCache()`。 |
| D17（前端不分页） | 已修复 | `web/src/api/docker.ts:703` 的 `queryFilter` 转发 `limit/offset`，`usePagedList` 用 `total/has_more` 渲染。 |
| D18（卸载默认删数据目录） | 已修复 | `KeepData` 已是 `*bool`（`pkg/protocol/docker.go:160`），`dockerUninstallKeepData` 区分"未填"与 false。 |
| D19（创建无法接网络/限额） | 已修复 | `normalize_create_limits.go` + `protocol.DockerCreateSpec` 的 `network/memory_bytes/nano_cpus`；`requireNetwork` 在 create 前核对驱动。 |
| D9 / D12 / D14 / D15 / D16 | **仍然成立** | 分别对应 DC-4 / DC-16 / DC-17 / DC-18 / DC-11。 |
| D11 / D13 | 仍然成立（不在本切片） | 见跨切片 X4 / X5。 |
| D1 / D5 / D7 / D10 | 未复核 | 不在本切片范围（policy 门、compose 策略、读 RBAC、save-only）。 |

## 5. 未能验证项

1. **真实 Engine 的 404/500 响应体**：本机无容器，且 `docker create/pull/run` 属禁止的写操作，所以 DC-4（`No such image`）、DC-5（空 `HostPort` 绑定是否真的分配随机端口）、DC-3（`StopTimeout` 生效）只验证了**本切片的映射/构造逻辑**（httptest 假守护进程），守护进程侧行为依据 Docker 文档语义。建议阶段 B 集成时用一次性容器实测一次。
2. **DC-1 的 16 MiB 阈值**：用假守护进程精确复现了截断，但"多少 GiB 的真实镜像会写出 16 MiB 进度"是按 32 KiB/行估算的（≈4.5 GiB），没有真实大镜像拉取佐证（pull 被禁止）。
3. **DC-2 / DC-3 的真实耗时**：`docker compose down` 与带长 `stop_grace_period` 的 stop 需要真实项目才能计时；本报告只证明预算常量与调用路径不匹配。
4. **`zz_audit_probe_test.go` 是阶段 A 的临时产物**：它按设计失败，删除前会让 `go test ./internal/dockerctl` 变红。阶段 B 开始时我会把它改写成正式回归测试或删除。
5. **`normalize_compose_test.go` 在基线就不是 gofmt 干净的**（`gofmt -l` 会列出它）；我没有动它（不属于本次改动）。若批准，阶段 B 可以顺手 `gofmt -w` 这一个文件。
6. **`readCapped`（`client.go:221`）与 `demuxDockerLogs`（`logs.go:170`）已无人调用**：只是死代码，不作为发现列出；阶段 B 若改到相关文件可以一并清理，否则不动。

## 6. 阶段 B：修复结果

### 6.1 每条发现的状态

| ID | 状态 | 改动（文件 · 要点） | 回归测试（修复前失败 → 修复后通过） |
|---|---|---|---|
| DC-1 | **已修复** | `images.go`（pull 去掉 `io.LimitReader(…, 16<<20)`）、`images_extra.go`（push 同上；load 流的同类上限一并去掉） | `images_stream_test.go`：`TestPullReadsProgressStreamPastSixteenMiB`、`TestPushReadsProgressStreamPastSixteenMiB` |
| DC-2 | **已修复** | `errors.go`：`Timeout` 新增 `DockerActionComposeRemove = 2 min` | `errors_test.go`：`TestTimeoutBudgetsForSlowDaemonActions` |
| DC-3 | **已修复** | `errors.go`：`start=30s / stop=60s / restart=90s`；`Lifecycle` 仍不传 `t`。**60s 是上限不是延迟：grace 超过 60s 的容器仍会 `docker_timeout`（守护进程随后照样停掉）** | `errors_test.go`（同上） |
| DC-4 | **已修复** | `client.go`（`doKeepDetail` 拆出 `doWith(notFoundFor func(detail) string)`）、`containers_create.go`（create 改用 `doWith` + `createNotFound`，`keepDetail=true`） | `create_limits_test.go`：`TestCreateMissingImageKeepsDaemonReason`、`TestCreateMissingNetworkIsNetworkNotFound` |
| DC-5 | **已修复** | `containers_create.go`：新增 `portExposure`，`HostPort==0` 也发一条 `{"HostIp":"","HostPort":""}` 绑定 | `create_limits_test.go`：`TestCreateBodyPublishesContainerOnlyPort` |
| DC-6 | **已修复** | `logs_stream.go`：`emit(idx, newline bool)`，`feed` 消费到换行时无条件产出一行，`flush` 仍只在缓冲非空时产出 | `logs_stream_test.go`：`TestLogsStreamKeepsEmptyLines` |
| DC-7 | **已修复** | `user_create.go`：回滚用 `context.WithoutCancel(ctx)+10s` 独立预算；回滚失败时消息改为"已创建但启动失败，且回滚失败（请手动删除 <id>）"；`containers_create.go` 新增 `removeCreatedContainer`（`force=1&v=1`，匿名卷一起清） | `user_create_test.go`：`TestCreateRollbackRunsOnItsOwnBudget`、`TestCreateRollbackFailureIsReported` |
| DC-8 | **已修复** | `user_create_binds.go`：新增 `checkBindTargetPrefix`，在 `ensureBindDir` 之前解析已存在前缀并要求其留在解析后的 root 内且不在 `/var/run /proc /sys /dev` | `user_create_binds_test.go`：`TestRelativeBindThroughSymlinkPlantsNothingOutsideRoot` |
| DC-9 | **已修复** | `images_extra.go`：`parseLoadStream(ctx, body)` 只在 `io.EOF` 时结束，其余走新增的 `loadStreamError(ctx)`（取消 / 超时 / 解析失败三种码） | `images_stream_test.go`：`TestLoadImageRejectsTruncatedStream` |
| DC-10 | **已修复** | `normalize.go`：`usedFields` 增加 `"env"` 与 `"timestamps"` | `normalize_vocab_test.go`：`TestClosedVocabularyRejectsEnvAndTimestamps`（拒绝）+ `TestClosedVocabularyKeepsLegalEnvAndTimestamps`（`logs`+timestamps、`compose.save`+env 仍合法） |
| DC-11 | **已修复** | `storage.go`：`pageVolumes` 不再把 `Count` 改成页长 | `storage_test.go`：`TestPageVolumesCountIsTheTotal`；**同时更新了既有 `TestListVolumesFiltersAndPages`**（它原本断言 `Count==2`，即把缺陷写进了测试） |
| DC-12 | **已修复（仅注释）** | `volumes_inspect.go`、`storage.go` 的注释改为实际返回的 `docker_container_not_found`；**未新增协议错误码** | 无（纯注释改动，不存在"修复前失败"的测试；按批准不做协议改动） |
| DC-13 | **已修复** | `stats_batch.go`：`sample(batch, ref)` 的预算派生自 `batchCtx`；调度循环在预算到期时追加**一条** `batch:` 错误并 `break dispatch` | `stats_batch_test.go`：`TestStatsBatchBudgetBoundsInFlightSamples`（实测 9.51s/8 条无名错误 → 8.0s/1 条） |
| DC-14 | **已修复** | `pages.go` 新增 `containerIsRunning(state)`，`containerMatchesState` 与 `status.go` 的总览计数共用；`compose.go` 的成员计数未动 | `pagination_test.go`：`TestStatusAndListAgreeOnRunningContainers`（修复前 overview=1 / list=3） |
| DC-15 | **未修复（队长决定）** | 需要协议字段与产品语义（`*_error` 字段），列为遗留 | — |
| DC-16 | **已修复** | `containers.go`：`dockerInspect` 增加 `NetworkSettings.Ports`，新增 `projectInspectPorts` / `splitPortKey`（按私有端口/协议/IP/宿主端口排序，与列表投影同形；无绑定的键按 `public_port=0` 输出） | `containers_inspect_test.go`：`TestInspectProjectsPublishedPorts` |
| DC-17 | **未修复（由其他切片修复）** | agentcore 侧让零容器存量项目的 up 回退到 Apply；web-compose 侧隐藏按钮 | — |
| DC-18 | **未修复（交 agentcore 切片）** | 路由 / 缓存 / 协议都在 agentcore 与 panel 手里；本切片未改 `normalize` | — |

### 6.2 改动文件清单（`internal/dockerctl/**` 之外未改任何文件）

`git diff --stat`：**22 个已跟踪文件，+496 −35**；另有 4 个新增测试文件与本报告。

| 文件 | 性质 | 变化 |
|---|---|---|
| `errors.go` | 产品 | +16（compose.remove / start / stop / restart 四个预算） |
| `client.go` | 产品 | +12 −2（`doWith(notFoundFor func(detail) string)`；原 `do` / `doKeepDetail` 行为不变） |
| `containers_create.go` | 产品 | +48 −3（`createNotFound`、`portExposure`、`removeCreatedContainer` / `removeContainer`） |
| `containers.go` | 产品 | +59（inspect 端口投影 `projectInspectPorts` / `splitPortKey`） |
| `images.go` | 产品 | +4 −1 |
| `images_extra.go` | 产品 | +29 −4（`loadStreamError`、`parseLoadStream(ctx, …)`、无上限解码） |
| `logs_stream.go` | 产品 | +8 −5（`emit(idx, newline)`） |
| `normalize.go` | 产品 | +1 |
| `pages.go` | 产品 | +7 −1（`containerIsRunning`） |
| `status.go` | 产品 | +1 −1（改用共享谓词） |
| `stats_batch.go` | 产品 | +10 −8（`sample(batch, ref)`、`break dispatch`） |
| `storage.go` | 产品 | +2 −2（`Count` 保持总数 + 注释） |
| `user_create.go` | 产品 | +14 −2（独立回滚预算 + 诚实文案） |
| `user_create_binds.go` | 产品 | +28（`checkBindTargetPrefix`） |
| `volumes_inspect.go` | 产品（注释） | +2 −1 |
| `errors_test.go`、`images_stream_test.go`、`normalize_vocab_test.go`、`containers_inspect_test.go` | 新增测试 | 33 / 82 / 50 / 51 行 |
| `create_limits_test.go`、`logs_stream_test.go`、`user_create_test.go`、`user_create_binds_test.go`、`storage_test.go`、`stats_batch_test.go`、`pagination_test.go` | 追加测试 | +62 / +28 / +67 / +20 / +16 / +37 / +32 |
| `zz_audit_probe_test.go` | **已删除** | 阶段 A 的临时探针 |

### 6.3 验证（真实退出码）

| 命令 | 退出码 | 输出要点 |
|---|---|---|
| `gofmt -l <本次改动的 26 个 go 文件>` | 0 | 无输出（`normalize_compose_test.go` 仍被 `gofmt -l` 列出，**是基线既有状态，按要求未格式化**） |
| `go vet ./internal/dockerctl` | 0 | 无输出 |
| `flock … go test ./internal/dockerctl -count=1` | 0 | `ok saopanel/internal/dockerctl 10.222s`（修复前同一命令 15 个新测试全红） |
| `flock … go build ./...` | 0 | 无输出 |
| `flock … go test ./internal/agentcore -count=1` | 0 | `ok saopanel/internal/agentcore 40.389s` |
| `flock … go test ./internal/modules/docker -count=1` | 0 | `ok saopanel/internal/modules/docker 0.159s` |
| `flock … go test ./internal/api -count=1` | **1** | 只有 `TestAgentDockerWriteTimeouts` 的 `start/stop/restart` 三个子用例失败：`timeout = 35s / 1m5s / 1m35s, want 25s`。这是 DC-3 的**预期后果**（面板预算 = `dockerctl.Timeout(verb)+5s`，自动跟随），该测试文件属于 **panel** 切片，按纪律未改 → 见 6.4 跨切片请求 X7 |
| `flock … go run ./internal/tools/lintarch` | 0 | `lint-arch: 0 violation(s)`（中途曾因 `containerCreateBody` 64 行超限，已拆出 `portExposure`） |

### 6.4 阶段 B 新增的跨切片请求

| # | 目标切片 | 文件 | 精确改动 | 理由 |
|---|---|---|---|---|
| X7 | panel | `internal/api/nodes_docker_timeout_test.go:27-29` | `start` 期望值 `25s → 35s`；`stop` `25s → 65s`；`restart` `25s → 95s`（其余用例不变） | DC-3 让 `dockerctl.Timeout` 变成 30/60/90s，面板预算按 `+dockerAgentWriteMargin(5s)` 自动跟随；这是 `internal/api` 目前**唯一**的失败用例 |
| X8 | 任意（app 商店/文档） | — | 知悉即可，无需改动：DC-5 之后，manifest 里只写容器端口（`ports: ["80"]` 或 `":80"`）的应用会被发布到一个随机宿主端口（此前只是 exposed 不发布） | 与 `ports.go` 的既有注释"空宿主端口 = 让 Docker 挑"和 `docker run -p 80` 语义一致；仓库内没有内置 docker 应用清单受影响 |

### 6.5 遗留风险

1. **DC-3 的上限语义**：grace > 60s 的容器 stop/restart 仍会 `docker_timeout`（守护进程随后仍会停掉）。要彻底消除需要传 `t` 或做异步 stop，两者都超出本次批准范围。
2. **DC-15 未做**：`EngineInfo` 的卷/网络计数失败仍静默变 0。
3. **DC-17 / DC-18 未做**：分别由 agentcore / web-compose 与 agentcore 切片负责。
4. **DC-4 的分类依赖 daemon 文案**：`createNotFound` 匹配 `no such image` / `network`；若守护进程改写文案，404 会退回 `docker_container_not_found`（不会更糟，只是退回原行为）。
5. **真实 Engine 行为仍未实测**（见第 5 节）：DC-3/DC-4/DC-5 的守护进程侧语义来自 Docker 文档，建议集成时用一次性容器各验证一次。

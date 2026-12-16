# Docker 备份 / 导出 / 导入胶水层审查（2026-12-13，切片 backup-glue）

工作树：`/root/work/docker-audit-worktrees/backup-glue`（分支 `audit/backup-glue`）。

- **阶段 A（只读审查）**：第 1–5 节。只新增了本报告和临时验证测试 `internal/agentcore/zz_tmp_audit_backup_glue_test.go`。
- **阶段 B（修复）**：第 6 节。临时测试已删除并改写为正式回归测试；只改了本切片拥有的文件。

## 1. 范围与方法

**完整读过的自有文件**

- agent：`internal/agentcore/api_docker_backups.go`、`api_docker_backup_containers.go`、`api_docker_backup_download.go`、
  `api_docker_backups_test.go`、`api_docker_backup_imports.go`、`api_docker_backup_imports_test.go`、`api_docker_exports.go`、
  `api_docker_exports_test.go`、`docker_backups.go`、`docker_container_backups.go`、`docker_backup_import.go`、
  `docker_backup_import_upload.go`、`docker_backup_import_wire.go`、`docker_backup_import_test.go`、
  `docker_compose_backup_control.go`、`docker_compose_backup_control_test.go`。
- 面板：`internal/api/nodes_docker_backups.go`、`nodes_docker_backup_imports.go`、`nodes_docker_exports.go`。
- 协议：`pkg/protocol/docker_backup.go`、`pkg/protocol/docker_backup_import.go`、`pkg/agentapi/docker_backup_import.go`。

**顺着数据流读到的相邻层（只读）**

`routes_manifest.go`、`api_approval_tools.go`、`api_files_write.go`（runWrite）、`api_idem.go`、`api_write_deadline.go`、
`api_uploads*.go`、`api_server.go`、`image_upload.go`、`tunnel_client.go` / `tunnel_stream.go` / `tunnel_proxy.go`；
`internal/bff/{agentclient,loopback,tunnel}.go`、`internal/api/{nodes_proxy,nodes_download,nodes_upload_chunked,csrf}.go`、
`internal/core/nodehub/tunnel*.go`；`internal/dockerbackup/{read,paths,export,export_consistency,export_publish,container_export,disk,errors}.go`；
前端 `web/src/api/docker.ts`（P12 段）、`web/src/views/docker/{useBundleImport.ts,backupOptions.ts}`；
旧审计 `docs/evidence/docker-audit-backend.md`、`docs/plan/24-Docker-项目备份迁移.md`。

**验证方式**

- 代码路径推导（标注"推导"）。
- 在本工作树写的临时测试并实跑（标注"实测"）：`go test ./internal/agentcore -run TestTmp -count=1 -v`，
  5 个用例全部按当前行为通过（见各发现"证据"）。为节省时间，超时类用例把 `http.Server.WriteTimeout`
  从生产的 30 s 等比缩小到 300–400 ms，机制与生产完全相同（handler 不触碰写超时）。
  这些临时用例在阶段 B 已改写为正式回归测试（第 6 节）。
- 既有测试：`go test ./internal/agentcore -run 'TestTunnelIdleTimeout'` 通过（idle 机制）。

**未做的验证**：没有真实容器 / 真实隧道节点的端到端复现（机器无容器，且禁止破坏性 Docker 操作）。

## 2. 发现表

| ID | 严重度 | 位置 | 问题 | 证据 | 修复方案 | 回归测试 |
|---|---|---|---|---|---|---|
| BG-1 | **blocker** | `internal/agentcore/api_docker_backup_download.go:46-51`；`internal/agentcore/api_docker_exports.go:205-210`；`internal/agentcore/api_server.go:48,213` | 备份包 / 镜像导出 tar 的下载走 `http.ServeContent`，但 handler 从不延长或清除 agent HTTP server 的 30 s `WriteTimeout`（绝对写超时，从 handler 开始计时）。任何总耗时超过 30 s 的下载（多 GB 备份包在常见网络下必然如此）被服务端截断，浏览器得到失败下载。 | **实测**：`TestTmpBackupDownloadCutByWriteTimeout`（真实 `http.Server`，`WriteTimeout=400ms`，8 MiB 归档，客户端每 20 ms 读 32 KiB）：`status=200 content-length=8388608`，读到 2 625 536 字节后 `unexpected EOF`。Go 语义：`runtime_pollReset` 在写超时过期后让**每次**写失败（`internal/poll/fd_poll_runtime.go:64-70` + `runtime/netpoll.go netpollcheckerr`）。 | 在两个下载 handler 调用 `ServeContent` 之前加 `_ = http.NewResponseController(w).SetWriteDeadline(time.Time{})`（与 `api_docker_logs_stream.go:128` 的日志流相同）。若要保留上限，可包一层 writer 每 N MiB 刷新一次超时。风险：卡住的客户端可长期占一个 goroutine + fd（与日志流现状一致；面板 / 隧道在浏览器断开时会取消）。 | `api_docker_backups_test.go` / `api_docker_exports_test.go` 各加一个用例：真实 `http.Server{WriteTimeout: 300ms}` + 慢客户端读 8 MiB 文件，断言读满全部字节且无 `unexpected EOF`。 |
| BG-2 | **high** | `internal/agentcore/tunnel_client.go:39,133-135`、`tunnel_stream.go:74-93`；`internal/core/nodehub/tunnel.go:34,122-124`、`tunnel_stream.go:113-115,124-127`；预算：`internal/api/nodes_docker_backups.go:39`、`nodes_docker_backup_imports.go:28-32`、`nodes_docker_exports.go:46` | 隧道（默认数据面：`agent.api` 缺省即启用、`transport=loopback` 时 agent 主动拨号 `/agent/tunnel`）对每条 stream 有 2 分钟 **idle** 超时，RESPONSE 之前没有任何帧。面板预算 40m30s / agent 预算 30 min 的同步调用在 2 分钟处被两侧的 idle 定时器取消：`export`（项目 / 容器）、`imports/{id}/complete`（哈希 + 解包多 GB 归档）、`imports/{id}/restore`、`images/save`（5 min 预算）全部 504 `idle_timeout`。`complete` 被取消后 `failLocked` 删除暂存字节，用户必须重传整个归档。 | **推导 + 既有缩放测试**：agent 侧 `TestTunnelIdleTimeout`（`tunnel_proxy_test.go:260`，idle=50 ms，目标 handler 不响应）得到 `ERROR idle_timeout` 且本地 loopback 请求被 cancel；生产值 2 min（`defaultTunnelIdleTimeout`）。面板侧 `newTunnelStream` 用同一 2 min `streamTimer`，`bff/tunnel.go:332` 把 `idle_timeout` 映射为 `ErrUpstreamTimeout` → 504。对照：同步 pull 的面板预算被刻意定在 2 分钟（`nodes_docker_images.go:64`），说明该上限是已知的。 | **跨切片**（隧道文件不属于本切片）：给 `tunnel.RequestMeta` 加可选的 per-stream idle 覆盖，`bff.TunnelTransport.requestMeta` 在 `pr.Timeout > 0` 时填入，两侧 `newTunnelStream` 优先使用；总时长上限（4 h）与 16 条 stream 上限不变。风险：卡死的 agent 会占用一个 stream 槽位到调用预算结束。切片内没有可替代的修法。 | nodehub / agentcore 各加：agent 在 idle 窗口内不响应但小于覆盖值时不出现 `idle_timeout`；未带覆盖时仍按 2 分钟。 |
| BG-3 | **high** | `internal/agentcore/docker_backup_import.go:136-142`（上限）、`:287-298`（purge） | `backupImportMaxSessions=2` 统计的是 map 里的**全部**会话，而 `purgeLocked` 只删除已过 24 h TTL 的会话。`done` / `failed` / `cancelled` 的会话在 24 h 内一直占名额：两次导入（哪怕都成功，或两次选错文件后取消）之后，同一节点 24 h 内任何新导入都返回 409"同时进行的导入任务过多"。 | **实测**：`TestTmpImportCapCountsFinishedSessions`：创建并 `Cancel` 两个会话后第三次 `Create` 返回 `同时进行的导入任务过多，请稍后再试`。对照：镜像上传 `image_upload.go:261-271` 的 `usageLocked` 只统计 `open` 会话。 | `Create` 改为只统计仍占用暂存资源的会话（`open` / `ready` / `restoring`），终态会话保留 map 项供状态回放直到 TTL。`ready` 必须继续计数（它持有归档和解包目录）。 | `docker_backup_import_test.go`：两个 cancelled/done 会话后第三次 `Create` 成功；三个 open/ready 会话仍 409。 |
| BG-4 | medium | `internal/agentcore/docker_compose_backup_control.go:39-42,47-57`；`docker_backups.go:25-36` | 导出前 `compose stop` 停掉运行中的成员，导出后无条件 `compose start`（不带服务名）——`docker compose start` 会启动项目里**所有**已存在的容器，包括导出前就处于 stopped/exited 的服务（一次性 init / 迁移容器、被手工停掉的 worker）。默认 `stop=true` 的一致性导出会把用户原本停着的服务拉起来，一次性容器会重新执行。注释声称"starts the containers `stop` stopped"，与实现不符。 | **推导**：`StartProject` → `m.run(ctx, name, "start")` → `runIn` 只拼 `start`，无服务名；既有测试 `docker_compose_backup_control_test.go:54-57` 断言的也是裸 `start`。`compose start [SERVICE...]` 的 CLI 语义为启动指定服务已存在的容器。未在真实 daemon 上复现（机器无容器）。 | 在本切片内加一个每次导出独立的适配器（不改 backup-core 的 `ComposeControl` 接口）：`StopProject` 从 `composeProjectNamed(...).Containers` 记录 `State` 为 running/paused 的 `Service`，`StartProject` 用 `m.run(ctx, name, append([]string{"start"}, services...)...)`；列表为空时退回裸 `start`；`projectBackupExporter()` 用该适配器。风险：stop 与 start 之间服务被删除时 `compose start svc` 失败，导出按"项目重新启动失败"报错（与现状相同）。 | 扩展 `TestComposeStopProjectStopsOnlyNamedProject`：daemon fixture 里加一个 `shop-worker-1`（exited），断言 start argv 只含 `web` 不含 `worker`。 |
| BG-5 | medium | `internal/agentcore/api_docker_exports.go:113-153`（缺调用）；对照 `api_write_deadline.go:29-36`、`api_docker.go:269` | `POST /v1/images/save` 用 5 分钟 ctx 预算（`dockerctl.Timeout(image.save)`）跑 `docker save`，面板等 5m5s，但专用 handler 没有调用 `extendDockerWriteDeadline`，agent server 的 30 s 写超时仍然生效。超过 30 s 的 save：tar 已落盘、审计已记，响应写不出去 → 面板报 502/503，用户重试再生成一份 tar（导出目录无删除路由，占用叠加）。旧 D3 的残余。 | **实测**：`TestTmpImageSaveNoWriteDeadline`（`WriteTimeout=300ms`，fake manager `Do` 睡 700 ms）：客户端 `err=Post ".../v1/images/save": EOF`，服务端审计仍打印 `status=200`。 | 在 `handleDockerImageSave` 的 backend gate 之后加 `extendDockerWriteDeadline(w, req.Action)`（函数已存在，含 `image.save` 分支）。风险：带 `Idempotency-Key` 时该调用同样失效，见 BG-7。 | `api_docker_exports_test.go`：真实 server + 短 `WriteTimeout` + 慢 `Do` → 200。 |
| BG-6 | medium | `internal/agentcore/docker_backup_import_wire.go:164-173`；`docker_backup_import.go:101-108,287-298` | 导入会话只在内存里，暂存目录 `<root>/docker/imports` 在进程启动时不做清扫。agent 在导入期间重启（升级 / 崩溃）后，`.part`、`.tar.gz` 和解包目录（可达归档体积的数倍）成为孤儿：map 里没有对应会话，`purgeLocked` 永远看不到它们，也没有任何路由能删除，磁盘占用永久保留。对照：files.upload 的 `uploadManager.start()` 有 `recoverSessions()`（`api_uploads.go:159-168`），本管理器没有。 | **推导**：`newNodeBackupImportManager` 只建空 map；`purgeLocked` 仅遍历 `m.sessions`；全仓无针对该目录的启动清扫。 | `newNodeBackupImportManager` 建好后清空该目录再以 0700 重建（会话纯内存，目录内一切在启动时都是垃圾）。风险：两个 agent 进程共享同一 data root（不支持）会互删暂存。 | `docker_backup_import_test.go`：在目录里放 `.part` / 子目录，构造 manager 后断言目录为空。 |
| BG-7 | medium（潜伏） | `internal/agentcore/api_files_write.go:207-209`（capture）；`api_idem.go:286-321`；`api_docker_backups.go:233`、`api_docker_backup_containers.go:112`、`api_docker_backup_imports.go:258` | 带 `Idempotency-Key` 的 export / restore 经过 `runWrite` 时 handler 拿到的是 `*idemCapture`，它没有 `Unwrap()`，`http.NewResponseController(w).SetWriteDeadline` 返回 `ErrNotSupported`（被 `_ =` 吞掉）→ 30 s 写超时重新生效，长导出 / 恢复的响应丢失。面板转发 `Idempotency-Key`（`agentWriteHeaders`），前端目前只在 import init 带这个头，所以是潜伏缺陷；旧 D13 建议"每个用户动作带幂等键"，一旦照做就会踩中。 | **实测**：`TestTmpExportIdempotencyCaptureDropsDeadline`（原始 TCP 连接，避免 Go client 因幂等头自动重放）：无幂等键 555 字节 `HTTP/1.1 200 OK`；带 `Idempotency-Key` 读到 **0 字节**。 | **跨切片**（`api_idem.go` 属 agentcore 切片）：给 `idemCapture` 加 `Unwrap() http.ResponseWriter`，让 ResponseController 透传到真实 writer。风险：无（capture 仍然缓冲响应，最后才 flush）。 | `api_docker_backups_test.go`：短 `WriteTimeout` + 慢 backend + `Idempotency-Key` → 200。 |
| BG-8 | low | `internal/agentcore/docker_backup_import.go:189-201`；`api_docker_backup_imports.go:272-281` | init 体里 `sha256` 格式错误返回的是未编码的 `errors.New`，落到 `writeDockerError` → **502 `docker_error`**，而这是客户端输入错误，应为 422。 | **实测**：`TestTmpImportInitMalformedShaStatus`：`status=502 body={"code":"docker_error","message":"sha256 must be 64 hex characters"}`。 | 返回 `dockerctl.Coded(protocol.CodeDockerRequestInvalid, ...)`（→ 422）。顺带把 `writeBackupImportError:301` 的 `strings.Contains(err.Error(), "chunk length does not match")` 嗅探换成哨兵错误。 | `api_docker_backup_imports_test.go`：init 带 `"sha256":"zz"` → 422 `docker_request_invalid`。 |
| BG-9 | low | `internal/agentcore/api_docker_backup_imports.go:219-221`（complete）、`:258-260`（restore） | complete / restore 的写超时与 ctx 超时**相等**（都是 30 min）。ctx 到点后 handler 才写错误响应，此时写超时已过，响应写不出去：面板看到的是连接中断（502/503）而不是结构化的 `docker_timeout` / 冲突体。导出用的是 `dockerBackupTimeout + 10 min`（`api_docker_backups.go:52-55`），文件上传 complete 用 `+1 min`（`api_uploads_complete.go:61`），只有这两处没有余量。 | **推导**：常量对比 + Go 写超时语义（同 BG-1）。触发需要恰好跑满 30 min。 | 两处都加 `writeDeadlineMargin`（30 s）。 | 常量级改动，无独立用例（无法在测试里等 30 min）；由 BG-1 / BG-5 的真实 server 用例覆盖同一机制。 |
| BG-10 | low | `internal/api/nodes_download.go:44-47`（响应头白名单）；agent 侧 `api_docker_backup_download.go:46-48`、`api_docker_exports.go:205-207` | agent 在下载响应上设了 `Cache-Control: no-store` 和 `X-Content-Type-Options: nosniff`，面板 `copyAgentDownload` 的白名单没有这两项，浏览器拿到的是带 `Last-Modified`、无 `Cache-Control` 的多 GB 归档响应（可被启发式缓存）。 | **推导**：白名单只含 Content-Type / Content-Length / Content-Disposition / Accept-Ranges / Content-Range / ETag / Last-Modified；`copyAgentDownload` 逐项复制。 | **跨切片**（panel 切片）：白名单加 `Cache-Control`、`X-Content-Type-Options`。 | `nodes_docker_backups_test.go`：下载响应含 `no-store` 与 `nosniff`。 |
| BG-11 | low | `web/src/api/docker.ts:1744`（`BACKUP_TIMEOUT_MS = 31 min`）；`internal/api/nodes_docker_backups.go:39`（40m30s）；`internal/agentcore/api_docker_backups.go:52-55`（30 min + 10 min 重启） | 前端 31 分钟 < 面板 40m30s < agent 最坏 40 分钟（导出跑满 30 min 后重启最多 10 min）。导出在 29–30 min 完成且重启耗时超过 1–2 min 时，浏览器已 abort，界面报错，但归档已生成且项目已重启；由于没有列表路由，用户拿不到文件名。 | **推导**：三处常量。窗口很窄。 | **跨切片**（web-containers）：`BACKUP_TIMEOUT_MS` 提到 41 min，与 BFF 预算对齐。 | 常量；`lint-web` / typecheck 即可。 |
| BG-13 | high | `internal/api/nodes_docker_exports.go:116-158`（修复前） | 镜像导出下载代理没有管理员门和 `docker.enabled` 门：viewer 角色或 Docker 被禁用的面板都能 200 并开流读取节点上的导出 tar。panel 切片审查员实测，队长指派给本切片修复。 | **实测（panel 切片）**：viewer、禁用均 200 并开流。 | 在方法检查之后、解析路径之前加 `o.adminOK` 与 `o.dockerEnabledGate`，与同文件的 save 处理器一致。 | `nodes_docker_exports_gates_test.go`：viewer → 403 `admin_required`、禁用 → 503 `docker_disabled`，两者 BFF 调用数为 0；管理员仍 200。 |
| BG-12 | low | `internal/agentcore/tunnel_stream.go:71,195-216`（agent）、`internal/core/nodehub/tunnel_stream.go:207-208,278-285`（面板）；导出侧无上限 `internal/dockerbackup/read.go:37-53` | 隧道每条 stream 8 GiB 上限（双向）。导出端"无产品上限"，> 8 GiB 的备份包可以导出成功，但下载在 8 GiB 处被隧道以 `body_too_large` 终止（面板 502）。导入按 8 MiB 分片不受影响。 | **推导**：`copyResponse` 累计 `total > st.max` 即失败；面板 `pushResponse` 同样。 | **跨切片 / 产品决策**：下载流提高或取消该上限，或导出结果在 `bytes > 8 GiB` 时给出可见警告。 | 不新增（跨切片）。 |

## 3. 跨切片请求

| # | 目标切片 | 文件 | 精确改动 | 理由 |
|---|---|---|---|---|
| X-1 | agentcore / panel（隧道） | `internal/tunnel/meta.go`、`internal/core/nodehub/tunnel_stream.go`、`internal/bff/tunnel.go`、`internal/agentcore/tunnel_stream.go` | `RequestMeta` 增加可选 per-stream idle 覆盖；`bff.TunnelTransport.requestMeta` 在 `pr.Timeout > 0` 时填入；两侧 `newTunnelStream` 优先使用 | BG-2：否则默认隧道节点上 > 2 min 的 export / complete / restore / save 全部 504 |
| X-2 | agentcore | `internal/agentcore/api_idem.go` | `idemCapture` 增加 `Unwrap() http.ResponseWriter` | BG-7：带幂等键的长导出 / 恢复丢失写超时延长 |
| X-3 | panel | `internal/api/nodes_download.go:44-47` | `agentDownloadResponseHeaders` 增加 `Cache-Control`、`X-Content-Type-Options` | BG-10 |
| X-4 | web-containers | `web/src/api/docker.ts:1744` | `BACKUP_TIMEOUT_MS` 31 → 41 min | BG-11 |
| X-5 | agentcore（文件 / 数据库 / 面板备份下载）、panel | `internal/agentcore/api_files_download.go:49`、`api_database_backup.go:129`、`api_logs_backups.go:80` | 同 BG-1：下载前清除写超时 | 同一 30 s 写超时也截断这些下载路由（不在本切片，未逐条验证） |
| X-6 | 队长 / 产品 | — | 备份包列表 / 删除 / 保留策略（plan 24 §14.9、§14.11-6） | 现状既无列表也无删除路由：导出目录与备份目录只增不减；前端刷新后拿不到已导出文件名。属于未实现功能，不作为缺陷计 |

## 4. 已验证为已修复 / 不成立的旧发现

- **D3（image export 预算）**：部分修复。面板预算已改为 `dockerctl.Timeout(image.save)+5s`（5m5s），agent ctx 为 5 min；但"agent 30 s `WriteTimeout` 也是上限"这一半仍然成立（BG-5），下载路径同样（BG-1）。
- **D13（Docker 变更无幂等键）**：仍然成立。`exportProjectBundle` / `exportContainerBundle` / `restoreBackupImport` / `saveDockerImage` 都不带 `Idempotency-Key`；超时后重试会再生成一份归档。注意：补幂等键前需先修 BG-7。
- 旧审计其余条目（D1、D2、D4–D12、D14–D19，UI H/M/L）不在本切片范围，未逐条验证。

## 5. 未能验证项

- **BG-2 未做端到端复现**：没有真实隧道节点；依据是代码 + 既有缩放测试 `TestTunnelIdleTimeout`。
- **BG-4 未在真实 daemon 上复现**：`compose start` 启动 exited 容器的行为依据 CLI 语义推导（机器无容器，且禁止破坏性 Docker 操作）。
- **BG-12** 仅为代码路径推导。
- **X-5** 列出的三个下载路由未逐条验证。
- 面板侧 `internal/api` 的备份测试只跑了既有用例（结果见最终消息），未为新发现写面板侧临时测试。
- 协议字段 `DockerBackupImportInitResult.MaxBytes`（`pkg/agentapi/docker_backup_import.go:26`）agent 从不赋值（恒为 0），前端类型声明了但未使用：契约死字段，无用户可见影响，未列为发现。

## 6. 阶段 B：修复记录

批准范围：BG-1、BG-3、BG-4、BG-5、BG-6、BG-8、BG-9（切片内）、BG-13（panel 切片发现、队长指派）、
BC-3 / BC-4 的 `Restorer` 回调接线（backup-core 追加批准）。BG-2、BG-7、BG-10、BG-11 由其他切片实施；
BG-12 暂缓；X-5 不在本次范围。

### 6.1 状态

| ID | 状态 | 改动 | 回归测试 |
|---|---|---|---|
| BG-1 | 已修复 | `api_docker_backups.go`：新增 `dockerBackupDownloadTimeout = 4h`（下载整次响应的路由预算，取隧道整条 stream 的 4 h 上限）。`api_docker_backup_download.go`：新增 `extendDownloadDeadline`（写截止 = 预算 + `writeDeadlineMargin`），在 `http.ServeContent` **之前**调用，所以整包与 Range / 分片共用同一条截止时间。`api_docker_exports.go`：镜像 tar 下载调用同一函数 | `api_docker_backup_deadline_test.go`：`TestDockerBackupDownloadOutlivesWriteTimeout`（full body + `Range: bytes=1048576-`）；`api_docker_exports_deadline_test.go`：`TestP4aDockerImageExportDownloadOutlivesWriteTimeout`。真实 `http.Server`（`WriteTimeout` 缩到 150 ms）+ 8 MiB 文件 + 慢客户端 |
| BG-3 | 已修复 | `docker_backup_import.go`：`Create` 改用 `liveSessionsLocked()`，只统计 `open` / `ready` / `restoring`；用 `TryLock` 读状态（拿不到锁 = 有分片 / 校验 / 恢复 / 取消在途，按活跃计），不会在 `m.mu` 下等一把可能被占几分钟的会话锁 | `TestBackupImportSessionCapCountsLiveSessionsOnly`：open + ready 占满；恢复完成或取消后立刻可建新会话；两个活跃会话仍 409 |
| BG-4 | 已修复 | `docker_compose_backup_control.go`：`stopProject` 额外返回停之前在运行的服务（去重、保序）；新增 `startProjectServices` 只 `compose start <这些服务>`，并与当前 compose 文件定义的服务取交集、校验参数文法（标签里的服务名不能被当成选项）；交集为空则不执行任何命令；compose 文件读不回来时退回整项目 `start`（宁多启动也不把栈留着）。`StopProject` / `StartProject` 的原有语义不变。`docker_backups.go`：每次导出使用一个独立的 `projectBackupControl`，不改 backup-core 的 `ComposeControl` 接口 | `TestComposeExportRestartsOnlyRunningServices`（web 运行、worker 已退出、old 不在文件里、web 两个副本 → `start web`）、`TestComposeExportRestartsNothingWhenNoServiceWasRunning`、`TestComposeExportRestartFallsBackWhenFileUnreadable` |
| BG-5 | 已修复 | `api_docker_exports.go`：`handleDockerImageSave` 在 `NormalizeManageRequest` 之后调用 `extendDockerWriteDeadline(w, req.Action)` | `TestP4aDockerImageSaveOutlivesWriteTimeout`（慢 `Do` + 短 `WriteTimeout` → 200） |
| BG-6 | 已修复 | `docker_backup_import.go`：新增 `sweepStaging()`，只删导入暂存根目录内形如 `<32 位小写 hex>.part`、`<32 位小写 hex>.tar.gz` 的文件和 `<32 位小写 hex>/` 目录，路径只由目录项自己的名字拼成；`docker_backup_import_wire.go`：`newNodeBackupImportManager`（agent 启动时调用一次）调用它，运行时路径不调用 | `TestBackupImportStagingSweptAtStartup`（三类孤儿被删，`notes.txt`、`not-an-id.part`、`keep/` 保留）、`TestBackupImportStagingNotSweptAtRuntime` |
| BG-8 | 已修复 | `docker_backup_import.go`：`errBackupImportSHA` 用 `CodeDockerRequestInvalid` 编码 → 422 | `TestBackupImportInitMalformedSHA`（走真实 session manager 的路由测试） |
| BG-9 | 已修复 | `api_docker_backup_imports.go`：`backupImportCompleteDeadline = uploadCompleteTimeout + writeDeadlineMargin`、`backupImportRestoreDeadline = dockerBackupTimeout + writeDeadlineMargin`；ctx 预算不变 | `TestDockerBackupDeadlinesOutliveBudgets`（常量不变式；无法在测试里等 30 分钟，不是行为级用例） |
| BG-13 | 已修复 | `internal/api/nodes_docker_exports.go`：`handleAgentDockerExportDownload` 在方法检查之后、解析路径之前加 `o.adminOK` 与 `o.dockerEnabledGate` | `nodes_docker_exports_gates_test.go`：`TestP4aAgentDockerImageExportDownloadAdminAndPolicy` |
| BC-3 / BC-4 接线 | 已实现 | `docker_compose_backup_control.go`：`forgetProjectDir`（只 `dirs.Delete`，不动磁盘文件，重复调用 / 无数据库都是 no-op）、`downProjectDir`（`runIn(dir, project, "down", "--remove-orphans")`，不带 `-v`）。`docker_backup_import_wire.go`：`backupRestorer()` 填 `Forget` / `ComposeDown` | `TestComposeForgetProjectDirKeepsFiles`、`TestComposeDownProjectDirKeepsVolumes`、`TestBackupRestorerWiresRollbackCallbacks` |
| BG-2、BG-7、BG-10、BG-11 | 未修（本切片外） | 由 panel / agentcore / web-containers 切片实施 | — |
| BG-12 | 暂缓 | 需要产品决策（隧道 8 GiB/stream 上限 vs 导出无上限） | — |
| X-5 | 不在本次范围 | 文件 / 数据库 / 面板备份下载同 BG-1，作为相邻问题保留 | — |

### 6.2 改动文件

产品代码（9 个文件，均为本切片拥有）：

| 文件 | 改动 |
|---|---|
| `internal/agentcore/api_docker_backups.go` | +7（下载预算常量） |
| `internal/agentcore/api_docker_backup_download.go` | +11（`extendDownloadDeadline` + 调用） |
| `internal/agentcore/api_docker_exports.go` | 镜像下载调用 `extendDownloadDeadline`；save 调用 `extendDockerWriteDeadline` |
| `internal/agentcore/api_docker_backup_imports.go` | 两个写截止常量并使用 |
| `internal/agentcore/docker_backup_import.go` | `liveSessionsLocked`、`sweepStaging`、`errBackupImportSHA` |
| `internal/agentcore/docker_backup_import_wire.go` | 启动清扫；`Forget` / `ComposeDown` 接线 |
| `internal/agentcore/docker_backups.go` | 导出使用 `projectBackupControl` |
| `internal/agentcore/docker_compose_backup_control.go` | 按服务重启；`forgetProjectDir` / `downProjectDir` |
| `internal/api/nodes_docker_exports.go` | 下载代理的管理员门 + `docker.enabled` 门 |

测试：`api_docker_backup_imports_test.go`（+60）、`api_docker_exports_test.go`（+6，fake 增加 `delay`）、
`docker_backup_import_test.go`（+104）、`docker_compose_backup_control_test.go`（+175）；
新增 `api_docker_backup_deadline_test.go`（134 行）、`api_docker_exports_deadline_test.go`（57 行）、
`internal/api/nodes_docker_exports_gates_test.go`（48 行）。新增文件是为了让三个超过 400 行的测试文件回到
`lint-arch` 的文件预算内（拆分前 497 / 433 / 418 行）。临时文件 `zz_tmp_audit_backup_glue_test.go` 已删除。

### 6.3 验证（真实退出码）

**依赖**：BC-3 / BC-4 直接写了 `dockerbackup.Restorer` 的 `Forget` / `ComposeDown` 字段（队长确认按字面量写，
合并顺序 backup-core → backup-glue）。本工作树的快照里还没有这两个字段，所以不带 overlay 时 agentcore
无法编译；带 overlay 时用一份只在构建期替换 `internal/dockerbackup/preflight.go`（加上这两个字段）的文件验证，
工作树内没有任何 backup-core 文件被改动。overlay：`/root/work/docker-audit-worktrees/.backup-glue-overlay/overlay.json`
（同目录 `preflight.go` 是替换内容，`verify.log` 是下表的原始输出）。

| 命令 | 退出码 | 说明 |
|---|---|---|
| `gofmt -l <改动的 go 文件>` | 0 | 无输出 |
| `go vet ./internal/agentcore ./internal/api ./pkg/protocol ./pkg/agentapi`（无 overlay） | 1 | 预期失败：`docker_backup_import_wire.go:158:3: unknown field Forget in struct literal of type dockerbackup.Restorer` |
| `go vet -overlay=… ./internal/agentcore ./internal/api ./pkg/protocol ./pkg/agentapi` | 0 | |
| `go test -count=1 ./internal/api ./pkg/protocol ./pkg/agentapi` | 0 | `ok` 46.6 s / 0.01 s / 0.01 s |
| `go test -overlay=… -count=1 ./internal/agentcore` | 0 | `ok` 45.4 s |
| `go build ./...`（无 overlay） | 1 | 预期失败：同上，`Forget` / `ComposeDown` 两个字段 |
| `go build -overlay=… ./...` | 0 | |
| `go run ./internal/tools/lintarch` | 0 | `lint-arch: 0 violation(s)` |

**回归测试的敏感性（变异检查）**：逐个临时撤掉修复再跑对应测试，8 项全部失败，随后恢复原文件并用
`git status` / `grep` 确认：BG-1 备份下载、BG-1 镜像下载、BG-5、BG-3、BG-6、BG-8、BG-4、面板门。
BG-9 是常量不变式，未做变异；BC-3 / BC-4 的接线由编译保证（去掉字段即编译失败）。

### 6.4 遗留风险

- **BG-1 的预算值是新增的**：`dockerBackupDownloadTimeout = 4h` 对齐隧道整条 stream 的上限，没有更直接的
  既有常量可依。代价是卡住的客户端最多占一个 goroutine + fd 4 小时（面板 / 隧道在浏览器断开时会取消）。
- **BG-4 的粒度是服务**：`compose start` 只能按服务启动，所以一个"在运行的服务"里崩溃的副本也会被拉起；
  交集为空时不执行命令。compose 文件在重启时读不回来 → 退回整项目 `start`（旧行为）。
- **BG-3**：`purgeLocked` 仍然在不持会话锁的情况下读 `State`（既有问题，未在批准范围内）；新增的计数用
  `TryLock` 避免这一点。
- **BG-6**：只在 agent 启动时清扫。两个 agent 进程共用一个 data root（不支持）会互删暂存。
- **BG-9** 只有常量级测试。
- `writeBackupImportError` 里对 `"chunk length does not match"` 的字符串嗅探（阶段 A 报告 BG-8 的"顺带"建议）
  未改：不在批准范围内。
- 真实 daemon / 真实隧道仍未做端到端验证（机器无容器）。

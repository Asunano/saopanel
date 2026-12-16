# P2 实施证据（file + logs 纵切）

日期：2026-12-04
基线：`9d4a759ac102fda92786378b3b43e53930e3ff33`（与 P1 相同；P2 改动仍在工作区，未提交）
阶段：开发阶段，**无旧数据迁移/导入**。只保证新库和空/开发库；不读旧业务表、不做回填、
不做 in-place 兼容。

P2 是 file + logs 的第一个完整纵切：agent 是文件树和日志注册表的执行/策略点，panel 只做
鉴权、节点解析、BFF 代理和 UI。P2a 交付只读，P2b 交付文件写、审批、幂等、归档、
上传下载和节点审计链，P2c 交付日志 SSE、分析、审计查询和前端切换。

## 1. 结论

- **P2a/P2b/P2c 的主路径已完成**：文件读、文件写、归档/解压、上传/下载、回收站、
  chmod、审批 token、幂等回放、节点审计链、日志 sources/tail/query/errors/summary、
  SSE tail、`/v1/logs/audit` 查询、BFF 读写/SSE/流式转发和前端切换均已落地。
- `go build ./...`、`go test ./... -count=1`、`go run ./internal/tools/lintarch` 本次均通过；
  前端 `pnpm typecheck`、`node scripts/lint-web.mjs`、`node --test scripts/file-ui.test.mjs
  scripts/logs-ui.test.mjs` 本次复核通过（37 pass）；`pnpm build` 在实现会话通过，本次未重跑。
- Docker 手工 smoke 覆盖了文件 list/search、SSE 首帧、审批 key 晚发布、幂等相同 snapshot、
  上传/下载/Range、compress/extract、audit_logs 链、summary/errors 和
  `/api/v1/logs/audit` 200；本次证据整理未重跑 Docker，原始输出未保留。
- **仍不是 plan 14 的完整收口**：旧路径未 410、上传仍是 64 MiB 同步内存缓冲、审批由 BFF
  自动签发、幂等无 TTL 清理、日志无 journal/since、解压/恢复的 owner 只覆盖部分路径、
  节点审计表未加 `approval_jti/request_id` 列、日志读没有审计事件。逐项见 §4。

## 2. 完成情况

### 2.1 P2a 只读

| 任务 | 状态 | 主要落点 | 行为与测试 |
|---|---|---|---|
| P2a-1 | 完成 | `internal/agentcore/api_server.go`、`cmd/agent/api.go` | agent 从 `opts.Root` 构造 `policy.New`；数据根为空/相对时 `pol=nil`，文件与日志端点 fail closed 返回 503。测试：`TestFileAPIFailClosedWithoutRoot`、`TestLogAPIFailClosedWithoutRoot`、`TestFileAPIProtectsPanelCredentials`。 |
| P2a-2 | 完成 | `internal/agentcore/api_files.go`、`api_files_search.go`、`pkg/agentapi/files.go` | `GET /v1/files` 的 roots/list/stat/content/search 可用；list 隐藏 dot entry、默认 200/最大 1000；content 只读普通文件、上限 4 MiB；search 只按 base name 递归匹配。测试：`TestFileRootsExcludeSystem`、`TestFileList*`、`TestFileContent*`、`TestFileSearch*`。 |
| P2a-3 | 完成（无 journal，见 §4.4） | `internal/agentcore/api_logs.go`、`files_tail.go` | 每次请求扫描 `log/sites/*.log`（`site:<file>`）和 `log/apps/*.log`（`app:<file>`）；只注册普通 `*.log`，不把 path/unit 交给客户端；tail 按 32 KiB 块从尾部回读，默认 200、最大 2000 行。测试：`TestLogSourcesRegisteredOnly`、`TestLogSourcesSiteIDAndStream`、`TestLogTailBounded`、`TestLogSourceNotFound`。 |
| P2a-4 | 完成 | `internal/agentcore/api_logs_stream.go` | `GET /v1/logs/tail/stream` 是 SSE：首帧最后 200 行，`event: lines` + `id:<offset>`，之后每秒轮询增量、15s heartbeat；支持 `offset` 续传和轮转重开；帧按 64 KiB 上限切分。测试：`TestLogTailStreamInitialThenFollow`、`TestLogTailStreamResumesFromOffset`、`TestLogTailStreamTailsAgainAfterRotation`、`TestLogTailStreamFrameBound`。 |
| P2a-5 | 完成 | `internal/bff/agentclient.go`、`internal/api/nodes_proxy.go` | 同时提供 `/api/nodes/{id}/v1/...`（显式节点）和 `/api/v1/...`（home）；GET/HEAD 缓冲读，写走 `handleAgentWrite`；未知节点 404、无 home 409、不可达 503、超时 504、响应超限 502。测试：`TestAgentReadProxiesNodeFiles`、`TestAgentReadHomeNode`、`TestAgentReadEndToEnd`、`TestAgentLogStreamEndToEnd`。 |
| P2a-6 | 完成 | `web/src/api/file.ts`、`web/src/api/logs.ts`、`web/src/views/file/useFileBrowser.ts`、`web/src/views/logs/useLogTail.ts`、`web/dist/**` | 文件/日志的读全部切到 `/api/v1/files...`、`/api/v1/logs...`；`tailUrl` 指向 `/api/v1/logs/tail/stream`；站点日志页也已使用该 v1 SSE（见 §4.7）。 |
| P2a-7 | 完成 | 本文件 | `go build`/全量测试/lintarch 通过；Docker 手工 smoke 覆盖 list/search 和 SSE 首帧；无自动化 Docker/E2E 用例。 |

### 2.2 P2b 文件写

| 任务 | 状态 | 主要落点 | 行为与测试 |
|---|---|---|---|
| P2b-1 | 完成（BFF 自动签发，见 §4.2） | `pkg/approvaltoken/`、`internal/core/panelkey/`、`internal/bff/approval.go`、`internal/agentcore/api_approval.go` | Ed25519 `alg=EdDSA`、`typ=saopanel-approval`；BFF 从 `panelkey` 读取私钥，按 `node_id/tool/actor/method/URI/body` 铸 token；agent 校验签名、aud/node/client/tool/risk/args_hash/exp，再 `INSERT INTO approval_consumed` 一次性消费。测试：`TestApprovalWriteAcceptedAndConsumed`（含同 token 重放 409）、`TestApprovalRejectsTokenBinding`、`TestApprovalKeyPublishedAfterStart`、`TestApprovalUnavailable`。 |
| P2b-2 | 完成（无 TTL sweeper，见 §4.3） | `internal/agentcore/api_idem.go` | 中间件顺序 method → idempotency → approval → handler；scope 为 `node_id+client_id+method+request_target+key`；同 key 同 body 回放首次 status/body 并带 `Idempotent-Replayed: true`；同 key 异 body 409 `idempotency_conflict` 带 `original_request_id`；进行中 409 `idempotency_in_progress` + `Retry-After: 1`。测试：`TestIdempotentWriteStoresAndReplays`、`TestIdempotentSameKeyDifferentBodyConflicts`、`TestIdempotentInProgressAndFailureRetry`、`TestIdempotentReplaySkipsApproval`。 |
| P2b-3 | 完成 | `internal/agentcore/api_files_write.go`、`api_files_write_ops.go`、`internal/core/safety/pipeline/{pipeline.go,files.go}` | `PUT /v1/files/content`、`POST /v1/files/directories`、`rename`、`copy`、`chmod`、`DELETE /v1/files`、`trash/restore`、`trash/purge` 全走 pipeline（快照/verify/rollback/审计）；覆盖写要求强 `If-Match`，缺失 428、旧 etag 409 带 current sha/size，`If-None-Match:*` 已存在 409 `already_exists`。测试：`TestFileWriteCreateAndOverwrite`、`TestFileWritePreconditions`、`TestFileMkdir`、`TestFileRenameAndCopy`、`TestFileChmod`、`TestFileDeleteTrashRestoreLifecycle`、`TestFileTrashDirectoryRoundTrip`。 |
| P2b-4 | 完成（上传口径偏差，见 §4.1） | `api_files_upload.go`、`api_files_download.go`、`api_files_archive.go`、`internal/archive/` | `POST /v1/files/upload` 接收原始字节，上限 64 MiB；`GET/HEAD /v1/files/download` 用 `http.ServeContent` 流式输出，支持 Range/条件请求；compress/extract 在 `state/work` 暂存后经 pipeline 落到目标；archive 限制沿用 `MaxEntries=5000`、`MaxFileBytes=128 MiB`、`MaxTotalBytes=512 MiB`。测试：`TestFileUpload*`、`TestFileDownload*`、`TestFileCompress*`、`TestFileExtract*`。 |
| P2b-5 | 完成 | `internal/api/nodes_proxy.go`、`nodes_upload.go`、`nodes_download.go`、`internal/bff/approval.go` | 写路由按精确 method/path allowlist 代理；BFF 删除浏览器 `X-Approval-Token` 并铸自己的 token；透传 `Idempotency-Key`/`If-Match`/`Content-Type`；上传 64 MiB、下载/SSE 不缓冲，保留 `Content-Length`/`Content-Disposition`/`ETag`/`Range`。测试：`TestAgentWriteApprovalTools`、`TestAgentWriteDeleteCarriesEmptyBody`、`TestAgentUpload*`、`TestAgentDownload*`、`TestAgentWriteBodyLimit*`。 |
| P2b-6 | 部分完成（审计列缺失，见 §4.9） | `internal/core/audit/nodesink.go`、`cmd/agent/main.go` | `NodeSink` 独立节点 hash 链，启动加载最后 hash，单 writer、批量队列、队列满丢弃并计数；hash 把 `client_id`/`node_id` 一并纳入，`request_id` 未单独入链；写事件经 `audit.MultiSink{LogSink,NodeSink}` 落到 `audit_logs`。测试：`TestNodeSinkWritesHashChainAndRedacts`、`TestNodeSinkContinuesChainAfterRestart`、`TestNodeSinkConcurrentEmitKeepsChain`、`TestNodeSinkSurvivesInsertFailure`。 |
| P2b-7 | 部分完成（chown/前端幂等见 §4.2、§4.3、§4.5） | `web/src/api/file.ts`、`web/src/views/file/useFileBrowser.ts`、`web/src/views/file/useFileTrash.ts`、`web/dist/**` | 新建/编辑/重命名/复制/移动/删除/恢复/清空/chmod/压缩/解压/上传均走 `/api/v1/files...`；覆盖写从 stat 取 etag；上传走 XHR 进度；409/428 有可读错误。`chown` 仍走旧 `/api/file/chown`；前端没有生成 `Idempotency-Key`。 |
| P2b-8 | 完成 | 本文件 | 命令全部通过；Docker 手工 smoke 覆盖写、审批、幂等、上传/下载/Range、compress/extract、审计链；无自动化 Docker E2E。 |

### 2.3 P2c 日志完整与收口

| 任务 | 状态 | 主要落点 | 行为与测试 |
|---|---|---|---|
| P2c-1 | 部分完成（无 journal/缓存/ETag，见 §4.4） | `internal/agentcore/api_logs.go` | 站点日志注册 `site_id`/`stream`，应用日志注册为 `app:*`；未知 source 404；不递归、不跟 symlink、不读 dot 文件。没有 journal source、30s 后台刷新和 source 列表 ETag；每次请求重扫目录。 |
| P2c-2 | 部分完成（无 reset 事件/429 限额，见 §4.9） | `internal/agentcore/api_logs_stream.go`、`internal/api/nodes_proxy.go` | SSE 首帧 200 行、按 offset 增量、15s ping、轮转/截断后重开并重发尾窗；`Cache-Control: no-cache`、`X-Accel-Buffering: no`；BFF `Stream` 不缓冲、双向取消。测试：`TestLogTailStream*`、`TestAgentLogStreamEndToEnd`。 |
| P2c-3 | 部分完成（无 since/ETag，见 §4.4） | `internal/agentcore/api_logs_analytics.go`、`api_logs.go` | `query` 在 2000 行尾窗内做大小写敏感子串过滤；`errors` 按指纹聚合成 ≤20 桶；`summary` 解析 nginx combined access，输出 status/top_urls/top_ips/hours/user_agents，`window` 只回显不改变读取窗口；非 access 源 422。测试：`TestLogSummary*`、`TestLogErrors*`、`TestLogQueryGrepIsCaseSensitive`。 |
| P2c-4 | 部分完成（日志读无审计点，见 §4.9） | `internal/agentcore/api_logs_audit.go` | `GET /v1/logs/audit` 支持 from/to/event/actor/page/size，读节点 `audit_logs`，默认 50、上限 200；无 db 时 503 `audit_unavailable`。测试：`TestAuditQuery*`、`TestAuditWebClientUsesV1Path`。 |
| P2c-5 | 完成 | `web/src/api/logs.ts`、`web/src/views/logs/useLogTail.ts`、`web/src/views/logs/components/*`、`web/dist/**` | sources/tail/query/errors/summary/audit 全切 `/api/v1/logs...`；`lifecycle` 与 `panel-backups` 保留旧 `/api/logs`；`useLogTail` 用 offset 续传；页面无旧 tail/query 读路径。 |
| P2c-6 | 未完成（偏差见 §4.5） | — | 旧 `/api/file/*`、`/api/logs/{sources,tail,query,errors,summary,audit}` 仍注册并可用，未返回 410；`file`/`logs` 模块的旧 HTTP/Tools 仍在；`chown`、`lifecycle`、`panel-backups` 未迁；未删除 `migrate.file.*`/`migrate.logs` flag（代码中未发现这些 flag 的 P2 分支）。 |
| P2c-7 | 完成（手工 smoke） | 本文件 | 全量构建/测试/lintarch 通过；Docker 手工 smoke 覆盖日志源、SSE 首帧、summary/errors、audit 200；E1–E11 没有自动化 Docker 用例。 |

### 2.4 能力落点

| 能力 | 状态 | 落点 | 备注 |
|---|---|---|---|
| 文件读 | 完成 | `internal/agentcore/api_files.go`、`api_files_search.go` | roots/list/stat/content/search；4 MiB content、1000 list。 |
| 文件写 | 完成 | `internal/agentcore/api_files_write.go`、`api_files_write_ops.go` | write/mkdir/rename/copy/chmod/delete/trash/restore/purge；ETag/If-Match/428/409。 |
| 上传/下载 | 完成（偏差 §4.1） | `api_files_upload.go`、`api_files_download.go`、`internal/api/nodes_upload.go`、`nodes_download.go` | 上传 64 MiB 同步缓冲；下载流式 + Range。 |
| 压缩/解压 | 完成 | `api_files_archive.go`、`internal/archive/` | zip/tar.gz；zip-slip/绝对路径/软链/硬链/设备节点拒绝。 |
| 回收站 | 完成 | `api_files_trash.go` | 删除进 `state/trash`；restore 原路径；purge 不可逆。 |
| owner | 部分完成（偏差 §4.6） | `internal/core/safety/pipeline/owner_unix.go`、`api_files_write_ops.go` | root 下 write/upload/mkdir/copy/compress/extract 顶层继承父目录 owner；trash restore 和非 root 未接。 |
| 审批 | 完成（BFF 自动签发，偏差 §4.2） | `pkg/approvaltoken/`、`internal/core/panelkey/`、`api_approval.go`、`internal/bff/approval.go` | token 绑定 node/client/tool/args_hash/exp；`approval_consumed` 一次性消费。 |
| 幂等 | 完成（偏差 §4.3） | `internal/agentcore/api_idem.go` | 同 key 回放、异 body 409、进行中 409；无清理任务。 |
| 审计 | 部分完成（偏差 §4.9） | `internal/core/audit/nodesink.go`、`api_logs_audit.go` | 写路径 hash 链 + audit 查询；日志读未写审计；节点表无 approval_jti/request_id 列。 |
| 日志读 | 完成（偏差 §4.4） | `api_logs.go`、`api_logs_stream.go` | sources/tail/query/SSE；无 journal、since、ETag。 |
| 日志分析 | 完成（window 仅展示） | `api_logs_analytics.go` | summary/errors 复用有界尾窗。 |
| BFF | 完成 | `internal/bff/`、`internal/api/nodes_proxy.go`、`nodes_upload.go`、`nodes_download.go` | 显式节点 + home 两种路径；JSON 缓冲、流式/SSE 不缓冲。 |
| 前端 | 完成（chown 见 §4.5） | `web/src/api/file.ts`、`logs.ts`、`web/src/views/{file,logs,site}` | 读/写/日志读均切 v1；站点日志用 v1 SSE。 |

## 3. 验证证据

### 3.1 环境

```text
go version go1.23.12 linux/amd64
GOROOT=/root/work/saopanel-git/.toolchain/go
GOPATH=/root/work/saopanel-git/.toolchain/gopath
GOCACHE=/root/work/saopanel-git/.toolchain/gocache
GOMODCACHE=/root/work/saopanel-git/.toolchain/gopath/pkg/mod
GOPROXY=https://goproxy.cn,direct
umask 022
```

### 3.2 构建

```bash
go build ./...
# exit 0，无输出
```

### 3.3 全量测试

```bash
go test ./... -count=1
# exit 0；所有包 ok，无 FAIL。
# 较长项：internal/modules/database 49.666s、internal/site 21.550s、
# internal/jobs 20.571s、internal/agentcore 14.675s、internal/auth 13.526s。
```

P2 相关包单独复跑：

```bash
go test ./internal/agentcore ./internal/api ./internal/bff ./internal/core/audit \
  ./internal/core/safety/pipeline ./internal/core/panelkey ./pkg/approvaltoken \
  ./pkg/agentapi -count=1
```

```text
ok  saopanel/internal/agentcore          14.667s
ok  saopanel/internal/api                 3.665s
ok  saopanel/internal/bff                 0.107s
ok  saopanel/internal/core/audit          0.052s
ok  saopanel/internal/core/safety/pipeline 0.026s
ok  saopanel/internal/core/panelkey       0.009s
ok  saopanel/pkg/approvaltoken            0.010s
ok  saopanel/pkg/agentapi                 0.003s
```

### 3.4 架构检查

```bash
go run ./internal/tools/lintarch
# lint-arch: 0 violation(s)，exit 0
```

### 3.5 前端

实现会话已通过（`pnpm build` 本次未重跑，按任务约定记录）：

```bash
cd web
pnpm typecheck
node scripts/lint-web.mjs
pnpm build
node --test scripts/file-ui.test.mjs scripts/logs-ui.test.mjs
```

本次复核结果：

```text
pnpm typecheck                        exit 0
node scripts/lint-web.mjs             lint-web: 0 violation(s)
node --test file-ui + logs-ui         tests 37 / pass 37 / fail 0
```

`web/dist` 已由实现会话重建；工作区中的 hash 资源增删是构建产物，不是 Docker 源文件改动。

### 3.6 Docker 手工 smoke（实现会话，本次未重跑）

以下结果是 P2 实现阶段在容器内 panel+agent 手工跑出的。本次证据整理只重跑了 Go
构建/测试/lintarch 和前端 typecheck/lint/UI 测试，**没有重跑 Docker，也没有重跑
`pnpm build`**；原始输出未保留，故这里只记录可复核的结论，不把它当作自动化回归。

| 场景 | 结果 |
|---|---|
| 文件 list/search | `GET /api/v1/files?path=...`、`GET /api/v1/files/search?...` 均 200。 |
| 日志 SSE 首帧 | `GET /api/v1/logs/tail/stream?...`（`curl -N`）首帧为 `event: lines`。 |
| 审批 key 晚发布 | agent 先启动、panel 后发布 `approval_keys.json`；下一次写成功，无需重启 agent。 |
| 幂等相同 snapshot | 同 `Idempotency-Key` 重试返回相同 `snapshot_id` 和 `Idempotent-Replayed: true`。 |
| 上传/下载/Range | 上传 200；下载字节一致，`Content-Length` 正确；`Range` 返回 206。 |
| compress/extract | 压缩 200；解压后文件树一致；zip-slip 条目被拒且目标无写入。 |
| audit_logs 链 | 写操作后 `audit_logs` 有行，`prev_hash/hash` 可复算。 |
| summary/errors | 200，桶数和统计在 fixture 上正确。 |
| `/api/v1/logs/audit` | 200，分页/过滤可用。 |

未在 Docker 里重跑：journald、日志轮转/断线重连、2 GiB 上传、浏览器真实 SSE 重连、
旧路径 410（因为 P2c-6 未实现）。

### 3.7 范围核对

```text
git status --porcelain=v1 | wc -l     309
git diff --stat | tail -1             134 files changed, 3555 insertions(+), 877 deletions(-)
```

- 未修改 Docker 源文件：`internal/modules/docker/*`、`internal/dockerctl/*`、
  `internal/agentcore/docker_*.go`、`pkg/protocol/docker*.go`、
  `web/src/views/docker/*`、`cmd/saopanel/docker_wire.go` 均无 diff。
- 未修改 `docs/plan/11`–`13`；`README.md` 的 3 行改动是此前文档索引，不是本次 P2 证据整理产生。
- 本文件与 `docs/plan/14-P2-实施任务.md` 顶部状态块是本次任务唯一写入；没有
  `git add`/`commit`。

## 4. 已知偏差

### 4.1 上传是 64 MiB 同步内存缓冲，不是 2 GiB 两阶段流式

- agent 只有 `POST /v1/files/upload?path=`，body 直接是文件内容；`fileUploadMaxBytes = 64 << 20`
  （`internal/agentcore/api_files_upload.go:29`），handler 用 `io.ReadAll` 一次性读入内存
  （`:103`）。
- 没有 plan 里的 `POST /v1/files/uploads` + `PUT /v1/files/uploads/{upload_id}`、
  `X-Upload-Token`、`upload_id`、临时文件边写边 SHA-256、1h TTL、2 GiB 上限。
- BFF 同样把整个 body 读进内存再转发（`internal/api/nodes_upload.go` 的
  `agentUploadBodyMax = 64 << 20`），所以一次上传在 panel 和 agent 各有一份缓冲。
- 影响：64 MiB 以上文件不可上传；大文件会抬高 panel/agent 内存；没有断点续传/重放保护。

### 4.2 审批由 BFF 自动签发，不是人工审批 UI；审批消费与业务写不同事务

- 浏览器写请求不携带 `X-Approval-Id`；BFF 直接读 `panelkey` 私钥铸造 token
  （`internal/bff/approval.go:58`），没有查 `approvals` 表、没有 actor 的批准记录校验。
- 因此 P2 的“审批”是**服务端自动签发的调用凭证**，不是 plan 里“人工批准后 BFF 才铸造”的
  流程；旧 `/api/approvals` UI 与 v1 文件写没有打通。
- `approval_consumed` 在 handler 之前消费（`internal/agentcore/api_approval.go` 的
  `consume`），handler 失败不会退回 jti；审批消费与文件写不在同一事务里，失败重试需要新的
  token。这是有意的 fail-closed，但与“消费与写同事务”的目标不同。
- 影响：任何已登录管理员会话都能让 BFF 为任意允许的写路径签发 token；审计里的
  `actor` 是会话用户名，但没有对应的“批准”记录可追溯。

### 4.3 幂等没有 TTL sweeper；同 key 并发后到者 409 不等待

- 中间件和表消费已完成（`internal/agentcore/api_idem.go`），scope 含
  `node_id+client_id+method+request_target+key`，同 key 同 body 回放，异 body 409。
- 没有后台清理任务；`expires_at` 只写不读：过期行仍占用唯一键，不能“过期后同 key 重新执行”，
  除非手工删表。代码注释也写明 `Expired rows are not swept in P2b-2`（`:25`）。
- 并发同 key 时后到者立刻 409 `idempotency_in_progress` + `Retry-After: 1`，不等待首个请求完成。
- `request_target` 直接用 `r.URL.RequestURI()`，没有按 plan 做 path/query 排序规范化；query
  参数顺序不同会被视为不同 scope。
- 前端没有生成 `Idempotency-Key`（`web/src/api/file.ts` 只有审批/写逻辑），所以 UI 的正常
  点击和重试不会自动获得幂等保护；只有显式带该头的客户端才会走回放。

### 4.4 日志无 journal source，query 不支持 since；summary window 只作展示

- `scanLogSources` 只扫 `log/sites/*.log` 和 `log/apps/*.log`；没有 journald source、
  `journal_unavailable` warning、固定 argv 的 journal reader。
- `/v1/logs/query` 只有 `source/grep/lines`，没有 `since/until`；`errors` 也没有 `since`。
- `/v1/logs/summary` 的 `window` 只回显/限幅（4/8 MiB），实际读取仍是 2000 行尾窗，
  不会按字节窗口读取。
- 补充：sources 每次请求重扫，没有 30s 缓存/`?fresh=1`/ETag；日志 JSON 端点没有 ETag/304；
  SSE 轮转时重发尾窗，但没有 `event: reset`，也没有第 5 条流的 429 `stream_limit`
  （`apiMaxLogStreams=4` 只是 capabilities 里的发布值）。

### 4.5 旧 `/api/file`、`/api/logs` 仍保留；chown/lifecycle/panel-backups 未迁；旧路径未 410

- `mountModuleHandlers` 仍挂载 `file`/`logs` 模块；`/api/file/*` 与
  `/api/logs/{sources,tail,query,errors,summary,audit}` 继续由 panel 本地实现服务，没有
  `410 deprecated_endpoint` 和 `details.replacement`。
- `chown` 仍走旧 `/api/file/chown`（`web/src/api/file.ts` 的 `fileOp('chown', ...)`）；
  `lifecycle`、`panel-backups` 仍走旧 `/api/logs`。
- `internal/modules/file`/`logs` 的旧 HTTP/Tools 未删除；`migrate.file.*`/`migrate.logs`
  的 P2 分支未发现（也没有回滚 flag 可用于切回旧写路径）。
- 影响：P2 结束时 panel 仍能直接读写节点文件和日志；旧脚本/书签继续可用；P2c-6 的“旧路径
  410 + 模块 slim”没有完成。

### 4.6 解压只顶层 chown；trash restore owner 未接；非 root 不继承 owner

- `extractOps` 只对解压出的顶层条目/目标目录用 `OpRestore` + `inheritOwner`；归档内嵌套
  文件和目录仍由 agent 进程（通常是 root）创建，不会逐层 chown
  （`internal/agentcore/api_files_archive.go` 的 `extractOps`）。
- `handleFileTrashRestore` 用裸 `pipeline.Op{Kind: OpRestore}`，没有 `UID/GID`，恢复出的
  文件保持 trash payload 的 owner，不继承原父目录/原文件 owner。
- `ParentOwner` 在非 root 时返回 `-1/-1`，pipeline 跳过 chown；这是有意的降级，但意味着
  非 root agent 下“上传后站点可读”不保证。
- 已覆盖：write/upload/mkdir/copy/compress/extract 顶层在 root 下继承父目录 owner，并有
  `internal/agentcore/api_files_owner_test.go`、`internal/core/safety/pipeline/owner_unix_test.go`
  覆盖。

### 4.7 站点日志已切 `/api/v1/logs/tail/stream`

- `web/src/views/site/components/LogsTab.vue` 使用 `tailUrl()`，即
  `/api/v1/logs/tail/stream`；站点日志页不再走旧 `/api/logs/tail`。
- 这是已完成项，不是缺口；保留在此是因为 plan 14 §4 把它列为 P2c 的检查点。

### 4.8 Docker 源文件未修改

- 本次 P2 没有改 `internal/modules/docker/*`、`internal/dockerctl/*`、
  `internal/agentcore/docker_*.go`、`pkg/protocol/docker*.go`、`web/src/views/docker/*`、
  `cmd/saopanel/docker_wire.go`。
- `web/dist/assets/docker-*.js` 的 hash 增删来自前端构建，不是 Docker 源码改动。

### 4.9 证据整理时补充核对

以下不在最初的 8 条清单里，但按代码/接口核对后确实与 plan 14 的验收项有差距：

1. **节点审计列缺失**：`migrations/node/0001_init.sql` 的 `audit_logs` 没有
   `approval_jti`/`request_id` 列，也没有 `migrations/node/0003_p2_audit.sql` 或
   `migrations/0042_panel_audit_index.sql`。`NodeSink` 写的是 P1 的列集合；
   `approval_consumed` 才有 `jti`，但审计行不能直接按 jti 关联审批。
2. **日志读没有审计事件**：`api_logs.go`/`api_logs_stream.go`/`api_logs_analytics.go` 没有
   `audit.Emit`；plan P2c-4 的 tail open/close、query、errors、summary、audit read 审计点未实现。
   当前只有 `pipeline` 的 `safety.write`/`safety.rollback*` 等写事件会进节点链。
3. **capabilities 元数据滞后**：`internal/agentcore/api_capabilities.go` 仍发布
   `auth.approval=false`；`files.features` 没有 `upload/download/compress/extract`；
   `logs.features` 没有 `errors/summary/audit`。客户端若按 capabilities 做功能门控，会看不到
   已实现的端点。
4. **没有自动化 Docker/E2E**：B1–B11、E1–E11 只有手工 smoke/单测，没有可重复的容器回归；
   `pnpm build` 也未在本次证据整理中重跑。

## 5. 下一步 P3 建议

按“先把 P2 收口，再扩面”的顺序：

1. **P2c-6 旧路径收口（优先）**：给 `/api/file/*`、`/api/logs/{sources,tail,query,errors,summary,audit}`
   加 410 + replacement；保留 `lifecycle`/`panel-backups`；删 `file`/`logs` 旧 HTTP/Tools；
   移除 `migrate.file.*`/`migrate.logs`；`chown` 要么补 v1 端点，要么在 UI 明确隐藏并记录回归。
2. **上传改两阶段流式**：`POST /v1/files/uploads` 创建 + `PUT` 带 `X-Upload-Token` 流式落盘，
   边写边 SHA-256，1h TTL，2 GiB 上限；BFF `Stream` 转发，不在 panel/agent 缓冲；补异常清理
   和重放测试。
3. **审批闭环**：接 `approvals` 表与 `X-Approval-Id`，人工批准后 BFF 才铸造；审批记录/审计行
   带 `approval_jti`/`request_id`；明确“消费后 handler 失败”的补偿或重试策略。
4. **幂等收口**：加每小时 TTL 清理；`lookup` 检查 `expires_at`；`request_target` 排序规范化；
   前端按用户动作生成一次 key 并在重试复用；并发同 key 的等待/409 语义写进契约。
5. **审计补列与日志审计**：加 `0003_p2_audit.sql`（`approval_jti`/`request_id` + 索引）和
   `panel_audit_index`；tail open/close、query、errors、summary、audit read 写节点链；
   明确敏感读清单，避免审计表被打爆。
6. **日志补齐**：journal source（固定 argv、不可用 warning）、`since/until`、ETag/304、
   30s source 缓存、SSE `reset` 事件和每节点 4 条流限额；补轮转/断线/429 的自动化测试。
7. **owner 收口**：trash restore 继承 owner；extract 嵌套条目逐层 chown；非 root 下明确
   “不继承”的可见提示/文档；补 root 容器回归。
8. **测试**：把 Docker smoke 固化成脚本/CI（B1–B11、E1–E11），至少覆盖并发写、审批重放、
   幂等回放、上传 sha 错误、zip-slip、重启后审计链、旧路径 410。

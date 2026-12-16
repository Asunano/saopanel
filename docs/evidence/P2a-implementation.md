# P2a 实施证据（file + logs 只读纵切）

日期：2026-12-04
基线：`9d4a759ac102fda92786378b3b43e53930e3ff33`（与 P1 相同；P2a 改动仍在工作区，未提交）
阶段：开发阶段，**无旧数据迁移/导入**。P2a 只保证新库和空/开发库；不读旧业务表、不做回填、
不做 in-place 兼容。

P2a 是 file + logs 纵切的只读段：agent 是文件树和日志注册表的执行/策略点，panel 只做鉴权、
节点解析、BFF 代理和 UI。写/上传/回收站/压缩/解压，以及日志 errors/summary/audit，
不在本段。

## 1. 结论

P2a 的只读主路径已完成：

- agent `GET /v1/files` 的 roots/list/stat/content/search 五个读端点可用；
  `GET /v1/logs` 的 sources/tail/tail-stream/query 可用。
- panel BFF 同时提供 `/api/nodes/{id}/v1/...`（显式节点）和 `/api/v1/...`（home）两种地址；
  旧 `/api/file`、`/api/logs` 保留。
- 文件页和日志页的**读**已切到 `/api/v1/...`；capabilities 增加 `files`、`logs` 两个只读域。
- `go build ./...`、`go test ./... -count=1`、`go run ./internal/tools/lintarch` 均通过；
  前端 `pnpm typecheck`、`node scripts/lint-web.mjs`、`pnpm build` 在实现会话已通过
  （本次证据整理未重跑）。

P2a 仍是**只读**：没有写/上传/删除/回收站/压缩/解压/下载端点，没有 journal 日志源，
logs query 没有 `since`。这些边界和与 plan 文本的差异集中在 §4。

## 2. P2a 完成情况

| 任务 | 状态 | 主要落地 | 行为与测试 |
|---|---|---|---|
| P2a-1 | 完成（包边界有偏差，见 §4.8） | `internal/agentcore/api_server.go:84`、`:131`；`cmd/agent/api.go` | `NewAPIServer` 从 `a.opts.Root` 构造 `policy.New(DataDir)`；数据根为空/相对时 `pol=nil`，文件与日志端点 fail closed 返回 503，不猜路径。文件/日志读都先过 policy，再 `Open`/`Lstat`。测试：`TestFileAPIFailClosedWithoutRoot`、`TestLogAPIFailClosedWithoutRoot`、`TestFileAPIProtectsPanelCredentials`。 |
| P2a-2 | 完成（content 契约有偏差，见 §4.1、§4.8） | `internal/agentcore/api_files.go`、`api_files_search.go`、`pkg/agentapi/files.go` | `roots` 只列 managed/workspace（不列 system，`TestFileRootsExcludeSystem`）；list 隐藏 dot entry、按名称排序、默认 200/最大 1000；stat 用 `Lstat`；content 读普通文件，≤4 MiB，超限 413；search 仅按 base name 递归匹配，命中后再次 policy 复查。错误码 `args_invalid`/`path_not_found`/`path_denied`/`payload_too_large`；测试覆盖坏路径、穿越、软链、隐藏文件、limit、4 MiB 边界。capabilities 的 `files` 域为 `read=true`、`write=false`、`features=[roots,list,stat,content,search]`、`approval=none`；`limits` 发布 `max_file_read_bytes=4 MiB`、`max_list_entries=1000`。 |
| P2a-3 | 完成（无 journal，见 §4.3） | `internal/agentcore/api_logs.go`、`files_tail.go` | 每次请求扫描 `log/sites/*.log`（id `site:<file>`）和 `log/apps/*.log`（id `app:<file>`），只注册普通 `*.log`，不把路径/unit 交给客户端；未知 source 统一 404 `log_source_not_found`。tail 从文件尾部按 32 KiB 块回读，默认 200 行、最大 2000 行，不整文件进内存。测试：`TestLogSourcesRegisteredOnly`、`TestLogTailBounded`、`TestLogSourceNotFound`、`TestLogQueryGrepIsCaseSensitive`。 |
| P2a-4 | 完成（query 无 since；tail/stream 分端点，见 §4.3） | `internal/agentcore/api_logs_stream.go`、`internal/agentcore/api_server.go` | `sources`/`tail`/`query` 是 JSON；`/v1/logs/tail/stream` 是 SSE，首帧最后 200 行，帧形如 `id:<offset>\nevent: lines\ndata:{offset,lines}`，之后每秒轮询增量、15s heartbeat，支持 `offset` 续传和轮转重开。测试：`TestLogTailStreamInitialThenFollow`、`TestLogTailStreamResumesFromOffset`、`TestLogTailStreamTailsAgainAfterRotation`、`TestLogTailStreamFrameBound`、`TestLogTailStreamRejectsBadOffset`。capabilities 的 `logs` 域为 `read=true`、`write=false`、`streaming=["sse"]`、`features=[sources,tail,query]`、`approval=none`；`limits` 发布 `max_log_lines=2000`、`max_log_bytes=4 MiB`、`max_log_streams=4`。 |
| P2a-5 | 完成（无 `migrate.*` 开关，见 §4.8） | `internal/bff/agentclient.go`、`internal/api/nodes_proxy.go`、`internal/api/router.go:195`、`cmd/saopanel/bff_wire.go`、`cmd/saopanel/serve.go` | `bff.Client` 新增 `Do`（JSON，4 MiB 响应上限）和 `Stream`（不缓冲）；两种路由形态都只接受 GET/HEAD，非读方法 405。BFF 用节点 token 访问 loopback，只转发 `If-None-Match`/`If-Modified-Since`/`Range`/`X-Request-Id`/`Accept`，不转发 Cookie/Origin/Referer。未知节点 404 `node_not_found`，无 home 409 `node_required`，agent 不可达 503，超时 504，响应超限 502。测试：`TestAgentReadProxiesNodeFiles`、`TestAgentReadHomeNode`、`TestAgentReadEndToEnd`、`TestAgentLogStreamEndToEnd`、`TestStreamDoesNotBuffer`、`TestDoRejectsOversizeBody`。 |
| P2a-6 | 完成文件/日志读切换（站点日志页未切，见 §4.3、§4.5） | `web/src/api/file.ts`、`web/src/api/logs.ts`、`web/src/views/file/useFileBrowser.ts`、`web/src/views/logs/useLogTail.ts`、`web/dist/**` | `getFileRoots`/`listFiles`/`statFile`/`readFile`/`searchFiles` 改到 `/api/v1/files...`；`listLogSources`/`queryLogs`/`tailUrl` 改到 `/api/v1/logs...`；`tailUrl` 返回 `/api/v1/logs/tail/stream`，`useLogTail` 监听 `event: lines`。写操作仍走 `/api/file/...` + approval。`pnpm typecheck`、`node scripts/lint-web.mjs`、`pnpm build` 已通过；`web/dist` 已重建（73 个旧 hash 删除、73 个新 hash 新增、`index.html` 更新）。 |
| P2a-7 | 完成手工验收（无自动化 Docker/E2E，见 §3.6、§4.5） | 本文件 | `go build ./...`、`go test ./... -count=1`、`go run ./internal/tools/lintarch` 通过；Docker 手工 smoke 覆盖文件 list/search、logs sources、SSE 首帧；无自动 Docker 用例。 |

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
# 本次输出中较长项：internal/modules/database 47.530s、internal/site 20.978s、
# internal/jobs 20.019s、internal/auth 14.146s。
```

P2a 相关包单独复跑：

```bash
go test ./internal/agentcore ./internal/api ./internal/bff ./internal/core/policy ./pkg/agentapi -count=1
```

```text
ok  saopanel/internal/agentcore      13.872s
ok  saopanel/internal/api             2.688s
ok  saopanel/internal/bff             0.106s
ok  saopanel/internal/core/policy     0.846s
ok  saopanel/pkg/agentapi             0.003s
```

### 3.4 架构检查

```bash
go run ./internal/tools/lintarch
# lint-arch: 0 violation(s)，exit 0
```

### 3.5 前端

实现会话已执行并通过（本次未重跑，按任务约定记录）：

```bash
cd web
pnpm typecheck
node scripts/lint-web.mjs
pnpm build
```

`web/dist` 已重建：旧 hash 资源删除 73 个、新 hash 资源新增 73 个，`index.html` 同步更新。
注意 `lint-web.mjs` 只做样式/组件规则检查，不运行 `file-ui.test.mjs`/`logs-ui.test.mjs`；
这两个脚本本次补跑均失败，原因见 §4.5。

### 3.6 Docker 手工 smoke（实现会话，本次未重跑）

以下结果是 P2a 实现阶段在容器内 panel+agent 手工跑出的。本次证据整理只重跑了 Go
构建/测试/lintarch，**没有重跑 Docker，也没有重跑前端 build**；原始输出未保留，故这里只记录
可复核的结果，不把它当作自动化回归。

- 容器内 panel + agent 同机运行，BFF 能解析 home 节点：
  - `GET /api/v1/files?path=/data/www` → HTTP 200；
  - `GET /api/v1/files/search?...` → HTTP 200；
  - `GET /api/v1/logs/sources` → HTTP 200；
  - `GET /api/v1/logs/tail/stream?...`（`curl -N`）→ 首帧为 `event: lines`。
- 该 smoke 覆盖的是只读主路径，不等于 P2a-7 计划里的全部场景；无 home 409、节点停止 503
  由单测覆盖（`TestAgentReadNoHomeNode`、`TestAgentReadMissingAddress`、
  `TestAgentReadBFFNotWired`），没有在 Docker 里重跑。
- 未验证：journald、日志轮转的 Docker 场景、浏览器真实 SSE 断线重连、`web/dist` 资源加载。

### 3.7 工作区

本文件与 plan 14 顶部状态块都是文档改动；P1/P2a 的产品代码仍在工作区，未提交。
本任务没有改代码/迁移/README/其他 docs，也没有 `git add`/`commit`。

```text
git status --porcelain=v1 | awk '{c[substr($0,1,2)]++} END {for (k in c) print k, c[k]}'
# ?? 140（含本文）、D 73（旧 web/dist hash）、M 53（P1/P2a 既有实现）

git diff --stat
# 126 files changed, 2193 insertions(+), 652 deletions(-)
# 这是工作区相对基线的全部已跟踪改动，不只 P2a；本文和 plan 14 是未跟踪文件，不计入。

git diff --check
# exit 0，无空白错误
```

## 4. 已知偏差与边界

### 4.1 文件 content：服务端 4 MiB、前端 1 MiB

- 服务端常量 `fileContentMaxBytes = 4 << 20`（`internal/agentcore/api_files.go:40`）。
  content 直接把普通文件读完；文件本身 `> 4 MiB` 或读取过程中增长到 `> 4 MiB` 都返回
  **413 `payload_too_large`**（`api_files.go:339`）。
- 计划的 `max_bytes` 查询参数没有实现：content 固定最多 4 MiB，没有“默认 1 MiB、硬上限
  4 MiB、5 MiB 参数返回 422”的分层。
- 前端 `MAX_READ_BYTES = 1 << 20`（`web/src/api/file.ts:162`）。它先取回完整响应（≤4 MiB），
  再按字符串长度截到 1 Mi，置 `truncated=true`，编辑器禁止保存（`FileEditorModal.vue:34`）。
  严格说这是 1 Mi 字符而非 1 MiB 字节；多字节文本的截断点会晚于 1 MiB。
- content 成功是 `application/octet-stream` 原始字节，不是 JSON 信封；失败才是 JSON 信封。
  没有 `etag`/`sha256`/`encoding`/304。计划的“content 返回 `{path,content,...}`、小文件完整
  etag、If-None-Match 304”没有落地；BFF 虽保留 ETag 透传，但文件端点不产生 ETag。

### 4.2 二进制预览、隐藏文件和目录条数

- agent 的 content 不判断文本/二进制，任何普通文件都按字节返回；前端 `readFile` 用
  `res.text()` 解码。`FileEditorModal` 仍保留旧的
  `args_invalid` + `/binary/` 分支（`FileEditorModal.vue:55`），但新端点不再产生该错误，
  这个分支实际是死代码。后果：二进制文件不再提示“二进制文件”，会按文本显示替换字符；
  是否恢复文本探测或改为只提供下载，留给 P2b/P2c 定。
- list 和 search 都跳过 `.` 开头的名字；list 不返回 dot entry，search 对 dot 目录直接
  `SkipDir`（`api_files.go:96`、`api_files_search.go:85`）。没有“显示隐藏文件”开关。
- 目录列表默认 **200** 条，`limit` 最大 **1000**（`api_files.go:35-36`）；超过时截断并置
  `has_more=true`。search 使用同一个 limit，达到上限置 `truncated=true`。
- `FileEntry` 实际字段是 `name/path/dir/size/mode/perm/mod_time`，没有 etag/encoding；
  `mod_time` 统一 UTC。

### 4.3 logs：since、journal、站点日志页

- `/v1/logs/query` 只接受 `source`、`grep`、`lines`；`since` 被忽略（`api_logs.go:84` 明确
  “does not parse `since`”）。前端 `queryLogs` 也刻意不发送 `since`
  （`web/src/api/logs.ts:270`），但 `LogQueryPanel.vue:43` 仍把 UI 的 since 传进来，实际无效。
  参数名是 `grep`，不是计划文本里的 `q`。
- 没有 journal source：`scanLogSources` 只扫描 `log/sites` 和 `log/apps`
  （`api_logs.go:147`），`LogSource.Kind` 只有 `file`；没有 `journalctl`，也没有
  `warnings`/`revision`/`fresh=1` 字段。容器内不会出现 journal 源。
- 站点详情的 `LogsTab.vue:61` 仍用旧 `EventSource('/api/logs/tail?...')`，没有切到
  `/api/v1/logs/tail/stream`；本次只切了独立日志页。
- tail 和 SSE 分成两个端点：`GET /v1/logs/tail` 返回 JSON（最后 N 行），
  `GET /v1/logs/tail/stream` 才是 SSE。计划文本把 `/v1/logs/tail` 直接写成 SSE；
  前端已按实现使用 `/tail/stream`，第三方客户端需要按实际路径接入。

### 4.4 旧 `/api/file`、`/api/logs` 仍保留

- 旧模块仍通过 `mountModuleHandlers` 挂在 `/api/file`、`/api/logs` 下
  （`internal/api/router.go:241`）。旧 `/api/file` 的 roots/list/read/search 和
  `/api/logs` 的 tail/query/summary/errors/lifecycle 等都没有删；P2a 只新增 BFF 路径，
  不做旧路径清理。
- 前端读已切到 `/api/v1`；写/上传/下载/回收站仍由 `web/src/api/file.ts` 走
  `/api/file/...` + approval。旧路径是当前写路径和回滚兜底，P2c 才按计划清理。
- 没有 `migrate.file.read`、`migrate.logs` 配置开关；因此 P2a 不能只改配置切回旧读路径。
  回滚要么恢复旧前端构建，要么让调用方直接访问旧 `/api/file`/`/api/logs`；见 §4.8。

### 4.5 `file-ui.test.mjs` / `logs-ui.test.mjs` 仍断言旧路径

- `web/scripts/file-ui.test.mjs` 仍断言 `request<FileRoots>('/api/file/roots')`、
  `/api/invoke`、`/api/file/download`；`logs-ui.test.mjs` 仍断言
  `/api/logs/query`、`/api/logs/tail` 和旧的错误包装。它们与 P2a 的新 `/api/v1` 客户端
  不一致。
- 本次直接运行：

  ```bash
  node web/scripts/file-ui.test.mjs   # exit 1（旧断言）
  node web/scripts/logs-ui.test.mjs   # exit 1（旧断言）
  ```

  需要由测试任务更新断言；`node scripts/lint-web.mjs` 不覆盖这两个脚本，所以“lint-web
  通过”不能替代它们。

### 4.6 `max_log_streams=4` 只是契约预算

- capabilities 发布 `max_log_streams=4`（`internal/agentcore/api_capabilities.go:23`），
  但 agent 不强制并发闸门：第 5 条 SSE 不会被拒绝，也没有 429。注释明确说这是客户端预算，
  per-node 限制留到 P2c 硬化。
- `max_log_bytes=4 MiB` 同样只是发布值：tail/query 按行数（≤2000）和 32 KiB 读取块约束，
  `writeAPIJSON` 没有按 4 MiB 截断日志响应；`maxJSONResponseBytes` 的检查只在 inventory
  路径（`api_inventory.go:252`）。SSE 另有单帧 64 KiB 上限（`api_logs_stream.go:38`），
  与 `max_log_bytes` 不是一个口径。超长行/大量长行仍可能产生超过 4 MiB 的日志 JSON。

### 4.7 P2a 只读；写路径仍在本地面板

- agent 侧只有 GET/HEAD 读端点；BFF 的 `proxyRequest` 也只允许 GET/HEAD
  （`internal/bff/agentclient.go:177`）。没有写、上传、删除、chmod、trash、archive、
  extract、download 端点。
- 文件页的新建/保存/重命名/复制/移动/删除/回收站/压缩/解压/上传仍走 panel 本地
  `/api/file/...` 和 `file.*` 工具 + approval；这些是 P2b 的范围。
- P2a 不改变 Docker/Redis/site 的 home fallback，也没有多节点 fanout 或节点选择 UI。

### 4.8 与 plan 文本的其它差异

以下差异不影响 P2a 只读链路可用，但会影响“按 plan 原文验收”的口径，单独列出：

- **没有 `internal/core/fileview` / `internal/core/logsource` 包**。文件读逻辑在
  `internal/agentcore/api_files.go`、`api_files_search.go`、`files_tail.go`；日志读逻辑在
  `api_logs.go`、`api_logs_stream.go`、`files_tail.go`。`internal/agentcore` 仍不 import
  `internal/modules/*`，所以 lintarch 是 0 violation；但 P2a-1/P2a-3 计划的 core 包边界和
  “旧模块改为 thin wrapper”没有落地，旧/new 对照测试也没有。P2b/P2c 若要复用读逻辑，
  需要再抽包。
- **没有 `migrate.file.read`/`migrate.file.write`/`migrate.logs` 开关**。`internal/config`
  没有这块，`deploy/config.example.yaml` 也没有；前端是硬切到 `/api/v1` 的。P2a-5 的
  A/B 回滚路径和 P2a-7 的“改配置回滚”没有实现。
- **files content 契约缩水**：没有 `max_bytes`、没有 JSON 信封、没有 etag/sha256/encoding、
  没有 If-None-Match/304；只有“原始字节 + 4 MiB 上限 + 413”。P2a-2 验收里的
  “默认 1 MiB、max_bytes=5<<20 422、小文件完整 etag”没有对应实现。
- **logs 契约缩水**：sources 只有 `{sources}`，没有 `warnings`/`revision`/`fresh`；
  query 没有 `since`，过滤参数叫 `grep` 不叫 `q`；tail 是 JSON，SSE 在 `/tail/stream`；
  capabilities 的 `logs.streaming` 是 `["sse"]`，不是计划示例的 `["tail"]`。
- **P2a-1 的旧/新对照测试没有**：`internal/modules/file` 没有新增
  `view_parity_test.go`，旧模块读逻辑也没有改成调用新 core。

## 5. 下一步（P2b）

P2b 接文件写：`PUT /v1/files/content`、目录/移动/复制/chmod/删除、trash restore/purge、
archives/extracts、uploads、download；所有写经 pipeline（precheck → snapshot → execute →
verify → audit），补审批 token + `approval_consumed`、`Idempotency-Key`、`If-Match`/409/428、
节点审计 `NodeSink`、BFF 写代理和前端写切换。

进入 P2b 前建议先把与 P2a 验收直接相关的差异定稿，避免写路径继承：

1. content 契约：是否补 `max_bytes`/JSON 信封/etag，还是明确“content 只做原始小文件预览、
   下载在 P2b”；
2. 回滚：是否补 `migrate.file.read`/`migrate.logs`，还是接受“恢复旧前端构建”的回滚方式；
3. 测试：更新 `file-ui.test.mjs`/`logs-ui.test.mjs` 的旧断言；
4. 结构：是否把 agentcore 里的读逻辑抽到 `internal/core/fileview`/`logsource`，供 P2b/P2c
   复用。

P2c 再收口：logs `since`、journal source、errors/summary/audit、site `LogsTab` 切换、
`max_log_streams` 并发闸门、旧 `/api/file`/`/api/logs` 清理与 E2E。

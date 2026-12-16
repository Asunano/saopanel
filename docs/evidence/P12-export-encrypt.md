# P12 导出加密与一致性（后端）

日期：2026-12-12  
工作树：`/root/work/saopanel-git`  
范围：项目备份包导出侧的可选密码加密、可选停止/恢复 Compose 项目、下载名与媒体类型、Agent/BFF DTO 与测试。  
未做：前端、部署、`git add`/`commit`、restore/import 端口逻辑、恢复 UI。

## 1. 交付概览

| 层 | 文件 | 内容 |
|---|---|---|
| 协议 | `pkg/protocol/docker_backup.go` | `DockerBackupExportRequest{password,stop}`、`ShouldStop()`（默认 true）、结果新增 `encrypted` |
| 导出器 | `internal/dockerbackup/export.go`、`export_consistency.go`、`export_publish.go`、`export_manifest.go` | 停止/恢复编排、`EncryptArchive` 包装、`.tar.gz.enc` 发布、`consistent` 与 warning |
| 名称安全 | `internal/dockerbackup/paths.go` | 归档名文法接受 `.tar.gz` / `.tar.gz.enc`，`ValidArchiveName` 供路由复用 |
| Compose 控制 | `internal/agentcore/docker_compose_backup_control.go` | `StopProject` / `StartProject`，只操作指定项目，不 `down`、不删容器/卷 |
| Agent API | `internal/agentcore/api_docker_backups.go`、`docker_backups.go` | 可选 JSON body、默认 `stop=true`、`.enc` 下载类型、审计只记 name/bytes/encrypted/consistent |
| Panel BFF | `internal/api/nodes_docker_backups.go` | 下载名接受 `.tar.gz.enc`；body 原样转发，不解析密码 |
| 测试 | `internal/dockerbackup/*_test.go`、`internal/agentcore/*backup*_test.go`、`internal/api/nodes_docker_backups_test.go` | 见 §5 |
| 兼容 | `routes_manifest.go`、`docs/design/agent-api.openapi.yaml` | 路由形状未变，未新增/删除路由 |

## 2. 导出请求与加密

`POST /v1/docker/backups/projects/{project}/export` 的 body 可选：

```json
{"password":"...", "stop":true}
```

- 空 body、`{}`、空密码 → 现状不变，写 `<timestamp>.tar.gz`，`encrypted:false`。
- 非空密码：
  1. 先按原流程写完整 `.tar.gz` 临时文件；
  2. 用现有 `dockerbackup.EncryptArchive` 流式包装到 `.tar.gz.enc` 临时文件；
  3. 删除明文临时文件；
  4. hard link 发布 `<timestamp>.tar.gz.enc`。
- 结果：

```json
{
  "project":"demo",
  "name":"20261212-101755.tar.gz.enc",
  "bytes":123,
  "sha256":"...",
  "encrypted":true,
  "manifest": { ... }
}
```

`bytes` / `sha256` 始终描述**最终发布的文件**（加密时是密文字节），不是中间 tar.gz。

密码处理：

- 只存在于请求 body 与内存；不写 manifest、不进归档、不进 URL、不进结果、不进审计。
- Agent 日志只记录 `name/bytes/encrypted/consistent`；测试用真实 `slog` handler 捕获并断言密码不出现。
- 请求体上限 8 KiB；未知字段用 `decodeStrict` 拒绝，避免 `passwrod` 之类拼写错误静默退化为明文导出。
- 空字符串按“不加密”处理；不会把空密码传给 `EncryptArchive`。

## 3. 一致性：stop / restart

`stop` 默认 **true**：

- 理由：P12 是迁移备份，用户明确要求数据一致；默认在线导出会让卷/bind 与运行中服务不一致，导入侧只能靠 warning 提示。
- 需要旧行为时显式传 `{"stop":false}`。

行为：

1. 校验项目名、项目目录、Docker 后端与 Compose 控制器。
2. `StopProject` 通过现有 `composeManager`：
   - 用 `dockerctl.ComposeProjects` 按 Compose 标签找到**该项目**；
   - 只有存在 `running` / `paused` 容器时才执行固定命令行的 `docker compose ... --project-name <project> ... stop`；
   - 不执行 `down`、不带 `--remove-orphans`、不带 `--volumes`，不按容器名或全局列表停止，因此不会影响无关容器；
   - 项目已完全停止时直接返回 `running=false`，不产生 CLI 调用。
3. 停止成功后，才读取 compose 文件、卷、bind 并写归档；`manifest.consistent=true`。
4. 归档发布后，若停止前有运行中的容器，`StartProject` 执行 `docker compose ... start`。恢复使用独立 10 分钟 context（`context.Background`），即使导出请求被取消也会尝试把项目拉回。Agent 的 HTTP 写 deadline 相应延到 40 分钟，Panel BFF 为 40 分钟 + 30 秒余量。
5. 停止失败：
   - 在写归档前返回错误；
   - 如果停止前判断为 running，会先 best-effort `start`，避免半停止状态；
   - 不发布任何 `.tar.gz` / `.tar.gz.enc`。
6. 重启失败：
   - 归档已经发布，错误信息包含归档名（`备份已生成 <name>，但项目重新启动失败`）；
   - 不删除已生成归档，操作者仍可下载并手动启动项目。

`manifest.consistent`：

- `stop=true` 且停止成功（含本来就没有运行容器）→ `true`。
- `stop=false` 或在线导出 → `false`，warning 明确写“在线导出……可能与运行中的服务不一致”。

## 4. 下载与名称安全

归档名文法：

```text
^\d{8}-\d{6}(?:-\d{1,3})?\.tar\.gz(?:\.enc)?$
```

- 生成器、`ArchivePath`、Agent 下载路由、Panel BFF 使用同一文法；Agent 通过导出的 `dockerbackup.ValidArchiveName` 复用，避免两套正则漂移。
- 仍拒绝：空名、`.`/`..`、`/`、`\`、控制字符、绝对路径、`.tar.gz.enc.enc`、`x.tar.gz.enc.tar.gz`、非时间戳名。
- 项目名继续走 `dockerctl.NormalizeProject`；归档必须是备份目录下的普通文件，拒绝 symlink。
- 下载：
  - `.tar.gz` → `application/gzip`
  - `.tar.gz.enc` → `application/octet-stream`
  - 两者都带 `Content-Disposition: attachment; filename="<name>"`、`Cache-Control: no-store`、`X-Content-Type-Options: nosniff`，支持 `HEAD` 与 `Range`。
- BFF 流式代理不重写 `Content-Type`/`Content-Disposition`；测试覆盖 `.enc`。

## 5. 测试

### `internal/dockerbackup`

- 明文回归：`TestExportPlainStillWritesTarGz`（`.tar.gz`、`encrypted=false`、`consistent=false`）。
- 加密往返：`TestExportEncryptedRoundTrip`
  - `.tar.gz.enc` 名称、`encrypted=true`、bytes/sha256 覆盖密文；
  - 密文不出现密码或 `manifest.json` 明文；
  - manifest 与结果 JSON 不含密码；
  - `ReadBundle(..., password)` 解出 bind，manifest/compose SHA 不变；
  - 空密码、错误密码均返回 `docker_backup_encrypted`。
- 一致性：
  - `TestExportStopBeforeReadAndRestartAfterPublish`：stop 先于读取；`consistent=true`；start 发生时归档已存在；
  - `TestExportStopQuiescentProjectNeedsNoStart`：已停止项目不 start；
  - `TestExportStopFailureAbortsBeforeArchiveAndRestarts`：停止失败不产生归档，且 best-effort 重启；
  - `TestExportStopWithoutComposeControlFails`：没有 Compose 控制器时拒绝“假装一致”；
  - `TestExportRestartFailureReportsPublishedArchive`：重启失败报错但仍保留归档。
- 名称：`TestArchiveNameGrammarAcceptsOnlyPlainOrEncrypted` 覆盖正反例。

### `internal/agentcore`

- `TestDockerBackupExportDefaultsStopAndAcceptsPassword`
  - 空 body → `stop=true`、密码为空；
  - `{"password":"...","stop":false}` 原样传给后端；
  - 响应与 agent 日志均不含密码；
  - 结果 `encrypted=true`。
- `TestDockerBackupExportRejectsBadBody`：坏 JSON、未知字段、尾随 JSON → 422 `docker_request_invalid`，后端 0 调用。
- `TestDockerBackupEncryptedDownloadContentType`：`.tar.gz.enc` 下载 200、`application/octet-stream`、正确 disposition。
- `TestComposeStopProject*`：
  - 只 stop/start 指定项目，不出现 `down` / `--remove-orphans`；
  - 已停止项目 0 次 CLI；
  - 停止失败返回 `running=true` 供上层重启；
  - 不存在的项目视为 quiescent，不影响其他项目。

### `internal/api`（BFF）

- `TestAgentDockerBackupExportForwardsPasswordAndStop`：body 原样转发、审批仍为 `docker.backup`/write、响应不回显密码。
- `TestAgentDockerBackupEncryptedDownload`：BFF 接受 `.tar.gz.enc`，透传 `application/octet-stream`。
- 路径穿越用例新增 `.enc` 变体（双 `.enc`、`.enc.tar.gz`），0 次 BFF 调用。

## 6. 验证命令与结果

```bash
export PATH=$PWD/.toolchain/go/bin:$PATH GOROOT=$PWD/.toolchain/go \
  GOPATH=$PWD/.toolchain/gopath GOCACHE=$PWD/.toolchain/gocache \
  GOMODCACHE=$PWD/.toolchain/gopath/pkg/mod GOPROXY=https://goproxy.cn,direct
```

已执行：

```bash
go build ./...                                      # ok
go vet ./internal/dockerbackup ./internal/agentcore ./internal/api ./pkg/protocol ./pkg/agentapi  # ok
go run ./internal/tools/lintarch                    # lint-arch: 0 violation(s)
go test ./internal/dockerbackup -count=1            # ok
go test ./internal/agentcore -count=1               # ok
go test ./internal/api -count=1                     # ok
go test ./pkg/protocol ./pkg/agentapi -count=1      # ok
```

全仓验证：

```bash
umask 022; go test ./... -count=1
```

结果见 `/tmp/p12-export-fulltest3.log`：85 个包 `ok`，0 个 `FAIL`，退出码 0（包含同工作树并行落地的 restore 端口/uid-gid 改动）。

## 7. 明确未做 / 限制

- 未修改前端（`web/` 无任何改动），没有密码输入、进度或下载按钮。
- 未修改部署、systemd、`panel.yaml`。
- 未做 `git add`/`git commit`。
- 未修改 restore/import 的端口、uid/gid、回滚或端口覆盖逻辑。
- 导出仍是同步请求（30 分钟预算），stop 期间项目不可用；大镜像导出会延长停机时间。
- 停止/启动依赖 Compose CLI 与项目文件；没有面板 compose 文件的项目导出仍会失败（与 P12-1 一致）。
- 密码只保护归档内容，不改变 `docker.backup` 审批/权限；下载仍只有管理员。
- 不提供密码强度校验、找回、密钥轮换；密码丢失即无法解密。
- 仍不包含容器内存/可写层、绝对 bind、匿名卷、plugin 卷等 P12-1 限制。

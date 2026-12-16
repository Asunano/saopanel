# P12 导入/恢复后端实施证据

工作树：`/root/work/saopanel-git`
范围：P12-3 导入与恢复后端（读取器/校验、恢复服务、上传与导入 API、BFF 路由、manifest/OpenAPI、测试）。
未做：前端、部署、`git add`/`commit`；未跑真实 Docker（全部用 fake Engine 数据）。

## 1. 交付概览

| 层 | 文件 | 内容 |
|---|---|---|
| 格式读取/校验 | `internal/dockerbackup/read.go`、`read_entries.go`、`read_manifest.go`、`bindcheck.go`、`extract.go`、`disk.go`、`crypt.go` | 只接受 `saopanel-docker-backup/v1`；manifest 先读先校验；逐文件 SHA256；安全 tar 解包；磁盘余量守卫；可选加密容器 |
| 恢复服务 | `internal/dockerbackup/restore.go`、`restore_steps.go`、`preflight.go`、`ports.go` | 架构预检 → 冲突预检 → 镜像/卷/bind/compose/可选 up；事务回滚 |
| 协议 | `pkg/protocol/docker_backup_import.go`、`pkg/agentapi/docker_backup_import.go`、`pkg/protocol/docker.go` | 导入状态/恢复请求/冲突结构；新增 `docker_backup_conflict`、`docker_backup_encrypted` 两个稳定错误码 |
| Agent API | `internal/agentcore/api_docker_backup_imports.go`、`docker_backup_import*.go`、`docker_backup_import_wire.go` | 分片导入会话、完成校验、同步恢复、状态/取消；`agentDocker` 接线 |
| 路由契约 | `internal/agentcore/routes_manifest.go`、`docs/design/agent-api.openapi.yaml`（`scripts/gen-openapi` 重新生成） | 6 条新路由，approval/豁免与媒体类型已登记 |
| Panel BFF | `internal/api/nodes_docker_backup_imports.go` + `nodes_docker_backups.go` 分派 | 同一 `/api/v1` 与 `/api/nodes/{id}/v1` 双形态；chunk 不缓冲 |
| 测试 | `internal/dockerbackup/*_test.go`、`internal/agentcore/*backup_import*_test.go`、`internal/api/nodes_docker_backup_imports_test.go` | 见 §7 |

## 2. 包读取与校验（不可信输入）

- 只接受 `format == "saopanel-docker-backup/v1"`；其它版本 422 `docker_backup_invalid`。
- `manifest.json` 必须是**第一个** tar 条目、≤1 MiB、只出现一次；缺失/重复/非首条即失败。
- manifest 逐项校验后才允许写入 staging：
  - 项目名走 `dockerctl.NormalizeProject`；`source.arch` 必填（否则无法做架构预检）；
  - compose 文件白名单：`compose.yaml`、`.env`、`docker-compose.override.yml`、`compose.override.yaml`；
  - 镜像归档必须 `images/<单段>.tar`，卷必须 `volumes/<单段>.tar.gz` 且 `driver=local`；
  - bind 归档必须 `binds` 或 `binds/<相对路径>`，源路径不得绝对/越界；
  - SHA256 必须是 64 位十六进制，大小/文件数非负。
- 条目策略（`checkEntryType`）：
  - 只允许普通文件和目录；符号链接、硬链接、字符/块设备、FIFO、其它类型全部拒绝；
  - 任何 `setuid/setgid/sticky` 位（`mode & 0o7000`）拒绝；
  - 绝对路径、反斜杠、控制字符、空段、`.`、`..` 直接拒绝；**不做 `path.Clean` 归一化**（`a/../b` 不是 `b`，直接报错）；
  - join 之后再 `pathWithin` 复核一次，双重防越界。
- 未在清单中声明的条目、清单声明但归档缺失的条目都失败；条目数上限 `200000`。
- 每个文件边写边算 SHA256，与清单不符立即失败；staging 目录整体删除。
- bind 完整性：按导出器的确定性清单摘要（kind/name/mode/uid/gid/size + 文件字节，按条目顺序）增量重建，比对 `sha256/bytes/files` 三项。为此把导出侧 `bindDigest` 的目录尺寸固定为 0（目录 `info.Size()` 不在 tar 头里，否则导入无法复算）；P12 全部文件尚未提交，无历史兼容包袱。
- 磁盘守卫：`MaxBytes=0`（不设产品上限），但每次写入按实际字节数累计，超过 `free - 256 MiB` 即失败；每 64 MiB 重新 `statfs`。解压后总量同时受磁盘余量约束。
- 卷 tar.gz 是**嵌套不可信归档**，用同一套条目策略/名字检查/磁盘守卫解到 Docker 报的 `Mountpoint`。

## 3. 可选加密（已实现并测试，导出侧尚未接线）

格式（v1，整数大端）：

```text
magic      19B  "SAOPANEL-BACKUP-ENC"
version     1B  0x01
chunk size  4B  4096..64 MiB
salt       16B
frames     n × ( 4B 密文长度 | 12B nonce | 密文 )
```

- 密钥：Argon2id(password, salt, t=3, m=64 MiB, p=4, keyLen=32)；分块 AES-256-GCM，AAD = version 字节 + 帧序号(uint64)。帧序绑定可发现重排/丢失；尾部截断由内层 gzip CRC 兜底。
- 无 magic = 明文；有 magic 且无密码 → 422 `docker_backup_encrypted`「需要密码」；密码错误 → 同码「密码错误或加密归档已损坏」；只有头没有帧 → 失败。
- 密码只在 `POST .../complete` 的 body 里出现一次，不写 manifest、不进 URL、不进日志、不回显。
- 密码问题（缺失/错误）**保留会话与暂存字节**：读取器只删除自己的解压树，浏览器可用正确密码重试 `complete`，不必重新上传几十 GB；其它校验失败才把会话置 `failed` 并删字节。
- 已验证：`EncryptArchive`（供导出侧未来接线与测试用）+ 读取器往返；见 `TestEncryptRoundTrip`、`TestEncryptWrongPassword`、`TestEncryptTruncated`、`TestReadBundleEncrypted`。
- **未完成**：导出 API/UI 的密码输入尚未接线（当前导出仍写明文 `.tar.gz`），因此产品内暂时没有产生加密包的入口；导入已能读未来导出的加密包。

## 4. 恢复服务

顺序（失败即回滚）：

1. 预检（不写任何数据）：架构、项目目录/项目映射、卷、镜像 tag、bind 目标、宿主端口。
2. 创建 `ComposeRoot/<project>`（0750，必须不存在）。
3. bind：从 staging **rename** 到项目目录的相对路径；`./data` 只取归档前缀 `binds/data`，compose 源的书写形式不参与落盘；`binds`（项目根）逐子项 merge。
4. 镜像：`docker load` 本地 tar，**不 pull**（`RestoreDocker` 接口根本没有 pull 方法）；加载后按 tag `InspectImage` 校验 ID 与实际平台。
5. 卷：`docker volume create` → `InspectVolume` 取 `Mountpoint`（必须是绝对普通目录、非符号链接）→ 解压卷 tar。
6. compose：重新读 staging 文件、复核 SHA256、`O_EXCL` 写 0600，最后 `fsync`。
7. 持久化项目目录映射（默认目录）。
8. 可选 `compose up -d --remove-orphans`（`start=false` 为默认）。

回滚只删**本次新建**的东西：新建的项目目录 `RemoveAll`、本次 `CreateVolume` 的卷 `RemoveVolume(force)`；镜像保留（已验证、可复用）；已存在的卷/目录绝不进入事务清单。`compose up` 失败也会回滚目录与本次卷，并把清理失败写入 `rollback_errors`。

冲突策略：

| 类型 | 默认 | 可选 |
|---|---|---|
| 项目目录 / 项目映射 | 409 `docker_backup_conflict`，列出冲突 | 用 `project` 改名导入 |
| 命名卷 | 409 | `volume_policy=skip` 跳过并在结果里记 `skipped` |
| 镜像 tag 指向不同 ID | 409 | 同 ID 视为已存在，跳过 load |
| bind 目标已存在 | 409 | 无覆盖选项 |
| 宿主端口被占 | 409 | 无自动改端口（计划 §15.3 的端口编辑 UI 属前端阶段） |
| 源架构/镜像平台不匹配 | 409 | 拒绝，不做跨架构转换 |

## 5. API / 审批 / 审计

Agent：

| 方法 | 路径 | 审批/豁免 | 说明 |
|---|---|---|---|
| `POST` | `/v1/docker/backups/imports` | `docker.backup` / write | 201，`Location`；声明 filename/size/sha256 |
| `PUT` | `/v1/docker/backups/imports/{id}/chunks/{index}` | `upload-session` 豁免 | 顺序分片，8 MiB，按 offset 落盘 |
| `POST` | `/v1/docker/backups/imports/{id}/complete` | `upload-session` 豁免 | 校验大小/SHA、读取并校验整个归档；`{password?}` |
| `GET` | `/v1/docker/backups/imports/{id}` | read | 状态、manifest、冲突、恢复结果 |
| `DELETE` | `/v1/docker/backups/imports/{id}` | `stop-loss` 豁免 | 取消并删除暂存 |
| `POST` | `/v1/docker/backups/imports/{id}/restore` | `docker.backup.restore` / write | 同步恢复，冲突时 409 + `details.conflicts` |

- 会话状态：`open → ready → restoring → done|failed`；`cancelled`；24h 过期清理（含 `.part` 与解压树），单节点并发 2 个。
- 一个会话只允许一次恢复（`Claim` 只接受 `ready`）；重试需重新上传/重新 `complete`，避免同一 staging 被并发恢复两次。
- 审计事件：`docker.backup.import`、`docker.backup.import.verify`、`docker.backup.import.cancel`、`docker.backup.restore`。
- 恢复是同步的（与导出一致，30 分钟预算），已在路由注释与本文档中标注；任务化 202 留给后续。

Panel BFF：

- `internal/api/nodes_docker_backup_imports.go` 先于项目导出路由分派，双形态挂载 `/api/v1/docker/backups/imports...` 与 `/api/nodes/{id}/v1/docker/backups/imports...`。
- 管理员 + `docker.enabled` 门禁；init 铸 `docker.backup`(write)，restore 铸 `docker.backup.restore`(write)；chunk 直接把 `r.Body` 交给 BFF，不缓冲；complete/cancel 由会话 id 授权。
- 路径只接受 32 hex 导入 id、纯数字 chunk 序号；`..`、编码斜杠、非法 id 在 BFF 层 404，不会产生 BFF 调用。

## 6. 兼容性与行为变化

- `bindDigest` 的目录尺寸改为 0（见 §2），导出与导入现在可以互相校验。
- 未改动导出 API/格式版本；`saopanel-docker-backup/v1` 继续使用。
- `dockerHTTPStatus` 新增：`docker_backup_conflict → 409`、`docker_backup_encrypted → 422`。

## 7. 测试矩阵

`internal/dockerbackup`（`go test ./internal/dockerbackup/`）：

- 明文包：`TestReadBundleRoundTrip`（真实导出器产包 → 读取/解出 bind、镜像、`.env`）；`TestRestorePlainBundle`（镜像 load、卷落数据、compose 0600、`up` 调用）。
- 不拉镜像：`RestoreDocker` 接口无 pull；`TestRestorePlainBundle` 断言只调用一次 `LoadImage`；`TestRestoreKeepsMatchingImage` 断言同 ID 时不重复 load。
- 路径穿越/坏包：`TestReadBundleRejectsUnsafeEntries`（`..`、绝对路径、symlink、hardlink、设备、setuid、未声明条目）；`TestExtractVolumeTarRejectsTraversal`；`TestReadBundleRejectsCorruptHash`；`TestReadBundleRejectsManifestDrift`（format/项目名/arch/compose/卷 driver/bind 前缀/镜像路径）。
- 架构不匹配：`TestRestoreRejectsArchMismatch`、`TestPlatformMatches`。
- 冲突：`TestRestoreRejectsImageTagConflict`、`TestRestoreVolumeConflictAndSkip`（默认拒绝 + skip 不覆盖原数据）、`TestRestoreRejectsExistingProject`、`TestComposeHostPorts`/`TestPortConflictsUseProbe`。
- 回滚：`TestRestoreRollsBackNewObjectsOnly`（up 失败 → 删本次目录+本次卷、保留镜像）、`TestRestoreSkipRollbackKeepsExistingVolume`（不删已有卷）。
- 磁盘：`TestReadBundleDiskGuard`。
- 加密：`TestEncryptRoundTrip`、`TestEncryptWrongPassword`、`TestEncryptTruncated`、`TestEncryptRequiresPassword`、`TestReadBundleEncrypted`、`TestReadBundleEncryptedNeedsCrypto`。

`internal/agentcore`：

- 路由线：`TestBackupImportInitRoute`、`TestBackupImportChunkAndComplete`、`TestBackupImportStatusAndCancel`、`TestBackupImportRestoreRoute`、`TestBackupImportRestoreConflictDetails`、`TestBackupImportBackendMissing`、`TestBackupImportInitFieldErrors`。
- 会话线：`TestBackupImportSessionHappyPath`（create→chunk→complete→claim→finish，二次 claim 拒绝）、`TestBackupImportChunkOrdering`（乱序/越界/两片）、`TestBackupImportHashMismatchFails`（校验器不运行、状态 failed、不可恢复）、`TestBackupImportVerifierFailureAndCancel`、`TestBackupImportRejectsBadMetadata`、`TestBackupImportPurgeRemovesExpiredFiles`。
- 契约：`TestRouteManifestInvariants`、`TestRouteManifestRouterCoverage`、`TestRouteManifestCoversPathConstants`、`TestRouteManifestOpenAPI(Shape)`（OpenAPI 已重新生成）。

`internal/api`：

- `TestAgentBackupImportInit`（approval `docker.backup`/write、path、body）、`TestAgentBackupImportChunk`（无审批、body 原样转发）、`TestAgentBackupImportCompleteAndStatus`、`TestAgentBackupImportCancelAndRestore`（restore approval `docker.backup.restore`）、`TestAgentBackupImportRejectsBadShapes`（0 次 BFF 调用）、`TestAgentBackupImportAdminGate`。

## 8. 验证命令与结果

```bash
export PATH=$PWD/.toolchain/go/bin:$PATH GOROOT=$PWD/.toolchain/go \
  GOPATH=$PWD/.toolchain/gopath GOCACHE=$PWD/.toolchain/gocache \
  GOMODCACHE=$PWD/.toolchain/gopath/pkg/mod GOPROXY=https://goproxy.cn,direct

go build ./...                      # ok
go vet ./internal/dockerbackup/ ./internal/agentcore/ ./internal/api/ ./pkg/protocol/ ./pkg/agentapi/   # ok
go run ./internal/tools/lintarch    # lint-arch: 0 violation(s)
./scripts/gen-openapi               # 重新生成 docs/design/agent-api.openapi.yaml
./scripts/check-openapi             # ok
go test ./internal/dockerbackup/ -count=1    # ok (~2s)
go test ./internal/agentcore/ -count=1       # ok (~41s)
go test ./internal/api/ -count=1             # ok (~38s)
```

全仓 `go test ./... -count=1`：84 个包 `ok`，1 个失败，即 `internal/backup` 的
`TestCreateAndStageRoundTrip`（期望 0640，实际 0600）外全部通过。该失败与 P12 无关：它是
`internal/backup` 自己的解压测试，依赖 umask；本机 `umask=0077` 把 0640 掩成 0600，
该包在本工作树里只有一处注释改动。P12 的解压器在写完内容后显式 `chmod`，不受 umask 影响。

## 9. 剩余工作 / 明确未做

1. 导出侧密码：`EncryptArchive` 已有并有测试，但 `POST /v1/docker/backups/projects/{project}/export` 与前端没有密码字段/入口；因此产品内暂时只能导入外部生成的加密包。
2. 恢复目标目录固定为默认 `ComposeRoot/<project>`；不支持恢复到自定义目录（自定义目录需 agent DB 映射与更细的冲突规则）。
3. 端口冲突只报告，不改写端口；计划 §15.3 的“改端口/随机可用端口”属前端 + 恢复配置阶段。
4. 恢复为同步调用（30 分钟预算），没有 job/202 进度流；取消上传支持，取消恢复不支持。
5. 外部网络/外部卷、绝对 bind、匿名卷、build 服务：继续沿用导出侧 `unsupported[]`，恢复不自动创建外部对象；`up -d` 可能因外部网络缺失失败并触发回滚。
6. bind/卷的 uid/gid 未 chown（按运行用户落盘），模式位原样恢复；归档不含 ACL/xattr。
7. 端口预检是 bind 探测，存在 TOCTOU（真正绑定发生在 compose up）；仅作预检提示。

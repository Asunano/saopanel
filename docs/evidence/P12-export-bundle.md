# P12-1 项目备份包导出 + 下载（后端）

日期：2026-12-12  
范围：`docs/plan/24-Docker-项目备份迁移.md` §1–§15 的 P12-1 垂直切片。  
未做：导入、加密、前端、部署、git commit。

## 1. 完成内容

### 1.1 归档格式 v1

新增 `internal/dockerbackup`，格式常量：

```text
saopanel-docker-backup/v1
```

归档结构：

```text
manifest.json
compose/
  compose.yaml
  .env                     # 存在才写入
  docker-compose.override.yml
  compose.override.yaml
images/
  <image-key>.tar
volumes/
  <volume-name>.tar.gz
binds/
  <project-relative-path>/...
```

`manifest.json` 字段（`pkg/protocol/docker_backup.go`）：

```json
{
  "format": "saopanel-docker-backup/v1",
  "created_at": "RFC3339Nano",
  "source": {"hostname":"...","panel_version":"...","docker_version":"...","arch":"amd64"},
  "project": "demo",
  "project_dir": "/opt/saopanel/docker/compose/demo",
  "services": ["web"],
  "files": [{"path":"compose/compose.yaml","sha256":"...","bytes":123}],
  "images": [{"ref":"...","refs":["..."],"id":"sha256:...","digest":"sha256:...","platform":"linux/amd64","archive":"images/x.tar","sha256":"...","bytes":123}],
  "volumes": [{"name":"...","driver":"local","archive":"volumes/x.tar.gz","sha256":"...","bytes":123}],
  "binds": [{"source":"./data","archive":"binds/data","mode":"0755","uid":0,"gid":0,"sha256":"...","bytes":123,"files":1}],
  "compose_sha256": "...",
  "consistent": false,
  "warnings": ["..."],
  "unsupported": ["..."]
}
```

说明：

- `files[].sha256` 是 compose 侧文件字节哈希。
- `images[].sha256` 是 `docker save` tar 的字节哈希。
- `volumes[].sha256` 是 volume `.tar.gz` 压缩文件字节哈希。
- `binds[].sha256` 是确定性目录清单哈希：按归档名排序，覆盖类型、路径、权限、uid/gid、大小和普通文件内容。导入方可据此校验解包前数据。
- `consistent` 当前固定为 `false`：本切片为在线导出，不停止项目。

### 1.2 导出行为

- 项目目录由 agent 的 `composeManager.projectDir` 解析（默认 `<root>/docker/compose/<project>`，也支持已持久化的自定义目录），面板不传路径。
- compose 解析读取 `services[*].image`、`services[*].volumes` 和顶层 `volumes`。
- 镜像：
  - 新增 `dockerctl.InspectImage`，取 image ID、RepoDigests、OS/Architecture/Variant。
  - 通过现有 `dockerctl.ExportImage` 写 `images/<key>.tar`。
  - 按 image ID 去重，digest 作为兜底；同一个 ID 被多个服务引用时只导出一份 tar，`refs` 记录全部引用。
- 命名卷：
  - 新增 `dockerctl.InspectVolume`，只接受 `Driver == local`。
  - 使用 Docker 返回的 `Mountpoint`，直接流式打包其内容为 `volumes/<name>.tar.gz`。
  - 不硬编码 `/var/lib/docker`。
  - 解析顶层 `volumes.<key>.name`，否则使用 compose 的 `<project>_<key>` 规则。
  - 不存在或非 local driver 的卷写入 `unsupported`，不终止导出。
- 相对 bind：
  - 只打包项目目录内的相对源（`./data`、`../` 越界拒绝）。
  - `EvalSymlinks` 后再次检查仍在项目目录内。
  - 符号链接、特殊文件跳过并写入 `warnings`。
  - 保留 mode/uid/gid。
  - 绝对 bind 默认不打包，写入 `unsupported`（external）。
- 归档：
  - 写到 `<root>/docker/backups/projects/<project>/<YYYYMMDD-HHMMSS>.tar.gz`。
  - 先写临时文件，成功后用 hard link 发布，不覆盖同秒已有文件；同秒冲突追加 `-1`、`-2`。
  - 失败清理临时/暂存文件，不留下半成品最终归档。

### 1.3 API

Agent：

```text
POST /v1/docker/backups/projects/{project}/export
GET  /v1/docker/backups/projects/{project}/archives/{name}/download
```

Panel BFF（两种地址形状）：

```text
POST /api/v1/docker/backups/projects/{project}/export
POST /api/nodes/{id}/v1/docker/backups/projects/{project}/export
GET  /api/v1/docker/backups/projects/{project}/archives/{name}/download
GET  /api/nodes/{id}/v1/docker/backups/projects/{project}/archives/{name}/download
```

- 下载支持 `HEAD` 和 `Range`（`http.ServeContent`），流式代理，不进入 4 MiB buffered Docker read proxy。
- 下载响应：`Content-Type: application/gzip`、`Content-Disposition: attachment`、`Cache-Control: no-store`、`X-Content-Type-Options: nosniff`。
- 路由已加入 `internal/agentcore/routes_manifest.go`，并重新生成
  `docs/design/agent-api.openapi.yaml`（`scripts/gen-openapi`）。

### 1.4 审批、权限、审计

- 审批工具：`docker.backup`，风险类 **write**。
- 理由：导出虽然只读取项目，但会写一个新的归档文件；按 read 处理会让只读客户端产生主机文件，因此选择 write。
- Panel BFF：
  - `adminOK` 管理员检查；
  - `dockerEnabledGate`（`docker.enabled`）；
  - 审批 token 由 BFF 签发，`docker.backup` 为 write。
- Agent：
  - 导出写入前校验审批 token；
  - 审计事件 `docker.backup.export`，记录 project/name/bytes；
  - 下载是读，无审批 token。
- 未新增/修改 `docker.manage` 工具动作；没有改变原有 Docker 行为。

### 1.5 同步 vs Job

本切片选择**有界同步导出**，不是 202 job：

- 原因：先把完整垂直切片（导出 + 下载）做完；不引入新的 job 存储、进度、取消和恢复状态。
- Agent handler 将 HTTP 写 deadline 延长到 30 分钟，并用 30 分钟 `context.WithTimeout` 约束实际工作。
- Panel BFF 超时为 30 分钟 + 30 秒 margin。
- 已知代价：大项目会占用一个 HTTP 请求；无进度、无取消、无并发锁。Job 化留给 P12-3/后续。

### 1.6 路径安全

- 项目名：`dockerctl.NormalizeProject`（封闭字符集）。
- 归档名：`^\d{8}-\d{6}(?:-\d{1,3})?\.tar\.gz$`（生成器与下载共用）。
- 项目目录必须绝对路径、存在、是普通目录；归档必须是备份目录下的普通文件，不允许 symlink。
- 下载路由只接受单段 project 和单段 name；拒绝 `/`、`\`、`.`、`..`、控制字符和百分号编码后的越界。
- 归档条目名再次经过 `safeArchiveName`，拒绝绝对路径、反斜杠、`.`/`..` 段。
- 相对 bind 在 `filepath.Clean` 和 `EvalSymlinks` 后都必须位于项目目录内。
- 不读取或写入任意用户提供的路径。

## 2. 测试与验证

执行环境：

```bash
export PATH=$PWD/.toolchain/go/bin:$PATH \
  GOROOT=$PWD/.toolchain/go GOPATH=$PWD/.toolchain/gopath \
  GOCACHE=$PWD/.toolchain/gocache GOMODCACHE=$PWD/.toolchain/gopath/pkg/mod \
  GOPROXY=https://goproxy.cn,direct
```

已执行并通过：

```bash
go build ./...
go test ./internal/dockerbackup -count=1
go test ./internal/dockerctl -count=1
go test ./internal/agentcore -run 'TestDockerBackup|TestRouteManifest' -count=1
go test ./internal/api -run 'TestAgentDockerBackup' -count=1
go test ./internal/paths -count=1
go vet ./internal/dockerbackup ./internal/dockerctl ./internal/agentcore ./internal/api ./pkg/protocol
go run ./internal/tools/lintarch
```

结果：

```text
lint-arch: 0 violation(s)
```

完整测试：

```bash
umask 022; go test ./... -count=1
```

通过。说明：当前 shell 默认 `umask 0077` 时，`internal/backup` 的既有
`TestCreateAndStageRoundTrip` 会因期望 `0640` 与 umask 生成的 `0600`
不一致而失败；该包不在本次改动范围，`umask 022` 下通过，说明是既有测试的
环境假设，不是本切片回归。

本切片新增/覆盖的测试：

- `internal/dockerbackup/export_test.go`
  - 默认 compose：`image` + 相对 bind；
  - 同一 image ID 多引用去重；
  - 命名卷 fixture（真实临时目录 + 卷 tar.gz）；
  - manifest 字段、compose/image/volume/bind SHA256；
  - 归档内容、bind 内容、卷 tar 内容；
  - 不打包项目外 bind。
- `internal/dockerbackup/paths_test.go`
  - 归档名/项目名路径穿越拒绝；
  - 同秒导出不覆盖；
  - plugin driver 卷只进入 unsupported，不失败；
  - bind 符号链接指向项目外时跳过；
  - 非法项目目录拒绝；
  - 顶层命名卷 `name`/匿名卷/build 解析。
- `internal/agentcore/api_docker_backups_test.go`
  - 导出审批工具与风险类；
  - 完整导出结果；
  - 下载、HEAD、Range、Content-Type/Disposition；
  - 路径穿越、非法 name、错误方法、缺失后端。
- `internal/api/nodes_docker_backups_test.go`
  - BFF 导出审批 `docker.backup` / write；
  - 两种地址形状；
  - 下载流式代理、Range header 透传、agent header 过滤；
  - 非管理员、无 home node、路径穿越拒绝。

## 3. 明确限制（未完成）

- 在线导出：不停止 compose 项目，`consistent: false`；卷/bind 可能与运行中数据不一致。
- 只解析 `compose.yaml` 的 `services`；override 文件会原样归档，但不与主文件合并解析。若镜像/卷/bind 只出现在 override，不会被识别。
- 不展开 `.env` 变量插值；`image: nginx:${TAG}` 这类引用会因镜像引用非法而导出失败。
- 不包含容器内存、进程状态、可写层；不支持 `docker commit`。
- 绝对 bind 默认不打包，没有“包含绝对 bind”开关。
- `build:` 且没有 `image:` 的服务只写 `unsupported`，不构建。
- 匿名卷不导出（需要容器 inspect 才能定位）。
- 符号链接和特殊文件不进入归档，只写 warning。
- 只支持 local driver 命名卷；plugin/远程卷写入 `unsupported`。
- 镜像按现有 `ExportImage` 的 4 GiB 单镜像上限。
- 镜像去重按 ID 只保存一份 tar；`refs` 记录多个引用，但导入时的多 tag 重建尚未实现。
- 无加密/密码保护（§15.1 留给后续）。
- 无导入、上传、校验、冲突预检、恢复、回滚。
- 无 UI、备份列表、删除、保留策略、进度、取消、并发锁。
- 无磁盘剩余空间预检；只有 30 分钟 context 和失败清理。
- 无项目级导出锁；同项目并发导出会各自写临时目录，最终文件名靠 hard link 防覆盖，但会重复执行镜像/卷导出。
- 没有把导出改成 202 job；见 §1.5。
- 未修改前端、部署文件、systemd、panel.yaml 或现有 Docker 管理行为。

## 4. 主要文件

新增：

- `internal/dockerbackup/`（export/composeplan/binds/volumes/archive/paths）
- `internal/dockerctl/images_inspect.go`
- `internal/dockerctl/volumes_inspect.go`
- `pkg/protocol/docker_backup.go`
- `internal/agentcore/api_docker_backups.go`
- `internal/agentcore/docker_backups.go`
- `internal/api/nodes_docker_backups.go`

修改：

- `internal/paths/paths.go`：新增 `ProjectBackupsRoot()`
- `internal/agentcore/docker_tool.go`：backup 版本字段 / 管理器接线
- `internal/agentcore/api_docker.go`：路由分派 + 新错误码 HTTP 映射
- `internal/agentcore/api_approval_tools.go`：`docker.backup` 工具与 write 风险
- `internal/agentcore/routes_manifest.go`：两条 agent 路由
- `docs/design/agent-api.openapi.yaml`：重新生成
- `internal/tools/lintarch/safety.go`：`internal/dockerbackup/` 归档写入豁免（与 `internal/backup/` 同类）
- `internal/paths/paths_test.go`：新增 backup root 断言

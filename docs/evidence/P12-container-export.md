# P12 独立容器（非 Compose）备份导出

日期：2026-12-12  
工作树：`/root/work/saopanel-git`  
范围：普通容器的“镜像 + 数据 + 可重建配置”导出，复用 P12 项目备份包格式与导入/恢复链路。  
未做：前端、部署、`git add`/`git commit`。未修改项目导出的既有行为（仅新增代码与一处导入校验放宽）。

## 1. 交付概览

| 层 | 文件 | 内容 |
|---|---|---|
| Raw inspect | `internal/dockerctl/containers_inspect_backup.go` | `InspectContainerBackup`：Config/HostConfig/Mounts/Networks 原始投影，`Env` 不脱敏 |
| 已生成项目 | `internal/dockerbackup/container_project.go` | 临时 `compose.yaml`、绝对 bind 复制到 `binds/<n>`、符号链接/特殊文件跳过 |
| Compose 映射 | `internal/dockerbackup/container_compose.go`、`container_compose_net.go` | 容器 inspect → Compose 服务；端口/网络/unsupported 台账 |
| 导出编排 | `internal/dockerbackup/container_export.go` | `ContainerExporter.ExportContainer`，stop/restart、镜像/卷/bind/manifest 复用、发布 |
| 协议 | `pkg/protocol/docker_backup.go` | manifest `kind`/`container_name`；容器导出结果 DTO |
| 路径 | `internal/paths/paths.go` | `ContainerBackupsRoot() = <root>/docker/backups/containers` |
| Agent API | `internal/agentcore/api_docker_backup_containers.go`、`api_docker_backup_download.go`、`docker_container_backups.go`、`routes_manifest.go` | 两条新路由、`docker.backup` 审批、审计、下载 |
| Panel BFF | `internal/api/nodes_docker_backups.go` | 同一 `/api/v1` 与 `/api/nodes/{id}/v1` 双形态；管理员 + `docker.enabled`；`docker.backup` write |
| 导入校验 | `internal/dockerbackup/read_manifest.go` | 接受 `kind=container`；bind 归档前缀允许文档已声明的嵌套相对路径（`binds/<path>`） |
| OpenAPI | `docs/design/agent-api.openapi.yaml` | `scripts/gen-openapi` 重新生成 |
| 测试 | `internal/{dockerctl,dockerbackup,agentcore,api,paths}/*_test.go` | 见 §7 |

## 2. 归档路径与格式

归档写入：

```text
/opt/saopanel/docker/backups/containers/<container>/<timestamp>.tar.gz
/opt/saopanel/docker/backups/containers/<container>/<timestamp>.tar.gz.enc   # password
```

容器目录名使用 Engine inspect 返回的**解析后容器名**（即使请求用的是容器 ID）。同一秒冲突沿用 `-1`、`-2` 后缀，hard link 发布，不覆盖已有归档。

归档内容复用 `saopanel-docker-backup/v1`：

```text
manifest.json
compose/compose.yaml          # 从 inspect 生成
images/<key>.tar              # 原容器镜像，不 pull
volumes/<name>.tar.gz         # 命名卷 + 匿名卷（Docker 实际卷名）
binds/binds/<n>/...           # 绝对 bind 数据副本
```

manifest 新增：

```json
{
  "format": "saopanel-docker-backup/v1",
  "kind": "container",
  "container_name": "webapp",
  "project": "webapp",
  "project_dir": "",
  ...
}
```

- `kind` 为空或 `project` 表示原项目包；`container` 表示由独立容器生成。
- `project` 取容器名，导入时沿用现有 `POST /v1/docker/backups/imports/{id}/restore`，项目目录为 `ComposeRoot/<project>`。
- `project_dir` 为空：临时生成目录不应进入 manifest。
- 生成 compose 带 `container_name: <原容器名>`，Compose up 时按原名重建。

## 3. Raw inspect

`dockerctl.InspectContainerBackup` 是备份专用路径，与 `InspectContainer` 分离：

- `InspectContainer` 继续脱敏 `Env`、截断长值；
- `InspectContainerBackup` 返回原始 `Env`、`Cmd`/`Entrypoint`（保留 `null` 与 `[]` 的区别）、`User`、`WorkingDir`、`Hostname`、`ExposedPorts`、`Labels`、`StopSignal`、`StopTimeout`、Healthcheck、PortBindings、RestartPolicy、Memory/NanoCpus/CpuShares/PidsLimit、CapAdd/CapDrop、Devices、Privileged、SecurityOpt、Tmpfs、ReadonlyRootfs、NetworkMode、VolumesFrom/Links/PidMode/IpcMode/UTSMode/UsernsMode/ExtraHosts/DNS/LogConfig/CgroupParent/AutoRemove/Runtime、Mounts、Networks。
- 错误信息只含容器引用；不打印、不包装 Env/Labels 内容。
- API 结果只回 manifest，不回显 `ContainerBackupSpec`，因此原始 env 只进入归档（加密可选），不进入浏览器响应或 agent 日志。

## 4. inspect → Compose 映射

| Docker 字段 | 生成 Compose |
|---|---|
| `Config.Image` | `services.<svc>.image` |
| `Config.Cmd` / `Entrypoint` | `command` / `entrypoint`；`null` 省略，`[]` 保留为空列表 |
| `Config.Env` | `environment` 列表，保持原始 `KEY=VALUE` |
| `Config.User` / `WorkingDir` | `user` / `working_dir` |
| `Config.Hostname` | `hostname`，仅当不是 Docker 默认的短 ID |
| `ExposedPorts` + `PortBindings` | `ports`（含 IP/空宿主端口）与 `expose`；`sctp` 记录 unsupported |
| `RestartPolicy` | `restart`，`on-failure:N` 保留次数 |
| `Memory` / `NanoCpus` / `PidsLimit` / `CpuShares` | `mem_limit` / `cpus` / `pids_limit` / `cpu_shares` |
| `CapAdd` / `CapDrop` / `Devices` / `Privileged` / `SecurityOpt` / `Tmpfs` / `ReadonlyRootfs` | 同名 Compose 字段（devices 为 `host:container:perm`） |
| `Mounts` named volume | 服务 `volumeName:/dest`；顶层 `volumes.<name>.name: <name>`，不加项目前缀 |
| `Mounts` anonymous volume | 使用 Docker 实际卷名，同样写入顶层 `volumes.<name>.name` |
| `Mounts` bind | 数据复制到临时项目 `binds/<n>`；Compose 写 `./binds/<n>:<dest>[:ro]` |
| `Mounts` tmpfs | 合并进 `tmpfs`（若 `HostConfig.Tmpfs` 未列出） |
| `NetworkMode=host/none` | `network_mode: host/none` |
| 自定义网络 | 顶层 `networks.<name>: {name: <name>, external: true}` 并挂到服务；`unsupported` 提示目标机需预先存在 |
| `Labels` | 保留用户标签；过滤 `com.docker.compose.*` / `com.docker.swarm.*` / `com.docker.stack.*` |
| `StopSignal` / `StopTimeout` | `stop_signal` / `stop_grace_period` |
| `Healthcheck` | `healthcheck`（`test`、`interval`、`timeout`、`start_period`、`retries`、`disable`） |

## 5. 导出流程

`ContainerExporter.ExportContainer(ctx, container, ExportOptions{Password, Stop})`：

1. `NormalizeContainerRef` + `InspectContainerBackup`，校验容器名与镜像引用。
2. `Stop` 为 true 且容器在运行：
   - 通过 Engine `POST /containers/{id}/stop` 停止（不是 Docker CLI，不影响其他容器）；
   - 停止失败：best-effort `start`，不写任何归档；
   - 成功：`manifest.consistent=true`，发布后独立 10 分钟 context `start`。
3. 在备份目录下建 `.staging-*`，生成临时项目：
   - `compose.yaml`；
   - 绝对 bind 复制到 `binds/<n>`（目录/文件均保留 mode/uid/gid，best-effort chown）；
   - 危险 bind `/var/run/docker.sock`、`/proc`、`/sys`、`/dev` 不复制，写 `unsupported`；
   - 嵌套符号链接/特殊文件跳过并写 `warning`。
4. 用现有 `parseComposePlan` 解析生成 compose，随后复用：
   - `exportImages`（按 image ID 去重，不 pull）；
   - `exportVolumes`（仅 local driver，用 Docker Mountpoint）；
   - `exportBinds`（项目相对 bind，确定性摘要）；
   - `buildManifest`、`publish`（可选 `EncryptArchive`，`.tar.gz.enc`）。
5. manifest 设 `kind=container`、`container_name`；发布后删除 staging（含临时项目），归档保留。
6. 重启失败时错误信息包含已生成归档名，归档不删除。

一致性：只有“容器原本未运行”或“已成功停止”才 `consistent=true`；在线导出写 warning。

## 6. API / 权限 / 审计

Agent：

| 方法 | 路径 | 审批 | 说明 |
|---|---|---|---|
| `POST` | `/v1/docker/backups/containers/{container}/export` | `docker.backup` / write | body 可选 `{password?, stop?}`，stop 默认 true；同步，30 分钟预算 |
| `GET/HEAD` | `/v1/docker/backups/containers/{container}/archives/{name}/download` | 无（read） | `http.ServeContent`，支持 Range；`.enc` 用 `application/octet-stream` |

Panel BFF：

```text
POST /api/v1/docker/backups/containers/{container}/export
POST /api/nodes/{id}/v1/docker/backups/containers/{container}/export
GET  /api/v1/docker/backups/containers/{container}/archives/{name}/download
GET  /api/nodes/{id}/v1/docker/backups/containers/{container}/archives/{name}/download
```

- 管理员检查 + `docker.enabled` 门禁与原项目备份一致；
- 导出铸 `docker.backup` write token；下载无审批，流式代理；
- Agent 审计事件 `docker.backup.container.export`，字段 `container/name/bytes/encrypted/consistent`；
- 容器段用 `NormalizeContainerRef`，归档名沿用时间戳文法；不接受任意路径。

响应：

```json
{
  "container": "webapp",
  "name": "20261212-120000.tar.gz",
  "bytes": 123,
  "sha256": "...",
  "encrypted": false,
  "manifest": { ... }
}
```

下载必须使用响应中的 `container`（解析后的名字）；用容器 ID 导出后目录是容器名，不是 ID。

## 7. 导入/恢复

没有新增恢复路径。生成包走现有：

```text
POST /v1/docker/backups/imports
PUT  /v1/docker/backups/imports/{id}/chunks/{n}
POST /v1/docker/backups/imports/{id}/complete
POST /v1/docker/backups/imports/{id}/restore
```

- `ReadBundle` 只接受 `saopanel-docker-backup/v1`；新增校验 `kind` 只能是空/`project`/`container`，`kind=container` 必须有合法 `container_name`。
- 恢复顺序不变：bind → 镜像 `docker load`（接口没有 pull）→ 卷创建/解压 → 写 compose → 可选 `up -d`。
- 生成 compose 的 `container_name` 使 Compose 重建原容器名；`project` 同时是目标项目目录名。
- bind 归档前缀是 `binds/binds/<n>`（生成项目路径 `binds/<n>`），恢复后落在 `<project>/binds/<n>`；compose 同步引用 `./binds/<n>`。
- 为支持该前缀，`validateBinds` 从“只允许 `binds/<单段>`”放宽为“允许 `binds/<相对路径>` 的每一段合法”；这是对既有文档格式（§2 `binds/<relative-path>/...`）的补齐，也使普通项目中嵌套相对 bind 的包可以导入。原有绝对路径/`..`/空段/控制字符拒绝不变。

## 8. 不能表达 / 明确 unsupported

生成 compose 无法表达或本切片不迁移的字段会进入 `manifest.unsupported`，恢复结果也会带出：

- `VolumesFrom`、`Links`；
- `PidMode`、`IpcMode`（非 private）、`UTSMode`、`UsernsMode`；
- `ExtraHosts`、自定义 `Dns/DnsSearch/DnsOptions`；
- 非 `json-file` 日志驱动、`CgroupParent`、`AutoRemove`、自定义 `Runtime`；
- `OpenStdin`、`Tty`；
- 自定义网络的静态 IP/MAC；
- 非 local driver 命名卷；
- `npipe`/`cluster` 等非 bind/volume/tmpfs 挂载；
- 端口协议 `sctp`；
- 设备映射缺少有效宿主路径；
- bind/volume 的额外挂载选项（如 SELinux `z`）与 bind 传播属性（非 `rprivate`）；
- `/var/run/docker.sock`、`/proc`、`/sys`、`/dev` bind；
- 符号链接、特殊文件（warning/unsupported，不进入归档）。

其它已知边界：

- 不包含容器内存、进程状态、可写层；不使用 `docker commit`。
- 绝对 bind 的**宿主路径不会保留**：数据被复制进新项目 `binds/<n>`，容器内目标路径不变；依赖原宿主路径语义的应用需要手工调整。
- 自定义网络只声明 `external: true`，导入不自动创建；`start=true` 时若目标机没有该网络，`compose up` 会失败并回滚本次新建目录/卷。
- 目标机已有同名容器时，预检不检查容器名（现有恢复预检只查项目目录/卷/镜像 tag/端口），冲突会在 `compose up` 时由 Docker 报出。
- 同架构限制、单镜像 4 GiB 上限、同步无进度/取消、无容器级并发锁均沿用项目备份现状。
- 环境变量可能含明文密码；不加密时归档下载仅限管理员。

## 9. 测试

新增/覆盖：

`internal/dockerctl`

- `TestInspectContainerBackupKeepsRawEnvAndRebuildFields`：Env 原值（`SECRET_TOKEN=raw-secret`）不被掩码；Cmd/Entrypoint/User/WorkingDir/Hostname/Ports/StopSignal/Healthcheck/资源/设备/Tmpfs/网络/挂载完整映射。
- `TestInspectContainerBackupRejectsBadRefBeforeDaemon`：非法引用不访问 daemon。
- `TestProjectContainerConfigKeepsNilCommandAndEntrypoint`：`null` 与 `[]` 区分保留。

`internal/dockerbackup`

- `TestExportContainerBundleLayout`：生成 compose 的 command/env/user/ports/restart/resources/cap/devices/tmpfs/healthcheck/network/volumes/labels；manifest `kind`/`container_name`；bind 复制与相对重写；命名卷与匿名卷；docker.sock 排除；stop/restart 顺序；staging 清理；`ArchivePath`。
- `TestExportContainerNotRunningNeedsNoRestart`、`TestExportContainerOnlineLeavesConsistentFalse`。
- `TestExportContainerStopFailureAbortsBeforeArchive`、`TestExportContainerRestartFailureKeepsPublishedArchive`。
- `TestContainerExportDeduplicatesImageByID`：同 ID 多引用只导出一份 tar。
- `TestExportContainerEncryptedRoundTrip`：`.tar.gz.enc` 可被现有读取器以密码解出。
- `TestContainerBundleRestoresThroughExistingImport`：真实导出包 → `ReadBundle` → `Restore`；断言 compose 含 `container_name: webapp`、`./binds/0:/app:ro`、文件 bind、命名/匿名卷数据、镜像只 load 一次（`RestoreDocker` 无 pull 方法）。

`internal/agentcore`

- `TestDockerContainerBackupExportRoute`：审批 `docker.backup`/write、body 转发、结果、审计事件。
- `TestDockerContainerBackupRoutesRejectBadShapes`：`..`、编码斜杠、多余段、非法归档名。
- `TestDockerContainerBackupDownload`：`.enc` 下载媒体类型与字节。

`internal/api`

- `TestAgentDockerContainerBackupExport`：两种地址形态、审批、body。
- `TestAgentDockerContainerBackupDownload`：流式下载路径与无审批。
- `TestAgentDockerContainerBackupRejectsBadNames`：非法容器名/归档名不产生 BFF 调用。

`internal/paths`

- 布局断言新增 `docker/backups/containers`。

## 10. 验证命令与结果

执行环境：

```bash
export PATH=$PWD/.toolchain/go/bin:$PATH GOROOT=$PWD/.toolchain/go \
  GOPATH=$PWD/.toolchain/gopath GOCACHE=$PWD/.toolchain/gocache \
  GOMODCACHE=$PWD/.toolchain/gopath/pkg/mod GOPROXY=https://goproxy.cn,direct
```

结果：

```text
go build ./...                                   ok
go vet ./internal/dockerbackup ./internal/dockerctl ./internal/agentcore ./internal/api ./pkg/protocol ./internal/paths   ok
go run ./internal/tools/lintarch                 lint-arch: 0 violation(s)
./scripts/gen-openapi                            ok
./scripts/check-openapi                          ok
go test ./internal/dockerbackup -count=1         ok
go test ./internal/dockerctl -count=1            ok
go test ./internal/paths -count=1                ok
go test ./internal/agentcore -count=1            ok
go test ./internal/api -count=1                  ok
```

全仓：

```bash
umask 022; go test ./... -count=1
```

结果：见 `/tmp/p12-container-fulltest-final2.log`：85 个包 `ok`，0 个 `FAIL`，退出码 0（含 `internal/backup` 在 `umask 022` 下的既有测试）。

后续一次全仓复跑在 `internal/agentcore` 的 `TestTunnelOversizeRequestKeepsConnection` 上挂起并触发 10 分钟包超时（见 `/tmp/p12-container-fulltest-final3.log`）。该测试与本切片无关；单独复跑 `go test ./internal/agentcore -run TestTunnelOversizeRequestKeepsConnection -count=1` 立即通过。前两次全仓运行（final、final2）均为 85/85 通过。

## 11. 明确未做

- 无前端：没有容器导出按钮、密码输入、进度或备份列表。
- 无部署、systemd、`panel.yaml` 改动。
- 无 `git add`/`git commit`。
- 未新增容器级 restore API；恢复继续使用项目导入。
- 未实现容器可写层/运行状态、`docker commit`、跨架构转换、远程/plugin 卷。
- 未实现导出任务化（202/job/进度/取消）与容器级并发锁。

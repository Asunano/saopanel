# P12 恢复选项（端口改写 / 属主恢复）实施证据

工作树：`/root/work/saopanel-git`
范围：P12-3 恢复后端的两个可选能力——恢复时改写宿主端口、恢复时设置 uid/gid。
未做：前端、部署、导出加密/导出流程、独立容器、新路由、`git add`/`commit`。未跑真实 Docker（全部 fake Engine）。

## 1. 交付概览

| 层 | 文件 | 内容 |
|---|---|---|
| 协议（只增字段） | `pkg/protocol/docker_backup_import.go` | `DockerBackupPortOverride`、`DockerBackupPathOwnership`、`DockerBackupPortMapping`、`DockerBackupRestorePort`、`DockerBackupRestoreOwnership`；`DockerBackupConflict.Ports`；请求 `port_overrides`/`uid`/`gid`/`bind_ownership`/`volume_ownership`；结果 `published_ports`/`port_changes`/`ownership` |
| 端口解析 | `internal/dockerbackup/portscan.go`、`ports.go` | YAML 节点级解析（短语法/长语法/范围/流式/引号），保留每个映射的宿主 token 位置；`composeHostPorts` 语义不变 |
| 端口改写 | `internal/dockerbackup/portoverride.go`、`portrewrite.go` | 规格解析、唯一匹配、字节级补丁、改后自校验 |
| 计划 | `internal/dockerbackup/plan.go` | `restorePlan`（bundle 端口、改写、生效端口、属主）；端口探针与新端口冲突 |
| 属主 | `internal/dockerbackup/ownership.go` | 全局/按目标解析、`chownTo`/`chownTree`（Lchown，不跟随符号链接） |
| 恢复步骤 | `internal/dockerbackup/restore.go`、`restore_steps.go`、`preflight.go`、`extract.go` | 预检返回计划；bind 移入后 chown；卷解压逐条 chown（`ExtractVolumeTarOwned`）；compose 写入前改写；结果记录 |
| Agent 接线 | `internal/agentcore/docker_backup_import_wire.go` | 请求字段 → `dockerbackup.RestoreOptions`（BFF 原样转发 body，无需改动） |
| 测试 | `internal/dockerbackup/portrewrite_test.go`、`restore_options_test.go`、`restore_ownership_test.go`、`internal/agentcore/api_docker_backup_imports_test.go` | 见 §6 |

## 2. 请求契约

`POST /v1/docker/backups/imports/{id}/restore`（body 全字段可选，空 body 行为与 P12-3 完全一致）：

```json
{
  "project": "demo",
  "start": true,
  "volume_policy": "reject",
  "port_overrides": [
    {"service": "web", "old": "8090", "new": "18090"},
    {"file": "compose.override.yaml", "service": "web", "old": "8091:81", "new": "18091:81"}
  ],
  "uid": 1000,
  "gid": 1000,
  "bind_ownership": [{"name": "./data", "uid": 1001}],
  "volume_ownership": [{"name": "demo_dbdata", "gid": 1002}]
}
```

`port_overrides[]`：

| 字段 | 语义 |
|---|---|
| `file` | 备份中的一个 compose side 文件：`compose.yaml`（默认）、`compose.override.yaml`、`docker-compose.override.yml`、`.env`（无端口）。其它值 422 |
| `service` | 限定服务；留空时同一旧端口必须唯一，否则 422 |
| `old` / `new` | `端口` 或 `主机端口:容器端口`，可带 `/tcp`、`/udp`；支持范围 `8000-8002`（新旧长度必须一致） |

- 只改**宿主端口**：容器端口是服务自己的，`new` 里写了容器端口时必须与现有映射一致。
- 不接受地址前缀（`127.0.0.1:8090`）；匹配靠 `service`/`file`/容器端口唯一性，错误信息会列出当前发布端口，避免猜测。
- 解析出的端口必须 1..65535；`0`、`70000`、`abc`、三段冒号、`sctp` 一律 422。

`uid`/`gid`/`bind_ownership[]`/`volume_ownership[]`：见 §4。

## 3. 端口改写

### 3.1 预检（写任何数据之前）

1. `bundlePorts` 读取 manifest 声明的**每个** compose side 文件：override 文件也会被 compose 默认命令加载，所以端口集合不能只看 `compose.yaml`。
2. `resolvePortOverrides` 把每个 override 解析到**唯一一个映射**；未匹配、多重匹配、重复改写同一映射、`new` 容器端口/协议不一致、范围长度不一致 → 422 `docker_backup_invalid`（消息带当前端口列表）。
3. `applyPortOverrides` 得到"生效端口集合"，探针只跑在生效集合上：被改写的旧端口不再探测，新端口必须空闲。
4. 冲突（409 `docker_backup_conflict`，结构化）：
   - 生效端口被占：`conflict.Name = "0.0.0.0:18090/tcp"`，`conflict.Detail` 说明是改写后的端口，`conflict.Ports[]` 给出 `file/service/host/port/proto/container/raw`；
   - 改写引入的项目内重复（两个映射落到同一地址）也报冲突；**原本就重复**的端口不报（那是项目自身配置问题，`compose up` 会报）。
5. 无论成功或冲突，`result.published_ports` 都返回归档自身的端口（改写前），前端据此展示"当前端口"。

```
$ go test ./internal/dockerbackup/ -run TestRestorePortConflict -v
=== RUN   TestRestorePortConflictReportsCurrentPorts
--- PASS: TestRestorePortConflictReportsCurrentPorts (0.01s)
```

### 3.2 写入（`compose up` 之前）

`writeComposeFiles` 顺序：读 staging 文件 → 复核 manifest SHA256 → 改写 → 独占创建 0600 写项目目录。`execute` 中该步骤在 `startProject` 之前，`up -d` 用的就是改写后的文件。

改写是**字节级补丁**，不是重新序列化：

- 解析保留每个映射的 YAML 节点；用节点的 `Line`/`Column`（列按字符计）定位 token 起点，带引号时跳过引号，再按字节核对 `body[start:start+len(old)] == old`；
- 只替换宿主 token，其余字节（注释、引号风格、锚点、顺序、缩进、流式写法）逐字保留；
- 多文件、多映射的编辑按升序拼接，重叠/越界即拒绝；
- 改完**重新解析**并与计划比对（同一批映射、恰好这些宿主 token），不一致则不写入并失败（触发回滚）。

```go
// portrewrite.go: planPortEdit → applyPortEdits → verifyPortRewrite
```

- 归档不变：只读 staging；新文件写到 `ComposeRoot/<project>/`。测试断言 staging 中的 `compose.yaml` 仍是原字节。
- 只写有计划的文件；没有计划的 compose 文件原样复制。
- 不支持改写 `.env` 或 compose 中其它引用（如某些镜像用环境变量指定端口）。

### 3.3 记录

`result.port_changes[] = {file, service, host, proto, container, old, new}`，成功写出后填充。

## 4. 属主（uid/gid）

### 4.1 默认值（不传任何属主字段）

| 目标 | 默认属主 | 来源 |
|---|---|---|
| bind | manifest 中该 bind 的 `uid`/`gid`（导出时记录的 bind 根属主） | `manifest` |
| 命名卷 | 卷 tar 里**每个条目**头的 uid/gid（导出时逐条记录） | `manifest` |
| 卷挂载点根目录 | Docker 创建的原样（归档没有卷根属主） | `manifest` |

### 4.2 覆盖优先级

`volume_ownership[]`/`bind_ownership[]`（按 name） > 全局 `uid`/`gid` > 默认值；只给 `uid` 时 `gid` 继承下一层，反之亦然。

- `bind_ownership[].name` 接受 manifest 的 bind 源写法（`./data`）或清洗后的相对路径（`data`）；`volume_ownership[].name` 是 manifest 的卷名（`demo_dbdata`）。
- 未知 name、uid/gid 越界（`<0` 或 `>2147483647`）→ 422，并在消息里列出可选值（拼错不会静默成功）。

### 4.3 实现

- bind：目录树 rename 到项目目录后 `chownTree` 统一设为解析出的 pair（含根）；已经是目标属主的条目直接跳过，不发 `chown`。
- 卷：`ExtractVolumeTarOwned` 解压时逐条设置（默认用归档值，覆盖时强制 pair）；覆盖时再设挂载点根目录。
- 一律 `os.Lchown`，`filepath.WalkDir` 不跟随符号链接：测试 `TestChownTreeNeverFollowsLinks` 证明链接目标（树外文件）属主不变、链接本身不被替换。
- 非 root（或没有权限）时 `errOwnershipDenied`：**不失败**，字节与模式照常恢复，结果里记 warning（"未以 root 运行：… 的 N 个条目属主未恢复"）。agent 以 root 运行，正常路径没有 warning。
- `volume_policy=skip` 的卷**不进入解压**，既有数据（内容与属主）完全不动；测试用 4242:4242 的旧数据验证。
- 回滚语义不变：只删本次新建的项目目录与本次 `CreateVolume` 的卷，属主变化随目录/卷一起消失；不存在的对象永不进入事务清单。

### 4.4 记录

`result.ownership[] = {kind, name, source, uid?, gid?, files?}`：

| source | 含义 |
|---|---|
| `manifest` | 用了归档自身值（bind 记录该 pair；卷不带 uid/gid，表示逐条目保留） |
| `global` | 用了请求的 `uid`/`gid` |
| `bind_ownership` / `volume_ownership` | 用了按目标的覆盖 |

`files` 是本次实际改变属主的条目数（已符合的条目不计），所以"0 且 source=manifest"表示与归档一致、无需改动。

## 5. 兼容性

- DTO 只增字段，无新路由；OpenAPI 的 restore 请求体仍是 `type: object`，`./scripts/check-openapi` 通过。
- 空 body / 旧客户端行为不变（`TestBackupImportRestoreRoute`、`TestRestorePlainBundle` 等既有测试全部保持通过）。
- 严格解码保留：字段名拼错仍是 422（新增 `TestBackupImportRestoreOptionsRoute` 覆盖，含 `port_override` 单数拼写）。
- 未改导出格式、未改 `saopanel-docker-backup/v1`、未改 `bindDigest`。

## 6. 测试矩阵

`internal/dockerbackup`（60 个测试，`go test ./internal/dockerbackup/ -count=1` 全绿）：

端口：

- `TestRewriteComposePortsEverySpelling`：同一文档里短语法带引号/不带引号、`127.0.0.1:` 前缀、`/udp`、范围、长语法 `published: 8093`、流式 `["8095:5432", ...]` 六种写法一次改写，逐字节比对"只改了宿主 token"。
- `TestRewriteComposePortsWithoutPlanIsIdentity`、`TestRewriteComposePortsCountsCharactersNotBytes`（多字节列）、`TestRewriteComposePortsRefusesUnmatchedTarget`。
- `TestParsePortSpecForms`（合法/非法规格）、`TestResolvePortOverridesAmbiguousAndUnmatched`（多重匹配、未匹配带当前端口、重复改写、容器端口不一致、未知 file）。
- `TestDuplicatePortConflictsOnlyForOverrides`（改写引入的重复报、原有重复不报）。
- `TestRestorePortConflictReportsCurrentPorts`（409 + `ports[]` + `published_ports` + 不建目录 + 仍探针空闲端口）。
- `TestRestorePortOverrideProceeds`（带 override 成功：项目文件含 `18090:80`、staging 字节不变、旧端口不探测、新端口被探测、`port_changes`）。
- `TestRestoreRejectsBusyOverridePort`（新端口忙 → 409，Detail 标明"改写后"）。
- `TestRestoreRejectsInvalidPortOverride`（0/70000/未匹配/未知 service/未知 file → 422，且不建目录）。
- `TestRestoreOverrideFilePorts`（端口发布在 `compose.override.yaml`：预检能发现、`file` 指定该文件改写、主 compose 不动）。
- 既有 `TestComposeHostPorts`/`TestComposeHostPortsRejectsGarbage`/`TestPortConflictsUseProbe` 未改动并保持通过。

属主：

- `TestRestoreBindOwnershipDefaultIsManifest`（导出时 bind 为 1000:1000 → 恢复后目录与文件 1000:1000，记录 `source=manifest`）。
- `TestRestoreVolumeOwnershipDefaultIsArchive`（卷数据 1500:1500 按 tar 头恢复，挂载点根保持 Docker 原样，记录不带 uid/gid）。
- `TestRestoreOwnershipGlobalOverride`（2000:2000 → bind 与卷数据、卷根全部 2000:2000，记录 `source=global`）。
- `TestRestoreOwnershipPerTarget`（`bind_ownership` 只给 uid → gid 继承 manifest；`volume_ownership` 只给 gid → uid 继承归档）。
- `TestRestoreOwnershipRejectsUnknownTarget`（未知 bind/卷名、负 uid → 422）。
- `TestRestoreSkipDoesNotChownExistingVolume`（skip 的既有卷内容与 4242:4242 属主不变，不产生 ownership 记录）。
- `TestChownTreeNeverFollowsLinks`（符号链接目标在树外 → 属主不变；链接本身不被替换）。

`internal/agentcore`：`TestBackupImportRestoreOptionsRoute`（新增；新字段原样到达 backend，未知字段 422）+ 既有 7 个导入路由/会话测试保持通过。

## 7. 验证命令与结果

```bash
export PATH=$PWD/.toolchain/go/bin:$PATH GOROOT=$PWD/.toolchain/go \
  GOPATH=$PWD/.toolchain/gopath GOCACHE=$PWD/.toolchain/gocache \
  GOMODCACHE=$PWD/.toolchain/gopath/pkg/mod GOPROXY=https://goproxy.cn,direct

go build ./...                                   # ok
go vet ./internal/dockerbackup/ ./internal/agentcore/ ./internal/api/ ./pkg/protocol/ ./pkg/agentapi/   # ok
go run ./internal/tools/lintarch                 # lint-arch: 0 violation(s)
./scripts/check-openapi                          # ok（无路由/schema 漂移）
go test ./internal/dockerbackup/ -count=1        # ok（60 个测试）
go test ./internal/agentcore/ -count=1           # ok（52.9s）
go test ./... -count=1                           # 96 个包：83 ok、2 失败、11 无测试文件
```

全仓结果的两处非本次改动：

1. `internal/backup` 的 `TestCreateAndStageRoundTrip`（期望 0640、实际 0600）在本机 `umask=0077` 下失败，`umask 0022` 时通过；与 P12-import-backend §8 记录的同一问题，本包本次未改动。
2. `internal/agentcore` 的 `TestTerminalLifetimeTimerExpiresDespiteActivity` 在整仓满载并发跑时偶发超时；单独重跑 `-count=3` 与整包重跑均通过（该测试依赖计时，与本次改动无关）。

## 8. 已知限制

1. 端口探针是 bind 探测，存在 TOCTOU：真正的绑定发生在 `compose up`；预检只保证"此刻可用"。
2. override 只改写 compose 的 `ports`；compose 之外（`.env`、镜像参数）引用同一端口的地方不会同步。
3. 不支持地址前缀匹配（IPv6 字面量、`127.0.0.1:8090` 形式），也不支持把端口换到另一种协议。
4. bind 的默认属主是 manifest 记录的 bind 根 uid/gid（一个 bind 一对 uid/gid），整棵树统一到该 pair；归档里若存在逐文件不同的属主，不会逐个还原（卷是按条目还原的）。
5. 卷解压出的目录模式仍是 0700（既有行为），本次只改属主，不改目录模式。
6. 属主恢复需要 root；非 root 降级为 warning，不阻断恢复。
7. 恢复仍是同步调用（30 分钟预算），无 202/进度流；取消上传支持，取消恢复不支持。

# P11 后端：Docker Compose 新路径与自定义项目目录

> 任务来源：`docs/plan/23-Docker-Compose新建容器.md` §11–§13（决策修订二）。
> 范围：仅后端 Compose/路径/协议/API/迁移/测试。未做前端、未做单容器 bind、
> 未做 daemon 安装脚本、未部署、未 git add/commit。

## 已完成（代码）

### 1. `internal/paths` 统一 Docker 路径

新增并测试：

```text
DockerRoot()          <root>/docker
DockerData()          <root>/docker/data
ComposeRoot()         <root>/docker/compose
BindsRoot()           <root>/docker/binds
ComposeBackupsRoot()  <root>/docker/backups/compose
```

- `Layout` 方法与包级函数同时提供；所有调用方从 `paths` 派生，不拼字符串。
- `internal/paths/paths_test.go` 增加精确路径断言，并断言
  `ComposeRoot() != <root>/compose`。

### 2. Compose 根与备份根

- `composeManager` 现在携带 `paths.Layout`：
  - 项目根 = `layout.ComposeRoot()`，不再使用 `<root>/compose`。
  - 相对 bind / build context 策略使用实际项目目录。
  - 备份 = `layout.ComposeBackupsRoot()/<project>/<RFC3339Nano>`。
  - 移除旧 `state/backups/docker-compose` 与 `composeBackupDir`。
- `newAgentDocker` 使用同一个安装根创建 compose manager。

### 3. 自定义项目目录持久化

新增 agent DB migration：

```text
migrations/node/0044_docker_compose_projects.sql
sp_docker_compose_projects(project PK, project_dir UNIQUE, source, created_at)
```

新增 repository：

```text
internal/core/composerepo/repo.go
internal/core/composerepo/repo_test.go
```

- `agentcore` 通过 `composeProjectDirs` 接口使用 repository（SQL 留在 core 层）。
- `agentcore.Options.DB` 接入 `state/node.db`；`cmd/agent` 传入已打开的 node DB。
- 每个保存的项目写一行（`default`/`custom`），因此重启后 `file/list/up/down/
  logs/backup` 都能定位。
- 默认目录：`<root>/docker/compose/<project>`；自定义目录：用户绝对路径。
- 自定义目录校验（agent 侧 + `dockerctl` 预校验）：
  - 必须绝对路径；不能是 `/`；不能含 `..`；不能含/指向 `docker.sock`。
  - 不能是 `/proc`、`/sys`、`/dev`；不能包含或位于面板数据目录
    （docker root/data/compose/binds/backups、state、www、data）。
  - 不能与另一个项目的目录相同、互相嵌套。
  - 不能是符号链接；父目录解析后不能改变路径。
  - 新建自定义项目时，已存在的 `compose.yaml` 会被拒绝，避免覆盖用户文件。
  - 已有项目不允许在不删除旧目录的情况下改到另一个目录（返回 422）。
- 无 node DB 时：默认目录仍可用；自定义目录明确报错，不会静默丢失。

### 4. 保存可选 pull

- 保存请求新增可选 `pull`：
  - 仅当 `up` 为真（默认 true）时执行 `compose pull`。
  - `pull` 失败立即返回错误，**不执行 up**；结果 `started=false`、`pulled=false`。
  - “仅保存”（`up=false`）不 pull、不 up。
- 保存结果新增 `project_dir`。
- `Apply/Pull/Rebuild/Restart` 结果也带 `project_dir`。

### 5. 协议与 API

`pkg/protocol`：

- `DockerManageRequest` 新增 `project_dir`、`pull`（仅 compose.save 接受）。
- `DockerComposeSaveResult` 新增 `project_dir`。
- `DockerComposeProject` 新增 `storage_source`、`default_dir`（已有 `working_dir`）。
- 新增 `DockerComposeStorage`：
  ```json
  {
    "docker_root": "/opt/saopanel/docker",
    "data_root": "/opt/saopanel/docker/data",
    "compose_root": "/opt/saopanel/docker/compose",
    "bind_root": "/opt/saopanel/docker/binds",
    "backup_root": "/opt/saopanel/docker/backups/compose"
  }
  ```
- 新增 action `compose.storage`。

Agent API：

- `GET /v1/compose/storage` → 上述根路径；不会把 `storage` 项目名挡住 PUT/DELETE。
- `PUT /v1/compose/{project}` body 支持：
  `yaml`、`env`、`up`、`pull`、`project_dir`。
- `GET /v1/compose` 返回 `working_dir`、`storage_source`
  （`default|custom|discovered`）、`default_dir`。

面板 API：

- `GET /api/v1/compose/storage` 通过 `nodes_proxy.go` 的 compose 读路由代理到
  agent，读取真实节点根。
- `GET /api/docker/compose/storage` 是 Docker 模块 BFF 的同一能力（走
  `docker.manage` 工具通道）。两条路由都存在且各有测试，不是重复实现。
- 创建/更新都走 `PUT /api/v1/compose/{project}`（body 支持 `yaml`、`env`、
  `up`、`pull`、`project_dir`）。`POST /api/v1/compose` 没有写路由，返回
  405（`TestAgentComposeWriteRejects` 的负例表）；模块面另有
  `POST /api/docker/compose` 创建、`PUT /api/docker/compose/{project}` 更新。
- Docker AI tool `docker.compose.save` schema 同步支持 `project_dir`、`pull`。

### 6. 安全边界保持

未放宽：privileged、host network/pid/ipc/userns、cap_add、devices、
`/var/run/docker.sock`、绝对 bind 仅 www/data、相对 bind 不能越界、
build context 只能在项目目录。自定义项目目录只改变“文件放哪”，不改变
Compose YAML 的上述规则。

## 测试与验证

新增/更新测试覆盖：

- paths 精确路径与旧路径不存在。
- 默认项目落在 `<root>/docker/compose/<project>`，旧 `<root>/compose` 不产生。
- 自定义目录经真实 `store.OpenNode` + migration + repository 持久化；
  新 manager（重启模拟）可 `File`、列表、`Apply`、`Logs`、`Backup`、`Remove`。
- 列表字段 `working_dir` / `storage_source` / `default_dir`。
- 自定义目录负例：相对路径、`/`、`..`、docker.sock、docker/data 根、
  其他项目目录、已存在 compose.yaml、无 DB。
- pull 失败不 up；save-only 不 pull。
- Agent API save body `project_dir`/`pull` 契约与 `GET /v1/compose/storage`。
- 面板 BFF `GET /api/v1/compose/storage` 读取代理（`compose` 已在
  `agentReadKinds` 中，无需新增写路由）。
- 面板 Docker 模块 save body 与 `GET /api/docker/compose/storage`。
- `dockerctl` project_dir 语法与 action 字段约束。
- Compose 备份写新根。

执行命令（均在本工作树，Go 工具链使用任务给定环境）：

```text
gofmt -w <changed go files>
go test -count=1 ./internal/paths ./internal/core/composerepo ./internal/dockerctl \
  ./internal/agentcore ./internal/modules/docker ./internal/api ./pkg/protocol ./cmd/agent
go build ./...
go run ./internal/tools/lintarch
```

结果：

```text
ok saopanel/internal/paths
ok saopanel/internal/core/composerepo
ok saopanel/internal/dockerctl
ok saopanel/internal/agentcore
ok saopanel/internal/modules/docker
ok saopanel/internal/api
ok saopanel/pkg/protocol
ok saopanel/cmd/agent
go build ./...            -> 通过（无输出）
```

`lintarch`：

```text
lint-arch: 0 violation(s)
```

通过。期间工作树中曾有一个并发产生的未跟踪文件
`internal/dockerctl/user_create_binds.go` 触发函数长度违规；它不属于 P11
后端 Compose 范围，未本会话改动，最终该文件已由其负责方修正，lintarch 归零。

## 未完成 / 明确留给后续

- 前端 P11-2：新建容器双栏 Compose 模式、目录预览、pull 勾选、错误展示。
- 单容器 `bind_root` / 相对 bind 创建：按任务范围明确不做。
- `PUT /api/v1/containers` 的 bind 字段、`created_dirs`、`resolved_binds`：未做。
- Docker daemon `data-root=/opt/saopanel/docker/data` 的安装脚本/`daemon.json`
  合并、旧 `/var/lib/docker` 迁移：未做（部署动作）。
- 旧 `/opt/saopanel/compose` 的一次性数据迁移 runbook：未执行、未实现自动迁移；
  代码已不读不写旧路径。
- 前端 `api/docker.ts`、`DockerSettingsTab`、`CreateContainerModal`：未做。
- `GET /api/v1/docker/storage`（plan §12.6 的另一条只读别名）：未加；
  当前只提供任务要求的 `/api/v1/compose/storage`。
- 未 `git add` / `git commit`，未部署。

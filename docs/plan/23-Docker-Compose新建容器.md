# P11：Docker「新建容器」支持 Compose 项目

> 状态：仅方案，未改代码。目标：用户在“新建容器”里直接粘贴一段 Compose YAML，
> 指定项目名，保存并启动；同时明确 Compose 的默认存储位置。
>
> 本文基于当前工作树代码（P10 Docker UI/后端）和用户给出的 Halo 示例。

## 1. 结论先行

不需要新增一套 Compose 引擎。当前已有：

- Compose 编辑器：`web/src/views/docker/components/ComposeEditorModal.vue`
- Compose 列表/详情：`DockerComposeTab.vue` / `ComposeMasterList.vue`
- 保存/启动 API：`PUT /api/v1/compose/{project}`，body `{yaml, env, up}`
- 后端 `composeManager.SaveWithEnv` 已经能写 `compose.yaml` 并执行 `up -d`
- 文件校验、项目名校验、备份、日志、down/remove 均已存在

缺的是：

1. 新建容器弹窗只有单容器表单，没有“粘贴 Compose”入口。
2. 没有明确显示默认 Compose 项目目录。
3. 项目目录/相对 bind 目录的创建与权限没有产品化。
4. Compose 创建后没有可复用的“默认存储位置”说明。
5. 用户示例里的 `./halo2`、`./db` 需要明确落在哪，以及非 root 容器写权限。

## 2. 当前实际实现

### 2.1 单容器创建

`web/src/views/docker/components/DockerCreateEntry.vue`

- 表单字段：image、name、ports、env、binds、restart、cmd、network、memoryMiB、cpuCores
- 提交 `createContainer()` → `/api/v1/containers`
- 只表达一个容器，不能表达多 service、depends_on、healthcheck、top-level networks

### 2.2 Compose 编辑/启动

`web/src/views/docker/components/ComposeEditorModal.vue`

- 已有项目名、compose.yaml 文本、模板、`.env`
- 已有“仅保存（不启动）”和“保存并启动（up -d）”
- 保存 API：

```text
PUT /api/v1/compose/{project}
{yaml, env, up}
```

后端 `internal/agentcore/docker_compose.go`：

```text
SaveWithEnv(ctx, project, body, env, start)
  -> validateComposeFile
  -> mkdir project dir (0700)
  -> write compose.yaml (0600, atomic rename)
  -> write .env (0600)
  -> if start: docker compose --project-directory DIR --project-name PROJECT --file ... up -d
```

### 2.3 默认存储位置（当前代码）

`internal/agentcore/docker_tool.go`：

```go
compose: newComposeManager(paths.Default().Root(), client)
```

`newComposeManager`：

```go
root = filepath.Join(root, "compose")
```

所以在默认安装下，Compose 项目实际位置是：

```text
/opt/saopanel/compose/<项目名>/
  compose.yaml        0600
  .env                0600（可选）
  halo2/              ./halo2 相对 bind
  db/                 ./db 相对 bind
```

备份在：

```text
/opt/saopanel/state/backups/docker-compose/<项目名>/<RFC3339Nano>/
```

Docker **命名卷**仍由 Docker 自己管理：

```text
/var/lib/docker/volumes/
```

如果用户要“所有 Docker 数据都在数据盘”，应该改 Docker daemon 的 `data-root`，不是改 Compose 项目目录。

### 2.4 现有 Compose 校验

`internal/agentcore/docker_compose_file.go`：

- 必须有 `services`，最多 64 个
- 拒绝 `privileged`
- 拒绝 `network_mode/pid/ipc/userns_mode=host`
- 拒绝 `cap_add`、`devices`
- 拒绝 `docker.sock` 挂载
- 绝对 bind 只允许 `/opt/saopanel/www` 和 `/opt/saopanel/data`
- **相对 bind 允许项目内路径**，但拒绝 `..` 越界
- build context 必须在项目目录内，拒绝远程 context

用户示例中的：

```yaml
volumes:
  - ./halo2:/root/.halo2
  - ./db:/var/lib/postgresql
```

是相对路径，校验允许，实际落在：

```text
/opt/saopanel/compose/<project>/halo2
/opt/saopanel/compose/<project>/db
```

### 2.5 现有 Compose 能力

已经支持：

- `services`、`image`、`restart`、`depends_on`、`healthcheck`
- `networks` 顶层定义 + service networks
- `ports`
- `environment`、`command`
- `.env`
- save-only / up / down / remove / logs / terminal / pull / rebuild / backup

因此用户给的 Halo 示例在语法层面不需要新协议；需要的是**入口、默认路径、目录准备和提示**。

## 3. 产品方案

### 3.1 新建容器弹窗增加两种模式

`DockerCreateEntry` 改成：

```text
新建容器
  [ 单容器 ] [ Compose 项目 ]
```

单容器模式保留现有字段。

Compose 模式：

```text
项目名       [halo____________]  必填
存储位置     /opt/saopanel/compose/halo
compose.yaml [大文本框 / 模板]
.env         [可选]
[仅保存] [保存并启动]
```

不复制现有 Compose 编辑器逻辑，直接复用：

- `ComposeEditorModal` 抽出可嵌入内容，或
- 新建 `ComposeCreatePanel`，内部调用同一个 `saveCompose()` / 校验接口

建议复用，避免两套编辑器行为漂移。

### 3.2 项目名

用户示例没有顶层 `name:`，所以必须由 UI 提供 project name。

规则沿用 `NormalizeProject`：

- 1..64 字符
- 首字符字母/数字
- 可含 `_.-`
- 文件夹直接使用项目名

默认值建议：

```text
compose-YYYYMMDD-HHMMSS
```

若用户从示例中识别到第一个 service，可提示 `halo`，但不能自动覆盖用户输入。

### 3.3 默认存储位置（已确认改为分类目录）

用户确认：Docker 相关的面板托管数据统一放到：

```text
/opt/saopanel/docker/
```

建议最终布局：

```text
/opt/saopanel/docker/
  data/                        # dockerd data-root（overlay2、containers、volumes、image）
  compose/<project>/           # compose.yaml、.env、相对 bind 数据
  backups/compose/<project>/   # Compose 文件备份（可选，当前仍在 state/backups）
```

具体：

```text
Compose 项目：/opt/saopanel/docker/compose/<project>
相对挂载 ./halo2 -> /opt/saopanel/docker/compose/<project>/halo2
Compose 备份：/opt/saopanel/docker/backups/compose/<project>/<timestamp>
```

Docker 命名卷、镜像层、容器日志由 daemon 的 `data-root` 管理：

```text
data-root = /opt/saopanel/docker/data
```

**不要**把 `data-root` 直接设成 `/opt/saopanel/docker` 根目录：Docker 会在根下生成
`overlay2/containers/volumes/image/...`，和 `compose/` 混在一起，不方便备份和迁移。
推荐 `data-root=/opt/saopanel/docker/data`，`compose` 和 `data` 同级。

UI 在 Compose 创建/编辑窗口显示：

```text
默认存储位置：/opt/saopanel/docker/compose/<project>
相对挂载 ./halo2 -> /opt/saopanel/docker/compose/<project>/halo2
```

后端增加只读信息：

```text
GET /api/v1/compose/storage
{
  root: "/opt/saopanel/docker/compose",
  project_path: "/opt/saopanel/docker/compose/halo"
}
```

`composeManager` 当前实际根是 `paths.Default().Root()/compose`，需要改为
`paths.Default().DockerRoot()/compose`；新增 `paths.Docker()` /
`paths.Compose()` 两个统一入口，禁止再散落字符串。

### 3.3.1 当前容器数据实际位置（迁移前）

当前代码下数据是分裂的：

```text
Compose 文件/相对 bind:
  /opt/saopanel/compose/<project>/

Docker 命名卷/镜像/容器层:
  /var/lib/docker/...          # Docker 默认 data-root

面板绝对 bind 允许根:
  /opt/saopanel/www
  /opt/saopanel/data
```

因此现在**不是**全部在 `/opt/saopanel/docker`。要满足“全部迁移”，需要分两类：

1. **Compose 项目目录**：移动 `/opt/saopanel/compose` 到
   `/opt/saopanel/docker/compose`，并修改代码根路径。
2. **Docker daemon 数据**：停止 dockerd，移动 `/var/lib/docker` 到
   `/opt/saopanel/docker/data`，在 `/etc/docker/daemon.json` 设置
   `"data-root": "/opt/saopanel/docker/data"`。

`/opt/saopanel/www`、`/opt/saopanel/data` 是站点/应用 bind 数据，不是 Docker
内部数据。若把它们也迁到 `docker/`，会改变站点路径、应用配置和现有挂载，属于
独立迁移，不能在 Docker 迁移里顺手做。

### 3.3.2 迁移 runbook（高风险，需维护窗口）

1. 记录现状：

```bash
docker info --format '{{.DockerRootDir}}'
docker ps -a
docker volume ls
du -sh /var/lib/docker /opt/saopanel/compose
df -h /opt/saopanel
```

2. 备份：

```bash
systemctl stop saopanel-agent saopanel
docker stop $(docker ps -q) || true
systemctl stop docker.socket docker
rsync -aHAX --info=progress2 /var/lib/docker/ /opt/saopanel/docker/data/
cp -a /opt/saopanel/compose /opt/saopanel/docker/compose
```

3. 配置 Docker：

```json
{
  "data-root": "/opt/saopanel/docker/data"
}
```

4. 启动并验证：

```bash
systemctl start docker
docker info --format '{{.DockerRootDir}}'
docker ps -a
docker volume ls
systemctl start saopanel
systemctl start saopanel-agent
```

5. Compose 代码切换后重新 `up -d` 一次，让容器 label 的 working_dir 更新到新路径。
6. 保留旧 `/var/lib/docker` 至少一个维护周期，确认回滚不需要后再删。

风险：

- Docker 运行中移动 data-root 会损坏数据；必须停 daemon。
- overlay2 依赖文件属性，使用 `rsync -aHAX`，不要 `cp -r`。
- 旧 Compose 容器的 `com.docker.compose.project.working_dir` label 仍指旧目录；
  迁移后要重建/重新 up。
- 目标盘空间必须大于 `du -sh /var/lib/docker`。

### 3.4 相对 bind 目录（已确认不自动管理）

用户确认 `./halo2`、`./db` 只是示例，不需要面板自动创建/chown。

因此：

- 不新增 `prepare_binds` / `uid` / `gid`。
- Compose 只负责写 `compose.yaml`，相对 bind 目录由 Docker/镜像自身创建。
- UI 仅提示相对路径会落在：

```text
/opt/saopanel/docker/compose/<project>/<relative>
```

- 若容器非 root 写权限失败，由用户在 compose 中加 `user:` 或自行创建目录，
  面板不替用户 chown。

### 3.5 Compose 校验补充

当前校验需要补：

- 顶层 `networks`：拒绝 `driver: host` 等危险 driver；允许 `bridge`、用户自定义 bridge
- `network_mode: service:xxx` 是否允许？当前只拒绝 host；保持现有范围
- `external: true` 网络：允许读，但不能由面板创建；提示
- `depends_on.condition` 是 Compose 语义，不拦截
- `healthcheck.test` 是容器内命令，不执行在 host，不拦截
- `restart: on-failure:3` 允许
- `environment` 中密码不写入日志
- `image` 必须非空；顶层 `name` 可忽略/不允许覆盖 project name

示例中的 `postgres:19` 可能不是有效 tag，错误应在 pull/up 阶段返回 Docker 原文，不伪造成功。

### 3.6 镜像拉取（已确认）

用户确认：**pull 失败不启动**。

方案：

- “保存并启动”默认先执行 compose pull，成功后 `up -d`。
- pull 失败立即返回错误，绝不继续 up。
- “仅保存”不 pull。
- 私有仓库凭据走临时 `DOCKER_CONFIG`，不写项目目录。

## 4. API 方案

不需要新 Compose 创建 API。复用：

```text
PUT /api/v1/compose/{project}
{
  "yaml": "...",
  "env": "...",
  "up": true,
  "pull": true,
  "prepare_binds": true,
  "uid": 1000,
  "gid": 1000
}
```

建议新增字段全部可选，缺省保持：

```text
up=false? 现有默认 saveCompose 是 true
pull=false
prepare_binds=false（兼容）
```

新增只读：

```text
GET /api/v1/compose/storage
-> {root, project_path}
```

`DockerComposeSaveResult` 增加：

```json
{
  "project": "halo",
  "path": "/opt/saopanel/compose/halo/compose.yaml",
  "project_dir": "/opt/saopanel/compose/halo",
  "created_dirs": ["./halo2", "./db"],
  "services": ["halo","halodb"],
  "started": true,
  "pulled": true,
  "output": "..."
}
```

## 5. UI 方案

### 5.1 新建容器

`DockerCreateEntry.vue`：

- 增加 mode tabs
- Compose mode fields:
  - project name
  - storage path read-only
  - YAML textarea
  - env textarea
  - prepare binds checkbox + uid/gid
  - pull before up checkbox
  - save-only / save+start
- YAML 变化时实时显示：
  - service 列表
  - 识别到的 `./` bind 及解析后的绝对路径
  - 网络名
  - 可能的风险（privileged、host network、docker.sock）→ 直接禁止保存
- 不把 YAML 拆成表单；保持自由文本。

### 5.2 Compose 详情

`DockerComposeTab` 已经具备双栏；增加：

- 项目目录显示/复制
- “新建项目”与容器页共用创建面板
- 保存结果里的 `created_dirs` 展示

### 5.3 空态/错误

- 项目名冲突：`409 compose_project_exists` 时提示改名/编辑现有
- YAML 解析失败：显示行号附近错误（至少原错误文本）
- image pull 失败：不启动，显示 Docker stderr
- bind 权限失败：提示 UID/GID 或 `user:`
- compose 命令不存在：提示安装 compose plugin

## 6. 安全

保持现有安全边界：

- 不允许 privileged
- 不允许 host network/pid/ipc/userns
- 不允许 cap_add/devices
- 不允许 docker.sock 挂载
- 绝对 bind 仍只允许 `www`、`data`
- 相对 bind 只允许项目目录内，拒绝 `..`
- build context 只在项目目录
- 项目名严格 grammar，不进入 shell
- Compose 文件 128 KiB，project 64 services
- 私有仓库凭据只通过临时 DOCKER_CONFIG 注入，不写项目目录
- 不自动执行任意 shell；`healthcheck` 只在容器内运行

## 7. 验收用例

### 7.1 用户示例

```text
项目名: halo
compose.yaml: 用户 Halo 示例
默认存储位置: /opt/saopanel/compose/halo
```

预期：

1. 保存成功，`project_dir` 返回 `/opt/saopanel/compose/halo`
2. `compose.yaml` 存在 0600
3. `./halo2`、`./db` 按选项创建在项目下
4. 顶层 `halo_network` 创建
5. `halo`/`halodb` 两个 service 被识别
6. `depends_on`/healthcheck 原样交给 Compose
7. `pull` 成功后才 up；pull 失败不启动
8. 列表显示项目、成员数、状态
9. 日志/终端/停止/删除可用
10. 删除默认保留卷，显式勾选才 `--volumes`

### 7.2 简化真实 Docker E2E

用 alpine 或 busybox 代替 Halo，避免拉大镜像：

```yaml
services:
  web:
    image: busybox:1.36
    command: ["sh","-c","mkdir -p /data; echo ok > /data/hi; sleep 60"]
    volumes:
      - ./data:/data
    networks: [demo]
networks:
  demo:
```

验证 compose 创建、up、文件、网络、相对 bind、down、remove。

### 7.3 负例

- 空 services → 422
- `privileged: true` → 422
- `/var/run/docker.sock` → 422
- `./../escape` → 422
- 项目名 `../x` → 422
- 项目重名 → 409
- pull 失败 → 不 up
- bind 目录已存在 → 不覆盖/chown

## 8. 实施拆分

### P11-1 后端存储/API

- `GET /v1/compose/storage`
- save body optional `pull/prepare_binds/uid/gid`
- `SaveWithEnv` create project dir/binds, optional pull
- Result fields
- tests

### P11-2 新建容器 Compose 模式

- `DockerCreateEntry` mode tabs
- reuse ComposeEditorModal
- project name/path preview
- save-only/start
- tests

### P11-3 权限/安全

- top-level network validation
- bind dir creation/chown
- private registry DOCKER_CONFIG
- error mapping

### P11-4 E2E/UI 验收

- real Docker simple compose
- Halo YAML validation only（不实际拉 2.27 大镜像）
- browser click-through
- volume/down/remove
- no privileged/socket

## 9. 不做

- 不做完整 Compose 表单（所有字段 UI 化）
- 不自动迁移 `/opt/saopanel/compose` 到其他目录
- 不允许任意 host bind
- 不允许 privileged/cap_add/devices/host network
- 不管理 Docker daemon `data-root`
- 不把命名卷备份伪装成 Compose 备份

## 10. 需要确认

1. 默认存储位置是否接受：

```text
/opt/saopanel/compose/<project>
```

还是必须改成：

```text
/opt/saopanel/data/compose/<project>
```

后者需要迁移旧项目。

2. `./halo2`、`./db` 是否要面板自动创建并 chown 到指定 UID/GID？
   建议要，默认 1000:1000 或用户输入。

3. Compose 创建时是否默认先 pull 再 up？
   建议是，pull 失败不启动。

---

# 11. 决策修订（2026-12-11）：按归属分类，不盲目全搬

> 本节覆盖前文“默认存储位置”的旧描述。用户明确：
> 除了用户自己写的 Compose 或自己指定的目录，其他面板托管数据才放在
> `/opt/saopanel/docker/`；不要把 `/opt/saopanel` 下所有东西盲目搬进去。

## 11.1 总原则

只迁移**面板拥有且能证明归属**的数据：

1. 面板创建的 Compose 项目文件：迁移。
2. 面板新建的 Compose `.env`：随项目迁移。
3. 面板创建的相对 bind 数据：随项目目录迁移。
4. 面板的 Compose 文件备份：可选迁移到 `/opt/saopanel/docker/backups`。
5. Docker daemon 的镜像/容器层/命名卷：只有用户明确要做全局 data-root 迁移时才移动。
6. 用户自己写的 Compose、用户指定目录、用户 absolute bind、站点 `www`/`data`：
   **不自动迁移**。

禁止执行：

```bash
mv /opt/saopanel/* /opt/saopanel/docker/
```

也不要把 `/opt/saopanel/www`、`/opt/saopanel/data` 当成 Docker 数据一并搬走。

## 11.2 最终目录与归属矩阵

```text
/opt/saopanel/docker/
  compose/                    # 面板创建的 Compose 项目默认根
    <project>/
      compose.yaml
      .env
      <relative-bind>/
  data/                       # 可选：dockerd data-root
    overlay2/
    containers/
    volumes/
    image/
  backups/
    compose/<project>/<timestamp>/
```

| 对象 | 默认位置 | 用户可覆盖 | 是否自动迁移 |
|---|---|---|---|
| 面板新建 Compose 项目 | `/opt/saopanel/docker/compose/<project>` | 可选自定义绝对目录 | 是，旧 `/opt/saopanel/compose` |
| Compose `.env` | 项目目录 | 否 | 随项目 |
| Compose 相对 bind `./x` | 项目目录下 | 由 YAML 决定 | 随项目目录 |
| Compose 绝对 bind `/x` | 用户指定 | 是 | **否** |
| 单容器 bind | 用户填写 | 是 | **否** |
| Docker 命名卷 | `/opt/saopanel/docker/data/volumes`（启用 data-root 后） | Docker volume driver | 仅 data-root 迁移 |
| 镜像/容器层/日志 | `/opt/saopanel/docker/data`（启用后） | 否 | 仅 data-root 迁移 |
| 站点 `www`、应用 `data` | `/opt/saopanel/www`、`/opt/saopanel/data` | 现有路径 | **否** |
| 用户自己的 Compose 文件 | 用户指定目录 | 是 | **否** |

## 11.3 默认 Compose 根

代码当前实际：

```text
paths.Default().Root() + /compose
= /opt/saopanel/compose
```

目标：

```text
paths.Default().DockerRoot() + /compose
= /opt/saopanel/docker/compose
```

新增统一路径函数，禁止业务代码拼字符串：

```go
paths.Default().DockerRoot()   // /opt/saopanel/docker
paths.Default().ComposeRoot()  // /opt/saopanel/docker/compose
paths.Default().ComposeDir(p)  // /opt/saopanel/docker/compose/<p>
paths.Default().DockerData()   // /opt/saopanel/docker/data
```

`composeManager.root` 改为 `paths.Default().ComposeRoot()`。

## 11.4 用户指定项目目录

如果允许用户在创建 Compose 时指定目录，不能只把路径当请求参数用完就丢：

- 默认：`/opt/saopanel/docker/compose/<project>`
- 自定义：用户输入的绝对目录
- 需要持久化“项目名 → 实际目录”的映射，否则 `GET file`、`up`、`down`、`logs`
  会回退到默认根，找不到项目。

建议新增 agent 表：

```sql
CREATE TABLE sp_docker_compose_projects (
  project      TEXT PRIMARY KEY,
  project_dir  TEXT NOT NULL,
  source       TEXT NOT NULL, -- default | custom | discovered
  created_at   INTEGER NOT NULL
);
```

或等价的 state JSON；但数据库更容易保证唯一性和迁移。

规则：

- 项目名仍走 `NormalizeProject`。
- 自定义目录必须是绝对路径，不能是 `/`，不能含 `..`，解析 symlink 后仍需在允许根内。
- 自定义目录不能指向 `/var/run/docker.sock` 所在目录或其他项目目录。
- 目录和文件权限沿用 0700/0600。
- 如果目录已存在，必须是空目录或不含面板不认识的 `compose.yaml`；否则要求确认。
- 自定义目录不自动移动到 `/opt/saopanel/docker`。
- 列表返回 `working_dir`、`storage_source`，UI 明确标记“默认/自定义/外部发现”。

## 11.5 Compose 文件校验与用户自定义 bind

当前校验只允许绝对 bind 在：

```text
/opt/saopanel/www
/opt/saopanel/data
```

用户的 Compose 可能有自己的绝对路径。需要区分两种模式：

### 默认安全模式

- 绝对 bind 仍限制在 `www`、`data`、以及新的
  `/opt/saopanel/docker/binds`（如果启用单容器 bind 根）。
- 相对 bind 只允许项目目录内。
- 适合普通用户/非 root 场景。

### 管理员自定义模式（P9 全 root 语义）

- 允许用户指定绝对 bind，但必须：
  - 明确确认“这是宿主机路径”；
  - 拒绝 `/`、`..`、`/var/run/docker.sock`、`/proc`、`/sys`、`/dev`；
  - 记录审计；
  - 不自动创建/chown 用户目录；
  - 失败时返回 Docker 原始错误。
- 不允许借此放开 privileged、host network、cap_add、devices。

不要把“允许自定义目录”误实现成“所有 bind 无条件放开”。

## 11.6 单容器创建的数据位置

单容器表单当前没有默认 bind；用户填写 `binds` 才挂载。

修订后：

- 用户不填 bind：使用 Docker 命名卷/匿名卷，落在 Docker data-root。
- 用户填 bind：保留用户路径，不强行改到 `/opt/saopanel/docker`。
- 面板可以提供“默认 bind 根”建议：

```text
/opt/saopanel/docker/binds/<container>
```

但只有用户主动选择“使用面板默认目录”时才创建。
- 不把 `www`/`data` 自动迁到 `docker/binds`。

## 11.7 Docker daemon data-root 是否迁移

这是**全局**操作，不是 Compose 项目级：

```text
当前默认：/var/lib/docker
目标可选：/opt/saopanel/docker/data
```

影响：

- 所有容器（包括用户自己 `docker run` 的）
- 所有镜像、命名卷、overlay2、容器日志
- 现有容器/Compose 的卷引用

因此只有在用户明确同意“全局 Docker 数据都放到 `/opt/saopanel/docker/data`”时才执行：

1. 停 panel/agent/containers/dockerd
2. `rsync -aHAX /var/lib/docker/ /opt/saopanel/docker/data/`
3. `/etc/docker/daemon.json` 设置 `data-root`
4. 启动验证
5. 保留旧目录一个维护周期

如果用户只是要 Compose 项目分类存放，不需要动 `/var/lib/docker`。

## 11.8 迁移清单（按归属）

### A. 必迁：面板 Compose 项目

```bash
# 停止面板/agent，确认无 compose up/down 任务
rsync -aHAX /opt/saopanel/compose/ /opt/saopanel/docker/compose/
```

完成后：

- 代码 Compose 根指向新目录
- 旧 `/opt/saopanel/compose` 只读保留
- 重新 `up -d` 刷新 working_dir label
- 验证 `compose` 列表、file、logs、down

### B. 可选：面板 Compose 备份

```bash
rsync -aHAX /opt/saopanel/state/backups/docker-compose/ \
  /opt/saopanel/docker/backups/compose/
```

代码中的 `composeBackupDir` 改成新根；历史备份保留只读。

### C. 可选：全局 Docker data-root

按 11.7 执行；不包含在 A/B 内。

### D. 不迁：用户数据

- 用户自定义 Compose 目录
- 用户 absolute bind
- `/opt/saopanel/www`
- `/opt/saopanel/data`
- 外部挂载/NFS/对象存储

迁移前输出清单，逐项确认；不要递归移动整个 `/opt/saopanel`。

## 11.9 创建流程（修订）

```text
新建容器
  [ 单容器 ] [ Compose 项目 ]

Compose:
  项目名            [halo]
  项目目录          (默认 /opt/saopanel/docker/compose/halo)
                    [ ] 使用自定义目录
  compose.yaml      [粘贴文本]
  .env              [可选]
  [x] 启动前 pull
  [仅保存] [保存并启动]

保存并启动:
  validate project name
  resolve project_dir (default/custom)
  validate YAML against policy
  create project_dir 0700
  write compose.yaml 0600
  write .env 0600
  compose pull
    fail -> return error, do not up
  compose up -d
  return project_dir, services, pull/up output
```

## 11.10 验收补充

- 默认 Compose 项目落在 `/opt/saopanel/docker/compose/<p>`
- 自定义目录项目落在用户指定目录，重启后仍能从列表定位
- 用户 absolute bind 不被强行改写
- `www`/`data` 不被迁移
- pull 失败时容器未启动
- 旧 `/opt/saopanel/compose` 中面板项目迁移后可列出、可 up
- 用户自己的 Compose 目录不被扫描/搬迁（除非显式导入）
- 迁移报告列出：已迁移、跳过、用户自定义、待确认

## 11.11 仍待确认

1. 是否启用全局 `data-root=/opt/saopanel/docker/data`？
   - 启用：所有 Docker 引擎数据迁移，影响用户自建容器。
   - 不启用：只迁移面板 Compose 项目；命名卷仍在 `/var/lib/docker`。
2. 自定义 Compose 项目目录是否需要 UI 输入，还是只支持用户手工放置后“导入”？
3. 单容器 bind 是否需要新增默认根 `/opt/saopanel/docker/binds`，还是继续让用户填写。

---

# 12. 决策修订二（开发期，不兼容旧版本）

> 用户确认：
> 1. 需要把 Docker 全局数据迁到 `/opt/saopanel/docker/`，开发期不要求兼容旧路径。
> 2. “新建容器”弹窗改为双栏，可选择 Compose 创建。
> 3. 新增单容器默认 bind 根；UI 留输入框，空值默认
>    `/opt/saopanel/docker/binds/<container>`。

## 12.1 最终规范路径（唯一真源）

从这一版开始，只认以下路径，不再兼容旧路径：

```text
/opt/saopanel/docker/
  data/                         # dockerd data-root
  compose/
    <project>/
      compose.yaml
      .env
      <relative-bind>/
  binds/
    <container>/
  backups/
    compose/
      <project>/
        <timestamp>/
```

规则：

- 面板创建的 Compose 项目默认：`/opt/saopanel/docker/compose/<project>`
- Docker 引擎数据：`/opt/saopanel/docker/data`
- 单容器默认 bind 根：`/opt/saopanel/docker/binds/<container>`
- Compose 备份：`/opt/saopanel/docker/backups/compose/<project>/<timestamp>`
- 旧的 `/opt/saopanel/compose` 不再读写；迁移后删除或只读保留，不作为 fallback。
- 不再同时接受两套根路径，避免“写新读旧”的隐蔽 bug。

开发期建议：

- 新装环境直接生成 `daemon.json`：`data-root=/opt/saopanel/docker/data`
- 已有开发机一次性迁移，不实现自动迁移器。
- 测试 fixture 直接使用新路径，不保留旧路径测试。

## 12.2 Docker data-root 迁移（开发期）

一次性维护窗口：

```bash
systemctl stop saopanel-agent saopanel
docker stop $(docker ps -q) || true
systemctl stop docker.socket docker

mkdir -p /opt/saopanel/docker/data
rsync -aHAX /var/lib/docker/ /opt/saopanel/docker/data/

cat > /etc/docker/daemon.json <<'JSON'
{
  "data-root": "/opt/saopanel/docker/data"
}
JSON

systemctl start docker
docker info --format '{{.DockerRootDir}}'
systemctl start saopanel
systemctl start saopanel-agent
```

验证：

```text
docker info DockerRootDir = /opt/saopanel/docker/data
docker ps -a
docker volume ls
panel Docker status
compose list
```

开发期可接受：

- 迁移失败直接回滚旧 `/var/lib/docker`
- 不实现双 data-root 自动检测
- 不保留运行时兼容代码

风险：

- 所有容器/镜像/命名卷都受影响，不只是面板容器。
- 必须停 dockerd，不能在线 `mv`。
- 使用 `rsync -aHAX` 保留 overlay2 属性。
- 迁移后 Compose 容器要重新 `up -d` 刷新 working_dir label。

## 12.3 新建容器弹窗：双栏结构

当前 `DockerCreateEntry.vue` 只有单栏单容器表单。改成：

```text
┌──────────────────────────────────────────────────────────────┐
│ 新建容器                                                   × │
├───────────────┬──────────────────────────────────────────────┤
│ 创建方式       │ 右侧：当前方式的表单                          │
│               │                                              │
│ ● 单容器       │  单容器：                                    │
│ ○ Compose 项目 │   名称 / 镜像 / 端口 / 环境 / 数据根目录 ...  │
│               │                                              │
│ 默认位置       │  Compose：                                   │
│ /opt/...       │   项目名 / 项目目录 / compose.yaml / .env     │
│               │   [ ] 启动前 pull                             │
│               │                                              │
│ 提示           │   [仅保存] [保存并启动]                       │
└───────────────┴──────────────────────────────────────────────┘
```

要求：

- 左栏 240–280px，只放“创建方式”导航、当前默认位置和简短提示；不放主表单。
- **右栏只渲染当前选中的一种方式**：
  - 选“单容器”时只显示单容器表单；
  - 选“Compose 项目”时只显示 Compose 表单；
  - 不允许两个表单同时显示，也不使用左右并排的两套表单。
- 切换时保留各自草稿到内存（可选），但 DOM 中同一时刻只挂载一个表单。
- 左栏显示当前方式的默认存储位置：
  - 单容器：`/opt/saopanel/docker/binds/<container>`
  - Compose：`/opt/saopanel/docker/compose/<project>`
- 移动端（<760px）退化为上下布局：先创建方式，再表单；仍然只显示当前方式。
- Modal 宽度建议 960px；YAML 编辑器在右栏占满，保证可粘贴长文本。
- 不使用新 UI 库；继续使用现有 `UiModal/UiForm/UiInput/UiTextarea/UiButton`。
- 组件拆分（避免把两套表单塞进一个 3000 行文件）：
  - `CreateContainerModal.vue`：双栏外壳 + mode 状态
  - `SingleContainerForm.vue`：现有单容器字段
  - `ComposeCreateForm.vue`：从 `ComposeEditorModal` 抽出的纯表单
  - `ComposeEditorModal.vue`：继续作为 Compose tab 的弹窗外壳，内部复用 `ComposeCreateForm.vue`

### 12.3.1 Compose 右栏

```text
项目名        [halo]
项目目录      [/opt/saopanel/docker/compose/halo]  [自定义]
compose.yaml  [大文本编辑器，等宽字体]
.env          [可选，等宽字体]
[x] 启动前 pull
[仅保存] [保存并启动]
```

- 项目名必填；默认 `compose-<timestamp>`，识别到首个 service 可提示但不自动覆盖。
- 项目目录默认只读展示；勾选“自定义”后可输入绝对路径。
- YAML 编辑器下方显示解析结果：
  - services 列表
  - 相对 bind 及解析后的绝对路径
  - 顶层 networks
  - 被拒绝配置（privileged/host network/docker.sock）
- 保存中禁止重复提交。
- pull 失败：错误显示在右栏，不关闭弹窗，不执行 up。

### 12.3.2 单容器右栏

保留现有字段，并新增：

```text
数据根目录   [/opt/saopanel/docker/binds/<container>]  （可清空/覆盖）
```

- 字段旁说明：仅用于相对 bind / 默认 bind；绝对 bind 以用户填写为准。
- 容器名空时由后端生成 `sp-<12 hex>`；生成后默认根同步更新预览。
- 不自动创建空目录，除非用户实际添加了相对 bind。

## 12.4 单容器默认 bind 根

新增可选字段：

```text
bind_root: string
```

默认值由后端计算：

```text
/opt/saopanel/docker/binds/<container-name>
```

解析规则：

| 用户 bind 写法 | 解析 |
|---|---|
| `/abs/path:/container/path` | 保留绝对路径；按 bind 策略校验 |
| `./data:/container/path` | `bind_root/data` |
| `data:/container/path`（相对源） | `bind_root/data` |
| 不填 bind | 不创建任何默认挂载 |

说明：

- 默认根不是“自动把整个容器数据挂进去”，因为不同镜像的数据路径不同。
- 默认根只用于**用户添加相对 bind 时**的宿主目录。
- 如果用户完全不填 bind，容器使用 Docker 命名卷/匿名卷，落在 dataroot。
- 用户填写绝对路径时，不强行改写到 `/opt/saopanel/docker/binds`。
- `bind_root` 为空时使用默认；填写时必须是绝对路径，且不能是 `/`、不能含 `..`。
- 默认根目录按需创建：
  - 只有存在相对 bind 才创建；
  - 权限 0755；
  - 不自动 chown；用户需要 UID/GID 时自己在容器里加 `user:`。
- **Compose 不创建 `./halo2`、`./db` 等相对 bind 目录**：
  - 用户已明确这些只是示例；
  - Compose 相对 bind 由 Docker/镜像处理；
  - 面板只写 compose.yaml，不替用户 mkdir/chown。

安全：

- `bind_root` 不可指向 `/var/run`、`/proc`、`/sys`、`/dev`。
- 相对 bind 不能 `..` 越过 `bind_root`。
- 绝对 bind 仍保留现有策略；如放开到任意路径，仅管理员模式并要求确认。

## 12.5 Compose 自定义项目目录

UI 提供“自定义项目目录”复选框：

- 默认路径：`/opt/saopanel/docker/compose/<project>`
- 自定义：用户填绝对路径
- 需要持久化 project → dir 映射，否则列表/文件/up/down 找不到。

建议表：

```sql
CREATE TABLE sp_docker_compose_projects (
  project      TEXT PRIMARY KEY,
  project_dir  TEXT NOT NULL UNIQUE,
  source       TEXT NOT NULL, -- default | custom
  created_at   INTEGER NOT NULL
);
```

行为：

- 默认项目不写表也可以由根目录推导；但为了统一，建议所有项目都写。
- 自定义目录必须：
  - 绝对路径
  - 不在 `/opt/saopanel/docker/compose` 内也可
  - 不能是 `/`、`..`、`/var/run/docker.sock`
  - 解析 symlink 后不能越界
  - 已存在时必须是空目录或不含 `compose.yaml`
- 自定义目录不自动迁移到默认根；尊重用户选择。
- 列表返回 `working_dir`、`storage_source`，UI 标记“默认/自定义”。

## 12.6 API 变更

单容器创建：

```text
POST /api/v1/containers
{
  "image": "...",
  "name": "...",
  "binds": ["./data:/data"],
  "bind_root": "/opt/saopanel/docker/binds/my-app"
}
```

后端：

- `bind_root` 可选；空 → `docker/binds/<resolved-name>`
- 解析相对 bind
- 校验绝对路径/越界
- 创建实际需要的目录
- 返回 `resolved_binds`、`bind_root`、`created_dirs`

Compose 保存：

```text
PUT /api/v1/compose/{project}
{
  "yaml": "...",
  "env": "...",
  "project_dir": "",       // 空=默认
  "up": true,
  "pull": true
}
```

只读：

```text
GET /api/v1/docker/storage
{
  "docker_root": "/opt/saopanel/docker",
  "data_root": "/opt/saopanel/docker/data",
  "compose_root": "/opt/saopanel/docker/compose",
  "bind_root": "/opt/saopanel/docker/binds",
  "backup_root": "/opt/saopanel/docker/backups/compose"
}
```

Compose 列表增加：

```json
{
  "working_dir": "/opt/saopanel/docker/compose/halo",
  "storage_source": "default|custom",
  "default_dir": "/opt/saopanel/docker/compose/halo"
}
```

## 12.7 代码改动面（实施时）

后端：

- `internal/paths`：新增 `DockerRoot/Data/Compose/Binds/Backups`
- `internal/agentcore/docker_tool.go`：`newAgentDocker` 用新路径
- `internal/agentcore/docker_compose.go`：compose root、项目映射
- `internal/agentcore/docker_compose_actions.go`：备份根
- `internal/agentcore/api_docker*`：storage 路由、save body、create body
- `internal/dockerctl`：单容器 bind 解析、默认根、创建目录
- migration：`sp_docker_compose_projects`

前端：

- `DockerCreateEntry.vue`：双栏 + mode
- `ComposeEditorModal.vue`：可嵌入 Compose 表单
- `api/docker.ts`：storage、bind_root、project_dir
- `DockerSettingsTab.vue`：显示默认 Docker 存储位置（只读）
- 测试：`docker-ui.test.mjs`、`docker.test` 契约

部署：

- 新 `daemon.json` data-root
- 一次性迁移 `/var/lib/docker`、`/opt/saopanel/compose`
- 新路径权限 0700；`binds` 0755

## 12.8 验收

### 单容器

- 不填 bind → 不创建 bind 目录，使用 Docker 命名卷
- 填 `./data:/data`、bind_root 空 → 创建
  `/opt/saopanel/docker/binds/<container>/data`
- 填绝对路径 → 保留，不强行迁移
- 填 `../escape` → 422
- 填 `/var/run/docker.sock` → 422

### Compose

- 默认项目 → `/opt/saopanel/docker/compose/<project>`
- 自定义项目 → 用户目录，重启后列表仍可定位
- 用户 Halo 示例的 `./halo2`/`./db` 落在项目目录
- pull 失败 → 不 up
- 旧 `/opt/saopanel/compose` 不再被读写

### 全局

```text
docker info DockerRootDir = /opt/saopanel/docker/data
```

所有 Docker 数据在 `/opt/saopanel/docker/` 下，但用户自定义目录/绝对 bind 不被强行搬迁。

## 12.9 不做

- 不做旧路径兼容/双读
- 不自动迁移用户自定义 Compose
- 不自动迁移 `/opt/saopanel/www`、`/opt/saopanel/data`
- 不自动 chown bind 目录
- 不把 `data-root` 设成 `/opt/saopanel/docker` 根
- 不允许 privileged/host network/docker.sock


---

# 13. 实施前检查清单（计划定稿）

## 13.1 已确认决策

| 编号 | 决策 | 状态 |
|---|---|---|
| D1 | Compose 默认根 `/opt/saopanel/docker/compose/<project>` | 已确认 |
| D2 | Docker 引擎 data-root `/opt/saopanel/docker/data` | 已确认 |
| D3 | 单容器默认 bind 根 `/opt/saopanel/docker/binds/<container>` | 已确认 |
| D4 | 新建容器双栏；右侧切换显示，绝不并排显示两套表单 | 已确认 |
| D5 | Compose 创建支持粘贴 YAML；pull 失败不 up | 已确认 |
| D6 | 不自动创建/chown Compose 的 `./halo2`、`./db` | 已确认 |
| D7 | 不兼容旧 `/opt/saopanel/compose` 路径 | 已确认 |
| D8 | 用户自定义 Compose 目录/绝对 bind 不被强制迁移 | 已确认 |

## 13.2 代码改动清单（实施必须全部覆盖）

### 路径

- [ ] `internal/paths` 新增：`DockerRoot()`、`DockerData()`、`ComposeRoot()`、`BindsRoot()`、`ComposeBackupsRoot()`
- [ ] `newAgentDocker` / `newComposeManager` 改用新路径
- [ ] `composeBackupDir` 改为 `docker/backups/compose`
- [ ] 搜索并清除所有 `/opt/saopanel/compose` 运行时拼接
- [ ] 不保留旧路径 fallback

### Docker data-root

- [ ] `deploy` 安装脚本生成/合并 `/etc/docker/daemon.json`
- [ ] 保留已有 `registry-mirrors`、`log-driver` 等键，只加/改 `data-root`
- [ ] 单元测试/脚本测试：合并 JSON、备份原文件、非法 JSON 拒绝
- [ ] 迁移 runbook：停 docker、rsync、启动、验证 `DockerRootDir`

### Compose

- [ ] 默认项目目录 `/opt/saopanel/docker/compose/<project>`
- [ ] 自定义项目目录：持久化 project→dir
- [ ] `GET /api/v1/compose/storage`
- [ ] `PUT /api/v1/compose/{project}` 支持 `project_dir`、`pull`
- [ ] pull 失败不执行 up
- [ ] 项目列表返回 `working_dir`、`storage_source`
- [ ] 旧 `/opt/saopanel/compose` 不再读写
- [ ] Compose 表单复用，不复制 YAML 编辑器

### 单容器

- [ ] `POST /api/v1/containers` 支持 `bind_root`
- [ ] 空 bind_root → `docker/binds/<resolved-name>`
- [ ] 相对 bind 解析到 bind_root
- [ ] 绝对 bind 保留用户路径
- [ ] 不填 bind → 不创建目录
- [ ] 拒绝 `/`、`..`、docker.sock
- [ ] 返回 `bind_root`、`resolved_binds`、`created_dirs`

### UI

- [ ] `CreateContainerModal.vue` 双栏 + mode
- [ ] `SingleContainerForm.vue`
- [ ] `ComposeCreateForm.vue`
- [ ] 右侧 `v-if` 切换，绝不并排
- [ ] 切换不互相覆盖草稿
- [ ] 默认存储位置显示
- [ ] 自定义项目目录 UI
- [ ] 单容器数据根目录 UI
- [ ] 移动端上下布局
- [ ] 错误状态：pull 失败/YAML 失败/重名/权限
- [ ] 所有按钮使用现有 UI 组件

### 安全

- [ ] privileged 拒绝
- [ ] host network/pid/ipc/userns 拒绝
- [ ] cap_add/devices 拒绝
- [ ] docker.sock 拒绝
- [ ] 绝对 bind 策略保持
- [ ] 自定义目录不越界
- [ ] 项目名严格 grammar
- [ ] 私有 registry 凭据不落项目目录

## 13.3 测试清单

### 后端

- [ ] paths 新路径单测
- [ ] daemon.json 合并、备份、非法 JSON
- [ ] Compose 默认/自定义目录保存、列表、file、up、down
- [ ] Compose pull 失败不 up
- [ ] 单容器 bind_root 默认/自定义
- [ ] 相对 bind 解析、越界拒绝
- [ ] 无 bind 不创建目录
- [ ] 旧路径不再出现

### 前端

- [ ] 双栏模式切换只渲染一个表单
- [ ] Compose YAML 粘贴/保存
- [ ] 默认位置显示
- [ ] bind_root 默认值随容器名更新
- [ ] pull 失败错误不关闭弹窗
- [ ] 移动端

### 真实 Docker（安全）

- [ ] busybox compose up/down
- [ ] relative bind 落在新目录
- [ ] Halo YAML 只做校验，不拉大镜像
- [ ] data-root 迁移后 `docker info` 正确
- [ ] 旧容器 label 刷新

## 13.4 计划完整性检查

本计划已经覆盖：

- 默认 Compose 路径
- 全局 Docker data-root
- 自定义项目目录
- 单容器默认 bind 根
- 双栏切换 UI
- YAML 创建与 pull 失败处理
- 无旧版本兼容
- 迁移 runbook
- 安全边界
- 测试与验收

**没有未定义的实现项。** 剩余仅为执行风险确认：

1. 生产 Docker data-root 迁移需要停 dockerd 维护窗口。
2. 迁移前需确认 `/opt/saopanel` 目标盘剩余空间 ≥ 当前 `/var/lib/docker`。
3. 迁移后旧 `/var/lib/docker` 保留一个周期再删。

## 13.5 执行顺序

1. 更新 paths + data-root 安装/迁移脚本
2. 后端 Compose 根/项目映射/pull
3. 后端单容器 bind_root
4. 前端双栏与两个表单
5. 单测/契约测试
6. 开发环境真实 Docker E2E
7. 生产维护窗口迁移
8. 浏览器验收

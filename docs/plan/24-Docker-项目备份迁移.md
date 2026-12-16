# P12：Docker 项目备份包与 A→B 机器迁移计划

> 状态：仅计划，未改代码。
> 目标：把 A 机器上的 Docker Compose 项目、普通镜像、命名卷和项目 bind 数据
> 打包成一个可下载归档，在 B 机器上传、校验、恢复并启动。

## 1. 当前能力与差距

已支持：

- 单个 Docker 镜像导出 tar / 导入 tar/tar.gz（4 GiB 上限）
- 镜像 push / pull / build
- Compose `compose.yaml`、`.env`、override 文件备份
- 面板数据库、auth key、panel.yaml 自备份（恢复仅 CLI）
- 数据库 dump/恢复/SQL 导入
- 站点文件 + 数据库备份

缺少：

- 一个 Compose 项目的完整归档：镜像 + 卷 + 相对 bind + 配置
- 命名卷导出/导入
- 项目归档的 UI 下载、上传、冲突处理
- 普通镜像的“批量导出/导入”
- 跨机器路径、UID/GID、架构和冲突检查

## 2. 产物格式

建议扩展名：

```text
<project>-backup-YYYYMMDD-HHMMSS.tar.gz
```

内部结构：

```text
manifest.json
compose/
  compose.yaml
  .env
  docker-compose.override.yml
  compose.override.yaml
images/
  <image-key>.tar
volumes/
  <volume-key>.tar.gz
binds/
  <relative-path>/...
metadata/
  inspect/...
  checksums.json
```

`manifest.json` 至少包含：

```json
{
  "format": "saopanel-docker-backup/v1",
  "created_at": "...",
  "source": {"hostname":"...", "panel_version":"...", "docker_version":"...", "arch":"amd64"},
  "project": "halo",
  "project_dir": "/opt/saopanel/docker/compose/halo",
  "services": ["halo","halodb"],
  "images": [{"ref":"...","digest":"...","archive":"images/x.tar","sha256":"..."}],
  "volumes": [{"name":"...","driver":"local","archive":"volumes/x.tar.gz","sha256":"..."}],
  "binds": [{"source":"./halo2","archive":"binds/halo2","mode":"0755","uid":0,"gid":0}],
  "compose_sha256": "...",
  "warnings": ["..."],
  "unsupported": ["..."]
}
```

## 3. 导出流程

### 3.1 项目范围

输入：项目名 `project`。

1. 从 `composeManager` 定位项目目录，读取 compose 文件。
2. 解析 services：
   - `image:`：收集镜像引用。
   - `build:`：没有可复用镜像时，先构建或给出警告。
   - `volumes:`：区分命名卷、相对 bind、绝对 bind、匿名卷。
3. 读取 `.env` 和 override 文件。
4. 生成 manifest（暂不写最终包）。

### 3.2 镜像

对每个镜像：

- 先 `docker image inspect` 获取 image ID、digest、平台。
- 使用现有 `dockerctl.ExportImage` 导出 tar。
- 按 image ID/digest 去重，避免同一基础镜像重复打包。
- `docker save` 的 tar 写入 `images/<key>.tar`。
- 保留原始引用和 digest；恢复时优先按 digest 校验，再加载 tag。

大镜像：

- 单镜像上限保持 4 GiB 的现有约束，或项目包内按 8 GiB 配置。
- 归档整体使用流式 tar.gz，不把全部镜像读进内存。
- 失败时清理半成品，不发布最终文件。

### 3.3 命名卷

优先只支持 `local` driver：

1. `GET /volumes/{name}` 获取 `Mountpoint`。
2. 仅当 mountpoint 位于 Docker data-root 下且为普通目录时，用 Go tar 打包 `_data`。
3. 写入 `volumes/<name>.tar.gz`，记录 driver、mountpoint（manifest 中可隐藏绝对路径）。
4. `volume` 被容器占用：默认停止项目后备份，保证一致性；在线模式明确警告。
5. `local` 之外的 plugin/远程卷：标记 `unsupported`，不假装成功。

恢复：

- 在 B 上 `docker volume create` 同名卷。
- 将归档解压到卷的 `Mountpoint`；只允许 local driver。
- 默认不覆盖已有卷；冲突可选择：
  - 跳过
  - 新建带后缀的卷
  - 显式覆盖（typed confirm）

### 3.4 bind 数据

- 相对 bind（`./halo2`、`./db`）：默认打包项目目录下路径。
- 绝对 bind：
  - 默认 **不打包**，在 manifest 标记 `external`，提示用户手动迁移；
  - 管理员勾选“包含绝对 bind”后才打包，并记录原绝对路径。
- 永远排除：
  - `/var/run/docker.sock`
  - `/proc`、`/sys`、`/dev`
- 路径必须防止 `..` 越界；tar 中不得写入绝对路径。
- 记录 mode/uid/gid，但恢复时默认按目标机 root 映射，不盲目还原宿主 UID。

### 3.5 一致性

两种模式：

```text
一致模式（默认）：
  docker compose stop
  导出镜像、卷、bind
  可选 docker compose start

在线模式：
  不停止容器
  警告：数据库/文件可能不一致
```

对数据库项目建议默认一致模式；UI 显示“会短暂停止项目”。

### 3.6 下载

归档写到：

```text
/opt/saopanel/docker/backups/projects/<project>/<timestamp>.tar.gz
```

API 返回：

```json
{
  "name": "...",
  "path": "...",
  "bytes": 123,
  "manifest": {...}
}
```

浏览器通过下载路由流式下载；不在前端持有完整归档。

## 4. 导入流程

### 4.1 上传

- 浏览器分片上传到 agent 的导入 staging：

```text
/opt/saopanel/docker/imports/<upload-id>/
```

- 上传使用现有 chunk 机制或新增专用 route；不得直接传文件系统路径。
- 完成后计算 SHA256，再进入校验。
- 上传目录 0700，24 小时过期清理。

### 4.2 校验

在任何写操作前校验：

- tar/gzip 可读，条目数量/总大小有上限
- 禁止绝对路径、`..`、symlink/hardlink 越界
- manifest 格式版本
- 每个文件 SHA256
- compose 可解析
- 镜像 digest/平台
- 卷 driver=local
- 目标项目名合法

### 4.3 冲突预检

导入 UI 先展示：

```text
项目已存在？
卷已存在？
bind 目录已存在？
镜像 tag 冲突？
```

默认策略：

```text
不覆盖
不删除
不启动
项目名冲突 -> 要求改名
卷冲突 -> 跳过或显式覆盖
bind 冲突 -> 跳过或显式覆盖
镜像 tag 冲突 -> 先按 digest 校验，不盲目标记
```

恢复动作需要 typed confirm，例如输入目标项目名。

### 4.4 恢复顺序

1. `docker load` 镜像（按 manifest 校验）
2. `docker volume create`（如不存在）
3. 解压卷数据到 local mountpoint
4. 解压 bind 到新项目目录
5. 写 `compose.yaml`、`.env`（0600）
6. 可选 `docker compose pull`（默认关闭，离线导入不联网）
7. 可选 `docker compose up -d`
8. 校验容器状态、端口、健康检查

失败回滚：

- 镜像保留（可复用）
- 新建卷/目录记录在事务清单，失败时只删除本次新建的项
- 不删除已存在的用户数据

## 5. 普通镜像批量备份

现有单镜像导出/导入保留。

新增：

- 本地镜像多选 → 批量导出为一个 `images-<timestamp>.tar`
- 批量导入时 `docker load`，返回加载的镜像列表
- 归档 manifest 记录每个镜像的 `ref/digest/arch`
- 大批量导出使用流式 tar，避免内存峰值

## 6. 独立容器（非 Compose）

第一阶段不把任意容器运行状态打包；提供：

- 容器镜像导出
- 容器 inspect 元数据导出
- 可选 `docker commit` 成镜像（需要明确警告：包含可写层，不等同于可复现构建）
- bind/命名卷仍按上面的卷/路径逻辑

完整“容器运行状态迁移”不可靠，不应作为默认能力；Compose 项目是首选迁移单位。

## 7. API / 代码范围（实施时）

Agent：

- `POST /v1/compose/{project}/backup-bundle`
- `GET /v1/compose/backups/{name}/download`
- `POST /v1/compose/backups/imports`（初始化上传）
- `PUT /v1/compose/backups/imports/{id}/chunks/{n}`
- `POST /v1/compose/backups/imports/{id}/complete`
- `POST /v1/compose/backups/imports/{id}/restore`
- `GET /v1/compose/backups/imports/{id}`（进度/校验结果）

Panel BFF：

- `/api/v1/docker/backups...` 管理面
- 复用现有 chunk upload、approval、typed confirm
- 下载流式代理

前端：

- Compose 详情：导出项目包 / 导入项目包
- Docker 总览/本地镜像：批量导出/导入
- 备份列表：下载、删除、恢复
- 导入预览：manifest、镜像、卷、bind、冲突
- 进度：上传、校验、load、volume、up

## 8. 安全

归档是不可信输入：

- 防 tar path traversal、绝对路径、symlink、hardlink
- 限制条目数、单文件、总大小、压缩比
- 解压时不使用 `--same-owner`
- bind 解压只到项目目录，不写宿主任意路径
- 卷只支持 local driver；plugin 卷拒绝
- 恢复前校验 manifest/SHA256
- 冲突不覆盖
- 管理员权限 + typed confirm + 审计
- `.env` 可能含明文密码；归档下载需要管理员权限，UI 提示敏感

## 9. 分阶段实施

### P12-1 导出包

- manifest
- Compose 文件
- 镜像
- 相对 bind
- 下载
- 单测 + 简单 busybox E2E

### P12-2 卷

- local volume inspect/tar/restore
- 冲突策略
- 卷 E2E

### P12-3 导入

- 分片上传
- 校验
- 冲突预检
- 恢复 + 可选启动
- 回滚

### P12-4 UI

- Compose 导出/导入按钮
- 镜像批量导出/导入
- 备份列表和进度
- 移动端

### P12-5 跨机 E2E

A 机创建：

```yaml
services:
  web:
    image: busybox:1.36
    command: ["sh","-c","sleep 60"]
    volumes: ["./data:/data"]
```

导出 → 传到 B → 导入 → up → 校验容器/文件；再测试卷和冲突。

## 10. 验收标准

- 导出归档可在 B 机完整恢复并启动
- 镜像无需重新拉取
- 相对 bind 数据完整
- 命名卷数据完整
- 默认不覆盖已有项目/卷/目录
- 损坏归档在任何写操作前失败
- 路径穿越/恶意 tar 被拒绝
- 大文件流式处理，无内存爆炸
- 进度可见、可取消上传
- 失败可回滚，不删除已有数据
- UI 明确显示备份大小、镜像数、卷数、bind 数、警告

## 11. 不在本计划内

- 整机磁盘镜像/云快照
- Docker daemon data-root 整体迁移
- 跨架构镜像转换（只警告，不自动转换）
- 远程/plugin 卷
- 容器运行内存/进程状态迁移
- 面板数据库恢复（单独走面板备份）

## 12. 关键设计决定

1. 以 **Compose 项目**为迁移单位，独立容器只做镜像/元数据。
2. 默认 **停止项目后导出**，保证数据一致性；在线模式显式警告。
3. 默认 **不覆盖**，所有冲突都要用户选择。
4. 卷只支持 local driver；其他明确标记 unsupported。
5. 归档不加密；`.env` 等敏感文件靠管理员权限和传输链路保护；如需要再加可选 passphrase。
6. 现有单镜像导入/导出继续保留，批量能力是增量。

---

# 13. 普通容器备份补充（用户确认）

用户要的不是容器运行状态，也不是 `docker commit` 可写层，而是：

```text
镜像 tar + 容器数据（named volume / bind） + 重建所需配置
```

目的：迁移到 B 机器后不需要重新拉取镜像，同时保留业务数据。

## 13.1 普通容器备份包

```text
<container-name>-backup-YYYYMMDD-HHMMSS.tar.gz
  manifest.json
  image/
    image.tar              # docker save 的镜像
  config/
    inspect.json           # 容器配置快照
  volumes/
    <volume>.tar.gz
  binds/
    <bind>.tar.gz
```

`manifest.json` 记录：

- 容器名、镜像 ref/digest/平台
- 端口映射
- env
- restart
- network
- binds / named volumes
- command/entrypoint
- 资源限制
- 镜像 tar SHA256
- 数据目录 SHA256
- 创建时间、源主机

不包含：

- 容器运行内存/进程状态
- 容器可写层
- `docker commit` 镜像

## 13.2 导出顺序

1. 停止容器（默认；保证数据一致性）
2. `docker inspect` 保存配置
3. 通过现有 `docker save` 导出镜像
4. 导出 named volume（local driver）
5. 导出 bind 路径（只读、防越界）
6. 生成 manifest + SHA256
7. 可选重新启动原容器
8. 生成 tar.gz 下载

## 13.3 导入/重建

1. 校验归档
2. `docker load` 镜像，**不访问 registry**
3. 恢复 named volume / bind
4. 按 `inspect.json` 重建容器：
   - image
   - name
   - ports
   - env
   - binds/volumes
   - restart
   - network
   - command/entrypoint
   - limits
5. 启动容器
6. 校验状态和端口

## 13.4 和 Compose 的边界

- 普通容器没有 compose 文件，必须依赖 `inspect.json` 重建。
- 重建只使用面板 create 的封闭字段；无法表达的 Docker 配置（privileged、host network、devices 等）要么在计划中扩展，要么明确标记 unsupported。
- 由于用户已要求风险提示、不阻止 Compose，普通容器重建也应允许这些配置，但必须记录风险。
- 默认不覆盖已有容器、卷、bind 目录。

## 13.5 当前实现状态

- 镜像导出/导入：已有。
- 普通容器 inspect/config 导出：未实现。
- 普通容器数据卷/bind 备份：未实现。
- 无拉取重建：未实现。

这部分应纳入 P12-1/P12-2，而不是 `docker commit`。

---

# 14. 计划审查（实施前）

## 结论

计划方向正确，但**当前版本还不够 implementation-ready**。主要缺口在：

1. 独立容器配置如何重建
2. Compose 网络/构建/匿名卷
3. 卷和 bind 的权限、冲突、原子性
4. 归档格式与上传的硬限制
5. A→B 的目标环境预检
6. 文档中 `docker commit` 与第 13 节冲突

## 14.1 必须修正的矛盾

第 6 节写了“可选 `docker commit`”，但第 13 节和用户确认是：

```text
不做容器状态，不做 commit；只要镜像 + 数据 + inspect 配置
```

实施时以第 13 节为准：

- 不提供 `docker commit` 作为主流程
- 如未来保留，只能作为独立高级功能，不进入“完整迁移”验收

## 14.2 独立容器重建矩阵

必须逐项定义 `inspect.json` → 面板创建请求的映射：

| Docker 字段 | 处理 |
|---|---|
| `Config.Image` | 必填；按 digest 匹配 bundle 镜像 |
| `Config.Cmd` | 支持 |
| `Config.Entrypoint` | 支持 |
| `Config.Env` | 支持；敏感值警告 |
| `Config.WorkingDir` | 支持 |
| `Config.User` | 支持 |
| `ExposedPorts` | 支持 |
| `HostConfig.PortBindings` | 支持；端口冲突预检 |
| `HostConfig.Binds` | 支持；路径重写/冲突 |
| `Mounts` named volume | 支持；卷映射 |
| `Mounts` anonymous volume | 转为命名卷并记录原目标路径 |
| `RestartPolicy` | 支持；`on-failure:N` 保留 |
| `NetworkMode` | 支持；host/container 风险提示 |
| `HostConfig.NetworkMode` | 同上 |
| `Networks` | 支持 bridge/custom；静态 IP/MAC 预检 |
| `HostConfig.Resources` | CPU/内存/PIDs |
| `HostConfig.CapAdd/Devices/Privileged` | 风险提示后允许（用户已确认） |
| `SecurityOpt` | 支持并警告 |
| `ReadonlyRootfs` | 支持 |
| `Tmpfs` | 支持 |
| `ExtraHosts/DNS` | 支持 |
| `LogConfig` | 支持；未知 driver 警告 |
| `Devices` 设备路径 | 目标机不存在时失败/跳过 |
| `Links`/deprecated | 不支持，记录 unsupported |
| `Healthcheck` | 支持或提示 Compose 才能完整表达 |
| `Config.Labels` | 保留面板/Compose 标签，用户标签可选 |
| `VolumesFrom` | 不支持，记录 |

面板现有 `POST /containers` 是封闭字段，无法表达全部 inspect；必须明确：

- 选项 A：扩展创建 API 的字段（安全面大）
- 选项 B：新增“从备份重建容器”agent 专用接口，只接受 bundle manifest 中的封闭结构，不接受任意 inspect
- 推荐 B：备份导入使用独立 schema，字段白名单，未知字段标 unsupported，不直接透传 Docker HostConfig

## 14.3 Compose 解析缺口

需要覆盖：

- `image` 与 `build`
  - `build` 服务必须先构建并记录结果镜像 digest，否则 B 机没有镜像
  - build context 不随包迁移，除非用户明确包含
- `pull_policy` / `platform`
- 顶层 `networks`：driver、driver_opts、ipam、external
- 顶层 `volumes`：driver、driver_opts、external、labels
- `env_file`：需要一并打包
- `configs` / `secrets`：文件/外部对象
- `profiles` / `extends` / `include`
- `depends_on` 条件
- `deploy` 资源限制
- 网络/卷 `external: true`：导入时不能自动创建，必须预检
- 项目 `name:` 与目标项目名冲突
- Compose 版本与 B 机 Compose CLI 兼容性

对无法迁移的字段，manifest 必须列 `unsupported[]`，不能假装完整恢复。

## 14.4 数据一致性

必须定义：

- 默认停止整个 Compose 项目；`stop_grace_period`
- 数据库容器建议先执行应用级 flush/stop，不能只依赖 SIGTERM
- 停止后检查所有容器 `exited`
- 对运行中容器在线模式只允许明确勾选，并标记 `consistent: false`
- 文件系统 `sync`/关闭写入后再 tar
- bind 目录可能被其他进程写入；只保证停止容器，不保证宿主进程
- 备份期间对项目加锁，禁止并发 up/down/restore

## 14.5 卷与权限

- local volume 用 Docker API `volume inspect` 的 `Mountpoint`，不要硬编码 data-root
- 检查 `Driver == local`
- 卷名/路径冲突
- 归档保存 uid/gid/mode，恢复默认不 chown；提供可选 UID/GID 映射
- 不支持 xattrs/SELinux/ACL 时警告
- 稀疏文件、硬链接、符号链接：
  - 符号链接目标必须在允许根内
  - 不允许设备节点/setuid 位
- bind 的绝对 source：
  - 默认不打包
  - 显式包含时记录原路径；B 机可重映射
- 删除/覆盖卷必须 typed confirm；默认不覆盖

## 14.6 归档与上传硬限制

必须写进实现：

```text
单归档最大：可配置，默认 64 GiB（或磁盘余量限制）
单文件最大：4/8 GiB
条目数上限：例如 200000
gzip 压缩比上限：防 zip bomb
上传分片：8 MiB
并发上传：有限
staging 过期：24h
```

- 归档生成必须流式写临时文件，完成后 rename
- 下载支持 Range
- 上传支持断点/重试/取消
- SHA256 在服务端计算，不信任客户端
- 归档 manifest 不可信，先校验再写

## 14.7 A→B 预检

导入前必须检查：

- B 机 Docker 版本、Compose 版本
- 架构与镜像 `platform` 是否兼容
- 目标项目/卷/网络/端口是否冲突
- 磁盘剩余空间
- `/opt/saopanel/docker` 权限
- 目标 `DockerRootDir`
- 是否已有同名容器
- 外部网络/卷是否存在
- 目标机是否有本地镜像 tag 冲突
- 端口被站点/其他容器占用
- 目标机 Docker Compose 插件存在

## 14.8 API/任务设计

导出/导入应是 **job**，不是长 HTTP 请求：

```text
POST /v1/docker/backups/projects/{project}/export  -> 202 job_id
GET  /v1/docker/backups/jobs/{id}                  -> progress/status
POST /v1/docker/backups/imports                    -> 202 upload/job
GET  /v1/docker/backups/imports/{id}               -> progress
POST /v1/docker/backups/imports/{id}/restore        -> 202 restore job
```

需要：

- 进度阶段：scan、stop、images、volumes、binds、archive、upload、verify、load、restore、up
- 取消
- 审计
- 幂等键
- 失败后清理 staging
- 恢复失败回滚点

## 14.9 UI 缺口

- Compose 详情：导出项目包；导入项目包
- 独立容器：导出“镜像 + 数据 + 配置”包
- 备份列表：大小、时间、镜像数、卷数、bind 数、完整/部分标记
- 导入预览：
  - 镜像
  - 卷
  - bind
  - 网络
  - 冲突
  - unsupported
- 明确“本包含镜像，B 机无需 pull”
- 明确“不包含容器内存/可写层”
- 进度/取消/失败详情
- 恢复前 typed confirm
- 移动端

## 14.10 测试矩阵补充

- busybox Compose：镜像 + relative bind
- busybox 独立容器：image + bind + inspect 重建
- named volume：空卷、已有数据、卷冲突
- 镜像 tag 已存在但 digest 不同
- 端口冲突
- 网络冲突
- 损坏 tar / 路径穿越 / symlink / hardlink / zip bomb
- 上传中断/重试/取消
- 导入中途失败回滚
- B 机无网络（不 pull）
- amd64/arm64 不兼容
- 大文件/磁盘不足
- 并发导出/恢复锁
- Halo 示例只做配置校验，不拉大镜像

## 14.11 仍需确认的产品决策

1. 归档是否加密 / 密码保护？`.env` 可能含明文密码。
2. 绝对 bind 默认排除还是允许打包？
3. 导入时 B 机端口冲突：跳过、改端口还是失败？
4. 独立容器重建是否允许 privileged/cap_add/host network；按当前风险提示策略，允许但需确认。
5. 卷 UID/GID：不映射、原样、用户指定？
6. 备份文件最大尺寸和保留策略。
7. 是否支持跨架构（只警告/失败/复制多平台镜像）。

## 14.12 审查结论

当前计划覆盖了主流程，但以上 14.2–14.11 是实施前必须补的设计。  
特别是：

- 独立容器重建字段白名单
- Compose build/networks/volumes/env_file
- 卷权限和冲突
- 导入 job/回滚
- A→B 预检

补齐后才能称“完整实现计划”。

---

# 15. 待决策项确认（2026-12-12）

## 15.1 加密

用户确认：

- 导出弹窗提供“密码”输入框
- 密码为空：不加密，生成普通 `.tar.gz`
- 密码非空：加密归档
- 导入时如果检测到加密归档，弹窗要求输入密码

实现要求：

- 不把密码写入 manifest、日志、URL、浏览器 storage
- 使用 Argon2id 或 scrypt 派生密钥，AES-256-GCM 分块加密
- 归档头包含 magic/version/salt/nonce/chunk size
- 错误密码明确失败，不能留下半解压文件
- 加密是可选功能，不改变明文归档的兼容性
- 密码丢失不可恢复，UI 明确提示

## 15.2 绝对 bind

按推荐：

```text
默认不打包绝对 bind
manifest 标记 external
管理员显式勾选“包含绝对 bind”后才打包
```

相对 bind（`./halo2`、`./db`）默认打包。

## 15.3 端口冲突

导入/恢复预检发现端口冲突时：

1. 不直接失败
2. 弹出端口修改界面
3. 每个冲突端口提供输入框
4. 旁边提供“随机可用端口”按钮
5. 用户确认后写入重建配置
6. 原 compose/manifest 保留原始端口，不覆盖原始归档
7. 恢复结果记录端口映射变化

随机端口必须是目标机当前未被占用的端口；不能只随机数字。

## 15.4 普通容器危险配置

按当前策略：

- `privileged`
- `cap_add`
- `devices`
- `network_mode: host`
- `pid/ipc/userns_mode: host`
- 其他危险配置

允许重建，显示风险提示，不因安全策略阻止。  
风险提示要包含在导入预览和最终 manifest 中。

## 15.5 UID/GID

默认：

```text
原样恢复归档中记录的 uid/gid/mode
```

UI 允许修改：

- 单个 bind 的 uid/gid
- 单个卷的 uid/gid
- 全局默认 uid/gid 覆盖

规则：

- 默认不改写
- 用户修改后才应用
- 目标用户不存在时显示警告，但不阻止
- 归档不包含 ACL/xattr 时明确标注

## 15.6 大小限制

用户要求不设产品上限：

```text
默认 max archive size = 0（不限制）
```

但仍必须有运行保护：

- 流式生成/上传/解压，不读入内存
- 生成前检查目标磁盘剩余空间
- 上传前检查节点 staging 空间
- 解压时检查目标磁盘空间
- 空间不足立即失败，不删除已有数据
- 可选配置 `docker_backup.max_bytes`，0 = unlimited
- 不因“无限制”而允许 gzip 炸弹：解压后总量仍受磁盘余量约束，并记录实际大小

## 15.7 架构

只支持当前架构：

- 导出 manifest 记录 `source_arch` 和每个镜像 platform
- 导入时比较目标机 `GOARCH` / Docker arch
- 不一致直接拒绝，并提示：
  - 不支持跨架构转换
  - 需要同架构机器或重新构建镜像
- 多平台镜像只导出当前平台 tar

## 15.8 计划状态

以上决策已经消除了此前的待确认项。剩余实施前动作：

1. 确认“无大小上限”仅指产品策略，仍保留磁盘余量保护
2. 确认加密算法选择（Argon2id 优先）
3. 开始按 P12-1 到 P12-5 分阶段实现

当前文档可以进入编码阶段。

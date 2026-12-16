# P11 部署：Docker data-root `/opt/saopanel/docker/data`

> 2026-12-11。范围：`deploy/` 安装脚本、部署 helper、迁移 runbook、文档与测试。
> 未改 Go/后端/前端源码；未执行迁移；未改动本机 `/etc/docker/daemon.json`、
> `/var/lib/docker` 或任何 Docker daemon 状态；未 `git add` / `git commit`。
>
> 计划依据：`docs/plan/23-Docker-Compose新建容器.md` §11.7、§12.1、§12.2、§13.2。

## 1. 结论

- `<root>/docker/{data,compose,binds,backups/compose}` 由 `install.sh` 在每次安装/升级时
  幂等创建，权限固定：
  - `docker/` `root:root 0711`
  - `data/`、`compose/`、`backups/`、`backups/compose/` `root:root 0700`
  - `binds/` `root:root 0755`
- `daemon.json` 采用**合并**而不是覆盖：只新增/替换 `data-root`，其余键（`registry-mirrors`、
  `log-driver`、`log-opts`、`proxies`、`features`、未知键）原样保留；改动前备份为
  `daemon.json.bak.<UTC>`（保留 5 份），合并结果重新解析成功后才原子替换。
- 已有 Docker 且 `/var/lib/docker` 有数据时，安装器**不会自动切换** data-root，只给警告和
  迁移 runbook 命令。这是本机（开发服务器）当前的实际路径：`docker info` 报
  `/var/lib/docker`、4 个镜像、0 容器、0 命名卷，所以 dry-run 走到“migration required”。
- 迁移 runbook `deploy/migrate-docker-data-root.sh` 默认只打印计划；`--execute` 才执行
  停服务 → `rsync -aHAX` → 合并配置 → 启动验证，失败自动回滚 `daemon.json` 并在旧根重启。
  本次**没有执行** `--execute`。
- `--uninstall --purge` 增加保护：`<root>/docker/data` 非空时拒绝删除，避免把整机 Docker
  引擎数据当面板数据一起 purge。

### 与计划文字的一处偏离（有意）

计划 §12.7 写“新路径权限 0700；`binds` 0755”。若 `docker/` 本身是 0700，`binds/` 的 0755
对容器内非 root 用户没有意义：他们无法穿越父目录到达挂载点。因此 `docker/` 用 `0711`
（可穿越、不可列目录），`data/`、`compose/`、`backups/` 仍为 0700。站点账号不能枚举项目名，
但容器可以进入 `docker/binds/<container>`。见 `tests/docker-data-root-test.sh` 的权限断言。

## 2. 改动文件

| 文件 | 变更 |
|---|---|
| `deploy/install.sh` | 新增 Docker 目录派生路径与 `--no-docker-data-root` / `--force-docker-data-root`；`ensure_dirs`/`ensure_agent_dirs` 创建 Docker 树；新增 JSON 校验/合并/备份/原子写、Docker 状态探测、`ensure_docker_data_root`、purge 保护；安装流程新增 `6b/12`（panel）和 `4b/6`（agent-only）步骤；把两个 helper 安装到 `<root>/etc/` |
| `deploy/docker-data-root.sh` | 新增。`ensure`/`layout`/`merge`/`check` CLI；通过 `install.sh` 的库模式复用同一实现，不复制合并逻辑 |
| `deploy/migrate-docker-data-root.sh` | 新增。维护窗口 runbook：默认 plan；`--execute` 执行停服务、rsync、写配置、启动、`DockerRootDir`/对象计数校验；失败回滚；磁盘与目标目录检查 |
| `tests/docker-data-root-test.sh` | 新增。覆盖 python3 与 jq 两种合并实现、备份、幂等、非法 JSON、非对象、dry-run、权限、ensure/check、purge 保护、迁移 plan 与拒绝条件 |
| `scripts/release.sh` | 发布包增加 `docker-data-root.sh`、`migrate-docker-data-root.sh`（平铺到 tarball 根），使安装器可安装它们 |
| `deploy/README.md` | 新增“Docker 引擎数据（P11）”章节：目录、安装器行为矩阵、helper、迁移、purge 保护；更新发布包内容说明 |
| `docs/evidence/P11-docker-data-root.md` | 本文 |

未改：任何 `.go`、`web/`、`deploy/systemd/*`、`Makefile`、`docs/plan/*`。

## 3. 合并算法

```text
ensure_docker_data_root:
  docker_layout_ensure                      # 目录 + 权限，幂等
  if --no-docker-data-root: return 0
  live = docker info --format '{{.DockerRootDir}}'   # 只读，5s 超时
  cfg  = daemon.json["data-root"] (若有)
  if live == target: 合并（通常 no-op）并返回 0
  if cfg  == target: 不重启 dockerd，提示 restart docker
  if Docker 不存在:  写入 data-root（首次启动直接建在新根）→ 0
  if live 是非默认外部根: 不覆盖，返回 3 (conflict)
  if cfg  是非默认外部根: 不覆盖，返回 3 (conflict)
  if /var/lib/docker 已初始化:
      --force-docker-data-root ? 写入 : 返回 3 (migrate)
  else: 写入 → 0
```

`daemon_json_merge FILE TARGET [force]`：

1. 文件存在 → `daemon_json_validate`（必须是单个 JSON 对象；数组/截断/标量拒绝）。
2. 已是目标 → 直接返回，不重写、不产生新备份（幂等）。
3. 存在不同 `data-root` 且未 `--force` → 返回 3，文件字节不变。
4. 用 `python3`（优先）或 `jq` 输出合并文档；`data-root` 顺序保留，其余键不动。
5. 备份原文件（`cp -p`，时间戳命名，保留 5 份）→ 原子写（同目录 temp + `mv`）→
   重新校验；保留原文件的 mode/owner（`0600` 的 daemon.json 可能含 proxy 凭据），
   新文件为 0644 `root:root`（非 root 测试环境跳过 chown）。
6. `daemon.json` 是符号链接（配置管理常见）时，解析真实目标并写目标文件，符号链接本身
   保留；悬空链接直接拒绝。

错误处理：
- 非法 JSON：`merge` 直接失败（退出非 0），不改原文件；`ensure` 视为
  “需人工处理”（退出 3），安装流程继续但保留警告。
- 没有 `python3` 也没有 `jq`：`ensure` 退出 3，安装继续并提示；不会用 shell 拼接伪造 JSON。
- 安装器从不启动/重启/停止 dockerd，也从不移动 `/var/lib/docker`。

## 4. 迁移 runbook

`deploy/migrate-docker-data-root.sh`：

目标固定为 `<root>/docker/data`。脚本**不接受** `--data-root`（参数解析阶段直接
拒绝，早于任何停服务/复制）：`docker-data-root.sh`、`install.sh`、面板的路径布局和
`--purge` 保护都按这一个位置派生，接受自定义目标只会“复制到 A、配置写成 B”，
让整个维护窗口白做。修法与回归测试见 `docs/evidence/P11-data-root-fix.md`。

```text
plan (默认)：
  检查 source 存在、target 为空（允许 lost+found）、剩余空间 ≥ 源 +10% +64 MiB
  打印 6 步命令；不写、不停、不启动
--execute：
  1. stop saopanel-agent / saopanel（只停原本 active 的）
  2. docker stop --time 30 <运行中容器>；stop docker.socket / docker
  3. mkdir -p <root>/docker/data；rsync -aHAX --numeric-ids /var/lib/docker/ <root>/docker/data/
     校验复制大小（≥ 源 99%）
  4. 记录迁移前 daemon.json 到 <root>/docker/backups/daemon-json-pre-migration.<ts>.json
     调 docker-data-root.sh ensure --force；helper 自己再备份 .bak.<ts>
  5. start docker.socket / docker；60s 内等 docker info
     校验 DockerRootDir == <root>/docker/data，容器/镜像/命名卷数量与迁移前完全一致
  6. 按原状态 start saopanel / saopanel-agent
失败：恢复迁移前 daemon.json（原本不存在则删除），在旧根重启 Docker，恢复原本 active 的
      panel/agent；旧 /var/lib/docker 只读未删，目标副本保留。
```

不在 runbook 范围：Compose 项目迁移（§11.8 A）、`/opt/saopanel/www`、`/opt/saopanel/data`、
用户自定义 Compose/绝对 bind。

## 5. 测试结果

命令：

```bash
bash tests/docker-data-root-test.sh
```

结果（本机，2026-12-11）：

```text
PASS: bash -n: install.sh, docker-data-root.sh, migrate-docker-data-root.sh
SKIP: shellcheck not installed (bash -n used instead)
PASS: mode .../docker 711
PASS: mode .../docker/data 700
PASS: mode .../docker/compose 700
PASS: mode .../docker/binds 755
PASS: mode .../docker/backups/compose 700
PASS: [python3] layout modes ...
PASS: [python3] new file data-root
PASS: [python3] merge refuses a different data-root without --force
PASS: [python3] refused merge leaves the file unchanged
PASS: [python3] registry-mirrors kept
PASS: [python3] log-driver kept
PASS: [python3] log-opts kept
PASS: [python3] features kept
PASS: [python3] existing keys preserved and one backup written
PASS: [python3] second merge leaves the file byte-identical
PASS: [python3] second merge creates no backup
PASS: [python3] --dry-run writes nothing
PASS: [python3] invalid JSON left byte-identical
PASS: [python3] invalid JSON creates no backup
PASS: [python3] invalid JSON / non-object refused
PASS: [python3] existing daemon.json mode preserved
PASS: [python3] symlinked daemon.json handled
PASS: [python3] ensure (no Docker) data-root
PASS: [python3] ensure is idempotent
PASS: [python3] ensure/check on a fresh host
PASS: [python3] check without data-root
PASS: [python3] ensure reports a broken daemon.json as pending
PASS: [python3] ensure leaves broken JSON byte-identical
...（jq 分支同样全部 PASS）
PASS: --purge refuses a non-empty Docker data-root
PASS: --purge accepts an empty Docker data-root
PASS: migration plan shows rsync
PASS: migration plan shows daemon merge
PASS: migration plan shows the verify start
PASS: migration plan is explicit about not executing
PASS: installer installs both operator scripts into <root>/etc
PASS: migration plan prints the window without writing
PASS: help does not advertise a custom target
PASS: migration plan canonicalises the target
PASS: helper merge target matches the runbook target
PASS: migration explains the unsupported target
PASS: unsupported --data-root fails before the plan
PASS: unsupported --data-root stops nothing
PASS: migration rejects --data-root before stopping or copying
PASS: migration rejects --data-root=<value>
PASS: migration refuses source == the canonical target
PASS: migration refuses the canonical target inside the source
PASS: migration refuses a source inside the target
PASS: migration refuses a non-empty target

all docker data-root deployment tests passed
```

共 91 个 PASS（python3 与 jq 两套实现各跑一遍；新增 9 项 F2 回归断言）。

说明：
- `shellcheck` 本机未安装，退化为 `bash -n`；CI/有 shellcheck 的主机会自动补跑
  `shellcheck -x deploy/docker-data-root.sh deploy/migrate-docker-data-root.sh`。
- `rsync` 本机未安装；迁移脚本 plan 模式会明确警告
  `rsync is missing: --execute will fail until it is installed`。本次没有安装包、没有执行迁移。
- 合并逻辑目前只对临时目录 fixture 执行；未对 `/etc/docker/daemon.json` 运行 `merge`
  （本机现有文件仍只有 `registry-mirrors`，未被改动）。

### 安装器 dry-run（真实本机状态）

```bash
bash deploy/install.sh --dry-run --root /tmp/<tmp>/root --port 39117 --path abcdef --no-agent
```

截取 `6b/12`：

```text
==> 6b/12 docker data-root
    [dry-run] install docker-data-root.sh and migrate-docker-data-root.sh in /tmp/.../root/etc
    [dry-run] mkdir -p .../root/docker .../root/docker/data .../docker/compose .../docker/binds .../docker/backups/compose
    [dry-run] chown root:root .../root/docker (0711); data, compose, backups 0700; binds 0755
warning: docker  : /var/lib/docker holds data; not switching data-root automatically
warning: docker  : migration required; this installer did not move /var/lib/docker
              runbook: deploy/migrate-docker-data-root.sh
              check  : deploy/docker-data-root.sh check
```

这证明在现有开发机上安装器只建目录、不切换 data-root；没有写 `/etc/docker/daemon.json`。

## 6. 生产部署如何调用

### 新装（推荐顺序）

```bash
# 1) 安装面板（若 Docker 未装，安装器会把 data-root 预写进 /etc/docker/daemon.json；
#    首次启动 dockerd 直接初始化到 /opt/saopanel/docker/data）
sudo bash deploy/install.sh --offline ./saopanel_<ver>_linux_amd64.tar.gz

# 2) 校验（不会改文件）
sudo bash /opt/saopanel/etc/docker-data-root.sh check
#    ok: configured/running/expected 都是 /opt/saopanel/docker/data

# 3) 若 Docker 已装且尚未重启过，重启一次让 daemon 读取配置
sudo systemctl restart docker
sudo docker info --format '{{.DockerRootDir}}'   # /opt/saopanel/docker/data
```

安装器在 `6b/12` 自动调用同一实现；生产也可以单独运行 helper：
`sudo bash /opt/saopanel/etc/docker-data-root.sh ensure`。发布包与
`/opt/saopanel/etc/` 都同时携带 `install.sh`、`docker-data-root.sh`、
`migrate-docker-data-root.sh`（helper 依赖同目录的 installer）。

### 已有 Docker 数据的主机（维护窗口）

```bash
# 计划（只读）
sudo bash /opt/saopanel/etc/migrate-docker-data-root.sh

# 维护窗口执行（会停 panel/agent/容器/dockerd）
sudo bash /opt/saopanel/etc/migrate-docker-data-root.sh --execute

# 验收
sudo docker info --format '{{.DockerRootDir}}'
sudo docker ps -a
sudo docker volume ls
# 面板：Docker 状态、容器列表、Compose 列表
```

迁移成功后旧 `/var/lib/docker` 保留一个周期；确认后再手工删除。失败时 runbook 自动
恢复配置并在旧根重启；也可以按它打印的 `daemon backup` 路径手工回滚。

### 回滚（手工）

```bash
sudo systemctl stop docker.socket docker
sudo install -m 0644 /etc/docker/daemon.json.bak.<UTC> /etc/docker/daemon.json
sudo systemctl start docker
sudo docker info --format '{{.DockerRootDir}}'   # 旧根
```

## 7. 未执行 / 未验证

- 未执行 `migrate-docker-data-root.sh --execute`，未停止 Docker，未复制 `/var/lib/docker`。
- 未改动本机 `/etc/docker/daemon.json`；未创建 `/opt/saopanel/docker`（只对临时 root 测试）。
- 未在真实数据盘（非根文件系统、NFS、XFS `lost+found`、quota）上验证 rsync/磁盘检查。
- 未验证 systemd `docker.socket` 缺失或 Docker 以 `-g` 启动的发行版路径（脚本按
  “外部根不覆盖”处理，但未实机跑）。
- 未执行 `make release`/`make mirror`；仅修改 `scripts/release.sh` 的文件清单，未生成包。
- `shellcheck` 未安装；`rsync` 未安装。
- 未提交 git。

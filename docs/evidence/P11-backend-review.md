# P11 后端/部署独立复核（compose / single-bind / docker data-root）

- 复核者：独立 verifier（未参与实现）
- 时间：2026-12-11 14:02–14:30 UTC
- 工作树：`/root/work/saopanel-git`（与三个实现 agent 共享，复核期间前端文件仍在变动）
- 范围：只读复核代码、脚本、测试；**未改动源码**、未部署、未停 Docker、未迁移、
  未 `git add/commit`、未改动本机 `/etc/docker/daemon.json`
- 输入证据：`docs/evidence/P11-backend-compose.md`、`P11-backend-single-bind.md`、
  `P11-docker-data-root.md`、`docs/plan/23-Docker-Compose新建容器.md` §11–§13

## 1. 结论

| 维度 | 判定 |
|---|---|
| 路径唯一真源、无旧 `/opt/saopanel/compose` 运行时回退 | **PASS** |
| Compose 默认/自定义目录持久化、list/file/up/down/logs/backup 定位 | **PASS** |
| Compose pull 失败不 up、仅保存不 pull、storage API、协议字段 | **PASS** |
| Compose 文件内 bind/build 越界 | **PASS** |
| **自定义项目目录的宿主越界 + 递归删除** | **FAIL — 必须修复（F1）** |
| 单容器 `bind_root`：默认根/相对/绝对/无 bind/禁区/响应字段 | **PASS** |
| `data:/data` 语义变更 | 与计划一致（有意的），但遗留文档/AI 描述错误（F3） |
| daemon.json 合并、权限、安装器不改 daemon、purge 保护 | **PASS** |
| 迁移脚本安全性 | plan 模式与回滚逻辑 OK，但 `--data-root` 无法完成（F2） |
| `go build ./...`、`go test ./...`、`lintarch` | **PASS**（84 包 ok，0 fail） |
| 前端 typecheck / lint / tests | **最终 PASS**（14:22 后转绿；14:16 曾因前端并发编辑失败，见 §7） |
| 两个 agent 对 `internal/dockerctl` / `paths` 的并发改动 | 无冲突、可构建；存在一处派生不一致（F4） |

**总体**：三个实现整体质量高，测试覆盖与证据文档基本可信。但存在 **1 个上线前必须修复
的高危问题（F1）** 和 **1 个运维可用性问题（F2，会让迁移窗口白做）**。在 F1 修好之前，
不建议在生产启用「自定义 Compose 项目目录」。

## 2. 环境与执行命令

```bash
umask 0022
export PATH=$PWD/.toolchain/go/bin:$PATH GOROOT=$PWD/.toolchain/go \
  GOPATH=$PWD/.toolchain/gopath GOCACHE=$PWD/.toolchain/gocache \
  GOMODCACHE=$PWD/.toolchain/gopath/pkg/mod GOPROXY=https://goproxy.cn,direct
```

| # | 命令 | 结果 |
|---|---|---|
| 1 | `go build ./...` | exit 0，无输出 |
| 2 | `go run ./internal/tools/lintarch` | `lint-arch: 0 violation(s)` |
| 3 | `go test ./... -count=1 -timeout 900s` | **exit 0**；84 × `ok`，11 × `no test files`，0 `FAIL`（日志 `/tmp/p11-gotest.log`） |
| 4 | `go test ./internal/dockerctl/ -run 'TestCreateUserContainer|TestNormalizeBindRoot|TestNormalizeRelativeBindSources' -v` | 12/12 PASS |
| 5 | `go test ./internal/agentcore/ -run 'TestAPIDockerContainerCreate|TestCreateBindRoot|TestCompose|TestAPIDockerCompose' -v` | 31/31 PASS |
| 6 | `go test ./internal/modules/docker/ -run 'Create|Compose|Storage' -v` | 9/9 PASS（含 `TestCreateContainerForwardsBindRootAndResolvedFields`） |
| 7 | `bash tests/docker-data-root-test.sh` | **82 PASS**，0 FAIL，1 SKIP（shellcheck 未安装），exit 0 |
| 8 | `bash deploy/install.sh --dry-run --root <tmp>/root --port 39117 --path abcdef --no-agent` | exit 0；`6b/12` 输出与证据一致（建目录 + 权限 + “migration required”警告），未写 `/etc/docker` |
| 9 | `bash deploy/docker-data-root.sh check`（真实主机，只读） | exit 3：`running /var/lib/docker`、`configured <unset>`、`data-root /opt/saopanel/docker/data` |
| 10 | `cd web && npm run typecheck` | **exit 0**（14:22:41） |
| 11 | `cd web && npm run lint` | `lint-web: 0 violation(s)` |
| 12 | `cd web && node --test scripts/*.test.mjs` | **360 tests / 360 pass / 0 fail**（14:23:55，日志 `/tmp/p11-webtest2.log`） |

Go 源码在 13:58 之后未再变动（`find . -name '*.go' -newermt '2026-12-11 14:04'` 为空），
因此第 3 项结果对当前工作树有效。

只读探测（不写盘）用 `go test -overlay` 注入临时测试文件，**未在仓库中新增/修改任何源码**：

```bash
go test -vet=off -overlay /tmp/p11verify/overlay.json \
  -run TestZZVerifyHostDirsAcceptedAsProjectDir ./internal/agentcore/
```

生产机状态（复核前后一致，未改动）：

```text
docker info .DockerRootDir = /var/lib/docker
/etc/docker/daemon.json    = {"registry-mirrors":["https://docker.1ms.run"]}
/opt/saopanel              = 只有 log/（面板未安装）
```

## 3. 逐项检查

### 3.1 路径（PASS）

- `internal/paths/paths.go:176-183`：`DockerRoot/DockerData/ComposeRoot/BindsRoot/
  ComposeBackupsRoot` 全部由 `Layout` 派生，包级函数转调 `Default()`；
  `internal/paths/paths_test.go:68-95` 用 `/srv/saopanel` 精确断言五个路径，并断言
  `ComposeRoot() != <root>/compose`。
- 运行时旧路径：全仓 grep 只命中 `paths.go:178/182` 与测试中的“旧路径不得出现”断言；
  `composeManager.root = layout.ComposeRoot()`（`internal/agentcore/docker_compose.go:63-66`），
  备份写 `ComposeBackupsRoot()`（`docker_compose_actions.go:126`）。
  **没有任何读旧写新或旧路径 fallback。**
- 单容器默认 bind 根 = `<root>/docker/binds/<name>`（`docker_create_binds.go:20-35`）。

### 3.2 Compose（除 F1 外 PASS）

- **默认目录持久化**：每次保存都写一行（`docker_compose_dirs.go:186-198`，default/custom
  都写），migration `migrations/node/0044_docker_compose_projects.sql`（PK project +
  UNIQUE project_dir），repository 在 `internal/core/composerepo/repo.go`
  （Upsert 保留 created_at）。`cmd/agent/main.go:271` 打开 `state/node.db` 并经
  `Options.DB` 传入（`main.go:161`），`newAgentDockerWithDB` 接到 manager
  （`docker_tool.go:60-64`）。
- **重启后定位**：`TestComposeCustomDirPersistsAcrossRestart`（file/list）、
  `TestComposeCustomDirActionsAfterRestart`（apply/logs/backup/remove）均 PASS，
  与证据一致。
- **pull 失败不 up**：`docker_compose.go:143-152`（先 `pull`，失败即 return，`up` 在其后）；
  `TestComposePullOnlyWhenStarting` 断言失败时 `Started=false`、`Pulled=false` 且只调用一次
  `pull`；`TestComposePullFailureNeverRunsUp`（Pull 动作路径）同样 PASS。
  “仅保存”（`up=false`）不 pull（同测试第二次调用）。
  注意：保存会先落盘再 pull，pull 失败时文件已写——这是“仅保存/重试”语义，符合计划 §11.9。
- **storage**：`GET /v1/compose/storage`（agent，`api_docker_compose_path.go`）→
  `compose.storage` → `composeManager.Storage()`（`docker_compose.go:90-100`）；
  面板两条只读路径都存在且被测：`/api/v1/compose/storage`（agent 读代理，
  `internal/api/nodes_proxy.go:61-63` + `nodes_compose_test.go:19`）与
  `/api/docker/compose/storage`（模块 BFF，`module.go:127` + `compose_test.go:81`）。
  字段名与计划 §12.6 完全一致（`docker_root/data_root/compose_root/bind_root/backup_root`）。
- **API 契约**：`dockerctl/normalize_compose.go:50-79` 只允许 `project/yaml/env/up/
  project_dir/pull`（其余动作 `onlyEmptyExcept` 保证 project_dir 不能出现在 file/up/down 等）；
  `api_docker_compose_test.go:118-145` 断言 PUT 体透传 `project_dir`/`pull`；
  `api_docker_compose_test.go:360-390` 断言 storage。BFF `composeSaveRequest` 同步透传
  （`internal/modules/docker/http_compose_file.go:12-60`）；AI 工具
  `docker.compose.save` schema 含 `project_dir`/`pull`（`tools.go:268-276`）。
- **Compose 文件越界**：绝对 bind 仅 `www`/`data`（`docker_compose_file.go:178-196`），
  相对 bind 只能在项目目录内（`:211-223`），build.context 只能在项目目录
  （`:227-262`），privileged/host ns/cap_add/devices/docker.sock 拒绝（`:83-120`）。
  全部有测试。
- **未通过项**：见 F1（自定义项目目录本身可以指向任意宿主目录，且删除时递归删除）。

### 3.3 单容器 `bind_root`（PASS）

- 空 `bind_root` → `<root>/docker/binds/<resolved name>`，名字为生成名时用生成后名字
  （`internal/agentcore/docker_create_binds.go:20-35`，测试
  `TestCreateBindRootUsesResolvedGeneratedName`）。
- 相对源 `./data`、`data`、`logs/app` → `<bind_root>/...`，0755、不 chown、不覆盖已存在
  文件/目录；两阶段（先校验全部再建目录）；`..` 在规范化阶段拒绝
  （`user_create_bind_syntax.go:62-77`、`user_create_binds.go:130-220`）。
- 无 bind：不创建任何目录，`resolved_binds`/`created_dirs` 为空
  （`TestCreateUserContainerNoBindCreatesNoDirectory`）。
- 禁区：`/`、`..`、`/var/run`、`/proc`、`/sys`、`/dev`、docker.sock 段
  （`user_create_binds.go:28-83`）；已存在祖先 symlink 在 mkdir 前解析
  （`:223-247`）；创建后再次 `EvalSymlinks` 包含检查（`:299-317`）。
- 绝对 bind 仍只允许 `www`/`data` 且先 `EvalSymlinks`（`:320-335`），`bind_root` 不放宽。
- 响应 `bind_root`/`resolved_binds`/`created_dirs` 为 additive、`omitempty`
  （`pkg/protocol/docker.go:166-178`）；BFF 透传并序列化三字段
  （`TestCreateContainerForwardsBindRootAndResolvedFields`，含 `/proc/1` → 422）。
- `data:/data` 语义：`user_create_binds.go:1-16` 与证据 §5 明确“单段名字是相对路径，
  不是命名卷”，计划 §12.4 的表格也写明 `data:/container/path（相对源）→ bind_root/data`，
  **判定为有意变更，不是实现走样**；副作用见 F3。

### 3.4 Docker data-root 脚本（除 F2 外 PASS）

- **合并保留键**：`deploy/install.sh:1742-1815`（python3 与 jq 两条实现，只写 `data-root`）；
  测试逐键断言 `registry-mirrors`/`log-driver`/`log-opts`/`features`/`proxies` 保留、
  未知键保留、第二次合并字节不变且不新增备份、非法 JSON/非对象拒绝且文件字节不变、
  `--dry-run` 不写、符号链接 daemon.json 保留链接并写目标、保留原 mode/owner
  （0600 场景）。82 PASS 全部复跑通过。
- **不改 daemon**：`ensure_docker_data_root`（`install.sh:1963-2055`）只读
  `docker info`，从不 start/stop/restart；`--purge` 有非空/正在使用保护
  （`:2086-2093`，调用点 `:3276`）。本机 dry-run 与 `check` 实测符合。
- **权限**：`docker/` 0711、`data|compose|backups|backups/compose` 0700、`binds` 0755
  （`install.sh:1860-1885`），与证据 §1 的“与计划 0700 的有意偏离”一致，理由成立
  （0700 的父目录会让容器内非 root 用户无法穿越到 binds 挂载点）。
- **迁移脚本安全**：`deploy/migrate-docker-data-root.sh` 默认 plan（不写/不停）；
  拒绝非空目标、source==target、互相嵌套；`--execute` 需 root+rsync+docker+systemctl+
  python3|jq；停服务顺序、`rsync -aHAX --numeric-ids`、复制体积 99% 校验、
  对象计数校验、失败回滚 daemon.json 并在旧根重启、旧目录只读不删。
  本次**未执行** `--execute`，未停 Docker。
- **未通过项**：F2（`--data-root` 非默认值无法完成）。

### 3.5 测试执行（PASS）

见 §2。补充：`go test` 会先跑 `vet`，因此定向包也已过 vet。

### 3.6 并发改动冲突（可控）

- 两个 agent 分别改了 `internal/dockerctl/user_create.go`（单 bind）与
  `internal/paths`、`internal/agentcore/docker_compose*`（Compose）。`go build ./...`
  通过，全量测试通过，`lintarch` 0 violation。没有重复定义、没有互相覆盖的语义。
- 唯一不一致是同一棵树两种派生方式：默认 bind 根用
  `filepath.Join(paths.Default().DockerRoot(), "binds")`（F4），Compose 用
  `layout.BindsRoot()`。生产上 `cmd/agent/main.go:148` 先 `paths.SetRoot(dataDir)`
  再 `Root: paths.Root()`（`:160`），二者相等，因此**当前无功能影响**。

## 4. 必须修复（must-fix）

### F1（High，上线前必须修）自定义 Compose 项目目录可指向任意宿主目录，删除时递归删除

**事实**

- 面板侧只做字符串校验：绝对、非 `/`、无 `..`、非 docker.sock
  （`internal/dockerctl/normalize_compose.go:86-113`）。
- Agent 侧的 `validateCustomDir`（`internal/agentcore/docker_compose_dirs.go:209-256`）
  只拒绝：`/proc`、`/sys`、`/dev`、docker.sock（`:222`，`checkForbiddenProjectRoot`）、
  面板自己的树（root/docker/data/compose/binds/backups/bin/etc/share/units/apps/log/
  state/www/data/snapshots/work，`:232-244`）、以及符号链接改写（`:253`）。
- 已存在目录只检查“是否已含 `compose.yaml`”（`:181-185`、`:325-328`），**不要求空目录**。
- 保存时 `writeFile` 直接 `MkdirAll` + 写 `<dir>/compose.yaml`（0600）
  （`internal/agentcore/docker_compose_store.go:177-205`）。
- 删除项目时 `os.RemoveAll(filepath.Dir(file))`（`internal/agentcore/docker_compose.go:251`）
  ——对自定义目录就是**整棵宿主目录递归删除**。

**只读实测**（`resolveProjectDir`，即保存时同一入口，不写盘）：

```text
resolveProjectDir("/etc")               = "/etc", "custom", err=<nil>
resolveProjectDir("/etc/docker")        = "/etc/docker", "custom", err=<nil>
resolveProjectDir("/etc/systemd/system")= "/etc/systemd/system", "custom", err=<nil>
resolveProjectDir("/usr")               = "/usr", "custom", err=<nil>
resolveProjectDir("/root")              = "/root", "custom", err=<nil>
resolveProjectDir("/root/.ssh")         = "/root/.ssh", "custom", err=<nil>
resolveProjectDir("/var/lib")           = "/var/lib", "custom", err=<nil>
resolveProjectDir("/boot")              = "/boot", "custom", err=<nil>
resolveProjectDir("/run")               = "/run", "custom", err=<nil>
resolveProjectDir("/var/run")           = 拒绝（仅因本机 /var/run 是 -> /run 的符号链接，不是策略）
resolveProjectDir("/var/run/docker")    = 拒绝（同上，符号链接）
```

**影响**

1. `PUT /api/v1/compose/{p}` body `{"yaml":..., "project_dir":"/etc/docker"}` 会写
   `/etc/docker/compose.yaml`；`{"project_dir":"/root/.ssh"}` 会在 ssh 目录里落文件。
2. 之后 `DELETE /api/v1/compose/{p}?confirm={p}`（管理员按提示输入项目名）：
   `compose down` 成功返回后执行 `os.RemoveAll("/etc/docker")` —— **daemon.json、
   key.json 等一起被删**，正是 P11 部署 agent 花力气保护的目录。`/etc/systemd/system`
   同理。
3. agent 以 root 运行，这是“面板管理员一次输入错误 = 主机级数据丢失”。

**与计划的偏差**

- §11.4：「自定义目录…解析 symlink 后仍需在允许根内」「不能指向 `/var/run/docker.sock`
  所在目录（`/var/run`）」。
- §12.5：「已存在时必须是空目录或不含 `compose.yaml`」。
- 现状只实现了“不含 compose.yaml”，没有“空目录”，没有允许根，没有 `/var/run`、
  `/etc` 等系统目录的拒绝（`/var/run` 的拒绝是符号链接碰巧挡住）。

**建议修复（任选其一，建议同时做 b/c）**

a. 允许根：自定义目录必须位于运维配置的白名单根下（例如 `<root>/docker/compose` 之外
   再配一个 `compose.custom_roots`），否则 422。
b. 空目录：已存在目录必须为空（`lost+found` 除外）；不满足则要求先手工清空。
c. 删除语义：`Remove` 只删除面板写过的文件（`compose.yaml`、`.env`、override），
   然后 `rmdir`（非空则保留并返回说明），**永不 `RemoveAll` 用户目录**。
d. 至少补一层系统目录 denylist：`/etc`、`/usr`、`/root`、`/boot`、`/var/run`、`/run`、
   `/var/lib`、`/home`、`/srv` 等，并给 `checkForbiddenProjectRoot` 加
   “`/var/run` 本身”。

## 5. 其他发现（不阻塞，但应处理）

### F2（Medium）`migrate-docker-data-root.sh --data-root` 无法完成

`deploy/migrate-docker-data-root.sh:72` 在 usage 里提供 `--data-root`，`:388` 却只把
`--root`/`--daemon-json` 传给 helper：

```bash
run bash "$HELPER" ensure --root "$ROOT_DIR" --daemon-json "$DAEMON_JSON" --force
```

而 `deploy/docker-data-root.sh` 没有 `--data-root` 选项，目标恒为
`$ROOT/docker/data`（`install.sh:691`）。只读实测：

```text
migrate plan --data-root /tmp/.../custom-data
  + rsync ... /tmp/.../src/ /tmp/.../custom-data/        # 复制到 custom-data
  + bash .../docker-data-root.sh ensure --root /tmp/.../root ...   # 却写 <root>/docker/data
docker-data-root.sh merge --root /tmp/.../root  ->  {"data-root":"/tmp/.../root/docker/data"}
```

后果：`--execute` 会先停 panel/agent/全部容器/dockerd、rsync 整个数据目录，然后写错
data-root，第 5 步 `DockerRootDir == DATA_ROOT` 校验失败 → 回滚、在旧根重启。
**不会静默损坏，但整个维护窗口白做**，并留下目标副本。README 未宣传该参数，可接受
的修法是“helper 增 `--data-root` 并透传”，或“非默认值直接拒绝（die）”。

### F3（Low/Medium）命名卷说明已过期，AI 工具描述会误导

`data:/ctr` 现在是相对 bind 而不是命名卷（有意），但三处文字仍承诺命名卷：

- `pkg/protocol/docker_create.go:3-5`：“It can express … **named volumes** and binds
  inside the panel's own tree”。
- `internal/modules/docker/tools.go:104`（AI 工具 `docker.container.create` 描述）：
  “挂载只支持**命名卷**和面板 www/data 目录”。AI 现在传 `data:/data` 会得到
  `<root>/docker/binds/<name>/data` 宿主目录，而不是卷；该工具也没有 `bind_root` 字段
  （单 bind 证据 §6 已注明），用户会看到一个意料之外的宿主路径。
- `internal/agentcore/docker_compose_actions.go:99-101`：“agent's own state/backups tree”
  ——实际已改为 `docker/backups/compose`。

建议：改这三处文案；如仍需要“显式命名卷”，在协议里加独立字段（如
`volumes: ["name:/path"]`）而不是恢复歧义。计划 §12.4/§12.8 支持“不带 bind 才用
Docker 卷”的现状，所以这是**产品决策 + 文档**问题，不是实现 bug。

### F4（Low）同一棵树两种派生，且单容器默认根忽略 agent 的 root

- `internal/agentcore/docker_create_binds.go:33-35` 用
  `filepath.Join(paths.Default().DockerRoot(), "binds")`，应直接用
  `paths.Default().BindsRoot()`（路径模块已有）。
- `docker_tool.go:383` 的 `bindRoots()` 与 `createBindRoot` 都用进程级
  `paths.Default()`，而 `composeManager` 用构造参数 `root`。
  生产一致（`cmd/agent/main.go:148,160`），但 `Options.Root` 与 `paths.Root()` 一旦
  不同，Compose 与单容器会落在两棵树里。

### F5（Low）证据文档中的两处不准确

- `P11-backend-compose.md:104`：“`POST /api/v1/compose` … 支持 env/up/pull/project_dir”。
  实际面板 v1 面只有 `GET /v1/compose` 与 `PUT /v1/compose/{project}` 等，
  `POST /v1/compose` 会 405（`internal/api/nodes_compose.go` 的精确路由表；
  `dispatchAgentKindWrite` 对 JS 之外的 compose 方法只按表转发）。创建走 PUT 或
  模块路由 `POST /api/docker/compose`；新 UI 用的是 PUT，**无功能缺口**，但文档说错了。
- `P11-backend-compose.md:103`：“`GET /api/v1/compose/storage` 通过 agent 读取”——正确；
  但同时还有 `GET /api/docker/compose/storage`（模块 BFF → `docker.manage` 工具通道）。
  两条都存在且被测，文档只提一条，容易让人以为另一条是重复实现。

### F6（Info）自定义项目目录里的用户文件也会被删

即便 F1 按“允许根/空目录”修好，`Remove` 的 `RemoveAll` 仍会删掉用户后来放进项目目录的
其他文件。建议按 F1c 改成“只删面板文件 + 空目录才 rmdir”。

## 6. 风险与未验证

- **未在真实 Docker 上跑 P11 的 Compose/绑定 E2E**（复核要求只读；本机 DockerRootDir
  仍是 `/var/lib/docker`，`/opt/saopanel` 未安装面板）。CLI 行为只由注入的 `runCmd`
  断言 argv 覆盖。
- **未执行** `migrate-docker-data-root.sh --execute`、未停 Docker、未复制 `/var/lib/docker`、
  未写 `/etc/docker/daemon.json`、未创建 `/opt/saopanel/docker`（只在临时 root 上测）。
- `rsync`、`shellcheck` 本机未安装：迁移的复制路径与 shell 静态检查未验证
  （脚本对两者缺失都有明确警告/拒绝）。
- 迁移的“对象计数一致”校验假设迁移期间没有其他人在操作 Docker；维护窗口内成立。
- Compose 绝对 bind 仍只允许 `www`/`data`，**不包含**新的 `/opt/saopanel/docker/binds`
  （计划 §11.5 提到“如果启用单容器 bind 根”可加入）。单容器默认根下的数据无法被
  Compose 项目挂载；当前判定为“不放开”的保守选择，非缺陷，但 UI 同时提供两种模式时
  要避免暗示二者互通。
- 复核期间前端文件仍在变动（详见 §7），本报告的 WEB 结论只对 14:23 UTC 的快照有效。

## 7. 前端状态（仅记录，不属本次后端范围）

- 14:16 UTC 快照：`npm run typecheck` 报
  `CreateContainerModal.vue(191,88): TS2554 Expected 2-4 arguments, but got 5`
  （`saveCompose` 第 5 参 `opts` 尚未落到 `src/api/docker.ts`）；
  `node --test` 358 项中 3 项 FAIL，均在 `scripts/docker-ui.test.mjs`：
  `docker API matches every backend route and query`、
  `create modal mounts one mode at a time and previews both storage roots`、
  `compose editor blocks save after a failed read and never lies about start`
  （断言仍期望旧的 `yaml.value = template?.yaml ?? TEMPLATE` 与 4 参 `saveCompose`）。
- 14:22–14:23 UTC 快照（前端 agent 完成编辑后）：typecheck exit 0、lint 0 violation、
  `node --test` 360/360 PASS。即上述失败是**并发编辑中间态**，现已消失。
- `P11-ui-compose-form.md` 声称 `saveCompose` 第 5 参与契约测试已落地，与最终代码一致；
  但该文件写入时间早于代码，若后续再出现 typecheck 失败，应优先核对
  `src/api/docker.ts` 的 `saveCompose` 是否被并发覆盖。

## 8. 复核期间未执行的动作

- 未修改任何源码/脚本/配置；仅新增本文件。
- 未 `git add` / `git commit`。
- 未部署、未安装、未启动/停止任何服务或容器、未执行 data-root 迁移。
- 未改动 `/etc/docker/daemon.json`、`/var/lib/docker`、`/opt/saopanel`。
- 所有 `go test -overlay` 的临时测试文件都在 `/tmp/p11verify/`，不在仓库内。

# P11 最终独立复核（Compose 新建 / Docker 分类存储 / 单容器 bind_root）

- 复核者：独立 verifier（`p11-final-verifier`，未参与 P11 实现与修复）
- 时间：2026-12-11 15:08–15:25 UTC
- 工作树：`/root/work/saopanel-git`（共享脏树；复核期间另一 agent 于 15:18 写入
  `docs/evidence/P11-deployment-check.md`，源码在 14:41 后未再变化）
- 范围：只读复核 + 单元/契约/构建/脚本测试 + **本机真实 Docker E2E**；
  **未改源码**、未部署、未迁移 data-root、未改 `/etc/docker/daemon.json`、
  未 `git add`/`git commit`。唯一写入的文件是本文件。
- 输入：`docs/evidence/P11-*.md`（含 `P11-backend-review.md`、`P11-compose-dir-fix.md`、
  `P11-data-root-fix.md`、`P11-ui-integration.md`、`P11-deploy-0.4.0.md`、
  `P11-deployment-check.md`）与 `docs/plan/23-Docker-Compose新建容器.md` §11–§13

## 1. 结论

| 检查项 | 判定 |
|---|---|
| 规范路径唯一真源；无旧 `/opt/saopanel/compose` 运行时回退 | **PASS** |
| Compose 默认目录 `/docker/compose/<project>`、自定义目录持久化 | **PASS** |
| F1：自定义目录不再可指向系统目录；删除不再 `RemoveAll` | **PASS**（独立探针 + 真实 Docker 删除验证） |
| 空目录采用规则 / 受保护根 / 面板树双向 / symlink / 已存映射复核 | **PASS** |
| pull 失败绝不 up（保存+启动、以及独立 pull 动作） | **PASS**（单元 + 真实 Docker 失败标签） |
| storage API 五字段、save body `project_dir`/`pull`、列表 `working_dir`/`storage_source` | **PASS** |
| 单容器 `bind_root`：默认根 / 相对解析 / 绝对保留 / 无 bind 不建目录 / 禁区 | **PASS**（单元 + 真实容器 bind） |
| UI 双栏且同一时刻只挂一个表单；Compose 创建；`bind_root`/storage 契约 | **PASS**（源码 + 契约测试；无 DOM 级运行测试） |
| data-root 脚本合并/权限/迁移；F2 `--data-root` 明确拒绝 | **PASS** |
| schema `migrations/node/0044` 与 composerepo 持久化 | **PASS**（新库探针） |
| `go build ./...` / `go test ./...`（umask 0022）/ `lintarch` | **PASS**（84 ok / 0 fail；0 violation） |
| web typecheck / lint / tests | **PASS**（0 / 0 violation / 360-360） |
| OpenAPI 与 route manifest 漂移门 | 门通过，**但发现 `GET /v1/compose/storage` 不在 manifest/OpenAPI（R1）** |
| 真实 Docker Compose E2E | **本次已补齐 PASS**（本机 compose v5.8.1 + Docker 29.10.1） |
| 生产可用性 | **未完成**：生产机缺 compose CLI（R3，来自并发部署核验，本复核未远程验证） |

**总体**：P11 代码实现与安全修复可接受；F1/F2/F6 的修复经独立探针和真实 Docker 验证成立，
未发现新的高危问题。但这不表示“上线验收全部完成”：生产节点当前无法执行 compose
（缺插件），且面板 UI 的真实 compose 创建尚未做浏览器点击验收；另有 1 个相邻功能缺陷
（R2，compose 备份 8 KiB 上限与文案 8 MiB 不符）和 1 个契约缺口（R1）应在下一批修复。

## 2. 环境与执行命令

```bash
umask 0022
export PATH=$PWD/.toolchain/go/bin:$PATH GOROOT=$PWD/.toolchain/go \
  GOPATH=$PWD/.toolchain/gopath GOCACHE=$PWD/.toolchain/gocache \
  GOMODCACHE=$PWD/.toolchain/gopath/pkg/mod GOPROXY=https://goproxy.cn,direct
# go version go1.23.12 linux/amd64；umask 0022
```

| # | 命令 | 结果 |
|---|---|---|
| 1 | `go build ./...` | exit 0，无输出 |
| 2 | `go run ./internal/tools/lintarch` | `lint-arch: 0 violation(s)` |
| 3 | `go test ./... -count=1 -timeout 1200s` | **exit 0；84 × ok、11 × no test files、0 FAIL**（`/tmp/p11final-gotest.log`） |
| 4 | `sh scripts/check-openapi`（`TestRouteManifest`） | exit 0（spec 与 manifest 字节一致） |
| 5 | `cd web && pnpm typecheck` | exit 0（`vue-tsc --noEmit`） |
| 6 | `cd web && pnpm lint` | `lint-web: 0 violation(s)` |
| 7 | `cd web && node --test scripts/*.test.mjs` | **360 tests / 360 pass / 0 fail** |
| 8 | `bash tests/docker-data-root-test.sh` | **91 PASS / 0 FAIL / 1 SKIP**（shellcheck 未安装） |
| 9 | `bash deploy/install.sh --dry-run --root <tmp>/root --port 39117 --path abcdef --no-agent` | exit 0；`/etc/docker/daemon.json` sha256 前后不变；输出 `migration required` 警告 |
| 10 | `bash deploy/docker-data-root.sh check` | exit 3：`running /var/lib/docker`、`configured <unset>`、目标 `/opt/saopanel/docker/data` |
| 11 | `bash deploy/migrate-docker-data-root.sh --data-root /tmp/x`（及 `=` 形式） | **exit 2**，在任何 stop/copy 之前拒绝 |
| 12 | 临时 root + 临时 daemon.json 跑 `docker-data-root.sh merge` | 保留 `registry-mirrors`/`log-driver`/`log-opts`/未知键，只加 `data-root`；非法 JSON exit 1 且文件字节不变 |
| 13 | 真实 Docker E2E（见 §4） | 3/3 PASS |

构建产物：`web/dist/index.html` 时间 15:02:26 UTC，晚于全部 `src/` 最后修改
（14:41:31），且 `dist` 内已含 “保存并启动” 文案，故**未重跑 `pnpm build`**（按“仅在必要时构建”）。

部署一致性旁证：并发部署核验记录生产二进制内嵌 `assets/index-DYNuQb6R.js`，
与本工作区 `web/dist/index.html` 的入口 chunk 同名，说明已部署 UI 与本次复核的 dist 相同
（生产其余结论仍属外部输入）。

本机状态：面板未安装（`/opt/saopanel` 仅 `log/`），Docker 仍在 `/var/lib/docker`，
`/etc/docker/daemon.json` 只有 `registry-mirrors`。部署证据中的生产机是另一台
（`23.94.128.9`），本复核无法也不应对其做远程验证。

## 3. 逐项核验

### 3.1 规范路径（PASS）

- `internal/paths/paths.go:175-183` 由同一 `Layout` 派生
  `DockerRoot/DockerData/ComposeRoot/BindsRoot/ComposeBackupsRoot`，包级函数转调
  `Default()`（`:301-305`）；`ComposeRoot = <root>/docker/compose`（`:178`），
  `ComposeBackupsRoot = <root>/docker/backups/compose`（`:182`）。
- 全仓 grep `/opt/saopanel/compose`：源码/脚本/前端 0 命中（仅历史证据文档）。
- `composeManager` 用构造参数 root 派生 layout（`internal/agentcore/docker_compose.go:53-62`），
  默认目录、storage、备份全部来自 layout，无第二套派生：
  `defaultDir`（`docker_compose_dirs.go:114-116`）、`Storage`（`docker_compose.go:77-85`）、
  备份根（`docker_compose_actions.go:111`）。
- 现有测试 `TestComposeDefaultDirAndNoLegacyRoot` 断言写入
  `<root>/docker/compose/shop` 且 `<root>/compose` 不存在；我的探针另断言
  `Storage()` 五字段精确等于 `docker/{,data,compose,binds,backups/compose}`。
- agent 启动顺序正确：`cmd/agent/main.go:148` 先 `paths.SetRoot(dataDir)`，`:160` 用
  `paths.Root()` 构造；单容器与 Compose 在生产同根。

### 3.2 Compose 目录安全（F1/F6，PASS）

代码：`internal/agentcore/docker_compose_dir_policy.go`（策略与删除）、
`docker_compose_dirs.go:141-279`（保存时解析/校验）。

- **受保护系统根**：`protectedSystemRoots`（`:63-81`）含 `/etc /usr /bin /sbin /lib*
  /boot /dev /proc /sys /run /var/run /root /var/lib/docker /var/lib`；对 clean 后路径判定，
  子孙继承（`checkSystemRoot:91-103`），并拒绝任意位置的 `docker.sock` 组件。
- **面板树双向**：`checkPanelTrees:255-277` 既拒绝 `<root>` 内任意子路径（含未列出的
  `<root>/random`），也拒绝 `<root>` 的祖先（如 `/opt`）。
- **空目录采用**：`checkAdoptableDir:108-130` 要求已存在目录为空；不存在时要求最近的已存在
  上级是普通目录且不能是 `/`（`checkCreatableDir:137-159`）；`resolveProjectDir:187-194`
  只在**首次采用**（无 DB 映射）时执行空目录规则，重存已有映射不执行（避免运维放文件后
  项目不可再保存）。
- **symlink**：目录自身/最近已存在上级解析后必须与字面一致（`checkSymlinkEscape:166-197`）。
- **已存映射复核**：重存走 `validateStoredCustomDir:203-219`（静态规则，无空目录规则）；
  删除前走 `assertRemovableCustomDir:225-246`（路径有效、非系统目录、非链接、解析不变）。
- **删除语义**：`Remove`（`docker_compose.go:233`）先 `compose down`，再
  `removeComposeProjectDir:270-304` 只删面板写过的文件（`compose.yaml`/`.env`/
  `.env.bak`/两种 override/`.compose-*`），非空则保留并返回条目数；**不再 `RemoveAll`**。
  协议新增 `dir_preserved`/`dir_preserved_entries`（`pkg/protocol/docker_compose.go:79-89`）。
- 全仓 compose 相关已无 `os.RemoveAll`。
- 复核 F3/F4 抽查：`pkg/protocol/docker_create.go:3-11` 与
  `internal/modules/docker/tools.go:105,249` 的“命名卷”承诺已删除、`bind_root` 进入 AI schema；
  `docker_create_binds.go:33-35` 改用 `paths.Default().BindsRoot()`，与 Compose 同一路径答案。

### 3.3 pull 失败绝不 up（PASS）

- 保存路径：`SaveProject`（`docker_compose.go:107-152`）先校验、写文件、持久化映射；
  仅 `Start && Pull` 时 `runIn(pull)`，失败立即返回（`Started/Pulled=false`），`up` 在其后。
  仅保存（`Start=false`）不 pull。
- 独立 Pull 动作：`docker_compose_actions.go:34-56` 失败先返回，不执行 up。
- 测试：`TestComposePullOnlyWhenStarting`、`TestComposePullFailureNeverRunsUp`；
  我的真实 Docker 测试用无效标签得到 `compose pull 失败：... not found`，随后
  `docker ps -a` 中无该项目容器（见 §4）。

### 3.4 storage / API 契约（PASS；manifest 缺口见 R1）

- `GET /v1/compose/storage` → `api_docker_compose_path.go:14-25` →
  `compose.storage` → `composeManager.Storage()`，五字段与计划 §12.6 一致。
- 面板读代理：`internal/api/nodes_proxy.go:19-23` 的 `compose` 读类目 + 通配路由，
  `GET /api/v1/compose/storage`、`/nodes/{id}/v1/compose/storage` 均可达；模块面另有
  `GET /api/docker/compose/storage`（`internal/modules/docker/module.go:127`）。
- 保存：`PUT /v1/compose/{project}` body 只允许
  `project/yaml/env/up/project_dir/pull`（`internal/dockerctl/normalize_compose.go:50-79`）；
  面板 v1 写路由按字节透传（`internal/api/nodes_compose.go:86-126`）；BFF 模块
  `composeSaveRequest` 透传两字段（`internal/modules/docker/http_compose_file.go:12-60`）。
  定向测试 `TestAgentCompose*` 13/13 PASS，`TestCreateContainerForwardsBindRootAndResolvedFields`
  与 `TestDockerCreateToolForwardsBindRoot` PASS。
- 列表：`working_dir`/`storage_source`/`default_dir` 由 manager 填充
  （`docker_compose_store.go:59-75,133-151`），协议字段
  `pkg/protocol/docker_compose.go:123-134`，前端类型 `web/src/api/docker.ts:400-408`。

### 3.5 单容器 `bind_root`（PASS）

- 空值 → `<root>/docker/binds/<resolved name>`；`createBindRoot` 用
  `paths.Default().BindsRoot()`（`docker_create_binds.go:20-35`），生产同根。
- 相对源（`./data`、`data`、`logs/app`）解析到 bind_root，`..` 在规范化阶段拒绝；
  绝对源仍只允许 www/data（`internal/dockerctl/user_create_binds.go:1-60,130-220,320-335`）。
- 无 bind：不创建任何目录，响应三字段为空（`TestCreateUserContainerNoBindCreatesNoDirectory`）。
- 禁区：`/`、`..`、`/var/run`、`/proc`、`/sys`、`/dev`、`docker.sock`；祖先 symlink 解析 +
  创建后 `EvalSymlinks` 包含检查。
- 响应 `bind_root`/`resolved_binds`/`created_dirs` 为 additive/omitempty
  （`pkg/protocol/docker.go:169-178`），BFF 透传。
- 定向：`internal/dockerctl` 12/12 PASS（默认根、相对、绝对、无 bind、越界、symlink）。
- 真实 Docker：默认根下创建 `data`，容器 `Mounts` 的 Source 等于该路径，容器写入的文件
  出现在宿主（见 §4）。

### 3.6 UI（PASS，`web/src/views/docker`）

- 双栏外壳 `CreateContainerModal.vue`：左栏方式导航 + 当前默认位置 + 提示；右栏
  `SingleContainerForm v-if="mode==='single'"` / `ComposeCreateForm v-else`
  （`:250-266`）——同一时刻 DOM 只有一个表单；两份草稿在父级
  （`:118-130`），切换只卸载 DOM 不覆盖数据；`<760px` 单列（`:357-369`）。
- 默认位置：打开时 `getDockerComposeStorage()` 覆盖 `bind_root`/`compose_root`
  （`:66-74`），计划常量只作失败回退；创建 `DockerCreateEntry.vue:1-31` 仅触发按钮 +
  一个 Modal，容器/镜像页调用方形状未变。
- Compose 表单 `ComposeCreateForm.vue`：项目名 grammar 与后端 `NormalizeProject` 一致
  （`composeDraft.ts:25-40`）；默认目录只读展示，自定义目录需绝对路径且本地预检
  `/`、`..`、`docker.sock`、`/proc|sys|dev`；YAML/.env 复用同一编辑器；pull 复选框；
  `ComposeEditorModal` 内嵌同一表单，无第二套编辑器。
- 提交语义（`CreateContainerModal.vue:168-201`）：`project_dir` 仅在自定义且异于默认时发送；
  `pull` 仅在 `up=true` 时发送；成功 toast 以 `result.started` 为准；失败（含 pull）只写
  `error`，弹窗不关闭、YAML 保留。
- 单容器 `SingleContainerForm.vue`：默认根预览随名字更新（`<container>` 占位）；
  `bind_root` 留空则省略，由 agent 计算；相对 bind 预览 `effectiveBindRoot/...`；
  无 bind 时文案明确不创建默认挂载；本地预检与后端前半段一致。
- 契约测试 `web/scripts/docker-ui.test.mjs` 覆盖：单表单 v-if/v-else、storage 覆盖、
  `project_dir`/`pull` 条件、`bind_root` 透传、入口单 Modal、镜像入口 `initial-image`。
  360/360 PASS。

### 3.7 data-root 脚本与 F2（PASS）

- `deploy/install.sh:1864-1884` 权限：`docker/` 0711、`data|compose|backups` 0700、
  `binds` 0755（与计划的 0700 有意偏离，理由成立：非 root 容器需穿越父目录）。
- `ensure_docker_data_root:1963-2055` 只读 `docker info`，从不启停 Docker；数据在
  `/var/lib/docker` 时返回 3 + `migration required`，不擅自改写。
- `deploy/docker-data-root.sh` 无自定义目标；`merge` 复用 `install.sh` 的单一实现，
  保留其他键、备份原文件、非法 JSON 拒绝且不改文件（本机临时 fixture 实测）。
- F2：`deploy/migrate-docker-data-root.sh:117-122` 对 `--data-root` 与 `--data-root=...`
  都在解析期 `die`（exit 2，早于 preflight/停服务/复制）；`:135-139` 先去掉尾斜杠再
  派生 `<root>/docker/data`。本机两次实测均 exit 2，无 `steps:`、无目录创建。
- `tests/docker-data-root-test.sh` 91 PASS，覆盖拒绝、尾斜杠、目标非空、source/target 嵌套、
  daemon.json 合并与幂等。

### 3.8 schema 0044 与迁移（PASS）

- `migrations/node/0044_docker_compose_projects.sql`：`project` 主键、
  `project_dir` 唯一索引、`source`、`created_at`；node 迁移独立于面板迁移
  （`migrations/node/node.go` 嵌入 `*.sql` 并按名排序）。
- `internal/core/composerepo/repo.go` 读写该表；agent 打开 `state/node.db` 时应用迁移
  （`cmd/agent/main.go:150-161`，`Options.DB` 注入 manager）。
- 新库探针（读取真实 `store.OpenNode` 建库）：表存在、四列存在、唯一索引存在、
  `schema_migrations` 有 `0044_docker_compose_projects.sql` 记录。
- 重启定位：`TestComposeCustomDirPersistsAcrossRestart`、
  `TestComposeCustomDirActionsAfterRestart` PASS。

## 4. 独立探针（不落仓库）

用 `go test -overlay` 把 `/tmp/p11finalverify/*.go` 注入 `internal/agentcore`，
临时测试文件只在 `/tmp`，未在仓库新增/修改任何 Go 文件：

| 探针 | 证明 | 结果 |
|---|---|---|
| `TestZZFinalProtectedRoots` | `/etc`、`/etc/docker`、`/etc/systemd/system`、`/usr`、`/bin`、`/sbin`、`/lib*`、`/boot`、`/dev`、`/proc`、`/sys`、`/run`、`/var/run`、`/root`、`/root/.ssh`、`/var/lib`、`/var/lib/docker` 全部拒绝 | PASS |
| `TestZZFinalPanelTreeBothWays` | 面板根、`<root>/random`、`<root>/docker/custom`、`<root>/www/app`、面板根的祖先全部拒绝 | PASS |
| `TestZZFinalAdoptionAndRemoval` | 空目录可被采用；含用户文件/子目录的目录拒绝采用；删除只删面板文件、保留 `notes.txt` 与 `sub/`，干净目录正常 rmdir | PASS |
| `TestZZFinalTamperedRowAndLegacyPath` | DB 被改成 `/etc` 时重存拒绝；`/etc/docker` 删除前拒绝；默认目录/storage 五路径无旧根 | PASS |
| `TestZZFinalComposeSchema0044` | 新 node DB 的表/列/唯一索引/迁移行 | PASS |
| `TestZZFinalRealComposeE2E` | 真实 compose：相对 bind `./data` 落在项目目录、容器运行、写入文件；Remove 后 compose.yaml 删除、`data/` 保留（`dir_preserved=true`、entries=1）、无残留容器 | PASS（11.89s） |
| `TestZZFinalRealPullFailureNoUp` | 真实 pull 无效标签失败 → 错误含 `pull`、`Started/Pulled=false`、无容器被创建 | PASS（60.90s） |
| `TestZZFinalRealSingleBind` | 真实创建：默认根 `<root>/docker/binds/p11finalbind`，相对 `data:/data` 落在其下，`docker inspect` 的 Source 一致，容器写文件到宿主 | PASS（0.90s） |

E2E 环境：本机 Docker 29.10.1、Compose v5.8.1，镜像 `busybox:1.36`/`alpine:3.20` 已存在
（未拉大镜像）。事后清理：`docker ps -a` 为空、无 p11 网络/卷、临时目录已删除。

## 5. Findings（非阻塞，建议下一批修复）

### R1（Medium-low）`GET /v1/compose/storage` 不在 route manifest / OpenAPI

- 路由由 `api_docker_compose.go:69-77` 显式分发，`apiPathComposeStorage` 是
  `apiPathCompose + "/storage"` 派生常量（`api_docker_compose_path.go:16`）。
- `internal/agentcore/routes_manifest.go:254-265` 的 compose 路由表没有 storage；
  `docs/design/agent-api.openapi.yaml` 中 grep `storage` 为 0 命中。
- 覆盖率测试只解析**字面量** `apiPath*` 常量（`routes_manifest_test.go:80-120`），派生常量
  逃过检查，所以 `scripts/check-openapi` 仍绿。
- 影响：面板代理按前缀可用（功能无缺口），但 agent API 契约不完整，manifest 的
  “唯一真源”承诺出现例外。建议：manifest 增加
  `readRoute(apiPathCompose+"/storage", "docker", "Read Docker storage roots")` 并
  `scripts/gen-openapi` 重生成。

### R2（Medium-low）compose 备份上限 8 KiB，错误文案写 8 MiB

- `internal/agentcore/docker_compose_actions.go:25` `composeBackupLimit = 8 << 10`（8 KiB），
  但 `:135`、`:207` 的报错都写“8 MiB”，`:22-24` 注释按 `composeFileLimit(128 KiB) +
  64 KiB .env` 推导，显然常量少了一档（应为 `8 << 20`）。
- 实测：一个 10,819 字节的合法 compose 保存成功，但 `Backup` 返回
  `备份源超过 8 MiB`（误导）；任何真实项目超过 8 KiB 即无法备份。
- 与 P11 关系：备份根改到 `docker/backups/compose` 是 P11 改动，常量/文案在同一未跟踪文件；
  不影响“新建 Compose 项目”主目标，但应在发布前修正（改常量或改文案，倾向 `8 << 20`）。

### R3（Ops blocker for production）生产节点缺 compose CLI

- 并发写入的 `docs/evidence/P11-deployment-check.md`（15:08–15:17 UTC，非本复核执行）
  记录：生产 `23.94.128.9` 上 `docker compose version` 失败、
  `command -v docker-compose` 不存在，dpkg 只有 `docker.io`，无
  `docker-compose-plugin`/`docker-compose-v2`。本复核无法远程验证，仅作为外部输入引用。
- 代码侧面板的 Docker 安装计划把 compose 插件列为 **Optional**
  （`internal/agentcore/docker_host_plan.go:87-115`），所以新装/修复时可以装上，
  但已部署机器不会自动补。
- 影响：P11 的“粘贴 Compose 并启动”在生产当前不可执行；本机 E2E 证明代码路径正确，
  不证明生产可用。建议安装 `docker-compose-plugin` 后，用面板 UI 做一次真实
  create → up → down 验收（需要管理员审批）。

### R4（Low）私有 registry 凭据方案未按 §3.6 落地

- 全仓无 compose 路径的 `DOCKER_CONFIG`/临时凭据注入；compose pull 使用 agent 进程环境
  （即 root 的 docker config）。计划 §3.6 的“临时 `DOCKER_CONFIG`，不写项目目录”未实现。
- “凭据不落项目目录”这一条实际成立（因为根本没有写），但私有仓库需要先在主机
  `docker login`。属功能缺口而非安全问题，建议在文档中明确或后续补注入。

### R5（Low）校验/创建之间的 TOCTOU 与默认根 symlink

- `validateCustomDir`/`checkAdoptableDir` 与 `MkdirAll`/`Rename` 之间目录可被替换；
  默认 `docker/compose` 若被换成 symlink，删除会跟随（`removeComposeProjectDir` 不做
  系统目录复核）。修复证据已声明威胁模型是“管理员误输入”，部署权限假设下可接受；
  若要防本机 root 级攻击，需要 `openat2`/目录 fd 方案，不在 P11 范围。

### R6（Low）`.compose-*` 前缀文件会被当作面板临时文件删除

- `composeDirFile`（`docker_compose_dir_policy.go:252-262`）把任意 `.compose-` 前缀文件
  视为面板写入；运维若在同名目录放了 `.compose-notes`，Remove 会删除它。
  概率极低，可收紧为 `.compose-*.yaml` 且校验命名格式。

### R7（Docs/语义，已被告知）`data:/data` 从命名卷变成相对 bind

- `user_create_binds.go:1-16` 与协议/工具文案已改正；对既有 API/AI 调用方仍是**语义变更**
  （`data:/data` 现在创建 `<bind_root>/data` 宿主目录，不再使用命名卷）。开发期不兼容旧版
  是计划决定，但发布说明必须写明；目前仅代码注释与 AI schema 描述覆盖。

### R8（Low）Compose 绝对 bind 仍只允许 `www`/`data`

- `docker_compose_file.go:178-196` 未加入新的 `docker/binds`。单个容器放在
  `/opt/saopanel/docker/binds/<container>` 的数据不能挂进 Compose 项目；UI 同时提供两种
  模式时不应暗示互通。计划的“保守选择”，非缺陷。

### R9（Info）错误文案与测试层级

- 前端 `docker_compose_invalid` 统一提示“Compose 项目名无效”，但同一错误码也用于
  目录/项目目录冲突，提示前缀会误导（详情仍在 message 中）。
- UI 的“只挂一个表单”由源码正则契约测试保证（`docker-ui.test.mjs`），无组件级 DOM
  运行测试；Vue `v-if/v-else` 语义上已互斥，风险低，但属测试层级缺口。
- `Pull` 在 `up` 之前就把 `Started=true` 写入结果（`docker_compose_actions.go:44-56`），
  但错误路径不返回 data（`writeComposeResult` 只写错误），用户不可见。

### R10（Ops）旧 `/var/lib/docker` 未强制只读

- 部署核验证据称旧根“保留、未再写入”，但无 ro 挂载/immutable/只读权限；与部署记录
  “保持只读”的措辞有差异。不影响 P11 功能，属运维收尾。

### R11（Process）共享脏树与并发写入

- 复核期间另一 agent 于 15:18 新建 `docs/evidence/P11-deployment-check.md` 与
  `.tmp-composeinstall/`；源码在 14:41 后未变。本报告的代码结论对 14:41–15:25 的快照有效。
- `P11-deploy-0.4.0.md` / `P11-deployment-check.md` 的远程生产结论未由本复核独立验证
  （无凭据授权，且本任务明确不部署）。

## 6. 目标是否完成

- **P11 实现目标（计划 §12/§13 的代码与安全项）：完成。**
  路径唯一真源、Compose 默认/自定义目录、pull 失败不 up、单容器 bind_root、双栏 UI、
  data-root 合并脚本、F2 拒绝、schema 0044 全部落地；F1/F6 修复经独立探针和真实 Docker
  验证成立；全量测试与构建为绿。
- **P11 上线验收目标：未完全完成。** 剩余两项：
  1. 生产节点缺 compose CLI（R3），安装插件并在面板 UI 走一次真实 create/up/down；
  2. R2（compose 备份 8 KiB/8 MiB）与 R1（storage 不进 manifest/OpenAPI）应在本批修复，
     否则“Compose 项目备份”在稍大的文件上必然失败、agent API 契约不完整。

结论：**代码质量与安全目标 PASS；发布就绪 = 有条件通过**，条件为 R3 的运维安装 + R1/R2 修复；
其余为可接受残余风险。

## 7. 本次未执行

- 未修改任何源码/脚本/配置；未部署、未安装、未启停服务；未迁移 data-root；
  未改 `/etc/docker/daemon.json`、`/var/lib/docker`、`/opt/saopanel`。
- 未 `git add` / `git commit`；仓库内唯一新增文件是本报告。
- 真实 Docker E2E 只在本机临时 root 上运行，项目名 `p11finalverify`/`p11finalfail`/
  `p11finalbind`，结束后 Docker 无残留容器/网络/卷，临时目录已清理。

## 8. 后续修复（复核之后追加，非复核者执行）

> 本节由修复任务在复核完成后追加，不属于原复核者的独立结论；原 §1–§7 未改动。

- **R1 已修复**：`GET /v1/compose/storage` 已加入 `internal/agentcore/routes_manifest.go`
  并重生成 `docs/design/agent-api.openapi.yaml`（`getComposeStorage`，`kind: read`）；
  路径常量覆盖测试改为解析派生常量拼接，删除 manifest 行即可复现失败。
- **R2 已修复**：`composeBackupLimit` 改为 `8 << 20`（8 MiB，依据 P10 证据与 §5 建议），
  错误文案由同一常量派生；补 >8 KiB、=8 MiB、>8 MiB（总量与单文件）边界与文本断言。
- **R3 未变**：生产节点缺 compose CLI，仍是发布阻塞项，不在本批范围。
- 证据与命令记录：`docs/evidence/P11-contract-backup-fix.md`。

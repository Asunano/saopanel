# P11 Compose 自定义项目目录修复（F1/F3/F4/F6）

- 修复者：实现 agent（`p11-fix-compose-dir`），复核输入 `docs/evidence/P11-backend-review.md`
- 时间：2026-12-11 14:30–14:55 UTC
- 工作树：`/root/work/saopanel-git`（与其它 agent 共享；本文件只记录本次改动）
- 范围：`internal/agentcore` Compose 项目目录策略与删除语义、`internal/modules/docker`
  AI 工具 schema/文案、`internal/agentcore/docker_create_binds.go` 路径派生、协议注释
- **未部署**、未启停 Docker、未执行 data-root 迁移、未改前端、未 `git add/commit`

## 1. 结论

| 编号 | 复核结论 | 本次状态 |
|---|---|---|
| **F1**（critical）自定义 Compose 目录可指向 `/etc`、`/root`、`/var/lib` 等，DELETE 递归删除 | FAIL | **已修复**：系统目录 denylist + 面板树双向拒绝 + 采用目录必须为空 + 父目录安全/符号链接检查 + 删除不再 `RemoveAll` |
| **F6** 目录里的用户文件被递归删除 | Info | **已修复**：删除只删除面板文件后 `rmdir`；非空则保留并在响应中说明 |
| **F3** “命名卷”文案过期；AI 工具缺 `bind_root` | Low/Medium | **已修复**：协议/工具/AI schema 文案改正，AI `docker.create` 增加 `bind_root` |
| **F4** 同一棵树两种派生 | Low | **已修复**：改用 `paths.Default().BindsRoot()` |
| F2 / F5 | 本次任务范围外 | 未改动 |

`go build ./...`、`go test ./...`（84 ok / 0 fail）、`lintarch` 均通过。

## 2. 目录策略（实现即规格）

代码注释是权威版本：`internal/agentcore/docker_compose_dir_policy.go:1-45`。
自定义项目目录 = 运维输入、agent（root）写入并删除的宿主目录，因此先回答
“这个节点是否愿意拥有这个目录”。

### 2.1 拒绝（对 clean 后的路径判定，子路径继承其根）

| 规则 | 覆盖 | 实现 |
|---|---|---|
| 受保护系统目录及其子孙 | `/etc`、`/usr`、`/bin`、`/sbin`、`/lib`、`/lib32`、`/lib64`、`/libx32`、`/boot`、`/dev`、`/proc`、`/sys`、`/run`、`/var/run`、`/root`、`/var/lib/docker`、`/var/lib` | `protectedSystemRoots`（`docker_compose_dir_policy.go:63`）、`checkSystemRoot`（`:91`） |
| 路径中含 `docker.sock` 组件 | 任意位置 | `checkSystemRoot` |
| 面板自身目录（双向） | `<root>` 内任意子路径（含所有 slot）、以及任何包含面板目录的祖先（如 `/opt`） | `checkPanelTrees`（`docker_compose_dirs.go:255`） |
| 其它 Compose 项目目录 | 相等、被包含、包含对方 | `validateCustomDir`（`docker_compose_dirs.go:224`） |
| 符号链接 | 目录本身是链接；最近的已存在上级目录解析后与字面路径不同（如 `/tmp/x -> /var/run`） | `checkSymlinkEscape`（`docker_compose_dir_policy.go:166`） |

说明：

- `/var/lib/docker` 是 `/var/lib` 的子孙，仍单独列出，使报错点名更精确（列表顺序保证先命中更具体的根）。
- `/lib*` 用 `/lib`、`/lib32`、`/lib64`、`/libx32` 四个条目表达：`filepath` 的包含关系不会把
  `/lib` 扩成 `/lib64`。
- `/var/run` 现在按字面拒绝，不再依赖“本机 `/var/run` 恰好是 `-> /run` 的符号链接”这一巧合。
- 面板树拒绝是双向的：既不能把项目放进 `<root>`（包括未在 slot 列表中列出的
  `<root>/random`），也不能把 `<root>` 的祖先（如 `/opt`）当项目目录。

### 2.2 允许（在以上 denylist 之外）

1. **采用一个已存在目录时，目录必须为空**。目录里有任何条目（文件或子目录）都拒绝，
   要求先清空或换新目录。
   - 这是比计划 §11.4/§12.5 的“空目录或不含 compose.yaml”更严格的实现：旧实现只拦
     `compose.yaml`，现在不再“只要没有 compose.yaml 就写进去”。
   - “只含面板项目文件”的情形由**重存**覆盖：数据库已把该目录映射给本项目时，
     不要求空目录（见 2.3）；运维后来放进目录的文件由删除语义保留（F6）。
2. **新建目录**：最近的已存在上级必须是普通目录（非符号链接、非文件），且不能是 `/`
   （agent 不在宿主根下新建顶级目录）。`MkdirAll` 负责创建中间层，失败则 500。
3. 目录与 compose 文件权限沿用 0700 / 0600（`writeFile` 未改）。

### 2.3 重存（已有映射）与删除时的复核

- 重存（请求不带 `project_dir`，或带的是同一目录）：仍执行静态规则
  `validateStoredCustomDir`（`docker_compose_dir_policy.go:203`）——系统目录、面板树、
  符号链接，目录已不存在时还要求上级可安全创建（`checkCreatableDir`）；**不**执行空目录
  规则，否则运维一旦往目录里放文件项目就无法再保存。
- 删除（`Remove`）在运行 CLI 前执行 `assertRemovableCustomDir`（`:220`）：路径有效、
  非系统目录、非符号链接、解析后不变。数据库被篡改或运维事后把目录换成符号链接，
  都不会把删除/写入引到别处。

## 3. 删除语义（F1c/F6）

`composeManager.Remove`（`internal/agentcore/docker_compose.go:233`）：

1. 确认项目名 → 复核目录（仅自定义目录）→ `compose down --remove-orphans [--volumes]`；
2. `removeComposeProjectDir`（`docker_compose_dir_policy.go:265`）：
   - 只删除面板写过的文件：`compose.yaml`、`.env`、`.env.bak`、
     `docker-compose.override.yml`、`compose.override.yaml`、`.compose-*` 临时文件
     （`composeDirFile`，`:247`；前四个与备份列表 `composeBackupFiles` 同源）；
   - 不递归、不跟随符号链接（`os.Remove` 对链接只删链接本身）；
   - 若还剩任何条目（用户文件、子目录、未知文件）→ **保留目录**，返回剩余条目数；
   - 目录已空 → `os.Remove(dir)`（`rmdir`）；`ENOTEMPTY`（并发新增）同样按保留处理。
3. 结果：`Removed=true`；保留时 `dir_preserved=true`、`dir_preserved_entries=N`，
   `output` 追加一行说明（`composeDirPreservedNote`，`:304`）：
   `项目目录 <dir> 仍有 N 项非面板文件，目录已保留，请确认后手工删除`
4. 映射行始终删除（项目已 down、面板文件已删），列表不再显示该项目。

默认目录走同一套语义（不是 `RemoveAll`），因此“删除项目”在任何路径上都不再等于
“删除一棵宿主目录树”。默认目录被误放文件时会保留目录并在响应里说明。

协议新增两个 additive 字段（`pkg/protocol/docker_compose.go:79-89`）：
`dir_preserved`、`dir_preserved_entries`（`omitempty`，旧前端忽略即可）。
BFF 用 `decodeAgent[protocol.DockerComposeRemoveResult]` 解码，字段自动透传，
未改前端。

## 4. F3 / F4

### F4 路径派生

- `internal/agentcore/docker_create_binds.go:31-35`：`defaultDockerBindsRoot()` 改为
  `paths.Default().BindsRoot()`，与 Compose 使用同一个路径模块答案。
- 现有测试 `TestCreateBindRootDefaultsUnderInstallationRoot` 断言
  `<root>/docker/binds/<name>`，继续通过。

### F3 文案与 AI schema

- `pkg/protocol/docker_create.go:3-11`：删除“named volumes”承诺，明确
  - 绝对源只能位于面板 `www`/`data`；
  - 裸名字（`data`、`./data`）是**相对路径**，解析到 `<bind_root>/data`，不是命名卷；
  - 该封闭词汇表无法挂载已存在的命名卷。
- `internal/modules/docker/tools.go:105`（AI `docker.create` 描述）：改为
  “挂载只接受面板 www/data 绝对路径或以 bind_root 为根的相对路径”。
- 同一文件 `bindsProp`（`:248-249`）description 明确 `data:/var/lib/x` 表示
  `<bind_root>/data`，不是命名卷。
- **AI schema 增加 `bind_root`**（“if practical” 已实现）：
  `bindRootProp`（`:250`）、`createSchema`（`:281`）、`toolArgs.BindRoot`（`:25`）、
  `request()` 写入 `Spec.BindRoot`。校验仍由 `dockerctl.NormalizeCreateSpec` 完成
  （相对路径、`/`、`..`、`/var/run`/`/proc`/`/sys`/`/dev` 拒绝）。
- `internal/agentcore/docker_compose_actions.go:100-103`：备份目录说明从
  “agent's own state/backups tree” 改为 `<root>/docker/backups/compose/<project>/`。
- 新增测试 `TestDockerCreateToolForwardsBindRoot` 断言 schema 含 `bind_root`、描述不再
  出现“命名卷”、参数透传到 `Spec.BindRoot`。

## 5. 新增/修改测试

新增 `internal/agentcore/docker_compose_dir_policy_test.go`（9 个用例）：

| 测试 | 证明 |
|---|---|
| `TestComposeCustomDirRefusesProtectedSystemRoots` | `/etc`、`/etc/docker`、`/etc/docker/daemon.json`、`/etc/systemd/system`、`/usr`、`/bin`、`/sbin`、`/lib*`、`/boot`、`/dev`、`/proc`、`/sys`、`/run`、`/var/run`、`/root`、`/root/.ssh`、`/var/lib`、`/var/lib/docker` 全部 422，且不触达 CLI |
| `TestComposeCustomDirRefusesPanelRoot` | 面板根、`<root>/random`、`<root>/docker/custom`、`<root>/www/app`、面板根的祖先全部拒绝（双向） |
| `TestComposeCustomDirMustBeEmpty` | 已存在目录含用户文件 / `compose.yaml` / 子目录均拒绝；空目录可被采用 |
| `TestComposeCustomDirRefusesSymlinkEscape` | 目录本身是符号链接、上级是符号链接、上级是普通文件均拒绝；且未在链接目标里创建任何东西 |
| `TestComposeSaveRefusesTamperedCustomDir` | 数据库被改成 `/etc`、`<root>/www/site`、符号链接时，重存被拒绝且不写文件 |
| `TestComposeRemoveDeletesOnlyPanelFiles` | 连续两次带 `env` 保存（产生 `.env`、`.env.bak`）后删除：目录消失、`dir_preserved=false` |
| `TestComposeRemovePreservesUserFiles` | 自定义目录加 `notes.txt` 后删除：`dir_preserved=true`、`dir_preserved_entries=1`、`notes.txt` 内容不变、`compose.yaml` 已删、目录仍在、映射已删、output 含说明 |
| `TestComposeRemoveRefusesTamperedCustomDir` | 映射被改成 `/etc` 时删除在 CLI 之前拒绝（未执行 `compose down`）；目录事后被换成符号链接同样拒绝，链接目标文件未丢 |
| `TestComposeRemoveDefaultDirIsNotRecursive` | 默认目录被加文件时保留并报告；干净默认目录正常 rmdir |

既有测试保持通过：`TestComposeCustomDirValidation`（含旧的“已含 compose.yaml 拒绝”用例）、
`TestComposeCustomDirPersistsAcrossRestart`、`TestComposeCustomDirActionsAfterRestart`、
`TestComposeFileAndRemove`、`TestComposeDefaultDirAndNoLegacyRoot`。

## 6. 验证命令与结果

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
| 3 | `go test ./internal/agentcore/ -run 'TestCompose...|TestCreateBindRoot' -count=1 -v` | 14/14 PASS |
| 4 | `go test ./internal/modules/docker/ -run 'TestDockerCreateToolForwardsBindRoot|TestDockerToolSetAndRisks|TestCreateContainer'` | PASS |
| 5 | `go test ./internal/agentcore/ ./internal/modules/docker/ ./pkg/protocol/ ./internal/dockerctl/ -count=1` | 4/4 `ok` |
| 6 | `go test ./... -count=1 -timeout 900s` | **exit 0；84 ok、11 no test files、0 FAIL**（`/tmp/p11fix-gotest4.log`） |

关于 umask：第一次全量跑（umask 0077）唯一失败是
`internal/backup TestCreateAndStageRoundTrip`（解包文件 0600 ≠ 0640）。用
`umask 0022` 复跑全量即通过，该失败与本次改动无关，也说明了复核环境里的 `umask 0022`
是跑全量测试的前提。

## 7. 未做 / 残余风险

- 未部署、未启动或停止任何服务/容器，未执行 data-root 迁移，未改 `/etc/docker`、
  `/var/lib/docker`、`/opt/saopanel`。
- 未 `git add` / `git commit`（工作树里其它 agent 的改动保持原样）。
- 未改前端：新增的两个响应字段前端暂不展示，仅 `output` 里有一行说明。
- **TOCTOU**：校验与 `MkdirAll`/`Rename` 之间目录仍可能被替换（本机 root 级攻击者）；
  当前威胁模型是“面板管理员误输入”，不是本机竞争攻击。删除路径已用
  `assertRemovableCustomDir` 复核符号链接。
- **默认目录**的删除不做系统目录复核（它是 `ComposeRoot` 的直接子路径、由本管理器派生）；
  若 `<root>/docker/compose` 被换成符号链接（仅 root 可写），删除会跟随。未在本任务内
  处理，属部署权限假设而不是面板输入。
- **符号链接解析与平台**：策略要求路径中已存在的上级解析后与字面一致；在 `/tmp` 本身是
  符号链接的系统上，`t.TempDir()` 下的自定义目录会被拒绝（测试在 Linux 通过）。这是
  刻意的“字面路径 = 实际路径”约束。
- 与计划文本的差异：计划 §11.4/§12.5 写“空目录或不含 compose.yaml”，本次实现为
  “采用时必须为空”；重存已有映射不受空目录限制。证据见 §2.2。若产品需要“导入一个
  已有 compose.yaml 的外部目录”，应单独设计导入动作，而不是放宽采用规则。
- 未在本机用真实 Docker 跑 Compose E2E（复核的只读约束）；Compose CLI 行为仍只由
  `runCmd` 注入断言覆盖。

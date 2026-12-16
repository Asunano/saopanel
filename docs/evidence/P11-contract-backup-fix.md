# P11 契约与 Compose 备份上限修复（R1/R2）

- 修复者：实现 agent（`p11-fix-contract-backup`）
- 输入：`docs/evidence/P11-final-review.md` §5 的 R1、R2；`docs/evidence/P10-implementation.md`（备份上限的原始目标）
- 时间：2026-12-11 15:29–15:45 UTC
- 工作树：`/root/work/saopanel-git`（与其它 agent 共享；P11 新增文件在本树未被 git 跟踪，
  `git diff` 不显示改动，因此本文件逐项记录改动位置与命令结果）
- 范围：`internal/agentcore` route manifest / 生成 OpenAPI / 路径常量覆盖测试、
  Compose 备份上限与测试；未改前端
- **未部署**、未启停服务、未改生产、未 `git add` / `git commit`

## 1. 结论

| 编号 | 复核发现 | 本次状态 |
|---|---|---|
| **R1** | `GET /v1/compose/storage` 被服务，但不在 route manifest 与生成的 OpenAPI；覆盖测试只解析字面量常量，派生常量逃过检查 | **已修复**：manifest 增加 `docker` 域的 read 路由；OpenAPI 由生成器重写；覆盖测试改为解析常量拼接并能抓住该缺口（含反证）；面板两条代理路径经既有测试确认仍转发到 `/v1/compose/storage` |
| **R2** | `composeBackupLimit = 8 << 10`（8 KiB），错误文案写 8 MiB | **已修复**：上限改为 `8 << 20`（8 MiB，与 P10 证据/复核建议一致）；两条错误文案由同一常量派生，不能再漂移；补 >8 KiB、=8 MiB、>8 MiB（总量与单文件）四类断言 |

`go build ./...`、`go test ./...`（84 ok / 0 fail）、`lintarch`（0 violation）、
`scripts/check-openapi` 均通过。未发现新增回归。

## 2. R1：Compose storage 进入 manifest / OpenAPI

### 2.1 缺口

- 路由真实存在：`internal/agentcore/api_docker_compose.go:69-76` 显式分发
  `GET /v1/compose/storage`，`apiPathComposeStorage = apiPathCompose + "/storage"`
  （`internal/agentcore/api_docker_compose_path.go:16`）。
- manifest 的 compose 段没有该路径；`docs/design/agent-api.openapi.yaml` 中
  `storage` 0 命中；`TestRouteManifestCoversPathConstants` 只解析
  `*ast.BasicLit`，于是派生常量 `apiPathComposeStorage` 不参与覆盖检查，
  漂移门（`scripts/check-openapi`）继续为绿。

### 2.2 修复

1. **manifest 条目**（`internal/agentcore/routes_manifest.go:255`）：

   ```go
   readRoute(apiPathCompose, "docker", "List compose projects"),
   readRoute(apiPathComposeStorage, "docker", "Read the Docker storage roots"),
   ```

   `readRoute` 即正确的 read kind：`GET`、`Write=false`、`scope=docker:read`、
   `risk=read`、`approval=not-required`、JSON envelope 响应。没有把 storage 误写成
   write，也没有给它编造 approval 工具。

2. **OpenAPI 重生成**：`sh scripts/gen-openapi`（`go test ... -update-openapi`）
   重写 `docs/design/agent-api.openapi.yaml`。新增 operation
   （`:5484-5512`）：

   ```yaml
   /compose/storage:
     get:
       tags: [docker]
       operationId: getComposeStorage
       summary: 'Read the Docker storage roots'
       security:
         - bearerAuth: []
       ...
       x-saopanel:
         kind: read
         risk: read
         approval: not-required
         scope: docker:read
   ```

   `operationId` 与既有 `getCompose`、`getComposeByProjectFile` 不冲突
   （`TestRouteManifestInvariants` 的唯一性检查通过）。

3. **覆盖测试升级**（`internal/agentcore/routes_manifest_test.go:80-187`）：
   原来的字面量扫描改为两遍——
   `loadPathConstants` 收集所有非测试文件里的 `apiPath*` 声明，
   `resolvePathExpr` 递归折叠字符串字面量、其它 `apiPath` 标识符、
   括号与 `+` 拼接；无法折叠的写法直接报错而不是跳过。
   于是 `apiPathComposeStorage` 这类派生字面量也必须在 manifest 里有归属。

4. **反证**：临时删除 manifest 的新增行后重跑，
   `TestRouteManifestCoversPathConstants` 失败并精确指出：

   ```
   api_docker_compose_path.go: apiPathComposeStorage = "/v1/compose/storage" is not in the route manifest
   ```

   恢复该行后通过。反证过程只改工作树并在同一命令内还原，未留下中间状态。

### 2.3 面板代理复核

面板侧不需要改代码：`compose` 已在 `internal/api/nodes_proxy.go:20-23` 的
读类目里，storage 是 `GET`，走通用读代理（`internal/api/nodes_proxy_read.go`
的 `handleAgentRead`），不会被 `nodes_compose.go` 的写路由表拦截。

既有测试 `internal/api/nodes_compose_test.go:19-20` 已覆盖两条路径：

- `/api/v1/compose/storage` → agent `/v1/compose/storage`
- `/api/nodes/n1/v1/compose/storage` → agent `/v1/compose/storage`

本次重跑 `TestAgentComposeReadShapes`，8 个子测试全 PASS（含上述两条）；
agent 侧的 `TestAPIComposeStorage`（`internal/agentcore/api_docker_compose_test.go:364`）
同样 PASS，证明代理目标端确实回答真实 storage 五字段，而不是 404/405。

## 3. R2：备份上限改为 8 MiB，文案与常量同源

### 3.1 目标值的依据

- `docs/evidence/P10-implementation.md:14`：T2 交付“**8 MiB 文件备份**”。
- `docs/evidence/P11-final-review.md` R2：实测 10,819 字节项目能保存却无法备份，
  常量按注释推导“少了一档”，建议 `8 << 20`。

因此不是把文案降成 8 KiB，而是把常量修到 8 MiB。

### 3.2 代码

`internal/agentcore/docker_compose_actions.go`：

```go
composeBackupLimit = 8 << 20                 // :27
var composeBackupLimitText = fmt.Sprintf("%d MiB", composeBackupLimit>>20) // :33
```

两处超限错误改为引用同一文案（`:142`、`:214`）：

- 总量：`compose 备份超过 ` + `composeBackupLimitText`
- 单文件：`备份源超过 ` + `composeBackupLimitText`

这样常量与文案只有一处真源；上限若再调整，测试会同时校验文案。

### 3.3 测试（`internal/agentcore/docker_compose_actions_test.go`）

| 测试 | 覆盖 |
|---|---|
| `TestComposeBackupLimitIsEightMiB`（`:136`） | 常量 `== 8 << 20`，文案 `== "8 MiB"` |
| `TestComposeBackupAllowsOverEightKiB`（`:148`） | 10 KiB `.env`（旧 8 KiB 上限下必失败）备份成功，`Bytes == compose.yaml + .env` |
| `TestComposeBackupBoundary`（`:170`） | 总量恰好 8 MiB 成功；总量 8 MiB+1 拒绝且错误文本为 `compose 备份超过 8 MiB`；单文件 8 MiB+1 拒绝且文本为 `备份源超过 8 MiB` |
| `TestComposeBackupWritesOwnCopy`（`:103`，既有） | 备份路径/权限/二次备份不复用目录不回归 |

旧的 `TestComposeBackupRefusesOversize` 被上述边界测试取代（单文件 +1 分支仍覆盖）。
测试直接写项目目录里的 `.env`，不经过保存接口，因此不依赖 Compose 文件 128 KiB
存储上限；8 MiB 文件只存在于 `t.TempDir()`，测试结束自动清理。

## 4. 执行记录

环境与复核者一致：

```bash
umask 0022
export PATH=$PWD/.toolchain/go/bin:$PATH GOROOT=$PWD/.toolchain/go \
  GOPATH=$PWD/.toolchain/gopath GOCACHE=$PWD/.toolchain/gocache \
  GOMODCACHE=$PWD/.toolchain/gopath/pkg/mod GOPROXY=https://goproxy.cn,direct
# go1.23.12 linux/amd64
```

| # | 命令 | 结果 |
|---|---|---|
| 1 | `go build ./...` | exit 0，无输出 |
| 2 | `go run ./internal/tools/lintarch` | `lint-arch: 0 violation(s)` |
| 3 | `sh scripts/gen-openapi`（重生成） | `ok saopanel/internal/agentcore`，spec 已重写 |
| 4 | `sh scripts/check-openapi`（`TestRouteManifest*` 漂移门） | exit 0 |
| 5 | `go test ./internal/agentcore -run 'TestComposeBackup\|TestRouteManifest\|TestAPIComposeStorage' -count=1 -v` | 10/10 PASS（storage API、4 个备份测试、5 个 manifest/OpenAPI 测试） |
| 6 | `go test ./internal/api -run 'TestAgentComposeReadShapes' -count=1 -v` | 8/8 子测试 PASS（含两条 storage 代理路径） |
| 7 | `go test ./internal/agentcore -count=1` | `ok saopanel/internal/agentcore 40.265s` |
| 8 | `go test ./internal/api -count=1` | `ok saopanel/internal/api 39.195s` |
| 9 | `go test ./... -count=1 -timeout 1800s`（umask 0022） | **exit 0；84 × ok、0 FAIL**（`/tmp/p11fix-gotest-final.log`） |

说明（如实记录）：第一次并行跑 `internal/agentcore` 与 `internal/api` 时，
`TestPTYCreatesDirectoriesAndFiles` 失败一次（`root shell did not report uid 0`）。
该测试是既有的分块时序脆弱点：`id -u` 的输出可能落在上一 marker 的同一帧里，
被前一次 `waitTermOutput` 一并消费；单独重跑 3/3 通过，随后全量 `go test ./...`
（串行包调度）通过。本次未改 terminal 代码，该失败与 R1/R2 无关，也未在本任务中修复。

## 5. 变更文件

| 文件 | 改动 |
|---|---|
| `internal/agentcore/routes_manifest.go` | `:255` 新增 `readRoute(apiPathComposeStorage, "docker", "Read the Docker storage roots")` |
| `internal/agentcore/routes_manifest_test.go` | `:80-187` 覆盖测试改为解析派生常量；新增 `pathConstant`/`loadPathConstants`/`resolvePathExpr` |
| `docs/design/agent-api.openapi.yaml` | 生成器重写，新增 `GET /compose/storage`（`:5484-5512`） |
| `internal/agentcore/docker_compose_actions.go` | 上限 `8 << 20`；`composeBackupLimitText`；两条错误文案引用它 |
| `internal/agentcore/docker_compose_actions_test.go` | 新增 8 MiB 常量/标签、10 KiB、边界三组测试，替换旧超限测试 |
| `docs/evidence/P11-contract-backup-fix.md` | 本文件 |

未改：前端、`internal/api`（只重跑既有测试）、`internal/dockerctl`、部署脚本、
`schema`/迁移、`web/`。

## 6. 未执行与边界

- 未部署、未安装/升级 compose 插件；**R3（生产节点缺 compose CLI）仍是发布阻塞项**，
  本任务不覆盖。
- 未改 `docs/design/agent-api.md` §9.9 的手写摘要表：该表本就只列 compose 的部分
  读写路由（`file`/`logs`/`apply`/`pull` 等也未列），契约真源是 manifest +
  生成 OpenAPI；若把该表补成全集应作为单独的文档任务。
- 未 `git add` / `git commit`。注意本工作树中 P11 新增文件未被 git 跟踪
  （`git status` 显示 `??`），`git diff` 看不到本次改动，本文件即改动记录。
- 未修改 `docs/evidence/P11-final-review.md` 的复核结论，只在其末尾追加了一节
  “后续修复”指针。

## 7. 验收映射

| 任务要求 | 证据 |
|---|---|
| R1 manifest 条目、正确 method/read kind | §2.2 第 1 点；`getComposeStorage` 的 `x-saopanel.kind: read` |
| R1 OpenAPI 源/重生成 | §2.2 第 2 点；`scripts/gen-openapi` + `scripts/check-openapi` |
| R1 覆盖派生字面量路由 | §2.2 第 3–4 点；删除 manifest 行的反证失败文本 |
| R1 golden/OpenAPI 测试更新 | 漂移门与 `TestRouteManifestOpenAPIShape` 均 PASS |
| R1 面板代理仍可用 | §2.3；`TestAgentComposeReadShapes` 8/8 PASS |
| R2 选定 8 MiB 并修常量 | §3.1–3.2 |
| R2 >8 KiB、>8 MiB 边界与错误文本 | §3.3；`TestComposeBackupAllowsOverEightKiB`、`TestComposeBackupBoundary` |
| 定向测试 / build / 全量 / lintarch / 生成测试 | §4 表格 |
| 无前端、无部署、无 git add/commit | §5–§6 |

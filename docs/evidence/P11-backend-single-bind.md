# P11 backend — single-container `bind_root`

- 日期：2026-12-11
- 范围：仅单容器创建后端（协议、规范化、bind 解析、响应、测试）
- 未做：Compose 改动、前端、部署、`git add/commit`
- 工作树：`/root/work/saopanel-git`（与并行 P11 Compose/paths agent 共享）

## 1. 结论

单容器创建现在支持可选 `bind_root`：

- 请求不填：`<paths.Default().DockerRoot()>/binds/<resolved container name>`；
  `DockerRoot()` 已由 paths agent 落地，未写死 `/opt/saopanel`。
- 请求填写：必须是绝对路径，不能是 `/`、不能含 `..`，不能是
  `/var/run`、`/proc`、`/sys`、`/dev` 或其子路径；合法值原样保留（clean 后）。
- `./data:/ctr`、`data:/ctr`、`logs/app:/ctr` 在调用 Docker 前解析为
  `<bind_root>/data` 等绝对源。
- 绝对源 `/host:/ctr` 仍走原有白名单：只允许 agent 传入的 `www/`、`data/`
  根，且先 `EvalSymlinks`；`bind_root` 不会放宽它。
- 没有 bind：不生成默认挂载，不创建 `bind_root` 目录。
- 有相对 bind：创建缺失的源目录（0755，不 chown，不覆盖已存在目录/文件）；
  已存在的文件 bind 保持原样。
- 相对 bind 拒绝 `..`（规范化阶段），解析后再次做 symlink 与 root 包含检查。
- 响应新增（additive）：`bind_root`、`resolved_binds`、`created_dirs`。

## 2. 改动文件

| 文件 | 改动 |
|---|---|
| `pkg/protocol/docker_create.go` | `DockerCreateSpec.BindRoot`（`json:"bind_root,omitempty"`） |
| `pkg/protocol/docker.go` | `DockerCreateResult` 增 `BindRoot` / `ResolvedBinds` / `CreatedDirs` |
| `internal/dockerctl/user_create_binds.go` | 新增：bind_root 校验、两阶段校验、目录创建、symlink 越界检查 |
| `internal/dockerctl/user_create_bind_syntax.go` | 新增：bind 语法与相对源字符串规则（拆分以满足 lint 文件/函数预算） |
| `internal/dockerctl/user_create.go` | `CreateUserContainer` 增加 `bindRoot` 参数并回填响应字段；bind 逻辑移到新文件 |
| `internal/agentcore/docker_create_binds.go` | 新增：默认 bind 根与显式根选择（`paths.Default().DockerRoot()`） |
| `internal/agentcore/docker_tool.go` | `create` 先规范化再解析 bind 根，传给 client |
| `internal/modules/docker/http_containers.go` | BFF `/api/v1/containers` 平铺请求增 `bind_root` 并透传 |
| `internal/dockerctl/user_create_test.go` | 既有用例适配相对 bind / 新参数 |
| `internal/dockerctl/user_create_binds_test.go` | 新增 bind 行为与负例测试 |
| `internal/agentcore/docker_create_binds_test.go` | 新增默认/自定义 bind 根测试 |
| `internal/agentcore/api_docker_create_test.go` | API 规范化、负例、响应字段 |
| `internal/modules/docker/create_test.go` | BFF 透传 `bind_root` 与响应字段 |
| `internal/dockerctl/create_limits_test.go`、`logs_prune_test.go` | 适配新参数 |

未修改：`internal/paths`（由并行 agent 负责；本次直接使用已出现的
`Layout.DockerRoot()`）、Compose 文件/manager、前端、deploy。

## 3. 行为细节

### 3.1 默认根

```text
<root>/docker/binds/<name>
```

`name` 是规范化后的容器名；请求未给名字时 `NormalizeCreateSpec` 先生成
`sp-<12hex>`，默认根以生成后的名字为准。实测 `/opt/saopanel` 安装下即：

```text
/opt/saopanel/docker/binds/<container>
```

### 3.2 解析顺序

1. `NormalizeCreateSpec` 校验语法：`bind_root`、每个 bind 的源/容器路径。
2. agent 计算有效根（显式或默认）。
3. `CreateUserContainer` 两阶段处理：
   - 先校验所有 bind：绝对源查 `www/data`；相对源登记；
   - 全部通过后才创建目录，避免“后面的绝对 bind 非法，前面的相对目录已建”。
4. 相对源：`Join(bind_root, source)` → 包含检查 → `MkdirAll(0755)` →
   `EvalSymlinks(bind_root)` / `EvalSymlinks(source)` 再次包含 + 禁区检查。
5. 交给 Docker 的 `HostConfig.Binds` 全是绝对路径。

### 3.3 响应

```json
{
  "id": "…",
  "name": "web-1",
  "image": "nginx:alpine",
  "started": true,
  "bind_root": "/opt/saopanel/docker/binds/web-1",
  "resolved_binds": ["/opt/saopanel/docker/binds/web-1/data:/data"],
  "created_dirs": ["/opt/saopanel/docker/binds/web-1/data"]
}
```

- `bind_root` 始终返回有效根（即使没有 bind）；没有 bind 时
  `resolved_binds` / `created_dirs` 为空且不落盘。
- `created_dirs` 只包含本次真正新建的源目录；已存在目录、已存在文件、
  已存在 symlink 不进入。
- 字段全部 `omitempty`，旧路径不构造即为零值，响应保持向后兼容。

### 3.4 安全边界（未放宽）

- 绝对 bind 仍只允许 `www/`、`data/`，symlink 解析后判断。
- 相对 bind 只能落在 bind_root 内；`..` 在规范化阶段拒绝，解析后再校验。
- `bind_root` 拒绝 `/var/run`、`/proc`、`/sys`、`/dev`；创建前解析已存在的
  祖先 symlink，避免 `/tmp/x -> /proc` 这类路径先建目录。
- 未新增 privileged / host network / pid / ipc / userns / cap_add / devices
  入口；协议仍是封闭词汇。
- 目录创建 0755，不 chown；非 root 容器写失败仍由 Docker 原始错误返回。

## 4. 测试

最终结果（2026-12-11，工作树，`PATH/GOROOT/GOPATH/GOCACHE/GOMODCACHE` 指向
`.toolchain`）：

```bash
go test ./internal/dockerctl/ ./internal/modules/docker/ ./pkg/protocol/ ./internal/ai/exec/ -count=1
ok   saopanel/internal/dockerctl      0.118s
ok   saopanel/internal/modules/docker 0.047s
ok   saopanel/pkg/protocol            0.003s
ok   saopanel/internal/ai/exec        0.005s

go test ./internal/agentcore/ -count=1 -timeout 240s
ok   saopanel/internal/agentcore       49.020s

go vet ./internal/dockerctl/ ./internal/agentcore/ ./internal/modules/docker/ ./pkg/protocol/
# 无输出（通过）

go build ./...
# exit 0

go run ./internal/tools/lintarch
lint-arch: 0 violation(s)
```

定向用例（`-v`）全部 PASS：

- dockerctl：`TestCreateUserContainerRelativeBindsResolveUnderRoot`、
  `TestCreateUserContainerLeavesExistingFileBindAlone`、
  `TestCreateUserContainerNoBindCreatesNoDirectory`、
  `TestCreateUserContainerCustomBindRootPreserved`、
  `TestCreateUserContainerAbsoluteBindStillRootLimited`、
  `TestCreateUserContainerRelativeBindsCannotEscape`、
  `TestCreateUserContainerRelativeBindNeedsRoot`、
  `TestCreateUserContainerRefusesSymlinkedForbiddenRoot`、
  `TestNormalizeBindRoot`、`TestNormalizeRelativeBindSources`、
  `TestCreateUserContainerCreatesAndStarts`、
  `TestCreateUserContainerRollsBackStartFailure`、
  `TestCreateUserContainerBindRoots`。
- agentcore：`TestAPIDockerContainerCreate`（含 `bind_root` / 相对 bind /
  响应三字段）、`TestAPIDockerContainerCreateInvalid`（相对/禁区 bind_root、
  `./../etc`）、`TestCreateBindRootDefaultsUnderInstallationRoot`、
  `TestCreateBindRootPreservesExplicitRoot`、
  `TestCreateBindRootUsesResolvedGeneratedName`。
- BFF：`TestCreateContainerForwardsBindRootAndResolvedFields`（透传
  `bind_root`、响应字段、`/proc/1` 返回 422）。

新增用例覆盖：

- 默认 bind 根、显式 bind 根保留；
- `./data`、`data`、`logs/app` 解析；
- 无 bind：不创建目录、`resolved_binds`/`created_dirs` 为空；
- `..` 越界、无 bind 根时的相对 bind；
- `/`、`/var/run`、`/proc`、`/sys`、`/dev`、相对 bind_root 拒绝；
- 绝对 bind 仍受 www/data 限制；
- 已存在目录不被改权限/不进入 `created_dirs`；已存在文件 bind 保持文件；
- symlink 指向 `/proc` 的 bind_root 在建目录前拒绝；
- API 规范化/BFF 透传与响应字段。

## 5. 兼容性提示（需 lead 决策关注）

原 `binds` 里的单段名字（如 `data:/data`）过去表示 Docker 命名卷；按本次
“`data:/ctr` 解析为 `<bind_root>/data`”的契约，它现在是相对 bind，命名卷
不能再通过该字段表达。测试已按新语义更新。如果仍需要命名卷入口，应在协议
中单独加显式 volume 标记，而不是恢复歧义。

## 6. 未完成 / 后续

- 前端表单增加 `bind_root` 输入/默认路径展示（不在本任务范围）。
- AI `docker.manage` 创建工具未暴露 `bind_root`（走默认根）；若需要由 AI
  指定自定义根，需在 toolArgs 增字段，属后续扩展。
- Compose 侧 `compose/binds` 与 storage API 由并行 agent 完成。
- Docker daemon `data-root` 迁移由 deploy agent 完成。
- 未部署、未 `git add/commit`；未改动无关脏文件。
- 并行 agent 正在改 Compose/paths；本次只用其已落地的
  `paths.Default().DockerRoot()`，未编辑 `internal/paths`。

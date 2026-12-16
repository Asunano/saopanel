# P11 后端：Compose 危险配置改为“允许 + 风险警告”

> 任务来源：管理员策略变更。Compose 中的安全敏感设置不再拒绝，只提示风险；
> 面板是管理员自己的 root 面板，用户明确要求“不阻止，只警告”。
>
> 范围：仅后端（`internal/agentcore`、`pkg/protocol`、`internal/modules/docker`
> 的测试）。未改前端、未改部署脚本、未执行 `git add` / `commit`。
>
> 未做：`GET /v1/compose/{project}/file` 不新增 `warnings` 字段。按需求只给
> 保存结果与项目列表加字段；编辑器保存后即可从保存结果拿到告警。

## 1. 校验策略

`validateComposeFile` 的返回值改为 `(services []string, warnings []string, err error)`，
所有调用方已更新：

- `composeManager.SaveProject`：`services`、`warnings` 都进入
  `DockerComposeSaveResult`。
- `composeManager.storedProject`：`warnings` 进入列表行；`Projects` 合并
  daemon 标签时保留面板文件的告警。
- `composeServices`：保留“只要服务名”的旧调用（file/rebuild），内部丢弃 warnings。
- 测试：`TestComposeWarningNamesServiceAndKey`、`TestComposeStructuralBoundsStillError`
  等直接调用新签名。

### 1.1 仍是硬错误（422 `docker_compose_invalid`）

| 情况 | 现状 |
| --- | --- |
| 空文件 / 全空白 | 拒绝：`compose 文件不能为空` |
| 文件 > 128 KiB | 拒绝：`compose 文件超过 128 KiB` |
| YAML 无法解析 | 拒绝：`YAML 解析失败：...` |
| 没有 `services` / `services: {}` | 拒绝：`compose 文件必须包含 services` |
| 服务数 > 64 | 拒绝：`services 最多 64 个` |
| service 不是映射（如 `a: nginx`） | YAML 解析错误 |
| 项目名非法 | `dockerctl.NormalizeProject` 拒绝，且在任何写入/CLI 之前 |
| 项目目录非法 / 含 `..` / 受保护目录 / 空目录收养规则 | P11 规则原样保留，见 §5 |
| 相对 volume source 越过项目目录（`../..`、长语法 `source: ../x`） | 仍拒绝：`相对挂载源 ... 越过项目目录` |
| 绝对 volume source 含 `..` 段（如 `/srv/../etc`） | 仍拒绝：`挂载源 ... 路径含 ..`；请写净化后的绝对路径 |
| `build.dockerfile` 相对路径越过项目目录 | 仍拒绝（路径穿越形状；无合法需求） |

### 1.2 改为“允许 + 警告”

所有告警都由 `composeWarning(service, key, detail)` 生成，固定格式：

```text
服务 <service>: <key>（<说明>）
```

| 配置 | 告警文本 |
| --- | --- |
| `privileged: true`（含字符串 `"true"` / `1`） | `服务 a: privileged（容器获得接近宿主 root 的权限）` |
| `network_mode: host` | `服务 a: network_mode=host（容器与宿主共享网络命名空间）` |
| `pid: host` | `服务 a: pid=host（容器可看到并操作宿主进程）` |
| `ipc: host` | `服务 a: ipc=host（容器与宿主共享 IPC 命名空间）` |
| `userns_mode: host` | `服务 a: userns_mode=host（容器使用宿主用户命名空间）` |
| `cap_add` 非空（全部 capability） | `服务 a: cap_add（授予容器额外内核能力）` |
| `devices` 非空（全部设备） | `服务 a: devices（容器可直接访问宿主设备）` |
| 挂载 `/var/run/docker.sock`（短/长语法、绝对源） | `服务 a: volumes（挂载 /var/run/docker.sock，容器可控制宿主 Docker 守护进程）` |
| 净化后的绝对宿主 bind，位于 `www`/`data` 之外（含 `/etc`、`/var/run`） | `服务 a: volumes（挂载宿主路径 /etc，位于面板 www/data 之外）` |
| 绝对 bind 为 `/` | `服务 a: volumes（挂载宿主根目录 /，即整个宿主文件系统）` |
| `www` 内 bind 经符号链接指向面板外 | `服务 a: volumes（挂载源 ... 经符号链接指向面板目录之外）` |
| `build.context` 绝对路径不在项目目录内 | `服务 a: build.context（/ 位于项目目录之外）` |
| `build.context` 相对路径越过项目目录 | `服务 a: build.context（../outside 位于项目目录之外）` |
| `build.context` 远程地址（`scheme://` / `git@`） | `服务 a: build.context（https://... 从远程地址构建，需要网络访问）` |

告警按 service 名排序后输出，并做全局去重，保证同一文档多次保存顺序稳定。
`cap_add: []`、`devices: []`、`privileged: false`、`www`/`data` 内 bind、
项目内相对 bind、命名卷不产生告警。

### 1.3 `build.context` 为什么选“警告”而不是“错误”

- 需求把 build context 单独列为可选警告/错误；选警告符合“不阻止安全敏感选项”。
- 绝对路径与 `../outside` 都是管理员显式选择；真正执行构建的是本机 Docker
  daemon，而任何被允许的 `build` 本来就能在构建容器里执行任意命令。拒绝 context
  位置并不能提供隔离，只会阻止正常的“源码在项目目录旁”的仓库布局。
- 远程 context 同理：需要网络访问，但不是新的权限边界；失败时由 compose CLI
  返回操作错误。
- `build.dockerfile: ../Dockerfile` 仍按路径穿越拒绝：它没有合法用例，且
  Docker 自身也要求 Dockerfile 位于 context 内。

### 1.4 相对 `../..` 仍是错误、绝对 `/etc` 只是警告的理由

这是需求要求保留的“path traversal 仍报错”，不是安全边界：

- 相对源离开项目目录后，其宿主含义取决于 compose 的 project directory，
  属于“面板文件本身写错了”，按 malformed 处理；
- 绝对源里的 `..` 段同样按 malformed 拒绝（写净化后的路径即可），避免路径
  字符串与实际挂载点不一致；净化后的绝对路径（包括 `/etc`、`/`）只告警；
- 绝对路径明确指向宿主，属于管理员显式选择，按风险告警；
- 因为绝对 `/etc` 已允许，相对穿越的拒绝只保证文档正确性，不承担隔离职责。
  证据文档明确这一点，避免被误读为安全承诺。

## 2. 协议

`pkg/protocol/docker_compose.go`：

```go
// DockerComposeSaveResult
Warnings []string `json:"warnings,omitempty"`

// DockerComposeProject
Warnings []string `json:"warnings,omitempty"`
```

- `omitempty`：没有风险时字段不出现，旧客户端看到的 JSON 形状不变。
- `project_dir`、`pull`、`started`、`pulled`、`services` 等字段语义未变。
- 列表告警来自面板自己的 compose 文件。仅由容器标签发现的项目没有面板文件，
  因此 `warnings` 为空，不会凭空生成。
- BFF（`internal/modules/docker`）直接 `decodeAgent` 到同一协议类型，告警原样
  返回；无需新增字段映射。`internal/modules/docker/compose_test.go` 断言模块
  响应里能看到告警。

## 3. 不丢配置

- 校验只读 YAML，不重写、不删除任何键。
- `writeFile` 仍原样写入请求体；`runIn` 仍用同一个 `compose.yaml` 调 compose CLI。
- `TestComposeDangerousSettingsAreWarnedAndSaved` 对 14 种危险配置逐一断言：
  保存成功、`up -d` 执行、返回告警、磁盘文件字节与请求体完全一致。

## 4. 保存 / 列表 / API 路径

- `composeManager.SaveProject`：
  `DockerComposeSaveResult.Warnings` 来自校验；pull 失败时部分结果里仍带
  services/warnings，但不会执行 up（`TestComposeSavePullFailureKeepsWarningsAndSkipsUp`）。
- `composeManager.Projects`：`stored()` 读文件时顺带解析，零额外 IO；
  `mergeStoredProject` 保留 stored 侧的 warnings
  （`TestComposeProjectsCarryWarnings`）。
- Agent API：保存结果与列表直接序列化协议结构；
  `TestAPIComposeWarningsWire` 断言 `warnings` 出现在 envelope 里、空列表被省略。
- 模块 BFF：`TestDockerComposeFileRoutes` 断言 `/compose` 响应含告警。

## 5. P11 项目目录安全未放宽

以下代码与规则未改：

- `docker_compose_dir_policy.go`：受保护系统目录、面板目录双向包含、其它项目
  目录重叠、符号链接逃逸、`docker.sock` 组件、已存在目录必须为空；
- `resolveProjectDir` / `validateStoredCustomDir` / `assertRemovableCustomDir`；
- `removeComposeProjectDir`：只删面板写的文件后 `rmdir`，从不 `RemoveAll`。

新增测试 `TestComposePathTraversalStillRefused` 额外断言：
`ProjectDir: "/srv/../etc"` 在写文件/存映射/跑 CLI 之前返回错误。

## 6. 代码改动清单

| 文件 | 改动 |
| --- | --- |
| `internal/agentcore/docker_compose_file.go` | 校验返回 services+warnings；危险配置改告警；保留结构错误与相对穿越错误 |
| `internal/agentcore/docker_compose.go` | `SaveProject` 把 warnings 写入保存结果 |
| `internal/agentcore/docker_compose_store.go` | `storedProject` 计算 warnings；合并列表时保留 |
| `pkg/protocol/docker_compose.go` | 两个 `Warnings []string` 字段 |
| `internal/agentcore/docker_compose_test.go` | 旧“危险配置拒绝”表改为结构错误表 |
| `internal/agentcore/docker_compose_policy_test.go` | 只保留 in-root bind 无告警与项目内 build 用例 |
| `internal/agentcore/docker_compose_risk_test.go` | 新增：危险配置保存+告警、边界、穿越、pull、列表、API wire |
| `internal/agentcore/api_docker_compose_test.go` | 列表告警 wire 断言 |
| `internal/agentcore/api_docker_compose.go` | 文件头注释更新为新策略 |
| `internal/modules/docker/compose_test.go` | BFF 透传告警断言 |
| `internal/modules/docker/tools.go` | AI 工具 `docker.compose.save` 描述改为“允许高风险配置并返回 warnings” |

未改前端、部署、迁移、数据库结构；未执行 `git add`。

## 7. 验证

环境：

```bash
export PATH=$PWD/.toolchain/go/bin:$PATH GOROOT=$PWD/.toolchain/go \
  GOPATH=$PWD/.toolchain/gopath GOCACHE=$PWD/.toolchain/gocache \
  GOMODCACHE=$PWD/.toolchain/gopath/pkg/mod GOPROXY=https://goproxy.cn,direct
```

### 7.1 定向测试

```bash
go test ./internal/agentcore -run 'TestCompose|TestAPICompose' -count=1
go test ./internal/dockerctl ./internal/modules/docker ./pkg/protocol -count=1
```

结果：

```text
ok  saopanel/internal/agentcore      1.034s
ok  saopanel/internal/dockerctl      0.162s
ok  saopanel/internal/modules/docker 0.032s
ok  saopanel/pkg/protocol            0.002s
```

新增用例（`-v` 逐条 PASS）：

```text
TestComposeDangerousSettingsAreWarnedAndSaved
TestComposeWarningNamesServiceAndKey
TestComposeSafeSettingsCarryNoWarning
TestComposeStructuralBoundsStillError
TestComposePathTraversalStillRefused
TestComposeSavePullFailureKeepsWarningsAndSkipsUp
TestComposeProjectsCarryWarnings
TestAPIComposeWarningsWire
TestComposeSaveRefusesStructuralErrors
TestComposeBindInsideRootsHasNoWarning
```

### 7.2 全量测试

```bash
umask 022
go test -p 1 ./... -count=1
```

结果：全部包 PASS（`84` 个 `ok`，`0` 个 FAIL，日志
`/tmp/p11-risk-full-test-p1.log`）。

说明：

- 默认并行跑 `go test ./...` 时，`internal/agentcore` 的既有用例
  `TestTunnelOversizeRequestKeepsConnection` 在本次会话中曾超时；该用例单独运行
  立即 PASS，与 Compose 改动无关。`-p 1`（包串行）下全量稳定通过，故用该结果
  作为证据。
- 本会话默认 `umask 0077` 时，`internal/backup` 的既有用例
  `TestCreateAndStageRoundTrip` 会失败（测试用 `os.WriteFile(..., 0o640)` 创建
  文件，被 umask 压成 `0600`）。该失败同样与本次改动无关；`umask 022` 下通过。
  未修改这两个既有测试。

### 7.3 构建与架构检查

```bash
go build ./...                      # exit 0
go run ./internal/tools/lintarch    # lint-arch: 0 violation(s)
```

`lintarch` 检查过文件 400 行、函数 60 行、嵌套 4 层限制；新增的
`docker_compose_risk_test.go` 与改动文件均通过。

## 8. 已知限制 / 后续

1. **变量插值不做静态判定**：如 `source: ${HOST_DIR}/x` 不会被识别为绝对宿主
   bind，因此没有对应告警。选项本身允许，告警只是尽力提示；不把它升级为拦截。
2. **compose 自身的 schema 错误仍是操作错误**：例如 `volumes` 写成映射而非列表，
   校验放行，`compose up` 会返回 CLI 错误。这是“运营错误”，不是本策略要拦的
   安全项。
3. **告警不是持久化审计**：每次保存/列表从文件重新计算。管理员在面板外改文件，
   下一次列表即反映新告警；旧审计事件不补写。
4. **旧文档仍描述拒绝策略**：`docs/plan/22-P10-Docker-完善.md`、
   `docs/plan/23-Docker-Compose新建容器.md` §2.4、
   `docs/evidence/P11-backend-review.md` 的“Compose 文件越界”段落、
   `docs/evidence/P11-backend-compose.md` §6、`docs/evidence/docker-audit-backend.md`
   的 D5 仍是变更前语义（历史审计/评审按当时策略记录）。本文件是该策略变更的
   准据；这些文档不在本次范围，未回改。

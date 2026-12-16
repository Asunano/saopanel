# P10 Docker 完善：实施证据（Agent 4）

> 基准：HEAD `9d4a759` + 工作树（未提交）。实施日期：2026-12-10/11。
> 本文只记录实际落地的内容；T10/T12 的部分项显式列为 deferred，交给 UI 打磨 agent。
> 没有执行任何破坏性 Docker 操作（未停 dockerd、未 prune/删除真实资源、未推送真实 registry）。
> 没有执行 `pnpm build`，`web/dist` 留给 Agent 5。

## 1. 状态总表

| 任务 | 状态 | 交付 |
|---|---|---|
| 批次0 协议切片 | 完成 | `pkg/protocol/docker.go` 397→362 行；新增 `docker_create.go`、`docker_network.go`；`web/src/views/docker/tabs.ts` |
| T1 守护进程 start/stop/restart | 完成 | 协议/归一化/argv/root/busy/socket 校验、agent 路由、审批、BFF、设置卡、测试 |
| T2 Compose 更新镜像/重建/备份/重启 | 完成 | pull→up（pull 失败不 up）、force-recreate、restart、8 MiB 文件备份、BFF 预算、UI 抽取 |
| T3 私有仓库 | 完成 | 迁移 0052、AES-256-GCM 存储、CRUD API、pull/push 面板侧注入、仓库页/推送选择器、测试 |
| T4 总览 CPU/内存卡片墙 | 完成 | 批量 stats（64 上限/4 并发/3s 单项/8s 总预算）、10s 缓存、`/v1/docker/stats`、卡片墙 + 可见性轮询 |
| T5 线上镜像目录 | 完成 | 静态 76 条目录、搜索/来源/分页、拉取、创建预填、本地镜像行创建入口 |
| T6 网络元数据 | 完成 | IPAM/labels/created 协议与投影、四列、移动端列裁剪 |
| T7 存储卷元数据 | 完成 | 所属容器扫描、匿名卷标识、创建时间/标签列、删除框提示使用数 |
| T8 批量选择/启停 | 完成 | 勾选 + 批量条（仅 start/stop/restart）、顺序执行、跳过 no-op、停止派发、错误聚合；无批量路由 |
| T9 创建容器网络/限额 | 完成 | 网络存在性 + bridge/overlay、内存/CPU 全有或全无、HostConfig 投影、表单与 inspect 展示 |
| T10 编排工作台 | **部分** | 已完成：`.env` 保存/回读（64 KiB、0600、`.env.bak`）、成员端口/健康投影、成员表终端/日志、编排模板、编辑器 `.env`/模板 tab。**未完成**：左列表/右详情双栏、localStorage 选中、内联日志区 |
| T11 本地镜像消费容器名 | 完成 | `used_by` 投影（上限 20、排序）、名字 chips + `+N`、空值 `—` |
| T12 导航/布局 + 设置行 | **部分** | 已完成：9 个页内标签、Compose 标题、设置页服务/仓库/配置文件行、注册表入口。**未完成**：`DockerPageGate`/`DockerTabPanels` 拆分（`index.vue` 现 362 行仍在预算内）、6 类 KPI 重排 |
| T13 日志切割 | 未做（可选） | 按计划余量项处理 |
| T14 设置只读行 | 未做（可选） | 按计划余量项处理 |

## 2. 关键实现点

### 安全门（§1.7 不回退）
- `docker.enabled`、admin、CSRF、allowlist 仍在原路由；host install/mirror/uninstall/service 继续豁免 `docker.enabled`（Docker 未启用正是要启动它）。
- T1 新写路由 `POST /v1/docker/host/service`：`docker.host.service` = destructive；confirm 与动作绑定（`START DOCKER`/`STOP DOCKER`/`RESTART DOCKER`），错词在审批 token 消费前 422。非 root `docker_root_required`，并发 `docker_conflict`。
- T2 rebuild：`docker.compose.rebuild` = destructive，confirm=project；pull/restart/backup = `docker.compose` write。
- 类型化确认仍由 `requireAdminSession` + BFF 审批 + agent 二次校验组成；未新增“批量 token”。
- 审计只记元数据；registry 密码不进入审计、响应或日志。

### T3 凭据边界
- 密码 AES-256-GCM，key `state/secrets/docker-registry.key`（0600、O_EXCL），AAD 绑定 row id。
- `View` 只有 `has_password`；key 丢失且有密文时 `credential_error` 明确提示，不会静默生成新 key。
- 浏览器推送到已保存仓库只发 `registry_id`；面板解密后写入 BFF 请求体。agent 只收到一次 username/password，不落盘。
- pull：`PullWithAuth` 只在有匹配 registry 时发送 `X-Registry-Auth`；公开镜像保持无头请求。

### T4 负载边界
- 最多 64 个 id、4 并发、单项 3s、总 8s；单容器失败入 `errors`，其余样本保留。
- agent 批量缓存 10s（id 集合键），容器 start/stop/restart/rm/create 成功后失效；`refresh=1` 穿透。
- 前端 15s 轮询，`visibilitychange` 暂停/恢复，失败 15s→30s→60s 退避；卸载 abort。

### T10 已完成部分
- `.env`：64 KiB、UTF-8/无 NUL、逐行 KEY=VALUE/注释；同目录原子写、0600；旧文件保留一份 `.env.bak`（0600）；空值=不修改。
- 成员表显示短 ID、端口、健康，终端/日志复用现有模态。
- 编排模板是纯前端“示例片段”，保存仍走 `validateComposeFile`；不是一键安装应用。

## 3. 主要新增/修改文件

Go：
- `pkg/protocol/{docker_create,docker_network,docker_stats}.go`（新），`docker.go`/`docker_compose.go`/`docker_container.go`/`docker_storage.go`/`docker_host.go`（字段）。
- `internal/dockerctl/{stats_batch,normalize_create_limits,pages_validate}.go`（新），`normalize*.go`、`images.go`、`networks.go`、`storage.go`、`compose.go`、`errors.go`。
- `internal/agentcore/{docker_host_service,docker_compose_actions,docker_compose_env,docker_stats_cache,api_docker_stats_batch,api_docker_host_service,api_docker_compose_actions,api_docker_compose_body,api_docker_confirm,api_approval_docker_host}.go`（新），`docker_tool.go`、`api_docker*.go`、`routes_manifest.go`、`api_approval_tools.go`。
- `internal/api/{docker_registries,docker_registry_inject,nodes_docker_host_service,nodes_compose_actions}.go`（新），`router.go`、`nodes_docker.go`、`nodes_compose.go`、`nodes_docker_{pull,push,images}.go`、`nodes_proxy_read.go`。
- `internal/core/dockerregistry/{types,cipher,validate,store}.go`（新）。
- `migrations/0052_docker_registries.sql`（新）；`internal/paths/paths.go`；`cmd/saopanel/serve.go`。
- `docs/design/agent-api.openapi.yaml` 由 `scripts/gen-openapi` 重新生成（新增 6 条路由）。

Web：
- `web/src/api/{dockerRegistries,dockerStats}.ts`（新）；`web/src/views/docker/{tabs,catalog,composeTemplates,containerView,useOverviewStats,useContainerBulk}.ts`（新）。
- 新组件：`DockerDaemonServiceCard`、`DockerRegistriesTab`、`RegistryEditorModal`、`ImagePushModal`、`ComposeActions`、`DockerOnlineImagesTab`、`DockerContainerCards`、`DockerBulkBar`、`DockerBulkSection`、`ComposeMemberTable`。
- 修改：`index.vue`、`DockerSettingsTab`、`DockerHostPanel`、`DockerComposeTab`、`ComposeEditorModal`、`ImageRowMenu`、`DockerImagesTab`、`DockerCreateEntry`、`ContainerInspectModal`、`DockerNetworksTab`、`DockerVolumesTab`、`DockerOverviewTab`、`ContainerTable`、`DockerContainersTab`、`format.ts`、`docker.ts`。

## 4. 验证命令与结果

| 检查 | 命令 | 结果 |
|---|---|---|
| Go 构建 | `go build ./...` | PASS（exit 0） |
| Docker 域 Go 测试 | `go test ./internal/dockerctl ./internal/agentcore ./internal/api ./internal/modules/docker ./internal/core/dockerregistry -count=1` | 见下方最终记录 |
| 架构预算 | `go run ./internal/tools/lintarch` | **0 violation**（收口时拆分了 `turnDraft.observe`，并修正了 0040 旧库 fixture 的 60 行预算） |
| Web 类型 | `cd web && pnpm typecheck` | PASS |
| Web 纪律 | `cd web && node scripts/lint-web.mjs` | 0 violation |
| Web 全量契约 | `cd web && node --test scripts/*.test.mjs` | 351 pass / 0 fail |
| OpenAPI 同步 | `./scripts/gen-openapi` + `TestRouteManifest*` | PASS |

Go 测试最终记录（2026-12-11，`-count=1`）：

```
ok  saopanel/internal/dockerctl                 0.260s
ok  saopanel/internal/agentcore                 39.699s
ok  saopanel/internal/api                       72.723s
ok  saopanel/internal/modules/docker            0.135s
ok  saopanel/internal/core/dockerregistry       1.393s
```

说明：T7/T11 的归属扫描让镜像/卷列表多了一次 `/containers/json` 查询，三个既有
fixture（`images_extra_test.go`、`pagination_test.go`、`storage_test.go`）补了
空容器列表响应；这是契约变化，不是放宽断言。

### 新增/扩展的测试（节选）
- `internal/agentcore/docker_host_service_test.go`：三种 init argv、confirm 绑定、root、busy、socket 起不来、stop 消失、状态能力、API confirm/method。
- `internal/core/dockerregistry/store_test.go`：seal/open、AAD、0600、无明文、builtin 不可删、URL 校验、host:port 与 docker.io、key 丢失报错。
- `internal/api/docker_registries_test.go`、`docker_registry_inject_test.go`：admin、无明文响应、重复/内置、空密码保持、pull/push 注入、未知 id 422。
- `internal/agentcore/docker_compose_actions_test.go`：pull 成功顺序、pull 失败不 up、rebuild confirm/`--force-recreate`、restart、备份路径/权限/超限、`.env` 往返/备份/非法行。
- `internal/dockerctl/{stats_batch,create_limits,objects_meta}_test.go`：并发/去重/上限/部分失败、限额边界/body/网络不存在、网络 IPAM、卷归属/匿名、镜像 used_by。
- `internal/agentcore/api_docker_stats_batch_test.go`：批量缓存/refresh/失效、路由与 64 上限 422。
- `internal/api/nodes_compose_actions_test.go`、`nodes_docker_host_service_test.go`：新路由 tool/risk/预算/查询透传、disabled 时 host service 仍转发。
- `web/scripts/docker-ui.test.mjs`：T1–T11 的路由、confirm 词、列、批量、卡片墙、目录、env、权限门等源码/运行级契约。

## 5. 未执行与未覆盖（诚实声明）

- **未做真实 Docker 破坏性验收**：没有 stop/restart dockerd、没有 registry push、没有 compose 真机 pull/up、没有 prune/删除他人资源。T1/T2 的破坏性路径只由假 runner 覆盖。
- **未跑 `pnpm build` / 未生成 `web/dist`**：按交接约定留给 Agent 5。
- **T10 双栏工作台未做**：当前仍是单列卡片页 + 新成员表/动作；`localStorage` 选中与内联日志区未实现。
- **T12 页面拆分未做**：`index.vue` 仍承载门禁与 9 个面板（362 行，未超 400），`DockerPageGate`/`DockerTabPanels` 与 6 类 KPI 重排留待 UI 打磨。
- **T13/T14 未做**（计划中的可选余量项）。
- 迁移 `0052` 由面板启动时的嵌入迁移器执行；未在真实 `/opt/saopanel` 数据上跑升级（测试库全新建表覆盖）。
- 未更新 `docs/plan/10-完成状态矩阵.md`（该文件当前仍维护 Docker 行；留给收口 agent 统一追加，避免与并行改动冲突）。
- ~~既有 lintarch 2 条 AI 违规未修~~：收口轮已拆分 `turnDraft.observe`，lintarch 现为 0。

## 6. 收口轮补充（全仓门禁）

P10 UI 合并后，全仓门禁暴露了两个与 Docker 无关但阻断收口的点，已在同一工作树修复：

1. **迁移 fixture 缺表**：`TestMigration0040SplitsProvidersIntoChannels` /
   `TestAuditHeadBackfilledFromExistingChain` 的 fixture 只记录 0001–0039 的版本号，
   却不执行其 DDL；`0051_ai_conversation_status` 会 `ALTER TABLE ai_conversations`，
   于是打开时失败。修复方式：在 fixture 中补 0022 的 `ai_conversations` 表
   （`createLegacyAIConversationsTable`），与既有的 `users`、`audit_logs` 辅助函数同构；
   并把 `audit_logs` DDL 抽成 `createLegacyAuditLogsTable` 让 fixture 回到 60 行预算内。
   没有改迁移语义，也没有给 0051 加“缺表就跳过”的静默分支。
2. **TLS 权限测试依赖 umask**：`TestBadPrivateKeyPermissionsRejected` 用
   `os.WriteFile(..., 0o644)` 造一个“其他用户可读”的私钥，但宿主机 umask=0077 会把
   实际模式压成 0600，测试因此误判为通过校验。修复：写完后显式 `os.Chmod(keyPath, 0o644)`，
   让测试前提与 umask 无关；生产校验逻辑未改。
3. **lintarch 基线**：把 `turnDraft.observe` 的 delta/tool_call/tool_result 分支拆成
   `observeDelta` / `observeToolCall` / `observeToolResult`，工具结果状态抽成
   `toolResultMatches` + `toolResultStatus`，嵌套降到 ≤4，函数长度回到预算内。
   行为不变（同一把锁、同一 500ms flush、同一状态映射）。

收口轮命令与结果：

| 检查 | 命令 | 结果 |
|---|---|---|
| 全仓 Go | `go test ./...` | 见下 |
| 架构预算 | `go run ./internal/tools/lintarch` | 0 violation |
| Web 类型 | `pnpm typecheck` | PASS |
| Web 纪律 | `node scripts/lint-web.mjs` | 0 violation |
| Web 全量 | `node --test scripts/*.test.mjs` | 351 pass / 0 fail |

全仓 Go 最终记录（2026-12-11，`go test ./... -count=1`）：**exit 0，全部包 PASS**。
（首次全仓运行还暴露了 `internal/paneltls` 的 umask 依赖，已按上文第 2 条修复后重跑。）

## 7. 生产回归修复（空容器总览 422）

现象：空容器总览显示“资源采样失败 / 后端不支持这个 Docker 操作”，直接请求
`/v1/docker/stats` 返回 422 `docker_unsupported`。

根因：`agentDocker.Do` 的分派 switch 漏了 `protocol.DockerActionStatsBatch`。
`containerDo` 与缓存逻辑都已实现，但请求在进入前就落到 `default` 的 unsupported。
API 层单元测试用 `apiDockerManager` 替身，绕过了真实 agent 分派，所以没抓到。

修复：
- `internal/agentcore/docker_tool.go`：把 `DockerActionStatsBatch` 加入 container
  分派组。
- 新增 `TestAgentDockerStatsBatchEmptyDispatch`：用 httptest 假 Engine + 真实
  `dockerctl.Client` 走完整 `Do` 路径，空 ids/空容器必须返回 `samples: []`、无
  `docker_unsupported`。
- `DockerContainerCards.vue`：采样错误横幅只在 `shown.length > 0` 时出现；空列表
  显示空态而不是无法处理的错误。`docker-ui.test.mjs` 增加源码断言。

验证：
- `go test ./internal/dockerctl ./internal/agentcore ./internal/api ./internal/modules/docker ./internal/core/dockerregistry -count=1`：全 PASS
- `go run ./internal/tools/lintarch`：0 violation
- `node --test scripts/docker-ui.test.mjs`：43 pass
- `pnpm typecheck`：PASS；`node scripts/lint-web.mjs`：0 violation

## 8. 回退提示

- T1/T2 前端按钮可单独删除；agent 新动作保留无副作用，但破坏性路由仍应保持审批。
- T3 可删页面/路由回到“每次手输凭据”；表可保留。
- T5 目录是纯数据；删 tab 即可。
- T8 不新增后端；删选择列/批量条即可。
- T10 `.env` 数据层与 UI 解耦；可只回退 UI。
- 迁移 `0052` 只新增表与内置行，不修改既有数据。

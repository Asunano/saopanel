# Docker 审查 2026-12-13 · 切片 compose（阶段 A）

## 1. 范围与方法

- 工作树：`/root/work/docker-audit-worktrees/compose`（分支 `audit/compose`），基线为 2026-12-13 14:04Z 快照。
- 完整读过的自有文件：
  - `internal/agentcore/docker_compose.go`、`docker_compose_actions.go`、`docker_compose_dir_policy.go`、`docker_compose_dirs.go`、
    `docker_compose_env.go`、`docker_compose_file.go`、`docker_compose_store.go`、
    `api_docker_compose.go`、`api_docker_compose_actions.go`、`api_docker_compose_body.go`、`api_docker_compose_path.go`、`api_docker_compose_remove.go`；
  - `internal/modules/docker/compose.go`、`http_compose.go`、`http_compose_file.go`；
  - `internal/api/nodes_compose.go`；
  - `internal/core/composerepo/repo.go`；
  - `pkg/protocol/docker_compose.go`。
  - 上述文件的 `_test.go` 只按测试名与关键断言读过（覆盖点见 §5）。
- 顺着数据流读过的相邻层（只读）：`internal/dockerctl/{normalize.go,normalize_compose.go,errors.go,compose.go}`、
  `internal/agentcore/{docker_tool.go,api_write_deadline.go,api_server.go,api_idem.go,api_approval.go,api_approval_tools.go,api_docker_confirm.go,routes_manifest.go}`、
  `migrations/node/0044_docker_compose_projects.sql`、`internal/api/{nodes_proxy_read.go,nodes_inventory.go,nodes_docker_policy.go}`、
  `web/src/api/docker.ts`（compose 段）、`web/src/api.ts:553-566`、
  `web/src/views/docker/components/{ComposeActions,ComposeDetail,ComposeLogPane,ComposeFilePanel,ComposeEditorModal,ComposeRemoveModal,DockerComposeTab,CreateContainerModal}.vue`、
  `web/src/views/docker/composeDraft.ts`、`docs/plan/22-P10-Docker-完善.md`、`docs/plan/23-Docker-Compose新建容器.md`、
  `docs/evidence/docker-audit-backend.md`、`docs/evidence/docker-fix-backend.md`。
- 验证手段：
  1. 临时测试 `internal/agentcore/audit_tmp_compose_test.go`（阶段 A 产物，未跟踪；阶段 B 结束前删除或改写为正式回归测试）：
     `go test ./internal/agentcore -run TestAuditCompose -count=1 -v`（在 `.heavy.lock` 下运行，退出码 0）。
  2. 只读 CLI 探针：`docker compose version`（v5.8.1）与 `docker compose … config`（只解析/渲染，不接触守护进程；
     未执行 `up/down/pull`）。探针目录 `docs/evidence/tmp-compose-probe/` 已删除。
  3. 代码路径推导（标注为"代码路径"）。
- 未做：任何 `docker compose up/down/pull`、镜像拉取、容器创建；真实守护进程上当前没有容器。

## 2. 发现表

| ID | 严重度 | 位置 | 问题 | 证据 | 修复方案 | 回归测试 |
|---|---|---|---|---|---|---|
| CP-1 | high | `internal/agentcore/api_write_deadline.go:29-51`；`api_server.go:48,213`；`api_docker_compose.go:345`；`internal/api/nodes_compose.go:191-210` | `compose.pull` / `compose.rebuild` / `compose.restart` / `compose.backup` 不在 `extendDockerWriteDeadline` 的分支里，agent HTTP 服务器的 30s `WriteTimeout` 会截断响应。agent 动作上下文是 6 分钟（pull/rebuild）、2 分钟（restart），面板等 6m05s/2m05s。超过 30s 的 pull/rebuild：CLI 继续跑完，面板 BFF 读响应体得到 EOF，`classifyTransportError`（`internal/bff/loopback.go:73-77,201-209`；隧道见 `tunnel.go:320-336`）归为 `ErrAgentAPIUnavailable`，`nodes_inventory.go:114-116` 回 503 `agent_api_unavailable`，用户看到"节点不可用"但栈其实已更新。 | 临时测试 `TestAuditComposeWriteDeadlineCoverage`：`WriteTimeout=300ms`、处理器睡 600ms 时 `compose.save` 得 200，`pull/rebuild/restart/backup` 客户端得 `EOF`。 | 在 `writeComposeResult`（自有文件）里对四个动作补 `extendWriteDeadline(w, dockerctl.Timeout(req.Action)+writeDeadlineMargin)`；或跨切片在 `api_write_deadline.go` 的 switch 补四个 case。 | `internal/agentcore`：真实 `httptest` 服务器 `Config.WriteTimeout=300ms` + 阻塞 600ms 的 `dockerManager`，断言 pull/rebuild/restart/backup 仍返回 200（save 已有行为作对照）。 |
| CP-2 | medium | `internal/dockerctl/errors.go:45-84`（无 `DockerActionComposeRemove` 分支，落到 `:82` 默认 20s）；`internal/agentcore/api_docker_compose.go:354`；`docker_compose.go:257-265`；`internal/api/nodes_compose.go:165-171` | `compose.remove` 的 agent 上下文只有 20s，而面板预算是 2m05s、写超时 2m30s、CLI 自身上限 10 分钟。`down` 超过 20s（服务设了较长 `stop_grace_period`、容器/卷多）时 CLI 被 SIGKILL：部分容器已停、文件与目录映射都还在，返回 `docker_error: compose down 失败：…`，`Removed=false`。 | 临时测试 `TestAuditComposeRemoveTimeout`：`Timeout(remove)=20s`、`Timeout(up)=2m0s`，`dockerActionContext(remove)` 20s 后到期。 | 跨切片（dockerctl）：把 `DockerActionComposeRemove` 加进 `errors.go:47-50` 的 2 分钟 case。 | `internal/agentcore` compose 测试断言 `dockerctl.Timeout(remove) >= dockerctl.Timeout(compose.up)`；dockerctl 侧可加 `errors_test.go` 断言。 |
| CP-3 | medium | `internal/dockerctl/normalize.go:314-333`；`internal/agentcore/docker_compose.go:109-129,257-265`；`web/src/views/docker/composeDraft.ts:25,86-99` | 面板接受 compose CLI 拒绝的项目名。`NormalizeProject` 允许大写和 `.`（`Shop`、`my.proj`、`shop.`），前端正则 `^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$` 同样允许，且项目名可由 YAML 顶层 `name:` 或首个 service 名推断（service 名允许点，如 `app.api`）。保存时文件与映射先落库、`up` 才失败；之后 `Remove` 的 `down` 同样失败，项目在面板里既启动不了也删不掉，只能上主机手工清理。 | 临时测试 `TestAuditComposeProjectNameGrammar`：`NormalizeProject` 全部放行，`Save("my.proj")` 写文件并调用 `up`。CLI 探针：compose v5.8.1 对 `Shop`/`my.proj`/`shop.`/`_shop` 报 `invalid project name … must consist only of lowercase alphanumeric characters, hyphens, and underscores as well as start with a letter or number`，`shop`/`my_app`/`my-proj`/`1shop` 通过。 | 自有文件：`SaveProject` 在写任何文件前用 CLI 语法 `^[a-z0-9][a-z0-9_-]*$` 复核项目名，不合格回 422 `docker_compose_invalid`；`locate` 系动词对已有坏行回同一 422 而不是 CLI 原文。可选（B）：`Remove` 对 CLI 拒绝的名字跳过 `down`、只删面板文件与映射，让存量坏行可清理。跨切片（web-compose）：`composeDraft.ts` 的正则与提示同步。 | `internal/agentcore`：表驱动断言 `Shop`/`my.proj`/`shop.`/`_shop` 保存被 422 拒绝且目录未创建、未调用 CLI；`shop`/`my_app`/`1shop` 正常。 |
| CP-4 | medium | `internal/agentcore/docker_compose.go:207-218`；`docker_compose_store.go:165-178`；对照 `docker_compose_actions.go:159-169`；`web/src/views/docker/components/ComposeDetail.vue:78,102`、`ComposeLogPane.vue:39-43` | `Logs` 用 `locate`（不检查文件存在）。对"仅识别"（只有标签、没有面板文件）的项目，agent 仍带 `--file <默认目录>/compose.yaml` 调 CLI，CLI 报 `compose file … is invalid: open …: no such file or directory`，被包成 `docker_error`（502）。前端对所有项目都渲染日志面板并在选中时自动加载，所以每次选中仅识别项目都会出现"读取编排日志失败"。`File` 同一项目回的是干净的 404。 | 临时测试 `TestAuditComposeLogsMissingFile`：`Logs` 记录到 CLI 调用（文件不存在），`File` 回 `docker_compose_not_found`。CLI 探针（缺文件 + `logs`）得到上述原文。 | `Logs` 改用 `locateExisting`，回 404 `docker_compose_not_found`（"项目 X 没有面板管理的 compose 文件"）。跨切片（web-compose）：非 `panel_managed` 项目不渲染 `ComposeLogPane`、不显示"日志"按钮。 | `internal/agentcore`：无文件项目 `Logs` 断言 code 为 `docker_compose_not_found` 且未调用 CLI；有文件项目仍返回日志。 |
| CP-5 | medium | `internal/dockerctl/compose.go:96-104`；`internal/agentcore/docker_tool.go:330-332`；`web/src/views/docker/components/ComposeActions.vue:174-185` | 旧 D14 仍成立。标签级 `compose.up/down` 只在容器标签里找项目；面板托管但零容器的项目（"仅保存"之后、或容器全被外部删除）点"启动项目（up）"/"停止项目（down）"都回 404 `docker_compose_not_found`。前端对每个项目都显示这两个按钮，而"应用文件（启动）"是另一个按钮。 | 临时测试 `TestAuditComposeUpZeroContainers`：守护进程返回空列表时 `ComposeAction(up,"shop","shop")` 回 `docker_compose_not_found`。 | 跨切片（agentcore）：`docker_tool.go` 的 `composeDo` 在 `ComposeAction` 回 `docker_compose_not_found` 且 `d.compose` 存有该项目文件时，`up` 回退到 `d.compose.Apply`，`down` 返回空结果而非 404。跨切片（web-compose）：`panel_managed && containers_total===0` 时隐藏 up/down。 | `internal/agentcore`：零容器存量项目的 `compose.up` 走 `Apply`（CLI 记录到 `up -d --remove-orphans`）；无文件且无容器仍 404。 |
| CP-6 | low | `internal/agentcore/docker_compose_file.go:60-65,113-151,348-361`；`web/src/views/docker/composeDraft.ts:209-366` | 校验盲区（告警是设计内的"只提示不拒绝"，所以只影响提示完整性与 `Services` 列表）：① 多文档 YAML——`yaml.Unmarshal` 只解第一个文档，compose 会合并所有文档，第二个文档起的服务完全不被校验，`../../etc` 这类"相对挂载源越过项目目录"的硬规则也被绕过，`Services` 只含第一个文档；② 环境变量展开——`privileged: ${PRIV}`、`network_mode: ${NET}`、`"${SOCK:-/var/run/docker.sock}:/var/run/docker.sock"` 全部零告警；③ `extends` / 顶层 `include` 引用的外部文件不校验，其中的 `../../etc` 同样绕过硬规则；④ `privileged: on` 不触发告警（compose 视为 true）。YAML 锚点/merge key 与 flow map 已被正确处理。 | 临时测试 `TestAuditComposeValidatorBypasses`：`multi-doc`/`env`/`on`/`extends`/`include` 的 `services=[a] warnings=[] err=<nil>`；`anchor-merge`、`flow-map` 有告警。CLI 探针（`config`）：多文档两个服务都加载；`${…}` 展开为 socket/true/host；`extends`/`include` 的 `../../etc` 解析到项目目录之外；`on` 渲染为 `privileged: true`。 | `validateComposeFile` 用 `yaml.NewDecoder` 循环解码所有文档并合并 `services`（跨文档重名服务回 422）；对 `extends`、顶层 `include`、以及含 `${` 的 `privileged/network_mode/pid/ipc/userns_mode/volumes` 取值各加一条告警（"值由外部文件/环境变量决定，面板无法静态判断"）。`truthy` 补 `"on"`。前端 `previewCompose` 同步加 `extends/include/${` 提示（跨切片）。 | `internal/agentcore` `docker_compose_file_test.go`（新）：多文档第二个文档的 `privileged` 与 `../../etc` 分别产生告警与 422；`${…}`、`extends`、`include` 各产生告警；现有 `composeRiskCases` 全部保持原样。 |
| CP-7 | low | `internal/agentcore/docker_compose_store.go:229-239`；`internal/agentcore/docker_tool.go:134-144` | 动作上下文到期后被杀的 CLI 被报成 `docker_error`（502）而不是 `docker_timeout`（504）：`runIn` 把 `err.Error()` 或残余输出包进 `CodeDockerError`，`dockerErrorFrame` 的 `context.DeadlineExceeded` 兜底因此不会命中。用户看到的是一段 CLI 输出而不是"超时"，前端也无法把它当成可重试的超时。 | 临时测试 `TestAuditComposeDeadlineCode`：上下文到期后 `Apply` 的 `code="docker_error"`、`errors.Is(err, context.DeadlineExceeded)=false`。 | `runIn` 在 `runCtx.Err() != nil` 时返回 `dockerctl.Coded(protocol.CodeDockerTimeout, …)`（保留输出文本）。 | `internal/agentcore`：`runCmd` 阻塞到 ctx 到期，断言 `Apply`/`Pull` 的 code 为 `docker_timeout`；CLI 非零退出仍是 `docker_error`。 |
| CP-8 | low | `internal/agentcore/docker_compose_store.go:165-178`；`docker_compose_dirs.go:129-136`；对照 `docker_compose_dir_policy.go:203-219`、`docker_compose.go:246-256` | 目录映射行只在 `Save`（`validateStoredCustomDir`）和 `Remove`（`assertRemovableCustomDir`）被复核；`File/Apply/Logs/Pull/Rebuild/Restart/Backup` 走的 `locate` 只检查"绝对且不是 /"。被篡改/损坏的行（带 `..`，或保存后被换成符号链接）会被直接读取并执行 `up -d`。代码注释本身把"被篡改的行"当作需要防的场景，所以这是防护不一致。 | 临时测试 `TestAuditComposeTamperedRowVerbs`：`..` 行 `File` 读到文件、`Apply` 调用 `docker compose --project-directory <…>/real/../real … up -d --remove-orphans`；符号链接行同样 `File` 成功、`Apply` 执行；同一行 `Save`/`Remove` 被拒。 | `locate` 在行的目录不是派生默认目录时调用 `m.validateStoredCustomDir(dir)`，失败回 422。 | `internal/agentcore`：对 `..` 行与符号链接行断言 `File`/`Apply` 均回 `docker_compose_invalid` 且未调用 CLI；`Save`/`Remove` 现有测试保持绿。 |
| CP-9 | low | `internal/agentcore/docker_compose_dirs.go:162-195`；`docker_compose_store.go:85-114`；`docker_compose.go:266-279` | 项目没有映射行、但默认目录里已有 `compose.yaml` 时（数据库被还原/丢失、或目录由旧版本或人工创建），保存到自定义目录不会检查默认目录：两个目录各有一份文件，列表里自定义目录遮住默认目录；`Remove` 只删映射目录并删行，随后 `stored()` 又从默认根扫出同名项目——旧文件"复活"成面板托管项目。 | 临时测试 `TestAuditComposeOrphanDefaultDir`：保存到自定义目录后默认目录文件仍在；`Remove` 成功后 `stored` 仍返回 `shop dir=<默认目录> source=default`。 | `resolveProjectDir` 在 `!found` 且请求自定义目录时，若 `m.defaultDir(project)/compose.yaml` 存在则回 422（"默认目录已有同名项目文件，请先删除或改用默认目录"）。 | `internal/agentcore`：默认目录有文件且无行时，自定义保存被 422 拒绝；默认目录无文件时行为不变。 |
| CP-10 | low | `internal/dockerctl/errors.go:47-50`；`internal/agentcore/docker_compose.go:137-150`；`internal/api/nodes_compose.go:160-164` | "保存并启动 + 启动前 pull" 只有一个 2 分钟预算（`Timeout(compose.save)`），而同样的 pull 工作在 `compose.pull` 动作下是 6 分钟。镜像较大时 pull 超过 2 分钟被 SIGKILL，文件已保存、栈未启动，报错又只是 `docker_error`（见 CP-7）。 | 代码路径 + 临时测试 `TestAuditComposeRemoveTimeout` 打印的 `Timeout` 值（save=2m、pull=6m）。 | 自有文件：`writeComposeResult` 在 `req.Action==compose.save && req.Pull` 时用 `dockerActionContext(ctx, DockerActionComposePull)`。跨切片（panel）：PUT 路由在 body 带 `pull:true` 时用 6m05s 预算。 | `internal/agentcore`：save+pull 的上下文预算 ≥ `Timeout(compose.pull)`；save 不带 pull 仍为 2 分钟。 |
| CP-11 | low | `web/src/api/docker.ts:1594-1719`；`internal/agentcore/api_docker_compose.go:181-210`；`api_idem.go:87-94` | 旧 D13 仍成立。compose 写请求都不带 `Idempotency-Key`（`docker.ts` 只在两处上传请求里设置），agent 的 `beginIdempotent` 因此走"无 key"路径。超时/502 后的重试会再执行一次 `up`、`backup`（多一个备份目录）或 `remove`。 | 代码路径（前端文件属 web-containers，只读）。 | 跨切片（web-containers）：`saveCompose/applyCompose/composeAction/removeCompose/pull/rebuild/restart/backup` 每个用户动作生成一个 key，重试复用同一 key。 | `web/scripts` 源码契约测试：compose 写函数带 `Idempotency-Key` 头。 |
| CP-12 | medium | `web/src/api/docker.ts:19-21,1685-1703`；`web/src/api.ts:553-566`；对照 `internal/api/nodes_compose.go:191-200` | 浏览器对 pull/rebuild 只等 `LONG_TIMEOUT_MS`=150s，面板等 6m05s、agent 最多 6 分钟。超过 150s 的更新在前端报 `timeout: 请求超时（150 秒无响应）`，后端仍在拉取/重建；用户重试会再触发一次 pull + up。 | 代码路径（前端文件属 web-containers / web-compose，只读）。 | 跨切片（web-containers）：pull/rebuild 用 ≥ 365s 的预算（与 `UNINSTALL_TIMEOUT_MS` 同级的常量），其余 compose 动词不变。 | `web/scripts` 源码契约测试：pull/rebuild 的超时常量 ≥ 365000。 |

### 超时预算对照（代码读取值）

| 动作 | 浏览器 | 面板 BFF | agent 上下文 | agent 写超时 |
|---|---|---|---|---|
| save / apply / up / down | 150s | 125s | 120s | 150s |
| save + pull | 150s | 125s | 120s（CP-10） | 150s |
| remove | 150s | 125s | **20s（CP-2）** | 150s |
| pull / rebuild | **150s（CP-12）** | 365s | 360s | **30s（CP-1）** |
| restart | 120s | 125s | 120s | **30s（CP-1）** |
| backup | 120s | 65s | 60s | 30s（CP-1，实际很难超过） |

### 路由 / 风险类 / 确认词对照（未发现不一致）

`routes_manifest.go:254-288`、`api_approval.go:82-84`、`api_approval_tools.go:160-161`、`api_docker_confirm.go:16-17`、
`api_docker_compose*.go` 的路由、`internal/api/nodes_compose.go:160-213`、前端 `docker.ts:1594-1719` 五处一致：

- `docker.compose`（write）：PUT save、POST apply/up/pull/restart/backup；`docker.compose.down`（destructive）：POST down；
  `docker.compose.rebuild`（destructive）：POST rebuild；`docker.compose.remove`（destructive）：DELETE。
- 需要 `?confirm=<项目名>` 的动作：up、down、rebuild、remove——agent 的 gate（§4.7）与 handler 双重检查，dockerctl 再比一次。
  pull 的确认框只在前端（`ComposeActions.vue:75-79` 的输入没有发给后端），后端把 pull 当 write，与路由契约一致，不算缺陷。

## 3. 跨切片请求

| # | 目标切片 | 文件 | 精确改动 | 理由 | 关联 |
|---|---|---|---|---|---|
| X-1 | dockerctl | `internal/dockerctl/errors.go:47-50` | `Timeout` 的 2 分钟 case 增加 `protocol.DockerActionComposeRemove` | 删除预算 20s < 面板 125s，CLI 被杀后状态残缺 | CP-2 |
| X-2 | agentcore | `internal/agentcore/docker_tool.go:330-332` | `ComposeAction` 回 `docker_compose_not_found` 且 `d.compose` 存有该项目文件时：`up` 回退 `d.compose.Apply`，`down` 返回空 `DockerComposeResult` | 零容器存量项目的 up/down 不再 404 | CP-5 |
| X-3 | web-compose | `ComposeDetail.vue:78,102`、`ComposeLogPane.vue` | 非 `panel_managed` 项目不渲染日志面板与"日志"按钮 | 仅识别项目不再每次选中都报 502 | CP-4 |
| X-4 | web-compose | `composeDraft.ts:25` | 项目名正则改为 `^[a-z0-9][a-z0-9_-]{0,63}$`，提示文案同步 | 与 compose CLI 语法一致（后端也会拒） | CP-3 |
| X-5 | web-containers | `web/src/api/docker.ts:1685-1703`（及 `:19-21`） | pull/rebuild 使用 ≥ 365s 的超时常量 | 浏览器预算 < 面板 < agent | CP-12 |
| X-6 | web-containers | `web/src/api/docker.ts:1594-1719` | compose 写请求带 `Idempotency-Key`（每动作一个，重试复用） | 重试不重复执行 | CP-11 |
| X-7 | panel | `internal/api/nodes_compose.go:160-164` | PUT 在 body 带 `pull:true` 时用 `Timeout(compose.pull)+margin` | save+pull 与 pull 预算一致 | CP-10 |
| X-8 | agentcore（可选） | `internal/agentcore/api_write_deadline.go:29-51` | switch 增加 pull/rebuild/restart/backup 四个 case | 与 CP-1 在 `writeComposeResult` 内的修法二选一 | CP-1 |

## 4. 已验证为已修复 / 不成立的旧发现

- **D2（compose 写 5s 超时）**：已修。面板按路由给预算（`nodes_compose.go:76,191-210`），agent 对 save/apply/up/down/remove 延长写超时。
  未覆盖的 pull/rebuild/restart/backup 是新发现 CP-1。
- **D5（compose 策略绕过）**：按设计改为"允许并告警"（`docker_compose_file.go:8-26`，测试 `TestComposeDangerousSettingsAreWarnedAndSaved`），
  `/etc`、`/var/run`（socket 父目录）、`cap_add`、`devices`、`build.context: /` 都会产生告警。剩余问题是告警完整性（CP-6）。
  文档漂移（非代码缺陷）：`docs/plan/23` §11.5/§12.9/§13.2 仍写"不允许 privileged / host network / docker.sock"，与代码和 UI 的"只提示不拒绝"矛盾。
- **D7（任意登录可读 Docker）**：compose 读已修。`nodes_docker_policy.go:40,55-67` 对 `compose` 走 `adminOK` + `dockerEnabledGate`。
- **D10（仅保存其实会 up）**：已修。`api_docker_compose.go:249` 的 `up *bool`、`docker_tool.go:345`、
  `docker_compose.go:134-136`（`!opt.Start` 直接返回），前端"仅保存"发 `up:false`。
- **D13（无幂等键）**：仍成立 → CP-11。
- **D14（零容器存量项目 up 404）**：仍成立 → CP-5。
- **P11 review R2（备份上限 8 KiB vs 文案 8 MiB）**：已修。`composeBackupLimit = 8<<20` 与 `composeBackupLimitText` 同源。
- 自查后放弃的疑点（不成立）：
  - `SaveProject` 先写 `compose.yaml` 再校验 `.env`：HTTP 与工具调用两条路径都先过 `NormalizeManageRequest`（`normalize_compose.go:74`），不可达。
  - `Projects()` 忽略 `stored()` 的错误：需要"List 失败而 Get 成功"的数据库状态，SQLite 下不现实。
  - `File` 在 `.env` 超过 64 KiB 时整体失败：面板自己写不出超限 `.env`，只能由主机侧手工制造。

## 5. 未能验证项

- 真实守护进程上 pull 超过 30s、down 超过 20s 的端到端表现：本机无容器且禁止 pull/up/down。CP-1 用缩短的 `WriteTimeout` 复现了机制，
  CP-2 只验证了预算值与上下文到期时间。
- `docker-compose` v1 回退分支（`command()` 在找不到 `docker compose` 时用 `/usr/bin/docker-compose`）的项目名语法未探针；
  本机 `docker compose` v5.8.1 存在，优先走 v2。
- agent 使用非默认 Docker socket 路径时，socket 挂载告警仍按硬编码 `/var/run/docker.sock` 判断（落到"位于 www/data 之外"的通用告警）——未验证。
- `composerepo` 的并发写：只做了代码阅读（单条 `INSERT … ON CONFLICT` / `DELETE`，`project_dir` 唯一索引）；未做并发压力测试。
  现有 `repo_test.go` 覆盖 upsert/get/list、目录唯一与非法 source。
- CP-11 / CP-12 的前端行为只做了代码阅读，没有跑浏览器。
- 自有 `_test.go` 未逐行通读，只按测试名与关键断言核对覆盖点。
- BC-10 的覆盖文件加载只用只读的 `docker compose … config` 验证过参数顺序与合并结果，没有执行 `up`。

## 6. 阶段 B（修复，2026-12-13）

### 6.1 状态

| ID | 状态 | 改动 | 回归测试（`internal/agentcore`） |
|---|---|---|---|
| CP-3 | 已修复（含可选 B） | `docker_compose_store.go` 新增 `composeProjectName` / `composeCLIProjectName`；`SaveProject` 与 `locate` 改用它。B：`locate` 拆出 `locateDir`，`Remove` 用较宽的 `NormalizeProject` 并经 `composeDown` 对 CLI 拒绝的名字跳过 `down` | `TestComposeProjectNameMustMatchCLIGrammar`、`TestComposeRemoveSkipsDownForCLIHostileName` |
| CP-4 | 已修复 | `Logs` 改用 `locateExisting` | `TestComposeLogsNeedsStoredFile` |
| CP-6 | 已修复 | 新文件 `docker_compose_file_opaque.go`（多文档解码、服务名并集、`include` / `extends.file` / `${` 告警）；`validateComposeFile` 逐文档检查；`truthy` 补 `on` | `TestComposeMultiDocumentIsFullyValidated`、`TestComposeOpaqueSettingsAreWarned` |
| CP-7 | 已修复 | `runIn` 在动作上下文到期时回 `docker_timeout` | `TestComposeTimeoutIsReportedAsTimeout` |
| CP-8 | 已修复 | `locate` 对非默认目录的行调用 `validateStoredCustomDir` | `TestComposeTamperedRowRefusedByEveryVerb` |
| CP-9 | 已修复 | `resolveProjectDir` 新增 `checkDefaultDirUnused` | `TestComposeCustomDirRefusedWhenDefaultDirHasFile` |
| CP-10 | 已修复（agent HTTP 路径） | `writeComposeResult`：save+pull 用 `compose.pull` 的上下文预算和对应的写超时 | `TestAPIComposeSaveWithPullUsesPullBudget`、`TestAPIComposeSaveWithPullOutlivesWriteTimeout` |
| BC-10 | 已修复 | `runIn` 追加默认覆盖文件（`down` 除外）；保存结果与项目列表增加覆盖文件风险提示 | `TestComposeRunInLoadsOverrideFile`、`TestComposeOverrideFileFollowsCLIPreference`、`TestComposeOverrideIsReportedAsRisk` |
| CP-1 | 未修复（本切片不实施） | 由 agentcore 在 `api_write_deadline.go` 统一补四个 case；未在 `writeComposeResult` 里另做一套 | — |
| CP-2 | 未修复 | dockerctl `errors.go`（X-1） | — |
| CP-5 | 未修复 | agentcore `docker_tool.go` + web-compose（X-2、X-3 之外的部分） | — |
| CP-11 | 暂缓（队长决定） | 需产品层定义重试语义 | — |
| CP-12 | 未修复 | web-containers（X-5） | — |

### 6.2 BC-10：加载规则与各动作影响

- 命名与位置（已读 `internal/dockerbackup/export.go:20-27`、`ports.go:46-48`）：备份包只带 `compose.yaml`、`.env`、
  `docker-compose.override.yml`、`compose.override.yaml`；恢复把它们写进项目目录并逐个应用端口改写，恢复后的 `up` 由
  `internal/agentcore/docker_backup_import_wire.go:144-146` 调 `compose.runIn`。
- 规则：`runIn` 在 `--file <dir>/compose.yaml` 之后追加 `--file <dir>/<覆盖文件>`。文件名取 CLI 自己的发现顺序里第一个存在的：
  `compose.override.yml` → `compose.override.yaml` → `docker-compose.override.yml` → `docker-compose.override.yaml`。
  CLI 探针（v5.8.1，只读 `config`）：不带 `-f` 时四个名字都会被加载、同时存在时只取顺序最靠前的一个；带 `-f compose.yaml` 时一个都不加载。
- 各动作影响：
  - save（pull、up）/ apply / rebuild：按合并后的配置启动，恢复时写在覆盖文件里的端口改写生效（与在目录里直接 `docker compose up -d` 一致）。
  - pull：会拉取仅在覆盖文件里出现的服务的镜像；覆盖文件引用本地自建镜像时 pull 失败（与 `compose.pull` 现有提示一致）。
  - restart / logs：作用于合并后的服务集合。
  - stop / start（备份导出的 `docker_compose_backup_control.go`）：同样加载覆盖文件，导出期间仅在覆盖文件里的服务也会被停下。
  - up / down（标签级）：走 Engine API，不经过 `runIn`，不受影响。
  - remove（`down --remove-orphans [--volumes]`）：**不加载**覆盖文件。理由：Remove 的语义是删除整个项目；加载覆盖文件后，仅在覆盖文件里
    出现的服务不算 orphan，会留下没有 compose 文件的容器，不加载则随项目一起删除。代价：仅在覆盖文件里声明的命名卷不会被 `--volumes` 删除
    （保守方向），覆盖文件语法损坏也不会阻塞删除。
- 可见性：覆盖文件不由面板写入、也不被面板校验，所以保存结果与项目列表的 `warnings` 多一条
  "项目目录中的覆盖文件 X（面板未校验其内容；除删除项目外，compose 动作会与 compose.yaml 一并加载）"。
- 实测（只读 `config`，用 `runIn` 的参数顺序）：只带 `--file compose.yaml` 时发布 8080；追加 `--file compose.override.yaml` 后
  8080 与改写后的 18080 都发布（compose 对 `ports` 是合并而不是替换）。
- 范围外：`composeBackupFiles`（备份拷贝 / Remove 删除的名单）仍只有 `docker-compose.override.yml` 与 `compose.override.yaml`，未改。

### 6.3 改动文件

| 文件 | 改动 |
|---|---|
| `internal/agentcore/docker_compose.go` | +40 / −12 |
| `internal/agentcore/docker_compose_store.go` | +101 / −6 |
| `internal/agentcore/docker_compose_dirs.go` | +16 |
| `internal/agentcore/docker_compose_file.go` | +39 / −30 |
| `internal/agentcore/docker_compose_file_opaque.go` | 新增 113 行 |
| `internal/agentcore/api_docker_compose.go` | +9 / −1 |
| `internal/agentcore/docker_compose_audit_regression_test.go` | 新增 266 行 |
| `internal/agentcore/docker_compose_audit_regression_dirs_test.go` | 新增 273 行 |

临时文件 `internal/agentcore/audit_tmp_compose_test.go` 已删除；未提交；未改任何非自有文件。

### 6.4 验证（真实退出码）

| 命令 | 退出码 |
|---|---|
| `gofmt -l <上面 8 个 go 文件>` | 0，无输出 |
| `go vet ./internal/agentcore ./internal/api ./internal/modules/docker ./internal/core/composerepo ./pkg/protocol` | 0 |
| `go test ./internal/agentcore ./internal/api ./internal/modules/docker ./internal/core/composerepo ./pkg/protocol -count=1` | 0（五个包全部 ok） |
| `flock … go build ./...` | 0 |
| `go run ./internal/tools/lintarch` | 0（0 violations） |

说明：上表是 CP-3（B）完成后的完整重跑结果，五个包的 vet / test、build、lintarch 与 gofmt 都在最后一处改动之后执行。
没有前端改动，未跑前端检查。

### 6.5 遗留风险

- CP-10 只覆盖 agent 的 HTTP 路径。工具调用路径（`docker_tool.go:120` 的 `dockerActionContext(ctx, req.Action)`）里 save+pull 仍是 2 分钟，
  属 agentcore 文件，未改。面板 PUT 的预算（X-7）仍是 2m05s，save+pull 超过它时面板会先超时，需要 panel 切片配合。
- CP-3 的存量坏行（修复前已保存的 `My.Proj` / `my.proj`）：除 Remove 外所有文件动词仍回 422。Remove 跳过 `down`，只删面板文件与目录映射，
  结果的 `Output` 写明"已跳过 compose down（项目名不符合 CLI 语法）"且 `RemovedVolumes=false`；用同名标签手工 `docker run` 出来的容器不会被删除。
- 覆盖文件被加载后面板不校验其内容，只在风险提示里点名；其中的 `privileged`、docker.sock 等不会有具体告警。
- `down` 不加载覆盖文件：仅在覆盖文件里声明的命名卷不会被 `--volumes` 删除。
- 多文档按"逐文档检查"实现：后一个文档把前一个文档的风险键改成安全值时仍会告警（只多提示）；把越界的相对挂载源改掉时仍会 422
  （比 CLI 严格，极少见）。
- `api_docker_compose.go` 现为 395 行，距 400 行预算还有 5 行。

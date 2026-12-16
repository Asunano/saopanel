# P10：Docker 完善（收口 P1/P2 缺口，按参考界面重组 UI）

> 状态（2026-12-10）：**仅计划，未改任何代码/测试/配置/迁移**。本文是实现前的
> 施工图，不是实施记录；落地后另写 `docs/evidence/P10-*.md` 作为证据。
>
> 输入：
> - `docs/evidence/docker-gap-comparison.md`（参考 UI 与现状的 96 行能力矩阵、P0–P3 分级、B1–B21 后端缺口、§6.3 需保护的安全增强）
> - `docs/evidence/docker-reference-analysis.md`（9 张截图的逐像素转写，含 11 标签strip、编排双栏、设置行式表单）
> - `docs/evidence/docker-audit-backend.md` / `docker-audit-ui.md` / `docker-daily-acceptance.md`（已修/仍开的 D/H/M/L 项）
> - 当前工作树：`web/src/views/docker/**`（41 个文件）、`web/src/api/docker.ts`、
>   `internal/modules/docker/**`、`internal/dockerctl/**`、
>   `internal/agentcore/{docker*,api_docker*}`、`internal/api/nodes_docker*`、
>   `pkg/protocol/docker*.go`
>
> 基准：HEAD `9d4a759` + 未提交 Docker 工作；行号会漂移，本文以**文件路径**为准。

## 0. 结论先行

### 0.1 基线复核（2026-12-10，只读；计划写作时实跑）

| 检查 | 命令 | 结果 |
|---|---|---|
| Docker 域 Go 测试 | `go test ./internal/dockerctl ./internal/agentcore ./internal/api ./internal/modules/docker -count=1`（用仓库 `.toolchain/go`，`GOCACHE=$PWD/.toolchain/gocache`） | **PASS**（4 包全 ok） |
| Docker UI 契约 | `cd web && node --test scripts/docker-ui.test.mjs` | **PASS** 33/33 |
| 前端纪律 | `cd web && node scripts/lint-web.mjs` | **PASS** 0 violation |
| 类型 | `cd web && pnpm typecheck` | **PASS** |
| 架构预算 | `go run ./internal/tools/lintarch` | **FAIL** 2 violation，均在 `internal/modules/ai/transcript.go:98`（与本计划无关，见批次 0） |

结论：Docker 相关基线是绿的；唯一的红是 AI 模块的既有预算违规。P10 的门禁必须是
“Docker 域绿 + lint-arch 不回退”，而不是假装全仓绿。

1. **P0 仍然为零**。运行中容器的日常操作（启停/重启/删除、日志跟随、stats、终端、
   镜像拉取/构建/推送/导出/清理、网络与卷的创建/删除/清理、Compose 保存/应用/日志/删除）
   全部可达、有类型化确认、有策略门。本计划不修“能不能用”，只修“每日效率与可发现性”。
2. 本计划把 3 个 **P1** 缺口做成 3 个任务（T1 守护进程生命周期、T2 Compose 更新镜像/重建/备份、
   T3 私有仓库管理），把 9 个 **P2** 缺口做成 9 个任务（T4 总览 CPU/内存卡片墙、T5 线上镜像目录、
   T6 网络详情、T7 存储卷归属/时间/标签、T8 批量选择、T9 创建容器的网络与限额、T10 编排
   主从工作台/模板/.env/成员动作、T11 本地镜像消费容器名、T12 导航与布局对齐 11 标签），
   另列 2 个可选邻接项（T13 日志切割、T14 设置行式表单的其余只读行）。
   **任务编号与缺口编号的对应见 §3 表头**。
3. 分 5 个实施批次（外加 1 个批次 0 的纯机械“协议切片”）：
   `批次0` 切片 → `批次1` T1+T3 → `批次2` T2+T5 → `批次3` T4+T6+T7 →
   `批次4` T8+T9+T11 → `批次5` T10+T12（T13/T14 视余量）。
   每个批次先由**一个**“wire 负责人”落地协议/路由/客户端/审批工具的小块，
   再并行实现，避免多 agent 同时改 `web/src/api/docker.ts`、`routes_manifest.go`。
4. **验收不使用破坏性操作**：不 prune、不删卷/网络/镜像、不 stop 守护进程。
   守护进程停止/重启只做单元测试（假 runner）+ 维护窗口内的人工清单；
   Compose 更新镜像与仓库推送只用一次性项目/一次性 registry。
5. 参考界面只借**布局语法**（双栏编排、卡片墙、行式设置、9 个页内标签），
   不借 1Panel 品牌（企业版徽章、需求反馈、使用帮助、齿轮、头像、AI 助手浮标、
   编辑器悬浮条、`应用商店目录`），不复制其颜色/图标/文案。
6. saopanel 的 14 项安全增强（§6.3）列为**不可回退清单**；任何 UI 重构若删掉
   类型化确认、策略门、白名单、日志跟随、卸载回滚，视为回归，验收直接失败。

## 1. 输入、范围与优先级

### 1.1 现状判定（引自缺口报告）

| 维度 | 现状 | 本计划态度 |
|---|---|---|
| 安全 | 领先参考：类型化确认、v1 策略（disabled/allowlist/admin/terminal）、daemon.json 备份+重启+校验+回滚、卸载保留数据、清理守卫 | **保护，不回退** |
| 硬路径 | 容器/镜像/网络/卷/Compose 的读写全通，长任务有进度与取消 | 保持 |
| 呈现层 | 落后参考：目录/仓库页缺失、网络/卷元数据列缺失、编排无主从工作台、设置只有两张卡 | 本计划主体 |
| 监控 | 无“不打开单容器 stats 就能看到 CPU/内存”的位置 | T4 |
| 守护进程 | 已安装但未运行时，页面只会让你去 CLI | T1 |
| 私有仓库 | 每次推送重输凭据，无仓库记录 | T3 |

### 1.2 优先级定义（沿用缺口报告 §5）

- **P0**：阻断日常运维，没有变通。
- **P1**：每天都会碰到，变通手段是“去 CLI”。
- **P2**：每周碰到，或属于可发现性/诊断信息缺失。
- **P3**：打磨，不影响能力。

### 1.3 P0：无

缺口报告已论证 P0 为空，本计划**不发明 P0 任务**。若实施中发现某任务实际阻断
日常操作（例如 daemon 无法启动导致整页不可用），由 captain 在批次评审时升级并重排，
而不是在计划阶段预支。

### 1.4 P1 任务（3）

| 任务 | 缺口 | 为什么必须做 | 规模 |
|---|---|---|---|
| T1 守护进程 start/stop/restart | B1、设置页“服务状态”行、M11 | 已安装未运行是“Docker 挂了”的最常见状态；面板当前只能让你去敲 `systemctl` | M |
| T2 Compose 更新镜像/重建/备份/重启 | B5、B6、编排页 P7 行 | “新 tag 发布 → 更新栈”是最高频 Compose 任务；`Apply` 永远不 pull | M |
| T3 私有仓库（凭据 + 推送/拉取鉴权） | B4、R1–R2 | 私有 registry 主机上每次推送重输密码，且没有“这台机器用哪个仓库”的记录 | M |

### 1.5 P2 任务（9 + 2 可选）

| 任务 | 缺口 | 交付物一句话 | 规模 |
|---|---|---|---|
| T4 总览每容器 CPU/内存卡片墙 | B2、O5、O7 | 批量 stats 投影 + 卡片墙 + 过滤/刷新 | M |
| T5 线上镜像目录/搜索/创建容器 | B3、I1–I4 | 静态精选目录、本地搜索、拉取/建容器入口 | L（前端为主） |
| T6 网络 subnet/gateway/labels/created | B9、N1 | 协议 + 表格 4 列 | S–M |
| T7 存储卷 所属容器/创建时间/标签 | B10、B11、V1、V2 | 容器挂载扫描 + 3 列 + 匿名卷标识 | S–M |
| T8 批量选择/批量启停 | C10、L5、N5、V5、B14 | 勾选 + 批量条（仅非破坏动词） | M（纯 UI） |
| T9 创建容器：网络 + CPU/内存限额 | B13、C12、N3 | 关闭词表扩两个安全字段 + 表单 | M |
| T10 编排主从工作台/模板/.env/成员动作 | P1–P3、P5、P8、P10、B7、B8 | 双栏 + 模板 + `.env` + 成员终端/日志 | L |
| T11 本地镜像“使用镜像的容器”名称 | B12、L1 | 名字 chips 取代计数 | S |
| T12 导航/布局对齐 11 标签 + 设置行式表单 | S2、S5、O1、O2、B17 的一部分 | `tabs.ts`、页面拆分、设置行 | M–L |
| T13（可选）日志切割 log-opts | B16、T5 | daemon.json `log-opts` + 行式表单 | S |
| T14（可选）设置其余只读行 | T3、T6–T9、T10、T13 | compose 路径/ipv6/iptables/live-restore/cgroup 的**只读展示**或 CLI 指引 | S |

> 说明：缺口报告的 P2 列表里 **B12（镜像消费容器名）** 与 **B16（日志切割）** 分别落为
> T11、T13。T14 不新增 daemon.json 写入能力（那属于 P3），只把“当前值/去哪改”讲清楚，
> 避免设置页看起来比实际能做得多。

### 1.6 P3 与明确不做（不在本计划）

- Compose 内联日志跟随（B20）、节点选择器（B18）、安全扫描（B15）、
  容器 pause/unpause、运行中容器的网络 connect/disconnect、健康检查字段、
  从 Git/URL 构建、编号分页器（X3）、总览折叠（O3）、全 ID tooltip（C2）。
- 审计残留：D9（缺镜像报成缺容器）、D12（inspect 不投影端口）、D13（幂等键）、
  D14（零容器项目 up）、D16（卷 count 语义）、D19（已由 T9 部分关闭）。
  这些是“正确的小修”，但不是本计划的验收项；若顺手修，必须单独记证据。
- 破坏性批量：批量删除容器/网络/卷/镜像、Compose 批量删除。原因见 §2.5 与 T8。

### 1.7 保护清单：saopanel 的安全增强（不可回退）

以下 14 项来自缺口报告 §6.3，本计划的每个前端任务都必须把它们当验收项：

1. 访问策略表单：启用开关、`allow_all` 类型化确认、`allowed_containers` 白名单、
   “保存后需重启面板”（`DockerAccessSettings.vue`）。
2. v1 全路由策略：disabled→503、allowlist→403（含 logs/stats/inspect/terminal）、
   viewer→`admin_required`（`internal/api/nodes_docker_policy.go`）。
3. 主机供给：安装计划逐步输出 + 2s 轮询、安装时镜像转发、卸载保留数据/回滚指示
   （`DockerHostPanel.vue`、`DockerUninstallCard.vue`）。
4. daemon.json 镜像写入：备份、重启、`docker info` 校验、回滚、类型化“重启 Docker”门
   （`internal/agentcore/docker_host_mirror.go`）。
5. 容器日志：SSE 跟随、时间戳、暂停/恢复、缓冲上限+丢弃计数、`since` 游标重连、
   边界去重、下载（`docker-logs-follow.md`、`useContainerLogs.ts`）。
6. 容器终端：一次性 ticket、按容器范围、shell 选择（`ContainerTerminalModal.vue`）。
7. 容器 stats：CPU/内存/上限/PIDs/网络/块 IO + 采样时间（`ContainerStatsModal.vue`）。
8. inspect 的脱敏环境变量表。
9. 镜像全生命周期带进度/取消：异步 pull、`.tar.gz` 构建+轮询日志、归档 load、
   分片上传、tar 导出下载、tag、带凭据 push、悬空与构建缓存清理。
10. 四类清理（容器/卷/网络/构建缓存）均为类型化 `PRUNE`，白名单拒绝时内联解释。
11. Compose“仅保存”与“保存并启动”分离（参考只有一个保存）。
12. 引擎卡片的 `system df` 与**可回收**空间。
13. 移动端 720px：优先列、单列卡片、工具条换行、模态视口封顶。
14. 托管应用来源徽章 + 健康 + 重启次数。

**执行规则**：任何任务不得删除上述组件/路由/字段；重排 UI 时这些组件的 props/emit
可以变，但行为必须保留并在该任务的验收清单里逐条打勾；`web/scripts/style-a11y.test.mjs`
与 `web/scripts/docker-ui.test.mjs` 的相关断言必须继续通过（允许随重排更新选择器，
不允许删断言）。

### 1.8 参考界面只借布局，不借品牌

- **借**：9 个页内标签的信息架构、总览“资源概览 + 容器卡片墙”、编排双栏
  （左列表/右详情）、网络与卷的诊断列、设置的行式 label/value、批量条的位置。
- **不借（参考专用 chrome）**：`企业版`、`需求反馈`、`>>使用帮助`、齿轮“列表设置”、
  悬浮头像、`AI助手` 竖标、编辑器悬浮条 `S 中 ℃ ⊞`。
- **不借（1Panel 产品概念）**：`应用商店目录`（`/www/dk_project`）、把 `应用商店`/`网站`
  塞进 Docker 标签条、参考的绿色 `#20A53A` 主色。saopanel 的视觉契约由
  `web/src/tokens.ts` + `web/src/components/ui/**` 决定，新增样式只能用 token。
- 不复制 1Panel 的任何图片、图标、文案、类名；不在代码/文档里出现 1Panel 品牌字符串。

## 2. 全局约束（所有任务共享）

### 2.1 安全模型：新写路径必须四件套

任何新增的“会改变宿主机状态”的路由，必须同时具备：

1. **管理员 + CSRF**：面板侧走 `requireAdminSession`；BFF v1 写路由走 `o.adminOK`。
2. **策略门**：Docker 管理类走 `dockerEnabledGate`；主机供给类（install/mirror/uninstall/
   本计划的 service）按现有先例豁免 `docker.enabled`（Docker 未启用时正是要装/要启）。
3. **审批工具 + 风险类**：agent 侧 `runWrite(..., tool, ...)`；工具 id 进
   `internal/agentcore/api_approval_tools.go`，风险进 `toolRiskTable`
   （`internal/agentcore/api_approval.go`）。破坏性工具必须在
   `requireToolConfirm` 里有明确的 confirm 规则，不能落到“读 body 里随便一个字符串”。
4. **类型化确认**：破坏性动作的 confirm 词由**路由/目标**派生（容器名、卷名、网络名、
   项目名、固定短语），前端用 `UiTypedConfirm` 二次确认；confirm 在请求里原样转发，
   由 agent 再校验一次（面板不得自造第二套策略）。

补充规则：

- 新增字段必须进 `dockerctl.NormalizeManageRequest` 的**关闭词表**（`onlyEmpty`/
  `onlyEmptyExcept`），未知字段一律 422。
- 凭据类字段（registry 密码）只在面板进程内解密，跨进程只出现在 BFF→agent 的请求体里，
  不写日志、不回显、不进错误字符串。
- 所有新写路由要有审计事件（`audit.Emit`，仅元数据，无秘密）。
- 前端错误展示沿用 `describeDockerError`，403 必须解释白名单。

### 2.2 协议、路由与文件预算

- **关闭动作词表**：`pkg/protocol/docker*.go` 的 `DockerAction*` 常量是跨进程契约；
  新增动作必须同时改：协议常量 → `dockerctl.Timeout` → `normalize*` →
  `agentcore/docker_tool.go` 分派 → `agentcore/api_docker*.go` 路由 →
  `routes_manifest.go` → 面板 BFF 路由表 → `web/src/api/*.ts`。缺一环就是“路由存在但动作被拒”。
- **文件预算**（`internal/tools/lintarch` 400 行/文件、60 行/函数；
  `web/scripts/lint-web.mjs` .vue 400 行、script 200 行）：
  - `pkg/protocol/docker.go` **已 397 行**，不能再加字段；所有新协议类型必须落新文件
    （批次 0 先做切片，见 §4）。
  - `DockerComposeTab.vue` **已 399 行**、`DockerHostPanel.vue` **385 行**、
    `index.vue` **361 行**：加 UI 前必须先拆分，否则必然 lint 失败。
  - `web/src/api/docker.ts`（1520 行）不受 .vue 预算限制，但**同一批次只允许一个写者**（§2.3）。
- **前端组件纪律**：只能用 `web/src/components/ui/**`，不得直接 import Arco；
  不得写 `!important`；样式只用 token（间距/字号/圆角/颜色）。
- **路由命名**：agent v1 资源式（`/v1/...`），面板 `/api/v1/...` 代理；面板自有状态
  （仓库凭据）放 `/api/v1/docker/registries`，不伪造 agent 路由。

### 2.3 共享文件与“单写者”规则

以下文件是跨任务冲突点，**每个批次只能有一个任务写**：

| 文件 | 冲突原因 | 规则 |
|---|---|---|
| `internal/agentcore/routes_manifest.go` | 所有 agent 路由的审批/风险/描述表 | 批次 wire 步骤一次加完本批次所有行 |
| `internal/agentcore/docker_tool.go` | 动作分派 switch + stats 缓存 | 同上；批次内只一个任务改 |
| `internal/agentcore/api_approval_tools.go`、`api_approval.go` | 工具 id/风险/confirm 规则 | 批次 wire 步骤一次加完 |
| `pkg/protocol/docker*.go` | 类型契约 | 批次 0 切片后，每个任务只动“自己的文件” |
| `web/src/api/docker.ts` | 唯一客户端，源码级测试直接断言其内容 | 批次内单写者；其余任务用新客户端模块（`dockerStats.ts`、`dockerRegistries.ts`…） |
| `web/src/views/docker/index.vue`、`tabs.ts` | 标签/页面骨架 | 批次 5 的 T12 独占；之前任务只允许在 `tabs.ts` 追加一项 |
| `internal/dockerctl/normalize.go`、`normalize_host.go` | 关闭词表 | wire 步骤统一加 |

**批次 wire 步骤**（每个批次开工前，由 captain 或指定 wire 负责人单独完成并跑绿）：
把本批次所有任务的协议字段、路由常量、manifest 行、审批工具/风险、`dockerctl.Timeout`
分支、`web/src/api/*` 客户端函数、源码级测试骨架一次性落地。之后并行 agent 只写
“实现文件 + 页面组件 + 本任务的测试”。这是本计划能在 2–3 agent 并行下不互相踩文件的唯一方法。

### 2.4 测试分层（本仓库的真实测试面）

| 层 | 位置/命令 | 用途 |
|---|---|---|
| Go 单元 | `internal/dockerctl/*_test.go`、`internal/agentcore/*_test.go` | 归一化、argv、投影、缓存、假 runner |
| Go 路由 | `internal/agentcore/api_docker*_test.go` | 方法/工具/风险/confirm/错误码 |
| Go BFF | `internal/api/nodes_docker*_test.go`、`nodes_compose_test.go` | 转发路径、预算、超时、策略 |
| Web 源码契约 | `web/scripts/docker-ui.test.mjs` 等 | 路由字符串、confirm 词、字段名、标签数 |
| Web 样式/a11y | `web/scripts/style-a11y.test.mjs`、`ui-shell.test.mjs` | 组件库纪律、可访问性 |
| 静态 | `make lint-arch`、`cd web && pnpm lint`、`pnpm typecheck` | 预算与类型 |
| 全量 | `make test`、`cd web && node --test scripts/*.test.mjs` | 回归 |
| 真机 | `scripts/accept-p4-docker-engine.sh`（安全子集） | 真 Engine 的读写 |
| 人工 | 维护窗口清单 | 只覆盖自动化不能做的破坏性动作 |

注意：`docker-daily-acceptance.md` §5.1 记录过一条**过期**的 UI 断言
（inspect 环境变量），落地第一批次时先修测试基线，不要让红灯被当成新回归。

### 2.5 无破坏性验证（硬约束）

- 任何批次/agent **不得**执行：`docker prune`（任一类）、删除镜像/卷/网络、
  删除/停止他人容器、`systemctl stop/restart docker`、`docker compose down`、
  写 `/etc/docker/daemon.json`。
- 允许：`go test`、`go vet`、`pnpm typecheck/lint`、`node --test`、`make build`、
  只读的 `docker ps/inspect/info`。
- 一次性资源（本任务自建）的创建/删除必须在验收脚本里成对出现，并在证据文档里贴
  “清理前后一致”的清单（参照 `accept-p4-docker-engine.sh` 的 baseline/cleanup 段）。
- 守护进程的 stop/restart、Compose 更新镜像、registry 推送：只在**显式授权**的维护窗口
  人工执行，步骤写进 `docs/evidence/P10-manual.md`，不写进脚本默认路径。

### 2.6 文档与证据

每个批次结束产出：`docs/evidence/P10-<batch>-<task>.md`（命令、输出摘要、前后基线、
未覆盖项）。最终 `docs/evidence/P10-final-report.md` + `P10-acceptance.md`，
并在 `docs/plan/10-完成状态矩阵.md` 追加一行（如果该文件仍维护 Docker 行）。

## 3. 任务

任务总表（依赖与批次）：

| 任务 | 优先级 | 规模 | 依赖 | 批次 |
|---|---|---|---|---|
| T1 守护进程生命周期 | P1 | M | 批次0 | 1 |
| T3 私有仓库 | P1 | M | 批次0 | 1 |
| T2 Compose 更新镜像/重建/备份/重启 | P1 | M | 批次0 | 2 |
| T5 线上镜像目录 | P2 | L（前端） | 批次0 | 2 |
| T4 总览 CPU/内存卡片墙 | P2 | M | 批次0 | 3 |
| T6 网络元数据 | P2 | S–M | 批次0 | 3 |
| T7 存储卷元数据 | P2 | S–M | 批次0 | 3 |
| T8 批量选择/批量启停 | P2 | M | 批次0 | 4 |
| T9 创建容器网络/限额 | P2 | M | 批次0 | 4 |
| T11 本地镜像消费容器名 | P2 | S | 批次0 | 4 |
| T10 编排主从工作台/模板/.env/成员 | P2 | L | T2、批次0 | 5 |
| T12 导航/布局 + 设置行 | P2 | M–L | T1、T3、T4、T5 | 5 |
| T13 日志切割（可选） | P2 | S | T1 | 5（余量） |
| T14 设置只读行（可选） | P2 | S | T1、T12 | 5（余量） |

---

### T1 守护进程 start / stop / restart（P1）

**依赖 / 批次**：批次 0 → 本任务属批次 1；无其他任务依赖。


**目标**：在面板里把“已安装但未运行”的 Docker 服务启动起来，并能停止/重启；
状态、确认、审批、审计齐全；Docker 模块关闭时仍可用（与安装一致）。

**后端 / API / 协议**

| 层 | 文件 | 内容 |
|---|---|---|
| 协议 | `pkg/protocol/docker_host.go`（99 行，有余量） | `DockerActionHostService = "host.service"`；请求字段 `ServiceAction string`、`Confirm string`；结果 `DockerServiceResult{Action, Service, Init, PreviousRunning, Running, Verified, Output, At}`；`DockerHostStatus` 增 `ServiceManaged bool`、`ServiceState string`（running/stopped/unknown）、`CanControl bool`、`ServiceName string` |
| 归一化 | `internal/dockerctl/normalize_host.go` | `normalizeHostAction` 增 `host.service` 分支：只允许 `action ∈ {start,stop,restart}`，confirm 非空；`dockerctl.Timeout` 增分支（start 90s、stop 60s、restart 90s） |
| 执行 | 新 `internal/agentcore/docker_host_service.go` | `dockerInstaller.Service(ctx, action, confirm)`：root 检查 → `beginHostOp` → 固定 argv（systemd `systemctl <start|stop|restart> docker`、openrc `rc-service docker <...>`、sysv `service docker <...>`）→ 有界等待 socket（start/restart 30s，stop 期望消失）→ 返回结果。把 `docker_host_mirror.go:restartDocker` 的 argv 构造抽成 `dockerServiceArgv(init, action)` 共用（mirror 只改 3 行调用） |
| 分派 | `internal/agentcore/docker_tool.go` | 增 `DockerActionHostService` 分派（host 组，非 AI 工具，不进 `internal/modules/docker/tools.go`） |
| 路由 | 新 `internal/agentcore/api_docker_host_service.go` + `api_docker.go` 的 host switch + `routes_manifest.go` | `POST /v1/docker/host/service`，工具 `docker.host.service`，风险 **destructive** |
| 审批 | `internal/agentcore/api_approval_tools.go`、`api_approval.go` | 新工具常量 + `toolRiskTable` 行 + `requireToolConfirm` 分支：confirm 与 action 绑定（`START DOCKER` / `STOP DOCKER` / `RESTART DOCKER`），错词 422 |
| BFF | 新 `internal/api/nodes_docker_host_service.go` + `nodes_docker.go` 的 host write 表 | 方法限定 POST、body 4 MiB 上限、超时 120s、`docker.enabled` 豁免（显式注释理由）、admin、审计 |
| 关键事实 | 文档/提示文案 | **未开 `live-restore` 时，dockerd 停止会停止所有容器；重启后只有 `restart=always/unless-stopped` 的容器会回来**（Docker 文档：<https://docs.docker.com/engine/daemon/live-restore/>，“By default, when the Docker daemon terminates, it shuts down running containers”）。UI 必须写清楚，不能只说“重启服务” |

**前端文件**

- 新 `web/src/views/docker/components/DockerDaemonServiceCard.vue`：状态行（运行/停止/未知）、
  `启动` / `停止` / `重启` 按钮、类型化确认（`UiTypedConfirm`，目标词随动作变）、
  “将影响 N 个运行中容器”的提示、结果回显。
- `web/src/views/docker/components/DockerSettingsTab.vue`（65 行）：把服务卡放在最上，
  顺序为 服务状态 → 加速URL → 私有仓库入口 → 卸载；仍复用父组件的 host 快照。
- `web/src/views/docker/components/DockerHostPanel.vue`（385 行）：**不新增按钮**；把
  “已安装但守护进程没响应”的 `<code>systemctl enable --now docker</code>` 建议改成一句
  “到「设置 → 服务状态」启动 Docker” + 现有“重新检查”。改动控制在 ~6 行，避免撞 400 行预算。
- `web/src/api/docker.ts`：`hostService(action, confirm)`；`DockerHostStatus` 增 4 个字段。

**测试**

- `internal/agentcore/docker_host_service_test.go`（假 runner）：三种 init 的 argv 精确匹配；
  confirm 错词 422；非 root `docker_root_required`；并发第二个请求 409；socket 起不来时
  `Running=false` 但 `Output` 有内容；stop 后 socket 消失判定。
- `internal/api/nodes_docker_host_service_test.go`：非 admin 403；GET 405；body 重复 action；
  超时映射；模块 disabled 时仍转发。
- `web/scripts/docker-ui.test.mjs`：新增断言——路由字符串、`START DOCKER`/`STOP DOCKER`/
  `RESTART DOCKER` 三词、`hostService(` 调用、卡片出现在设置页。
- `internal/api/web_docker_contract_test.go`：追加 host/service 路由与字段（可选，若该文件仍维护 host 契约）。

**验收标准**

1. `docker.enabled: false` 时，设置页仍显示服务卡，`启动` 成功后 `/api/v1/docker/status` 变为 available。
2. 停止后页面进入 “daemon 不可用” 分支，且该分支能再次启动；不需要 CLI。
3. 重启/停止必须输入对应短语；错词不产生任何 systemctl 调用（假 runner 断言零调用）。
4. 运行中容器数 > 0 时，停止/重启确认框明确列出影响；文案包含 live-restore 事实。
5. 审计事件只有 action/结果/节点，无命令输出以外的敏感信息。
6. 非 root agent 返回 `docker_root_required`，UI 翻译为“agent 需要 root”。

**风险与回退**

- **风险**：停止守护进程会停掉所有容器（含面板自身若容器化）。回退：按钮默认不出现，
  需在“高级”展开；确认框要求输入短语；文档写明先在测试机验证。
- **风险**：非 systemd 发行版的 `service` 语义差异。回退：`ServiceManaged=false` 时不显示
  按钮，只显示 CLI 指引。
- **决策（可复议）**：三个动作共用一个工具/一条路由，风险统一为 destructive，start 也要
  输短语。理由：避免三套工具 id/三条风险行/三个路由测试；start 极少使用，多点一次确认
  可接受。若 UX 反馈强烈，再拆 `docker.host.start`（write）——这是纯增量，不破坏本设计。

**安全与审批**：admin + CSRF + approval(destructive) + confirm(action 绑定) + 审计；
不进入 AI 工具集（与 install 一致）。

**不做**：enable/disable（开机自启）、`live-restore` 开关、systemd unit 编辑、日志查看。

---

### T2 Compose 更新镜像 / 重建 / 备份 / 重启（P1）

**依赖 / 批次**：批次 0 → 本任务属批次 2；无前置任务（T10 依赖本任务）。


**目标**：补齐“新 tag 发布 → 更新栈”的日常路径；重建可预期；改动前可备份；
重启不清空容器。

**后端 / API / 协议**

| 层 | 文件 | 内容 |
|---|---|---|
| 协议 | `pkg/protocol/docker_compose.go`（51 行） | 动作 `compose.pull`、`compose.rebuild`、`compose.restart`、`compose.backup`；`DockerComposeSaveResult` 增 `Pulled bool`、`Recreated []string`；新 `DockerComposeBackup{Project, Path, Bytes, Files []string, At}` |
| 归一化 | `internal/dockerctl/normalize.go` 的 `normalizeComposeAction` | 四个新动作只允许 `project`（backup 无 confirm；rebuild 需要 confirm=project） |
| 超时 | `internal/dockerctl/errors.go:Timeout` | pull/rebuild 6m、restart 2m、backup 60s（与 `composeWriteTimeout=10m` 的 agent 上限兼容） |
| 执行 | 新 `internal/agentcore/docker_compose_actions.go` + `docker_compose.go` 复用 `run()` | `Pull`：`pull` 成功后 `up -d --remove-orphans`；pull 失败**不**执行 up。`Rebuild`：`up -d --force-recreate --remove-orphans`（可选先 pull）。`Restart`：`restart`。`Backup`：把项目目录（`compose.yaml` + `.env` + override 文件）复制到**该 agent 进程**的 `paths.Default().Backups()/docker-compose/<project>/<RFC3339>/`，总大小上限 8 MiB，路径由 agent 自己拼接，不接受外部路径 |
| 分派 | `internal/agentcore/docker_tool.go` | 四个 case |
| 路由 | `internal/agentcore/api_docker_compose.go` + `routes_manifest.go` | `POST /v1/compose/{project}/{pull|rebuild|restart|backup}`；工具：pull/restart/backup = `docker.compose`（write），rebuild = `docker.compose.rebuild`（destructive，confirm=project） |
| BFF | `internal/api/nodes_compose.go` | 路由表加四行 + 每路由预算（pull/rebuild 6m5s、restart 2m5s、backup 65s）；`backup` 不允许 query 注入路径 |

**前端文件**

- 新 `web/src/views/docker/components/ComposeActions.vue`：从 `DockerComposeTab.vue` 的
  actions 区抽出（**T2 必须先做这个抽取**，否则 399 行文件会爆预算），加
  `更新镜像` / `重建` / `重启` / `备份` 四个按钮；更新镜像与重建用
  `DockerConfirmModal` + `UiTypedConfirm`（输入项目名），说明“会拉取镜像/重建容器，
  卷与数据不动”；备份按钮成功后 toast 显示路径。
- `DockerComposeTab.vue`：只保留列表/详情骨架并把 actions 交给新组件（T10 会继续拆）。
- `web/src/api/docker.ts`：四个新函数 + 类型字段。

**测试**

- `internal/agentcore/docker_compose_actions_test.go`（假 runner）：pull 成功 → argv 序列
  `["pull"]` 然后 `["up","-d","--remove-orphans"]`；pull 失败 → 只调用一次且返回错误、
  up 不执行；rebuild argv 含 `--force-recreate`；restart argv；backup 只在
  `state/backups/docker-compose/<project>/` 下写文件、拒绝 `..`/绝对路径、>8 MiB 拒绝。
- `internal/api/nodes_compose_test.go`（扩展现有）：四条路由的 method/tool/预算/confirm。
- `internal/agentcore/api_docker_compose_approval_test.go`：rebuild 错 confirm 422；
  其余三个 write 不需 confirm。
- `web/scripts/docker-ui.test.mjs`：四个按钮、confirm 词、无 `docker compose` 字符串拼接。

**验收标准**

1. 对一个面板管理的项目点“更新镜像”，agent 先 `compose pull` 再 `up -d`；拉取失败时
   项目状态不变，错误里含失败的 image。
2. “重建”需要输入项目名；完成后容器被重建，命名卷数据保留（真机一次性项目验证）。
3. “备份”在 `state/backups/docker-compose/<project>/<时间>/` 生成 `compose.yaml`
   （如有 `.env` 一并），返回路径；重复点击生成新目录，不覆盖。
4. “重启”不删除容器；与“停止/启动”语义区分清楚。
5. 四条路由均受 `docker.enabled` + admin + approval 约束；无 compose 文件时返回 404/409
   且 UI 显示“先保存文件”。

**风险与回退**

- **风险**：`pull` 对 `image: local-only` 的服务必然失败。缓解：错误信息直接展示；
  UI 提示“本地镜像项目请用重建/应用”；不自动回退到 up。
- **风险**：rebuild 会重建全部服务（包括未变化的）。可接受（用户显式点）；确认框写明。
- **风险**：backup 目录包含 `.env` 秘密。缓解：目录 0750、文件 0600、只在面板 root 下；
  文档写明备份含秘密；不提供下载。
- **回退**：删除四个按钮即可；agent 新增动作可保留但无人调用（无破坏性副作用）。

**安全与审批**：pull/restart/backup=write；rebuild=destructive + confirm=project；
路径全部由 agent 生成；不执行用户提供的命令。

**不做**：`compose down` 保留文件（语义已由 remove/down 区分）、Compose 日志跟随、
服务级重建（只支持整项目）、镜像 tag 自动升级（只 pull 当前 tag）。

---

### T3 私有仓库管理（凭据 + 推送/拉取鉴权）（P1）

**依赖 / 批次**：批次 0 → 本任务属批次 1；无前置任务。


**目标**：记录“这台面板用哪些 registry”，密码只写不读；推送/拉取时自动注入凭据；
Docker Hub 内置行不可删；所有秘密在面板侧加密落盘，agent 不持久化任何凭据。

**后端 / API / 协议**

| 层 | 文件 | 内容 |
|---|---|---|
| 迁移 | 新 `migrations/0052_docker_registries.sql` | `docker_registries(id TEXT PK, url TEXT NOT NULL UNIQUE, name TEXT NOT NULL DEFAULT '', username TEXT NOT NULL DEFAULT '', secret_cipher TEXT NOT NULL DEFAULT '', is_builtin INTEGER NOT NULL DEFAULT 0, created_by TEXT, created_at TEXT, updated_at TEXT, last_used_at TEXT)`；`INSERT OR IGNORE` 内置 `docker.io` 行（`is_builtin=1`，无密码） |
| 存储 | 新 `internal/core/dockerregistry/{store.go,store_test.go}` | 仿 `internal/core/sshtargets`：AES-256-GCM，key `state/secrets/docker-registry.key`（0600、`O_EXCL`、只读一次），AAD 绑定 registry id；`View` 永不含 secret，只含 `has_password`；`Put/Get/Delete/List/Resolve(host)`；key 丢失且有密文 → 明确错误，不生成新 key |
| 路径 | `internal/paths/paths.go` | `DockerRegistryKey()`（不新增 slot，落在现有 `state/secrets`） |
| API | 新 `internal/api/docker_registries.go` + `router.go` 挂载 | `GET/POST /api/v1/docker/registries`、`PUT/DELETE /api/v1/docker/registries/{id}`；`requireAdminSession` + CSRF；内置行 `DELETE`→409、URL 不可改；密码字段空=不修改；审计只记 id/url/动作 |
| 拉取鉴权 | `pkg/protocol/docker_pull.go`、`internal/dockerctl/images_extra.go`、`internal/agentcore/docker_pull.go` | **现状只有 push 支持 `X-Registry-Auth`**（`RegistryAuth` + `rawDoWithAuth`，`images_extra.go:80-120`）；T3 给 `pull.start` 增加可选 `username/password`（仅当面板解析到匹配 registry 时），`PullWithProgress` 接受 `*RegistryAuth` 并在 `/images/create` 上带 `X-Registry-Auth`；`normalizePull` 允许这两个字段（当前丢字段会被 422） |
| 注入 | `internal/api/nodes_docker_pull.go`、`nodes_docker_push.go` | 按镜像 host 解析 registry（`docker.io`/`index.docker.io` 归一），解密后把 `username/password` 放进转发 body；push 允许浏览器只传 `registry_id`，面板填充凭据；解析失败/无匹配→不鉴权（公开镜像仍可拉）；`pkg/protocol` 中“凭据只用于 push”的注释同步改为“push 与带 registry 的 pull” |
| 校验 | `internal/dockerregistry` | URL 只允许 `host[:port]`（可选 `https://` 前缀），拒绝路径/查询/空格；`http://` 只允许显式写并以 warning 返回；长度上限；不允许 `docker.io` 重复行 |

> **不改 agent 持久化**：push 侧已有 per-call `username/password`
> （`DockerManageRequest` + `RegistryAuth`），T3 只改变“谁提供这组凭据”；
> pull 侧需要新增同样的可选凭据（见上表“拉取鉴权”行），但仍不落盘。
> agent 上没有任何 registry 配置文件或 `docker login` 状态。

**前端文件**

- 新 `web/src/api/dockerRegistries.ts`（不写 `docker.ts`，避开单写者冲突）。
- 新 `web/src/views/docker/components/DockerRegistriesTab.vue`：
  表格 `URL / 用户 / 仓库名 / 操作`；内置行无删除；`添加仓库` 按钮；
  空态解释“不配也能用 Docker Hub”。
- 新 `web/src/views/docker/components/RegistryEditorModal.vue`：新增/编辑；
  密码 `type=password` + `autocomplete=new-password`，占位“留空表示不修改”；
  保存后不回显；删除用 `UiTypedConfirm`（输入 registry host）。
- `web/src/views/docker/tabs.ts`（批次 0 已从 `index.vue` 抽出）：T3 追加 `{key:'registries', title:'仓库'}`。
- `web/src/views/docker/components/ImageRowMenu.vue`（推送表单）：增加“使用已保存仓库”
  下拉（列表来自 `dockerRegistries.ts`），选中后隐藏用户名/密码输入；保留“临时凭据”作为
  高级选项（兼容现行为）。

**测试**

- `internal/core/dockerregistry/store_test.go`：seal/open；错 key；AAD 换行失败；key 权限
  0600；空密码行；`Resolve` 的 host:port 匹配与 docker.io 归一。
- `internal/api/docker_registries_test.go`：viewer 403；CSRF 缺失 419/403；创建后响应无
  `password` 字段；重复 URL 409；内置删除 409；更新留空密码保持原值（用 Get 断言）。
- `internal/api/nodes_docker_push_test.go`（扩展现有）：浏览器只传 registry_id 时，转发 body
  含预期 username/password；响应与日志不含密码；无匹配时 body 无凭据。
- `internal/dockerctl/images_extra_test.go`：pull 带 `RegistryAuth` 时 `/images/create` 请求头
  为 base64 JSON `{username,password,serveraddress}`；不带时为无头；凭据不落日志。
- `web/scripts/docker-ui.test.mjs`：新增断言——仓库页存在、密码字段 `type="password"`、
  密码不回填（无 `v-model` 绑定到列表数据）、推送弹窗有仓库选择。
- `web/scripts/style-a11y.test.mjs`：新表格的 label/aria 通过。

**验收标准**

1. 新建 `registry.example.com:5000` + 用户/密码后，列表只显示 `has_password=true`；
   任何 API 响应都不含密码明文（测试断言字符串不出现）。
2. 推送时选该仓库，浏览器请求体不含密码；面板→agent 的 body 含凭据；
   审计事件不含密码。
3. 私有 registry 的镜像拉取无需在浏览器输入密码（面板按 host 注入）；公开镜像在无匹配
   registry 时仍可匿名拉取。
4. 删除需要输入 host；内置 `docker.io` 不能删除、URL 不能改，但可保存 Hub 凭据。
5. 重启面板后仓库与凭据仍可用（key 文件 + 密文）。
6. 删除 `state/secrets/docker-registry.key` 后，列表仍可读、`has_password` 显示为不可用，
   推送明确报“凭据不可解密”，不静默失败。
7. 备份恢复：只恢复 `saopanel.db` 不恢复 `state/secrets` 时，页面提示“凭据不可用”，
   而不是显示空密码。

**风险与回退**

- **风险**：密码进入 panic/日志。缓解：存储层只在 `Get` 返回；HTTP 层不记录 body
  （现有 handler 已不记录）；测试断言无泄漏。
- **风险**：host 解析错误导致把凭据发给错误 registry。缓解：只按精确 host（含端口）匹配；
  不做“默认兜底”，无匹配就不鉴权。
- **风险**：面板内存中的明文。接受（与现有 push 一致）；文档写明“面板进程被攻破即失守”，
  真正的边界是 admin + 主机权限。
- **回退**：删除 T3 页面与路由即可回到“每次推送手输凭据”；数据库表可保留（无副作用）。

**安全与审批**：admin + CSRF；写操作走面板本地审计（无 agent 审批，因为不改变宿主机）；
密码 write-only；内置行不可删。

**不做**：`docker login` 持久化到 `~/.docker/config.json`、仓库连通性测试（需要出网）、
镜像删除的 registry 侧清理、多用户共享/每用户仓库。

---

### T4 总览：每容器 CPU/内存卡片墙（P2）

**依赖 / 批次**：批次 0 → 本任务属批次 3；无前置任务（T12 的 KPI 依赖本任务）。


**目标**：不打开单容器 stats 就能看到“这台机器现在健康吗”；卡片墙 + 过滤 + 手动刷新；
不给 daemon 增加无界负载。

**后端 / API / 协议**

| 层 | 文件 | 内容 |
|---|---|---|
| 协议 | 新 `pkg/protocol/docker_stats.go` | `DockerStatsSample`（复用 `DockerStats` 字段）、`DockerStatsBatch{Samples []DockerStatsSample, ReadAt, Cached bool, Skipped []string, Errors []string}` |
| 采样 | 新 `internal/dockerctl/stats_batch.go` | `StatsBatch(ctx, ids []string)`: 上限 64 个 id、并发 4、单样本 3s、总 8s；失败样本记入 `Errors` 不整体失败；复用现有 `Stats` 解析 |
| 缓存 | `internal/agentcore/docker_tool.go` | 现有 60s 单容器缓存旁加**10s 批量缓存**（按 id 集合键）；容器 start/stop/restart/remove 后失效 |
| 路由 | 新 `internal/agentcore/api_docker_stats_batch.go` + `api_docker.go` switch + `routes_manifest.go` | `GET /v1/docker/stats?ids=a,b,c`（`ids` 逗号分隔，空=全部 running，上限 64），只读无审批 |
| BFF | 无需新文件 | 读代理 `agentReadKinds` 的 `docker` 已覆盖 `/v1/docker/*`；`dockerReadGate` 自动 admin+enabled |
| 顺带 | 现有 `DockerActionStats` 分支 | 支持 `refresh=1` 绕过 60s 缓存（D15），让单容器“刷新”不再假刷新 |

> 白名单说明：批量 stats 没有单一容器目标，allowlist 不适用（与列表读一致）。
> 文档写明：能看到列表就能看到聚合资源；这是既有可见性，不是新增泄露。

**前端文件**

- 新 `web/src/api/dockerStats.ts`（不写 `docker.ts`）。
- 新 `web/src/views/docker/components/DockerContainerCards.vue`：
  卡片 = 名称 + 状态点 + 镜像（截断）+ `CPU %` 条 + `内存 used/limit` 条 + 创建时间；
  6 列桌面 / 1 列 ≤720px；加载骨架；单项 `—`；点击卡片打开现有
  `ContainerStatsModal`/更多菜单；`刷新` 按钮与“每 15s 自动刷新，页面隐藏时暂停”。
- `DockerOverviewTab.vue`（267 行）：把 `DockerRecentContainers` 区替换为
  “容器列表”区（搜索 + 状态过滤 + 刷新 + 卡片墙）；KPI 卡片保留，存储卷/仓库计数
  在 T12 再改；`资源概览` 暂不做折叠（P3）。
- `DockerRecentContainers.vue`：保留为“最近容器”紧凑列表的兼容组件或删除（若删除，
  同步更新源码级测试）。
- 轮询实现放 `useOverviewStats.ts`：`document.visibilityState` 控制、卸载 abort、
  错误退避（15s→30s→60s），避免多个 tab 叠加。

**测试**

- `internal/dockerctl/stats_batch_test.go`：并发上限、单样本超时不影响其他、id 去重、
  64 上限 422、空 ids 取 running 列表。
- `internal/agentcore/api_docker_stats_batch_test.go`：`refresh` 穿透缓存；缓存命中
  `cached=true`；容器 stop 后缓存失效。
- `internal/api/nodes_docker_policy_test.go`：disabled 503、viewer 403、路径命中 `docker` kind。
- `web/scripts/docker-ui.test.mjs`：卡片墙存在、CPU/内存条、15s 轮询有 visibility 判断、
  空态、单容器错误显示 `—`。
- `web/scripts/style-a11y.test.mjs`：进度条 `role=progressbar`/aria 文本。

**验收标准**

1. 8 个运行容器：首屏 ≤2s 出卡片（批量一次请求），CPU/内存条有数值与上限。
2. 页面切到后台 1 分钟后回到前台，恢复轮询且不叠加定时器（测试断言 clearInterval）。
3. daemon 慢/单容器 stats 失败时，其他卡片仍渲染，失败卡显示 `—` 并可重试。
4. 批量请求最多 4 并发、总预算 8s，不出现 504；请求数量为 1（不是 N）。
5. 容器 stop/start 后 10s 内卡片状态与统计更新。
6. 容器数 >64 时，UI 只请求可见/前 64 并提示“仅显示前 64 个运行中容器”。

**风险与回退**

- **风险**：每 15s 对 daemon 的负载。缓解：只在总览标签可见时轮询；批量缓存 10s；
  超过 64 个截断；daemon 报错退避。
- **风险**：stats 阻塞导致总览卡住。缓解：批量路由独立预算 10s，UI 不阻塞其他区。
- **回退**：删卡片墙，恢复最近容器列表；后端批量路由保留但无调用。

**安全与审批**：只读、无审批；admin + enabled；不新增字段泄露（stats 已是现有投影）。

**不做**：历史曲线/时序库、告警阈值、GPU、每容器网络/IO 全量展示（详情弹窗已有）。

---

### T5 线上镜像目录 / 搜索 / 创建容器（P2）

**依赖 / 批次**：批次 0（`tabs.ts`）→ 本任务属批次 2；无前置任务；T12 依赖本任务（线上标签）。


**目标**：给“拉取”一个可浏览的面；从目录行直接拉取或创建容器；不伪造热度数据。

**数据源决策（重要）**

- **采用**：随面板发布的**静态精选目录**，`web/src/views/docker/catalog.ts`（约 60–80 条，
  字段 `name / description / source / official / tags[] / pull`），构建时进 bundle，
  离线可用、可审计、无出网依赖、无第三方条款。
- **不采用**：实时 Docker Hub 搜索（需要面板出网、受速率限制、返回未审图片、
  与“纯净安装/可离线”的产品前提冲突）。若产品后续坚持，另开 P3 任务并加
  `docker.catalog.remote` 开关与 allowlist，本文不预支。
- **不做假指标**：参考页的 `Start数` 不在静态目录里出现；用 `来源`（官方/常用/第三方）
  与 `说明` 取代。理由：没有遥测就不能声称“start 数”，不编造。

**后端 / API / 协议**：**无**（复用现有 `images/pull`、`containers` 创建路由）。
这是刻意的：目录是内容，不是新能力。

**前端文件**

- 新 `web/src/views/docker/catalog.ts`（纯数据；导出 `DOCKER_CATALOG`、`searchCatalog(q)`）。
- 新 `web/src/views/docker/components/DockerOnlineImagesTab.vue`：
  工具条 `搜索` + `来源` 过滤；表格 `镜像名 / 来源 / 说明 / 操作`；
  操作 = `创建容器`（打开 `DockerCreateEntry` 并预填镜像）/ `简介`（侧栏或 modal）/
  `拉取`（复用 `ImagePullModal` 或 `startDockerPull` 现有调用）；分页用
  `UiPagination` 或 `usePagedList` 的本地切片（目录只有 ~80 条）。
- `DockerCreateEntry.vue`：新增可选 prop `initialImage`（打开时预填），不改变现有表单语义。
- `DockerImagesTab.vue`：每行操作加 `创建容器`（同样预填）。
- `tabs.ts`：新增 `{key:'online-images', title:'线上镜像'}`，`images` 标题改 `本地镜像`
  （`tabs.ts` 在批次 0 已建好，T5 只追加）。
- `index.vue`：加一个 `<template #tab-online-images>`（约 8 行；T12 会重排）。

**测试**

- `web/scripts/docker-ui.test.mjs`：目录条目字段完整（无 `stars`/`start_count`）；
  创建入口预填镜像；拉取调用现有函数；搜索大小写不敏感；空结果有空态。
- `web/scripts/style-a11y.test.mjs`：表格与搜索框 label。
- 无 Go 测试（无后端改动）；`pnpm typecheck` 覆盖类型。

**验收标准**

1. 不联网也能浏览目录、搜索、拉取已知镜像（拉取本身当然需要网络）。
2. 从目录或本地镜像行点“创建容器”，表单镜像字段已填且可改；提交走现有 create 路由。
3. 目录不展示任何热度/评分/下载量数字；不出现“官方保证”类措辞（用“来源”描述）。
4. 条数、分页、无结果空态在 720px 与桌面都正常。
5. 标签数变为 9（T12 完成后总计 9 个 Docker 标签 + 2 个全局导航入口）。

**风险与回退**

- **风险**：目录过期/镜像不存在。缓解：条目只是预填文本，不承诺可用；拉取失败有现有错误流。
- **风险**：静态目录被当成“官方推荐”。缓解：文案明确“示例目录，可自行输入任意镜像”。
- **回退**：删 tab 与目录文件即可。

**安全与审批**：无新写路径；创建/拉取沿用现有策略与确认。

**不做**：Hub 实时搜索、评分/热度、镜像详情页、自动更新目录（要发版）。

---

### T6 网络详情：subnet/gateway/labels/created（P2）

**依赖 / 批次**：批次 0 → 本任务属批次 3；无前置任务。


**目标**：让网络表能诊断连通性；字段来自 daemon，不在前端猜。

**后端 / API / 协议**

| 层 | 文件 | 内容 |
|---|---|---|
| 协议 | 批次 0 把 `DockerNetwork`/`DockerNetworkList` 从 `docker.go` 移到新 `pkg/protocol/docker_network.go`；T6 在该文件加 `IPAM []DockerNetworkIPAM`（`Subnet, Gateway, IPRange`）、`Labels map[string]string`、`Created time.Time` | 保留现有字段与 JSON 名 |
| 投影 | `internal/dockerctl/networks.go` | raw 增 `IPAM.Config[]`、`Labels`、`Created`；解析 RFC3339；按 IPAM 顺序保留（IPv4 优先展示由 UI 做） |
| 路由 | 无新路由 | 同一 `GET /v1/networks` |
| 缓存 | `internal/dockerctl/cache.go` | create/remove 后已失效（D8 已修），T6 不改 |

**前端文件**

- `DockerNetworksTab.vue`（357 行）：桌面列改为
  `网络 / 设备(驱动·Scope) / ipv4 网络号 / ipv4 网关 / 标签 / 创建时间 / 连接容器 / 操作`；
  `scrollX` 重算；移动端优先列 = 网络/驱动/操作；标签截断 + `title`；
  多 subnet 显示第一个 + `+N`；创建时间用本地时区短格式（与镜像列一致）。
- `web/src/views/docker/format.ts`：新增 `subnetText(network)`、`labelsText(labels)`、
  `formatCreated(iso)`（若已有则复用）。

**测试**

- `internal/dockerctl/networks_test.go`（或现有 storage_test.go）：fixture 含 1 个 IPv4、
  1 个 IPv6、无 IPAM 的 `bridge`；断言 `Subnet/Gateway/Labels/Created`。
- `internal/api/nodes_docker_policy_test.go`：列表仍受 admin/enabled。
- `web/scripts/docker-ui.test.mjs`：四个新列标题存在；空标签显示 `—`；移动端不渲染 8 列。

**验收标准**

1. `bridge` 行显示 `172.17.0.0/16` / `172.17.0.1`，标签为空显示 `—`。
2. 自建网络显示创建时间与本地面板时区一致；标签超过 1 个时截断有 tooltip。
3. 多 subnet 网络显示 `+1` 且 title 列出全部。
4. 无 IPAM（如 `host`/`none`）不显示空列错位。
5. 720px 下表格横向滚动或优先列，不出现 8 列挤压。

**风险与回退**

- **风险**：不同 Docker 版本 `Created` 格式差异（RFC3339Nano）。缓解：解析失败留空，
  UI 显示 `—`；不因解析失败丢整行。
- **回退**：删三列，协议字段可保留（向后兼容，omitempty）。

**安全与审批**：只读。

**不做**：网络 inspect 详情页、connect/disconnect、非 bridge 创建、IPAM 编辑。

---

### T7 存储卷：所属容器 / 创建时间 / 标签 / 匿名标识（P2）

**依赖 / 批次**：批次 0 → 本任务属批次 3；无前置任务。


**目标**：删除前知道“谁在用”；匿名卷可辨认；时间与标签可见。

**后端 / API / 协议**

| 层 | 文件 | 内容 |
|---|---|---|
| 协议 | `pkg/protocol/docker_storage.go`（56 行） | `DockerVolume` 增 `UsedBy []string`、`Anonymous bool`（`CreatedAt/Labels` 已有，只需渲染） |
| 扫描 | `internal/dockerctl/containers.go` 的 `dockerListContainer` | 增 `Mounts`（Docker `/containers/json` 自带），**不**进公共容器投影；`internal/dockerctl/storage.go` 的 `ListVolumesPage` 先取一次 `ListContainers(all=true)` 建 `volume → []container` 映射；命名卷挂载 `Mounts[].Name` 匹配 |
| 匿名 | `internal/dockerctl/storage.go` | `Anonymous = label["com.docker.volume.anonymous"] 存在 || name 匹配 64 hex` |
| 缓存 | 复用容器缓存 TTL；卷 create/remove 后失效 | 不新增缓存层 |

**前端文件**

- `DockerVolumesTab.vue`（334 行）：桌面列
  `存储卷 / 挂载点 / 所属容器 / 设备 / 创建时间 / 标签 / 操作`；
  64 hex 名称 `overflow-wrap:anywhere` + `匿名` 标签；`UsedBy` 用 chips（最多 3 + `+N`）；
  移动端优先列 = 存储卷/所属容器/操作。
- `format.ts`：`isAnonymousVolume(v)`、`volumeUsedByText(v)`。

**测试**

- `internal/dockerctl/storage_test.go`：两个容器挂同一卷 → `UsedBy` 两个名字且排序；
  匿名卷判定；无使用者空数组。
- `web/scripts/docker-ui.test.mjs`：列标题；匿名标签；chips 截断。

**验收标准**

1. 命名卷显示使用它的容器名（多个时 chips + `+N`）；未使用显示 `—`。
2. 匿名卷显示哈希 + `匿名` 标签，不再只是“一长串”。
3. 创建时间与标签正确；标签为空显示 `—`。
4. 删除确认框仍要求输入卷名，并额外显示“正在被 N 个容器使用”。
5. 容器列表为空时不额外报错，卷仍显示、`UsedBy` 为空。

**风险与回退**

- **风险**：`/containers/json` 的 `Mounts` 在极老版本缺失。缓解：缺失时 `UsedBy` 为空 +
  提示“无法解析归属”，不报错。
- **风险**：容器与卷列表两次调用之间的不一致。接受；不保证强一致。
- **回退**：删三列与扫描，协议字段 omitempty 保留。

**安全与审批**：只读；删除路径不变（类型化确认）。

**不做**：浏览卷内容、卷备份、卷大小、unused 卷高亮（清理入口已有）。

---

### T8 批量选择 / 批量启停（P2）

**依赖 / 批次**：批次 0 → 本任务属批次 4；无前置任务。


**目标**：多选后一次启动/停止/重启；**不**提供批量破坏性操作（安全增强不回退）。

**范围决策**

- 做：容器列表的多选 + `启动 / 停止 / 重启 / 清除选择`；操作逐条调用现有
  `POST /v1/containers/{id}/{action}`（**不新增批量路由**，保持每条都可审批、可审计、
  可白名单拒绝）。
- 不做：批量删除容器/镜像/网络/卷、Compose 批量删除。原因：这些动作的 confirm 是
  **每个对象的名称**，批量要么伪造一个“批量 token”（降低安全性），要么弹 N 次输入
  （体验并不比逐条好）。参考页的 `批量删除` 因此列为 reference-only。

**后端 / API / 协议**：无。

**前端文件**

- `ContainerTable.vue`（252 行）：通过 `UiTable` 转发 Arco 的 `row-selection`
  （`UiTable` 无自有 props，直接透传）；或加一列 checkbox（若 row-selection 与现有
  fixed 列冲突）。选择键 = 容器 id。
- 新 `web/src/views/docker/components/DockerBulkBar.vue`：
  `已选 N 个` + 三个动作 + `清除`；`role="region"` + `aria-live="polite"`；
  720px 下换行；动作进行中禁用并显示 `x/N` 进度。
- `DockerContainersTab.vue`：持有 `selected: Set<string>`；筛选/刷新后剔除不存在的 id；
  操作结束清空选择；逐条错误聚合为一条摘要 + 详情列表（不吞 403）。
- `usePagedList.ts`：无需改；若“加载更多”后选择保留，需在 tab 层处理。

**并发与错误**

- 顺序执行（并发 1）最稳：N 个容器、每个 25s 预算；UI 显示进度。
- 单条失败不终止其余；结束 toast：`成功 x，失败 y`，展开显示每条错误（含 allowlist 403 解释）。
- 运行中容器点“启动”直接跳过并计入“已跳过”，不发请求（避免无意义 409）。

**测试**

- `web/scripts/docker-ui.test.mjs`：选择列/批量条存在；批量只调用
  `runContainerAction`（断言不出现 `/containers/batch` 之类路径）；清空逻辑；
  `已选` 文案；720px 布局断言。
- `web/scripts/style-a11y.test.mjs`：checkbox 有可访问名称、批量条 aria-live。

**验收标准**

1. 勾选 3 个已停止容器 → 启动 → 3 条 `start` 请求，全部成功，选择清空，计数刷新。
2. 其中 1 个不在白名单 → 该条 403，其余成功，摘要显示 1 失败并给出白名单原因。
3. 全选当页（50 条）不产生 50 个并发请求；进度可见；可取消“剩余未开始”的（UI 停止派发）。
4. 切换筛选/搜索后，已选但不在结果中的 id 被剔除。
5. 不存在批量破坏性按钮（源码级断言）。

**风险与回退**

- **风险**：50 条顺序操作耗时长。缓解：只对当页选择；显示进度；允许中途停止派发。
- **回退**：删选择列与批量条，回到逐行操作。

**安全与审批**：复用现有写路径与审批；不新增“一次审批多目标”的漏洞。

**不做**：跨页选择、批量破坏、后台任务化批量操作。

---

### T9 创建容器：网络 + CPU/内存限额（P2）

**依赖 / 批次**：批次 0 → 本任务属批次 4；建议在 T6 之后（网络列表可见），非硬依赖。


**目标**：创建时能选一个已存在的用户网络，能设内存/CPU 上限；仍是关闭词表，
不能表达 privileged/host 网络/任意 HostConfig。

**后端 / API / 协议**

| 层 | 文件 | 内容 |
|---|---|---|
| 协议 | 批次 0 把 `DockerCreateSpec` 从 `docker.go` 移到新 `pkg/protocol/docker_create.go`；T9 增 `Network string`、`MemoryBytes int64`、`NanoCPUs int64`；`DockerContainerDetail` 增 `MemoryLimit int64`、`NanoCPUs int64`（供 inspect 验收） | 字段 omitempty/0=不限制 |
| 归一化 | `internal/dockerctl/normalize.go` / 新 `normalize_create.go` 分支 | 网络名 `NormalizeStorageName`；拒绝 `host`、`none`；`MemoryBytes ∈ {0} ∪ [6MiB, 1TiB]`；`NanoCPUs ∈ {0} ∪ [1e7, 64e9]`（0.01–64 CPU）；两者只能同时为 0 或同时给出（避免半配置） |
| 存在性 | `internal/agentcore/api_docker_create.go`（或 dockerctl `NetworkByName`） | 创建前用 daemon 网络列表校验网络存在且 driver=bridge/overlay 且非 `host`；不存在 422 `docker_network_not_found`（新错误码或复用 `docker_request_invalid` + 明确消息） |
| 创建体 | `internal/dockerctl/user_create.go`、`containers_create.go` | `HostConfig.Memory`、`HostConfig.NanoCpus`、`HostConfig.NetworkMode=<name>` + `NetworkingConfig.EndpointsConfig{<name>: {}}`；沿用启动失败回滚 |
| 路由 | 无新路由 | 现有 `POST /v1/containers`；BFF 不变 |
| 投影 | `internal/dockerctl/containers.go:projectInspect` | 从 `HostConfig` 读 `Memory`/`NanoCpus` 填入 detail（只读展示） |

**前端文件**

- `DockerCreateEntry.vue`（当前约 200 行）：新增
  - `网络` 下拉（`listDockerNetworks()`，排除 host/none/bridge？保留 bridge 作为默认项；
    空 = 默认 bridge）；刷新按钮；失败不影响其他字段。
  - `内存上限 (MiB)` 数字输入（空/0=不限制）+ `CPU 上限 (核)`（步进 0.1，0=不限制）。
  - 额外说明：“内存超限会被 OOM kill；限额只影响新容器，不能修改已存在容器”。
  - 客户端校验与服务端一致；提交 body 用字节与 NanoCPUs。
- `ContainerInspectModal.vue`：显示内存/CPU 限额（只读）。
- `DockerContainersTab.vue`：创建按钮不变（T8 拥有该文件，批次内协调一行改动）。

**测试**

- `internal/dockerctl/normalize_create_test.go`：边界（5MiB 拒绝、6MiB 通过、1TiB+1 拒绝、
  NanoCPUs 1e7 通过、0.01 核、`host` 拒绝、不存在的网络 422、半配置拒绝）。
- `internal/dockerctl/containers_create_test.go`：body JSON 断言
  `HostConfig.Memory/NanoCpus/NetworkMode` + `NetworkingConfig.EndpointsConfig`。
- `internal/agentcore/api_docker_create_test.go`：网络不存在 422；成功 201；回滚路径不变。
- `web/scripts/docker-ui.test.mjs`：字段存在、单位换算（MiB→bytes、核→NanoCPUs）、
  “不限制”不发送字段、网络列表失败时表单仍可提交（默认网络）。

**验收标准**

1. 选择自建网络 + 256MiB + 0.5 核创建 → `docker inspect` 显示 `Memory=268435456`、
   `NanoCpus=500000000`、网络为该网络；inspect 弹窗显示一致。
2. 不填限额 → body 无 memory/nanocpus 字段（不是 0 覆盖）。
3. 选 `host` 被服务端拒绝并说明原因；UI 不提供 host/none 选项。
4. 网络在打开表单后被删除 → 提交返回 422，错误可读，表单不清空。
5. 启动失败仍回滚，不留下占名容器。

**风险与回退**

- **风险**：限额过低导致 OOM。缓解：文案 + 默认不限制 + 最小 6MiB。
- **风险**：网络存在性校验与创建之间的竞态。接受：daemon 会报错，映射为 422/409。
- **风险**：`NetworkMode` 与 `EndpointsConfig` 同时设置的兼容性。测试覆盖；若旧 API 不认，
  只发 `EndpointsConfig`（保留 `NetworkMode` 作为 fallback 注释）。
- **回退**：删表单字段；协议字段 omitempty 保留。

**安全与审批**：创建=write（现有 `docker.container`）；拒绝 host/none/privileged；
白名单仍适用于容器名。

**不做**：修改运行中容器限额、健康检查、端口范围、capabilities、pause/unpause。

---

### T10 编排：主从工作台 / 模板 / `.env` / 成员动作（P2）

**依赖 / 批次**：T2（`ComposeActions.vue` 与 compose 动作）、批次 0 → 本任务属批次 5；T12 依赖本任务的双栏布局。


**目标**：把 399 行的单列卡片页变成参考式的“左项目列表 + 右详情”；
详情里有成员表（带端口与终端/日志）、内联日志区、配置文件与 `.env` 编辑；
提供模板；不丢 saopanel 的“仅保存/保存并启动”区分。

**结构拆分（先拆后加，否则必超预算）**

| 新文件 | 职责 |
|---|---|
| `ComposeMasterList.vue` | 搜索、`新建项目`、`编排模板`、项目行（状态点、名称、x/y、选中态）、空态 |
| `ComposeDetail.vue` | 详情骨架：头部（名称、创建时间、服务数、运行比）、actions 插槽、成员表、日志区、文件区 |
| `ComposeMemberTable.vue` | 成员行：状态、服务、名称、短 ID、端口 pills、`终端`/`日志` 按钮 |
| `ComposeLogPane.vue` | 内联深色日志块（快照 + tail 选择 + 刷新 + 打开完整日志），不跟随 |
| `ComposeFileEditor.vue` | 行号编辑器 + `配置文件 / .env` 两个 tab + `保存`/`保存并启动` |
| `ComposeActions.vue` | T2 已建，T10 复用并补 `重启/备份` |
| `composeTemplates.ts` | 静态模板（nginx + php、node、postgres、redis 等 5–6 个），字段 `{id, name, description, yaml}` |

`DockerComposeTab.vue` 变成 ~80 行外壳：加载列表、选中项目、把事件接到子组件。
选中项目持久化到 `localStorage`（仅名字），失效则回退第一个。

**后端 / API / 协议**

| 层 | 文件 | 内容 |
|---|---|---|
| 协议 | `pkg/protocol/docker_compose.go` | `DockerComposeContainer` 增 `Ports []DockerPort`、`Health string`；`DockerComposeProject` 增 `Created int64`（成员最早创建时间）；`DockerComposeFile` 增 `Env string`、`EnvPath string`、`EnvBytes int` |
| 投影 | `internal/dockerctl/compose.go:groupCompose` | 从容器投影带出 ports/health/created |
| `.env` 保存 | `internal/agentcore/docker_compose.go` / 新 `docker_compose_env.go` | `Save` 增 `env` 参数：上限 64 KiB、UTF-8、无 NUL、逐行 `KEY=VALUE`/注释/空行；写入项目目录 `.env`（0600），与 `compose.yaml` 同目录；先写临时文件再 rename；保留旧文件到 `.env.bak`（同目录，0600，仅一份） |
| 路由 | `internal/agentcore/api_docker_compose.go` | `PUT /v1/compose/{project}` body 增可选 `env`（保持 `{yaml, up}` 兼容）；`GET .../file` 返回 env |
| 调用点 | `internal/agentcore/docker_tool.go`（compose.save 分支）、`internal/modules/docker/compose.go`（`saveCompose`） | `Save` 签名变化必须同步这两个调用点；否则 legacy 模块路由编译失败 |
| BFF | `internal/api/nodes_compose.go` | **不改**：写 body 已是 `readAgentWriteBody` 的 4 MiB 上限（`nodes_compose.go`），足够 yaml+env；128KiB 是 agent 侧单文件上限（`composeFileLimit`），保持不变，env 另有 64KiB 上限 |
| 工具/风险 | 不变（仍 `docker.compose` write） | `.env` 可能含秘密：不记录 body，不返回给非 admin（路由已 admin） |

**模板**：纯前端；`保存` 时仍走服务端 `validateComposeFile`，所以模板不能表达被拒配置；
不提供“一键安装应用”（那是 appstore 的职责）。

**成员动作**：复用 `ContainerTerminalModal.vue`（ticket 路由）与 `ContainerLogsModal.vue`
（`getContainerLogs` / SSE）；成员 id 来自投影。

**不做**：`跳转目录`（文件模块没有 `?path=` 深链；T12 只在设置里提供“复制路径”），
项目备注（P5，需要新持久化字段）、批量删除、内联日志跟随。

**测试**

- `internal/agentcore/docker_compose_test.go`（扩展现有）：`env` 写入位置/权限、
  非法行拒绝、64KiB 上限、旧 `.env.bak` 只保留一份、`GET file` 回读 env。
- `internal/dockerctl/compose_test.go`：成员 ports/created 投影。
- `internal/api/nodes_compose_test.go`：body 上限、env 透传、`up=false` 仍只保存。
- `web/scripts/docker-ui.test.mjs`：master/detail 两栏存在、模板入口、`.env` tab、
  成员 `终端`/`日志` 按钮、仅保存文案不变、`DockerComposeTab.vue` ≤400 行（可断言拆分文件存在）。
- `web/scripts/style-a11y.test.mjs`：两栏在 720px 折叠为“列表→详情”返回按钮；
  文件编辑器 tab 可键盘操作。

**验收标准**

1. 8 个项目：左侧一屏可见（滚动列表），选中项目右侧显示详情；刷新后保留上次选中。
2. 成员表显示短 ID、端口（如 `127.0.0.1:7863→7863/tcp`）、`终端`/`日志` 可直接打开。
3. `配置文件` 与 `.env` 分别编辑；保存后 `GET file` 回读一致；`.env` 权限 0600；
   “仅保存”不启动，“保存并启动”才 `up`。
4. 模板选择后编辑器预填，保存仍受 `validateComposeFile` 约束（越权模板被拒）。
5. 内联日志区显示最近 N 行，可刷新；完整跟随仍在日志弹窗（saopanel 增强不回退）。
6. 项目无容器但文件存在时仍显示（现有 `stored()` 行为），成员区显示空态。

**风险与回退**

- **风险**：拆分期间 UI 回归（选中态、保存流程）。缓解：先纯搬迁（不改行为）+ 测试绿，
  再加功能；两笔提交。
- **风险**：`.env` 含秘密被备份/日志带出。缓解：0600、不记录、不进错误；备份目录 0750。
- **风险**：模板被当成“官方应用”。文案明确“示例片段”。
- **回退**：保留 `DockerComposeTab.vue` 旧单列实现一个版本（feature flag 或直接回滚文件），
  数据层（env）不依赖 UI 结构。

**安全与审批**：保存仍是 write；`.env` 与 yaml 同一校验入口；路径由 agent 生成；
不执行模板里的命令（只写文件）。

---

### T11 本地镜像：使用镜像的容器名（P2）

**依赖 / 批次**：批次 0 → 本任务属批次 4；无前置任务。


**目标**：删除镜像前知道“哪些容器在用”，用名字而不是计数。

**后端 / API / 协议**

| 层 | 文件 | 内容 |
|---|---|---|
| 协议 | `pkg/protocol/docker_images.go`（83 行） | `DockerImage` 增 `UsedBy []string`（保留 `Containers int` 兼容） |
| 投影 | `internal/dockerctl/images.go` | 列表已取容器；按 `ImageID` 或 `Image` 匹配容器，收集名字（上限 20，排序）；`Containers` 继续填数量 |
| 路由 | 无 | 同一 `GET /v1/images` |

**前端文件**

- `DockerImagesTab.vue`（310 行）：“容器”列改为名字 chips（最多 3 + `+N`），空为 `—`；
  `<none>` 悬空行保持；删除确认框追加“被 N 个容器使用”。
- `web/src/api/docker.ts`：`DockerImage` 加 `used_by?: string[]`（批次 wire 步骤统一加）。

**测试**

- `internal/dockerctl/images_extra_test.go` / 新 `images_usedby_test.go`：按 ImageID 匹配、
  多容器排序、悬空镜像空列表、上限截断。
- `web/scripts/docker-ui.test.mjs`：chips、`+N`、空值 `—`。

**验收标准**

1. 一个镜像被 2 个容器使用 → 显示 2 个名字（不是 `2`）。
2. 删除该镜像被 daemon 拒绝时，错误可读，确认框已提前告知使用中。
3. 悬空 `<none>` 行 `UsedBy` 为空且仍可删除。
4. 容器名过长截断有 title。

**风险与回退**：镜像列表与容器列表两次调用不一致（接受）；回退删列。

**安全与审批**：只读。

**不做**：镜像层/漏洞扫描、跨节点镜像。

---

### T12 导航 / 布局对齐 11 标签 + 设置行式表单（P2）

**依赖 / 批次**：T1（服务状态行）、T3（仓库标签）、T4（卡片/KPI）、T5（线上标签）、T10（编排双栏）→ 本任务属批次 5。


**目标**：把 Docker 页从“7 个标签 + 一张长页”变成参考式的 9 个页内标签，
并让设置页是行式 label/value；同时**不**复制参考的跨模块混合标签条。

**11 标签映射（参考 → saopanel）**

| # | 参考标签 | saopanel 落点 | 说明 |
|---|---|---|---|
| 1 | `应用商店` | 全局侧边导航 `/appstore` | 不是 Docker 页内标签；参考把它塞进 strip 是信息架构缺陷 |
| 2 | `总览` | `?tab=overview` | 保留 |
| 3 | `网站` | 全局侧边导航 `/site` | 同上 |
| 4 | `容器` | `?tab=containers` | 保留 |
| 5 | `线上镜像` | `?tab=online-images` | T5 新增 |
| 6 | `本地镜像` | `?tab=images`（标题改“本地镜像”） | 与线上分离 |
| 7 | `容器编排` | `?tab=compose` | T10 改双栏 |
| 8 | `网络` | `?tab=networks` | |
| 9 | `存储卷` | `?tab=volumes` | |
| 10 | `仓库` | `?tab=registries` | T3 新增 |
| 11 | `设置` | `?tab=settings` | 行式 |

结论：**页内 9 个 + 全局 2 个 = 11 个入口**；不把全局导航复制进 Docker strip。
若评审坚持“页内 11”，则把 `应用商店/网站` 做成右侧外链按钮（不是 tab），
仍需避免与全局导航重复——默认不做。

**页面拆分**

| 文件 | 职责 |
|---|---|
| `web/src/views/docker/tabs.ts` | `DockerTab[]`（key/title/badge key）；批次 0 创建，T3/T5/T12 追加 |
| 新 `DockerPageGate.vue` | `!enabled` / `!available` / 非 admin 三种门 + 安装/设置入口（从 `index.vue` 搬出） |
| 新 `DockerTabPanels.vue` | 9 个 `<template #tab-*>` 的挂载点与事件接线 |
| `index.vue`（目标 ≤220 行） | 只留状态读取、标签、门、访问设置弹窗 |

**设置行（`SettingsRow`/`UiDescriptions` 语法）**

| 行 | 控件 | 本计划 |
|---|---|---|
| 服务状态 | 状态文本 + 启动/停止/重启 | T1 |
| 加速URL | 输入 + 设置 | 现有 `DockerMirrorSettings`，改为行内 |
| 私有仓库 | 文本 + “管理仓库” | 跳 `?tab=registries`（T3） |
| 日志切割 | 开关 + 大小/份数 | T13（可选） |
| docker compose 路径 | 只读值 | T14（只读，CLI 指引） |
| ipv6 / iptables / live_restore / cgroup | 只读值 + CLI 指引 | T14（只读） |
| 配置文件 | 路径 + `复制` | 复制到剪贴板；不做文件管理器深链 |
| Docker代理 | 现有表单的一部分 | 保持 |
| 卸载Docker | 现有卡片 | 保持，最后一行 |

**概览 KPI 调整（T12 内）**：卡片改为参考的 6 类
`容器 / 编排 / 镜像 / 网络 / 存储卷 / 仓库`，附每类占用（来自 `DockerEngineInfo.SystemDF`）；
保留“运行中/已停止”作为容器卡的副标题。存储卷数来自 `engine.volumes`，仓库数来自
`dockerRegistries.ts` 的列表长度（失败显示 `—`）。不新增后端字段。

**前端文件与样式**

- 标签条：继续用 `UiPageTabs`（已有横向滚动、方向键、roving tabindex）；
  active 样式由 `components/ui` 决定，不在 Docker 页写绿色下划线。
- 保留徽章（saopanel extra），badge 数据源随标签调整。
- `PageHeader`：保留（saopanel shell），`compact`；不复制参考的“无标题”。
- 720px：标签条横向滚动；双栏编排折叠；设置行 label 上、value 下。

**测试**

- `web/scripts/docker-ui.test.mjs`：9 个标签 key/标题、URL `?tab=` 合法性、
  badge 来源、`DockerTabPanels` 渲染全部面板、设置行标签文本、无 1Panel 品牌字符串
  （断言 `企业版`/`需求反馈`/`AI助手`/`1ms.run` 不出现）。
- `web/scripts/ui-shell.test.mjs`：页面标题与导航不变。
- `web/scripts/style-a11y.test.mjs`：9 个 tab 的 tablist 语义、设置行 label 关联。
- `cd web && pnpm lint`：`index.vue`/新组件均在预算内。

**验收标准**

1. 9 个页内标签全部可达，URL 可分享/刷新保持；未知 `?tab=` 回退 `overview`。
2. 非 admin、disabled、unavailable 三种门正确，且 disabled 时仍能进设置/安装（现有行为）。
3. 设置页每行一个动作，表单不再是一张“大卡套两张卡”；服务状态行可用。
4. 概览 6 张卡片的数字与各标签列表 total 一致；仓库数在 registry 读失败时为 `—`。
5. 720px 下标签条可横向滚动、编排双栏变单栏、设置行换行，无横向溢出。
6. 源码中不出现 1Panel 品牌/参考 chrome 字符串；样式只用 token。

**风险与回退**

- **风险**：拆分导致事件/刷新链路断裂（`changed`/`network-count`/`mirrors-saved`）。
  缓解：先搬迁不改逻辑 + 测试；每个 emit 有对应测试断言。
- **风险**：KPI 语义变化让老用户困惑。缓解：副标题解释；保留运行中/已停止。
- **回退**：`tabs.ts` 可退回 7 项；拆分组件可短期并存（feature flag 不做，直接文件回滚）。

**安全与审批**：纯展示；不改变任何策略门。

**不做**：复制参考的跨模块标签条、绿色主色、齿轮列表设置、页面无标题、帮助/反馈入口。

---

### T13（可选）日志切割 log-opts（P2）

**依赖 / 批次**：T1（设置行与重启门）→ 批次 5 余量；可选，不阻塞收口。


**目标**：给容器日志一个磁盘上限，避免忙主机被 json-file 撑爆。

- 协议：`pkg/protocol/docker_host.go` 的 `DockerMirrorConfig` 增
  `LogMaxSize string`（`^[1-9][0-9]*[kmg]$`，1m–1g）、`LogMaxFile string`（`^[1-9][0-9]?$`，1–50）；
  `DockerManageRequest` 增同名字段（只随 `host_mirror` 走）。
- 归一化：`internal/dockerctl/normalize_host.go` 的 `canonicalMirrorFields` 与
  `NormalizeMirrorConfig` 校验并写回规范值；空值表示删除 log-opts。
- 合并：`internal/dockerctl/host_config.go` 的 `MergeDaemonConfig` 写
  `log-driver=json-file` + `log-opts.max-size/max-file`；空值删除 key。
- 执行：复用 `ApplyMirror`（备份/重启/校验/回滚）；agent `docker_host_mirror.go` 的
  `mirrorConfigOf` 需带出两个新字段。
- 前端：`DockerMirrorSettings.vue` 加“日志切割”行（开关 + 两个输入），
  文案必须写“**只对新创建的容器生效**，已有容器要重建才生效”。
- 测试：`host_config_test.go` 合并/校验（非法单位、0、>1g、51 份拒绝）；
  `docker_host_mirror_test.go` 回滚；web 契约断言字段名。
- 验收：写入后 `docker info --format '{{.LoggingDriver}}'` 为 `json-file`；新建容器
  `docker inspect` 显示 `LogConfig.MaxSize`；旧容器不变（事实写入验收）。
- 风险：改 daemon.json 要重启 Docker（会停容器）→ 复用现有类型化“重启 Docker”门；
  用户在维护窗口操作。

### T14（可选）设置其余只读行（P2）

**依赖 / 批次**：T1、T12 → 批次 5 余量；可选，不阻塞收口。


- 只读展示两类值，来源必须分开写清楚：
  - `docker info`：`CgroupDriver`/`CgroupVersion`、`LiveRestoreEnabled`、`LoggingDriver`
    （当前 `internal/dockerctl/info.go` 的 raw 结构未解析这些键，T14 只加只读字段）。
  - `/etc/docker/daemon.json`：`ipv6`、`iptables`、`default-address-pools` 等
    （当前 `dockerctl.ParseDaemonConfig` 只返回 mirror/proxy；T14 增加只读解析，
    **不**写回）。
  - `docker compose` 路径：`DockerHostStatus.ComposeVersion` 只有版本；路径用
    `runner.LookPath("docker")`/`docker-compose` 的探测结果，未找到显示 `未找到`。
- 每行给出“在宿主机 daemon.json 修改后重启 Docker”的指引 + `复制路径` 按钮。
- 不新增写能力（避免把 P3 伪装成 P2）；不改 `MergeDaemonConfig`。
- 验收：显示值与 `docker info`/`daemon.json` 一致；页面上没有可编辑控件（源码级断言）；
  daemon.json 不存在时显示 `未配置` 而不是报错。

## 4. 分阶段与并行批次

### 4.1 批次 0：协议切片 + 测试基线（1 agent，串行，无行为变化）

1. `pkg/protocol/docker.go`（397 行，lint-arch 上限 400）拆出：
   - `DockerCreateSpec` → `pkg/protocol/docker_create.go`
   - `DockerNetwork`/`DockerNetworkList` → `pkg/protocol/docker_network.go`
   - 保留 `DockerManageRequest`/Status/Container 等在原文件（搬走后约 300 行，留出余量）。
   只移动类型，不改 JSON 名、不改字段。
2. 复核 `docker-daily-acceptance.md` §5.1 记录的过期 UI 断言：该断言**现已改成**
   `assert.doesNotMatch(inspect, /安全投影暂不包含环境变量/)`（`web/scripts/docker-ui.test.mjs:969`），
   只需在批次 0 用全量测试确认基线为绿；若仍有红灯，先修测试再开工，不得带着红灯进入批次 1。
3. 建 `web/src/views/docker/tabs.ts`（从 `index.vue` 抽出 TABS，行为不变）。
4. 建立“共享文件所有权表”（§2.3）并写进批次说明。
5. **恢复 lint-arch 基线**：当前 2 条违规在 `internal/modules/ai/transcript.go:98`
   （函数 74 行/嵌套 6 层），与本计划无关。批次 0 二选一：拆 helper 修掉（推荐，改动小），
   或在证据里登记豁免并让门禁改为“P10 不新增违规”。不允许把“本来就红”当通过。
6. 门禁：`go test ./...`、`lint-arch`（0 或已登记豁免）、`pnpm typecheck`、`pnpm lint`、
   `node --test scripts/docker-ui.test.mjs` 全绿；`git diff --stat` 只含移动/测试修正。

### 4.2 批次 1（P1）：T1 + T3（2 agents）

- Wire 步骤（captain/1 agent，串行）：`DockerActionHostService` + 协议字段 +
  `host.service` 路由/manifest/工具/风险/confirm + `dockerctl.Timeout` 分支 +
  `docker.ts` 的 `hostService` + `dockerRegistries.ts` 骨架 + `tabs.ts` 的 `registries` 项。
- 并行：Agent A = T1（agentcore/BFF/设置卡/host panel 一行改动）；Agent B = T3
  （migration/core/api/仓库页/推送弹窗）。
- 互不写同一文件：`docker.ts` 由 wire 步骤写 `hostService`，A 不再改它；
  B 只写 `dockerRegistries.ts`；`tabs.ts` 由 wire 步骤一次加完。
- 门禁：§5 的“批次门”；T1 的破坏性动作**只跑假 runner**。

### 4.3 批次 2（P1+P2）：T2 + T5（2 agents）

- Wire：四个 compose 动作/路由/工具/预算 + `docker.ts` 的四个函数 + `tabs.ts` 的
  `online-images` 项（标题改名）。
- 并行：Agent A = T2（后端 + `ComposeActions.vue` 抽取 + 按钮）；Agent B = T5
  （目录数据 + 线上页 + 创建预填 + 本地镜像行入口）。
- 冲突：`DockerComposeTab.vue` 只由 A 写；`DockerImagesTab.vue` 只由 B 写。
- 门禁：compose 只跑假 runner；线上目录不联网。

### 4.4 批次 3（P2）：T4 + T6 + T7（3 agents）

- Wire：`docker_network.go`/`docker_storage.go` 协议字段（两文件已在批次 0 建好）+ 新 `docker_stats.go` +
  `/v1/docker/stats` 路由 + `docker_tool.go` 分派 + `docker.ts` 的 **network/volume 类型字段**
  （一次加完）+ `dockerStats.ts` 骨架。
- 并行：A = T4（dockerctl 采样 + agent 路由 + overview 卡片墙）；B = T6（networks 投影 + 页）；
  C = T7（volumes 投影 + 扫描 + 页）。
- 冲突：`api/docker.ts` 由 wire 步骤写完，三人都**不得**再改；A 用 `dockerStats.ts`。
- 门禁：批量 stats 只读；网络/卷只读；无 prune。

### 4.5 批次 4（P2）：T8 + T9 + T11（3 agents）

- Wire：在批次 0 建好的 `docker_create.go` 上加网络/限额字段（协议 + 归一化 + body +
  inspect 投影）+ `docker.ts` 的 `DockerImage.used_by` 与 create 请求字段（一次加完）。
- 并行：A = T8（选择/批量条/容器页）；B = T9（创建表单 + inspect 限额）；
  C = T11（镜像 used_by 投影 + 列）。
- 冲突：`DockerContainersTab.vue` 归 A；B 只改 `DockerCreateEntry.vue` 与
  `ContainerInspectModal.vue`，需要 tab 传 prop 时由 A 加一行。
- 门禁：批量只对**本任务自建**容器做一次 start/stop 往返，结束删除；不碰他人容器。

### 4.6 批次 5（P2）：T10 + T12（2 agents，T13/T14 视余量）

- Wire：`.env` 字段/保存契约 + `docker.ts` 的 compose env 类型 + `composeTemplates.ts` 骨架 +
  `DockerTabPanels.vue` 骨架。
- 并行：A = T10（拆分 + 双栏 + 模板 + 成员 + 日志区）；B = T12（标签/门/设置行/KPI +
  `index.vue` 收缩）。
- 冲突：`index.vue`/`tabs.ts` 归 B；`DockerComposeTab.vue` 及其子组件归 A。
- T13/T14：仅在批次 5 门禁全绿后由空闲 agent 追加；否则顺延，不阻塞 P10 收口。

### 4.7 依赖图

```
批次0 协议切片
  ├─> T1 ──────────────┐
  ├─> T3 ──────────────┤
  ├─> T5 ──────────────┤
  ├─> T2 ──> T10 ──────┤
  ├─> T4 ──────────────┤
  ├─> T6, T7 ──────────┤
  ├─> T8, T9, T11 ─────┤
  └────────────────────┴─> T12（需要 T1/T3/T4/T5 的标签与卡片）
                              └─> T13/T14（可选）
```

### 4.8 并行纪律（写给每个 agent）

- 开工前读本任务的“文件清单”，只改清单内文件；需要清单外文件时先发消息给 captain，
  由 wire 负责人统一改。
- 不执行 §2.5 的破坏性命令；不 `git add/commit/checkout/reset`。
- 完成后跑本任务测试 + 受影响包测试，报告“跑了什么、退出码、未跑什么及原因”。
- 发现协议/路由与本文不一致时，先记录再按本文实现；若本文错误，提出修订而不是各自发明。

## 5. 验证矩阵

| # | 检查 | 命令 | 通过标准 | 破坏性 | 环境 |
|---|---|---|---|---|---|
| V1 | Go 编译 | `go build ./...` | exit 0 | 否 | 任意 |
| V2 | Go 静态 | `go vet ./...` | exit 0 | 否 | 任意 |
| V3 | 架构预算 | `make lint-arch` | 0 violation，或与基线相比不新增（基线 2 条在 `internal/modules/ai/transcript.go`，批次 0 处理） | 否 | 任意 |
| V4 | Go 全量 | `make test` | 全绿 | 否 | 任意 |
| V5 | Docker 域 | `go test ./internal/dockerctl ./internal/agentcore ./internal/api ./internal/modules/docker ./internal/core/dockerregistry -count=1` | 全绿 | 否 | 任意 |
| V6 | 类型 | `cd web && pnpm typecheck` | exit 0 | 否 | node |
| V7 | 前端纪律 | `cd web && pnpm lint` | 0 violation | 否 | node |
| V8 | UI 契约 | `cd web && node --test scripts/docker-ui.test.mjs scripts/docker-log-live.test.mjs` | 全绿 | 否 | node |
| V9 | 样式/a11y | `cd web && node --test scripts/style-a11y.test.mjs scripts/ui-shell.test.mjs` | 全绿 | 否 | node |
| V10 | 前端全量 | `cd web && node --test scripts/*.test.mjs` | 全绿（基线数 + 新增） | 否 | node |
| V11 | 构建 | `make build` | 产出 `web/dist` + 二进制 | 否 | node+go |
| V12 | 真机（脚本自建一次性资源） | `docker ps/info` + `scripts/accept-p4-docker-engine.sh`（安全子集；不 prune/不删他人资源） | 现有检查全 PASS | 自建资源 | 有 Docker |
| V13 | T1 假 runner | `go test ./internal/agentcore -run TestDockerHostService` | argv/confirm/root/busy 全绿 | 否 | 任意 |
| V14 | T2 假 runner | `go test ./internal/agentcore -run TestComposePullRebuild` | pull 失败不 up；rebuild 重建 | 否 | 任意 |
| V15 | T3 秘密 | `go test ./internal/core/dockerregistry ./internal/api -run Registry` | 无明文断言通过 | 否 | 任意 |
| V16 | T4 批量 | `go test ./internal/dockerctl -run StatsBatch` | 并发/超时/缓存 | 否 | 任意 |
| V17 | T9 限额 | `go test ./internal/dockerctl -run CreateLimits` | 边界/body | 否 | 任意 |
| V18 | T10 `.env` | `go test ./internal/agentcore -run ComposeEnv` | 权限/上限/回读 | 否 | 任意 |
| V19 | 人工：服务重启 | 维护窗口清单 | 停→起→容器恢复符合 restart policy | **是** | 测试机 |
| V20 | 人工：Compose 更新 | 一次性项目 + 一次性 tag | pull+up，数据卷保留 | **是**（自建资源） | 有 Docker |
| V21 | 人工：registry 推送 | 本机 `registry:2` 一次性容器 | 用保存凭据推送成功 | **是**（自建资源） | 有 Docker |
| V22 | 文档 | `docs/evidence/P10-*.md` | 命令/输出/未覆盖项齐全 | 否 | — |

批次门 = V1–V10 + 本任务专项（V13–V18 中相关项）；最终门 = 全部非破坏项 + V19–V21
（有环境才做，否则在最终报告里标“未验证”）。

## 6. 交付物

| 交付物 | 路径 |
|---|---|
| 计划（本文） | `docs/plan/22-P10-Docker-完善.md` |
| 批次证据 | `docs/evidence/P10-b1-daemon.md`、`P10-b1-registry.md`、`P10-b2-compose.md`、`P10-b2-catalog.md`、`P10-b3-*.md`、`P10-b4-*.md`、`P10-b5-*.md` |
| 人工清单 | `docs/evidence/P10-manual.md` |
| 最终报告 | `docs/evidence/P10-final-report.md`、`P10-acceptance.md` |
| 验收脚本（可选） | `scripts/accept-p10-docker.sh`（仅非破坏项；默认不跑人工段） |
| 状态矩阵 | `docs/plan/10-完成状态矩阵.md` 增加 Docker 行 |

## 7. 风险登记（跨任务）

| 风险 | 影响 | 缓解 |
|---|---|---|
| 停止/重启守护进程停掉所有容器（含面板自身） | 面板失联 | 类型化确认 + 明确文案 + 默认折叠 + 只在设置页 + 维护窗口人工验证 |
| `docker.ts` 单写者被破坏 | 合并冲突/丢改动 | 批次 wire 步骤 + 文件所有权表 + 新功能用独立客户端模块 |
| 协议字段加进 397 行的 `docker.go` | lint-arch 失败 | 批次 0 强制切片 |
| 399 行的 Compose 页直接加按钮 | lint-web 失败 | T2 先抽 `ComposeActions.vue`；T10 先纯搬迁 |
| 批量 stats 压垮 daemon | 总览卡顿 | 64 上限、4 并发、8s 预算、10s 缓存、可见性暂停、退避 |
| 仓库密码泄漏 | 凭据失守 | AEAD + write-only + 无日志 + 测试断言无明文 |
| 静态目录被误解为官方推荐 | 信任问题 | “示例目录”文案、不放假指标 |
| 批量删除被“顺手”加回 | 安全回退 | T8 明确不做；源码级断言不存在批量破坏路由 |
| `.env` 备份含秘密 | 泄漏 | 0600/0750、不下载、文档说明 |
| 参考 UI 的品牌元素被复制 | 法务/产品问题 | §1.8 + T12 测试断言不含品牌字符串 |
| 批次并行踩文件 | 返工 | wire 步骤 + 所有权表 + 开工前读清单 |

## 8. 明确未纳入（含 reference-only）

| 项 | 状态 | 原因 |
|---|---|---|
| `企业版`、`需求反馈`、`>>使用帮助`、齿轮、头像、`AI助手`、编辑器悬浮条 | reference-only，永不做 | 参考 chrome，非 Docker 能力 |
| `应用商店目录 /www/dk_project` | reference-only | 1Panel 概念，saopanel appstore 是 manifest 源 |
| 参考绿色 `#20A53A`、图标、文案、类名 | 不做 | 品牌/设计系统不同 |
| `镜像 Start数` | 不做 | 无遥测，不编造热度 |
| Compose `跳转目录` | 不做 | 文件模块无 `?path=` 深链；设置页提供复制路径 |
| 批量删除（容器/镜像/网络/卷/编排） | 不做 | 与逐对象类型化确认冲突，安全增强优先 |
| 安全扫描、pause/unpause、健康检查、connect/disconnect、节点选择、Compose 日志跟随 | P3 | 缺口报告已分级 |
| Hub 实时搜索、仓库连通性测试 | P3（需出网/条款） | 与离线/纯净安装前提冲突 |
| D9/D12/D13/D14/D16 | 顺带项 | 不在本计划验收；修了单独记证据 |
| 编号分页器、折叠区、全 ID tooltip、页面无标题 | P3 打磨 | 不影响能力 |

## 9. 实施顺序建议（一句话版）

先修测试基线并切片（批次 0）→ 批次 1 解决“Docker 起不来/私有仓库”两件最痛的事 →
批次 2 解决“Compose 更新栈 + 镜像可发现” → 批次 3 补监控与诊断元数据 →
批次 4 补创建能力与效率 → 批次 5 做工作台与页面重组。
任何批次门禁失败即停在原地，不进入下一批；不以“后面会修”掩盖红灯。

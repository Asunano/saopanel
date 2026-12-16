# P9 评审：实现 vs `docs/plan/21-P9-服务器控制台重构.md`

> 评审对象：工作区当前树（`HEAD = 9d4a759`，工作树未提交，包含 P9 全部改动）。
> 评审方式：只读代码 + 运行现有测试；**未改业务代码，未跑 Docker，未执行
> `git add`/`git commit`**。本文件是唯一新增文件。
>
> 环境注记：
> - `go` 不在 `PATH`，使用仓库自带的 `.toolchain/go/bin/go`（go1.23.12，
>   `GOPATH=.toolchain/gopath`、`GOCACHE=.toolchain/gocache`、`GOPROXY=off`）。
> - 当前 shell `umask` 为 `0077`；`go test ./...` 在该 umask 下有两个与 P9 无关的
>   环境性失败（见 §4），用 `umask 0022` 重跑全绿。
> - 未运行浏览器 E2E、未做真实服务器验收（需要 Docker/真实节点，本次禁止）。
>
> **复评更新（2026-12-07）**：H-1、M-1、M-2、M-3、M-4、M-5、M-6 已修复并有测试/
> 验收证据；L-1、L-2、L-4 已收尾，L-3 以文档说明收敛（§7.4）。§0–§6 保留初次
> 评审快照，修复映射见 §7；
> 最终验收见 `docs/evidence/P9-acceptance.md` 与 `docs/evidence/P9-final-report.md`。

## 0. 结论

P9 的主干已经落地：takeover 全链路删除、全盘文件管理器、三种终端目标、数据库/
Redis 收敛、Docker 生命周期 + 镜像源、AI 附件与可执行技能，均能在代码中找到完整
实现与测试；`go test ./...`、lint-arch、web typecheck/lint、310 个 web 测试全绿。

但存在一个 **高危** 越权：P9-6 注册的 `files.*` / `site.*` 工具可通过
`/api/invoke` 和 `/mcp` 被 **非管理员** 调用，而这两个入口不经过 P9-5 的
`adminOK` 文件门禁。结果是 viewer（只读角色）即可读取服务器任意文件
（`/etc/shadow`、`state/secrets`、`state/saopanel.db`、`etc/agent/api.token`），
operator 还能自助审批执行 `files.extract`/`files.upload`/`site.create` 等 root
写工具。这直接违反 plan §1.1/§4.1/§10.2（root 能力只给 admin、只读用户不获得
root 能力）。

此外有若干中等偏差：FullRoot 对只读 JWT 客户端全局生效；终端 cwd 共享与
open/close 审计不完整；数据库的导出/导入、定时备份与卸载时“保留/删除数据”
二选一尚未实现。

## 1. 逐项结论

| # | 检查项 | 结论 |
|---|---|---|
| 1 | takeover 全删 | **完成**。无模块/路由/工具/导航/页面；`/takeover` 与 agent `/v1/takeover/*` 均 404；只剩负向测试与 lease-force/history 文案。 |
| 2 | 全盘文件管理器 | **主体完成**。生产 agent `FullRoot: true`；BFF 读/写/下载均 admin；symlink/`..`/NUL 安全；敏感文件只标记不阻断；Explorer 操作齐全。**但存在非管理员经 invoke/MCP 的绕过（H-1）**，且只读 JWT 客户端也获得全盘读（M-1）。 |
| 3 | 终端 | **主体完成**。本机/节点/外部 SSH 三种目标；agent 以 root 跑 PTY，panel 仍 unprivileged；SSH 凭据 AES-GCM、host key 必须确认、接口 admin-session-only。缺 cwd 共享（M-2）与 host/SSH 会话 open/close 审计（M-3）。 |
| 4 | 数据库/Redis | **主体完成**。应用商店安装后自动登记程序卡片；密码点击直接、可重复显示；AES-GCM store；root 重置；无行级入口；phpMyAdmin admin+2FA；Redis 仅 GET。缺导出/导入/全实例 dump/定时备份（M-4）与卸载数据选择（M-5）。 |
| 5 | Docker | **完成**。registry mirror 安装前写入 + 设置页；engine info/system df；容器删除；Engine 卸载确认 `UNINSTALL DOCKER` + 保留数据开关；proxy 拆平；无 apt 源加速。 |
| 6 | AI | **主体完成**。附件落节点 `state/ai/attachments`、面板只存 metadata、流式分片、无扩展名过滤；`site.create`/`docker.*` 等可执行；写工具走审批。**审批/技能禁用可被 invoke/MCP 绕过（H-1、M-6）**。 |
| 7 | 安全 | **部分**。密码/DSN/SSH 凭据未进列表、日志或审计 detail；reveal 单独响应；审计覆盖文件写/敏感读/密码 reveal/Docker/AI；2FA 测试全绿。**root 能力并非只给 admin（H-1、M-1）**。 |
| 8 | 测试/构建 | **当前全绿**（见 §4）：`go build ./...`、`go vet ./...`、`go test ./...`（umask 0022）、lint-arch、web typecheck、web lint、310 个 web 测试、`make units-check` 全部通过。 |

## 2. Findings

### H-1（High）非管理员经 `/api/invoke` 与 `/mcp` 获得 root 文件读写

**位置**

- 面板入口（都在 `requireAuth` 组内，没有 admin/模块门禁）：
  `internal/api/router.go:257`（`POST /api/invoke`）、
  `internal/api/router.go:258`（`POST /api/nodes/{id}/invoke`）、
  `internal/api/router.go:167`（`/mcp`）。
- 唯一的角色判断：`internal/core/invoke/invoke.go:185` →
  `auth.CanTool(role, module, risk)`；`/mcp` 同样只调
  `internal/ai/mcp/server.go:170` → `auth.CanTool`（`server.go:229`）。
- `systemCriticalModules` **不包含** `files` / `site`：
  `internal/auth/rbac.go:61-70`；`CanTool` 对 operator 只收紧该表
  （`rbac.go:74-79`）。
- P9-6 工具注册在各自的 provider 命名空间下，`FindTool` 返回的 `module`
  就是该命名空间：`internal/ai/exec/register.go:35`、
  `internal/core/registry/registry.go:241`、`registry.go:317`。
- 具体工具：`files.read` 为 `RiskRead`（`internal/ai/exec/files.go:115`），
  `files.extract`/`files.upload`/`files.archive`/`site.create` 等为
  `RiskWrite`（`files.go:84`、`:139`、`site.go:104`）。
- operator 可自助完成写审批：`POST /api/approvals` 只要求 `RiskWrite`
  （`internal/api/approvals.go:41`），批准时只对 `Risk=="destructive"`
  要求 admin（`approvals.go:107`）。approval 的 `risk` 字段是创建方自报的
  （`approvals.go:60-64`），写工具填 `write` 即可。

**现象**

P9-5 的 BFF 文件门禁只覆盖文件代理路由：

- 读：`internal/api/nodes_file_gate.go:11-16`（仅 `kind=="files"` 时
  `adminOK`）；
- 写：`internal/api/nodes_proxy.go:145-148`；
- 下载：`internal/api/nodes_download.go:77-82`。

`/api/invoke`、`/mcp` 不属于这些路由，直接进入 invoke 分发器。于是：

```bash
# viewer 会话即可（无需审批）
POST /api/invoke {"tool":"files.read","args":{"path":"/etc/shadow"}}
POST /api/invoke {"tool":"files.read","args":{"path":"/opt/saopanel/state/secrets/..."}}
POST /api/invoke {"tool":"files.read","args":{"path":"/opt/saopanel/etc/agent/api.token"}}
POST /api/invoke {"tool":"files.read","args":{"path":"/opt/saopanel/state/saopanel.db"}}
```

`files.read` 走 `/v1/files/content`，agent 在 FullRoot 下直接返回内容
（`internal/agentcore/api_files.go:208`、`internal/core/policy/root.go:27-40`）。
工具实现是 `GET /v1/files/content?path=` 并把响应体作为
`{path, content, bytes}` 返回（`internal/ai/exec/files.go:128-132`、
`internal/ai/exec/exec.go:158-177`），因此调用者拿到的就是文件明文。
现有测试没有覆盖这条路径：`internal/api/rbac_http_test.go:294-296` 只测
module mount（`/api/ai`、`/api/docker`），没有测 `/api/invoke` 或 `/mcp`
对 provider 工具的 viewer/operator 行为。本条为静态追踪结论。

operator 进一步可执行写工具：

```bash
# 1) 自建 write 审批并自己批准
POST /api/approvals {"tool":"files.extract","args":{...},"risk":"write"}
POST /api/approvals/{id}/approve
# 2) 执行
POST /api/invoke {"tool":"files.extract","args":{"path":"/...","dest":"/etc/..."}, "approval":"<nonce>"}
```

`/mcp` 是同一问题的第二个入口：`tools/call` 直接
`Registry.FindTool`（`internal/ai/mcp/server.go:160`），只过 `CanTool`，
不经过 AI 循环的 `Session.Allowed` 技能白名单，也不经过 BFF 的 admin 文件门禁。

**影响**

- viewer（只读账号 / 只读 API key）可读取服务器任意文件。`state/saopanel.db`
  含用户口令哈希、TOTP、session 等；`state/secrets` 与 `etc/agent/api.token`
  是面板/agent 的管理凭据；`/root/.ssh/id_*` 是主机密钥。只读角色实际等价于
  root 读，并可据此进一步提权。
- operator 可运行 root 写工具，绕过 §4.1 的“operator 不可文件写”。
- 与 plan §10.2“root 能力只给 admin”、§1.1“普通用户/只读用户不获得 root
  能力”直接冲突。

**修复建议（不改代码，仅建议）**

1. 在 invoke 层按“工具所属模块/provider”复用模块门禁：`files`、`site` 的
   写工具（以及 FullRoot 下的 root 读工具）只允许 admin；或者把
   `files`、`site` 加入 `systemCriticalModules`，并对 read 增加
   “root surface ⇒ admin”。
2. `/mcp` 的 `tools/call` 应同时检查 `visibleTools`（技能白名单）与源模块
   门禁，不能只查 registry + `CanTool`。
3. 增加测试：viewer/operator 对 `files.read`、`files.extract`、`site.create`
   的 `/api/invoke` 与 `/mcp` 调用必须 403。

### M-1（Medium）FullRoot 对只读 JWT 客户端全局生效，读路径暴露 admin 凭据

**位置**

- `cmd/agent/api.go:58` 生产固定 `FullRoot: true`；
- `internal/core/policy/root.go:27-40` 全根判定不再检查 floor
  （`/etc/shadow`、`state/saopanel.db`、`state/node.token` 都可读）；
- agent 对 JWT 客户端只有“方法只读”门禁：
  `internal/agentcore/api_server.go:307-314`；
- 文件内容读：`internal/agentcore/api_files.go:208`；
- 关键路径：`internal/paths/paths.go:127`（`etc/agent/api.token`）、
  `:132`（`state/saopanel.db`）、`:135`（`state/node.token`）。

**现象**

P5b 允许第二个 panel 用只读 client key/JWT 接同一 agent。P9 之前这些路径被
allowlist/floor 拒绝；P9 之后 `decideRoot` 对所有已认证客户端生效，只读 JWT
也能 `GET /v1/files/content?path=...` 读到 `api.token`、面板 DB、`state/secrets`。

**影响**

若部署了 `client_keys.json`（多客户端/第二 panel），只读凭据变成 root 读，
可读取 agent 静态管理 token 或面板 DB 中的会话秘密，突破 P5b 的只读边界。
当前面板代码里没有生产可用的 client key 创建入口（仅 `internal/core/nodehub/
clientkeys.go` 的仓储与测试），所以这是一个 **潜在** 暴露；一旦启用多客户端即
成立。

**建议**：FullRoot 只对 `ident.Auth == "static"`（local-admin）生效；JWT 客户端
仍走原 allowlist，或至少对 JWT 保留 floor。

### M-2（Medium）终端与文件管理器未共享 cwd

- plan §3.5.1 / P9-4 要求“终端与文件管理器共享 cwd”。
- `pkg/protocol/terminal.go:21-32` 的 `TerminalOpen` 没有目录字段；
- `internal/agentcore/terminal_session.go:100` 固定从
  `safeWorkdir(t.home)`（root 即 `/root`）启动；
- 文件页/终端页没有把当前目录带进 open 帧。

结果：从文件页切到终端仍在 `/root`，反之亦然。功能不危险，但与 P9-4 明确
要求不符。

### M-3（Medium）host/节点与外部 SSH 终端的 open/close 审计不完整

- plan §4.4 要求“终端 open/close（不记录全部输入）”，§3.5.3 要求 SSH
  “审计连接/断开目标”。
- 容器终端路径有完整审计：`internal/modules/terminal/http.go:99`
  （`terminal.open`）、`internal/modules/terminal/ws.go:267`（`terminal.close`）。
- 但 UI 的 **本机/节点** 终端走 BFF `/api/v1/terminal[/tickets]`
  （`internal/api/nodes_terminal.go:67`、`:150`），该路径没有 `audit.Emit`；
  agent 只在请求层记一条 `api.write`
  （`internal/agentcore/api_request_audit.go:162-170` 明确把 WS 排除），没有
  session open/close 语义。
- 外部 SSH 成功打开只有一条 slog（`internal/core/sshtargets/service.go:188`），
  审计只在失败时发 `ssh.terminal.open_failed`（`internal/api/ssh_terminal.go:90`），
  断开没有事件。

**影响**：管理员终端会话在审计里不可重建（谁、哪个节点、何时开/关），不满足
P9 §4.4 的“全量审计”。

### M-4（Medium）数据库导出/导入、全实例 dump、定时备份未实现

- plan §3.1.2 与 §7 验收要求“可备份/导出/导入”“单库 SQL / 全实例 dump /
  从文件导入”“定时备份（保留策略）”。
- 现有路由只有按库备份 + 下载 + 恢复：
  `internal/agentcore/routes_manifest.go:304-307`；
  `internal/agentcore/api_database_backup.go`；没有 export/import 端点，
  恢复只接受已登记的 backup archive（`internal/agentcore/db_restore.go:4-15`）。
- cron 只有 `shell` 类型：`internal/core/cronrepo/tasks.go:64`，没有数据库备份
  任务类型；数据库 UI 也没有“定时”入口。

**影响**：P9 验收中的“导出/导入”只能靠 phpMyAdmin 或手工 mysqldump；定时备份
需要管理员自己写 shell 计划任务。功能上可用但不满足 P9 设计。

### M-5（Medium）数据库程序卸载没有“保留/删除数据”二选一

- plan §3.1.1 要求“卸载程序（保留/删除数据二选一）”。
- `web/src/views/database/components/ProgramUninstallDialog.vue:30` 直接
  `act('uninstall', id)`，没有 keep/delete 参数；对话框自己说明“数据目录是否
  保留由该程序包决定”（同文件 `:52`）。
- agent 的 appstore uninstall 也没有 `keep_data`；只有 Docker 卸载有
  （`internal/agentcore/docker_host_uninstall.go:47`）。

**影响**：数据库数据是否删除由应用包 manifest 固定，管理员没有选择；与 plan
的破坏性操作确认模型不一致。

### M-6（Medium）MCP 的 `tools/call` 不受技能启停约束

- `tools/list` 用 `visibleTools()`（技能过滤）：`internal/modules/ai/stores.go:129-135`。
- `tools/call` 直接用 `Registry.FindTool`：`internal/ai/mcp/server.go:160`，
  没有 `s.Tools` 白名单检查；AI 循环有 `Session.Allowed` 检查
  （`internal/ai/loop/exec.go:137-141`），MCP 没有对应逻辑。

**影响**：禁用某个技能后，AI 循环不再能调用其工具，但外部 MCP 客户端只要知道
工具名仍可调用（写工具仍需人工批准）。与 plan §3.7.4“禁用后 AI 不可调用”不符。

### L-1（Low）敏感文件标记漏掉 agent token 与面板 DB

- plan §3.6.4 把“`state/secrets`、`*.key`、agent token”列为红色标记范围。
- `internal/agentcore/files_meta.go:18-27` 的 `sensitiveNames` 含 `client_keys.json`、
  `server.key`、`shadow` 等，但 **不含** `api.token`、`node.token`、
  `saopanel.db`/`node.db`。

只影响提示，不影响访问控制。

### L-2（Low）agent 单元的 memory/task 上限会约束 root shell 的重型操作

- `deploy/systemd/saopanel-agent.service:21-24`（`MemoryMax=96M`、`TasksMax=256`），
  tiny 单元为 `64M`。
- shell 是 agent 的子进程，继承同一 cgroup；`apt upgrade`、编译、`npm install`
  等容易触顶被 OOM kill。plan §7 只要求能跑 `apt`/`systemctl`（轻量命令可用），
  但“完整 root shell”在重型任务上仍受这个上限限制。是否需要为终端单独分 cgroup
  值得确认。

### L-3（Low）plan §4.2 的 `host.root.*` 能力位没有落地为命名能力

- 代码里没有 `host.root.files` / `host.root.terminal` / `host.root.docker` /
  `host.root.database` 常量或发布（`grep host.root` 仅命中 `security` 的
  FirewallRoot 注释）。
- 实际用 admin 角色 + 每路由门禁实现同等效果（BFF/module gates），但 plan
  明确写的是“新增能力位”。属于契约/文档漂移，不是可利用漏洞。

### L-4（Low）文档漂移与评审产物

- `internal/agentcore/api_files.go:9` 仍写“Upload, download and archives are not
  implemented yet”，实际三者都已实现。
- 工作区有 `web/p9-web-tests.log`、`web/p9-web-tests2.log` 两个未跟踪的历史失败
  日志（当前 310 个 web 测试全绿）；`make ci` 的 `verify-clean` 在未提交树上必然
  失败。

## 3. 已验证的完成项（证据）

### 3.1 接管删除（P9-1）

- 代码中 `takeover` 仅剩：负向测试
  `internal/agentcore/api_takeover_removed_test.go`、
  `internal/api/router_test.go:168-190`，以及 writer-lease 的“强制接管”文案
  （`internal/api/nodes_writer_lease_force.go`、`web/src/views/dashboard/
  NodeWriterLeaseCard.vue`）。`internal/modules` 无 takeover；
  `internal/panelnav` 无 takeover 页面；`web/src/views/takeover` 已删除。
- `/takeover` 返回 404 `page_removed`（`internal/api/router.go:216-223`）。
- agent `/v1/takeover*` 全部 404（负向测试）。

### 3.2 全盘文件管理器（P9-5）

- 生产 agent 固定 `FullRoot: true`（`cmd/agent/api.go:58`）。
- `internal/core/policy/root.go` 的 root 判定：仅拒绝空/NUL/相对路径/不可解析
  （symlink loop），叶子 symlink 也解析；`..` 被 Clean 归一。
- 读：`Decide` + `Open(O_NOFOLLOW)` + 非普通文件拒绝
  （`api_files.go:230-280`、`api_files_download.go:55-105`）。
- 写：`DecideCreate` + pipeline 临时文件/fsync/rename + snapshot + 审计
  （`api_files_write.go`、`core/safety/pipeline`）。
- BFF 门禁：`internal/api/nodes_file_gate.go:11`、
  `nodes_proxy.go:145`、`nodes_download.go:77`。
- 敏感标记：`files_meta.go` + 列表 `api_files.go:353` + 下载/属性审计
  `api_files_properties.go:89-100`；UI 红色 `敏感` 标签
  （`web/src/views/file/components/ExplorerList.vue:158`）。
- UI：树/列表/右键/快捷键/多选/拖拽/冲突/回收站/压缩/解压/权限/属性
  （`web/src/views/file/`，`useExplorerPage.ts:334-364` F2/Delete/Ctrl+…）。

### 3.3 终端（P9-4）

- 本机/节点/外部 SSH：`web/src/views/terminal/index.vue` 三种 target；
  节点 ticket `/api/nodes/{id}/v1/terminal/tickets`（`nodes_terminal.go:67`）；
  SSH `/api/v1/ssh-targets/*`（`internal/api/ssh_targets.go:23-35`）。
- agent PTY 以 euid 运行，`Root` 如实上报（`terminal_session.go:90-112`）；
  `terminal_root_test.go` 实测 `mkdir` 与 `uid 0`。
- panel 仍 `User=saopanel` + `ProtectSystem=strict`（`deploy/systemd/
  saopanel.service`）；agent `ProtectSystem=no`/`ProtectHome=no`
  （`deploy/systemd/saopanel-agent.service`），`make units-check` 通过。
- SSH 凭据 AES-256-GCM，key `state/secrets/ssh.key` 0600/O_EXCL
  （`internal/core/sshtargets/cipher.go`）；`View` 只暴露 `has_secret` +
  fingerprint（`types.go`）；host key 必须 confirm 后才能 mint ticket
  （`service.go`、`crud.go`）；WS/ticket 全部 `requireAdminSession`
  （`ssh_targets.go:27-35`）。
- 无明文日志/响应：`grep` 未发现 password/private key/DSN 进入日志或列表。

### 3.4 数据库 / Redis（P9-2）

- 应用商店安装后自动登记：`internal/agentcore/job_appstore.go:157-215` →
  `db_program_register.go`；程序列表只含 ledger 中的 MariaDB/PostgreSQL
  （`api_database_programs.go`）。
- 密码：`internal/core/dbpassword`（AES-GCM，key/store 分离，whole-file rename）；
  reveal `GET /api/v1/database/passwords/{server}/{user}` 为
  `requireAdminSession` + `adminOK`，可重复读，审计
  `database.password.reveal` 且 detail 不含密码
  （`internal/api/database_passwords.go:56-82`）。
- 密码写入：用户新建/改密/root 重置成功后由面板 remember
  （`database_passwords.go:95-172`）。
- root 重置：agent `POST /v1/database/servers/{id}/root-password`，confirm=root/
  postgres，重写 admin DSN（`api_database_root.go`）。
- 无行级：只有 information_schema 的库/表元数据，无行 CRUD/SQL 编辑器
  （`api_database_schema.go:69`）。
- phpMyAdmin：`internal/api/phpmyadmin.go:33-93`（admin + 2FA + 同源 CSP）。
- 已有服务器降级：`web/src/views/database/index.vue:135-146` 的折叠高级区。
- Redis：仅 `status`/`scan`/`value` 三个 GET；DELETE/POST 在 BFF 层 405，
  agent 侧 `/v1/redis` 写路径 404/405（`api_redis.go`、`nodes_redis_test.go`）。

### 3.5 Docker（P9-3）

- 镜像源：安装前 `configStep` 写/校验 `/etc/docker/daemon.json` 再启动
  （`docker_host_plan.go:26-56`）；设置页 `PUT /v1/docker/host/mirror` 校验 →
  备份 → 写入 → restart → verify → 回滚（`docker_host_mirror.go:96-140`）。
- engine info + system df：`docker_host.go:122-170`；UI `DockerEngineCard.vue`。
- 容器删除：`DELETE /v1/containers/{id}?confirm=`（`api_docker.go:216-271`）。
- Engine 卸载：确认短语 `UNINSTALL DOCKER`，keep_data 开关，停容器/停服务/
  卸包/删 CLI/可选删 `/var/lib/docker`，失败回滚 service
  （`docker_host_uninstall.go:24-110`）；审计 `docker.engine.uninstall`。
- 代理拆平：UI `DockerMirrorSettings.vue:60-85` 三个独立输入，agent 组装
  `proxies`。
- 无 apt 源加速：只有 `apt-get update`（`docker_host_plan.go:83`），不写
  `sources.list`。

### 3.6 AI（P9-6）

- 附件：节点 `<root>/state/ai/attachments/<session>/<id>/{original.bin,meta.json}`
  （`api_attachments.go:1-16`、`paths.go:189-198`）；面板表
  `migrations/0049_ai_attachments.sql`；init 需审批 `ai.attachment.upload`，
  chunk 直接 `Body: r.Body` 流到节点，面板不落临时文件
  （`internal/modules/ai/attachments_http.go:159-200`）；无扩展名过滤
  （`attachments_support.go:111-129`）。
- 聊天只带 `attachment_ids`（`chat.go:40-41`），turn 校验 owner/session/node
  （`chat_attachments.go`）。
- 可执行技能：`internal/ai/exec/{site,docker,files,database,appstore}.go`；
  `site.create`/`site.apply`/`site.cert.issue`、`docker.container.create`/
  `docker.image.pull`/`docker.container.update` 等；写工具 `RiskWrite`，
  循环先审批（`loop/exec.go:48-62`），agent 侧再消费 panel 签发的 approval。
- 附件审计：init/complete/delete/expire（`attachments_http.go`）。

### 3.7 安全

- 秘密不回显：`pkg/agentapi` 的列表 DTO 无 password/secret 字段；SSH `View`
  只有 `has_secret`；DSN 只存 `state/secrets/databases/*.dsn`（0600）；
  agent 请求级审计不记 body/query（`api_request_audit.go:1-20`）。
- 审计：文件写 `safety.write`（pipeline）、敏感读 `files.sensitive_read`、
  密码 reveal、Docker mirror/uninstall、AI tool/approval、SSH target CRUD、
  容器/服务/数据库写。
- 2FA：`TestBFFWriteRequiresAdmin`、`internal/api`/`internal/auth` 的
  2FA/TOTP 测试全绿；受限会话只允许 2FA setup 路径
  （`auth_middleware.go:139-149`）。

## 4. 验证记录

在 `/root/work/saopanel-git`，使用 `.toolchain/go/bin/go`：

```text
go build ./...                      EXIT 0
go vet ./...                        EXIT 0
go test ./... -count=1              EXIT 0（umask 0022；81 个包 ok，0 FAIL）
go test ./... -count=1              EXIT 1（默认 umask 0077，仅 2 个非 P9 失败）
  --- FAIL: TestCreateAndStageRoundTrip（internal/backup，归档权限 0640→0600）
  --- FAIL: TestBadPrivateKeyPermissionsRejected（internal/paneltls，0644 被 umask 收紧为 0600）
  上述两个包在 umask 0022 下重跑均 ok（0.064s / 2.308s）。
go run ./internal/tools/lintarch     "lint-arch: 0 violation(s)"
go test <P9 packages>               policy/dbpassword/sshtargets/agentcore/api/modules.ai/
                                    ai.exec/ai.skills/modules.docker 全 ok
```

Web（`web/`，node v24.9.0）：

```text
pnpm typecheck (vue-tsc --noEmit)   EXIT 0
node web/scripts/lint-web.mjs       0 violation(s)
node --test web/scripts/*.test.mjs  310 tests, 310 pass, 0 fail（8.8s）
```

部署单元：

```text
make units-check                    units match install.sh
```

说明：`web/p9-web-tests.log` / `p9-web-tests2.log` 是仓库里未跟踪的旧失败日志，
不代表当前状态；当前 310 个 web 测试全绿。

## 5. 剩余工作

> 以下是初次评审时的清单；第 1–6 项已修复，第 7 项部分处理，第 8 项仍为环境性缺口。
> 逐项状态与测试见 §7。

1. **修复 H-1**（必须，阻断发布）：invoke/MCP 的源模块门禁 + viewer/operator
   负向测试；`files.*`/`site.*` 的 root 读写只给 admin。
2. **修复 M-1**：FullRoot 只对 local-admin/static 身份生效，或对 JWT 保留
   floor。
3. **修复 M-3**：本机/节点/SSH 终端的 open/close 审计事件（含 node、actor、
   remote、会话 id、退出码）。
4. **P9-4 收尾**：终端与文件管理器共享 cwd（open 帧增加起始目录）。
5. **P9-2 收尾**：SQL 导出/导入（从文件）、全实例 dump、定时备份与卸载时
   保留/删除数据选择。
6. **M-6**：MCP `tools/call` 复用 `visibleTools`/技能白名单。
7. 文档/工程卫生：更新 `api_files.go` 的过时注释；给 `files_meta.go` 补
   `api.token`/`node.token`/面板 DB 的提示；清理 `web/p9-web-tests*.log`；
   提交当前 1500+ 文件的工作树（`make ci` 的 `verify-clean` 需要干净树）。
8. P9-7 验收尚未做：真实服务器上的浏览器 E2E（文件管理器/终端/建站）、
   Docker 多节点 E2E、生产升级/回滚演练；本次评审明确未跑 Docker。

## 6. 评审环境限制

- 无 Docker：未验证真实容器/网络/Engine 卸载，也未跑 Docker E2E。
- 无浏览器：未做 UI 交互级 E2E；文件/终端/数据库 UI 以源码与单元/脚本测试为准。
- 未使用真实节点/真实数据库引擎；数据库/SSH 的“实机”路径（MariaDB/PostgreSQL
  登录、SSH 握手）只有单元测试与 fake 覆盖。
- 未执行 `git add`/`git commit`；未修改任何业务代码。

## 7. 修复结果（2026-12-07 复评）

复评对象仍是同一工作树（HEAD `9d4a759` 未变，未 `git add`/`commit`）。结论：
H-1、M-1、M-2、M-3、M-4、M-5、M-6 已修复；L-1、L-2、L-3、L-4 仍存在。
修复后的完整验收为 16/16、78 项静态检查 + 15 项 live 检查、81 个 Go 包、
313 个 web 测试（`docs/evidence/P9-acceptance.md`）。

### 7.1 已修复

- **H-1（High）非管理员经 invoke/MCP 获得 root 工具**：`internal/auth/rbac.go:79`
  把 `files`、`site` 列为 `rootModules`，`CanTool` 对 viewer/operator（及未知角色）
  的所有 risk 拒绝；空 role 只保留给进程内 AI loop。
  `internal/core/invoke/invoke.go:188` 与 `internal/ai/mcp/server.go:274` 都走该门禁。
  测试：`internal/auth/rbac_test.go:50 TestCanToolRootModules`、
  `internal/api/invoke_gate_test.go:64 TestInvokeRootSurfacesRequireAdmin`
  （viewer/operator 调 `files.read`/`files.extract`/`site.create`，含
  `/api/invoke` 与 `/api/nodes/{id}/invoke` → 403）、
  `internal/ai/mcp/root_gate_test.go:57 TestToolsCallRootSurfaceRequiresAdmin`。
- **M-1（Medium）FullRoot 对只读 JWT 全局生效**：`internal/agentcore/api_files_policy.go:23`
  只给 `apiAuthStatic` 全盘策略，其他身份使用 `polManaged`；`cmd/agent/api.go:58`
  的 `FullRoot: true` 只对 local-admin 生效。测试：
  `internal/agentcore/api_files_jwt_test.go:49 TestJWTClientCannotReachRootPaths`
  （content/download/stat/properties/list/search 均 403 `path_denied`）、
  `:88 TestJWTClientKeepsManagedAllowlist`（JWT 仍可读受控 `www`，且不被提供 `/`）。
- **M-2（Medium）终端与文件管理器未共享 cwd**：`pkg/protocol/terminal.go:35`
  增加 `TerminalOpen.Cwd`；`internal/agentcore/terminal_cwd.go:17`
  校验绝对路径/目录/symlink，`terminal_session.go:102` 使用解析后的目录；
  `internal/core/nodehub/terminal.go:64` 把 cwd 带入 open 帧。测试：
  `internal/agentcore/terminal_cwd_test.go`、`terminal_cwd_linux_test.go:36
  TestTerminalStartsInRequestedCwd`、`:59 TestTerminalAllowsRootCwd`、
  `internal/core/nodehub/terminal_test.go:53`。
- **M-3（Medium）终端 open/close 审计不完整**：`internal/api/terminal_audit.go:52`
  发 `terminal.open`，关闭时带 `duration_ms`、session、node、actor、target；
  `internal/api/ssh_bridge.go:244`/`:232` 发 `ssh.terminal.open`/`close`。
  测试：`internal/api/terminal_audit_test.go:47
  TestAgentTerminalProxyAuditsOpenAndClose`、`:96
  TestExternalSSHTerminalAuditsOpenAndClose`（两测都断言不泄漏 ticket/命令内容）。
- **M-4（Medium）导出/导入/全实例 dump/定时备份缺失**：`internal/agentcore/routes_manifest.go:311-314`
  新增单库/全实例导出、导入目录与导入写路由；
  `internal/agentcore/api_database_export.go`、`db_import.go`、`job_cron_database.go`、
  `internal/cron/taskspec_database.go` 实现队列、`mysqldump --all-databases`/
  `pg_dumpall`、文件导入与 `database_backup` cron；BFF 见
  `internal/api/nodes_database_write.go:57-58`，UI 见
  `web/src/views/database/components/DatabaseTransferPanel.vue` 与
  `ServerInstanceBackups.vue`。测试：
  `internal/agentcore/api_database_export_test.go`、`db_import_test.go`、
  `internal/jobs/database_instance_test.go`、`internal/agentcore/job_cron_database_test.go`、
  `internal/cron/database_backup_test.go`、`internal/api/nodes_database_write_test.go`。
- **M-5（Medium）数据库卸载没有保留/删除数据选择**：`internal/agentcore/api_apps_write.go:101`
  增加 `keep_data` 与必填 `confirm`；`:192`/`:244` 把选择写入 job spec；
  子进程默认保留、显式 false 才 `DeleteData=true`。UI
  `web/src/views/database/components/ProgramUninstallDialog.vue` 增加“保留数据目录”
  开关。测试：`internal/agentcore/api_apps_write_test.go:286
  TestAPIAppUninstallRequiresConfirmAndCarriesKeepData`、
  `internal/jobs/appinstall/keep_data_test.go`。
- **M-6（Medium）MCP `tools/call` 不受技能启停约束**：`internal/ai/mcp/server.go:177`
  的 `tools/call` 先查 `s.toolEnabled(name)`（`:239`），与 `tools/list` 使用同一
  `s.Tools()` 目录。测试：`internal/ai/mcp/root_gate_test.go:119
  TestToolsCallRejectsDisabledSkill`（拒绝且不签发 approval，启用的读仍可用）。

修复后的全量验证见 `docs/evidence/P9-acceptance.md`：矩阵 16/16，Go 81 包 ok/0 FAIL，
lint-arch 0、web typecheck/lint 0、web 313/313、build 74 文件、live 15/15。

### 7.2 复评时仍存在（Low，已由 §7.4 收尾）

- **L-1 敏感文件标记漏项**：`internal/agentcore/files_meta.go:18` 的 `sensitiveNames`
  仍不含 `api.token`、`node.token`、`saopanel.db`/`node.db`；只影响红色提示，
  不影响 P9 的“全盘允许、只提示不阻断”策略。
- **L-2 agent 单元资源上限约束重型 root shell**：
  `deploy/systemd/saopanel-agent.service:21` 仍为 `MemoryMax=96M`、
  `:24 TasksMax=256`；tiny 单元为 `64M`。`apt upgrade`/编译等仍可能触顶。
- **L-3 `host.root.*` 能力位未落地为命名能力**：代码仍没有
  `host.root.files/terminal/docker/database` 常量；实际由 admin 角色 + 每路由/
  模块门禁实现。属于与 design §4.2 的契约漂移。
- **L-4 文档/工程卫生**：`internal/agentcore/api_files.go:9` 仍写
  “Upload, download and archives are not implemented yet”；`web/p9-web-tests*.log`
  已不在当前树，但工作树仍未提交，`make ci` 的 `verify-clean` 仍会失败。

### 7.3 仍未覆盖的验收面

- 真实 Docker Engine（mirror/install/engine info/uninstall）仍只有源码门禁与 Go 测试，
  本次未启动 Docker、未构建/加载镜像、未调用卸载路由。
- 真实 MariaDB/PostgreSQL/Redis 实例、外部 SSH 主机、真实 AI 模型均未接入；
  导出/导入/恢复、SSH 握手、建站流程仅由 Go 测试与 fake 覆盖。
- 浏览器多用户/只读 JWT 的 live 会话未跑；H-1/M-1/M-6 在真实 dispatcher/MCP
  测试中证明，live smoke 只有单一管理员。
- 生产升级/回滚演练与真实服务器浏览器 E2E 未做；本次结论是功能验收，不是生产发布。

### 7.4 L 项收尾（2026-12-07）

- **L-1 已修复**：`internal/agentcore/files_meta.go:23` 的 `sensitiveNames` 增加
  `api.token`、`node.token`、`saopanel.db`、`node.db`；
  `internal/agentcore/api_files_root_test.go` 的 `TestFileSensitiveMarkerPaths` 与
  `TestFullRootRootsAndHiddenListing` 覆盖（列表与属性共用 `fileSensitive`）。
- **L-2 已修复**：standard/tiny agent 单元删除 `MemoryHigh`/`MemoryMax`/`TasksMax`，
  保留 `CPUQuota=100%`/`IOWeight=100`/`LimitNOFILE=8192` 与
  `SAOPANEL_GOMEMLIMIT`；面板单元上限不变。`make units-check` 新增双向断言，
  `cmd/saopanel/deploy_units_test.go` 同步；`deploy/systemd/README.md` 说明 root
  shell 与主机同量级、允许消耗主机资源。
- **L-3 已收敛（文档）**：`docs/plan/21-P9-服务器控制台重构.md` §4.2 增加实施说明：
  `host.root.*` 未实现为命名能力，实际模型是 admin 角色 + 路由/模块门禁；
  无代码改动。
- **L-4 已修复（注释/日志）**：`internal/agentcore/api_files.go:8-9` 的注释改为指向
  upload/download/archive 实现文件；`web/p9-web-tests*.log` 已不在当前树。
  工作树未提交（本评审不做 `git add`/`commit`），`verify-clean` 仍失败，属发布前
  清理项。

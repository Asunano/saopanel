# P9 最终报告：服务器控制台重构

> 2026-12-07（UTC）。对象：`docs/plan/21-P9-服务器控制台重构.md` 的 P9-0..P9-7。
>
> **结论：P9 实施完成并通过最终验收（implemented / accepted）。**
> **发布状态：不是生产发布（not a production release）。**
>
> 主证据：`docs/evidence/P9-acceptance.md`（16/16 步骤、0 FAIL、0 SKIP）、
> `docs/evidence/P9-review.md`（初评与 §7 修复结果）、
> `docs/evidence/P9-6-implementation.md`、`docs/evidence/P9-M4-M5-implementation.md`。
> 运行日志（gitignored）：`build/p9-final-security2.log`。

## 1. 结果

P9 把面板从“只管理 saopanel 受控目录/应用商店程序”的受限托管面板，改为
“管理员即 root、完整接管服务器”的单租户控制台：

- takeover 全链路删除，页面/BFF/agent 路由/模块/工具/导航均为 404 或不存在；
- 文件管理器为全盘 root Explorer，路径不拒绝，敏感文件只标记；
- 终端支持本机 root、agent 节点、外部 SSH 三种目标，凭据 AES-GCM 加密；
- 数据库改为“应用商店程序 + 库/用户/密码/权限/备份/导出导入”，密码可重复显示，
  Redis 只读；
- Docker 有 Engine info、容器/镜像/卷/网络生命周期、registry mirror、Engine 卸载；
- AI 有节点附件存储与 `site.*`/`docker.*`/`files.*`/`database.*` 可执行技能；
- H-1 与 M-1..M-6 已修复；L-1、L-2、L-4 已收尾，L-3 以文档收敛（见 §4.2）。

最终验收命令（已执行，本次只读复核，未重跑）：

```bash
cd /root/work/saopanel-git
STAMP=final-security2 bash scripts/accept-p9.sh        # exit 0
```

## 2. 验收矩阵

```text
takeover       PASS   1s   10 checks
database       PASS   0s   17 checks
docker         PASS   0s   10 checks
terminal       PASS   0s   12 checks
files          PASS   0s    9 checks
ai             PASS   0s   11 checks
security       PASS   0s    9 checks
go-test        PASS  91s   81 packages ok / 0 FAIL
lintarch       PASS   0s    0 violations
web-typecheck  PASS  28s   no type errors
web-lint       PASS   1s    0 violations
web-build      PASS  13s   74 files, all index assets exist
web-ui         PASS   8s   313 / 313 tests
live           PASS   4s   15 checks / 0 fail / 0 skip
cleanup        PASS   0s   no temp residue, no Docker resource
git-guard      PASS   0s   HEAD unchanged, index untouched
```

| 指标 | 数值 |
|---|---:|
| 矩阵步骤 | **16/16 PASS** |
| FAIL / SKIP | 0 / 0 |
| 静态特性检查 | **78**（10+17+10+12+9+11+9） |
| Live smoke 检查 | **15** |
| 显式检查合计 | 93 |
| Go 包 | **81 ok / 0 FAIL** |
| lint-arch | 0 violation |
| Web typecheck / lint | 0 / 0 |
| Web 测试 | **313/313** |
| Web build | **74 files** |
| 总步骤时间 | 146s |

Live smoke 使用真实 panel + agent 主机进程、临时 root、真实 ticket/WebSocket：
页面 15 个且无 takeover、`/takeover` 404、agent takeover 404、全盘读 `/etc/hostname`、
在安装根外写 `/tmp` 并读回、终端 `id -u` = 0。未使用 Docker。

## 3. P9-1..P9-7 对应关系

| 阶段 | 实现落点 | 证据 |
|---|---|---|
| P9-1 删除 takeover | `internal/api/router.go` retired page；`internal/agentcore/api_takeover_removed_test.go`、`internal/api/router_test.go`；无模块/页面/导航/工具 | 验收 §4.1；评审 §3.1 |
| P9-2 数据库/Redis | `internal/agentcore/api_database_programs.go`、`api_database_root.go`、`api_database_export.go`、`db_import.go`、`job_cron_database.go`、`internal/core/dbpassword`、`api_redis.go`；`web/src/views/database/` | 验收 §4.2；`P9-M4-M5-implementation.md` |
| P9-3 Docker | `internal/agentcore/docker_host.go`、`docker_host_mirror.go`、`docker_host_plan.go`、`docker_host_uninstall.go`；`web/src/views/docker/` | 验收 §4.3 |
| P9-4 root 终端 | `pkg/protocol/terminal.go`、`internal/agentcore/terminal_session.go`、`terminal_cwd.go`、`internal/api/{nodes_terminal,ssh_targets,ssh_terminal,ssh_bridge,terminal_audit}.go`、`internal/core/sshtargets`；`web/src/views/terminal/` | 验收 §4.4 |
| P9-5 全盘文件 | `internal/core/policy/root.go`、`cmd/agent/api.go`（`FullRoot`）、`internal/agentcore/api_files*.go`、`internal/api/{nodes_file_gate,nodes_proxy,nodes_download}.go`；`web/src/views/file/` | 验收 §4.5 |
| P9-6 AI 附件/技能 | `internal/modules/ai/attachments*`、`migrations/0049_ai_attachments.sql`、`internal/agentcore/api_attachments.go`、`internal/ai/exec`、`internal/ai/skills`、`internal/ai/mcp/server.go` | `P9-6-implementation.md`；验收 §4.6、§4.7 |
| P9-7 验收 | `scripts/accept-p9.sh`；本文与 `P9-acceptance.md` | 16/16 矩阵 |

## 4. 修复与遗留

### 4.1 已修复（H-1、M-1..M-6）

| 项 | 状态 | 关键修复/测试 |
|---|---|---|
| H-1 非管理员经 invoke/MCP 获得 root 工具 | 已修复 | `auth.CanTool` 的 `rootModules`（`internal/auth/rbac.go:79`），invoke/MCP 共用门禁；`TestInvokeRootSurfacesRequireAdmin`、`TestToolsCallRootSurfaceRequiresAdmin` |
| M-1 FullRoot 对只读 JWT 生效 | 已修复 | `internal/agentcore/api_files_policy.go:23` 仅 `apiAuthStatic` 全盘；JWT 保持 `polManaged`；`TestJWTClientCannotReachRootPaths`、`TestJWTClientKeepsManagedAllowlist` |
| M-2 终端与文件管理器未共享 cwd | 已修复 | `TerminalOpen.Cwd` + `resolveTerminalCwd`；`TestTerminalStartsInRequestedCwd`、`TestTerminalAllowsRootCwd` |
| M-3 终端 open/close 审计不完整 | 已修复 | `internal/api/terminal_audit.go`、`ssh_bridge.go` 发 open/close；`TestAgentTerminalProxyAuditsOpenAndClose`、`TestExternalSSHTerminalAuditsOpenAndClose` |
| M-4 导出/导入/全实例 dump/定时备份缺失 | 已修复 | 新 agent 路由 + `DatabaseTransferPanel.vue`/`ServerInstanceBackups.vue` + `database_backup` cron；多组导出/导入/cron 测试 |
| M-5 数据库卸载无保留/删除数据选择 | 已修复 | `keep_data` + `confirm`；`ProgramUninstallDialog.vue`；`TestAPIAppUninstallRequiresConfirmAndCarriesKeepData`、`keep_data_test.go` |
| M-6 MCP `tools/call` 不受技能启停约束 | 已修复 | `tools/call` 走 `toolEnabled`（`internal/ai/mcp/server.go:177/239`）；`TestToolsCallRejectsDisabledSkill` |

详细行号与测试见 `docs/evidence/P9-review.md` §7.1；修复后的全量结果是 §2 的 16/16。

### 4.2 已收尾（L-1..L-4）

- **L-1 敏感标记**：`internal/agentcore/files_meta.go` 的 `sensitiveNames` 已加入
  `api.token`、`node.token`、`saopanel.db`、`node.db`；由
  `TestFileSensitiveMarkerPaths` 与 `TestFullRootRootsAndHiddenListing` 覆盖。
  仍只影响红色提示，不阻断访问。
- **L-2 agent 单元资源上限**：standard/tiny agent 单元移除 `MemoryHigh`/
  `MemoryMax`/`TasksMax`，保留 `CPUQuota=100%`/`IOWeight=100`/
  `LimitNOFILE=8192` 与 `SAOPANEL_GOMEMLIMIT`；面板单元上限不变。
  `make units-check` 与 `TestAgentUnitsAllowRootShell` 双向固定该分工；root shell
  与主机同量级、允许消耗主机资源，说明见 `deploy/systemd/README.md`。
- **L-3 `host.root.*` 能力位**：未实现为命名能力；实际模型是 admin 角色 +
  路由/模块门禁。已在 plan §4.2 增加实施说明，代码契约以角色+门禁为准。
- **L-4 文档/工程卫生**：`internal/agentcore/api_files.go:8-9` 的“未实现”注释已
  改为指向 upload/download/archive 三个文件；`web/p9-web-tests*.log` 不在当前树。
  工作树仍未提交，`make ci` 的 `verify-clean` 仍会失败，属于发布前清理项。

## 5. 关键决策（已落实）

1. 面板管理员 = root；普通用户/只读用户不获得 root 能力。
2. 文件管理器全盘可访问，敏感文件只红色标记 + 审计，不做路径阻断。
3. 数据库密码点击直接、可重复显示；只限面板保存过的密码，旧外部密码只能重置。
4. Docker 只做 registry mirror（Docker 设置页 + 安装前写入），不做 apt 源加速。
5. AI 允许上传任意代码/文件，不按扩展名拦截；附件落节点
   `state/ai/attachments/<session>/<id>/`，面板只存 metadata。
6. 外部 SSH 本期实现：密码/私钥、端口、known_hosts、host-key 确认、AES-GCM 凭据。

## 6. 剩余缺口与发布状态

这些缺口是如实的验收边界，不是 PASS：

1. **Docker 真实引擎路径未 live 验证**：mirror/install/engine-info/uninstall 由源码
   门禁 + Go 测试覆盖；本次未启动 daemon、未构建/加载镜像，且刻意未调用卸载路由。
2. **无真实 MariaDB/PostgreSQL/Redis 实例**：程序列表、密码 reveal/root reset、
   Redis 只读、导出/导入只有 Go 测试与 fake；真实 dump/import 会改主机。
3. **外部 SSH 未真实连接**：CRUD/probe/host-key/ticket/AES-GCM 有测试；环境中没有
   SSH 主机或凭据可做真实会话。
4. **AI 未接真实模型**：`site.build` 与附件生命周期用 fake model/agent 覆盖；
   没有 provider key，未做真实聊天轮。
5. **浏览器多用户未 live 验证**：H-1/M-1/M-6 在 Go/HTTP 层证明；live smoke 只有
   单一管理员，未做 viewer/operator 登录或只读 JWT 调用。
6. **全盘写只在 `/tmp` 做过 live**：策略/测试覆盖受控树之外、symlink 与 `..`；
   live 刻意不修改 `/etc`、`/root` 等主机系统文件。
7. **P9-7 的真实验收面未完成**：浏览器 E2E（文件/终端/建站）、Docker 多节点 E2E、
   生产升级/回滚演练、真实服务器验收均未做。
8. **工作树未提交**：L 项已关闭（§4.2），但 1500+ 条未提交路径仍使 `make ci`
   的 `verify-clean` 失败；发布前必须提交/清理。

**Not a production release**：本次是功能/代码树验收，不是发布。发布前至少需要：
提交/清理工作树、真实 Docker/DB/Redis/SSH/AI 与多用户验证、
生产升级/回滚演练，并生成正式镜像/包。

## 7. 仓库状态

- HEAD：`9d4a759ac102fda92786378b3b43e53930e3ff33`（验收前后未变）。
- 工作树：**1588 条未提交路径**（编写本报告前；新增本报告后 1589），
  未 `git add`、未 `commit`、无 tag、无正式镜像。
- `web/dist` 由允许的最终 `pnpm build` 重建为 74 个文件，tracked 但未 staged。
- 未创建/删除任何 Docker 容器、镜像、卷、网络；未调用 Docker 卸载。
- 运行日志保留在 `build/p9-final-security2.log`；per-step run directory 未保留。

## 8. 实机补充（2026-12-08）

`docs/evidence/P9-real-server.md` 记录了 `23.94.128.9` 临时 root 的 P9 smoke：

- 全盘文件读 `/etc/hostname`、`state/secrets/auth.key`，写 `/tmp/p9-real-file`
- Docker host 200：20.10.24、daemon=true、socket 正常
- 节点 terminal WS root `UID:0`、cwd `/tmp`、mkdir 成功
- 外部 SSH target probe/host-key/ticket/WS，root `UID:0`
- 生产 `0.1.14-dev` 服务未替换；测试 root/进程已清理

仍未覆盖真实 DB/Redis appstore、Docker mirror 拉取、Engine 卸载、AI 真实模型、
浏览器多用户；生产部署已于 2026-12-08 完成，见 `P9-deploy-0.2.0.md`。

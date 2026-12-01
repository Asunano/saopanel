# UI 重构：宝塔参考与模块化验收

- 日期：2026-12-01
- 参考素材：`D:\code\SAOP\btdemo`（27 张截图，26 张有效）
- 分析文档：`C:\Users\Asuna\AppData\Local\Temp\saopanel-btdemo-analysis.md`

## 设计系统（DS0）

共享层先冻结，业务包只消费、不复制：

- 密度 token：行高 44px、表头 40px、控件 28/32px、表格字号 13px。
- `PageHeader` 紧凑模式；`ListPage` 三槽工具栏 + `selection-footer`。
- 新组件：`Toolbar`、`TableFooter`、`StatusTag(tone)`、`RowActions`、
  `EmptyState`、`SettingsRow(statusTone)`、`SettingsSection`、`ChartCard`。
- `UiPageTabs` 多分类横向滚动；`UiModal` 固定 header/footer、body 独立滚动。
- AppShell 保留 224px 侧栏，增加分组标题/分隔线、当前项指示条与 rail 折叠。

## 模块改造

| 包 | 页面 | 主要变化 |
|---|---|---|
| P1 | dashboard、monitor、logs、security | 首页状态条 + 4 KPI 环 + 资产条 + 图表/事件；监控统一时间范围；日志双栏 + 统一页脚；安全总览风险计数 + 防护矩阵 |
| P2 | site、database、redis、docker | 列表行操作收敛为 ≤2 + 更多；数据库服务器/实例主从布局；Redis key 列表/详情双栏；Docker 资源条与固定列宽 |
| P3 | appstore、file、terminal、cron | 商店筛选与统一卡片/表格；文件两行工具栏 + 全高工作区；终端占满视口；计划任务类型筛选 + 分页 |
| P4a | system、takeover | 服务/进程统一工具栏与页脚；接管“检测 → 预演 → 应用/回滚”三段式 |
| P4b | settings、ai | 设置按区段独立保存与脏状态；AI 三栏/抽屉布局，输入固定底部 |

## 验证

- `pnpm typecheck`：通过。
- `node scripts/lint-web.mjs`：0 violation。
- `node --test scripts/*.test.mjs`：165/165。
- 生产包部署到测试机 systemd 实例（`/opt/saopanel-sysd`，18088），
  Playwright Chromium 覆盖 19 个路由 × 1920，另 8 页 × 1366/390：
  - 0 pageerror
  - 0 横向溢出（`documentElement.scrollWidth === innerWidth`）
  - 0 登录回退
- 截图：`C:\Users\Asuna\AppData\Local\Temp\saopanel-final-ui-shots\`

## 顺带发现并修复

- `journalctl --since` 不接受 RFC3339（`T`/`Z`），systemd 真机上日志尾部
  首次读取即失败并断开。`internal/modules/logs` 现在把 RFC3339 归一化为
  `YYYY-MM-DD HH:MM:SS`，并新增 `TestJournalSinceAcceptsRFC3339`。

## 边界

- 测试实例没有 Nginx、数据库服务器、应用清单，站点/数据库/商店只验证了
  空态与布局，未用真实业务数据走完整写链路。
- AI 未配置模型，聊天布局、空态与审批弹窗已验证，真实流式对话未跑。
- 全量截图矩阵只跑 Chromium，Firefox/WebKit 未重跑。

## 第二轮：面板级操作与真实数据

在第一轮模块改造之后，补了宝塔式“面板级”能力，并用主面板真实数据验收：

- **命令中心**：顶栏“搜索页面、操作…”入口，`Ctrl/Cmd+K` 打开；支持页面与
  常用操作的模糊过滤、键盘导航、焦点陷阱、Esc 关闭与焦点归还。
- **通知/任务中心**：铃铛显示运行中 job + 未关闭告警数；右侧抽屉分两段，
  30 秒轮询、页面隐藏暂停、加载/空/错三态、行点击跳转。
- **快捷操作菜单**：刷新当前页、命令面板、终端、日志、安全、设置。
- **首页“已安装软件”**：读取真实应用商店数据，显示名称/版本/状态，
  管理员可启动/停止；无应用时给出去商店的 CTA。
- **站点统计条**：站点总数、运行中、证书/无证书/即将到期、备份总数，
  全部由现有站点数据推导。
- **可访问性与深色模式**：统一 `:focus-visible` 焦点环、减少动效、
  细滚动条、选中色、深色 `text-3/text-4/border` 对比度修正。

### 真实数据验收（主面板）

- 数据：1 个站点、2 个数据库服务器、6 个已安装应用（MariaDB/Nginx/
  PHP-FPM/phpMyAdmin/PostgreSQL/Redis）。
- 页面：dashboard、site、logs、security、database、appstore、settings，
  1920/1366/390 均无横向溢出与 pageerror；命令面板可打开。
- 日志页：容器模式不再注册不可用的 systemd journal 源，改为文件日志源；
  MariaDB 日志 200 行正常显示，不再出现“日志流已断开”。

### 部署

- 公开发布：`v0.1.4` <https://github.com/Asunano/saopanel/releases/tag/v0.1.4>，
  三架构包 + 签名元数据；`install.sh` 仍内置同一 Ed25519 公钥。
- 主容器：`saopanel:0.1.4`，commit `44af6a6`，healthy；
  回滚容器 `saopanel-before-0.1.4-20261201T230845Z`。
- systemd 实例：通过公网 `v0.1.4` 安装器在线升级 `0.1.3 → 0.1.4`，
  签名强制校验通过，agent 自动重连。
- 容器模式修正：服务页不再显示“systemd 可用”的矛盾状态；主机无 sshd
  配置时 SSH 加固按钮禁用；应用能力标签中文化。
- 设置写路径：升级前 `panel.yaml` 由 root 持有、容器 entrypoint 每次重置为
  只读，Settings 保存返回 500。安装器升级与 entrypoint 现在把属主修成
  面板用户；debug→info 保存/回读已通过。
- 告警规则：新建 CPU>99 持续 300s 规则 → 列表可见 → 输入名称删除；
  任务：运行一次 → 历史显示成功 432ms → 删除。
- soak：`/root/saopanel-soak-0.1.4/soak.tsv`，起始 `2026-12-01T23:09:30Z`，
  未满 24h。

## 跨浏览器与终端补充（v0.1.2）

- Chromium：41 个页面/Tab 组合（含站点详情 9 个分区），0 pageerror、
  0 横向溢出。
- Firefox 1572：dashboard、site、database、appstore、file、logs、security、
  settings、ai、system × 1920/390。仅快速连续跳转时出现一次动态 chunk
  取消（页面仍正常渲染）；settings@390 单独重测 1095 字符、0 错误。
- WebKit 2388：同样 10 页 × 2 视口，0 pageerror、0 横向溢出。
- 终端真实 PTY：主面板点击“连接终端”后状态为“已连接”，输入
  `echo saop-pty-ok` 能在终端回显，0 pageerror。

## 真实 UI 操作闭环

在主面板用真实数据完成，均从界面操作：

- 站点：新建（三步向导）→ Nginx 已加载 → 详情 → 输入 ID 删除 → 列表中消失。
- 计划任务：新建 Shell 任务 → 列表可见 → 更多 → 输入名称删除。
- 数据库：创建 MariaDB 库（两次名称确认）→ 列表可见 → 安全备份 → DROP。
  过程中发现并修复：unix socket DSN 的备份 job 以 root 运行，导致
  `Access denied for user 'saopanel'@'localhost'`；现在按 DSN 用户推导
  `run_as`（root → root，saopanel/空 → saopanel），备份成功后才 DROP。
- 文件：在站点目录新建文件夹 → 输入完整路径移入回收站 → 回收站恢复；
  回收站显示“恢复 / 彻底删除”。

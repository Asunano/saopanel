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

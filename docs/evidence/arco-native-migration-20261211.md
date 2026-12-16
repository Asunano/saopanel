# Arco 原生主题迁移：共享层 + 逐页清理（2026-12-11）

## 目标

- 回到 **Arco Design Vue 2.59.0 默认主题优先**：删除重复 Arco 的自定义皮肤，除非 Arco 没有对应能力。
- 保留布局几何、业务逻辑、组件 API；允许 Arco 不包含的轻量 blur 过渡。
- 每个页面由单独子智能体负责，不跨页修改；主智能体只审核与派发修复。

## 共享层（foundation）

改动文件：

- `web/src/styles.css`
- `web/src/components/ui/UiCard.vue`
- `web/src/components/ui/UiPageTabs.vue`
- `web/src/components/ui/UiModal.vue`
- `web/src/components/ui/ChartCard.vue`
- `web/src/components/ui/SettingsSection.vue`
- `web/src/components/ui/TableFooter.vue`
- `web/src/components/ui/AuthLayout.vue`
- `web/src/components/AppShell.vue` / `AppShell.css`
- 对应共享契约测试

核心：

- 删除 `.ui-card.ui-card` 的 border/radius/shadow/background 覆盖，`UiCard` 仅透传 Arco Card。
- 删除 `.ui-table.ui-table` 的表头/行/边框/字号覆盖，密度改由 `UiTable size` 表达。
- 画布回到 Arco `--color-fill-2`（暗色 `--color-bg-1`）。
- `ChartCard` 内部改用 `UiCard flush fill`，图表卡重新获得 Arco 表面。
- `SettingsSection` 改用 `UiCard flush`，保留 dirty/save/danger 语义。
- `TableFooter` 去掉旧的 44px 行高耦合。
- 页签箭头改 Arco `UiButton`；AppShell 折叠按钮改 `UiButton`。
- 页面切换：opacity + 4px 位移 + `blur(3px)`，160ms；`prefers-reduced-motion` 下完全关闭。
- Modal 遮罩：Arco `maskStyle` + `backdrop-filter: blur(4px)`；reduced motion 下不传。

保留（Arco 无等价或属业务语义）：

- 页面骨架、侧栏/顶栏几何、焦点环、暗色可读性修正、滚动条/selection。
- `UiPageTabs`（Arco Tabs 无溢出箭头与懒挂载）、`StatusTag` 胶囊/圆点、`EmptyState`、`ChartCard` 图表容器、文件树、终端、代码块、AI 聊天气泡/工具卡。

## 逐页子智能体

每个页面一个独立子智能体，只改自己的目录：

| 页面 | 主要动作 |
|---|---|
| dashboard | 删 KPI/apps/asset 自绘卡面；自绘网络/磁盘 segmented → `UiButton`；页头回 `PageHeader` |
| monitor | 节点 switcher → `UiTable`；告警子 Tab/时间范围 → Arco 按钮；渠道列表 → `UiTable`；SnapshotMetrics 去内嵌卡面 |
| system | 概览去重复 grid；服务/进程表用 `UiTable size`；AppServiceList 用共享 Toolbar/细线行 |
| settings | 脏提示条 → `UiAlert`；Aside/2FA/恢复码/危险区去自绘卡面；备份/更新去统计小卡 |
| file | 工作台外包 `UiCard flush`；面包屑去伪输入框；行操作 → `UiButton`；敏感标记 → `UiTag`；菜单/sheet 加 blur |
| terminal | 目标栏 `Toolbar`、风险条 `UiAlert`、工作区/侧栏 `UiCard`；SSH 目标列表 `UiTable`；抽屉 blur |
| ai | composer/历史/执行面板/渠道/模型卡/看板卡去自绘表面；统计表 → `UiTable`；工具名 → `UiTag`；抽屉 blur |
| security | 子 Tab → `UiPageTabs`；风险/端口/基线/防火墙行去盒面；白名单 chip → `UiTag`；120px → token |
| logs | Lifecycle → `UiCard`/`UiDescriptions`；日志源去自绘输入皮肤；tail 卡头交 Arco；暂停浮标 blur |
| cron | 筛选 chip → `UiButton`；危险框/错误 → `UiAlert`；历史表去冗余滚动与边框；size small |
| appstore | 分类 chip → `UiButton`；卡片恢复 Arco 边框；详情 → `UiDescriptions`；移除自绘“更多”浮层 |
| docker | 各 surface → `UiCard`；视图切换 → `UiButton`；表格去 bordered、统一 small；bulk bar blur；修复 3 个 Docker 契约测试 |
| database | ProgramCard → `UiCard`；实例子 Tab → `UiPageTabs`；备份列表 → `UiTable`；120px → token |
| redis | 键列表 → `UiTable`（保留 radio 选中）；状态条外包 `UiCard`；keyspace/db chip → `StatusTag` |
| site | 数据库表/日志摘要/证书行/高级区 → Arco 组件；版本/回收站/备份表 size small；摘要面板 fade |
| login / setup / change-password | 审计后基本已是 Arco 原生；仅删除 SetupView 重复 `.form-alert` |
| entrance | `EntranceGateCard` 去 `:bordered=false` 与右栏自绘卡面 |

## 验证

```text
lint-web                     → 0 violation
pnpm typecheck               → pass
node --test scripts/*.test.mjs → 351/351 pass
pnpm build                   → pass
Go make build                → pass
```

## 部署

```text
版本   0.2.0-dev（built 2026-12-11T03:54:34Z）
备份   /root/deploy-backup-20261211-115614
状态   panel/agent active；healthz ok；nodes_online=1；db=ok
```

## 已知取舍

1. **画布变灰**：Arco 默认 canvas 是 `--color-fill-2`，这正是无边框/带边框卡片的基准色。若产品坚持白底，改 `styles.css:44` 一行回 `--color-bg-2`，但卡片边界会重新需要设计。
2. **卡片圆角**：Arco Card 默认 2px（`--border-radius-small`），不再是自定义 8px。
3. **表格密度**：Arco 默认约 40px 行高/14px 字号；密集页已按需传 `size="small"`，未恢复全局 44px 覆盖。
4. **例外组件**：`UiPageTabs`、`StatusTag`、`ChartCard` 内部、文件树、终端、AI 聊天、代码块保留自定义——Arco 没有等价能力或属于业务语义。
5. **预览页** `/design/arco` 仍是唯一 lint 例外：它故意展示原生 Arco 标签/类名，用于对比。

## 追加：应用商店页头与满宽（2026-12-11 14:34）

- 删除 appstore 的 `PageHeader`：桌面标题视觉隐藏，只剩一个 disabled 的“更新索引”主按钮，像孤立控件。
- “更新索引”移入 `IndexStatusBar`，仅 `status.configured` 时显示可用按钮；未配置时由 `StoreNotices` 解释，不再渲染禁用主按钮。
- `store-workbench` / `store-filter-row` / `store-content` / `app-grid` 明确 `width:100%; max-width:none; min-width:0`。
- `scrollbar-gutter: stable` 同时加在滚动内容与固定行（索引条/筛选行/通知），固定行用 `overflow:hidden` 让 gutter 生效；卡片、筛选条、索引条右边缘对齐，不再差 8px 滚动条宽度。
- `.app-grid` 改 `align-items: stretch` + `justify-items: stretch`，同行卡片等高；统一 `--store-gutter` 驱动横向 padding。
- 部署：`2026-12-11T06:32:27Z`，备份 `/root/deploy-backup-20261211-143426`；lint 0 / 352 tests / typecheck / build 通过。

## 追加：/site 运维表格 + 参考式新建弹窗（2026-12-11 15:32）

- 列表：`#before` 增加站点总数 / HTTPS / 30 天内到期 / nginx 就绪 KPI；删除页头重复 nginx 胶囊；证书列改为“剩余 N 天/已过期 N 天”，备份列改为“N 份/无备份”；状态拆为运行环境 / nginx / HTTPS 三枚标签。
- 新建/编辑弹窗：宽度 880；顶部 `UiPageTabs` 静态/PHP/反向代理；标签左 120px、字段右的行布局；顺序 域名 → 备注 → 根目录（默认路径按钮）→ 证书只读提示 → 数据库可选 → PHP/上游 → 高级设置；底部取消/确定（保留次要“预览配置”）。
- 未实现 FTP、Git/Swoole/批量创建、证书创建时签发、数据库账号密码（后端无对应接口）。
- 测试更新：`site-ui.test.mjs` / `site-create.test.mjs`；全量 357 pass。
- 数据缺口：v1 `/api/v1/sites` 不返回每站 `cert_not_after` / `backup_count`，因此证书/备份/KPI 到期数当前显示 `—`；nginx 就绪在 v1 中为 agent-owned，恒为就绪。要显示真实值需扩展 agent API。
- 部署：`2026-12-11T07:30:23Z`，备份 `/root/deploy-backup-20261211-153244`；lint 0 / 357 tests / typecheck / build 通过。

## 追加：站点弹窗去 Tab + 固定高度（2026-12-12 18:31）

- 删除 `CreateWizard` 顶部「静态站点/PHP 站点/反向代理」`UiPageTabs`；运行环境改为 `SiteFormFields` 内的一行 `UiSelect`（标签左/字段右），与参考图一致。
- `UiModal` 增加 `title-align="center"` 与固定 `modalStyle: height: min(760px, calc(100dvh - 48px))`；只有 `.ui-modal-body` 滚动，底部操作条不再随数据库/高级展开而移动。
- `SiteFormFields` 字段顺序：域名 → 备注 → 运行环境 → 根目录 → 证书 → 数据库 slot → PHP/上游 → 高级设置。
- 测试更新：`site-create.test.mjs` 从“runtime tab strip”改为“runtime row”，并断言无 `UiPageTabs`/`setRuntime`、`modalStyle`、中心标题。
- 部署：`2026-12-12T10:29:18Z`，备份 `/root/deploy-backup-20261212-183139`；lint 0 / 366 tests / typecheck / build 通过。

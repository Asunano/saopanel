# 前端 UI 全景与优化准备

> 状态：**只读调研**，未修改任何源码、未改构建产物。
> 基线：**工作区当前状态**（HEAD `9d4a759` + 未提交的前端改动：`git diff --stat web/src` = 65 文件、+4547/−5011，主要是 API 层重写；`web/dist` 已随之重建）。
> 因此本文计数按工作区文件统计，与 HEAD 提交版会有差异；等这批改动提交后再复核一次 §4–§6 的数字。
> 目的：动手优化 UI 之前，先有一张可信的地图——谁负责什么、规则在哪、改一处会连带动哪些文件。
> 计数方式：`grep`/`wc` 在工作区文件上统计；行号会随后续提交漂移，找人时以「文件名 + 函数/类名」为准。
> 变动记录：调研完成到本轮修复之间，工作区又并行删除了「接管」模块（P9-1，含其页面与组件）和数据库旧面板（BackupTab/ManagementTab/CatalogPanel 等），菜单从 16 页降为 15 页；§1/§2/§4/§5/§6 已按当前工作区重算，个别历史故障样例可能指向已删除的文件。
> 读法：先看 §0 结论；要动手时看 §7 候选 + §8 流程；改具体页面查 §5 页面地图 + §9 修改索引。
> 移动端专项：见 §13（2026-12-08 的 390px 截图审查与修复记录）。

---

## 0. 结论先行

1. **设计系统是真的，不是文档口号。** `tokens.ts` 是间距/字号/尺寸/层级/阴影的唯一来源，`styles.css` 发布全局部件面，`components/ui` 是 Arco 的唯一出口，`lint-web` 现在 **0 violation**。改样式不能写裸 px（spacing/font-size）、不能选 `.arco-*`、不能 `!important`、不能 `themeOverrides`。
2. **页面骨架只剩名义。** `ListPage` 只被 2 处使用；`FormPage`/`DetailPage` **0 处使用**；`templates.ts` 的 `resolveTemplate` **无人调用**。25 个文件直接写 `<UiTable>`，各自拼「卡片 + 工具栏 + 空态 + 页脚」。这是列表页节奏不一致的根因。
3. **重复集中在 scoped CSS。** 本轮已删掉 **90 条**与全局完全相同的 `.hint`/`.mono` 副本（79 个文件）；仍剩 `.hint` **79 处**、`.mono` **49 处**（多为带 `margin`/`font-size` 的变体或组合选择器）、`.search` 16、`.section-title` 9、`.table-wrap` 8、`.table-scroll` 7。views 内联 CSS 从 12,361 行降到 **11,848 行**。
4. **断点没有 token。** 媒体查询里 720px 出现 92 次、900px 16 次、480px 11 次，另有 520/640/768/880/1080/1100/1199/1200/1280/1400/1440/1500/1600；JS 里还有 13 处 `matchMedia` 和 3 处 `innerWidth`（520/1360）。同一句「窄屏」在不同模块指 480、720、1200 或 1600。
5. **空态/加载/错误/确认各三到五套。** `EmptyState`（48 个文件）与 `UiEmpty` 混用；加载有骨架/表格 spinner/文字/用 `UiAlert info` 冒充四种；不可逆操作有 `UiTypedConfirm`、`UiPopconfirm`、`DockerConfirmModal`、手写输入框确认、Redis 内联确认五种。**错误双写本轮已修 7 处**（见 §12）。
6. **桌面端页面没有可见标题。** `PageHeader` 把 `<h1>` 视觉隐藏（≤720px 才显示），且 **`description` prop 声明了但模板从不渲染**——16 个 `<PageHeader>` 调用点全部传了 description，全部被静默丢弃。
7. **已清理一批死代码**（7 个零引用组件 + 3 组死逻辑，见 §12）；`DetailPage`、`FormPage`、`templates.ts` 仍保留——它们有测试断言，删不删要单独决策。
8. **交付成本要注意**：`web/dist` 提交进仓库并被 `go:embed` 进二进制（2.1 MB）。改 UI 必须重建并提交 `dist`，每次都会带一笔产物 diff——优化项适合按主题成批做，而不是一个像素一次提交。

---

## 1. 工程与技术栈

| 项 | 值 |
|---|---|
| 框架 | Vue 3.5.13（`<script setup>` + TS） |
| 组件库 | Arco Design Vue 2.59.0，**默认主题，无覆盖** |
| 构建 | Vite 5.4，`base: '/'`，单 CSS 文件，无 sourcemap，target es2020 |
| 按需加载 | `unplugin-vue-components` + `ArcoResolver({ importStyle: 'css' })`；`dirs: []` 意味着自家组件必须显式 import |
| 路由 | vue-router 4，`/:module` 单路由 + 动态组件 |
| 状态 | 两个 `reactive` 单例（`state.ts` 的 `session`/`menu`），无 Pinia |
| 图表 | **无图表库**：手写 SVG（KPI 环、柱图、折线图），`MetricChart.vue` 是唯一折线实现 |
| 字体 | 系统字体栈（`tokens.ts` 的 `FONT_SANS`/`FONT_MONO`），无 webfont、无 CDN |
| 国际化 | 无。所有文案硬编码中文 |
| 产物 | `web/dist` 提交，`web/embed.go` `//go:embed all:dist` |

规模（`web/src`，HEAD）：

| 目录 | 文件 | 行数 | 说明 |
|---|---|---|---|
| `views/` | 216 vue | 44,803 | 15 个业务模块 + 登录/初始化/入口 |
| `components/ui/` | 43 vue | 3,542 | 唯一 Arco 出口 + 页面骨架 + 共享部件 |
| `components/shell/` + `components/*.vue` | 15 | 3,184 | 侧栏/顶栏/命令面板/通知/节点 chip 等 |
| `api/` | 20 ts | 8,464 | 模块客户端；错误统一 `{code,message}` |
| `.css` 文件 | 18 | 3,065 | `styles.css` 725 行是全局层 |
| `.vue` 内 `<style>` | 225 | 14,416 | 绝大多数是 scoped |

---

## 2. 运行时链路

```
index.html（boot 遮罩，12s 看门狗）
  └ main.ts：applyTokens() → initTheme() → 401 处理 → mount
      └ router.ts：8s 启动预算内加载 session + modules，超时放行
          ├ /login  /setup（公开）
          └ /  AppShell.vue
               ├ 侧栏：/api/modules 投影（15 页 / 6 组，不硬编码）
               ├ 顶栏：搜索(Cmd/⌘K)、节点 chip、更新、主题、通知、快捷操作
               └ content → ModuleView.vue → 每模块一个 async chunk
```

关键事实：

- **菜单是后端投影**：`internal/panelnav/default.go` 的 16 条是唯一顺序来源；`Group` 依次是 概览 / 站点 / 系统 / 运维 / 安全 / 智能。前端改不了顺序，禁用模块会自动消失。
- **主题**：`body[arco-theme="dark"]`（`theme.ts`），`localStorage['saopanel.theme']`；`index.html` 的 `color-scheme`/`theme-color` 会被同步。
- **403/401**：`setUnauthorizedHandler` 清状态并跳登录带 `next`。
- **响应式（壳层）**：>1200 全宽侧栏（208）；900–1200 图标栏（64）；<900 抽屉 + 汉堡；<720 内容内距 16、面包屑隐藏、页面标题显现；<480 隐藏版本号。
- **页面标题**：>720px 只有面包屑；≤720px `PageHeader` 的 `<h1>` 变为可见。这是有意的取舍，但造成「页面描述无处显示」（见 §6-I）。

---

## 3. 设计系统与硬约束

### 3.1 Token（`web/src/tokens.ts`）

| 常量 | 行 | 值 | 用法 |
|---|---|---|---|
| `SPACE` | 9 | 4/8/12/16/24/32 | `--sp-*`，**唯一允许出现在 padding/margin/gap 的 px** |
| `FONT` | 22 | 12/13/14/16/20/24/28 | `--fs-hint/table/body/section/page/hero/metric` |
| `PAGE` | 33 | 工作区 100%，表单 960 | `--page-max` / `--page-form` |
| `LAYOUT` | 34 | 侧栏 208 / 栏 64 / 顶栏 56 | 壳层几何 |
| `DENSITY` | 35 | 行高 44、表头 40、控件 32/28、页间距 16、页内距 24 | `--row-height` 等 |
| `SIZE` | 52 | 18…560 的 18 档 | `--size-*`，重复几何值的收口 |
| `Z` | 58 | 1…1200 的 16 级 | `--z-*`，禁止裸 z-index |
| `SHADOW` | 80 | card/raised/menu/overlay/drawer/focusRing… | `--shadow-*`，禁止裸 box-shadow（`inset` 除外） |

`applyTokens()` 在 mount 前把上述值写成 `:root` 上的 CSS 变量；所以 `var(--sp-16)` 与 `SPACE[3]` 是同一个数，不靠人记。`--border-radius-round: 999px` 也是在这里补的（Arco 没有 pill 半径）。

### 3.2 `styles.css` 的分区（725 行，全局、非 scoped）

| 行 | 区块 | 内容 |
|---|---|---|
| 1–63 | 基础 | `html/body` 字体与背景、暗色 token 重指向（text-3/4、border、fill-1） |
| 64–95 | 滚动条/选区 | 细滚动条、`::selection` |
| 97–383 | 壳 | `.shell` `.sider` `.brand` `.nav-item` `.topbar` `.content` |
| 385–401 | 认证 | `.form-alert` `.auth-sub` `.auth-foot` |
| 403–487 | 共享原子 | `.stat-grid` `.card-grid` `.stack` `.row` `.mono`(444) `.hint`(486) `.stat-label`(470) `.stat-value`(478) |
| 489–509 | 页级 Tab | 只有 `PageShell` 的直接子级 Tab 吸顶(502)，负边距盖住页面内距 |
| 511–537 | 卡片面 | `.ui-card` 统一 border/radius-large/`--shadow-card`(518) |
| 539–588 | 表格密度 | 表头 40、行 44(584) |
| 590–651 | 焦点环 | `:focus-visible` 统一 2px primary；输入框环画在包装层上（`:has` 兜底） |
| 655–700 | 响应式 | 900 / 720 / 480 |
| 702–725 | 降级 | `prefers-reduced-motion` 全局关闭动效 |

### 3.3 `lint-web` 的九条规则（`web/scripts/lint-web.mjs`）

1. 禁止 `naive-ui` 残留；
2. 禁止 `themeOverrides`；
3. 禁止任何 `.arco-*` 选择器（含 `components/ui` 内）；
4. views 内禁止静态 `style="`（仅允许带 `layout-only` 注释的纯几何）；
5. 禁止 `!important`；
6. `padding/margin/gap/font-size` 只能取 token 值；`border-radius` 只能 small/medium/large/round/circle/scrollbar-radius/0；`z-index` 只能 `var(--z-*)`；`box-shadow` 只能 `none`/`inset`/`var(--shadow-*)`；`font-family` 只能 `var(--font-sans|mono)`/`inherit`；
7. 单 `.vue` ≤400 行，`<script>` ≤200 行；
8. Arco 只能在 `components/ui` 内 import 或写 `<a-*>` 标签；
9. `Ui*` / `a-*` 标签上的每个属性都必须是该组件真正声明的 prop（prop 名从 Arco 自己的 `.d.ts` 里读，见 `web/scripts/lib/arco-props.mjs`）。这条是 `strictTemplates` 的替代品：包装层通过 `$attrs` 转发，而 Vue 的 SFC 编译器无法把 Arco 的 `ExtractPropTypes<…>` 转成运行时 props，一旦包装层声明 props 就会让 `vite build` 失败。规则 9 抓的是同一类 bug：`typ="primary"`、`min="1"`（该写进 `:input-attrs`）、`status`（应为 `error`）、`percentage`（应为 `percent`）。读不出 prop 表的组件（`v-bind="对象"`、无 `.d.ts` 的 `a-textarea`）跳过，不猜。

**盲区（知道它们，才能解释“为什么还有二十来种弹窗宽度”）**：

- `:style`（动态绑定）不受规则 4 约束；
- `grid-template-columns` / `minmax()` 里的 px 不受规则 6 约束（只查 `width/height/flex/flex-basis`）；
- 几何值**重复 ≥3 次**才报错，出现 1–2 次的 232px/520px 合法；
- TS/JS 里的表格列宽、`scroll.x`、模态 `:width="520"` 完全不受检查；
- `components/ui` 自己能写 `.ui-*` 选择器（但仍不能碰 `.arco-*`）；
- 规则 9 只看属性**名**，不看类型：`:percent="字符串"` 不会被拦（那是 `vue-tsc` 的活）。

### 3.4 改 UI 的四条合法路径

| 想改什么 | 改哪里 | 注意 |
|---|---|---|
| 全局节奏、字体、行高、层级、阴影 | `tokens.ts` → `styles.css` | 牵一发动全身，先跑 `lint-web` + 全站手测 |
| 共享部件的外观/行为 | `components/ui/*` | 影响面见 §4；改 wrapper 常意味着改 Arco 用法 |
| 页面布局与页面特有样式 | 该页面 `<style scoped>` | 只放页面私有的布局，别再定义 `.hint`/`.mono` |
| 壳层（侧栏/顶栏/命令面板） | `components/AppShell.vue` + `AppShell.css` + `styles.css` 壳段 + `components/shell/*` | 侧栏结构由 `/api/modules` 决定，不要在前端排序 |

禁止/避免：改 Arco 主题、加第二套组件库、加图表库或 webfont、引 CDN（CSP 是 `default-src 'self'`）。

---

## 4. 共享层清单与影响面

页面骨架与高频部件（文件数 = 直接使用该组件的 `.vue` 文件数，HEAD 统计）：

| 组件 | 职责 | 文件数 | 备注 |
|---|---|---|---|
| `PageShell` | 页面唯一内距/间距/宽度 | 15 | `fill` 让工作区自滚，要求每层 `min-height:0` |
| `PageHeader` | sr-only `<h1>` + 右侧动作行 | 15 | `description/compact/descriptionCollapsible` 未渲染 |
| `ListPage` | header+toolbar+表格+空态+页脚 | **2** | `site/SiteListPanel`、`cron/index.vue` |
| `FormPage` / `DetailPage` | 表单/详情骨架 | **0** | 仅 `templates.ts` 引用；`resolveTemplate` 0 调用 |
| `AuthLayout` | 登录/初始化单卡 | 2 | ≤480 去边框阴影 |
| `UiTable` | 转发 Arco 表格 | 25 直连 | 密度全在 `styles.css:584` |
| `Toolbar` | 三段式动作条 | 23 | ≤720 堆叠；file/terminal 各自造了一套 |
| `TableFooter` | 选中数/总数/页大小/翻页 | 15 | `displayed-only` 用于游标列表 |
| `UiPageTabs` | 页级分类 + 懒挂载 + 横滚 | 11 | 另有 ≥5 处手写 tablist |
| `EmptyState` | 空/筛选空/失败三段式 | 45 | 与 `UiEmpty`（Arco a-empty）混用 |
| `UiEmpty` | Arco 空图转发 | 21 | 无 reason/next/CTA |
| `StatusTag` | 状态词表（tone 闭集 + dot） | 80 | 与 `UiTag`（45 文件）并存 |
| `UiTag` | Arco 标签转发 | 44 | 常被用来表达状态色 |
| `UiSkeleton` | Arco 骨架转发 | 43 | 与文字 loading 混用 |
| `UiModal` | 视口封顶 + body 自滚 | 70 | 宽度由调用方传数字 |
| `UiTypedConfirm` | 输入确认词才启用 | 14 | Docker/Redis/部分站点流程没用它 |
| `UiPopconfirm` | 轻量确认 | 7 | 用于不可逆删除时强度不足 |
| `RowActions` | 行内 ≤2 动作 + 溢出菜单 | 8 | 键盘可达；docker 镜像自造 397 行菜单 |
| `SettingsSection` | 设置分区 + 脏状态 + 保存条 | 12 | settings 的主容器，system/security 不用 |
| `SettingsRow` | label / control / hint 三列 | 10 | 1440 收 hint 列，900 单列 |
| `ChartCard` | 图表外壳（范围/图例/空态） | 3 | 只在 dashboard + monitor |
| `UiButton` / `UiAlert` / `UiCard` | Arco 转发 | 170 / 134 / 45 | `UiCard` 的 `bordered=false` 被全局样式覆盖 |

**改共享层的回归面**：`UiButton`(170) > `UiAlert`(134) > `StatusTag`(80) > `UiModal`(70) > `UiCard`(45) ≈ `EmptyState`(45) > `UiTag`(44) ≈ `UiSkeleton`(43) > `UiTable`(25) ≈ `Toolbar`(23) > `TableFooter`(15) ≈ `UiTypedConfirm`(14) > `UiPageTabs`(11)。`styles.css` 的 `.ui-card`/`.ui-table` 一改，等价于全站。

---

## 5. 页面地图

| 路由 | 入口（行数） | 骨架 | 主要区块 | 窄屏策略 |
|---|---|---|---|---|
| `/dashboard` | `HomeView.vue`(9) → `dashboard/DashboardView.vue`(354) | PageShell fill + PageHeader + UiPageTabs(2) | 资源 KPI 4 卡 → 资产条 → 应用网格 ∥ 网络/磁盘+事件双列；节点页签内 表格 + 5 张节点卡 | <1200 单列；页签 extra 换行 720；`DashboardStatus` <1280 隐藏、<720 隐藏更新时间 |
| `/monitor` | `monitor/index.vue`(87) | PageShell fill + 3 页签 | 概览：Descriptions+节点 chips+快照+1h 图；历史：Toolbar+5 图；告警：KPI+3 面板 | <1100 单列；<720 历史单列且关闭 tooltip |
| `/site` | `site/index.vue`(268) → `SiteListPanel.vue`(376) | **ListPage** + UiPageTabs(运行时分类) | Toolbar(新建/回收站/批量/搜索) + 表格(6 列 → 2 列) + 4 弹窗；`SiteSettingsModal`(250, 1100px, 9 分区自绘左导航) | matchMedia 720 换列，手机隐藏批量选择 |
| `/appstore` | `appstore/index.vue`(394) | PageShell fill + PageHeader | 索引状态条 + 提示 + 筛选 chip + 卡片网格(320px min) + 2 弹窗 | <480 单列 |
| `/database` | `database/index.vue`(72) → `components/DatabaseServers.vue`(270) | PageShell fill + PageHeader | Toolbar(实例选择) + 实例行 + **自绘 4 段 tab** + 库/账号/备份/连接面板 | 720 仅调工具栏，表格靠横滚 |
| `/redis` | `redis/index.vue` → `RedisKeyWorkspace.vue` | PageShell fill + PageHeader | 状态卡（版本/端口·socket/内存/连接/keyspace）+ 两栏(keyspace 1fr ∥ 只读 key 详情 420px) | <1200 右栏变弹窗；<720 工作区 70dvh |
| `/docker` | `docker/index.vue`(318) | PageShell(:fill 视权限) + 6 页签 | 每 Tab = 自绘 WorkSurface + Toolbar + 表格/卡片；总览 = 状态条 + 6 KPI + 最近容器 | matchMedia 720 换列；卡片 <720 单列 |
| `/file` | `file/index.vue`(395) | PageShell fill + PageHeader + 自绘三栏 | 工作区 tab 条 + 树(232px) + 两行工具栏 + 列表/网格；8 个弹窗组件 | <900 树变抽屉、工具栏折叠；<720 列表换卡片 |
| `/logs` | `logs/index.vue`(270) | PageShell :fill + 3 页签 | 源条 + 两栏(tail ∥ 摘要/查询)；归档表单；审计表 | <1100 单列并写死高度 420/520；<720 查询字段占满 |
| `/cron` | `cron/index.vue`(353) | **ListPage** | Toolbar(新建/chip 筛选) + 表格(6 列 → 3 列) + 4 弹窗 | matchMedia 720 换列，手机去「启用」列 |
| `/terminal` | `terminal/index.vue`(390) | PageShell fill + PageHeader | 风险条 + `<pre>` 终端 + 会话头 + 侧栏(320)；侧栏组件实例化两次(桌面/抽屉) | <1100 侧栏隐、按钮出现；<720 底部抽屉 80dvh |
| `/security` | `security/index.vue`(354) + `categories.ts`(188) | PageShell fill + 一级 UiPageTabs + 二级自绘条 | 概览(风险+防护格)、资产、基线、防火墙、SSH、发现、端口、白名单、会话、门禁、审计 | 概览 <1200 单列；二级条 720 横滚；防护格 720 单列 |
| `/system` | `system/index.vue`(118) | PageShell fill + 3 页签 | 概览三卡；服务表；进程表（均 = 卡片+Toolbar+表格+页脚） | matchMedia 720 换列；服务描述行 <720 隐藏 |
| `/ai` | `ai/index.vue`(91) | PageShell(:fill 仅对话) + 6 页签 | 对话(线程 + 历史栏 + 3 抽屉 + 审批弹窗 + 模型弹层)、看板、技能、观测、自动化、模型 | 历史栏需 >1360 且面板 ≥1100；页签懒挂载 |
| `/settings` | `settings/index.vue`(383) | PageShell（非 fill）+ 7 页签 + 右栏 aside | 各分区 = `SettingsSection` + `SettingsRow`；顶部未保存条；右栏仅 ≥1600 | SettingsRow 1440 收 hint、900 单列；aside <1600 消失 |
| 入口（未进菜单） | `EntrancePanel.vue`(22) | PageShell / embedded 卡片 | 入口门禁 | — |
| `/login` `/setup` | `LoginView.vue`(156) / `SetupView.vue`(91) | AuthLayout | 密码 → 2FA 两段；首启建管理员 | ≤480 单卡铺满、去装饰 |

---

## 6. 现状问题清单（按可优化性分组）

### A. 页面骨架名存实亡

- `ListPage` 仅 2 处：`views/site/components/SiteListPanel.vue:166`、`views/cron/index.vue:112`。
- `FormPage`/`DetailPage` 0 处；`components/ui/templates.ts` 的 `resolveTemplate` 0 调用（`ModuleView.vue` 用 `component === '...'` 硬分支）。
- 25 个文件直接 `<UiTable>`，各自重复：「UiCard + Toolbar + Alert + 滚动容器 + TableFooter + EmptyState」约 40–60 行。
- 后果：表格密度由全局统一（44/40），但工具栏间距、空态文案、页脚摘要、横滚提示、移动列切换每个模块各写一套。

### B. 工具类没有下沉（`styles.css` 已有，页面仍复制）

| 类 | 局部定义次数（本轮清理后） | 全局已有 |
|---|---|---|
| `.hint` | **79**（清理前 145） | `styles.css:486` |
| `.mono` | **49**（清理前 79） | `styles.css:444` |
| `.search` | 16 | —（宽度 240/280/300 三种） |
| `.section-title` | 9 | —（4 处 AI 文件逐字相同） |
| `.table-wrap` | 8 | — |
| `.table-scroll` | 7 | — |

且复制时发生变异：有的 `.hint` 只有 `color`（继承父级字号），有的加了 `margin`/`font-size`，同一产品里「提示文字」有两种大小。`CertTab`/`ConfigTab`/`TrashList`/`VersionList` 里还有 `.hint, .hint` 这种重复选择器（本轮已把重复项去掉）。

### C. 断点碎片化

- 媒体查询：720px ×92、900px ×16、480px ×11、640px ×5、1100px ×5、1200px ×5；另有 520/768/880/1080/1199/1280/1400/1440/1500/1600 各 1–2 次。
- JS：13 处 `matchMedia`（site/cron/file/redis/docker/system/security/database）+ `innerWidth` 判定（AI 520/1360、ModelSettings 520）。
- `tokens.ts` 没有 BP 常量，`lint-web` 也不检查 `@media` 数值。
- 后果：`/redis` 的「窄屏」是 1200，`/appstore` 是 480，`/settings` 右栏是 1600，`/site` 是 720。

### D. 窄屏策略四套，互不兼容

1. **表格减列 + JS 换列**：site、cron、system、docker（4 个 Tab）、file、security、database 各自 `matchMedia('(max-width: 720px)')`，列数组写在各自的 `format.ts`/组件里（database/security 的表格没有写换列，仍需手滑）。
2. **视图替换**：file 在 ≤720 从 `FileTable` 换成 `FileCardList`。
3. **右栏转弹窗**：redis <1200 把详情/备份塞进 `UiModal`（同一组件渲染两份 DOM）。
4. **直接隐藏**：settings 右栏 <1600；dashboard 状态条 <1280；终端侧栏 <1100。

### E. 空态 / 加载 / 错误 各三套以上

- 空态：`EmptyState`（48 文件，reason+next+CTA）与 `UiEmpty`（Arco a-empty，一句话）并存，同页混用（`MonitorOverviewTab`、`LogSummaryPanel`、`BackupTab`、`SecurityPorts`、`UsersCard`）。
- 加载：整块 `UiSkeleton`、表格自带 spinner、"正在读取…" 文本、`UiAlert type="info"` 冒充 loading（`SnapshotMetrics.vue`）。
- 错误：原先 5 处「同一错误既 inline 又 toast」已在本轮统一（见 §12）；规则：对话框/内联面板保持打开 → inline；行操作/页面动作 → toast；页面加载失败 → inline。
- 加载：容器卡片视图首屏加载时曾先显示「还没有容器」，本轮已补 `UiSkeleton`（`DockerContainersTab.vue`）。

### F. 不可逆操作的确认五套

| 实现 | 用在哪 |
|---|---|
| `UiTypedConfirm` | cron 删除、system 结束进程、settings 用户删除、docker 宿主安装等 14 文件 |
| `UiPopconfirm` | site 批量移入回收站、备份删除、配置恢复等 7 文件（强度低于同类的 cron 删除） |
| `DockerConfirmModal`（170 行，与 TypedConfirm 字段几乎一致） | docker 5 个 Tab |
| 手写「输入 ID/域名」弹窗 | `SiteSettingsModal`、`BackupTab`、`SiteDatabasesTab`、`SecuritySSHHarden` |
| 内联 arming 面板（无弹窗） | `RedisKeyPane.vue` |

### G. 卡片面与深度不一致

- Docker 有 13 处手写「border + radius-large + bg-2」配方（`grep 'border-radius: var(--border-radius-large)' views/docker`，含 `DockerWorkSurface`、`DockerStatusBar`、`ContainerCard` 与几个弹窗），**没有 `--shadow-card`**；Redis 用 `UiCard` 有阴影。两个相邻模块的深度语言不同。
- `:bordered="false"` 出现 78 次，但 `styles.css:518` 的 `.ui-card.ui-card` 对所有卡片强制加 border → **该 prop 实际是空操作**。想通过它去边框的页面都没有达到目的。
- 统计卡 5 套：dashboard 资源卡（SVG 环 + 28px）、`AssetOverview`（竖分隔 + 24px）、`AlertKpiStrip`（右分隔 + StatusTag）、`AiStatsTab`（每指标一张卡）、`SiteStatsStrip`（`<dl>`，**已是死文件**）。`styles.css` 已有 `.stat-grid/.stat-label/.stat-value`，只有部分页面用。

### H. 死代码与死 prop

**本轮已清理（见 §12）**：`UiTabs.vue`、`SiteStatsStrip.vue`、`NginxStatusStrip.vue`、`SiteRuntimeTabs.vue`、`CronMoreModal.vue`、`AiHeaderActions.vue`、`ai/HistoryModal.vue`；`useCronPage` 的 `moreTask/openMore/historyFromMore/editFromMore`、`useAiChatPage` 的 `historyModalWidth`、`usersModel.roleColor`。

**仍保留、待决策**：

- `components/ui/DetailPage.vue`、`FormPage.vue`、`templates.ts`：零业务引用，但 `p0-workspace.test.mjs`、`ui-shell.test.mjs` 对它们有结构断言；删文件要同步删测试。
- API：`PageHeader` 的 `description` / `descriptionCollapsible` / `compact` 从未渲染；`ListPage` 继续把它们往下传。
- 逻辑：`useAiChatPage.ts` 仍把 `router` 放进返回值，页面未解构（内部仍在用，可只从返回值移除）。

### I. 桌面端页面标题与说明丢失

`PageHeader.vue:17-24` 只输出 sr-only `<h1>` 和 `#extra`。16 个调用点的 `description`（例如 `file/index.vue:205` 的「写操作经审批与快照」、`docker/index.vue:142` 的「写操作、日志与资源读取受白名单和二次确认保护」）全部不显示；`ListPage` 的 `description` 同样。桌面用户对页面的唯一定位是顶栏面包屑。

### J. 尺寸散落

- 弹窗宽度 21 种（`:width` 数字去重后 22 个值，其中 `:width="42"` 是 SVG 柱宽）：520×17、560×12、620×7、640×6、900×5、760×5、720×4、500×4、600×3、580×3、480×3、960×2、460×2，以及 680/700/820/860/920/1080/1100 各 1。
- 表格 `scroll.minWidth` 6 种（316…1220），列宽全是 TS 裸数字，无共享列工厂。
- `:footer="false"` + 自绘 `.actions` 至少 8 处（file 6 个弹窗 + monitor 2 个），与 `UiModal.vue` 的注释（动作放 `footer` 槽、正文单独滚动）相反；手机上确认按钮会随正文滚走。

---

## 7. 优化候选

> 以下是**候选**，不是已定方案。每项都标了改动入口、风险和验证方式，便于逐项决策。

### P0 — 结构性问题（收益最大，先做）

| # | 目标 | 改动入口 | 风险 | 验证 |
|---|---|---|---|---|
| P0-1 | 列表页统一：让 `ListPage`（或抽一个 `ListSurface`）承接 25 个直连 `UiTable` 的页面 | `components/ui/ListPage.vue`；样板先迁 `system/SystemServicesTab`、`SystemProcessesTab`、`docker/DockerImagesTab`、`DockerVolumesTab` | `ListPage` 是 `fill` 自滚模型，部分页面（settings/database）是文档滚动，需保留 escape hatch | lint/typecheck；1440 与 720 截图对比行高、页脚、空态 |
| P0-2 | 清理死代码/死 prop | **部分完成**（§12）：7 个零引用文件 + 3 组死逻辑已删；`PageHeader` 与有测试断言的组件等 P0-3 / 决策 | — | 已过 lint/typecheck/312 tests |
| P0-3 | 决定页面标题语义：桌面显示 `title`+`description`，或彻底删除这两个 prop | `PageHeader.vue`；16 个调用点 | 恢复标题会让每页首屏多 1–2 行，需重看 dashboard/AI 的垂直空间 | 5 个代表页在 1440 下的首屏高度 |
| P0-4 | 断点 token 化 + `useNarrow()`：把 13 处 `matchMedia` 收口，表格换列抽成 helper | 新增 `tokens.ts` BP、`composables/useNarrow.ts`、`components/ui/tableColumns.ts`（名字待定） | 每页的“手机列”取舍不同，helper 只能统一触发点，不能统一列内容 | 逐页 390/720 手测 |
| P0-5 | 状态语汇统一：`EmptyState` 唯一空态；`UiTypedConfirm` 唯一不可逆确认；错误双写治理 | `EmptyState.vue`、`UiTypedConfirm.vue`、各调用点 | `UiEmpty` 有 21 个文件 / 24 处调用，替换需补 reason/next 文案 | 逐页空态截图；`grep 'UiEmpty'` 收敛到 0 |

### P1 — 视觉与密度（在 P0 之上做）

| # | 目标 | 改动入口 | 风险 |
|---|---|---|---|
| P1-1 | 工具类下沉：`.hint`/`.mono`/`.table-wrap`/`.table-scroll`/`.section-title`/`.search` 收进 `styles.css`，删 145/79 处副本 | `styles.css` + 逐文件删除 | scoped 副本特异性更高，删掉后样式可能“变亮/变大”，必须逐页比对，**不要批量 sed** |
| P1-2 | 统计卡统一：5 套 → 1 个 `StatCard`/`StatStrip` | `styles.css:470-484` 或 `components/ui/StatCard.vue`；替换 dashboard/AssetOverview/AlertKpiStrip/AiStatsTab | 数值字号现有 24 与 28 两档，需先定档 |
| P1-3 | 卡片面统一：docker 的 13 处手写配方改用 `UiCard` 或统一 `.panel` 类；修正 `bordered=false` 语义 | `DockerWorkSurface.vue` 及其引用页；`styles.css:518` | 会改变 docker 的深度与圆角，需视觉验收 |
| P1-4 | 弹窗宽度收敛为 4–5 档（480/560/720/900/fullscreen），`UiModal` 增 `size` prop；`:footer=false` 收回 `#footer` | `UiModal.vue` + 21 种宽度调用点 | 个别弹窗内容宽度依赖具体像素（表格/终端），需逐类迁移 |
| P1-5 | 表格密度校验：44px 行高 vs 两行单元格（备份/站点/进程命令行） | `styles.css:584` / 行内容 | 改全局行高会影响所有列表；优先改单元格内容为单行 |

### P2 — 打磨（可分批）

| # | 目标 | 入口 |
|---|---|---|
| P2-1 | 终端深色面板 token 化（`#0b1020`/`#e6edf3`） | `terminal/index.vue` + `tokens.ts` |
| P2-2 | 窄屏 affordance：Redis 行尾可点提示、file 视图切换常驻、dashboard 手机端保留“更新时间” | 各组件 |
| P2-3 | AI 页签懒挂载不刷新：切回看板/技能时旧数据无时间戳 | `ai/index.vue` + 各 tab |
| P2-4 | 图表抽象：KPI 环、柱图、折线三套手写 SVG，先统一进 `ChartCard`，不引图表库 | `DashboardResourceCards`、`AiStatsTab`、`MetricChart` |
| P2-5 | 图标语言：`UiIcon`（Arco，模块图标，9 个页面用）与 `ShellIcon`（本地 stroke，仅壳层）并存；页面不要再引 `ShellIcon`，壳层不要再引 `UiIcon` | 保持现状即可，写进规范 |

---

## 8. 动手流程与回归清单

```bash
# 预览（前端热更；/api 代理到 8080）
cd web
pnpm dev                          # http://127.0.0.1:5173

# 另开一个终端跑后端。-dev 只在 dev 构建里存在（build tag dev），可跳过登录
make build-dev && ./bin/saopanel -dev

# 提交前
cd web
node scripts/lint-web.mjs         # 必须 0 violation
pnpm typecheck                    # vue-tsc --noEmit
pnpm build                        # 写 web/dist（2.1MB）
git add web/dist                  # dist 是提交物，必须与 src 同一次提交
```

手测矩阵（每次 UI 改动至少覆盖）：

| 维度 | 取值 |
|---|---|
| 宽度 | 390（手机）、720、900、1200、1440 |
| 主题 | light / dark（暗色下看 border、text-3/4、表格 hover） |
| 键盘 | Tab 焦点环、Esc 关闭、⌘K 命令面板、抽屉焦点陷阱 |
| 动效 | `prefers-reduced-motion` 下无动画 |
| 高度 | 600px 高的视口下弹窗底部按钮仍可见（`UiModal` 封顶） |
| 长内容 | 超长路径/命令行/tag 列表是否撑破表格行 |

`dist` 每次重算，建议把 UI 优化按主题成批提交（例如“列表壳统一”一次、“工具类下沉”一次），避免产物 diff 淹没源码 diff。

---

## 9. 「想改 X → 动这些文件」索引

| 想改什么 | 主要文件 | 连带注意 |
|---|---|---|
| 全局间距/字号/行高/层级/阴影 | `tokens.ts`、`styles.css` | 全站回归；`lint-web` 会读 `tokens.ts` 的 SPACE/FONT |
| 侧栏/顶栏/面包屑/主题切换 | `components/AppShell.vue`、`AppShell.css`、`styles.css:97-383`、`components/shell/*` | 菜单顺序在 `internal/panelnav/default.go` |
| 页面骨架/页头 | `components/ui/{PageShell,PageHeader,ListPage,FormPage,DetailPage}.vue` | 先读 `PageHeader` 的 sr-only 设计 |
| 表格密度/表头 | `styles.css:539-588`、`tokens.ts` 的 `DENSITY` | 影响所有 `<UiTable>` |
| 列表页工具栏/页脚/空态 | `components/ui/{Toolbar,TableFooter,EmptyState}.vue` | 23/15/48 个调用点 |
| 页级分类 Tab | `components/ui/UiPageTabs.vue` | 另有 database/docker-alert/file 等手写 tablist，需一起看 |
| 弹窗/确认 | `components/ui/{UiModal,UiTypedConfirm,UiPopconfirm}.vue` | 21 种宽度、5 套确认 |
| 某模块列表 | `views/<module>/index.vue` + `components/*` | 见 §5 表 |
| dashboard 卡片与网格 | `views/dashboard/*`（13 文件 3.7k 行） | 5 张 Node*Card 同构，可先抽壳 |
| AI 聊天 | `views/ai/index.vue`、`components/AiChatTab.vue`、`ChatThread/ChatComposer/ChatHeader/ModelPanel`（5 个独立 .css） | 审批在 `components/ai/ApprovalModal.vue` |
| 站点设置弹窗（9 分区） | `site/components/SiteSettingsModal.vue` + `SiteSettingsModal.css` + `site/detail.vue` + `site/index.vue:45-51` | 分区键写了 3 遍，加 tab 要同改 |
| 文件管理器三栏 | `views/file/index.vue` + `index.css` + `FileToolbar` + `FileTable` + `FileTreePane` | 视图切换/树抽屉/工具栏折叠三处联动 |
| Docker 六个 Tab | `views/docker/index.vue` + 各 `Docker*Tab.vue` + `DockerWorkSurface` | 卡片面配色/深度是自绘的 |
| 安全二级导航 | `security/categories.ts` + `security/index.vue` + `SecuritySubTabs.vue` | 改键名要照顾 `LEGACY` 旧链接 |
| 设置分区 | `settings/index.vue` + `SettingsSection/SettingsRow` + 各 `*Card.vue` | 脏状态靠 `useSettingsDirty.ts` 跨组件登记 |
| 移动端策略 | 各页 `matchMedia` + `@media`；未来 `useNarrow()` | 先定「换列 / 卡片化 / 抽屉」三选一规则 |

---

## 10. 待决策 / 待验证

**需要产品/技术决策**

1. 页面标题与描述是否在桌面显示（P0-3）？这决定 `PageHeader` 的 API 去留，也影响 15 个页面的首屏。
2. `ListPage` 是否作为唯一列表骨架？还是承认两种滚动模型（fill 工作区 / 文档流），拆成 `ListSurface` + `ListPage`？
3. 空态是否强制三段式（title/reason/next/CTA）？`UiEmpty` 保留还是删除？
4. 状态标签的边界：`StatusTag` 表达状态，`UiTag` 只做分类/计数？现在 `UiTag` 45 个文件里有一部分在表达状态色。
5. 图表：继续手写 SVG（现状 3 套），还是允许一个极小图表库？README 写的是 “chart-free dashboard”，与现状已有偏差。
6. `:bordered="false"` 的语义：删除该 prop，还是让 `styles.css` 尊重它？

**需要在真机/浏览器验证**

1. 44px 行高下多行单元格的实际撑高（站点状态格、备份时间、进程命令行）。
2. `redis/index.vue` 的 `.redis-page{height:auto}` 与 `.page-shell-fill{height:100%}` 同特异性，最终由注入顺序决定——<720 是否真的解除高度锁定。
3. `logs/index.vue` 在 <1100 写死 520px 侧栏高度，手机首屏是否被顶掉。
4. `terminal` 的 1px 隐藏 textarea 在 iOS 软键盘下的可视区表现；`ModelPanel` 60vh 与键盘叠加。
5. 深色模式下 `rgba(var(--primary-6), 0.1)` 选中态、`rgba(...,0.12)` 状态底色的对比度。
6. AI 页签懒挂载 + 切回旧数据，是否需要 `watch(tab)` 重取。

---

## 11. 相关文档

| 文档 | 关系 |
|---|---|
| `web/README.md` | 前端规则的最权威说明（构建、UI 层、消息规则、无 CDN）；其中「三种页面骨架」与现状不符（见 §6-A） |
| `docs/plan/11-开发入口与代码地图.md` | 全仓开发入口；§3.7 是前端改动流程 |
| `docs/plan/05-实现启动包.md` | M0 阶段的前端约束来源 |
| `docs/plan/01-架构详设.md` | BFF / agent / 页面职责边界 |
| 本文档 | UI 优化的第一入口；改动结构后请同步更新 §4–§6 的计数 |

---

---

## 12. 本轮已修复（2026-12-07，未提交）

| 类别 | 改动 | 涉及文件 |
|---|---|---|
| 死代码 | 删除 7 个零引用组件 | `components/ui/UiTabs.vue`；`views/site/components/{SiteStatsStrip,NginxStatusStrip,SiteRuntimeTabs}.vue`；`views/cron/CronMoreModal.vue`；`views/ai/components/{AiHeaderActions,HistoryModal}.vue` |
| 死逻辑 | 删除 cron 的 `moreTask/openMore/historyFromMore/editFromMore`、AI 的 `historyModalWidth`、`usersModel.roleColor` | `views/cron/useCronPage.ts`、`views/ai/useAiChatPage.ts`、`views/settings/components/usersModel.ts`、`components/ui/index.ts` |
| 错误双写 | 7 处「同一失败报两遍」收敛为一条：对话框/内联面板保持打开则 inline，行操作/页面动作则 toast，页面加载失败则 inline。`UpdateDialog` 保留「状态标签 + toast」——它 inline 的只是状态词，不是同一条消息 | `SystemServicesTab.vue`、`AlertEventsPanel.vue`、`DockerContainersTab.vue`、`RedisKeyPane.vue`（改用 `describeApiError`）、`UpdateCard.vue`、`AppServiceList.vue`、`DockerAccessSettings.vue` |
| 空态误报 | 容器卡片视图首屏加载时显示骨架，不再先报「还没有容器」；顺手合并重复的 `.cards-scroll` | `views/docker/components/DockerContainersTab.vue` |
| CSS 债务 | 删除 90 条与全局完全相同的 `.hint`/`.mono` 副本（79 个文件）；修 4 处 `.hint, .hint` 重复选择器；修复过程中发现的 4 处组合选择器残留（ContainerTable / SnapshotMetrics / ServerUnregisterDialog / LogsTab） | 见 `git diff web/src` |
| 测试契约 | docker 测试改为断言「失败只报一次」并带容器名 | `web/scripts/docker-ui.test.mjs` |
| 产物 | `web/dist` 已重建（`pnpm build`） | `web/dist` |

验证（全部在工作区跑过）：

```text
node scripts/lint-web.mjs                 → 0 violation
pnpm typecheck (vue-tsc --noEmit)         → 通过
node --test scripts/*.test.mjs            → 303/303 pass
pnpm build                                → 成功（dist 2.1MB）
postcss 解析全部 284 个样式文件            → 0 syntax error
```

验证方式说明：CSS 去重只删「声明与全局规则逐字相同」的规则，不删带 `margin`/`font-size`/`overflow-wrap` 的变体；为防组合选择器被误删，事后用 postcss 全量解析 + 对 6 处「组末选择器」逐个人工核对并修复。

**仍未处理（需要你拍板后继续）**：

1. `PageHeader` 的标题/描述语义（16 个调用点，§6-I）。
2. `DetailPage`/`FormPage`/`templates.ts` 去留（有测试断言）。
3. `ListPage` 是否作为统一列表壳（§7 P0-1）。
4. 空态与不可逆确认的统一策略（§7 P0-5）。
5. 断点 token + `useNarrow()`（§7 P0-4）。
6. `.hint`/`.mono` 剩余 79/49 个变体的归一（需逐页比对，P1-1）。

---

---

## 13. 移动端审查（2026-12-08，390×844 截图）

审查对象：手机上实际打开的 AI 助手、安全、终端、文件四页（iPhone 浏览器，截图 1164×2560 ≈ 390 CSS px）。

### 13.1 已修

| # | 问题（截图证据） | 改法 | 文件 |
|---|---|---|---|
| 1 | 文件页节点行：「节点」被挤成竖排两行，右侧说明再占 3 行 | 标签 `white-space: nowrap`；选择器 `flex: 1`；≤720 隐藏长说明 | `views/file/index.vue` |
| 2 | 文件工具栏 5 行按钮，搜索框被挤成一条 0 宽的空框 | ≤720 改为 3 行：导航+路径 / 搜索 / 可横滑操作条；隐藏「隐藏文件」「视图」开关；按钮统一 32 高 | `views/file/components/ExplorerToolbar.vue` |
| 3 | 文件表格 7 列固定宽度总和超过屏宽，名称列被挤成 0，只剩大小/类型/时间 | `.name` 改为 `width: auto`；≤720 只保留 名称 + 修改时间（JS 判窄，首帧不闪宽表）；时间用短格式 | `ExplorerList.vue`、`useFileExplorer.ts`（新增 `formatTimeShort`） |
| 4 | 文件树在手机上最高可占 38vh，展开后把列表推走 | ≤720 上限 160px，树内滚动 | `ExplorerTree.vue` |
| 5 | 文件底部状态栏三段时间不换行，被安全区裁掉 | `flex-wrap: wrap` + 行间距 | `views/file/index.vue` |
| 6 | 终端风险条 3 行，把终端推到首屏以下 | ≤720 只留标题 + 一句短警告（「命令以 agent 权限直接运行…」），长说明与运行用户提示隐藏，全文仍留在 `title`；内距收紧 | `views/terminal/terminal.css`、`terminal/index.vue` |
| 7 | iPhone 底部 home indicator 压住输入框/按钮 | `PageShell`、`AuthLayout`、`UiModal`、`ShellDrawer`、`ChatDrawer`、终端抽屉统一加 `env(safe-area-inset-bottom)` | 见各文件 |
| 8 | iOS Safari 聚焦 14px 输入框会整页放大 | ≤720 表单控件字号升到 `--fs-section`(16px)，控件高度仍由 density token 控制 | `styles.css` |
| 9 | 文件列表首帧先渲染宽表，再切窄屏列 | `narrow` 初值直接读 `matchMedia`，不再等 `onMounted` | `ExplorerList.vue` |
| 10 | 手机上双击打开文件/目录不可靠（iOS 不保证 `dblclick`） | ≤720 单击名称即打开（目录进入、文件预览），复选框仍负责多选；行加 `touch-action: manipulation` | `ExplorerList.vue` |
| 11 | 图表在手机上关闭了 tooltip，读不到点值 | 轻点曲线固定读数、再点同一点取消；鼠标仍走 hover；tooltip 左右夹取 12%–88% 防溢出 | `MetricChart.vue` + `MetricChart.css` |
| 12 | 设置/安全的两张表在手机上只能横滚 | 新增 `useNarrow()`；API 密钥表只留 前缀/角色/操作，端口表只留 绑定/进程 | `composables/useNarrow.ts`、`APIKeysCard.vue`、`SecurityPorts.vue` |
| 13 | 360px 顶栏放不下 7 个控件 | ≤480 收紧间距，并把「检查更新」图标移入设置页（同一入口仍在设置→更新） | `AppShell.css` |
| 14 | AI 输入框聚焦后被 iOS 键盘遮住 | 聚焦后把 composer `scrollIntoView({block:'nearest'})` | `ChatComposer.vue` |
| 15 | 文件页手机端丢了「隐藏文件」开关 | 操作条末尾补一个紧凑的「隐藏项：显示/隐藏」 | `ExplorerToolbar.vue` |
| 16 | settings 用户表、logs 审计、monitor 规则/事件表在手机上只能横滚 | 统一改用 `useNarrow()`：用户表留 用户/角色/操作（RowActions），审计留 时间/事件/详情，规则留 规则/级别/启用/操作，事件留 时间/规则/状态/操作 | `UsersCard.vue`、`AuditPanel.vue`、`AlertRulesPanel.vue`、`AlertEventsPanel.vue` |
| 17 | 规则表与事件表各带一份相同的指标/级别词表 | 抽到 `views/monitor/labels.ts`，两张表共用 | `labels.ts` |
| 18 | 回收站与计划任务历史两个弹窗里的宽表（1030/820）仍横滚 | 同样用 `useNarrow()`：回收站留 原路径/操作，任务历史留 状态/开始/耗时/输出 | `FileTrashModal.vue`、`CronHistoryModal.vue` |
| 19 | 文件页「视图」下拉和节点下拉仍然整行显示、隐藏规则失效 | **根因**：Arco Select 是 `inheritAttrs:false`，`class` 被绑到内部 view，外层组件的 scoped `data-v` 匹配不到 `.view[data-v]`；改为在外层包一层 `span` 再控制宽度/隐藏（终端三个目标下拉同样处理） | `ExplorerToolbar.vue`、`file/index.vue`、`terminal/index.vue` + `terminal.css` |
| 20 | 文件页手机上目录树仍占约 160px | ≤720 直接隐藏目录树；导航靠面包屑/上一级，回收站在操作条里 | `ExplorerTree.vue` |
| 21 | AI 输入框底栏两行：左边「深度思考/附件」、右边「模型/发送」，中间空 | 「附件」移入右侧组，手机上只留图标；模型+发送+附件同一行，composer 少一行 | `ChatComposer.vue` + `ChatComposer.css` |
| 22 | 文件页上半部分占掉约 360px：标题 + 节点行 + 树 + 导航/路径各占一行 | 手机上隐藏重复的节点行（顶栏 NodeChip 已选同一状态）；工具栏第一行改 CSS grid：4 个历史按钮 + 面包屑强制同一行，搜索独占第二行，操作条第三行；目录树已在上一轮隐藏 | `file/index.vue`、`ExplorerToolbar.vue` |
| 23 | 文件级操作（复制/重命名/删除…）全挤在工具栏，每一行反而没有入口 | 表格新增最右「⋯」列，目录和文件都有；点开复用 `ExplorerContextMenu`，手机上从浮层改为**底部 sheet**（68dvh 可滚、带遮罩、安全区）；点击「⋯」会先选中该行，菜单动作对当前选择生效。工具栏只留全局动作（新建/上传/粘贴/回收站） | `ExplorerList.vue`、`ExplorerContextMenu.vue`、`ExplorerToolbar.vue`、`useExplorerPage.ts` |
| 24 | 行内菜单与工具栏批量条重复：选 1 项时两处都出现复制/重命名/删除；条目菜单里还重复了工具栏的「粘贴」 | 批量条只在 `selectedCount > 1` 时出现并改名为「批量操作」；选中 1 项只走行内「⋯」；「粘贴」只保留在工具栏和空白处右键菜单，条目菜单不再重复 | `ExplorerToolbar.vue`、`ExplorerContextMenu.vue` |
| 25 | 全站约 10 处 `UiSelect` 的宽度/隐藏 class 不生效（dashboard 节点卡、logs 来源、monitor 筛选、docker shell、settings 对象浏览…） | `UiSelect` 内部包一层 `span.ui-select`：class/style 落在根节点，其余 attrs/事件仍传给 `a-select`；各页原本写的 160/220/280/150/130 等宽度开始生效 | `components/ui/UiSelect.vue` |
| 26 | 安全二级 Tab 在 720–1100 换行，与 `UiPageTabs` 的横滚不一致 | 断点收到 1100，统一横滚并隐藏滚动条 | `SecuritySubTabs.vue` |
| 27 | dashboard 手机端 4 张 KPI 单列，四张卡占掉约 600px | ≤720 改 2 列，缩小卡间距与数值字号；仍保留圆环和状态标签 | `DashboardResourceCards.vue` |

### 13.2 仍未处理的移动端债（按优先级）

1. **AI 输入框与软键盘**：现在只做聚焦后滚动兜底，未接 `visualViewport` 计算真实遮挡高度；长对话仍需真机验证。
2. **终端隐藏 textarea**：1px 输入框在 iOS 上的聚焦滚动/可视区表现未真机验证。
3. **文件页「视图」开关**：手机端仍隐藏（详情列已被裁成名称+时间，等同列表视图），保留与否需要产品决定。
4. **列工厂**：现在每张表各自维护 `desktopColumns/mobileColumns`，共 10 余张；下一步可把「窄屏取哪几列 + minWidth」抽成 `defineColumns()`，减少继续漂移。
5. **本轮未逐页看的**：logs 在 <1100 的单列面板仍固定 420/520px、docker 各 Tab 工具栏未做文件页那种三行压缩、appstore/database 的筛选行在窄屏仍是多行；需要截图再判断是否值得改。

### 13.3 移动端手测清单

- 宽度 360 / 390 / 430；横屏 844×390。
- iOS Safari + Android Chrome：输入框聚焦是否缩放、键盘是否遮住输入框。
- 安全区：带 home indicator 的机型上，composer / 弹窗 footer / 抽屉底部是否可点。
- 深色模式下表格 hover、状态色、遮罩。
- 文件页：根目录 / 深层目录 / 搜索 / 多选 / 横滑操作条。
- 终端：连接/断开、全屏、侧栏抽屉、软键盘。

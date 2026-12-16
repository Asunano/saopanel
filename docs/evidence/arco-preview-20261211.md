# Arco 原生预览页（2026-12-11）

## 目的

把“当前自定义皮肤”和“Arco 默认主题”放到同一浏览器里对比，不先动生产页面。

## 入口

- 路由：`/design/arco`（登录后打开；也可从「设置」页头「Arco 原生预览」进入）。
- 公开路由，已登录不会被守卫弹回首页；未登录可直接打开做视觉检查。

## 内容

全部使用 `<a-*>` 原生组件，经 `unplugin-vue-components` + `ArcoResolver` 按需导入：

- `a-layout` / `a-layout-sider` / `a-layout-header` / `a-layout-content` / `a-layout-footer`
- `a-menu` / `a-menu-item` / `a-sub-menu`
- `a-tabs` / `a-tab-pane`
- `a-card`、`a-statistic`、`a-progress`
- `a-table` + 行选中联动详情卡
- `a-button`、`a-tag`、`a-alert`、`a-badge`、`a-avatar`、`a-space`
- `a-modal`、`a-dropdown` / `a-doption`、`a-tooltip`
- `a-radio-group` / `a-radio`

页面不含 `.ui-card`、`.ui-table`、`UiPageTabs` 等包装，不加载 `styles.css` 的卡片/表格表面覆盖。

## 字体/平滑对比

右下角浮动条：

- **Arco 字体**：`Inter, -apple-system, BlinkMacSystemFont, PingFang SC...`
- **系统字体**：当前面板的 `--font-sans`
- **抗锯齿 / 清晰**：切换 `-webkit-font-smoothing: antialiased` 与 `auto`

用途：判断“模糊感”来自字体栈、Arco 默认的 antialiased，还是当前页面动效/缩放假象。

## 动效对比

- 原生 Modal 遮罩/缩放/淡入；
- 原生 Dropdown 浮层；
- 原生 Tooltip；
- 原生 Tabs ink bar；
- 表格行点击 → 下方选中详情卡联动（无自定义 Transition）。

当前生产页的页面切换、Tab 淡入、骨架屏、卡片 hover 都是自定义动画；预览页刻意不加载它们。

## 部署

```text
版本   0.2.0-dev（built 2026-12-10T16:31:03Z）
备份   /root/deploy-backup-20261211-003308
验证   healthz 200、nodes_online=1、db=ok、panel/agent active
```

## 说明

预览页保留在 `src/views/design/ArcoPreview.vue`，是 `lint-web` 的**唯一显式例外**：它需要原生 `<a-*>` 标签、内联几何和 Arco 类名，才能真实展示库的默认外观；生产视图仍按原有规则检查。

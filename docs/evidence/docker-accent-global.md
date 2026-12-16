# Docker UI 跟随全局主题色（2026-12-11）

## 目的

P10 的 Docker 页面此前沿用了 1Panel 参考实现的**绿色强调色**（`--success-6`），
不跟随面板全局主题。本次只做「非语义绿色强调 → 全局 primary token」的替换，
不改布局、不新增组件、不重设计；语义状态色（运行中/健康/成功、状态点、
toast success、danger/warning）一律保留。

全局主色使用 Arco 的 `--primary-6`（`node_modules/@arco-design/web-vue` 中
`--primary-6: var(--arcoblue-6)`，暗色主题自动切换），与 `styles.css`、
`UiPageTabs`、`StatusTag` 已有的 primary 用法一致。

## 分类规则

| 位置（改前） | 性质 | 处理 |
| --- | --- | --- |
| `DockerTabPanels.vue` `accent="success"` | 强调（页签下划线） | 删除，回落默认 `primary` |
| `DockerContainerCards.vue` CPU/内存 `UiProgress color` | 强调（进度条） | `--primary-6` |
| `DockerContainerCards.vue` `.monitor` 图标、`.value` 数值 | 强调 | `--primary-6` |
| `ContainerTable.vue` `.port-pill` 边框/底色/文字 | 强调（端口标签） | `--primary-6` |
| `ComposeMasterList.vue` `.project-row.is-selected` 边框/底色/名称 | 强调（选中态） | `--primary-6` |
| `DockerOverviewTab.vue` `.stat:hover` 边框、`.stat-icon` 水印图标 | 强调 | `--primary-6` |
| `ComposeTemplateGallery.vue` `.template:hover` 边框 | 强调 | `--primary-6` |
| `DockerStatusBar.vue` `.pulse.on` 背景 | **语义**（daemon 可用脉冲） | 保留 `--success-6` |
| `StatusTag tone="success"`、彩色 `UiTag color="green"`、状态点 | **语义** | 保留 |
| `toast.success`、`UiAlert type="success"`、danger/warning | **语义** | 保留 |

全量检索命令（改动前）：

```bash
cd web/src/views/docker
grep -rn -- "--success-6\|accent=" .
```

共 15 处（14 处 `--success-6` + 1 处 `accent="success"`）；其中 14 处为强调，
1 处（`DockerStatusBar.pulse.on`）为语义。改动后该目录只剩
`DockerStatusBar.vue:82` 一处 `--success-6`。

## 改动文件

- `web/src/views/docker/DockerTabPanels.vue:50-55`：删除原第 54 行的
  `accent="success"`，`UiPageTabs` 使用默认 `accent: 'primary'`。
- `web/src/views/docker/components/DockerContainerCards.vue:198,211`
  （CPU / 内存 `UiProgress color`）、`:305`（`.monitor`）、`:350`（`.value`）。
- `web/src/views/docker/components/ContainerTable.vue:260-263`（`.port-pill`）。
- `web/src/views/docker/components/ComposeMasterList.vue:152-157`（选中行）。
- `web/src/views/docker/components/DockerOverviewTab.vue:288`（`.stat` hover 边框）、
  `:325`（`.stat-icon`）。
- `web/src/views/docker/components/ComposeTemplateGallery.vue:78`（`.template` hover 边框）。

未改动：后端、其他模块、任何布局/间距/字号；无新增 token、无新增样式表。

## 测试更新

`web/scripts/docker-ui.test.mjs`：

- 原 `assert.match(panels, /accent="success"/)` →
  `assert.doesNotMatch(...)`（页签不再覆盖全局强调色）。
- 原 `assert.match(wall, /color="rgb\(var\(--success-6\)\)"/)` →
  断言 `--primary-6`，并新增 `assert.doesNotMatch(wall, /--success-6/)`。
- 新增 `test('docker accents follow the global panel theme')`：
  六个强调文件均不含 `--success-6` / `accent="success"`；
  CPU 与内存两条进度条都是 primary；`DockerStatusBar` 的 `.pulse.on`
  与状态 tone 仍为 success（语义绿，锁定不误改）。

## 验证

```bash
cd web
node --test scripts/*.test.mjs   # tests 353, pass 353, fail 0（docker-ui 44/44）
pnpm typecheck                   # vue-tsc --noEmit，无输出
pnpm lint                        # lint-web: 0 violation(s)
pnpm build                       # ✓ built in 13.61s，docker chunk docker-CZuqzj51.js
```

`web/dist` 因本次 build 重新生成（任务允许）；Go 端未改动，`go test` 不受影响。
未执行 `git add` / `git commit`。

## 人工检查建议

暗色/亮色各看一次 Docker 概览与容器列表：页签下划线、CPU/内存进度条、
端口 pill、Compose 选中行、卡片 hover 描边应随面板主题变色；运行中标签、
daemon 脉冲点、删除/警告提示仍为绿/红/橙色。

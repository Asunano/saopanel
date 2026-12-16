# P10 UI 打磨：Docker 参考式布局与 T10/T12 收口（Agent 5）

> 基准：`9d4a759` + 未提交 P10 工作树。实施日期：2026-12-11。
> 本文只记录实际落地的 UI 变更、验证命令与仍未完成项。
> 没有改后端；没有执行任何破坏性 Docker 操作；没有 `git add/commit`。
> `web/dist` 已由 `pnpm build` 生成（允许 Agent 5 产出）。

## 0. 结论

- **T12 完成**：`index.vue` 拆为 `DockerPageGate.vue` + `DockerTabPanels.vue`；9 个页内标签保持
  `overview / containers / online-images / images / networks / volumes / compose / registries / settings`，
  与参考的 11 入口映射一致（`应用商店`/`网站` 仍在全局导航，不塞进 Docker strip）。
  `index.vue` 150 行，拆分文件 162/106 行。
- **T12 KPI 完成**：总览改为参考的 6 类 `容器 / 编排 / 镜像 / 网络 / 存储卷 / 镜像仓库`，
  三类显示 `system df` 占用；运行中/已停止降为容器卡副标题；仓库数来自
  `listDockerRegistries()`，失败显示 `—`。
- **T10 完成**：Compose 变为左列表 + 右详情；选中项目持久化到 `localStorage`；成员表保留
  短 ID、端口、健康、终端/日志；新增内联项目日志（快照 + tail + 刷新 + 完整日志入口）、
  行号 `.env`/配置文件双 tab 内联编辑器、模板画廊、浏览器本地备注。
- **视觉对齐（保留 saopanel 安全项）**：顶部标签 active 走 `components/ui` 的绿色下划线
  （success token）；资源卡 + 容器卡片墙；容器表格端口 pill；线上/本地镜像、网络、卷、
  仓库表格统一 surface；设置页改为行式（服务/仓库/配置文件/加速URL/proxy）。
  类型化确认、danger 按钮、白名单/策略门、日志跟随、卸载回滚全部保留。
- **未做**：Compose 内联日志的实时跟随（仍由容器日志弹窗提供 SSE）；备注的后端持久化
  （当前仅浏览器）；`跳转目录`；项目备注/模板的服务端持久化；T13/T14 可选余量项。

## 1. 改动清单

### 新增

| 文件 | 行数 | 职责 |
|---|---:|---|
| `web/src/views/docker/DockerPageGate.vue` | 162 | 非 admin / `!enabled` / `!available` 三种门、安装与设置入口、panel.yaml 指引 |
| `web/src/views/docker/DockerTabPanels.vue` | 106 | 9 个 `<template #tab-*>`、徽章、面板事件接线 |
| `web/src/views/docker/composeSelection.ts` | 45 | 选中项目 + 浏览器备注的 `localStorage` 键与读写 |
| `web/src/views/docker/components/ComposeMasterList.vue` | 189 | 左栏：搜索、新建、模板入口、项目行、选中态、空/加载/错误 |
| `web/src/views/docker/components/ComposeDetail.vue` | 232 | 右栏：头部、动作、成员表、日志区、文件区、备注 |
| `web/src/views/docker/components/ComposeLogPane.vue` | 120 | 内联日志快照（tail/刷新/截断提示/完整日志入口） |
| `web/src/views/docker/components/ComposeFilePanel.vue` | 265 | 行号编辑器、配置文件/`.env` tab、仅保存/保存并启动 |
| `web/src/views/docker/components/ComposeTemplateGallery.vue` | 100 | 示例片段画廊，选择后预填编辑器 |

### 修改

| 文件 | 变更 |
|---|---|
| `web/src/views/docker/index.vue` | 150 行外壳：状态读取、URL tab、访问设置、门/面板委托 |
| `web/src/views/docker/components/DockerOverviewTab.vue` | 6 类 KPI、`system df` 占用、卷/仓库计数、资源卡样式、失败 `—` |
| `web/src/views/docker/components/DockerContainerCards.vue` | 参考式卡片：名称+状态点、镜像、创建时间、分隔线、绿色 CPU/内存条、6→3→1 列 |
| `web/src/views/docker/components/ContainerTable.vue` | 端口改为浅绿 pill，避免参考的溢出缺陷 |
| `web/src/views/docker/components/DockerComposeTab.vue` | 300→225 行；双栏壳、选中持久化、移动端列表→详情返回 |
| `web/src/views/docker/components/ComposeEditorModal.vue` | 新建时支持模板预选；保留仅保存/保存并启动区分 |
| `web/src/views/docker/components/DockerMirrorSettings.vue` | 表单改为 `SettingsRow` 行式（加速URL/私有仓库/proxy/no_proxy）；移除参考站 `1ms.run` 文案 |
| `web/src/components/ui/UiPageTabs.vue` | 新增 `accent="success"`，active 绿色下划线由 components/ui 拥有 |
| `web/scripts/docker-ui.test.mjs` | 更新拆分/KPI/Compose 契约；新增 T10 双栏、localStorage、备注、模板、内联日志、`.env` tab、移动端、无品牌字符串、行式设置断言 |

## 2. 之前 / 之后

| 区域 | 之前 | 之后 |
|---|---|---|
| 页面结构 | `index.vue` 362 行，门 + 9 面板 + 设置全在一起 | `index.vue` 150 行；`DockerPageGate` + `DockerTabPanels` |
| 总览 KPI | 容器 / 运行中 / 已停止 / 镜像 / 网络 / Compose | 容器 / 编排 / 镜像 / 网络 / 存储卷 / 镜像仓库，三类带占用 |
| 总览容器 | 卡片墙已有，但卡片是通用资源卡 | 参考卡片：状态点、镜像、创建时间、分隔线、绿色 CPU/内存条 |
| Compose | 单列项目卡 + 弹窗日志/编辑 | 左列表右详情；内联日志、行号 `.env`/配置编辑器、模板、备注 |
| 选中态 | 无 | `saopanel.docker.compose.selected`，刷新保留、项目消失回退首行 |
| 移动端 | 列表/卡片单列 | Compose 列表→详情返回按钮；KPI 6→3→2 列；卡片 6→3→1 列 |
| 设置 | 服务/仓库/路径三行 + 镜像卡套表单 | 服务、仓库、配置文件、加速URL、私有仓库、proxy、no_proxy 均为行式 |
| 标签 active | 默认 primary 下划线 | Docker strip 使用 success 绿色下划线；其它页面不变 |
| 参考品牌 | `DockerMirrorSettings` 含 `docker.1ms.run` 占位 | 全部移除；测试断言不出现 `企业版/需求反馈/AI助手/使用帮助/1ms.run` |

## 3. 保留的 saopanel 安全增强（逐项）

1. 访问策略表单仍由 `DockerAccessSettings` 提供；拆分后仍挂在 `index.vue`。
2. `docker.enabled` / 白名单 / admin / CSRF 路由门未改。
3. 主机安装/卸载卡仍通过 `DockerPageGate` slot 在 disabled/unavailable 时可达。
4. daemon.json 写入、备份、重启验证与 rollback 未改；仅在行式表单里提交同一请求。
5. 容器日志 SSE 跟随、暂停、时间戳、下载仍在 `ContainerLogsModal`；Compose 成员日志按钮继续打开它。
6. 容器终端 ticket/shell 未改；Compose 成员“终端”复用同一模态。
7. 容器 stats 模态保留。
8. inspect 脱敏环境变量表保留。
9. 镜像 pull/build/load/push/export/prune 流程未改。
10. 四类 prune 的类型化 `PRUNE` 未改。
11. Compose“仅保存”与“保存并启动”在弹窗和新的内联编辑器里都保留。
12. Engine `system df` 卡保留，并新增在 KPI 占用文案。
13. 720px 断点继续覆盖：标签条横滚、Compose 折叠、KPI/卡片降列、设置行换行。
14. 托管应用来源徽章、健康、重启次数仍在容器表/卡片。

## 4. 验证

最终门（本工作树，2026-12-11）：

| 检查 | 命令 | 结果 |
|---|---|---|
| 类型 | `cd web && pnpm typecheck` | **PASS** exit 0 |
| 前端纪律 | `cd web && node scripts/lint-web.mjs` | **0 violation** |
| Docker UI 契约 | `cd web && node --test scripts/docker-ui.test.mjs` | **42 pass / 0 fail** |
| 前端全量 | `cd web && node --test scripts/*.test.mjs` | **351 pass / 0 fail** |
| 构建 | `cd web && pnpm build` | **PASS**（`web/dist` 生成） |

说明：运行开始时全量套件有 2 条非 Docker 的既有失败（`site-ui` 的 `server selection ...`
与 `site database tab ...`），与本任务无关；收口时并行工作树已使其转绿，最终全量为
351/351。Docker 契约新增 3 条测试（T10 工作台、安全 chrome/品牌、行式设置），原 39 条更新后仍全绿，
没有删断言或放宽确认词。

`web/dist` 摘要：`docker-p5hZ7eGu.js` 205.97 kB；其余按路由分包，`built in 23.49s`。

## 5. 未完成 / 需要后续

1. **备注持久化**：当前备注只写 `localStorage`（明确标注“仅保存在此浏览器”）。若要跨浏览器/
   多人可见，需要协议新增 `note` 字段 + 存储位置；本轮按“无后端改动”约束未做。**报告为后端需求。**
2. **Compose 内联日志跟随**：内联区是快照（tail + 刷新 + 完整日志入口），实时跟随仍在容器
   日志弹窗；计划把 B20 列为 P3，未纳入。
3. **`跳转目录`**：文件模块没有 `?path=` 深链，未做；设置页提供配置文件路径复制作为替代。
4. **Compose 模板服务端持久化 / 项目备注服务端字段**：纯前端模板与浏览器备注已够用，未改协议。
5. **T13 日志切割 / T14 设置其余只读行**：计划中的可选余量项，未做。
6. **批量删除 Compose 项目**：计划明确不做（破坏性批量）。
7. 未做真实浏览器/Playwright 走查；所有视觉契约是源码级 + 构建级验证。无 Docker 真机操作。

## 6. 回退

- 页面拆分：删除 `DockerPageGate.vue`/`DockerTabPanels.vue`，把 `index.vue` 恢复到旧模板即可；
  状态读取、事件 emit、URL tab 行为不变。
- 总览 KPI：只回退 `DockerOverviewTab.vue` 的 `kpis` 计算和模板；后端读接口不变。
- Compose 工作台：`DockerComposeTab.vue` 回到单列列表，`ComposeDetail/MasterList/LogPane/
  FilePanel/TemplateGallery` 可整组删除；`composeSelection.ts` 只是浏览器偏好，不影响数据。
- 行式设置与标签 accent：分别只改 `DockerMirrorSettings.vue` 与 `UiPageTabs.vue` 的一个 prop/样式块。

# P11 前端集成复核：双栏新建 / Compose / 单容器 bind_root

- 日期：2026-12-11
- 范围：`web/src/views/docker` 的新建容器外壳、单容器表单、Compose 表单与编辑弹窗、
  容器/镜像入口、`api/docker.ts`、前端契约测试
- 工作树：`/root/work/saopanel-git`（与 P11 后端 agent 共享脏工作树）
- 未做：后端、deploy、真实 Docker、浏览器目检、`git add`/`git commit`

## 1. 结论

P11 前端集成可以交付部署（前端部分）：

| 检查项 | 结果 | 说明 |
|---|---|---|
| 双栏只显示一种表单 | PASS | 左栏导航；右栏 `v-if`/`v-else`，DOM 同时只有一个表单 |
| Compose 端到端 | PASS | 项目名、默认/自定义目录、YAML、`.env`、pull、仅保存/保存并启动、失败不关窗 |
| 单容器 bind_root | PASS | 默认预览、用户覆盖、相对 bind 解析预览、无 bind 不创建默认挂载 |
| 容器/镜像入口 | PASS | 容器 tab 触发正常；镜像行 `initialImage` 透传；入口只有一个 Modal |
| 默认路径来源 | PASS | 打开时读 `GET /api/v1/compose/storage`；计划常量只作 API 失败/未返回时的回退 |
| typecheck / lint / tests / build | PASS | 见 §5 |

本次复核在既有 P11 前端实现上修了两处：

1. Compose 仅保存不再把 `pull` 发给后端；只有 `up=true` 且勾选 pull 时才发送。
   后端本来也会忽略 only-save 的 pull，但少发一个与动作不符的字段后，请求语义和
   `ComposeEditorModal` 一致。
2. `ComposeCreateForm` 的“实际项目目录”判定不再只依赖本地复选框。编辑弹窗先挂载
   空 draft、再从 agent 填入 `working_dir` 时，自定义目录的 YAML 相对 bind 预览现在
   使用实际目录，而不是 `default_dir`。

本次未改后端。发现的 plan/API 差异与后端风险见 §4。

## 2. 改动文件

| 文件 | 改动 |
|---|---|
| `web/src/views/docker/components/CreateContainerModal.vue` | `submitCompose` 改为显式 `opts`：`project_dir` 仅在自定义且不等于默认时发送；`pull` 仅在 `up=true` 时发送 |
| `web/src/views/docker/components/ComposeCreateForm.vue` | 新增 `isCustomDir` computed；`effectiveProjectDir` 对“父级已填入的实际目录”与“自定义但空值”都给出正确预览 |
| `web/scripts/docker-ui.test.mjs` | 更新 shell 的 `saveCompose` 契约断言；补充 `initialImage`、单入口单 Modal、`isCustomDir` 断言 |

`CreateContainerModal.vue`、`SingleContainerForm.vue`、`ComposeCreateForm.vue` 是 P11
新增文件；本次改动叠加在共享工作树的既有实现上。未修改
`ComposeEditorModal.vue`、`DockerCreateEntry.vue`、`DockerContainersTab.vue`、
`api/docker.ts`（仅复核）。

## 3. 逐项核查

### 3.1 双栏切换只渲染一个表单（PASS）

`CreateContainerModal.vue:212-266`：

```text
aside.mode-side           左栏：创建方式 nav、当前默认位置、简短提示
section.mode-body         右栏：错误 Alert + 当前表单
  SingleContainerForm     v-if="mode === 'single'"
  ComposeCreateForm       v-else
```

- 两个表单是同一个 `section.mode-body` 下的 `v-if`/`v-else` 兄弟分支，不同时存在。
- 两个草稿 `singleDraft` / `composeDraft` 都属于外壳，切换只卸载另一份 DOM，不覆盖数据。
- 子组件用 `:model-value` + `@update:model-value` / `:draft` + `@update:draft` 回写；
  没有对 reactive const 使用 `v-model`。
- `<UiModal :unmount-on-close="true">`：未打开时不挂载表单；镜像表格里每行一个入口也不会
  在页面加载时触发网络列表请求。
- `<760px` 变单列，仍只渲染当前方式。

### 3.2 Compose 模式端到端（PASS）

`CreateContainerModal.vue:90-100,168-201,251-294`、`ComposeCreateForm.vue`：

| 能力 | 实现 |
|---|---|
| 项目名 | `ComposeCreateForm` 的 `project` 字段，grammar 与后端 `NormalizeProject` 一致（1–64，字母/数字开头，`_.-`） |
| 默认项目目录 | 外壳 `composeRootBase + '/' + project`，传给表单的 `defaultProjectDir`；未命名时显示 `<project>` |
| 自定义目录 | 复选框 + 绝对路径输入；等同默认值的路径不会作为 custom 发送 |
| YAML | 大文本域；本地只检查顶层 `services:`，后端仍是权威 |
| `.env` | 独立 tab；空值表示保留现有 `.env` |
| pull | 勾选“启动前 pull”；只在 `up=true` 时随请求发送 |
| 仅保存 | `submitCompose(false)` → `saveCompose(..., up=false, ...)` |
| 保存并启动 | `submitCompose(true)` → `saveCompose(..., up=true, ...)` |

请求契约（`api/docker.ts:1567-1580`）：

```text
body = { yaml, up, env }
if (opts.projectDir) body.project_dir = opts.projectDir
if (opts.pull)       body.pull = true
```

- 与后端 `DockerManageRequest` / `SaveProject` 接受字段一致：`project_dir` 可选，
  `pull` 只在 start 路径执行；`up=false` 不 pull、不 up。
- 外壳现在只在 `up && composeDraft.pull` 时设置 `opts.pull`，与后端注释和
  `ComposeEditorModal` 的语义一致。
- 成功 toast 以响应 `result.started` 为准，不按点击按钮猜测。
- 失败（含 pull 失败）在 `catch` 中只写 `error`，不关闭 Modal；`composeDraft` 未清空，
  YAML/.env 保留。后端 pull 失败先返回，不执行 up。
- 编辑弹窗复用同一 `ComposeCreateForm`，没有第二套 YAML 编辑器；创建/编辑都只有
  一个 `PUT /api/v1/compose/{project}`。

### 3.3 单容器模式（PASS）

`SingleContainerForm.vue`：

| 项 | 行为 |
|---|---|
| 默认 bind 根预览 | 外壳 `defaultBindRoot = bindRootBase + '/' + (name || '<container>')`；`bindRootBase` 来自 storage API 的 `bind_root` |
| 用户覆盖 | “数据根目录”输入写入 `draft.bindRoot`，提交为 `bind_root`；空值省略，后端按解析后的容器名计算 |
| 相对 bind 预览 | `./data:/data`、`data:/data` 解析到 `effectiveBindRoot/data`；绝对源按原路径显示 |
| 无 bind | 不创建默认挂载；文案明确“不填挂载时不会创建任何默认挂载” |
| 提交字段 | `image`、`name?`、`ports`、`env`、`binds`、`bind_root?`、`restart`、`cmd`、`network?`、`memory_bytes?`、`nano_cpus?` |
| 响应字段 | `DockerCreateResult` 已含 `bind_root?`、`resolved_binds?`、`created_dirs?`；当前只用于 API 类型/后端审计，UI 不展示（表单已按同一规则预览） |
| network / limits | 网络仍只列 bridge/overlay 用户网络；内存 6 MiB–1 TiB、CPU 0.01–64 核、两项必须同时填/同时空；与后端 `normalize_create_limits` 一致 |

`bind_root` 本地预检：绝对路径、非 `/`、无 `..`、拒绝 `/var/run`、`/proc`、`/sys`、
`/dev`；与后端 `checkBindRoot` 的前半段一致。相对 bind 的 `..` 越界由 agent 最终拒绝，
前端只做显示预览，不替代后端校验。

### 3.4 容器 tab / 入口（PASS）

- `DockerContainersTab.vue:214` 仍有 `<DockerCreateEntry @created="...reload...">`，
  创建成功会刷新列表并向上发 `changed`。
- `DockerImagesTab.vue:268-270` 传 `:initial-image="imageReference(record)"`；
  `DockerOnlineImagesTab.vue:173-175` 传 `:initial-image="record.pull"`。
- `DockerCreateEntry.vue` 只保留触发按钮和 `CreateContainerModal`；文件内没有
  `createContainer(` 调用，也没有第二个 `<UiModal>`。`initialImage` / `triggerLabel` /
  `triggerSize` / `created` 的对外形状未变。
- `CreateContainerModal` 打开时 `reset()` 用当前 `initialImage` 重建单容器草稿；
  `<container>` 占位只影响预览，真实生成名由 agent 决定。

### 3.5 默认路径常量与 storage API（PASS）

- 打开创建弹窗时调用 `getDockerComposeStorage()`，用响应的 `bind_root` /
  `compose_root` 覆盖两个 `ref`（`CreateContainerModal.vue:66-74`）。
- 计划常量 `BINDS_ROOT` / `COMPOSE_ROOT` 只作为 API 失败/未返回时的回退值，并作为
  未打开弹窗时的初始值；API 成功返回后，左栏预览和表单默认目录都不再使用常量。
- `ComposeEditorModal` 也从同一 API 取 `compose_root`；`DockerComposeTab` 用它显示
  默认 Compose 根和 data-root。
- `getDockerStorage` 是 `getDockerComposeStorage` 的别名，实际请求
  `/api/v1/compose/storage`，没有发明后端不存在的路由。

## 4. 后端 API 差异 / 风险（不在本任务修改）

### 4.1 plan 的 `/api/v1/docker/storage` 不存在

计划 §12.6 写的是 `GET /api/v1/docker/storage`，后端 v1 实际只提供
`GET /api/v1/compose/storage`（模块面另有 `/api/docker/compose/storage`，前端不走；
`P11-backend-compose.md` 也明确说明）。前端按实际后端使用 `compose/storage`，
`getDockerStorage` 只是别名。**这不是前端缺口，也不应为它改后端**；如果后续后端补
`/api/v1/docker/storage`，可把别名改成独立函数。

### 4.2 自定义 Compose 项目目录的后端策略（复核时已加强）

`P11-backend-review.md` 的 F1（High）记录了当时的风险：自定义项目目录可指向任意宿主
目录，删除项目时递归删除该目录。复核当前工作树时，后端已补
`internal/agentcore/docker_compose_dir_policy.go`：保护系统树（`/etc`、`/usr`、
`/var/lib/docker` 等）、面板树、其他项目目录和 symlink；已有目录必须是空目录；
Remove 只删面板文件、非空目录保留并报告，不再 `RemoveAll`。因此 F1 描述的行为不是
当前实现，但仍建议 lead 在部署前用后端 agent 的最新测试复核一次（本任务不改后端）。

前端自定义目录输入只做绝对路径/`..`/`docker.sock`/`/proc|sys|dev` 的快速预检，
不复制后端的完整禁区列表；真正的防线在后端。前端已按接口把 `project_dir` 只发给
新建项目，避免编辑时误改目录。

### 4.3 响应字段未展示

`bind_root` / `resolved_binds` / `created_dirs` 已由后端返回、前端类型已声明、请求
`bind_root` 已透传，但当前成功 toast 只用容器名，未展示解析后的挂载路径。计划
§12.8 没有要求 UI 展示这三个字段；表单已按同一规则预览相对 bind，故未扩大改动。

## 5. 验证命令与结果

工作目录：`/root/work/saopanel-git/web`

```bash
pnpm typecheck
# vue-tsc --noEmit
# exit 0，无输出

pnpm lint              # node scripts/lint-web.mjs
# lint-web: 0 violation(s)

node --test scripts/*.test.mjs
# tests 360
# suites 0
# pass 360
# fail 0

pnpm build
# ✓ built in 14.87s
# dist/ 重新生成（允许的最终 dist）
```

补充：`docker-ui.test.mjs` 本次新增/更新的断言覆盖：

- 入口 `:initial-image="initialImage"`、镜像两条调用方、容器 tab 触发；
- 入口只有一个 `CreateContainerModal`、没有内联 `<UiModal>`；
- `saveCompose(..., opts)`、`project_dir` 仅自定义、`pull` 仅 `up`；
- `ComposeCreateForm` 的 `isCustomDir` 与 `defaultProjectDir` 差异判定。

## 6. 未做 / 复核边界

- 未跑浏览器目检，未跑真实 Docker E2E；本次只做源码、契约测试和构建。
- 未改后端、deploy、daemon.json、迁移脚本。
- 未 `git add` / `git commit`，未部署；`web/dist` 是 `pnpm build` 的最终产物。
- `ComposeEditorModal` 的“编辑已有项目”分支当前没有被 `DockerComposeTab` 调用
  （该 tab 传 `:project="null"`，只用于新建）；表单层仍保留编辑契约，本次只修了该
  分支的自定义目录预览。

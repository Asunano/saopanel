# P11 UI — 新建容器双栏外壳

- 日期：2026-12-11
- 范围：前端 `web/src/views/docker` 的新建容器外壳、单容器表单、入口改造与契约测试
- 未做：Compose 表单/API（由 `p11-ui-compose-form` 负责）、后端、deploy、`pnpm build`、`git add/commit`
- 工作树：`/root/work/saopanel-git`（与其他 P11 agent 共享）

## 1. 结论

「新建容器」现在是双栏 Modal：

- 左栏只放创建方式导航、当前方式的默认存储位置和简短提示，不放表单字段。
- 右栏用 `v-if` / `v-else` 只挂载一种表单，`单容器` 与 `Compose 项目` 不可能同时出现在 DOM 里。
- 单容器字段完整保留，并新增可选 `数据根目录`（`bind_root`）：留空时预览
  `/opt/saopanel/docker/binds/<container>`；有相对 bind 时在表单内显示解析后的绝对路径。
- Compose 模式复用 `ComposeCreateForm.vue`（另一 agent），外壳持有 `composeDraft` 与 footer
  的 `仅保存` / `保存并启动`，调用 `saveCompose(project, yaml, up, env, { projectDir, pull })`。
- `<760px` 退化为上下布局，仍然只渲染当前方式。
- 默认位置优先读 `GET /api/v1/compose/storage` 的 `bind_root` / `compose_root`，失败时回落到
  计划常量 `/opt/saopanel/docker/binds`、`/opt/saopanel/docker/compose`。

## 2. 改动文件

| 文件 | 改动 |
|---|---|
| `web/src/views/docker/components/CreateContainerModal.vue` | 新增：960px 双栏外壳、mode 状态、两栏默认位置、footer 动作、Compose 两条保存路径 |
| `web/src/views/docker/components/SingleContainerForm.vue` | 新增：从 `DockerCreateEntry` 拆出的单容器表单 + `数据根目录` + 相对 bind 预览 |
| `web/src/views/docker/components/DockerCreateEntry.vue` | 改为只保留触发按钮与 `visible`，打开 `CreateContainerModal`；`initialImage` / `triggerLabel` / `triggerSize` / `created` 不变 |
| `web/scripts/docker-ui.test.mjs` | 更新 3 条旧断言指向新组件；新增双栏/单模式/bind_root 预览契约测试 |
| `docs/evidence/P11-ui-create-shell.md` | 本文件 |

未修改（按任务边界）：`ComposeCreateForm.vue`、`ComposeEditorModal.vue`、`api/docker.ts`、后端、deploy。

## 3. 行为细节

### 3.1 外壳与模式切换

```text
CreateContainerModal
├─ 左栏 (aside.mode-side)
│   ├─ nav[role=tablist]：单容器 / Compose 项目（UiButton）
│   ├─ 当前方式的默认位置（<code>）
│   └─ 提示（相对 bind / up -d 语义、草稿保留说明）
└─ 右栏 (section.mode-body)
    └─ v-if mode==='single'  -> SingleContainerForm
       v-else                -> ComposeCreateForm
```

- 两份草稿（`singleDraft` / `composeDraft`）都归外壳所有；切换 mode 只是卸载另一份 DOM，
  草稿留在内存，切回不丢。
- 子组件通过 `update:*` 返回完整草稿，外壳用 `Object.assign` 复制到唯一的 reactive 对象。
  没有用 `v-model:draft="composeDraft"`：编译后是对 reactive const 赋值，运行时会抛
  `Assignment to constant variable`，所以显式用 `:draft` + `@update:draft`。
- `unmount-on-close` 让关闭状态不挂载表单：镜像列表里每一行都可能有一个入口组件，
  否则每行的单容器表单都会在页面加载时请求网络列表。

### 3.2 默认存储位置

| 模式 | 左栏显示 | 来源 |
|---|---|---|
| 单容器 | `/opt/saopanel/docker/binds/<容器名或 <container>>` | `GET /compose/storage` 的 `bind_root`，失败用常量 |
| Compose | `/opt/saopanel/docker/compose/<项目名或 <project>>` | 同上的 `compose_root`，失败用常量 |

- 容器名留空时显示 `<container>`，因为后端才会生成 `sp-<12hex>`。
- 左栏永远显示**默认**根；用户填写的自定义值只出现在右栏对应字段里。

### 3.3 单容器表单：`数据根目录` / `bind_root`

- 字段标签「数据根目录」，placeholder 为当前默认根；留空表示交给后端计算。
- 校验（与后端一致，前端提前拦截）：必须是绝对路径、不能是 `/`、不能含 `..`、
  不能指向 `/var/run`、`/proc`、`/sys`、`/dev`；不合法时 `validate-status=error`
  且提交按钮禁用。
- 相对 bind 预览：

```text
./data:/var/lib/app  ->  /opt/saopanel/docker/binds/<name>/data
data:/data           ->  /opt/saopanel/docker/binds/<name>/data
```

  绝对源不重写、不做预览替换（仍按 www/data 白名单在 agent 侧校验）。
- 文案明确：不填挂载不会创建任何默认挂载；默认根只服务相对 bind。
- 保留原有限制：镜像必填、端口/环境/命令按行、网络只列 bridge/overlay、
  内存与 CPU 必须同时填或同时留空（MiB→bytes、核→NanoCPUs 的换算不变）。
- 提交体包含 `bind_root`（空值省略），字段已由 API 层的 `DockerCreateRequest` 接受。

### 3.4 Compose 右栏与 footer

- 复用 `ComposeCreateForm.vue`，外壳传 `draft`、`default-project-dir`、`busy`，监听
  `update:draft` 与 `valid`；不在外壳重复 YAML 编辑器。
- footer 只在 Compose 模式出现两个动作：
  - `仅保存` → `saveCompose(project, yaml, false, env, opts)`
  - `保存并启动` → `saveCompose(project, yaml, true, env, opts)`
- `project_dir` 只在用户自定义且不等于默认目录时发送；默认目录由 agent 推导，不写成 custom。
- `pull` 原样透传；失败时错误显示在右栏、弹窗不关闭、YAML 不丢。
- 保存中 `busy` 禁用模式切换与所有按钮；成功后关闭并 `emit('created')`。

## 4. 与 `ComposeCreateForm` 的接口

按 `p11-ui-compose-form` 最终实现接入：

- Props：`draft`、`defaultProjectDir`、`busy`
- Emits：`update:draft`、`valid`
- 外壳不依赖其内部暴露方法；`仅保存/保存并启动` 完全由外壳 footer 负责。

## 5. 测试

### 5.1 新增/更新

`web/scripts/docker-ui.test.mjs`：

- 更新：
  - `container create posts the closed spec to the v1 collection`：改为检查
    `CreateContainerModal.vue` 的 `createContainer(request)` 与 `SingleContainerForm.vue` 的字段集。
  - `misc daily UX ...`、`create form sends network and paired limits only when set`：
    断言目标从 `DockerCreateEntry.vue` 改为 `SingleContainerForm.vue`。
- 新增 `create modal mounts one mode at a time and previews both storage roots`：
  - 入口组件不再直接调用 `createContainer`；
  - `SingleContainerForm v-if="mode === 'single'"` / `ComposeCreateForm v-else`，
    两者都位于同一个 `section.mode-body`；
  - `BINDS_ROOT` / `COMPOSE_ROOT` 常量、`<container>` / `<project>` 占位预览；
  - `getDockerComposeStorage` 覆盖常量、`:unmount-on-close="true"`；
  - Compose 两个 footer 动词、`saveCompose(..., { projectDir, pull })`；
  - 显式 `:draft` + `@update:draft="applyCompose"`（禁止 `v-model:draft` 对 const 赋值）；
  - `@media (max-width: 760px)` 单列；
  - 单容器 `数据根目录`、`bind_root` 提交、禁区列表、`effectiveBindRoot` 与相对 bind 预览文案。

### 5.2 执行结果（2026-12-11）

```bash
cd web && node --test scripts/*.test.mjs
# tests 360 / pass 360 / fail 0

cd web && node scripts/lint-web.mjs
# lint-web: 0 violation(s)

cd web && pnpm typecheck
# vue-tsc --noEmit   (exit 0)
```

附加检查：用 `@vue/compiler-sfc` 编译 `CreateContainerModal.vue` 的 inline template，
确认没有对 reactive const 的赋值，`@update:draft` 指向 `applyCompose`。

## 6. 未覆盖 / 留给后续

- 未做 `pnpm build`（按任务由 Agent 5 执行）；未做浏览器目检。
- `GET /api/v1/compose/storage` 失败时只回落常量，不提示用户；默认安装下与后端一致。
- 单容器创建响应新增的 `bind_root` / `resolved_binds` / `created_dirs` 目前只用于后端审计，
  UI 不展示解析后的最终目录（表单已按同一规则预览）。
- Compose 表单的解析预览（services、被拒配置）由 `ComposeCreateForm.vue` 负责，本文件不重复。
- 前端 `saveCompose` 的 `project_dir` / `pull` 由 `p11-ui-compose-form` 落地；本外壳只调用。

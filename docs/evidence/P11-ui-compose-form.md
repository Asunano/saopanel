# P11 前端：Compose 新建表单 / API / Compose 详情存储位置

- 日期：2026-12-11
- 范围：前端 Compose 表单、Compose 编辑弹窗复用、`api/docker.ts` 契约、
  `DockerComposeTab` 存储位置展示、前端契约测试
- 未做：后端、部署、`CreateContainerModal.vue` / `SingleContainerForm.vue` /
  `DockerCreateEntry.vue`（由并行 shell agent 负责）、`git add/commit`
- 工作树：`/root/work/saopanel-git`

## 1. 结论

Compose 编辑/新建不再有第二套 YAML 表单：

- 新增 `ComposeCreateForm.vue`：纯表单，无 Modal、无 footer、不直接发请求。
- `ComposeEditorModal.vue` 复用该表单，保留原有“仅保存”“保存并启动（up -d）”、
  模板、`.env`、读取失败禁用保存、响应 `started` 为准等行为。
- `api/docker.ts` 新增 `bind_root`、`project_dir`、`pull`、Compose 存储根、
  列表存储来源字段；无 opts 时 `saveCompose` 请求体与旧版完全一致。
- `DockerComposeTab.vue` 显示默认 Compose 根、Docker data-root，以及所选项目的
  `working_dir`、`storage_source`、`default_dir`；没有重做工作区。
- 前端契约测试覆盖 payload、实际 storage 路由、表单契约和 Tab 展示。

## 2. 改动文件

| 文件 | 改动 |
|---|---|
| `web/src/views/docker/components/ComposeCreateForm.vue` | 新增：可复用纯 Compose 表单、校验、目录同步、模板/.env/pull |
| `web/src/views/docker/components/ComposeYamlPreview.vue` | 新增：YAML 本地预览（services / 顶层网络 / 相对 bind / 会被拒绝项） |
| `web/src/views/docker/composeDraft.ts` | 新增：`ComposeDraft`、项目名/YAML/目录校验、预览解析 |
| `web/src/views/docker/components/ComposeEditorModal.vue` | 改为内部挂载 `ComposeCreateForm`；保留保存/启动与模板/`.env` |
| `web/src/api/docker.ts` | P11 字段、`getDockerComposeStorage()`、`saveCompose` 第 5 参 |
| `web/src/views/docker/components/DockerComposeTab.vue` | 默认存储位置与项目 `working_dir`/来源展示 |
| `web/scripts/docker-ui.test.mjs` | 更新旧断言，新增 P11 契约测试 |

未改动 `CreateContainerModal.vue`、`SingleContainerForm.vue`、
`DockerCreateEntry.vue`、后端、deploy。shell agent 同期在共享工作树中完成了
这些外壳文件，并按本文第 4 节的契约接入。

## 3. API 契约（按后端实际实现）

### 3.1 Compose 保存

```http
PUT /api/v1/compose/{project}
```

旧调用（无第 5 参）仍发送：

```json
{ "yaml": "...", "up": true, "env": "" }
```

新增可选字段，仅在调用方传入时出现：

```json
{
  "yaml": "...",
  "up": true,
  "env": "",
  "project_dir": "/srv/compose/halo",
  "pull": true
}
```

```ts
saveCompose(
  project: string,
  yaml: string,
  up = true,
  env = '',
  opts?: { projectDir?: string; pull?: boolean },
): Promise<DockerComposeSaveResult>
```

- `project_dir` 只在 `opts.projectDir` 非空时发送；空/默认目录不发送。
- `pull` 只在 `opts.pull === true` 时发送；默认 `false` 不写字段。
- `DockerComposeSaveResult` 新增 `project_dir?`（其余字段保持）。
- 编辑已有项目时，`ComposeEditorModal` 不发送 `project_dir`：目录映射已持久化，
  且后端不允许已有项目换目录。

### 3.2 Compose 存储根

后端实际只提供：

```http
GET /api/v1/compose/storage
```

返回：

```json
{
  "docker_root": "/opt/saopanel/docker",
  "data_root": "/opt/saopanel/docker/data",
  "compose_root": "/opt/saopanel/docker/compose",
  "bind_root": "/opt/saopanel/docker/binds",
  "backup_root": "/opt/saopanel/docker/backups/compose"
}
```

前端：

```ts
getDockerComposeStorage(): Promise<DockerComposeStorage>
getDockerStorage = getDockerComposeStorage
```

**没有实现 `GET /api/v1/docker/storage`**：后端证据
`docs/evidence/P11-backend-compose.md` 明确该 plan §12.6 别名路由未加，
当前只有 `/api/v1/compose/storage`。因此 `getDockerStorage()` 是同一实际路由的
别名，不发明不存在的路径。

### 3.3 单容器创建

`DockerCreateRequest` 增：

```ts
bind_root?: string
```

`DockerCreateResult` 增：

```ts
bind_root?: string
resolved_binds?: string[]
created_dirs?: string[]
```

与后端 `P11-backend-single-bind.md` 的响应字段一致。本次只改前端类型/调用透传；
容器创建 UI 由 shell agent 负责。

### 3.4 Compose 列表

`DockerComposeProject` 增：

```ts
storage_source?: string // default | custom | discovered
default_dir?: string
```

`working_dir?` 原有字段保留。

## 4. ComposeCreateForm 契约

文件顶部已写明 props/emits/expose。实现同时兼容任务要求的 `modelValue` 和
shell 采用的可变 draft：

```ts
interface ComposeDraft {
  project: string
  projectDir: string
  yaml: string
  env: string
  pull: boolean
}
```

Props：

```ts
draft?: ComposeDraft
modelValue?: ComposeDraft       // 兼容任务 v-model 契约；draft 优先
defaultProjectDir?: string      // 外壳计算的 /docker/compose/<project> 预览
busy?: boolean
editableProjectName?: boolean   // 编辑模式 false
dirEditable?: boolean           // 编辑模式 false
loading?: boolean
error?: string
errorTitle?: string
templateId?: string
showTemplate?: boolean
```

Emits：

```ts
update:draft(next: ComposeDraft)
update:modelValue(next: ComposeDraft)
valid(ok: boolean)
```

Expose：

```ts
canSubmit, formValid, validate(), projectError, yamlError, dirError,
isCustomDir, effectiveProjectDir
```

行为：

- 字段没有内部副本；读写都基于父级 `draft`/`modelValue`。
- 未勾选“自定义项目目录”时，`projectDir` 跟随 `defaultProjectDir`。
  即使先勾选自定义、后输入项目名，只要字段仍等于上一个默认占位路径，也会继续
  跟随新默认，避免提交 `.../<project>` 这类占位路径。
- 勾选自定义后输入绝对路径；本地只做绝对路径、`/`、`..`、`docker.sock`、
  `/proc|/sys|/dev` 的快速校验，其余以后端为准。
- YAML 必填且必须包含顶层 `services:`；项目名遵循后端 grammar
  `^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`。
- `.env`、模板、pull 勾选保留。表单不渲染“仅保存/保存并启动”按钮；按钮属于
  外壳 footer。
- 模板选择只改 YAML 文本，不是应用安装器；预览面板明确“保存仍由 agent 校验”。

## 5. 编辑弹窗复用

`ComposeEditorModal.vue`：

- 创建模式：预填模板或默认 nginx 示例，可改项目名/目录，保存时可带
  `project_dir` 与 `pull`。
- 编辑模式：项目名与目录只读；读取现有 `compose.yaml` 与 `.env` 后填入表单。
- 读取失败仍禁用保存并显示“读取 Compose 文件失败”，不会用模板覆盖现有文件。
- 保存只走一个 `PUT`；成功 toast 依据响应 `result.started`，不按点击的按钮猜测。
- `pull` 只在 `start=true` 时随请求发送；请求失败时错误显示在表单内，弹窗不关闭。

## 6. DockerComposeTab 展示

- 顶部显示 `storage.compose_root` 默认项目目录模板和 `storage.data_root`。
- 读取失败显示 warning + 重试，不阻塞项目列表。
- 详情区顶部显示选中项目的：
  - 实际 `working_dir`
  - `storage_source`（默认目录 / 自定义目录）
  - 自定义项目的 `default_dir`
- 其余主从列表、成员表、文件面板、日志、备注未改。

## 7. 测试与验证

执行（`web/`）：

```bash
pnpm typecheck
pnpm lint
node --test scripts/*.test.mjs
```

结果：

```text
pnpm typecheck        -> 通过（无输出）
pnpm lint             -> lint-web: 0 violation(s)
node --test scripts/*.test.mjs
                      -> tests 360, pass 360, fail 0
docker-ui.test.mjs    -> 47 个用例全通过
```

新增/更新测试覆盖：

- `saveCompose` 无 opts 时请求体仍为 `{yaml, up, env}`；
- 带 opts 时发送 `project_dir`、`pull`；
- `getDockerComposeStorage()` 实际请求 `/api/v1/compose/storage`；
- `getDockerStorage` 是同一函数，且不存在 `/api/v1/docker/storage` 请求；
- `createDockerContainer` 透传 `bind_root`，结果三字段类型存在；
- `ComposeCreateForm` 的 draft/modelValue/defaultProjectDir/busy/emit/expose、
  无 Modal/footer、pull、预览组件；
- `ComposeEditorModal` 复用表单并保留两个保存动词；
- `DockerComposeTab` 调用 storage API 并显示 `working_dir`/`default_dir`。

按任务要求未运行 `pnpm build`；未运行后端 Go 测试（未改后端）；未做真实 Docker E2E。

## 8. 已知限制 / Review 关注点

1. 本地 YAML 预览是缩进级启发式扫描，只用于提示；不替代后端
   `validateComposeFile`，也不作为保存门槛。
2. `/api/v1/docker/storage` 后端不存在；若后续新增，前端可把
   `getDockerStorage` 从别名改为独立函数，不影响现有调用。
3. shell 的 `CreateContainerModal.vue` 目前用固定常量
   `/opt/saopanel/docker/{binds,compose}` 做左栏预览。默认安装下正确；若安装根
   改变，应改为读取 `getDockerComposeStorage()`（`bind_root`/`compose_root`）。
   这属于 shell 文件，本任务未改。
4. 编辑已有项目不发送 `project_dir`，目录由后端持久化映射定位；新建自定义目录
   才发送。
5. 未部署、未 `git add/commit`。

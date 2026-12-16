# P11 收尾：Compose 项目名留空时使用文件内项目名 / 错误文案纠正

- 日期：2026-12-12
- 范围：前端 Compose 新建/编辑表单、新建容器外壳、`api/docker.ts` 错误映射、前端契约测试
- 未做：后端、部署、`git add/commit`
- 工作树：`/root/work/saopanel-git`

## 1. 结论

项目名字段现在是**可选**的，解析顺序固定为：

1. 输入框里的显式项目名（有则用，原样校验）；
2. 否则 Compose 文件顶层 `name:`（Compose spec 的项目名）；
3. 否则第一个 service 名（务实回退，项目目录与 `-p` 都用它）；
4. 三者都没有 → 保留明确校验错误，不静默编造名字。

解析结果只有一个来源 `composeDraft.ts`：表单的校验/预览、`CreateContainerModal` 的默认目录与
保存请求、`ComposeEditorModal` 的新建保存都调用同一函数，不存在第二套规则。

同时纠正 `docker_compose_invalid` 的前端文案：该错误码既用于项目名语法，也用于 agent 拒绝
service 级配置（`cap_add`、`privileged`、host 网络等），原提示“Compose 项目名无效”会把
`cap_add` 错误标成项目名错误；现改为“Compose 配置无效”，仍保留 code → 文案映射，agent 自己
的 message 继续附在冒号后说明具体字段。

## 2. 改动文件

| 文件 | 改动 |
|---|---|
| `web/src/views/docker/composeDraft.ts` | 新增 `composeYamlNames`、`resolveComposeProject`、`resolveComposeProjectName`、`projectNameSourceLabel`；校验改为“显式优先、留空可解析”；预览/相对 bind 解析不动 |
| `web/src/views/docker/components/ComposeCreateForm.vue` | 项目名标签/占位/帮助改为可选；显示“将使用：<name>（来自 …）”；可推断时不再报错 |
| `web/src/views/docker/components/CreateContainerModal.vue` | 默认 Compose 目录与 `saveCompose` 使用解析后的项目名；空名不再成为空路径 |
| `web/src/views/docker/components/ComposeEditorModal.vue` | 新建项目的默认目录与保存调用同样使用解析后的项目名 |
| `web/src/api/docker.ts` | `docker_compose_invalid` 文案改为“Compose 配置无效”，code 映射不变 |
| `web/scripts/docker-ui.test.mjs` | 新增两组测试（模块级行为 + 接线契约），更新 2 处旧断言 |
| `web/dist/**` | `npm run build` 产物（未提交） |

`ComposeEditorModal.vue` 不在原任务清单里，但它是同一份表单的另一个宿主：只改
`ComposeCreateForm` 会让“Compose”页新建项目时仍然发送空项目名。改动仅 2 行（默认目录 +
保存参数），没有改其保存/读取/禁用逻辑。

后端、协议、agent、deploy 目录零改动。

## 3. 精确行为

### 3.1 名称解析

```ts
composeYamlNames(yaml): { name, firstService }
resolveComposeProject(draft): { name, source: 'explicit' | 'name' | 'service' | '' }
resolveComposeProjectName(draft): string
```

浅层缩进扫描（不引入 YAML 依赖，与 `previewCompose` 同级别）：

- 只有列 0 的键才算顶层键；`name:` 的值去掉引号与 ` #` 尾注释；
- `services:` 下第一个映射键就是首个 service（缩进 > 0，第一个候选）；
- service 内部的 `name:` 不会被误当顶层 `name:`（已测）；
- `---` 文档分隔、CRLF、`name:` 写在 `services:` 之后、`name: ""` 都能正确落到下一级回退。

实测（transpile 后直接执行模块）：

| 输入 | 解析结果 |
|---|---|
| 空 + `name: halo` + `services: web` | `halo`（`source: name`） |
| 空 + 只有 `services: shop-web` | `shop-web`（`source: service`） |
| 空 + `services:` 内 `web: { name: not-top }` | `web`（service 级 name 不算） |
| 显式 `custom` + 文件 `name: halo` | `custom`（`source: explicit`） |
| 空 + `services:` 下无 service | `''` → 校验错误 |
| 空 + `name: bad name` | 解析出 `bad name`，但报“推断的项目名无效” |

### 3.2 校验（`composeDraftProblems`）

- 显式非空：沿用原规则（`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`）。错误：`项目名需 1–64 位…`。
- 显式空、可解析：**无错误**；但解析出的名字仍要过同一语法，错误：
  `compose.yaml 推断的项目名“bad name”无效：项目名需 1–64 位，以字母或数字开头，仅可含字母、数字、_、.、-；也可直接填写项目名`。
- 显式空、不可解析：
  `请填写项目名，或在 compose.yaml 顶层加 name:（没有 name 时可用首个 service 名）`。
- YAML 校验、目录校验、`draftIsValid` 语义不变。

表单展示细节：项目名字段为空且解析成功时不显示错误，只显示
`将使用：<name>（来自 compose.yaml 顶层 name / 首个 service 名）`；若推断出的名字不合法则立即
显示错误（因为错误来自 YAML 而不是尚未触碰的输入框）；完全不可解析时，只要 YAML 已有内容就
立即显示“请填写项目名，或在 compose.yaml 顶层加 name:”（否则按钮为何禁用没有解释），
YAML 为空时仍只在失焦后显示。

### 3.3 请求与目录

- `CreateContainerModal`：`resolveComposeProjectName(composeDraft)` 同时驱动左侧默认目录
  `<compose_root>/<resolved>` 和保存调用；`if (!project || !yaml…) return` 保证不发送空项目名。
- `project_dir` 仍只在“自定义且不等于默认目录”时发送；默认目录比较值也换成解析后的名字。
- `ComposeEditorModal` 新建：默认目录与 `saveCompose` 参数都用解析后的名字。
- 编辑已有项目：项目名字段本来禁用，路径仍按持久化映射，行为不变。
- 实际线上请求仍是 `PUT /api/v1/compose/{project}`，`project` 段为解析后的名字；后端
  `dockerctl.NormalizeProject` 与 agent 的 `--project-name` 语义未变。

### 3.4 错误文案

`web/src/api/docker.ts`：

```ts
docker_compose_invalid: 'Compose 配置无效',
```

`describeDockerError` 输出形如 `Compose 配置无效：cap_add 不在允许范围`。cap_add 被拒时不再显示
“项目名无效”。

## 4. cap_add 语义（有意保留）

- agent 的 compose 策略仍**拒绝** `cap_add`（以及 `privileged`、host 网络、docker.sock 等）；
  本任务没有放宽，也不需要放宽。
- 前端本地预览只对 `cap_add: NET_ADMIN` 这类**行内值**提示“会被拒绝”；
  列表写法

  ```yaml
  cap_add:
    - NET_ADMIN
  ```

  在本地预览里不报警（`previewCompose` 的既有浅扫描限制，本次按要求未改）。真正的拒绝仍由
  agent 校验给出，错误现在显示为“Compose 配置无效：…”，不会再误导成项目名问题。
- 若以后要让本地预览也覆盖列表写法或允许 cap_add，需要单独任务与后端策略评审。

## 5. 验证

在 `web/` 下执行：

```bash
npm run typecheck          # vue-tsc --noEmit，0 错误
node scripts/lint-web.mjs  # 0 violation(s)（400 行文件 / 200 行 script 预算内）
node --test scripts/*.test.mjs   # tests 363, pass 363, fail 0
npm run build              # ✓ built（vite，0 错误）
```

新增测试（`web/scripts/docker-ui.test.mjs`）：

1. `empty compose project resolves to top-level name, then first service`：
   把 `composeDraft.ts` 在内存里 transpile 后直接 import，断言解析顺序、显式优先、无 name/service
   时报错、推断名语法校验、预览/相对 bind 未变。
2. `compose project field is optional and the shell saves the resolved name`：
   表单可选文案与解析预览、外壳默认目录/保存调用使用解析值、不再出现
   `saveCompose(composeDraft.project…)`、编辑弹窗新建的同类接线。
3. `docker_compose_invalid names the config, not only the project field`：
   transpile 后实际调用 `describeDockerError`，断言 `cap_add 不在允许范围` 渲染为
   “Compose 配置无效：cap_add 不在允许范围”（不含“项目名”），真正的项目名语法错误仍走同一映射。

同时更新 2 处旧源码断言（原来钉住 `composeDraft.project.trim()`）。

## 6. 残余风险

- 浅扫描不是 YAML 解析器：引号包裹的键（`"services":`）、flow 风格 `services: {…}`、
  `name:value` 缺空格等不会被识别，最终仍由 agent 的 YAML 校验裁决。
- 解析出的名字只过面板/`dockerctl` 语法（允许大写与 `.`），而 Docker Compose 自身要求
  `[a-z0-9][a-z0-9_-]*`；`name: Halo.v1` 能通过本地校验，但 `compose up` 会由 CLI 报错。
  这是既有显式项目名的同一语义差，不是本次引入。
- Compose 自己的“默认项目名”其实是文件所在目录名；本次的“首个 service”回退只用于面板选择
  项目路径/名字，agent 的 `--project-name` 会与解析值一致，因此不会出现两套名字。

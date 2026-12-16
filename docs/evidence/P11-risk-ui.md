# P11 危险配置风险提示 UI（前端）

- 实现者：`p11-risk-ui`（子 agent）
- 时间：2026-12-12 02:38–02:52 UTC
- 工作树：`/root/work/saopanel-git`（与后端 agent 共享；本文只记录本次前端改动）
- 范围：`web/src/views/docker/composeDraft.ts`、
  `ComposeYamlPreview.vue`、`ComposeCreateForm.vue`、`CreateContainerModal.vue`、
  `ComposeEditorModal.vue`、`ComposeFilePanel.vue`、`web/src/api/docker.ts`、
  `web/scripts/docker-ui.test.mjs`
- 未做：后端、部署、启停 Docker、`git add/commit`

## 1. 结论

Compose 的危险配置从“本地预览判定会被拒绝”改为“风险提示（不会阻止保存）”：

- `previewCompose()` 返回 `warnings: ComposePreviewWarning[]`（`service` / `key` / `message`），
  不再返回 `blocking`。`privileged`、`cap_add`、`devices`、`network_mode/pid/ipc/userns_mode: host`、
  `docker.sock`、绝对路径 bind 都只产生提示。
- `composeDraftProblems()` 仍只含结构性错误（项目名解析、顶层 `services:`、空 services、项目目录）；
  风险配置不进入该结构，`draftIsValid()` 不会因风险配置为 false。
- `ComposeYamlPreview.vue` 使用标题“风险提示（不会阻止保存）”，逐条显示 service + key + 说明。
- 三个保存入口（新建 Compose、编辑 Compose、Compose 详情文件面板）在保存成功后读取
  `result.warnings` 并以 `toast.warning` 显示；保存入口本身不因风险配置禁用。
- 列表返回的项目级 `warnings` 在 `DockerComposeTab.vue` 详情栏显示（“风险提示（不会阻止保存）”）。
- `api/docker.ts` 给 `DockerComposeSaveResult` 与 `DockerComposeProject` 增加可选 `warnings?: string[]`。
  后端字段落地前前端也可编译（字段可选）；实现期间后端已把两个字段写入
  `pkg/protocol/docker_compose.go`，字段名/`omitempty` 与本 UI 一致。
- 未改 `project_dir`、`pull`、项目名解析与默认目录行为，未改双栏互斥切换。

## 2. 语义边界

| 类别 | 例子 | 处理 | 保存按钮 |
|---|---|---|---|
| 结构性错误 | 项目名无法解析/非法、无顶层 `services:`、`services:` 下没有服务、空 YAML、项目目录非法 | `composeDraftProblems()` + 红色 field-error，`draftIsValid()` 为 false | 禁用 |
| 风险配置（允许） | `privileged: true`、`cap_add`、`devices`、`network_mode/pid/ipc/userns_mode: host`、`docker.sock`、绝对路径 bind、相对 bind 越过项目目录 | `previewCompose().warnings`，黄色“风险提示（不会阻止保存）” | 保持可用 |
| 后端拒绝 | agent 解析失败或其它结构错误 | 保存请求返回错误，弹窗保持打开并显示后端消息 | 失败后才展示 |

风险提示的粒度是“每个 service / 每个 key 一条”。同一 service 同一 key 的不同取值各一条
（如两个 `cap_add` 项、两个绝对 bind），完全相同的提示会去重。长语法 volume
（`- type: bind` + `source:`）也会识别绝对路径与 `docker.sock`。

## 3. 改动文件

| 文件 | 改动 |
|---|---|
| `web/src/views/docker/composeDraft.ts` | `ComposePreview.blocking` → `warnings`；新增 `ComposePreviewWarning`；扫描 privileged/cap_add(块列表与行内)/devices/host 命名空间/docker.sock/绝对 bind/长语法 source；新增 `composeWarningNotice()`（后端 warnings 合成一句提示）；`composeYamlProblem()` 增加“services 下还没有服务”的结构检查（支持带引号 service key，避免误报） |
| `web/src/views/docker/components/ComposeYamlPreview.vue` | 标题改为“风险提示（不会阻止保存）”；按 service/key 渲染 warnings；删除红色“会被拒绝”块 |
| `web/src/views/docker/components/ComposeCreateForm.vue` | YAML 提示改为“风险配置只提示、不会阻止保存”；校验仍只使用 `composeDraftProblems`/`draftIsValid` |
| `web/src/views/docker/components/CreateContainerModal.vue` | 保存成功后 `toast.warning(composeWarningNotice(result.warnings))`；保存按钮条件未变 |
| `web/src/views/docker/components/ComposeEditorModal.vue` | 同上；说明文案从“会被拒绝的配置”改为“不会阻止保存，但会提高宿主权限” |
| `web/src/views/docker/components/ComposeFilePanel.vue` | 详情页保存入口同样显示后端 warnings；说明文案同步 |
| `web/src/views/docker/components/DockerComposeTab.vue` | 所选项目的 `warnings` 在详情栏以“风险提示（不会阻止保存）”展示 |
| `web/src/api/docker.ts` | `DockerComposeSaveResult.warnings?`、`DockerComposeProject.warnings?` |
| `web/scripts/docker-ui.test.mjs` | 更新 `blocking` 断言；新增风险提示、保存可用、结构错误、后端/项目 warnings 传播的测试 |

未触碰：`composeSelection.ts`、`DockerComposeTab.vue` 的双栏/选中逻辑、`project_dir`/`pull`/项目名
解析、`CreateContainerModal` 的单容器分支。`ComposeFilePanel.vue` 是第四个保存入口，额外同步提示，
否则详情页会静默丢掉后端 warnings。

## 4. 测试与验证

全部在 `web/` 下执行：

```bash
npm run typecheck   # vue-tsc --noEmit，0 错误
npm run lint        # lint-web，0 violation（含 400/200 行预算）
node --test scripts/*.test.mjs   # 366 tests, 366 pass, 0 fail
npm run build       # vite build, ✓ built in 13.98s
node --test scripts/docker-ui.test.mjs  # 53 tests, 53 pass
```

新增/更新的 `docker-ui.test.mjs` 覆盖：

1. `dangerous compose settings become warnings and never block the save`
   - 一份包含 `privileged`、块列表 `cap_add`、`devices`、`network_mode: host`、
     `docker.sock`、绝对 bind 的 YAML；
   - `previewCompose()` 对 `web/privileged`、`web/cap_add`、`web/devices`、
     `web/network_mode`、`web/volumes` 各给出 warning；
   - `composeDraftProblems()` 结果全空、`draftIsValid()` 为 true；
   - `composeWarningNotice()` 合并/去空格/空输入返回空串。
2. `structural compose errors still block while risks do not`
   - 空 YAML、无顶层 `services:`、`services:` 下无服务仍报错；
   - 项目名无法解析仍报错；
   - 带引号的 service key 不误报；
   - 仅含 `privileged` 的文件结构合法。
3. `risk warnings are advisory in the form and shown after every compose save`
   - 表单的 `formValid`/`canSubmit` 仍只依赖 `draftIsValid(problems)`，源码不引用 warnings；
   - 三个保存入口都调用 `composeWarningNotice(result.warnings)` 并 `toast.warning`；
   - 类型层两个接口都有可选 `warnings`。

运行时实测（内存转译 `composeDraft.ts`）危险 YAML 输出示例：

```json
{"service":"web","key":"privileged","message":"true：容器获得接近宿主 root 的权限，请确认确实需要"}
{"service":"web","key":"cap_add","message":"增加容器能力：NET_ADMIN"}
{"service":"web","key":"devices","message":"直通宿主设备：/dev/dri:/dev/dri"}
{"service":"web","key":"network_mode","message":"host：与宿主共享命名空间，请确认确实需要"}
{"service":"web","key":"volumes","message":"挂载 docker.sock：容器可以控制宿主 Docker"}
{"service":"web","key":"volumes","message":"绝对路径 bind /etc/nginx：直接读写宿主目录"}
```

## 5. 未验证 / 残余

- 后端由其他 agent 并行修改；本次未做真实保存联调（未启停 Docker、未调用真实 agent）。
  工作树中 `pkg/protocol/docker_compose.go` 已有 `Warnings []string`（save result 与 project），
  与前端可选字段一致；后端危险配置放行逻辑本身不在本次范围。
- 未做浏览器目检；风险提示的布局由既有 `UiAlert` 与预览面板样式承担。
- 未部署、未启停 Docker、未 `git add/commit`。
- 按任务要求执行了 `npm run build`，因此 `web/dist` 被重新生成（含新的 hash 文件名）；
  提交策略留给主 agent。

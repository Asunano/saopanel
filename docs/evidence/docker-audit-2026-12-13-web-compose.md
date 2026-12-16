# Docker 审查 2026-12-13 — 切片 `web-compose`（编排 / 备份 / 主机 / 设置 / 仓库 / 网络 / 存储卷前端）

- 审查员：`audit-web-compose`，工作树 `/root/work/docker-audit-worktrees/web-compose`（分支 `audit/web-compose`）
- 阶段：A（只读审查 + 本报告 + 临时验证）已完成；**B（修复）已完成**，见 §7
- 基线：工作树内容（用户工作树 2026-12-13 14:04Z 快照）
- ID：阶段 A 用 `WC-n`，按队长要求在阶段 B 统一改为 **`WCP-n`**（与 web-containers 的 `WC-n` 区分）

## 1. 范围与方法

**完整读过的自有文件**（`web/src/views/docker/`）：

- 顶层：`composeDraft.ts`(412)、`composeSelection.ts`(45)、`composeTemplates.ts`(104)、`backupOptions.ts`(471)、`useBundleImport.ts`(286)
- 组件：`Compose{Actions,CreateForm,Detail,EditorModal,FilePanel,LogPane,LogsModal,MasterList,MemberTable,RemoveModal,TemplateGallery,YamlPreview}.vue`、
  `DockerComposeTab.vue`、`Backup{ConflictList,ExportModal,ImportModal,ManifestPreview,OwnershipFields,RestoreForm,RestoreResult}.vue`、
  `DockerBackupPanel.vue`、`ContainerBackupExportModal.vue`、`Docker{HostPanel,EngineCard,DaemonServiceCard,MirrorSettings,UninstallCard,RegistriesTab,AccessSettings,SettingsTab,NetworksTab,VolumesTab}.vue`、`RegistryEditorModal.vue`
- `web/src/api/dockerRegistries.ts`；`web/src/api/docker.ts` 中编排/备份/主机/网络/卷的客户端函数（全文 2225 行按段读）
- 相邻层（只读）：`internal/agentcore/docker_compose*.go`、`api_docker_compose*.go`、`api_docker_host*.go`、`docker_host_*.go`、`docker_backup*.go`、`api_docker_backup*.go`、
  `internal/api/nodes_compose.go`、`nodes_docker.go`、`nodes_docker_backup_imports.go`、`internal/dockerctl/{normalize,normalize_compose,errors,compose,storage,pages,host_config}.go`、
  `internal/dockerbackup/{restore,export,ownership}.go`、`pkg/protocol/docker*.go`；`web/src/views/docker/{index.vue,format.ts,usePagedList.ts,components/DockerConfirmModal.vue,ImagePushModal.vue}`（他人文件，只读）

**验证方式**

1. 源码路径推导（每条发现给出 `file:line` 与触发序列）。
2. 本机只读 CLI 验证（`docker compose` v5.8.1 / Docker 29.10.1，无容器，临时文件写在工作树 `.tmp-audit/`，已删除）：
   ```bash
   docker compose -f compose.yaml --project-name Foo.Bar config --quiet   # exit 1: invalid project name "Foo.Bar": must consist only of lowercase alphanumeric characters, hyphens, and underscores …
   docker compose -f compose.yaml --project-name FooBar  config --quiet   # exit 1（同上）
   docker compose -f compose.yaml --project-name foo.bar config --quiet   # exit 1（同上）
   docker compose -f compose.yaml --project-name foo_bar-1 config --quiet # exit 0
   docker compose --project-directory <空目录> --project-name demo --file <空目录>/compose.yaml logs --no-color --tail 200
   # exit 1: compose file "…/compose.yaml" is invalid: open …: no such file or directory
   ```
3. 按 BRIEF 的内存限制，阶段 A **未**运行 `pnpm typecheck` / `pnpm build` / `node --test` / `lint-web`（队长已实跑基线绿）。

**严重度**：blocker = 正常路径不可用或安全控制被绕过；high = 日常操作静默失败 / 反馈不可用 / 有数据丢失风险；medium = 状态或错误不对；low = 真实用户可见的健壮性/体验问题。

## 2. 发现表

| ID | 严重度 | 位置 | 问题（一句话） | 证据类型 |
|---|---|---|---|---|
| WCP-1 | high | `useBundleImport.ts:255-259,192-195,220-253`；`BackupRestoreForm.vue:207-209` | 预检冲突后「用这些设置重新上传并恢复」发送的是**上一次**的 `pending`，表单里刚填的端口覆盖 / 卷策略 / 改名全部丢弃；「开始恢复」又指向已结束的会话 → 冲突永远解不开 | 源码推导（前端 + agent `Claim`/`Finish`） |
| WCP-2 | high | `BackupRestoreResult.vue:12-14,49-59`；`useBundleImport.ts:240-252`；`BackupImportModal.vue:156` | 预检拒绝（409）后对话框同时显示绿色「恢复完成（未启动）… 文件、镜像、卷和 bind 已就位」——失败被当成成功 | 源码推导（前端 + `dockerbackup/restore.go:26-40`） |
| WCP-3 | high | `composeDraft.ts:25-26`；`ComposeCreateForm.vue:218`；`BackupRestoreForm.vue:94-102` | 项目名正则接受大写与点，compose CLI 一律拒绝 → 新建项目写入文件后 `up` 必失败；导入改名后 `up` 失败并整体回滚 | **本机 CLI 实测** + 源码 |
| WCP-4 | high | `ComposeDetail.vue:78,102`；`ComposeLogPane.vue:23-43` | 选中「仅识别」项目必发一次 `compose logs`，agent 带 `--file <默认目录>/compose.yaml`（不存在）→ 每次选中都 502 报错 | **本机 CLI 实测** + 源码（`docker_compose.go:207-226`、`store.go:221-228`） |
| WCP-5 | high | `api/docker.ts:21,1685-1703` | `pullComposeProject` / `rebuildComposeProject` 前端只等 150s，面板等 365s、agent 360s → 浏览器先放弃并报「请求超时」，agent 仍在拉取/重建 | 源码（`nodes_compose.go:191-200`、`dockerctl/errors.go:51-53`） |
| WCP-6 | medium | `api/docker.ts:1594-1719` | compose 写请求（save/apply/up/down/pull/rebuild/restart/backup/remove）不带 `Idempotency-Key`，而 agent 与面板都已支持 → 超时后重试会重复执行 | 源码（`api_idem.go:87-94`、`nodes_proxy.go:31`） |
| WCP-7 | medium | `ComposeMasterList.vue:86-92` | 项目列表徽标：0 个容器（仅保存未启动）显示绿色「运行中 0/0」；全部停止显示「部分停止」 | 源码（`dockerctl/compose.go:44-49`） |
| WCP-8 | medium | `ComposeLogsModal.vue:16-36`；`ComposeLogPane.vue:23-43` | 日志弹窗切换项目失败时保留上一个项目的日志（旧 L2 仍成立）；内联日志窗无请求序号，慢响应可覆盖新项目的日志 | 源码 |
| WCP-9 | low | 11 处调用 / 9 个文件（见 §3 WCP-9） | 同一错误同时内联 alert + toast（旧 L4 仍成立） | 源码 |
| WCP-10 | low | `DockerNetworksTab.vue:226-233` | 网络空态 CTA 是「刷新」而不是「创建网络」（旧 L8 仍成立；存储卷页用的是「创建存储卷」） | 源码 |
| WCP-11 | low | `useBundleImport.ts:84,192-195`；`BackupImportModal.vue:60-66,169-171` | 一次失败的重试留下 `retryAfterStage=true`，之后「换一个文件」上传成功会自动用旧 `pending` 恢复新包 | 源码 |
| WCP-12 | low | `DockerSettingsTab.vue:119`；`DockerDaemonServiceCard.vue:26-31,68-77` | 停止/重启 Docker 的确认框从不显示「当前有 N 个运行中的容器」（`runningContainers` 无人传） | 源码 |
| WCP-13 | low | `composeTemplates.ts:15-27` | nginx 模板描述写「挂载面板 www 目录下的站点」，实际挂载的是 `<项目目录>/www`（新建空目录） | 源码 |
| WCP-14 | low | `ComposeEditorModal.vue:178-185,214-216` | 未保存的 YAML 点「取消」或按 Esc 直接丢弃，无确认（旧 M9 仅遮罩点击被挡住） | 源码 |
| WCP-15 | low | `ComposeLogPane.vue:61`；`ComposeLogsModal.vue:58`；`BackupImportModal.vue:101-112` | 可滚动日志 `<pre>` 不可聚焦（键盘无法滚动）；导入进度文本无 `aria-live` | 源码 |

跨切片请求见 §4（XR-1 blocker、XR-2 high、XR-3…XR-6）。

## 3. 发现详情

### WCP-1（high）冲突后的重试不带当前表单设置，端口覆盖 / 卷策略 / 改名无法生效

**位置**：`web/src/views/docker/useBundleImport.ts:255-259`（`retry()`）、`:192-195`（`verify()` 成功后自动 `restore(pending.value)`）、`:220-253`（`restore()` 只在提交时写 `pending`）、`:84`（`retryAfterStage`）；
`web/src/views/docker/components/BackupRestoreForm.vue:207-209`（按钮「用这些设置重新上传并恢复」）、`:124-136`（`submit()` 才会带上当前 drafts）；
`web/src/views/docker/components/BackupImportModal.vue:140-154`。

**触发序列**

1. 导入一个包 → 「开始恢复」→ 预检发现端口冲突（`docker_backup_conflict` 409）。
2. agent 侧：`Claim` 置 `restoring` → `Restore` 返回冲突 → `Finish(id, result, cause)` 置 `state=failed`（`internal/agentcore/docker_backup_import_upload.go:178-195`）。会话已结束。
3. 前端进入 `phase='conflict'`，`BackupConflictList` 渲染端口输入框；操作员填新宿主端口。
4. 只要还有任一无法在表单内解决的冲突（bind / image / arch，或未填的端口），`ready=false`（`BackupRestoreForm.vue:116-122`），只能点「用这些设置重新上传并恢复」。
5. `retry()` → `stage(file)` → `verify('')` → `restore(pending.value)`：`pending` 是**第一次**提交时的 options（没有端口覆盖、没有 `volume_policy: skip`、没有改名）。
6. 预检再次得到同样的冲突；`watch(rows)` 用 `props.applied = pending.portOverrides` 重新 seed（`BackupRestoreForm.vue:86-88`），刚填的值被清掉。循环。
   若操作员改点「开始恢复」（全部 blocker 已解决），请求打到 `state=failed` 的会话 → `Claim` 返回 `docker_backup_invalid`「导入校验失败，不能恢复：恢复预检发现 N 个冲突」→ `phase='failed'`，表单消失。

**观察 vs 期望**：按钮文案承诺「用这些设置」，实际用旧设置；端口覆盖功能（`backupOptions.ts` 整套逻辑）在 UI 上不可用。期望：重试把表单当前 options 交给 `retry()`，重新上传后按新设置恢复。

**修复方案**（最小）

- `BackupRestoreForm.vue`：`emit('retry', currentOptions())`，把 `submit()` 里的 options 构造抽成一个函数复用。
- `useBundleImport.ts`：`retry(opts: BundleRestoreOptions)`，`pending.value = opts` 后再 `stage(file.value)`。
- `BackupImportModal.vue`：`@retry="retryWith"` 透传。
- 不改后端。风险：低（`pending` 仅用于重试）。

**回归测试**：`web/scripts/docker-compose-ui.test.mjs`（新建）——源码契约断言：`retry(` 的签名带参数且在 `stage` 前写 `pending.value = opts`；`BackupRestoreForm.vue` 的 `retry` 事件带 payload；另加纯函数测试（transpile `backupOptions.ts`）断言 `planPortOverrides` 生成的 override 与 `restoreBlockers` 的门控（端口未填 → blocker）。

### WCP-2（high）预检拒绝后仍显示绿色「恢复完成」

**位置**：`BackupRestoreResult.vue:12-14`（`failed` 只看 `rolled_back` / `rollback_errors`）、`:49-59`（成功 alert）；`useBundleImport.ts:240-252`（catch 里 `result.value = fresh?.restore`）；`BackupImportModal.vue:156`（`v-if="result"` 无条件渲染）。

**证据**：后端 `internal/dockerbackup/restore.go:26-40`——预检冲突时返回的 result 只有 `Conflicts`、`RolledBack=false`、`Started=false`；`normalizeRestore` 失败（项目名非法、磁盘不足、uid/gid 越界）时返回的 result 连 `Project` 都是空。`internal/agentcore/docker_backup_import_wire.go:116-119` 把这个 result 写进会话，`GET …/imports/{id}` 再读回来（`docker_backup_import.go:236-249`）。前端于是渲染绿色「恢复完成（未启动）… 文件、镜像、卷和 bind 已就位；确认 compose 与数据后再手动启动」，与上方黄色「预检发现冲突，恢复已拒绝」并列。

**观察 vs 期望**：失败/被拒绝的恢复显示成功。期望：冲突或没有落盘项目时显示「恢复被拒绝/失败，未写入任何数据」。

**修复方案**

- `BackupRestoreResult.vue`：`failed` 加上 `|| (result.conflicts?.length ?? 0) > 0 || !result.project`；冲突时用独立标题「恢复被预检拒绝，未写入任何数据」。
- 或（更保守）`BackupImportModal.vue:156` 改成 `v-if="result && (phase === 'done' || result.rolled_back)"`。两者取其一即可，建议前者（同时覆盖 `phase='failed'`）。

**回归测试**：`docker-compose-ui.test.mjs` 源码断言 `BackupRestoreResult.vue` 的 `failed` 计算包含 `conflicts`。

### WCP-3（high）项目名正则接受大写 / 点，compose CLI 拒绝

**位置**：`composeDraft.ts:25`（`/^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$/`）、`:26` 与 `ComposeCreateForm.vue:218` 的文案「可含字母、数字、_、.、-」；`BackupRestoreForm.vue:94-102`（改名同款正则）；后端 `internal/dockerctl/normalize.go:317-333` 同样接受大写与点（无服务端兜底）。

**实测**：见 §1 第 2 条——`Foo.Bar` / `FooBar` / `foo.bar` 全部 `invalid project name … must consist only of lowercase alphanumeric characters, hyphens, and underscores`（exit 1）。

**触发序列（新建）**：新建项目填 `MyApp` → 前端校验通过 → `PUT /api/v1/compose/MyApp` → agent `writeFile` 写好 `<root>/MyApp/compose.yaml`、`persistProjectDir` 落库 → `compose up -d --project-name MyApp` 失败 → 502 `docker_error`（英文 CLI 原文）。项目留在列表里，此后 apply / pull / logs / 成员启停全部同样失败，只能删除重建。
**触发序列（导入）**：导入包时「导入为项目」填 `MyApp` 并勾「恢复后立即启动」→ 文件、镜像、卷、bind 全部恢复完 → `ComposeUp`（`docker_backup_import_wire.go:144-146` → `runIn` 带 `--project-name MyApp`）失败 → `run.rollback` 删除本次新建的目录与卷 → 整个恢复回滚、会话结束。

**修复方案**

- `composeDraft.ts`：新增 `COMPOSE_PROJECT_RE = /^[a-z0-9][a-z0-9_-]{0,63}$/`，`projectNameProblem` 用它；`COMPOSE_PROJECT_RULE` 文案同步；`ComposeCreateForm.vue:218` 文案同步。
- **不能**直接收紧 `composeDraftProjectProblem` 对显式名字的校验：编辑已有项目时 `draft.project` 就是服务端名字（`ComposeEditorModal.vue:120`），收紧后大写老项目会无法保存（与 `normalize.go:314-316` 的注释「upper case is accepted so an old project is not made unmanageable」冲突）。做法：`composeDraftProblems(draft, defaultDir, opts?: { existingName?: string })`，`draft.project.trim() === existingName` 时跳过项目名问题；`ComposeEditorModal` 传 `props.project?.name`。
- `BackupRestoreForm.vue`：`nameProblem` 对**改名**用严格正则（阻断）；对留空沿用清单项目名时只给警告（「该项目名含大写或点，Docker Compose 会拒绝启动，建议改名或不要勾选启动」），不阻断（老包仍可只恢复不启动）。
- 跨切片：见 XR-5。

**回归测试**：`docker-compose-ui.test.mjs` transpile `composeDraft.ts`，断言 `projectNameProblem('MyApp') !== ''`、`projectNameProblem('foo.bar') !== ''`、`projectNameProblem('my_app-1') === ''`；以及 `existingName` 传入时老名字不报错。

### WCP-4（high）选中「仅识别」项目必然报一次日志错误

**位置**：`ComposeDetail.vue:102`（`<ComposeLogPane :project="project.name">`，其 `watch(..., { immediate: true })` 立即请求）、`:78`（「日志」按钮 → `ComposeLogsModal`）；`ComposeLogPane.vue:23-43`。

**证据**：后端 `internal/agentcore/docker_compose.go:207-226` 的 `Logs` 走 `m.run` → `docker_compose_store.go:221-228` 的 `runIn` 无条件加 `--project-directory <dir> --project-name <p> --file <dir>/compose.yaml`，且**没有** `locateExisting` 那样的存在性检查（`Apply`/`Pull` 都有）。仅识别项目没有面板文件 → CLI 退出 1（实测见 §1）→ `dockerctl.Coded(CodeDockerError, out)` → `dockerHTTPStatus` 默认 502。

**观察 vs 期望**：任何带 `compose.project` 标签但不由面板托管的项目（宿主机上 `docker compose up` 起的栈），一选中详情页就出现红色「读取编排日志失败」，点「日志」再报一次。期望：仅识别项目不请求日志（或后端按 `--project-name` 直接取容器日志）。

**修复方案（前端）**：`ComposeDetail.vue` 对 `!project.panel_managed` 不渲染 `ComposeLogPane` 与「日志」按钮，改成一行提示「仅识别项目没有面板文件；成员日志见下方容器列表的『日志』」；`ComposeLogPane`/`ComposeLogsModal` 不改。
**后端（跨切片 XR-4）**：`Logs` 对没有面板文件的项目不带 `--file/--project-directory`，或返回 `docker_compose_not_found` 404。

**回归测试**：`docker-compose-ui.test.mjs` 源码断言 `ComposeDetail.vue` 中 `ComposeLogPane` 的 `v-if` 含 `project.panel_managed`。

### WCP-5（high）compose pull / rebuild 前端 150s < 面板 365s < agent 360s（队长线索 CP-12，成立）

**位置**：`web/src/api/docker.ts:21`（`LONG_TIMEOUT_MS = 150_000`）、`:1685-1691`（`pullComposeProject`）、`:1693-1703`（`rebuildComposeProject`）；面板 `internal/api/nodes_compose.go:191-200`（`dockerctl.Timeout(ComposePull|Rebuild) + 5s = 365s`）；agent `internal/dockerctl/errors.go:51-53`（6 分钟）。

**观察 vs 期望**：项目镜像较大（数 GB）时，150s 后 `request()` 用 `AbortSignal.timeout` 中断（`web/src/api.ts:553-568`）并抛 `timeout` → toast「请求超时（150 秒无响应）」；agent 继续 pull + `up -d`，操作员看到失败并可能再点一次 → 第二次 pull/up。期望：前端预算 ≥ 面板预算。

**修复方案**：在 `docker.ts` 增加 `const COMPOSE_UPDATE_TIMEOUT_MS = 370_000`（> 365s），`pullComposeProject` / `rebuildComposeProject` 用它；常量与注释写明「面板 6m05s」。`saveCompose`（含 `pull:true`）/ `applyCompose` / `composeAction` / `removeCompose` 保持 150s（agent 120s + 面板 125s）。风险：按钮 busy 最多 6 分钟（已有 `:loading` 态）。
**注意**：XR-2（agent 30s 写超时）才是 pull > 30s 必失败的根因；前端预算修正后仍需 XR-2 一起修。

**回归测试**：`docker-compose-ui.test.mjs` 断言 `pullComposeProject` / `rebuildComposeProject` 使用的常量 > 365000，且 `saveCompose` 仍用 `LONG_TIMEOUT_MS`。

### WCP-6（medium）compose 写请求不带 Idempotency-Key（队长线索 CP-11，成立；旧 D13 仍成立）

**位置**：`web/src/api/docker.ts:1594-1611`（save）、`:1614-1620`（apply）、`:1638-1650`（remove）、`:1664-1679`（up/down）、`:1685-1719`（pull/rebuild/restart/backup）。同文件 `:1332-1338` 已有 `idempotencyKey()`，`:2107` 的 `openBackupImport` 已在用。

**证据**：agent `internal/agentcore/api_docker_compose.go:181-210` 的 `runComposeWrite` → `beginIdempotent`（`api_idem.go:87-94`：带头则落库去重，不带则走旧路径）；面板 `internal/api/nodes_proxy.go:31` 的 `agentWriteHeaders` 已转发 `Idempotency-Key`。链路已通，只差前端。

**观察 vs 期望**：面板预算（125s）< 前端预算（150s）时浏览器可能先超时；此时 agent 仍在 `compose up/down/remove`，操作员再点一次就是第二次执行。期望：同一次意图的重试重放首次响应。

**修复方案**：`docker.ts` 里给这 8 个函数（`saveCompose` / `applyCompose` / `removeCompose` / `composeAction` / `pullComposeProject` / `rebuildComposeProject` / `restartComposeProject` / `backupComposeProject`）加 `headers: { 'Idempotency-Key': idempotencyKey() }`（每次调用生成；组件的 busy 态已防连点，价值主要在网络层重试与代理重试）。若要做到「超时后用户重试也重放」，需要把 key 提到组件状态里保留到成功为止——建议只做前者（最小）。
**风险**：现有 `scripts/docker-ui.test.mjs` 对 `saveCompose` 有正则断言（`/const body: Record<string, unknown> = \{ yaml, up, env \}/`），改 `body` 形状会红；只加 `headers` 不影响。

**回归测试**：`docker-compose-ui.test.mjs` 断言 8 个 compose 写函数都出现 `'Idempotency-Key'`。

### WCP-7（medium）项目列表状态徽标错误

**位置**：`ComposeMasterList.vue:86-92`（`project.containers_stopped ? 'warning' : 'success'` / `containers_stopped ? '部分停止' : '运行中'`）。
**证据**：`internal/dockerctl/compose.go:44-49` 只按容器计数；仅保存未启动的面板项目 `containers_total=0, containers_stopped=0` → 绿色「运行中 0/0」；全部停止的项目 `running=0, stopped=N` → 「部分停止」。
**修复**：按 `containers_total` / `containers_running` 四态：0 容器 → neutral「无容器」；running=0 → 「已停止」；running<total → 「部分停止」；否则「运行中」。
**回归测试**：源码断言徽标表达式同时引用 `containers_total` 与 `containers_running`。

### WCP-8（medium）日志切换项目失败时残留旧日志（旧 L2 仍成立）+ 内联日志竞态

**位置**：`ComposeLogsModal.vue:16-36`（`load()` 失败时不清 `logs`/`truncated`；组件常驻挂载，`project` prop 换值不重置）；`ComposeLogPane.vue:23-43`（`load()` 无请求序号，A 的慢响应可覆盖 B）。
**触发**：打开 A 的日志成功 → 关闭 → 打开 B（B 的 `compose logs` 失败或 WCP-4 的 502）→ 标题是 B，内容是 A。
**修复**：两个组件的 `load()` 在发请求前清空 `logs=''`/`truncated=false`，并用自增 `requestId` 丢弃过期响应（与 `usePagedList.ts:29,39` 一致）。
**回归测试**：源码断言两个 `load()` 都含 `logs.value = ''` 与 `requestId`。

### WCP-9（low）同一错误内联 + toast 两次（旧 L4 仍成立）

**位置**（11 处调用 / 9 个文件）：`ComposeFilePanel.vue:90-92`、`ComposeEditorModal.vue:168-171`、`ComposeActions.vue:97-99`、`ComposeRemoveModal.vue:43-46`、`DockerHostPanel.vue:119-122`、`DockerMirrorSettings.vue:130-135`、`DockerUninstallCard.vue:75-76` 与 `:81-83`、`DockerNetworksTab.vue:114-117` 与 `:140-143`、`DockerVolumesTab.vue:132-135` 与 `:157-160`。
（`DockerAccessSettings.vue:118-122` 已是正确做法：只内联，不 toast。）
**修复**：这些对话框失败后都保持打开并已有内联 alert → 删掉对应的 `toast.error`；`DockerHostPanel.start` / `ComposeActions.restart|backup` / 存储卷与网络的新建弹窗同理。
**回归测试**：源码断言这些文件里 `toast.error` 的出现次数为 0（或只在非对话框场景）。

### WCP-10（low）网络空态 CTA（旧 L8 仍成立）

**位置**：`DockerNetworksTab.vue:226-233`——未过滤的空态 `cta="刷新"`，而存储卷页（`DockerVolumesTab.vue:232`）用的是「创建存储卷」。
**修复**：未过滤空态 `cta="创建网络"` + `@action="openCreate"`，`next` 文案改为「先创建一个 bridge 网络，或启动一个带自定义网络的容器」。
**回归测试**：源码断言 `DockerNetworksTab.vue` 空态含 `openCreate`。

### WCP-11（low）失败重试后「换一个文件」会自动按旧设置恢复

**位置**：`useBundleImport.ts:84`（`retryAfterStage`）、`:192-195`、`stage()` 只在 `!BUNDLE_FILENAME.test()` 时提前返回（`:139-143`），失败路径不清 `retryAfterStage`；`BackupImportModal.vue:60-66`（`pick()` 直接 `stage`）、`:169-171`（「换一个文件」）。
**触发**：冲突 → 点重试 → 上传阶段失败（`phase='failed'`，`retryAfterStage` 仍为 true）→ 点「换一个文件」选**另一个**包 → 校验通过 → 自动 `restore(pending)`，用旧项目名 / 旧端口覆盖恢复新包，用户没有机会看清单。
**修复**：`stage()` 开头 `retryAfterStage.value = false`（只有 `retry()` 显式设置），或在 `stage()` 失败时清除。
**回归测试**：源码断言 `stage(` 内出现 `retryAfterStage.value = false`。

### WCP-12（low）停止 / 重启 Docker 的确认框从不显示运行中容器数

**位置**：`DockerSettingsTab.vue:119`（`<DockerDaemonServiceCard :host="host" …>` 未传 `runningContainers`）；`DockerDaemonServiceCard.vue:26-31`（prop 默认 0）、`:68-77`（`count > 0` 分支永不命中）。
**修复**：`DockerSettingsTab.vue` 传 `:running-containers="host?.containers_running ?? 0"`（`DockerHostStatus.containers_running` 已在 `api/docker.ts:678`）。
**回归测试**：源码断言 `DockerSettingsTab.vue` 的 `DockerDaemonServiceCard` 带 `running-containers`。

### WCP-13（low）nginx 模板描述与实际挂载不符

**位置**：`composeTemplates.ts:15-27`——描述「挂载面板 www 目录下的站点」，YAML 是 `- ./www:/usr/share/nginx/html:ro`；`./www` 解析为 `<项目目录>/www`（`composeDraft.ts:401-412` 的 `resolveBind` 也这么显示），与面板 `<root>/www`（`paths.Layout.WWW()`）无关，容器里是空目录。
**修复**：描述改为「挂载项目目录下的 ./www（首次启动为空目录，需要自己放站点文件）」。
**回归测试**：源码断言描述不含「面板 www」。

### WCP-14（low）未保存 YAML 直接关闭（旧 M9 仍成立，仅遮罩被挡住）

**位置**：`ComposeEditorModal.vue:178-185`（`mask-closable=false`，但 `@cancel="!busy && emit('update:visible', false)"` 让 Esc 直接关）、`:214-216`（「取消」直接关）。
**修复**：`draft` 与 `empty()` 比较得到 `dirty`；`dirty` 时点取消/Esc 弹 `UiTypedConfirm`（或二次确认「放弃未保存的修改？」）。注意 `ComposeEditorModal.vue` 已 241 行，预算充足。
**回归测试**：源码断言存在 dirty 计算与 `UiTypedConfirm`/`confirm` 分支。

### WCP-15（low）可访问性：日志面板键盘不可滚动、导入进度无 live region

**位置**：`ComposeLogPane.vue:61`（`<pre class="console">`，`overflow:auto` 无 `tabindex`）、`ComposeLogsModal.vue:58`（同）、`BackupImportModal.vue:101-112`（上传百分比文本无 `aria-live`）。
**修复**：`<pre tabindex="0">` + `:focus-visible` 描边（用 token）；进度行加 `aria-live="polite"`。
**回归测试**：源码断言 `tabindex="0"` 与 `aria-live`。

## 4. 跨切片请求

| ID | 严重度 | 目标切片 | 文件 / 精确改动 | 理由与证据 |
|---|---|---|---|---|
| XR-1 | **blocker** | backup-glue | `internal/agentcore/docker_backup_import.go:38-39`、`:136-142`：把 `len(m.sessions) >= backupImportMaxSessions` 改成只统计活跃会话（`open`/`ready`/`restoring`），或在 `Cancel`（`:253-267`）、`Finish`（`docker_backup_import_upload.go:178-195`）、`failLocked`（`:151-155`）里把终态会话从 map 删除（对齐 `image_upload.go:290-291`） | 注释写「bounds concurrent imports」，实现却数**全部未过期**会话：24h TTL 内只 `purgeLocked` 删过期项。任意两个会话（成功、失败、已取消都算）之后，第三次 `POST /v1/docker/backups/imports` 恒 409「同时进行的导入任务过多，请稍后再试」，实际要等 24h。与 WCP-1 叠加：一次冲突 + 一次失败重试就把导入功能锁死一天。前端无法自救（`cancelBackupImport` 只置 `cancelled`，不删 map 项） |
| XR-2 | high | compose + host（agentcore） | `internal/agentcore/api_write_deadline.go:29-51`：`extendDockerWriteDeadline` 增加 `DockerActionComposePull` / `ComposeRebuild` / `ComposeRestart` / `ComposeBackup`（按 `dockerctl.Timeout(action)+writeDeadlineMargin`）与 `DockerActionHostInstall` / `HostMirror` / `HostService` / `HostUninstall`；四个 host handler（`api_docker_host_{install,mirror,service,uninstall}.go`）与 `api_docker_compose_actions.go` 调用它 | agent HTTP server `WriteTimeout = apiRequestTimeout = 30s`（`api_server.go:48,213`），Go 在请求读完时设写截止时间；未延长的 handler 超过 30s 就写不出响应 → 面板 `writeInventoryFailure` 回 502 `proxy_failed`（`nodes_inventory.go:117-120`），而 agent 侧操作继续完成。`compose pull`（面板 365s）、`host uninstall`（面板 5m30s）必然超过 30s。全仓只有 `api_docker_backups.go:233`、`api_docker_backup_imports.go:258` 等备份路径做了延长 |
| XR-3 | medium | compose / dockerctl | `internal/dockerctl/errors.go:45-85`：`Timeout` 增加 `case protocol.DockerActionComposeRemove: return 2 * time.Minute`（与 up/down 同档） | `compose.remove` 落到 default 20s；面板给 2m05s（`nodes_compose.go:76`），写超时也按 2m30s 延长（`api_write_deadline.go:31-34`），唯独 agent 的 ctx 是 20s（`docker_compose.go:229` 的 10 分钟被父 ctx 截断）。`compose down` 要等每个容器的 SIGTERM 宽限（默认 10s），多容器项目容易超 20s → 504 `docker_timeout`，文件未删、项目仍在列表。**未实测耗时**（禁止 down） |
| XR-4 | medium | compose | `internal/agentcore/docker_compose.go:207-226`：`Logs` 对没有面板文件的项目不带 `--file`/`--project-directory`（只用 `--project-name`），或返回 `docker_compose_not_found` 404 | WCP-4 的根因；实测 CLI 对不存在的 `--file` 退出 1 |
| XR-5 | medium | compose / dockerctl | `internal/dockerctl/normalize.go:317-333`：`NormalizeProject` 对**新建**（save / restore 的 `project` 改名）拒绝大写与点，只在读路径（list/file/logs/apply）保留宽松；或新增 `NormalizeNewProject` | WCP-3 的服务端兜底；当前前后端同宽，API 直连仍能造出 CLI 拒绝的项目 |
| XR-6 | medium | web-containers + panel | `web/src/views/docker/components/ImagePushModal.vue:47-73`：`pushRef` 变化时重新按 `registryHost()` 匹配（或清空 `registryId`）；`internal/api/docker_registry_inject.go:50-79`：`injectPushCredential` 校验 `registry_id` 对应仓库的 host 与 `reference` 的 host 一致，否则 422 | 打开推送弹窗时按**初始**镜像引用预选已保存仓库；操作员把目标引用改成另一个 registry 后，预选的旧仓库 id 仍被提交 → 面板把旧仓库的用户名/密码注入到对新 registry 的 push（凭据发给操作员没打算给的主机，且必然认证失败）。拉取侧 `injectPullCredential` 按引用 host 解析，不受影响 |

## 5. 已验证为已修复 / 不成立的旧发现

| 旧 ID | 结论 | 证据 |
|---|---|---|
| H2 / D10「仅保存」仍会启动 | **已修复** | `api/docker.ts:1597,1603` 显式发 `up: false`；agent `docker_tool.go:345` `Start: req.Up == nil \|\| *req.Up`；`docker_compose.go:134-136` `!opt.Start` 直接返回，不 pull 不 up |
| H4 读取失败后仍留模板并可保存 | **已修复** | `ComposeEditorModal.vue:46,104-133,210-212`（`loadFailed` 禁用保存、编辑态用空文档而非模板）；`ComposeFilePanel.vue:33,45-52,157-159` |
| H5 设置里刚保存的镜像源不用于安装 | **已修复** | `index.vue:38,84-90,135`（`savedMirror` → `mirror-override`）+ `DockerHostPanel.vue:45-56`（优先 override）+ `DockerSettingsTab.vue:100-105` |
| M3 创建/删除网络不刷新徽标 | **已修复** | `DockerNetworksTab.vue:113,139,150` `emit('changed', total)`；`index.vue:92-95` `onNetworksChanged` → `refreshCounts` |
| M4 保存镜像源即重启无确认 | **已修复** | `DockerMirrorSettings.vue:38,60,93-100,245-253`（已安装时要求输入「重启 Docker」） |
| M11 守护进程未运行没有启动动作 | **已修复** | `DockerDaemonServiceCard.vue:126-128`「启动 Docker」（`START DOCKER`，`docker_host_service.go:23-25,36-47` 一致）；`DockerHostPanel.vue:212-222` 指向设置页 |
| L1 编排页无加载态 | **已修复** | `ComposeMasterList.vue:66` `UiSkeleton` |
| L2 日志切换失败残留 | **部分修复** | 内联 `ComposeLogPane.vue:31-33` 失败清空；弹窗 `ComposeLogsModal.vue` 仍残留（WCP-8） |
| L3 daemon.json 不可解析仍可保存 | **已修复** | `DockerMirrorSettings.vue:57-59` `canSave` 含 `!host.daemon_config_error` |
| L4 内联 + toast 两次 | **仍成立** | WCP-9 |
| L8 网络空态 CTA | **仍成立** | WCP-10 |
| L9 up/down 术语 | **已缓解** | 按钮仍是「启动项目（up）/停止项目（down）」（`ComposeActions.vue:174-185`），但确认框描述已明确「不创建、不重建、不删除容器」（`:49-61`）。按 BRIEF「不写风格」不再列为发现 |
| M9 未保存 YAML 直接关闭 | **部分修复** | 遮罩点击已挡；取消/Esc 仍直接关（WCP-14） |
| M10 加载更多是死控件 | **已修复** | `api/docker.ts:706-714` `queryFilter` 转发 `limit/offset`；agent `api_docker_lists.go:55-69` 解析；`dockerctl/pages.go:126-139` 分页 |
| D2 compose 写 5s 超时 | **已修复** | `nodes_compose.go:71-76` 2m05s / 6m05s |
| D13 无幂等键 | **仍成立（compose）** | WCP-6 |
| D16 卷列表 `count` 是页长 | **仍成立但无前端影响** | `dockerctl/storage.go:158` `out.Count = len(out.Volumes)`；前端用 `result.total ?? result.count`（`DockerVolumesTab.vue:52`）。dockerctl 切片可顺手统一 |
| D18 卸载省略 `keep_data` 会删数据 | **已修复** | `api_docker_host_uninstall.go:17-20,48-52` 指针 + nil→保留；前端 `DockerUninstallCard.vue:29,74` 默认 `true` 与后端一致 |
| 队长线索 CP-3 / CP-4 / CP-11 / CP-12 | **全部成立** | 见 WCP-3 / WCP-4 / WCP-6 / WCP-5 |

## 6. 未能验证项

1. **耗时类**：XR-3（`compose down` 实际超过 20s）、XR-2（pull/uninstall 实际超过 30s）没有实测——BRIEF 禁止 pull/push/down 与破坏性操作，本机也没有容器。结论来自预算表与 Go `net/http` 写截止语义。
2. **浏览器行为**：WCP-1/2/7/8/9/10/11/12/13/14/15 都是源码级结论，没有 Playwright/E2E。
3. **未跑的命令**：`pnpm typecheck`、`node scripts/lint-web.mjs`、`node --test`（阶段 A 内存限制）。注意预算：`DockerHostPanel.vue`(399 行)、`DockerNetworksTab.vue`(398)、`DockerVolumesTab.vue`(397) 已贴近 `lint-web` 的 400 行上限（按 `text.split('\n').length` 计为 400/399/398），阶段 B 往这三个文件加行需先算行数。
4. **XR-1 / WCP-1 的会话状态机**只做了源码推导，没有起 agent 实测（需要真实上传）。
5. `backupOptions.ts`（端口覆盖、属主、门控）逐行读过并与 `dockerbackup/{portoverride,ownership,preflight}.go` 对照，未发现契约偏差；未写临时测试。

## 7. 阶段 B：修复（队长批准）

### 7.1 状态

| ID | 状态 | 改动 |
|---|---|---|
| WCP-1 | 已修复 | `useBundleImport.ts` `retry(opts?)` 接受表单当前设置（无参数时保留上次提交，兼容既有契约）；`BackupRestoreForm.vue` 抽出 `currentOptions()`，「开始恢复」与「用这些设置重新上传并恢复」共用，`retry` 事件带 payload |
| WCP-2 | 已修复 | `useBundleImport.ts` 新增 `outcome`（none/done/refused/failed）；`BackupImportModal.vue` 只在 `outcome !== 'refused'` 时渲染结果；`BackupRestoreResult.vue` 自带 `refused` 兜底（有冲突或没有 project 时显示「恢复没有写入任何数据」） |
| WCP-3 | 已修复 | `composeDraft.ts` 正则改为 CLI 语法 `^[a-z0-9][a-z0-9_-]{0,63}$` + 文案；`ComposeCreateForm.vue` 提示同步；`BackupRestoreForm.vue` 改名用同一正则，清单自带的名字只警告、勾选「恢复后立即启动」时才阻断；`ComposeFilePanel.vue` / `ComposeEditorModal.vue` 对已存在的非法名字给出说明并禁用保存 |
| WCP-4 | 已修复 | `ComposeDetail.vue`：`panel_managed` 才渲染「日志」按钮与 `ComposeLogPane`，仅识别项目显示一行说明（agent 已回 404） |
| WCP-5 | 已修复 | `docker.ts` 在编排函数旁新增 `COMPOSE_UPDATE_TIMEOUT_MS = 370_000`，pull / rebuild 使用（面板 6m05s） |
| WCP-7 | 已修复 | `ComposeMasterList.vue` `statusOf()`：0 容器「无容器」、全停「已停止」、部分「部分停止」、全运行「运行中」 |
| WCP-8 | 已修复 | `ComposeLogPane.vue` / `ComposeLogsModal.vue`：切换项目即清空文本，`requestId` 丢弃过期响应 |
| WCP-9 | 已修复 | 删掉 11 处与内联 alert 重复的 `toast.error`（9 个文件）；行级动作（重启 / 备份 / 应用文件）保留 toast |
| WCP-10 | 已修复 | `DockerNetworksTab.vue` 未过滤空态 CTA 改为「创建网络」 |
| WCP-11 | 已修复 | `useBundleImport.ts` 新增 `pickFile()`（手动选文件时解除自动恢复）；弹窗 `pick()` 改用它 |
| WCP-12 | 已修复 | `DockerSettingsTab.vue` 传 `:running-containers="host?.containers_running ?? 0"` |
| WCP-13 | 已修复 | `composeTemplates.ts` nginx 模板描述改为「项目目录下的 ./www（首次启动是空目录）」 |
| WCP-14 | 已修复 | `ComposeEditorModal.vue`：`loaded` 快照 + `dirty`，取消 / Esc / 遮罩都走 `requestClose()`，有改动时要求输入「放弃修改」 |
| WCP-15 | 已修复 | 两个日志 `<pre tabindex="0">`（全局 `[tabindex]:focus-visible` 焦点环）；导入进度与阶段提示 `aria-live="polite"` |
| WCP-6 | **暂缓**（队长决定，与 CP-11 同一决定） | 未改 |
| CP-5 / X-2 | 已修复 | `ComposeActions.vue`：`showMemberActions`（仅识别且零成员时隐藏 up/down；面板托管零成员保留，因为 agent 的 up 会回退到 Apply）；`docker.ts` `composeAction` 返回 `DockerComposeActionResult = DockerComposeResult \| DockerComposeSaveResult`；`appliedFile()` 判形状：save 形状提示「已应用存储的编排文件并启动（N 个服务）」，成员形状保持原文案，down 空结果提示「没有需要停止的成员」；up 的确认框文案在零成员时说明会按文件启动 |
| HO-13 | 已修复 | `UNINSTALL_TIMEOUT_MS` 360s → 380s；新增 `HOST_MIRROR_TIMEOUT_MS = 180_000`（原为共享 `WRITE_TIMEOUT_MS`=120s，不是任务里写的 150s）；卸载文案改为「停止全部容器（不删除容器本身）」 |

### 7.2 改动文件（+新增 / -删除）

```
web/src/api/docker.ts                                   +29/-7
web/src/views/docker/composeDraft.ts                    +8/-2
web/src/views/docker/composeTemplates.ts                +1/-1
web/src/views/docker/useBundleImport.ts                 +33/-2
web/src/views/docker/components/BackupImportModal.vue   +9/-6
web/src/views/docker/components/BackupRestoreForm.vue   +45/-9
web/src/views/docker/components/BackupRestoreResult.vue +15/-2
web/src/views/docker/components/ComposeActions.vue      +44/-10
web/src/views/docker/components/ComposeCreateForm.vue   +1/-1
web/src/views/docker/components/ComposeDetail.vue       +15/-2
web/src/views/docker/components/ComposeEditorModal.vue  +40/-4
web/src/views/docker/components/ComposeFilePanel.vue    +11/-2
web/src/views/docker/components/ComposeLogPane.vue      +19/-3
web/src/views/docker/components/ComposeLogsModal.vue    +19/-3
web/src/views/docker/components/ComposeMasterList.vue   +16/-5
web/src/views/docker/components/ComposeRemoveModal.vue  +1/-1
web/src/views/docker/components/DockerHostPanel.vue     +1/-1
web/src/views/docker/components/DockerMirrorSettings.vue +1/-2
web/src/views/docker/components/DockerNetworksTab.vue   +5/-5
web/src/views/docker/components/DockerSettingsTab.vue   +6/-1
web/src/views/docker/components/DockerUninstallCard.vue +5/-8
web/src/views/docker/components/DockerVolumesTab.vue    +2/-2
web/scripts/docker-compose-ui.test.mjs                  新增 552 行 / 13 个测试
```

### 7.3 验证（真实退出码）

| 命令 | 退出码 | 结果 |
|---|---|---|
| `node scripts/lint-web.mjs` | 0 | `lint-web: 0 violation(s)` |
| `flock … node --test scripts/docker-ui.test.mjs scripts/docker-log-live.test.mjs scripts/docker-compose-ui.test.mjs` | 0 | tests 84 / pass 84 / fail 0 |
| `flock … pnpm typecheck` | 0 | `vue-tsc --noEmit` 无输出 |

`scripts/docker-ui.test.mjs`（web-containers 的文件）**未修改**，且全部通过：实现时保留了它断言的源码形状
（`:published="result?.published_ports ?? []"`、`retryAfterStage.value = true`、`void stage(file.value)`、
`composeDraftProblems(current.value, props.defaultProjectDir)`），新行为通过 `outcome` / `pickFile` / 可选参数 `retry(opts?)` 叠加。

### 7.4 阶段 B 的判断与遗留风险

1. **WCP-3 的编辑路径**：后端（compose 切片）已在 `SaveProject` 复核并 422，所以已有的大写/带点项目在 UI 上也被禁用保存并给出说明（`ComposeEditorModal.vue`、`ComposeFilePanel.vue`）。原计划的「已有名字不参与校验」被放弃：那会让前端只靠后端报错，而且 lint 预算不允许在 `ComposeCreateForm.vue` 里加分支（该文件一度到 409 行，已回到 397 行）。旧项目只能删除后用新名字重建。
2. **CP-5 的按钮可见性**：第一条指令写「panel_managed 且零容器不显示 up/down」，第二条（agentcore 已让 up 回退到 Apply，并要求前端兼容两种形状）说明按钮必须可达。按最新信息实现为「仅识别且零成员才隐藏」，如需恢复第一条的字面行为请告知。
3. **HO-13 镜像源超时**：任务里写 `docker.ts:808` 是 150s，实际是共享的 `WRITE_TIMEOUT_MS`（120s，web-containers 的函数也在用）。按要求改成 180s，没有动共享常量；卸载的 `UNINSTALL_TIMEOUT_MS` 只被 `uninstallDocker` 使用，原地改值。
4. **预算**：`DockerHostPanel.vue` 399→398、`DockerNetworksTab.vue` 398→398、`DockerVolumesTab.vue` 397→397 行（均为 `wc -l`），lint 0 违规。
5. **未实测**：修复后的浏览器行为没有 E2E；状态机与纯函数有单测（13 个），组件级改动是源码契约断言。

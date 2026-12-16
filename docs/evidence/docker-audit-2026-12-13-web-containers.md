# Docker 前端审查（容器 / 镜像 / 日志 / 终端 / 总览 / 创建 / 批量 / 清理）— 2026-12-13

- 切片：`web-containers`（分支 `audit/web-containers`）
- 模式：阶段 A，只读审查 + 临时验证脚本（已删除）。未改任何产品代码。
- 基线：工作树快照（2026-12-13 14:04Z）。

## 1. 范围与方法

**读完的文件（全部，未抽样）**

- `web/src/api/docker.ts`（2225 行，含共享的 compose/backup/host 客户端函数，只做契约核对）
- `web/src/views/docker/` 顶层：`index.vue`、`DockerTabPanels.vue`、`DockerPageGate.vue`、`format.ts`、`catalog.ts`、`containerView.ts`、`useContainerList.ts`、`useContainerBulk.ts`、`useContainerLogs.ts`、`logStream.ts`、`useImagePull.ts`、`usePagedList.ts`
- `web/src/views/docker/components/`：`Container{Card,Table,InspectModal,LogsModal,StatsModal,TerminalModal,RenameModal,BackupExportModal,ViewToggle}.vue`、`Docker{ContainersTab,OverviewTab,StatusBar,BulkBar,BulkSection,CreateEntry,ConfirmModal,PruneEntry,PruneMenu,Note,ImagesTab,OnlineImagesTab}.vue`、`CreateContainerModal.vue`、`SingleContainerForm.vue`、`Image{BuildEntry,LoadEntry,PullModal,PushModal,RowMenu}.vue`
- 测试：`web/scripts/docker-ui.test.mjs`（3029 行）、`web/scripts/docker-log-live.test.mjs`
- 相邻层（只读）：`pkg/protocol/docker*.go`、`internal/agentcore/api_docker*.go`（logs_stream / images / lists / prune / pull / push / stats_batch / confirm）、`internal/agentcore/docker_{tool,stats_cache,pull,push}.go`、`internal/dockerctl/{normalize_create*,user_create*,containers_create,pages,logs,logs_stream,errors,ports,client}.go`、`internal/api/nodes_docker*.go`、`internal/api/nodes_proxy_read.go`、`internal/api/nodes_inventory.go`、`internal/modules/docker/{agent,http_images_extra}.go`、`web/src/views/terminal/session.ts`、`web/src/api.ts`、`web/src/components/ui/{UiTable,UiPageTabs,TableFooter}.vue`、`web/src/errors.ts`

**验证手段**

- 代码路径推导（绝大多数发现）。
- 临时脚本 `web/scripts/_tmp-wc-verify.mjs`（已删除）：用 typescript 转译真实的 `useContainerLogs.ts`，替换 `vue` / `api/docker` 为桩，喂一个 2600 行的假 SSE 流，断言显示上限后的行为。输出见 WC-1。
- 只读 Docker 命令：`docker image inspect <ref>`（验证镜像引用语法，不 pull/push）。
- 按队长通知，阶段 A **未运行** `pnpm typecheck` / `lint-web` / 全量 `node --test` / `pnpm build`。

**严重度**：blocker 0、high 0、medium 8、low 8（共 16 条）。

## 2. 发现表

| ID | 严重度 | 位置 | 问题 | 证据 | 修复方案 | 回归测试 |
|---|---|---|---|---|---|---|
| WC-1 | medium | `web/src/views/docker/components/ContainerLogsModal.vue:173`；`web/src/views/docker/useContainerLogs.ts:49-50,94-111` | 跟随日志到 2000 行显示上限后，自动滚动永久失效：视图只 `watch(() => lines.value.length, scrollIfFollowing)`，而 `append()` 在到达上限后长度恒为 2000（新行 push 后立刻 shift 旧行）。操作员看到日志框冻结，但底部「已丢弃较早 N 行」还在涨。 | 临时脚本（真实 composable + 假 SSE）：2600 行流后 `{length:2000, dropped:600}`；再 resume 10 行后 `{length:2000, dropped:610, lastLine:line-2609}`；长度观察器只触发一次 `stream:2000`。即新行确实到达、长度不变、watcher 不可能再触发。 | `useContainerLogs` 暴露一个只增的 `received` 计数（`append()` 每行 +1），modal 改为 `watch(received, scrollIfFollowing)`（或同时 watch `dropped`）。不动上限与裁剪逻辑。 | `web/scripts/docker-log-live.test.mjs` 新增：转译 composable，喂 >2000 行 + resume，断言 `received` 递增而 `lines.length` 不变；再加一条源码断言 `watch(received`（或 `dropped`）出现在 modal。 |
| WC-2 | medium | `web/src/views/docker/components/DockerOverviewTab.vue:44-45,125-133,145-149,167-171,193-201`；`web/src/views/docker/DockerTabPanels.vue:64-71`；`web/src/views/docker/index.vue:99-102` | 总览的「存储卷数量」和三个「占用空间」只在 `onMounted` 读一次 `getDockerHost()`；没有 refreshToken、没有 status 监听，「重试」按钮只在 `countError` 非空时出现。清理（prune）后 `index.vue` 只 bump token 给列表页签 + 重读 status，总览的磁盘占用与卷数保持旧值；创建/删除卷同理。清理完看不到释放的空间，必须整页刷新。 | 代码路径：`DockerTabPanels` 只给 containers/images/networks/volumes 传 `:refresh-token`，总览不传；`DockerOverviewTab` 无 `watch`，`retryCounts` 唯一入口是 `v-if="countError"` 里的按钮。`df`/`volumeTotal` 全部来自本地 `host` 快照。 | `DockerTabPanels` 给总览传 `:refresh-token`；`DockerOverviewTab` 增加 `watch(() => props.refreshToken, retryCounts)`，并把「重试/刷新」按钮改成常驻（无错误时也显示「刷新」）。 | `docker-ui.test.mjs` 新增：断言总览模板接受 `refresh-token` 且脚本里有对应的 `watch`；断言刷新按钮不再被 `v-if="countError"` 包住。 |
| WC-3 | medium | `web/src/views/docker/catalog.ts:25-31` | 在线镜像目录的 `nginx:alpine` 条目 `pull: "nginx:alpine:1.27-alpine"` 不是合法 Docker 引用（tag 不能含 `:`）。该行的「拉取」与「创建容器」100% 失败。agent 的 `NormalizeImageRef` 只校验字符集，所以错误来自 daemon（`invalid reference format`），不是 422。 | `docker image inspect "nginx:alpine:1.27-alpine"` → `Error response from daemon: invalid reference format`；对照 `nginx:1.27-alpine` → `No such image`（语法合法）。对 catalog.ts 里全部 75 个 `pull` 值跑同一只读检查，只有这一个非法。 | 改成 `pull: "nginx:alpine"`（或删除该重复条目）。 | `docker-ui.test.mjs` 新增纯函数/数据测试：遍历 `DOCKER_CATALOG`，断言每个 `pull` 最多一个 `:` 且 tag 匹配 `^[\w][\w.-]{0,127}$`、digest 形态合法。 |
| WC-4 | medium | `web/src/views/docker/components/DockerOnlineImagesTab.vue:32,85-90`；`web/src/views/docker/components/ImagePullModal.vue:28-30` | 目录行的「拉取」把引用写进 `pullTarget`，但 `pullTarget` 全文只有声明和这一处赋值，从未被读取；`ImagePullModal` 打开时又执行 `reference.value = ''`。结果是点「拉取」弹出**空输入框**，目录宣称的「预填拉取」不存在（创建路径的 `initial-image` 预填是好的）。 | grep：`pullTarget` 只出现在 `:32` 与 `:86`；`ImagePullModal` 的 `watch(visible)` 清空 `reference`，其 props 里没有 initial 引用；`DockerOnlineImagesTab:197-205` 给 modal 只传 busy/error/progress。 | 给 `ImagePullModal` 增加可选 `initialReference`，打开时 `reference.value = props.initialReference ?? ''`；`DockerOnlineImagesTab` 传 `:initial-reference="pullTarget"`（images 页签不传，行为不变）。 | `docker-ui.test.mjs`：断言 modal 打开时使用 `initialReference`，且在线镜像页签传入 `pullTarget`。 |
| WC-5 | medium | `web/src/views/docker/components/ImageBuildEntry.vue:28-29,101-108,130-132`；`web/src/views/docker/components/ImageLoadEntry.vue:23,47-56,77-80`；`web/src/views/docker/components/ImagePushModal.vue:47-56,82` | (a) 构建/导入组件没有 `onBeforeUnmount`：路由切走或 daemon 变不可用（`index.vue:140` 的 `v-if` 卸载整个页签树）时，构建轮询 `setInterval` 与上传 `AbortController` 都继续；上传完成后仍会调用 `buildImage()`/`loadImage()`，即在用户已离开后启动一次真实构建/导入。(b) 构建与推送都没有「重新接上进度」：重新打开构建弹窗 `reset()` 清空进度，推送弹窗打开时 `progress = null`；agent 上仍在运行的构建/推送既看不到进度也**无法取消**（唯一取消入口在弹窗内且依赖本地 `progress.running`）。对比 `useImagePull.ts:76-88,97` 有 `resume()` 与卸载清理。 | 代码路径：两个文件均无 `onBeforeUnmount`（grep 全仓只有 PushModal:82、useImagePull:97、useContainerLogs:386 有）；`UiPageTabs` 用 `v-if="mounted.has(key)"` + `v-show`，切页签不卸载，只有离开 Docker 页或 status 翻转才卸载；构建/推送进行中弹窗本身关不掉（`on-before-cancel: () => !busy`），所以丢失只能来自路由/状态翻转。 | 构建/导入：`onBeforeUnmount(() => { stopTimer(); controller?.abort() })`；构建/推送：`open()` 时先 `getBuildStatus()`/`getPushStatus()`，若 `running` 则直接进入进度视图并起轮询（与 pull 的 `resume()` 同形）。 | `docker-ui.test.mjs`：断言两个组件含 `onBeforeUnmount` 且其中调用 `stopTimer`/`controller?.abort()`；断言 open 路径调用 `getBuildStatus` / `getPushStatus`。 |
| WC-6 | medium | `web/src/api/docker.ts:19-21,1044-1050,1242-1248,1264-1274` | 前端超时预算低于面板/agent：(1) `saveDockerImage` 与 `loadImage` 用 `LONG_TIMEOUT_MS=150s`，而面板分别是 `dockerctl.Timeout(ImageSave)+margin`（5m30s，`internal/api/nodes_docker_exports.go:46`）与 `Timeout+5s`（5m05s，`internal/modules/docker/agent.go:56`），agent 预算 5 分钟（`internal/dockerctl/errors.go:58-61`）。大镜像导出/大归档导入（弹窗写「最大 4 GiB」）在 150s 被浏览器中止，面板请求 context 随之取消，agent 侧工作被打断；用户重试就重复一次。(2) `getContainerStats` 用 `READ_TIMEOUT_MS=30s` < 面板 35s（`internal/api/nodes_proxy_read.go:64-69`）。 | 三层预算逐行核对（见位置列）。旧 D3 修后端预算时没有同步前端常量。 | 新增 `IMAGE_IO_TIMEOUT_MS = 6 * 60_000`，`saveDockerImage`/`loadImage` 改用它；`getContainerStats` 改用 40s（或新增 `STATS_TIMEOUT_MS`）。不碰共享的 `queryFilter`/`putUploadChunk` 等。 | `docker-ui.test.mjs`：断言 `saveDockerImage`/`loadImage` 传入的常量 ≥ 6 分钟、stats ≥ 35s。 |
| WC-7 | medium | `web/src/views/docker/useContainerBulk.ts:74-104`；`web/src/views/docker/components/DockerBulkBar.vue:34,39`；`web/src/views/docker/components/DockerContainersTab.vue:227-242` | 批量操作点「停止剩余」后，toast 把**从未派发**的容器算成成功：`成功 = total - failed - skipped`。同时 `selected` 被清空，批量条（`v-if="total"`）连同「已停止派发剩余操作」提示一起消失，只剩这条错误结论。 | 代码路径 + 算术：选 10 个，处理 4 个（3 成功 1 失败）后取消 → `total=10, failed=1, skipped=0` → toast「停止完成：成功 9，失败 1，跳过 0」，实际 6 个未被处理。 | 维护显式 `succeeded` 计数；toast 用 `成功 ${succeeded}，失败 ${failed}，跳过 ${skipped}`，取消时补「未处理 ${total-done}」；取消时不要立刻清空 `selected`（或让 bar 在 `canceled` 时保持可见）。 | 新增纯逻辑测试（转译 `useContainerBulk.ts` 或抽出的纯函数）：10 个目标、4 个后取消 → 断言 `succeeded=3`、`failed=1`、未处理 6，toast 文案不含「成功 9」。 |
| WC-8 | low | `web/src/views/docker/components/ContainerStatsModal.vue:28-46,66-68`；`web/src/api/docker.ts:1044-1050` | 旧 D15 仍成立：资源占用弹窗的「刷新」在 60s 内返回同一个缓存样本。后端单容器 stats 路由不接受任何刷新参数（`internal/agentcore/api_docker.go:141-145`），`cachedStats` 无条件用 60s TTL、忽略 `Force`（`internal/agentcore/docker_stats_cache.go:117-123`）；只有批量路由 `/v1/docker/stats?refresh=1` 认 `Force`（`:47-61`），而前端从不调用它。弹窗文案已说明缓存，但按钮仍是空操作。 | 代码路径（三处位置列）。本机无容器，未实测 `read_at` 重复。 | 前端：`getContainerStats(id, refresh=false)` 在 `refresh` 时带 `?refresh=1`，弹窗「刷新」传 true。后端：见跨切片请求 X-1。 | 前端测试：断言 stats 刷新路径带 `refresh=1`；agentcore 测试：连续两次 `?refresh=1` 的 `read_at` 不同。 |
| WC-9 | low | `DockerContainersTab.vue:189-192`；`ContainerRenameModal.vue:51-54`；`CreateContainerModal.vue:156-160,191-195`；`ImageRowMenu.vue:77-80,100-103,117-120`；`DockerPruneEntry.vue:57-66`；`ImagePushModal.vue:95-98,119-123`；`DockerImagesTab.vue:118-120`；`DockerOnlineImagesTab.vue:76-78` | 旧 L4 仍成立：弹窗保持打开的失败同时写内联 alert 和 toast，同一句话出现两次（删除容器、重命名、创建、保存 compose、标记/导出/删除镜像、清理、推送、拉取失败）。 | 逐处代码：`error.value = describeDockerError(e)` 后紧跟 `toast.error(...同一字符串)`。 | 这些路径只保留内联（弹窗仍在，toast 删掉）；仅行级/页级动作（`lifecycle()` 的 toast）保留 toast。 | `docker-ui.test.mjs`：对上述组件断言 `catch` 块里不再同时出现 `error.value =` 与 `toast.error`。 |
| WC-10 | low | `web/src/api/docker.ts:726-758,760-767` | `describeDockerError` 没有 504 `upstream_timeout`、502 `proxy_failed`、503 `agent_api_unavailable` 的解释（面板在 `internal/api/nodes_inventory.go:108-119` 发出这些码），`web/src/errors.ts` 的 `CODE_TEXT` 也没有。中文界面里显示原始英文 `upstream_timeout: the node agent did not answer in time`，且没有任何「操作可能仍在执行，不要盲目重试」的提示；相邻的客户端 `timeout` 反而有提示。 | 代码路径 + 错误码表核对。 | 在 `ERROR_HINTS` 补三条：`upstream_timeout`（面板等 agent 超时；操作可能仍在节点上执行，先刷新列表确认再决定是否重试）、`proxy_failed`、`agent_api_unavailable`。 | `docker-ui.test.mjs`：`describeDockerError(new ApiError(504,'upstream_timeout',...))` 断言返回中文提示且包含原 message。 |
| WC-11 | low | `web/src/views/docker/format.ts:104-106`；`web/src/views/docker/components/ImageRowMenu.vue:34,108-123,180-192` | 旧 L5 仍成立：镜像删除只认 `repo_tags[0]`（或 ID）。多 tag 镜像的删除弹窗只能输入第一个 tag，无法选择要删的 tag；想删另一个 tag 必须按列表顺序先删前面的。 | 代码路径：`reference = imageReference(image)`；`submitRemove` 要求 `typed === reference`，并把它同时作为路径与 `?confirm=`。 | 删除弹窗列出 `repo_tags`，用 `UiSelect`/`UiRadio` 选目标引用（默认第一个），typed 校验与请求都用所选引用。 | `docker-ui.test.mjs`：断言删除弹窗渲染 `repo_tags` 选择器，且 `removeDockerImage` 用所选引用。 |
| WC-12 | low | `ContainerLogsModal.vue:245,262-270`；`ImagePullModal.vue:89-113`；`ImagePushModal.vue:180-198`；`ImageBuildEntry.vue:168-179,188-202`；`ImageLoadEntry.vue:98-110` | 旧 L6 部分仍成立：日志滚动区 `div.log-shell` 没有 `tabindex`/role（键盘滚动依赖浏览器实现），日志状态与拉取/推送/构建/导入的异步进度文本都没有 `aria-live`（批量条 `DockerBulkBar.vue:34` 有）。 | grep：我的文件里只有 `DockerBulkBar.vue:34` 有 `aria-live`；`log-shell` 无 tabindex。 | `log-shell` 加 `tabindex="0"` + `role="log"` + `aria-live="polite"`（或只给状态 tag 加 live）；各进度块的百分比/状态行加 `aria-live="polite"`。 | `docker-ui.test.mjs`：断言这些位置含 `aria-live` / `tabindex="0"`。 |
| WC-13 | low | `web/src/views/docker/components/DockerOnlineImagesTab.vue:27,57-62`；`web/src/views/docker/catalog.ts` | 来源筛选有「常用」，但目录里没有任何 `source: "常用"` 的条目（`grep -c '"常用"' catalog.ts` = 0），选中后永远是空表 + 「清除搜索」。 | grep 结果。 | 删掉该选项（或在目录里补条目）。 | `docker-ui.test.mjs`：断言 `sourceOptions` 的每个值在 `DOCKER_CATALOG` 里至少出现一次。 |
| WC-14 | low | `web/src/views/docker/useImagePull.ts:37-41`；`web/src/views/docker/components/ImagePullModal.vue:115-123` | 拉取状态轮询一次失败（网络抖动）后：`stopTimer()`、`busy=false`，但 `progress` 仍是 `running:true` 的旧快照。弹窗因此只显示「取消拉取」（「重新拉取/关闭」在 `v-else` 里），点取消会得到 409「当前没有正在进行的镜像拉取」；只能靠遮罩/Esc 关闭再重开。 | 代码路径：`poll()` 的 catch 不清 `progress`；`running = props.progress?.running === true`；`v-if="running"` 只渲染取消按钮。 | `poll()` 失败时把 `progress` 标记为不可取消（`progress = {...progress, running:false}`）或让弹窗在 `!busy && error` 时显示「重新拉取/关闭」。 | `docker-ui.test.mjs`：断言 `poll()` 的 catch 之后 `running` 为假，或弹窗在错误态显示关闭按钮。 |
| WC-15 | medium | `web/src/views/docker/components/DockerOnlineImagesTab.vue:71-79`；`web/src/views/docker/DockerTabPanels.vue:79-81` | 从在线镜像目录拉取成功后不通知任何页面：`onPullFinished` 只 toast + 关闭 + `resetPull()`，组件没有 `emit`；`DockerTabPanels` 渲染 `<DockerOnlineImagesTab />` 也没挂监听。镜像页签（已挂载）与「镜像」徽标保持旧值，直到用户手动刷新。 | 代码路径（两处位置列）+ 组件无 `defineEmits`。 | `DockerOnlineImagesTab` 增加 `emit('changed')`，`onPullFinished` 的 `done` 分支发出；`DockerTabPanels` 加 `@changed="emit('changed')"`。 | `docker-ui.test.mjs`：断言在线镜像页签声明 `changed` 并在拉取完成时发出，且 `DockerTabPanels` 监听它。 |
| WC-16 | low | `web/src/views/docker/components/SingleContainerForm.vue:59-71,131-136,247-267` | 内存/CPU 限额越界（<6 MiB、>1 TiB、<0.01 核、>64 核）或填了非数字时，`limitsValid=false` → 提交按钮被禁用，但两个字段的 `extra` 文案只讲「必须同时填写或同时留空」，从不提范围。操作员看到按钮灰掉却不知道原因（后端 422 的明确文案因此永远看不到）。 | 代码路径：`limitsValid` 范围与 `normalize_create_limits` 一致（6 MiB–1 TiB / 0.01–64 核），但模板没有对应的提示分支。 | 给两个 `UiFormItem` 增加越界/非数字时的 `validate-status="error"` 与具体 `extra`（「内存需在 6 MiB–1 TiB 之间」「CPU 需在 0.01–64 核之间」）。 | `docker-ui.test.mjs`：断言限额字段存在范围错误提示分支。 |
| WC-17 | medium（补充批准，XR-6 前端半边） | `web/src/views/docker/components/ImagePushModal.vue:47-73`（打开时按镜像 host 预选已保存仓库） | 打开弹窗时按镜像 host 预选了已保存仓库，之后目标引用与凭据来源都可改：引用换成另一个 registry host 而仓库选择没变时，面板会把**旧仓库的凭据**注入给新 registry 的 push。 | 代码路径：`loadRegistries()` 的 `registryHost(item.url) === registryHost(pushRef.value)` 只在预选时比较一次；`submit()` 只看 `registryId !== ''`。 | 两侧分开比较：引用侧 `referenceHost()`（Hub 短名 → `docker.io`）、仓库侧 `savedRegistryHost()`（沿用 `registryHost`，去 scheme、单标签保持 `''`）；不一致时清空 `registryId` 并提示重新选择，`submit()` 与按钮拒绝提交。host 切片在后端补 422 校验。 | `docker-ui.test.mjs`：把组件脚本连同真实 `dockerRegistries.ts` 转译后导入，直接断言 `referenceHost` / `savedRegistryHost` 的比较结果（Hub 短名匹配 Hub 行、不匹配 `registry.example.com` 行；单标签行与任何引用都不匹配）。 |

**最高风险**：WC-5（离开页面后仍在启动构建/导入，且运行中的构建/推送失去取消入口）与 WC-6（前端超时 < 面板/agent，大镜像导出/导入在 150s 被切断）。两者都是「用户已离开或已放弃，后端仍在执行」的组合。

## 3. 跨切片请求

| ID | 目标切片 | 文件 / 改动 | 理由 |
|---|---|---|---|
| X-1 | agentcore | `internal/agentcore/api_docker.go:141-145` 接受 `?refresh=1` 并写入 `DockerManageRequest{Force: refresh}`；`internal/agentcore/docker_stats_cache.go:117-137` 的 `cachedStats` 在 `force` 时跳过 60s 缓存并重采样 | WC-8：单容器 stats 无法绕过 60s 缓存，前端「刷新」是空操作。批量路由已有 `Force` 语义可复用。 |
| X-2 | panel | `internal/api/nodes_proxy_read.go:64-80`：Docker 列表读（containers/images/networks/volumes）用 BFF 5s 默认预算，而 agent 侧预算 20s（`internal/dockerctl/errors.go:83`）。建议对 Docker 读种类用 `dockerctl.Timeout(action)+margin` | 慢 daemon 上列表会 504，前端只能显示未翻译的 `upstream_timeout`（WC-10）。与旧 D2/D3 同类，只修了写路径。 |
| X-3 | panel + agentcore | 批量 stats 路由不受容器白名单约束：`GET /api/v1/docker/stats?ids=` 在面板走通用读代理，`dockerContainerReadAllowed` 因路径里没有容器引用直接放行（`internal/api/nodes_docker_policy.go:112-119`），agent 侧也明确不查白名单（`internal/agentcore/api_docker_stats_batch.go:14-18`）；而单容器 `/v1/containers/{id}/stats` 是 403 强约束的。UI 从不调用该路由，但管理员会话可手工构造。请面板按白名单过滤 `ids`，或从清单里去掉该路由。 | 策略门一致性（只读、仅管理员，但与 allowlist 语义冲突）。前端**不会**改用该路由来修 WC-8。 |
| X-4 | dockerctl | 旧 D9 仍成立：镜像不存在时 `CreateContainer` 用 `CodeDockerContainerNotFound`（`internal/dockerctl/containers_create.go:71`、`client.go:267-268`），且 404 不带 daemon 详情。创建弹窗会显示「容器不存在或已被删除：Docker 对象不存在」，而在线镜像目录的「创建容器」恰好会预填尚未拉取的镜像。 | 错误信息误导；一行映射即可（`No such image` → `docker_image_not_found`）。 |
| X-5 | （无） | `web/src/api/docker.ts` 是共用文件；本切片计划只改 `saveDockerImage` / `loadImage` / `getContainerStats` 及其常量，不触碰编排/备份/主机/仓库/网络/卷的客户端函数与共享 helper（`queryFilter`、`mirrorRequestBody`、`putUploadChunk`、`idempotencyKey`）。 | 避免与 web-compose 冲突。 |

## 4. 已验证为已修复 / 不成立的旧发现

| 旧 ID | 结论 | 依据 |
|---|---|---|
| H1 | 已修复 | `internal/dockerctl/user_create.go:47-49` 生成 `sp-<12hex>`，面板在 `internal/api/nodes_docker_policy.go:228-231` 改写空名字再查白名单；`SingleContainerForm.vue:187` 的文案「12 位小写十六进制」与 `GeneratedContainerName()` 一致。 |
| H2 / D10 | 已修复（线上一致） | `saveCompose(project, yaml, up=false)` 发出 `up:false`，agent 尊重 `up`；`CreateContainerModal.vue:165-198` 的「仅保存 / 保存并启动」分别传 false/true。 |
| H3 | 已修复 | `DockerImagesTab.vue:137-145` 打开时 `resume()`，没有运行中的拉取就 `reset()`；`ImagePullModal.vue:119-122` 提供「重新拉取」。 |
| M1 | 已修复 | `DockerContainersTab.vue:96-99` 用 `status.containers_running`（`DockerTabPanels.vue:74`），变更后 `refreshCounts()` 刷新。 |
| M2 | 已修复 | `actionsLocked` + `busyName` 提示（`ContainerTable.vue:80-119`、`ContainerCard.vue:33-72`），并发点击有 `toast.info`。 |
| M3（网络徽标） | 已修复 | `DockerNetworksTab` → `@network-count` → `index.vue:92-95`，总览 `watch(networkCount)` 同步。 |
| M6 | 已修复（推送） | `ImagePushModal.vue:82` `onBeforeUnmount(stopTimer)`。构建/导入仍有缺口 → WC-5。 |
| M7（日志） | 已修复 | 跟随流（`api_docker_logs_stream.go`）+ `useContainerLogs` 游标/退避/暂停恢复；15s keepalive。stats 仍为缓存快照 → WC-8。 |
| M8 | 已修复 | 详情显示环境变量（脱敏，`ContainerInspectModal.vue:197-219`）；创建表单有网络/内存/CPU（`SingleContainerForm.vue`）。 |
| M10 / D17 | 已修复 | `queryFilter`（`docker.ts:706-714`）转发 `limit/offset`；agent 解析并返回 `total/has_more`（`api_docker_lists.go:28-39`、`pages.go`）；搜索在分页前过滤（`pages.go:22-28`）。 |
| D4 | 已修复 | `internal/dockerctl/logs.go:134-157` `rollingTail` 保留最新字节；UI 文案「快照已截断（保留最新）」准确。 |
| D6 | 已修复 | `client.go:254-256` 端口冲突 → `docker_conflict`（409）并保留 daemon 原文。 |
| L2（容器日志残留） | 不成立 | `start()`（非 append）与 `loadSnapshot()` 都先 `resetBuffer()`，切换容器不会残留旧日志。 |
| L5（导出死代码） | 不成立 | `exportVisible` 死弹窗已删除，导出直接下载（`ImageRowMenu.vue:85-106`）；多 tag 删除仍只认第一个 tag → WC-11。 |
| L6（文件选择器焦点） | 不成立 | `ImageLoadEntry.vue:113-124` 隐藏 input + 可见按钮；批量条已有 `aria-live`。其余 → WC-12。 |
| L10 | 部分不成立 | 测试标题/注释仍是旧说法（`docker-ui.test.mjs:33-35`「image verbs stay legacy」、`:569` 起的页签断言只覆盖部分 key），属文档漂移，不单列发现。 |

## 5. 仍然成立但属于其他切片（无前端动作）

- **D9** 镜像不存在报成容器不存在 → X-4。
- **D12** inspect 不回填已发布端口（`internal/dockerctl/containers.go:203` 附近无 `Ports` 填充）；前端已有兜底（`ContainerInspectModal.vue:105-108`），无需改动。
- **D13** Docker 写操作仍无 `Idempotency-Key`（只有上传有）。前端「每次点击生成新 key」对用户手动重试没有帮助，需要产品级设计，本切片不动。
- **D15** → WC-8 + X-1。
- **D16** 卷列表 `Count` 是页长（`internal/dockerctl/storage.go:145-161`），UI 用的是 `total`，无影响。

## 6. 未能验证项

- 未运行浏览器/E2E：弹窗交互（自动滚动、目录拉取、创建弹窗、离开页面后的轮询）均为代码路径推导；WC-1 例外，已用临时脚本驱动真实 composable 验证（脚本已删除，输出记录在 WC-1）。
- 未实测 stats 60s 缓存（本机无容器）；未实测大镜像导出/导入的 150s 截断（只读约束禁止 pull/push/大归档导入）。
- 未运行 `pnpm typecheck` / `lint-web` / `node --test` / `pnpm build`（队长通知：阶段 A 内存紧张）。基线由队长实跑为绿。
- `web/src/views/terminal/session.ts`（无归属）只读核对：票据、resize、断开、卸载清理均正常，未发现需要跨切片请求的问题。

## 7. 阶段 B：修复状态（2026-12-13，队长批准 WC-1…WC-16 + 补充 WC-17）

### 7.1 状态

| ID | 状态 | 改动 | 说明 |
|---|---|---|---|
| WC-1 | 已修复 | `useContainerLogs.ts`（新增只增的 `received` 计数，`resetBuffer()` 归零）；`ContainerLogsModal.vue`（`watch(received, scrollIfFollowing)`） | 回归测试驱动真实 composable + 假 SSE：2600 行后 `received=2600 / length=2000`，resume 后 `received=2610` 且长度仍 2000。 |
| WC-2 | 已修复 | `DockerOverviewTab.vue`（新增 `refreshToken` prop + `watch(() => props.refreshToken, retryCounts)`；刷新按钮移出 `v-if="countError"`，常驻显示「刷新/重试」）；`DockerTabPanels.vue`（给总览传 `:refresh-token`） | prune / 卷变更后总览的卷数与占用空间随 token 重读。 |
| WC-3 | 已修复 | `catalog.ts`：`nginx:alpine` 条目 `pull` 改为 `nginx:alpine`，tags 补 `alpine` | 回归测试遍历 `DOCKER_CATALOG`，断言每个 `pull` 的末段最多一个 `:` 且 tag 形状合法。 |
| WC-4 | 已修复 | `ImagePullModal.vue`（新增可选 `initialReference`，打开时预填）；`DockerOnlineImagesTab.vue`（`:initial-reference="pullTarget"`） | images 页签不传该 prop，行为不变。 |
| WC-5 | 已修复 | `ImageBuildEntry.vue`（`onBeforeUnmount` 停表 + 中止上传；`unmounted` 守卫保证卸载后不再调用 `buildImage`/起轮询；`open()` 时 `attachRunning()` 恢复轮询与取消）；`ImageLoadEntry.vue`（卸载中止上传 + `unmounted` 守卫，不再 `loadImage`）；`ImagePushModal.vue`（`attachRunning()` + `unmounted` 守卫） | 按批准：清理是硬要求；重新接上进度已实现（打开时若 agent 侧仍在运行则恢复轮询并提供取消）。 |
| WC-6 | 已修复 | `api/docker.ts`：新增 `IMAGE_IO_TIMEOUT_MS = 6m`、`STATS_TIMEOUT_MS = 40s`；`saveDockerImage` / `loadImage` / `getContainerStats` 改用；`ImageLoadEntry.vue` / `ImageRowMenu.vue` 文案补「最长约 5 分钟，期间请保持弹窗打开」 | 导出 6m ≥ 面板 5m30s，导入 6m ≥ 面板 5m05s，stats 40s ≥ 面板 35s。 |
| WC-7 | 已修复 | `useContainerBulk.ts`：新增 `succeeded` 计数，toast 用真实成功数，取消时补「未处理 N」并保留选择（批量条继续显示「已停止派发剩余操作」） | 回归测试：10 选 4 后取消 → `成功 3，失败 1，跳过 0，未处理 6`，且只派发 4 次。 |
| WC-8 | 已修复（前端半边） | `api/docker.ts`：`getContainerStats(id, refresh=false)`，`refresh` 时带 `?refresh=1`；`ContainerStatsModal.vue`：刷新/重试按钮 `load(true)`，文案改为「刷新会强制重新采样」 | 后端半边是 X-1（agentcore，已批准由对方实施）；**未**改用批量 stats 路由。当前 agent 忽略未知查询参数，带 `refresh=1` 不会 422。 |
| WC-9 | 已修复 | 删除重复 toast：`DockerContainersTab`（删除容器）、`ContainerRenameModal`、`CreateContainerModal`（单容器 + compose）、`DockerPruneEntry`、`ImageRowMenu`（标记/导出/删除）、`ImagePushModal`（提交 + 轮询失败）、`ImageBuildEntry`、`ImageLoadEntry`、`DockerImagesTab`、`DockerOnlineImagesTab` | 行级 `lifecycle()` 的 toast 与所有成功 toast 保留。回归测试断言这些文件不再含 `toast.error`。 |
| WC-10 | 已修复 | `api/docker.ts`：`ERROR_HINTS` 增加 `upstream_timeout`（含「操作可能仍在节点上执行，先刷新确认再重试」）、`proxy_failed`、`agent_api_unavailable` | 回归测试用真实 `describeDockerError` 断言 504/502/503 的中文提示。 |
| WC-11 | 已修复 | `ImageRowMenu.vue`：新增 `removeTarget` + `tagOptions`，多 tag（`tagOptions.length > 1`）时显示 `UiSelect` 选择要删的标签，切换时清空已输入的确认词；请求与禁用条件都用所选引用 | 单 tag / 无 tag 行为不变（默认第一个 tag 或 ID）。 |
| WC-12 | 已修复 | `ContainerLogsModal.vue`（`role="log" aria-live="polite" aria-label tabindex="0"`，footer `.meta` 加 `aria-live`）；`ImagePullModal.vue` / `ImagePushModal.vue` / `ImageBuildEntry.vue` / `ImageLoadEntry.vue` 的进度区加 `aria-live="polite"`，构建/导入日志 `<pre>` 加 `tabindex="0"` | 只加属性，未改布局与样式。 |
| WC-13 | 已修复 | `DockerOnlineImagesTab.vue`：删除「常用」选项并收窄类型 | 未编造目录条目。回归测试断言每个来源选项在目录里至少有一个条目。 |
| WC-14 | 已修复 | `useImagePull.ts`：轮询失败时 `progress = {...progress, running:false}` | 回归测试断言失败后 `running=false`、`busy=false`、错误保留。 |
| WC-15 | 已修复 | `DockerOnlineImagesTab.vue`（新增 `changed` 事件，拉取完成时发出）；`DockerTabPanels.vue`（`@changed="emit('changed')"`） | |
| WC-16 | 已修复 | `SingleContainerForm.vue`：新增 `memoryError` / `cpuError`，`limitsValid` 由它们与配对规则组成；两个字段加 `validate-status="error"` 与具体范围文案（6 MiB–1 TiB / 0.01–64 核、非数字） | |
| WC-17 | 已修复（前端半边） | `ImagePushModal.vue`：`referenceHost()`（引用侧：没有 `/`，或首段不含 `.`/`:` 且不是 `localhost` → `docker.io`；否则沿用 `registryHost`）+ `savedRegistryHost()`（仓库侧：去 scheme 后沿用 `registryHost`，单标签行保持 `''`）；预选与 `hostMismatch` 都用两侧比较，不一致时清空 `registryId` + 提示，`submit()` 与按钮拒绝提交 | 后端 422 由 host 切片实施。回归测试直接运行组件里的两个纯函数：Hub 短名与 Hub 行匹配（可预选、不清空）、与 `registry.example.com` 行不匹配、单标签行与任何引用都不匹配。 |

未修复：无。跨切片 X-1…X-4、BG-11、CP-12 由其他切片实施，本切片未触碰。

### 7.2 改动文件清单（+新增/-删除）

```
web/src/api/docker.ts                                          +25/-5
web/src/views/docker/DockerTabPanels.vue                       +2/-1
web/src/views/docker/catalog.ts                                +2/-2
web/src/views/docker/useContainerBulk.ts                       +11/-3
web/src/views/docker/useContainerLogs.ts                       +7/-0
web/src/views/docker/useImagePull.ts                           +3/-0
web/src/views/docker/components/ContainerLogsModal.vue         +14/-4
web/src/views/docker/components/ContainerRenameModal.vue       +1/-1
web/src/views/docker/components/ContainerStatsModal.vue        +7/-5
web/src/views/docker/components/CreateContainerModal.vue       +1/-2
web/src/views/docker/components/DockerContainersTab.vue        +2/-1
web/src/views/docker/components/DockerImagesTab.vue            +4/-6
web/src/views/docker/components/DockerOnlineImagesTab.vue      +10/-7
web/src/views/docker/components/DockerOverviewTab.vue          +17/-2
web/src/views/docker/components/DockerPruneEntry.vue           +2/-1
web/src/views/docker/components/ImageBuildEntry.vue            +44/-8
web/src/views/docker/components/ImageLoadEntry.vue             +18/-6
web/src/views/docker/components/ImagePullModal.vue             +4/-2
web/src/views/docker/components/ImagePushModal.vue             +87/-14
web/src/views/docker/components/ImageRowMenu.vue               +36/-8
web/src/views/docker/components/SingleContainerForm.vue        +29/-11
web/scripts/docker-ui.test.mjs                                 +438/-3
web/scripts/docker-log-live.test.mjs                           +79/-0
docs/evidence/docker-audit-2026-12-13-web-containers.md        新增（报告）
```

全部在我拥有的文件内；`docker.ts` 只动了顶部常量区、`ERROR_HINTS`、`getContainerStats`、`saveDockerImage`、`loadImage`，未触碰编排 / 备份 / 主机 / 仓库 / 网络 / 卷的函数与共享 helper。

### 7.3 验证（真实退出码）

```bash
cd web
flock … node scripts/lint-web.mjs                                    # lint-web: 0 violation(s)   exit 0
flock … pnpm typecheck                                               # vue-tsc --noEmit           exit 0
flock … node --test scripts/docker-ui.test.mjs scripts/docker-log-live.test.mjs
                                                                      # tests 88, pass 88, fail 0  exit 0
```

- `docker-ui.test.mjs`：82 个测试全绿（原 66 个 + 新增 16 个；1 个旧断言按 WC-11 的新契约更新：删除镜像的禁用条件由 `typed.trim() !== reference` 改为「必须等于所选引用 `removeTarget`」，严格性不变）。
- `docker-log-live.test.mjs`：6 个测试全绿（新增 1 个行为测试，驱动真实 composable）。
- 未运行 `pnpm build`（BRIEF 禁止）与任何 Go 命令（本切片无 Go 改动）。

### 7.4 遗留风险

- WC-8 的刷新只有在 agentcore 落地 X-1 之后才真正绕过 60s 缓存；在此之前带 `?refresh=1` 的请求被忽略，行为与现在一致（不会报错）。
- WC-17 的前端守卫按 host 字符串比较（引用侧把 Hub 短名解析为 `docker.io`，仓库侧沿用 `registryHost` 并剥离可能的 `https://` 前缀，单标签仓库行保持 `''` 因而与任何引用都不匹配）；后端 422 落地前，误用旧凭据的请求仍会被面板接受，只是 UI 不再主动这样提交。
- WC-5 的「重新接上进度」只在重新打开弹窗时生效；构建/推送进行中弹窗本身无法关闭，所以丢失只能来自路由切换或 daemon 状态翻转，这两条路径都已覆盖。
- 构建/导入在上传完成与卸载同 tick 的极端时序下，依赖 `unmounted` 守卫而不是中止信号；已由源码契约测试固定。

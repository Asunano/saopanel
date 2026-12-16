# P12 独立容器备份导出的前端（容器菜单 → 导出对话框）

日期：2026-12-12  
工作树：`/root/work/saopanel-git`  
范围：`web/` 内为独立容器（非 Compose 项目）的备份导出添加入口与对话框；后端两条路由已存在。  
未做：后端/Agent/部署改动、容器导入 UI、`git add`/`git commit`。

## 1. 交付概览

| 文件 | 改动 |
|---|---|
| `web/src/api/docker.ts` | 新增 `DockerContainerBackupExportResult`；`DockerBackupManifest` 增加可选 `kind`/`container_name`；新增 `exportContainerBundle`、`containerBundleDownloadUrl`；`DockerBackupExportOptions.stop` 注释改为“项目或容器” |
| `web/src/views/docker/components/ContainerBackupExportModal.vue` | 新增容器导出对话框（密码、stop、spinner、结果摘要、下载） |
| `web/src/views/docker/components/ContainerTable.vue` | 菜单新增 `备份容器`（`资源占用` 之后、启动/停止之前） |
| `web/src/views/docker/components/ContainerCard.vue` | 同一菜单项与顺序 |
| `web/src/views/docker/components/DockerContainersTab.vue` | `backup` 动作路由到 `openDialog`，渲染一个 `ContainerBackupExportModal`；顺带把 6 个重复的 `openX` 收敛为 `openDialog(target, visible, container)`（见 §7） |
| `web/scripts/docker-ui.test.mjs` | 新增 2 个测试：容器导出的传输契约（运行时）、菜单/对话框源码契约 |
| `web/dist/**` | 按任务要求执行 `vite build` 后重新生成的产物（未提交） |

## 2. API 映射

```ts
export function exportContainerBundle(
  container: string,
  options: DockerBackupExportOptions = {},
): Promise<DockerContainerBackupExportResult>

export function containerBundleDownloadUrl(container: string, name: string): string
```

| 调用 | 请求 |
|---|---|
| `exportContainerBundle('webapp')` | `POST /api/v1/docker/backups/containers/webapp/export`，body `{"stop":true}` |
| `exportContainerBundle('webapp', {password:'secret', stop:false})` | 同上，body `{"stop":false,"password":"secret"}` |
| `exportContainerBundle('webapp', {password:'', stop:true})` | body `{"stop":true}`（空密码不发送） |
| `containerBundleDownloadUrl('webapp', '20261212-120000.tar.gz.enc')` | `/api/v1/docker/backups/containers/webapp/archives/20261212-120000.tar.gz.enc/download` |

约定与项目导出保持一致：

- body 始终带 `stop`（`options.stop ?? true`），因为默认值就是“一致快照”的那一个；
- 空密码直接省略而不是发 `""`：两者都表示明文归档，且 agent 请求体上限 8 KiB；
- 密码只存在于本次请求与 agent 内存，不写归档/清单/结果/审计，面板不保存；
- 超时沿用 `BACKUP_TIMEOUT_MS`（31 分钟），与后端 30 分钟预算匹配；
- 容器段与归档名各自 `encodeURIComponent`，`.tar.gz.enc` 是**一个**文件名段（不是两个）。

类型：

```ts
export interface DockerContainerBackupExportResult {
  container: string   // 解析后的容器名，也是归档目录名与下载段
  name: string
  bytes: number
  sha256: string
  encrypted: boolean
  manifest: DockerBackupManifest
}

export interface DockerBackupManifest {
  ...
  kind?: string           // 空/"project" = 项目包；"container" = 由单容器生成
  container_name?: string // 原容器名；生成的 compose 用它作 container_name
  ...
}
```

`DockerContainerBackupExportResult` 与 `DockerBackupExportResult` 同形，只有目标字段不同（`container` 取代 `project`）：下载路由必须用响应里的 `container`，不能用对话框打开时的 id。对话框因此传 `container.id` 发起导出（改名窗口更短），再用响应里的名字拼下载链接。

## 3. 菜单入口

表视图与卡片视图共用同一份 `actionItems`：

```text
查看详情 · 查看日志 · 资源占用 · 备份容器 · 启动/停止 · 重启 · 重命名 · 容器终端
──────────────────────────────────────────── 删除（唯一 danger）
```

- 位置：`资源占用` 之后、`启动/停止` 之前。容器导出会**短暂停掉**它打包的那个容器，所以放在只读动作之后、它要借用的生命周期动作之前，而不是混进只读动作里。
- `dividerBefore` 与 `danger` 仍只属于 `删除`；`备份容器` 不分组、不标红。
- 每个视图仍然只有一个“操作”下拉（`max-visible=0`），没有新增按钮、没有复制动作；`容器终端` 的 `disabled/title` 规则未改。
- 表/卡片的 `action` 事件照旧冒泡到 `DockerContainersTab.onAction`，新增 `backup` 分支。

## 4. 对话框（`ContainerBackupExportModal.vue`）

标题：`容器备份（导出） · <容器名>`。内容顺序：

1. 说明归档包含什么：镜像 tar（`docker save`，不 pull）、命名卷与匿名卷、绝对 bind 的数据副本、由 inspect 生成的 `compose.yaml`；并说明恢复沿用现有 Compose 备份导入（无独立容器导入 UI）。
2. 归档密码（`UiInputPassword`，可选）：`留空 = 明文 .tar.gz；填写 = 加密 .tar.gz.enc`；说明生成 compose 会保留原始环境变量（可能含密码/令牌），因此建议加密；密码不可恢复、导入时需同值。
3. `stop` 复选框默认勾选（`const stopContainer = ref(true)`），文案为“导出前停止容器，导出完成后重新启动（默认）”，并说明只停这一个容器、不删容器/镜像/卷/网络，停止失败会在写归档前中止并尽力拉回。
4. 取消勾选时出现 `warning`：`不停容器导出：数据可能不一致`，写明清单会记 `consistent=false`。
5. 运行中：`UiSpin` + “正在（停止容器、）打包镜像与数据并写入节点备份目录…（同步调用，无进度）”。不发明百分比（无进度流），也不提供取消。
6. 结果区：`导出完成` + 可选 `已加密` 标签、真实文件名、字节数；一行 `容器 <name> · N 个镜像 · N 个卷 · N 个 bind`；生成时间/来源主机与架构；`consistent` 决定“一致快照（导出时容器已停止）”还是“在线导出（未停止容器，数据可能不一致）”；`sha256`（密文文件的）；`manifest.warnings` 与 `manifest.unsupported` 列表（未打包内容需手工准备）。
7. `下载 <文件名>` 链接：`href=containerBundleDownloadUrl(result.container, result.name)`、`download=result.name`，因此 `.tar.gz.enc` 直接可下载，无需额外解析后缀。

按钮：`关闭` 与 `开始导出`（busy 时 `loading`，完成后禁用，避免同一容器重复打包）。导出期间 `mask-closable` 关闭，避免误关。

重置：每次打开（`watch(visible)`）清空密码、错误与结果，`stop` 回到 `true`；不复用上一次导出的状态。

## 5. 与项目导出的关系

- 保留 `BackupExportModal.vue`（项目导出的 v-model + `:project`）不变，容器导出使用独立组件：两者的 target、标题、警示文案和结果字段都不同，合并会把 `project` 与 `container` 两种路由拼在一个组件里，反而更容易写错段。
- 两者共享 `DockerBackupExportOptions`、`DockerBackupManifest`、`formatBytes`/`formatDockerTime` 与同样的视觉块。

## 6. 测试（`web/scripts/docker-ui.test.mjs`）

新增两个测试：

1. `P12 container export names its container route, body and download`（运行时 + 源码）
   - 源码：容器 `export` 与 `archives/{name}/download` 路径模板、`DockerContainerBackupExportResult`、`kind?: string`、`container_name?: string`；
   - 真实模块（`loadDockerApi` + request stub）：
     - 路径 `/api/v1/docker/backups/containers/webapp/export`、`POST`、`Content-Type: application/json`；
     - body 默认 `{stop:true}`；`{password:'secret', stop:false}` → `{stop:false, password:'secret'}`；空密码 → `{stop:true}`（省略）；
     - 响应 `container`/`name`/`encrypted`/`manifest.kind=container`/`container_name=webapp` 被原样读出；
     - 下载 URL：`.tar.gz.enc` 与 `.tar.gz` 各一段，容器段做百分号编码（`web app` → `web%20app`），且拼 URL 不发请求。
2. `P12 container backup is one menu action that opens its own dialog`（源码契约）
   - 表与卡片：`备份容器` 恰好出现一次，位于 `资源占用` 之后、`启动/停止` 之前；`删除` 之前没有任何 `danger: true`；`备份容器` 不带 danger；
   - Tab：`key === 'backup'` 路由到 `openDialog(backupTarget, backupVisible, container)`；只渲染一个 `<ContainerBackupExportModal>`；`terminal`/`remove` 分支与终端对话框未变；没有任何“备份容器”按钮；
   - 对话框：`exportContainerBundle(container.id, …)`、`password`/`stop` 字段、`stopContainer` 默认 `true`、两个密码/停止提示、`consistent=false` 警告、`UiSpin` 且无 `UiProgress`、结果区包含 images/volumes/binds/warnings/unsupported、下载链接用 `result.container` + `:download="result.name"`、`已加密`/`.tar.gz.enc`、以及“恢复沿用现有 Compose 备份导入”（没有容器导入 UI）。

## 7. `DockerContainersTab.vue` 的机械改动

新增 1 个 import、1 对 `backupVisible`/`backupTarget`、1 个 `backup` 分支、1 个对话框标签后，脚本达到 205 行，超过 `lint-web` 的 200 行脚本预算。因此把 6 个同形的打开函数收敛为一个辅助函数：

```ts
function openDialog(target, visible, container) {
  target.value = container
  visible.value = true
}
```

调用点改为 `openDialog(inspectTarget, inspectVisible, container)` 等；`openRemove` 保留（它还要清空 `removeError`）。行为不变，脚本从 205 行降到 186 行（`lint-web` 上限 200），文件 376 行（上限 400）。新对话框自身 281 行 / 脚本 82 行。

## 8. 验证命令与结果

```bash
cd web
./node_modules/.bin/vue-tsc --noEmit      # exit 0
node scripts/lint-web.mjs                 # lint-web: 0 violation(s)
node --test scripts/docker-ui.test.mjs    # 68 pass / 0 fail
node --test scripts/*.test.mjs            # 381 pass / 0 fail
./node_modules/.bin/vite build            # ✓ built in 18.10s
```

`vite build` 重新生成的 `web/dist/**` 留在工作树（本仓库把 `dist/` 作为构建产物提交），未 `git add`。

## 9. 已知边界 / 未做

- 导出是同步单次调用：没有进度百分比、没有取消、没有任务队列；30 分钟预算，对话框只能说“运行中”。
- 导出期间不使用 `busyId` 锁：与项目导出面板一致，另一个页签/手快仍可在导出过程中对该容器 start/stop/remove；后端也没有容器级并发锁（P12 后端证据 §11）。若需要，可在后续切片把导出纳入行锁。
- 导出成功后不自动 `reload()` 容器列表：容器被停→起后状态/重启计数可能短暂过期，用户可刷新；对话框本身给出完整结果。
- 绝对 bind 的原宿主路径不会保留（后端复制到生成项目 `binds/<n>`），对话框只说“数据副本”，不承诺路径语义；unsupported 由清单原样展示。
- 恢复不新增 UI：使用现有 Compose 项目包导入（`DockerBackupPanel` → `BackupImportModal`），容器包 `kind=container` 也走同一条恢复链路。
- 未改后端、Agent、OpenAPI、部署与 `panel.yaml`；未 `git add`/`git commit`。

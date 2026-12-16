# P12 前端：项目备份包导出 / 导入 UI

日期：2026-12-12
工作树：`/root/work/saopanel-git`
范围：`web/` 前端（Compose 详情页）。后端、部署、`web/dist` 以外的产物均未改动；
未执行 `git add` / `git commit`。

后端契约来源（只读）：`docs/evidence/P12-export-bundle.md`、`docs/evidence/P12-import-backend.md`、
`pkg/protocol/docker_backup.go`、`pkg/protocol/docker_backup_import.go`、
`pkg/agentapi/docker_backup_import.go`、`internal/agentcore/api_docker_backups.go`、
`internal/agentcore/api_docker_backup_imports.go`、`internal/api/nodes_docker_backups.go`、
`internal/api/nodes_docker_backup_imports.go`。

## 1. 交付内容

| 文件 | 类型 | 内容 |
|---|---|---|
| `web/src/api/docker.ts` | 修改 | P12 类型（manifest / 冲突 / 恢复结果 / 会话状态）+ 7 个 typed 调用；`ERROR_HINTS` 增加 4 个 `docker_backup_*` 码；分片传输助手改为共享（`putUploadChunk` / `retryableUpload` / `uploadCancelled` / `idempotencyKey`） |
| `web/src/errors.ts` | 修改 | 4 个 `docker_backup_*` 码的中文短标签（`reportError` 用） |
| `web/src/views/docker/useBundleImport.ts` | 新增 | 导入状态机（阶段、密码重试、冲突终止、重传、清理） |
| `web/src/views/docker/components/BackupExportModal.vue` | 新增 | 导出对话框：说明、密码输入（禁用）、运行状态、下载链接、warnings/unsupported |
| `web/src/views/docker/components/BackupImportModal.vue` | 新增 | 导入对话框：选文件、上传进度 + 取消、密码提示、清单预览、恢复表单、结果 |
| `web/src/views/docker/components/BackupManifestPreview.vue` | 新增 | manifest 预览（服务/文件/镜像/卷/bind/warnings/unsupported/一致性） |
| `web/src/views/docker/components/BackupRestoreForm.vue` | 新增 | 项目改名、卷策略、启动开关、输入项目名确认；冲突后重传按钮 |
| `web/src/views/docker/components/BackupConflictList.vue` | 新增 | 冲突分组 + 处理说明；端口冲突只读并标注后端未提供 |
| `web/src/views/docker/components/BackupRestoreResult.vue` | 新增 | 结果：镜像/卷/bind/文件、started、rolled_back、rollback_errors、warnings/unsupported |
| `web/src/views/docker/components/DockerBackupPanel.vue` | 新增 | Compose 详情页卡片：说明 + 「导入项目包」入口 |
| `web/src/views/docker/components/ComposeActions.vue` | 修改 | 新增「项目备份」按钮（导出包），原「备份」改名为「备份文件」以示区别 |
| `web/src/views/docker/components/ComposeDetail.vue` | 修改 | 挂载 `DockerBackupPanel`，恢复成功后 `changed` 刷新项目列表 |
| `web/scripts/docker-ui.test.mjs` | 修改 | 6 个 P12 测试（见 §5）；1 处旧断言随共享分片助手更新 |

UI 全部使用既有封装（`UiModal / UiButton / UiInput / UiInputPassword / UiAlert / UiProgress /
UiSpin / UiTag / UiCheckbox / UiSelect / UiCard`），未引入新依赖；移动端依赖 `UiModal` 的
视口上限与卡片纵向布局，无固定像素宽度。

## 2. API 客户端（`web/src/api/docker.ts`）

| 函数 | 请求 | 超时 |
|---|---|---|
| `exportProjectBundle(project)` | `POST /api/v1/docker/backups/projects/{project}/export`，无 body | 31 min（agent 30 min + BFF 30s margin） |
| `projectBundleDownloadUrl(project, name)` | `GET .../archives/{name}/download`（返回 URL，供 `<a download>`） | — |
| `openBackupImport(file)` | `POST /api/v1/docker/backups/imports`，body `{filename,size}` + `Idempotency-Key` | 120 s |
| `uploadBackupChunks(session, file, onProgress, signal)` | `PUT .../imports/{id}/chunks/{n}` 顺序 8 MiB 分片，XHR 真实进度，失败重试 2 次，取消时 `DELETE` 会话 | 每片 120 s 级 |
| `completeBackupImport(id, password?)` | `POST .../complete`；无密码时 body 为 `{}`，有密码为 `{"password":"…"}` | 31 min |
| `getBackupImport(id)` | `GET .../imports/{id}` | 30 s |
| `restoreBackupImport(id, {project?, start, volume_policy?})` | `POST .../restore`；`start` 总是发送，其余两项为空时省略 | 31 min |
| `cancelBackupImport(id)` | `DELETE .../imports/{id}`（尽力而为，错误吞掉） | 120 s |

类型与 `pkg/protocol` 一一对应（snake_case 保持线上字段名），没有自定义字段。
`openBackupImport` 不上送浏览器 SHA256：后端该字段可选，归档内部每个字节的 SHA256 由 agent
在 `complete` 校验，浏览器算的值只会让坏上传更早失败。

## 3. 真实能力 vs 明确禁用

### 3.1 导出密码：**禁用，未伪造**

- 后端事实：`internal/agentcore/api_docker_backups.go` 的 `handleDockerBackupExport` 不解析 body、
  不读 query；导出始终写明文 `.tar.gz`。`EncryptArchive` 只存在于读取侧/测试，导出 API 未接线
  （见 `P12-import-backend.md` §3 与 §9.1）。
- 前端做法：`DOCKER_BACKUP_EXPORT_PASSWORD_SUPPORTED = false`；`exportProjectBundle()` **没有**
  `password` 参数；对话框里密码框 `disabled` + `placeholder="后端未提供"` + 一句解释
  「导出接口没有密码字段，生成的归档始终是明文 `.tar.gz`」。因此不会出现“填了密码但归档是明文”的假保护。
- 影响：产品内仍无法产生加密包；导入端能读外部生成的加密包（密码流程已实现并测试）。

### 3.2 端口改写：**禁用，未伪造**

- 后端事实：`protocol.DockerBackupRestoreRequest` 只有 `project / start / volume_policy`；
  `internal/dockerbackup/ports.go` 只做 bind 探测，冲突以 `kind:"port"` 上报，没有改写动作。
- 前端做法：`DOCKER_BACKUP_PORT_REWRITE_SUPPORTED = false`；端口冲突按组展示，端口输入框与
  「随机可用端口」按钮均 `disabled`，并写明「恢复只能提交项目名、卷策略和是否启动，没有端口字段」，
  给出真实可行路径（释放端口，或改源项目 compose 后重新导出）。
- 未实现「客户端随机端口直到保存」：保存动作在后端不存在，随机一个值无法提交，只会让操作者以为改成功。

### 3.3 其余按后端真实行为实现

- **导出无进度/无取消**：对话框只显示「正在导出…（同步调用，无进度）」，没有百分比，也没有取消按钮。
- **恢复无进度/无取消**：同上，提示失败会回滚。
- **冲突会结束会话**：agent 先 `Claim`（只接受 `ready`）再预检，冲突 → `Finish(failed)`。因此
  冲突后不能原地重试；UI 提供「用这些设置重新上传并恢复」：用内存里的同一个 `File` 重新
  init → chunks → complete → restore，并保留用户填的项目名与卷策略。
- **密码错误不丢字节**：`complete` 返回 `docker_backup_encrypted` 时只切到密码阶段，会话 id 保留，
  重新提交密码即重试 `complete`，不重传归档。
- **关闭行为**：上传中关闭 → abort + `DELETE` 会话（不留暂存）；已校验/密码阶段关闭 → 保留会话，
  重新打开无需重传（多 GB 上传不会因为看一眼项目列表而白费）；恢复中关闭不会假装取消了恢复。
- **文件名**：上传前按 agent 的 `^[A-Za-z0-9][A-Za-z0-9._-]*\.(?:tar\.gz|tgz)$` 预检，错误文件名
  直接给出中文提示，不发请求。
- **项目名/卷策略**：改名输入按 `dockerctl.NormalizeProject` 的字符集校验；卷策略只有
  `reject`（默认）/`skip`，文案说明 skip 会把旧数据和新项目混用。
- **恢复确认**：恢复按钮要求输入目标项目名（改名后的名字），默认 `start=false`。

## 4. 交互流程

```text
[项目备份] → 导出对话框 → POST export（同步等待）→ 结果：名称/大小/SHA256/服务/镜像/卷/bind
                                        → warnings / unsupported / 在线导出提示 → 下载链接

[导入项目包] → 选文件 → init → 分片上传（真实进度 + 取消）
             → complete
                 ├─ 422 docker_backup_encrypted → 密码框 → 重新 complete（会话保留）
                 └─ ready → manifest 预览 + 恢复表单（改名/卷策略/启动/输入名确认）
                          → POST restore
                              ├─ 200 → 结果：镜像/卷/bind/files/started/rolled_back/rollback_errors
                              └─ 409 docker_backup_conflict → GET status 取 conflicts → 冲突分组
                                        → 「用这些设置重新上传并恢复」（新会话）
```

结果区始终显示后端返回的 `warnings` 与 `unsupported`，不吞掉“没打包/没恢复”的条目。

## 5. 测试（`web/scripts/docker-ui.test.mjs`）

新增 6 个测试：

1. `P12 bundle API names the export, download, import and restore wire shapes`
   - 导出路径/方法/无 body、下载 URL 编码、init body `{filename,size}`；
   - `complete` 空密码 body 为 `{}`，有密码为 `{"password":"secret"}`（空 vs 设置两种）；
   - `restore` 无选项时 body 恰为 `{start:false}`，有选项时为 `{start:true,project,volume_policy}`；
   - `GET` / `DELETE` 会话路径。
2. `P12 bundle upload streams ordered chunks with real progress`
   - 假 XHR 记录 PUT 顺序：`chunks/0..2`，分片大小 `[8,8,4]`；
   - 进度 `[40,80,99]`（未 complete 前不到 100），且分片完成后没调用 complete。
3. `P12 export dialog states the missing password instead of faking it`
   - 「项目备份」按钮、`BackupExportModal` 接线、下载链接、warnings/unsupported；
   - 密码框禁用 + 后端未提供说明；无 `<UiProgress>`（不伪造进度）。
4. `P12 import dialog stages in chunks, prompts for a password and previews the manifest`
   - 文件选择、进度、取消、密码阶段、manifest 预览；
   - 状态机：`encrypted` 保留会话、`conflict` 重新取 conflicts、重传走 `stage(file)`；
   - 恢复 payload 只有三个后端字段；上传前文件名预检；关闭时只取消未校验的上传。
5. `P12 restore form confirms by name and never offers a port rewrite`
   - 改名输入、卷策略 reject/skip、`start` 默认 false、输入名确认、emit payload；
   - 冲突分组说明、端口按钮 disabled + 「后端未提供」。
6. `P12 restore result reports rollback and what was skipped`
   - `rolled_back` / `rollback_errors` / 镜像·卷·bind / 「镜像保留」。

已执行（全部通过）：

```bash
cd web
npm run typecheck        # vue-tsc --noEmit，无输出
npm run lint             # lint-web: 0 violation(s)
node --test scripts/*.test.mjs   # tests 372 / pass 372 / fail 0（其中 docker-ui 59）
npm run build            # vite build ✓ built in 19.10s
```

## 6. 已知限制 / 未做

- 没有浏览器级或 E2E 上传验证：本会话无浏览器工具，也没有真实 agent/Docker；上传、恢复路径由
  source-level 测试 + 假 XHR 覆盖，真实 8 MiB 分片、30 分钟同步导出/恢复未在真实主机跑过。
- 没有视觉回归截图：`docs/evidence` 中没有 UI 截图；样式只经过 `lint-web`（token/尺寸/Arco 隔离）
  与 `vite build` 模板编译。
- 冲突后的重试必然重传整个归档（后端一个会话只允许一次恢复），大包体验成本真实存在；要避免只能改后端
  （先预检不改会话，或提供 preflight 端点）。
- 端口冲突只读：见 §3.2。若后端未来增加端口改写字段，需要同时改 `restoreBackupImport` 的 body 与
  `BackupConflictList`/`BackupRestoreForm`。
- 导出密码：见 §3.1；接线时需要后端 export body/参数、`EncryptArchive` 调用和前端一个真实密码框。
- `npm run build` 会按 Vite 默认行为清空并重写 `web/dist`（Go embed 的产物）。本次构建更新了
  `web/dist` 的 hash 文件名；未 `git add`，是否需要提交由 lead 决定。
- 未改动后端、部署、systemd、`panel.yaml`；未新增 UI 依赖。

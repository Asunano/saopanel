# P12 前端：导出加密 / 停止一致性 / 端口改写 / 属主恢复

日期：2026-12-12
工作树：`/root/work/saopanel-git`
范围：`web/` 前端（Compose 详情页的项目备份导出 / 导入）。**未改后端、未部署**，
未执行 `git add` / `git commit`。
取代：`docs/evidence/P12-ui.md` §3.1（导出密码禁用）、§3.2（端口改写禁用）、§4 的
导入/恢复流程图；其余部分（分片上传、会话保留、关闭语义、文件名预检）仍然有效。

后端契约来源（只读）：

- `docs/evidence/P12-export-encrypt.md`、`docs/evidence/P12-restore-options.md`
- `pkg/protocol/docker_backup.go`、`pkg/protocol/docker_backup_import.go`
- `internal/agentcore/api_docker_backups.go`（body 上限 8 KiB、`stop` 默认 true）
- `internal/agentcore/docker_backup_import.go`（init 文件名文法 `*.tar.gz` / `*.tgz`）
- `internal/dockerbackup/read.go`（加密靠内容 magic 识别）、`portoverride.go`、`preflight.go`、
  `plan.go`、`ownership.go`
- `internal/api/nodes_docker_backups.go`、`nodes_docker_backup_imports.go`（body 原样转发）

## 1. 交付内容

| 文件 | 类型 | 内容 |
|---|---|---|
| `web/src/api/docker.ts` | 修改 | 删除 `DOCKER_BACKUP_EXPORT_PASSWORD_SUPPORTED` / `DOCKER_BACKUP_PORT_REWRITE_SUPPORTED`；导出 body `{password?, stop}`；`encrypted`；恢复请求新增 `port_overrides` / `uid` / `gid` / `bind_ownership` / `volume_ownership`；结果新增 `published_ports` / `port_changes` / `ownership`；`DockerBackupConflict.ports[]` 与 `DockerBackupPortMapping` 等类型；`openBackupImport(file, uploadName?)` |
| `web/src/views/docker/backupOptions.ts` | 新增 | 纯函数决策层（无 Vue 依赖）：端口映射行、`port_overrides` 生成与校验、随机端口、`uid/gid` 组包、冲突门控 |
| `web/src/views/docker/useBundleImport.ts` | 修改 | 恢复选项扩展为 8 个字段；接受 `.tar.gz.enc` 并按 agent 文法声明文件名；暴露 `pending`（上次提交的选项，供重试保种） |
| `web/src/views/docker/components/BackupExportModal.vue` | 修改 | 可选密码、`stop` 默认勾选 + 在线导出警告、加密徽标、`.enc` 下载、一致快照文案 |
| `web/src/views/docker/components/BackupConflictList.vue` | 修改 | 端口冲突按映射聚合，可编辑新宿主端口 + 「随机可用端口」；非端口冲突说明为宿主机侧处理 |
| `web/src/views/docker/components/BackupRestoreForm.vue` | 修改 | 端口草稿、属主、冲突门控（全部解决才可恢复）、提交 8 个字段、重试保种 |
| `web/src/views/docker/components/BackupOwnershipFields.vue` | 新增 | 全局 UID/GID（占位「按归档原样」）+ 逐 bind / 逐卷 UID/GID |
| `web/src/views/docker/components/BackupRestoreResult.vue` | 修改 | 展示 `published_ports` / `port_changes` / `ownership`（来源与改动条目数） |
| `web/src/views/docker/components/DockerBackupPanel.vue` | 修改 | 入口说明改为「端口可改写、可指定 uid/gid」 |
| `web/src/views/docker/components/BackupManifestPreview.vue` | 修改 | `consistent=false` 警告补上「导出时选择不停止项目」 |
| `web/scripts/docker-ui.test.mjs` | 修改 | 6 个旧 P12 测试改写 + 5 个新测试（见 §8） |
| `web/dist/**` | 重新生成 | `npm run build` 的产物（hash 名变化），未 `git add` |

全部使用既有封装（`UiModal / UiButton / UiInput / UiInputPassword / UiAlert / UiProgress /
UiSpin / UiTag / UiCheckbox / UiSelect`），无新依赖；`lint-web` 0 violation。

## 2. 导出：密码与一致性

### 2.1 请求

`POST /api/v1/docker/backups/projects/{project}/export`，body 始终存在：

```json
{"stop": true}
{"stop": false, "password": "..."}
```

- `stop` **总是**发送，默认 `true`（后端 `ShouldStop()` 也是 true；显式发送让复选框与
  实际行为不可能漂移）。
- 密码为空字符串时**省略字段**，不是发 `""`：两者都表示明文，且 agent 的 body 上限 8 KiB。
- 密码原样发送（不 trim）：空格也是密码的一部分，导入时须一模一样。
- 该请求仍走 `docker.backup` 审批、31 分钟预算、BFF 40m30s 超时。

### 2.2 交互

- 密码框**可用**：`placeholder="留空 = 明文 .tar.gz；填写 = 加密 .tar.gz.enc"`，
  写明密码不落盘/不进清单/不进审计、丢失不可恢复、区分大小写与空格。
- `stop` 复选框默认勾选，文案说明「只停本项目、导出后自动启动、期间服务不可用、停止失败
  在写归档前中止」。
- 取消勾选立即显示 warning：「在线导出：数据可能不一致」，并说明清单会记 `consistent=false`。
- 结果区：`已加密` 徽标（来自 `result.encrypted`，不解析后缀）、真实文件名
  （`.tar.gz.enc`）、`一致快照（导出时项目已停止）` / `在线导出（未停止项目，数据可能不一致）`、
  `warnings` / `unsupported`、`sha256` 与密文字节说明。
- 下载仍是 `<a :href="downloadUrl" :download="result.name">`；`.enc` 名走同一个 BFF
  下载路由（URL 编码后点号不转义），后端返回 `application/octet-stream`。
- 仍然没有进度与取消：同步调用，无百分比。

## 3. 导入：加密包与密码重试

### 3.1 加密包的上传（后端文件名文法的一个适配）

后端事实：

- init 只接受 `^[A-Za-z0-9][A-Za-z0-9._-]*\.(?:tar\.gz|tgz)$`（`docker_backup_import.go:177`）；
- 归档是否加密由内容 magic 判定（`read.go:147`），与文件名无关；
- 解包缺密码/密码错误返回 `docker_backup_encrypted`，且**保留暂存字节**（
  `docker_backup_import_upload.go` 的 `Complete`），可重复 `complete`。

前端做法：选择 `.tar.gz.enc` 时，向 init 声明 `<stem>.tar.gz`，上传的**字节仍是原加密文件**。
不这样做的话，面板导出的 `.tar.gz.enc` 根本进不了导入（init 422），加密能力等于不可用；
改名交给用户手工做是更差的体验且容易误操作。文件名在 agent 侧只用于会话登记，归档校验来自内容，
所以这不是伪造：UI 显示原文件名（`file.name`），并在 §9 明确记录这个差异。

- 文件选择 `accept=".tar.gz,.tgz,.enc,application/gzip,application/octet-stream"`；
- 本地预检 `^[A-Za-z0-9][A-Za-z0-9._-]*\.(?:tar\.gz|tgz)(?:\.enc)?$`，不合规不发请求；
- `declaredName()` 只去掉末尾 `.enc`，其余原样。

### 3.2 密码

- `complete` 先以空密码调用；返回 `docker_backup_encrypted` → 进入密码阶段，**会话与字节保留**。
- 密码错误 → 仍停在密码阶段并显示节点消息；再次提交只重发 `complete`，**不重新上传**。
- 密码正确 → `ready`，进入清单预览与恢复表单。
- 密码只在 `{"password":"…"}` body 里出现一次；不进 manifest、不进结果、不写日志。

### 3.3 清单预览

`BackupManifestPreview` 在 `manifest.consistent === false` 时显示 warning（在线导出/未停止项目，
卷与 bind 可能对应不同时刻），并列出服务、compose 文件、镜像、卷、bind 及其 `uid:gid`。

### 3.4 失败与重试

- 409 `docker_backup_conflict`：读取 `GET .../{id}` 的 `conflicts` 并进入冲突阶段；会话已被
  `Finish(failed)`，**不能原地重试**。
- 「用这些设置重新上传并恢复」：用内存里的同一个 `File` 重新 init → chunks → complete →
  restore，并保留项目名、卷策略、端口改写（`seedPortDrafts`）、属主。
- 关闭对话框：未校验的上传 → abort + `DELETE`；已校验/密码/冲突阶段 → 保留会话。

## 4. 端口冲突：可编辑改写

### 4.1 数据来源

`conflict.ports[]`（`DockerBackupPortMapping`）给出 `file / service / host / port / proto /
container / raw`。前端据此：

- **按映射聚合**：`key = file|service|proto|raw|container`。一个范围被占用多个端口时仍是
  一行、一个 `port_override`（后端把重复改写同一映射判 422）。
- **旧宿主 token** 从 `raw` 读：短语法取倒数第二个冒号段（`127.0.0.1:8091:8080` → `8091`），
  长语法 `published: 9000` 取冒号后的值。读不出 → 该行只读并阻止恢复，不猜。
- **不校验** `raw` 的 token 是否包含 `mapping.port`：上一次改写失败时，预检报告的是新端口
  （18090）而 `raw` 仍是原映射（`8090:80`），下一次改写必须继续用 `old=8090` 才能命中同一个
  映射。UI 显示「预检探测 0.0.0.0:18090/tcp · 原映射 8090:80」，输入框初始值即原 token。

### 4.2 客户端校验（逐条对应后端检查）

| 规则 | 依据 |
|---|---|
| 只接受 `端口` 或 `a-b`，1–65535、起点≤终点 | `parsePortSpec` / `normalizePortToken` |
| 范围长度必须与旧 token 一致 | `planPortOverride`（`newEnd-newStart != oldEnd-oldStart` → 422） |
| 不能与旧 token 相同 | 相同即 no-op，后端会接受但毫无意义；前端直接拒绝 |
| 不能落在备份包其它已发布映射的（同协议、地址重叠）端口上 | `duplicatePortConflicts`（只报改写引入的重复） |
| 不能是已有冲突的地址/端口（预检已判定被占） | `portConflicts` 探测结果 |
| 不能与另一行新值重复（同协议、地址重叠） | 同上 |
| 地址重叠判定：相同地址，或任一方为 `0.0.0.0` | compose 空 `host_ip` 监听所有接口 |

`0.0.0.0` 与具体地址的 bind 冲突只有在节点实际 bind 时才暴露，客户端只能按通配符重叠保守拒绝；
最终仍以节点预检为准。

### 4.3 随机可用端口

- 在 `10000–65535` 内按旧 token 的宽度随机取（范围映射取等宽范围），最多 200 次，
  用同一套 `validatePortDraft` 过滤，所以不会建议备份包已发布端口、已知被占端口或另一行的新值。
- **诚实限制**：面板无法向节点查询实时空闲端口；建议值只是「避开已知占用」。
  预检拒绝会结束会话，必须重新上传，所以 UI 明写「最终以节点预检为准，请在提交前确认端口」。
- 找不到候选时显示「没有在已知端口之外找到可用的随机值，请手工填写」。

### 4.4 门控

`restoreBlockers()` 汇总所有未解决项，**为空才启用「开始恢复」**：

| 冲突 | 解除方式 |
|---|---|
| `port` | 每个映射行都有合法新端口（或已在上次提交里且仍合法） |
| `project` | 「导入为项目」改成与冲突名不同的名字 |
| `volume` | 卷策略改为「跳过已存在的卷」（后端 skip 后不再报卷冲突） |
| `bind` / `image` / `arch` | 表单无对应字段：保持阻塞，提示先到目标主机处理再重新上传 |
| `port` 但无 `ports[]` | 阻塞，提示在目标主机释放端口后重新上传 |
| 属主字段非法 / 项目名非法 | 直接阻塞 |

`ready` 还要求输入目标项目名确认；冲突未清零时按钮 `disabled`，并列出「还不能恢复」的原因。

## 5. 属主（uid/gid）

- 全局 UID 与 GID 各自可选，空 = 「按归档原样」（不是 0；0 是 root，会真的发送）。
- 逐 bind、逐卷也可选，占位显示 manifest 里的 `uid:gid`（卷显示「归档内逐条目」）。
- 组包规则（`ownershipPayload`）：
  - 全局：`uid`/`gid` 为数字才发送；
  - 逐项：只有填了 uid 或 gid 的行才进 `bind_ownership[]` / `volume_ownership[]`，
    `name` 用 manifest 的 bind `source`（如 `./data`）或卷名（后端 `checkOwnerNames` 要求精确匹配）；
  - 空字段缺省，后端按「逐项 > 全局 > 归档」解析（`resolveChoice`）；
  - 0–2147483647 之外的输入在本地即拒绝（与 `validOwnershipID` 一致）。
- 结果区按 `ownership[]` 展示 `kind/name/source/uid:gid/files`，`source` 中文映射：
  `manifest → 按归档原样`、`global → 全局 uid/gid`、`bind_ownership/volume_ownership → 逐项`；
  `files` 是本次真正改了属主的条目数（0 且 manifest 表示与归档一致）。

## 6. 恢复请求

```json
{
  "start": false,
  "project": "shop2",
  "volume_policy": "skip",
  "port_overrides": [{"file":"compose.yaml","service":"web","old":"8090","new":"18090"}],
  "uid": 1000,
  "gid": 0,
  "bind_ownership": [{"name":"./data","uid":1001}],
  "volume_ownership": [{"name":"demo_dbdata","gid":1002}]
}
```

- `start` 总是发送；`project` 仅在改名时；`volume_policy` 仅在选择时；
  `port_overrides`/ownership 仅在非空时；`uid`/`gid` 用 `typeof === 'number'` 判断，
  所以 `gid: 0` 不会被当成「未设置」丢掉。
- 只发送后端 DTO 里的字段，没有自定义键。

## 7. 移除的「禁用/未提供」路径

`grep -rn "DOCKER_BACKUP_EXPORT_PASSWORD_SUPPORTED\|DOCKER_BACKUP_PORT_REWRITE_SUPPORTED" web/src`
→ 无匹配（只剩测试里的 `doesNotMatch` 断言）。同时删除：

- 导出密码框的 `disabled` + `placeholder="后端未提供"` + 「导出接口没有密码字段」；
- 端口行的 `disabled` 输入 + 禁用「随机可用端口」+ 「恢复请求没有端口字段」；
- 结果区「端口冲突只报告、不改写」等说明。

## 8. 测试

`web/scripts/docker-ui.test.mjs`（P12 共 13 个）：

| 测试 | 覆盖 |
|---|---|
| `P12 bundle API names the export, download, import and restore wire shapes` | 默认 body `{stop:true}`；`{password,stop:false}`；空密码省略；`.tar.gz.enc` 下载 URL；加密包用 `openBackupImport(file, 'x.tar.gz')` 声明名；restore 8 字段（含 `gid:0` 保真）；GET/DELETE |
| `P12 bundle upload streams ordered chunks with real progress` | 分片顺序/大小/进度不变 |
| `P12 export dialog sends password and stop, then shows the encrypted file` | 密码可选非禁用；`stop` 默认 true；取消勾选 warning + `consistent=false`；`result.encrypted` 徽标；`download=result.name`；无 `<UiProgress>` |
| `P12 import dialog stages in chunks, prompts for a password and previews the manifest` | 文件选择/进度/密码阶段；`:published` / `:applied` 传入表单；恢复 payload 8 字段；冲突后重传；关闭语义 |
| `P12 encrypted import keeps the session and retries complete with a password` | 行为测试：`.tar.gz.enc` → 声明 `demo.tar.gz`；空密码 complete → 密码阶段；错密码仍在密码阶段；重试只有 1 次 init / 1 次 chunks / 3 次 complete，无 cancel |
| `P12 refused restore re-stages once and keeps the submitted options` | 行为测试：409 → `conflict`；会话清空后直接 `restore()` 不发请求；`retry()` 重新 init+chunks 并重放 `port_overrides`/uid/gid/ownership |
| `P12 restore form gates on conflicts and carries port and ownership options` | 端口草稿绑定、随机按钮、`portOverrides/uid/gid/bindOwnership/volumeOwnership`、`blockers.length===0` 门控、逐项属主组件 |
| `P12 restore result reports ports, ownership, rollback and what was skipped` | `published_ports` / `port_changes` / `ownership` 与回滚字段 |
| `P12 port conflicts become one editable row per compose mapping` | 短/长语法 token、地址前缀、范围聚合成一行、改写后端口冲突仍用原 token、`seedPortDrafts` 保种 |
| `P12 port drafts turn into port_overrides only when they are valid` | 空=missing；合法生成 3 条；非法/越界/长度/相同/已发布/被占/重复逐个拒绝 |
| `P12 conflict gating blocks restore until every conflict is resolvable` | 端口缺失；卷 reject→skip；项目改名；bind/image/arch 恒阻塞；属主错误阻塞 |
| `P12 random port suggestion stays in range and avoids known ports` | 种子确定性（`10000` / `10000-10002`）+ 200 次随机均通过同一校验 |
| `P12 ownership payload carries the global pair and per-target rows` | 全局/逐项、0 保真、空=不发送、非法报错、`ownershipDraftsFor` |

已执行（全部通过）：

```bash
cd web
npm run typecheck        # vue-tsc --noEmit，无输出
npm run lint             # lint-web: 0 violation(s)
node --test scripts/*.test.mjs   # tests 379 / pass 379 / fail 0
npm run build            # vite build ✓ built in 16.10s（重写 web/dist）
```

Go 侧（未改后端，确认工作树整体仍绿）：

```bash
export PATH=$PWD/.toolchain/go/bin:$PATH GOROOT=$PWD/.toolchain/go \
  GOPATH=$PWD/.toolchain/gopath GOCACHE=$PWD/.toolchain/gocache \
  GOMODCACHE=$PWD/.toolchain/gopath/pkg/mod GOPROXY=https://goproxy.cn,direct
umask 022; go test ./... -count=1     # 85 个包 ok，exit 0（日志 /tmp/p12-ui-options-gotest.log）
```

## 9. 限制与未做

- **加密包文件名**：后端 init 不接受 `.enc` 后缀，前端声明 `<stem>.tar.gz`（见 §3.1）。
  会话状态里显示的是声明名，归档内容与校验不受影响；若后端放宽文法，删掉 `declaredName()`
  即可回到原名。
- **随机端口不是预约**：只避开面板已知占用；误选会导致预检 409，随后必须重新上传归档
  （后端一个会话只允许一次恢复）。UI 已明写。
- **端口改写只改宿主端口**，容器端口/协议/地址不变；范围必须等宽；`.env` 或其它间接端口
  后端不支持，前端也不假装支持。
- **bind/image/arch 冲突无法在表单里解决**：保持阻塞，提示宿主机侧处理；处理后需要重新上传
  （新预检）。
- 未做浏览器/E2E/真实 Docker 验证：上传、密码重试、重传路径由 stub 行为测试与源码契约测试覆盖；
  30 分钟同步导出/恢复未在真实主机跑过。没有视觉回归截图，样式只经 `lint-web` 与 `vite build`。
- 无进度/无取消（导出与恢复仍是同步调用），大项目期间项目停机时间随镜像大小增长。
- 密码不可找回、不提供强度校验或密钥轮换；导出 body 上限 8 KiB，超长密码会在导出前被 413 拒绝。
- 密码不驻留内存：冲突后重传一个加密包，需要再次输入密码（同一次 `complete` 重试不需要）。
- 逐项属主只覆盖 manifest 列出的 bind/卷；卷的默认属主是归档内逐条目，面板显示为「逐条目保留」。
- 冲突后 `GET status` 失败时 `published_ports` 可能缺失，前端仍用已知被占端口做校验，
  但「与备份包其它已发布端口重复」这项会退化；后端预检仍会拒绝。
- `web/dist/**` 因 `npm run build` 重新生成（154 个文件状态变化），未 `git add`。
- 未改后端、部署、systemd、`panel.yaml`；未新增前端依赖。

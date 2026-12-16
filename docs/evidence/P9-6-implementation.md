# P9-6 实施证据：AI 可执行技能 + 聊天附件

> 对应设计：`docs/plan/21-P9-服务器控制台重构.md` §3.7 / §3.7.5。
> 范围：仅 AI 附件与可执行技能；未改 DB/Redis/Docker/Terminal 功能代码，未跑 `pnpm build`、未改 `web/dist`、未 git add/commit。

## A. 聊天附件

### 存放与生命周期

- 节点文件：`<agent-root>/state/ai/attachments/<session_id>/<attachment-id>/`
  - `original.bin`（0600，最终文件）
  - `meta.json`（0600，init 时写入 filename/mime/size/sha256/expires_at）
  - 路径由 `internal/paths` 统一拼装（`AIAttachments()` / `AIAttachment()`）。
- 面板元数据：`migrations/0049_ai_attachments.sql` → 表 `ai_attachments`
  （id, session_id, node_id, filename, mime, size, sha256, storage_path, status, upload_id, created_by, created_at, updated_at, expires_at）。
  `storage_path` 存节点返回的**绝对路径**，AI 文件工具可直接使用；面板不保存文件内容。
- 上传协议（复用既有分片机制，面板不落临时文件、不 base64）：
  1. `POST /api/ai/attachments` → 面板校验 → `POST /v1/ai/attachments`（审批 `ai.attachment.upload`）
     节点建目录 + meta.json + `POST /v1/files/uploads` 会话，返回 upload_id/chunk_size/chunks/绝对路径。
  2. `PUT /api/ai/attachments/{id}/chunks/{index}` → 流式透传到节点
     `PUT /v1/files/uploads/{upload_id}/chunks/{index}`（既有路由，无新审批）。
  3. `POST /api/ai/attachments/{id}/complete` → `POST /v1/files/uploads/{upload_id}/complete`，
     面板用节点校验后的 bytes/sha256 把行置为 `ready`；重复 complete 返回同一 ready 行。
  4. `DELETE /api/ai/attachments/{id}` → 先取消未完成会话，再
     `DELETE /v1/ai/attachments/{session}/{id}`（审批 `ai.attachment.delete`），最后删行；节点 404 视为已删除。
- 清理与 TTL：
  - 过期：`expires_at = init + 7d`；模块每小时扫 50 条，删节点目录 + 行，审计 `ai.attachment.expire`；
    节点连续失败保留行，超过 30 天宽限后只删行（审计 orphan=true）。
  - 会话删除：`DELETE /api/ai/conversations/{id}` 先删除该会话全部附件（节点失败也删行并审计），再删记录。
  - 审计事件：`ai.attachment.init` / `complete` / `delete` / `expire`（agent 侧另有请求级审计）。
- 节点钉住：
  - 附件固定在上传节点（`node_id`）；init 未指定节点时使用 home 节点。
  - 聊天请求 `attachment_ids` 在 SSE 打开前校验：不存在/未完成/跨会话/跨节点分别返回
    `attachment_not_found` / `attachment_not_ready` / `attachment_session_mismatch` /
    `attachment_node_mismatch`(409)；loop 把绝对路径写入 system prompt，文件内容通过 `files.read`/`files.extract` 读取。
  - 浏览器：composer 显示附件钉住节点；节点不一致时出现黄色横幅并禁用发送；切节点 toast 提醒。
- `chat.go maxBody` 仍为 1 MiB，但注释明确它只承载文本/历史/attachment_ids，文件不再进入聊天 JSON。

### 面板 BFF 路由（均 admin 门禁）

```text
POST   /api/ai/attachments
PUT    /api/ai/attachments/{id}/chunks/{index}     # 流式
POST   /api/ai/attachments/{id}/complete
DELETE /api/ai/attachments/{id}
GET    /api/ai/conversations/{id}/attachments
```

节点路由已加入 `routes_manifest.go` 并重新生成 `docs/design/agent-api.openapi.yaml`：

```text
POST   /v1/ai/attachments                            ai.attachment.upload (write)
DELETE /v1/ai/attachments/{session_id}/{attachment_id} ai.attachment.delete (write)
PUT    /v1/files/uploads/{upload_id}/chunks/{index}  ExemptUploadSession（既有）
POST   /v1/files/uploads/{upload_id}/complete        ExemptUploadSession（既有）
```

## B. 可执行技能

技能定义：`internal/ai/skills/definitions.go`（新增 site/appstore/docker/files/database，
默认启用；命名空间独占，禁用后其工具从模型目录移除且 `loop.validate` 拒绝点名调用）。
工具实现：`internal/ai/exec`，每条都复用既有 agent v1 路由，并经 `internal/bff` 同一条客户端
（同一凭据/只读模式/写租约/审批签名）调用。

| 技能工具 | agent 路由 | 审批 tool / risk | 说明 |
|---|---|---|---|
| `site.preview` | POST /v1/sites/preview | 无（dry-run） | 渲染 nginx 配置不写入 |
| `site.create` | POST /v1/sites | `sites.create` / write | 静态/PHP/反代；节点内 render+nginx -t+reload，失败回滚 |
| `site.apply` | GET /v1/sites/{id} → PUT /v1/sites/{id} | `sites.update` / write | 读取 version 后带 `expected_version` 整体替换 |
| `site.cert.issue` | POST /v1/sites/{id}/certificates | `sites.certificate.issue` / write | 域名取站点记录 |
| `appstore.catalog` | GET /v1/apps/catalog | 无 | 安装前确认 id |
| `appstore.install` | POST /v1/apps/{id}/install | `apps.install` / write | 202 job |
| `docker.container.create` | POST /v1/containers | `docker.container` / write | 固定 create 词汇 |
| `docker.image.pull` | POST /v1/images/pull | `docker.image.pull` / write | 同步拉取（10min） |
| `docker.container.update` | POST /v1/images/pull → DELETE /v1/containers/{id}?confirm= → POST /v1/containers | pull write + remove destructive + create write | 拉新镜像后按显式 spec 重建；不可回滚点写入结果 |
| `files.read` / `files.list` | GET /v1/files/content · GET /v1/files | 无 | 读附件/配置、列目录 |
| `files.upload` | POST /v1/files/copy | `files.copy` / write | 把附件落地到目标路径 |
| `files.extract` | POST /v1/files/extract | `files.extract` / write | 解压到目标目录 |
| `files.archive` | POST /v1/files/compress | `files.compress` / write | 打包归档 |
| `database.list` | GET /v1/database/servers[/{id}/databases] | 无 | 找 database_id |
| `database.backup` | POST /v1/database/databases/{id}/backups | `database.backup` / write | 202 job+backup |
| `database.export` | 同上 | `database.backup` / write | 额外返回 `/api/v1/database/backups/{id}/download` |
| `database.import` | POST /v1/database/backups/{id}/restore（body `confirm=<backup_id>`） | `database.restore` / destructive | 覆盖式恢复 |

审批/回滚：
- 所有写工具 `RiskWrite`（`docker.container.update`、`database.import` 为 destructive），loop 先人工审批，
  审批通过后才由 BFF 签节点令牌；不新增任何绕过审批的调用路径。
- 回滚由既有实现承担：站点写入由 agent 事务回滚；容器重建失败时错误信息明确“原容器已删除，需手动重建”；
  compose/pull 失败不触碰容器。`files.*`/`database.*` 走节点既有快照/任务。

“帮我建站”流程：技能提示要求先问域名/类型/上游或根目录 → `site.preview` → 用户确认 →
`site.create`（节点 render/nginx -t/reload，失败回滚）→ 可选 `appstore.install`（PHP 运行环境）→
可选 `site.cert.issue`；每一步都有参数校验、审批、审计与可读失败原因。生成/解压的代码落用户指定路径，
不写 `/tmp`（技能提示明确）。

技能页：名称/说明/开关/具体工具名（glob 按 registry 展开）/最近调用/失败次数/最近失败时间与错误；
`sp_ai_skill_stats` 独立于 `sp_ai_skills` 存运行期计数，配置写入不与之争用。

## C. 测试与验证

新增测试：
- `internal/ai/attachments/store_test.go`：行 CRUD、过期选取、非法 id 拒绝。
- `internal/agentcore/api_attachments_test.go`：init 建目录+meta.json+会话、chunk/complete 落 `original.bin` 并校验哈希、
  删除幂等、路径逃逸拒绝（full-root fixture 复用既有分片 fixture）。
- `internal/modules/ai/attachments_test.go`：init→chunk→complete→list→delete HTTP 生命周期、无 link 503、
  聊天附件跨节点/跨会话/未完成拒绝、TTL 清扫删行+节点目录、会话删除级联。
- `internal/ai/exec/exec_test.go`：P9-6 工具清单、读写 risk 分类、每个工具 → 路由/审批/方法/参数断言、
  未知字段与非法 id 提前拒绝、容器重建三步顺序、数据库恢复 confirm。
- `internal/modules/ai/site_build_test.go`：假模型驱动真实 loop+tools，对 fake agent API 完成
  preview→create→cert；断言站点行真实写入（runtime/php_version）、证书请求、技能调用成功；
  另测“拒绝审批时零写入”。
- `internal/ai/loop/filter_test.go`：禁用技能后即使模型点名也 `tool_not_allowed`。
- `skills_test.go` 增补：P9-6 13 个工具名必须归属某技能，禁用该技能后从 Filter 消失；运行期计数落表。

执行结果（`umask 0022`，toolchain 按任务给定 env）：

```text
go test ./internal/ai/... ./internal/modules/ai ./internal/api ./internal/agentcore ./cmd/saopanel -count=1
→ 全部 ok（EXIT=0）

go run ./internal/tools/lintarch
→ lint-arch: 0 violation(s)

cd web && pnpm -s typecheck
→ 通过（exit 0）

node web/scripts/lint-web.mjs
→ lint-web: 0 violation(s)
```

全量 `go test ./...`：除 `internal/agentcore` 的既有偶发时序用例外全部通过；
`TestAPIDockerHostInstallStartsRealPlan` 在整包高负载下偶发
（断言 install plan 仍 Running，但 fixed plan 瞬间完成），单跑/`-run TestAPIDockerHostInstall -count=5` 均通过，
与本 P9-6 改动无关，未在本次范围内修。`internal/backup`、`internal/paneltls` 两个用例依赖 `umask 0022`
（任务要求已设置），未设置 umask 时会因 root/umask 失败。

## D. 未做/后续

- 附件下载/预览到浏览器：当前只供 AI 读取（设计 §3.7.5 未要求浏览器下载）。
- agent 侧不独立做过期清扫：TTL 由面板负责（面板丢失时文件可能残留，靠面板恢复后清扫）。
- `docker.container.update` 采用 pull→remove→create 的真实重建；删除后创建失败不可自动回滚，已在工具描述与错误中明示。
- `database.export` = 生成转储 + 返回面板下载地址；`database.import` = 从既有备份恢复（与 P9-2 数据库页能力一致）。
- 技能默认启用（site/appstore/docker/files/database）：每次写操作仍需逐次审批；可在技能页关闭。

# P3 实施证据（site 纵切）

日期：2026-12-04
基线：`9d4a759ac102fda92786378b3b43e53930e3ff33`（与 P1/P2 相同；P1–P3 改动仍在工作区，未提交）
阶段：开发阶段，**无旧数据迁移/导入**。只保证新库和空/开发库；不读 panel 旧业务表、
不做回填、不做 in-place 兼容。开发库/开发卷可直接重置。

P3 是 site 的第一个完整纵切：agent 成为站点、版本、回收站、证书、备份的唯一事实源和
执行点；panel 只做鉴权、节点解析、BFF 代理和 UI。P3a 交付建表与只读，P3b 交付站点写/
版本/trash，P3c 交付证书/备份/reconcile，P3d 交付 BFF 与前端切换。

> 本文件是证据整理任务新增的唯一交付物（另在本 plan 顶部加状态块）。未改代码/迁移/
> README/其他 docs，未 `git add`、未 `commit`。

## 1. 结论

- **P3a/P3b/P3c/P3d 的主路径已完成**：node 五张站点表与只读端点、站点创建/更新/删除/
  版本恢复/trash、证书获取/签发/设置/删除、备份创建/列表/读取/删除/恢复/克隆/保留、
  probe、pending 版本 reconcile、BFF 两种地址形状与精确写路由、前端 v1 读/写切换均已落地。
- `go build ./...`、`go test ./... -count=1`、`go run ./internal/tools/lintarch` 本次均通过；
  前端四个命令为实现会话记录通过，本次另行复核 `node --test scripts/site-ui.test.mjs`（7 pass）。
- **本轮没有跑真实 nginx site E2E，也没有跑 Docker**。现有测试用 fake nginx 验证命令序列与
  回滚，`internal/agentcore/site_nginx_test.go` 也是注入 runner 的单测；没有可复核的
  panel+agent 容器输出、真实 `nginx -t`/reload、409/428/审批重放/agent 重启的端到端记录。
- **仍不是 plan 15 的完整收口**：`site.source=panel|agent` 未引入，旧 `/api/site` 未 410；
  证书/备份签发/创建是同步 200/201，不是 202 状态机；备份不含数据库 dump；restore 无父站
  `If-Match`、root 复制未 chown、clone 不复制证书文件；cert/backup reconcile 未做。
  逐项见 §4；代码核对另外发现的差异见 §5。

## 2. 完成情况

### 2.1 阶段总表

| 阶段 | 状态 | 完成内容 | 主要证据 |
|---|---|---|---|
| P3a 建表 + 只读 | 完成（主路径） | `migrations/node/0002_sites.sql`、`0003_site_audit.sql`、`0004_site_certificates_backups.sql`、`0005_sites_node_id.sql`；`internal/core/siterepo`；agent 站点服务接线；`/v1/sites` 只读与 ETag/304；DTO/capabilities | `internal/core/store/p3_sites_schema_test.go`、`p3b_sites_node_id_test.go`；`internal/core/siterepo/*_test.go`；`internal/agentcore/api_sites_read_test.go`；`pkg/agentapi/sites_test.go` |
| P3b 站点写 | 完成 | 前置条件/ETag；创建/更新/版本恢复/删除/trash；`sites.*` 审批与 destructive confirm；每站点锁；六步 apply 失败回滚 | `internal/agentcore/site_precondition.go`、`site_create.go`、`site_update.go`、`site_restore.go`、`site_delete.go`、`site_trash_restore.go`、`site_trash_write.go`；`internal/agentcore/*site*_test.go` |
| P3c 证书/备份/reconcile | 完成主路径（证书/备份同步；reconcile 仅 pending） | 证书 GET/POST/PUT settings/DELETE；备份 create/list/get/delete/restore/clone/prune；pending 版本 reconcile；启动即跑 + 5 分钟周期 | `internal/agentcore/site_certificate_{issue,settings,write}.go`、`site_backup*.go`、`site_reconcile.go`；`internal/agentcore/site_*_test.go` |
| P3d BFF/前端 | 完成（主路径；无 source gate） | `/api/v1/sites` 与 `/api/nodes/{id}/v1/sites`；精确写路由 + BFF 铸造审批；409/428/405 透传；前端站点/证书/备份/恢复/克隆/preview 切 v1 | `internal/api/nodes_proxy.go`、`nodes_sites.go`；`internal/bff/agentclient.go`、`approval.go`；`web/src/api/site.ts`；`web/scripts/site-ui.test.mjs` |

### 2.2 能力明细

| 能力 | 状态 | 落点与行为 | 测试 |
|---|---|---|---|
| 建表/只读 | 完成 | 五张表：`sp_sites`、`sp_site_versions`、`sp_site_trash`、`sp_site_certificates`、`sp_site_backups`（`migrations/node/0002_sites.sql:26,57,88`、`0004_site_certificates_backups.sql:36,66`）。`GET /v1/sites`、`GET /v1/sites/{id}`、versions/version、certificates、backups/backup、trash；单资源 `ETag` + `If-None-Match` 304（`internal/agentcore/api_sites_read.go:58,93,113,142,171,193,211,233`）。 | `TestAPISitesList`、`TestAPISiteGet`、`TestAPISiteGetNotModified`、`TestAPISiteVersionsList`、`TestAPISiteVersionGet`、`TestAPISiteCertificate`、`TestAPISiteBackupsList`、`TestAPISiteBackupGet`、`TestAPISiteTrashList` |
| create/update | 完成 | `POST /v1/sites` 要求 `If-None-Match: *` + `Idempotency-Key`；`PUT /v1/sites/{id}` 要求 `If-Match`/`expected_version`。写序列：pending 行 → `SiteManager.Apply`（写 conf、`nginx -t`、reload、失败恢复旧文件）→ 行 + `CommitVersion` 一个事务（`site_create.go:52`、`site_update.go:83`）。409/428/422 形状在 `site_precondition.go`。 | `TestAPISiteCreate`、`TestAPISiteCreateRequiresIfNoneMatch`、`TestAPISiteCreateIdempotentReplay`、`TestAPISiteUpdate`、`TestAPISiteUpdateRequiresPrecondition`、`TestAPISiteUpdateStaleETag`、`TestRequireSitePrecondition*` |
| delete/trash | 完成 | `DELETE /v1/sites/{id}` 先写 trash 快照（含 `site_json`/conf/sha/版本），再 `Archive` 移文件；失败回滚 trash 行。`GET /v1/sites/trash`、`POST .../trash/{id}/restore`、`DELETE .../trash/{id}`（`site_delete.go:41`、`site_trash_restore.go:54`、`site_trash_write.go:30`）。trash 30 天（`siterepo.MaxTrashDays`），过期恢复 410。 | `TestAPISiteDeleteArchivesTheSite`、`TestAPISiteDeletePreconditions`、`TestAPISiteDeleteRollsBackWhenArchiveFails`、`TestAPISiteTrashRestore*`、`TestAPISiteTrashPurge*` |
| version restore | 完成 | `POST /v1/sites/{id}/versions/{version}/restore` 以父站 `If-Match` 为前置条件，恢复旧 conf 为新版本号，不复活旧版本（`site_restore.go:45`）。 | `TestAPISiteRestoreOldVersion`、`TestAPISiteRestorePreconditions`、`TestAPISiteRestoreCurrentVersionStillCreatesNew`、`TestAPISiteRestoreRefusesPendingVersion` |
| cert get/issue/settings/delete | 完成（同步） | `GET` 返回证书记录及 ETag（updated_at 派生）；`POST` 调 `SiteManager.IssueCertificate`，必要时把站点切到 TLS，再写证书行；`PUT .../certificates/settings` 走站点更新六步改 `force_https`/`hsts`；`DELETE` 只删证书元数据，不删 `state/certs/` 文件（`site_certificate_issue.go:61`、`site_certificate_settings.go:55`、`site_certificate_write.go:37`）。成功是 200，不是 202。 | `TestAPISiteCertificateIssue*`、`TestAPISiteCertificateSettings*`、`TestAPISiteCertificateDelete*` |
| backup create/list/get/delete/restore/clone/prune | 完成（同步） | `POST .../backups` 同步打包 `site.conf` + `root/`，先归档后写 ready 行，返回 201；`GET` 列表/单条；`DELETE` 软删行并删归档；`POST .../restore` destructive + `confirm=backup_id`，复制 root 后 apply；`POST .../clone` 新建站点并重渲染；每次创建后 `pruneSiteBackups` 保留 7 份（`site_backup.go:79,101`、`site_backup_prune.go:34`、`site_backup_restore.go:51`、`site_backup_clone.go:45`、`site_backup_delete.go:52`）。 | `TestAPISiteBackupCreate`、`TestAPISiteBackupsList`、`TestAPISiteBackupGet`、`TestAPISiteBackupDelete*`、`TestAPISiteBackupRestore*`、`TestAPISiteBackupClone*`、`TestAPISiteBackupCreatePrunesOldest`、`TestAPISiteBackupPrune*` |
| probe | 完成 | `POST /v1/sites/{id}/probe` 是读语义，无 approval、不写版本；发本地 HTTP 请求并映射 `probe_failed`（`internal/agentcore/api_sites_probe.go`）。 | `TestAPISiteProbeOK`、`TestAPISiteProbeNon2xx`、`TestAPISiteProbeConnectionFailure`、`TestAPISiteProbeDomainRequired` |
| reconcile | 部分 | 只 reconcile **pending 版本**：启动一次、之后每 5 分钟；按磁盘 conf 与 base 版本决定 commit/rollback/failed，跳过被写锁占用的站点（`site_reconcile.go:60,93`）。trash 中断、证书 pending、备份 creating 的启动收敛未实现。 | `TestSiteReconcileCommitsTarget`、`TestSiteReconcileRollsBackToBase`、`TestSiteReconcileFailsWhen*`、`TestSiteReconcileSkipsLockedSite` |
| BFF | 完成（无 source gate） | 读：`/api/v1/sites...`（home）与 `/api/nodes/{id}/v1/sites...`（显式节点）；写：`nodes_sites.go` 的 method+path 精确表，覆盖 create/update/delete/version restore/trash restore/purge/cert issue/settings/delete/backup create/delete/restore/clone；BFF 按 tool/risk/actor/body 铸 token，透传 `If-Match`/`If-None-Match`/`Idempotency-Key`/`ETag`/`Location`，409/428 不改写。`probe`/`preview` 作为读语义 POST 不花审批（`internal/api/nodes_proxy.go:84`、`nodes_sites.go:76,212,251,297`）。 | `TestAgentSitesReadHomeNode`、`TestAgentSitesReadNotModified`、`TestAgentSitesWriteRoutes`、`TestAgentSitesNoHomeNode`、`TestAgentSiteCertificate*`、`TestAgentSiteBackup*`、`TestAgentSitePreview*`、`TestDoSignsDestructiveSitesApproval` |
| 前端 core/cert/backup/restore/clone/preview | 完成（旧数据库绑定除外） | `web/src/api/site.ts` 的站点列表/详情/创建/更新/删除/probe/版本/trash 均走 `/api/v1/sites...`；证书和备份的 get/issue/settings/delete/list/create/delete/restore/clone 同样走 v1；`previewSite` 走 `POST /api/v1/sites/preview`。`web/dist` 已重建。 | `web/scripts/site-ui.test.mjs:86`（证书/备份/restore/clone 全 v1）、`:126`（restore/clone 带父站）；本次 7 pass |

## 3. 验证证据

### 3.1 环境

```text
go version go1.23.12 linux/amd64
GOROOT=/root/work/saopanel-git/.toolchain/go
GOPATH=/root/work/saopanel-git/.toolchain/gopath
GOCACHE=/root/work/saopanel-git/.toolchain/gocache
umask 022
```

### 3.2 Go 构建、测试、架构检查（本次重跑）

```bash
export PATH="$PWD/.toolchain/go/bin:$PATH"
export GOCACHE="$PWD/.toolchain/gocache"
export GOPATH="$PWD/.toolchain/gopath"
umask 022

go build ./...
# exit 0，无输出

go test ./... -count=1
# exit 0；全部包 ok，无 FAIL。
# 较长项：internal/modules/database 49.565s、internal/site 21.580s、
# internal/jobs 20.176s、internal/agentcore 17.041s、internal/auth 14.408s。
# P3 相关包：internal/agentcore 17.041s、internal/api 3.680s、
# internal/core/store 1.146s、internal/core/siterepo 0.316s、
# internal/bff 0.120s、pkg/agentapi 0.007s。

go run ./internal/tools/lintarch
# lint-arch: 0 violation(s)，exit 0
```

### 3.3 前端

实现会话记录已通过：

```bash
cd web
pnpm typecheck
node scripts/lint-web.mjs
pnpm build
node --test scripts/site-ui.test.mjs
```

本次证据整理没有重跑 `pnpm typecheck`/`lint-web`/`build`；另行复核了站点 UI 测试：

```text
node --test scripts/site-ui.test.mjs
# tests 7 / pass 7 / fail 0
```

覆盖：站点页结构、probe 在溢出菜单、设置弹窗、证书/备份/恢复/克隆全部调用 v1、
restore/clone 在路径中带父站与 backup id。`web/dist` 的 hash 资源增删是构建产物，
不是 Docker 源文件改动。

### 3.4 Docker / 真实 nginx

**本轮未跑 Docker，也未跑真实 nginx site E2E。** 因此以下没有可复核的运行输出：

- panel+agent 容器内 `POST /v1/sites` → 真实 `nginx -t`/`-s reload` → 站点可访问；
- 双节点 A/B 站点不串、BFF 显式节点；
- 409/428、审批重放、agent 重启后 reconcile、trash 过期；
- `site.source=panel` 回滚与旧 `/api/site` 410（该功能本身也未实现，见 §4.1）。

现有自动化覆盖是单测和 fake runner：`internal/agentcore/site_nginx_test.go` 只验证
`nginx -c/-p/-t/-s reload` 的命令构造与执行账户，不启动真实 nginx。

### 3.5 范围核对

```text
git status --porcelain | wc -l     370
git diff --stat | tail -1           138 files changed, 4357 insertions(+), 1000 deletions(-)
```

- 未修改 Docker 源文件：`internal/modules/docker/*`、`internal/dockerctl/*`、
  `internal/agentcore/docker_*.go`、`pkg/protocol/docker*.go`、`web/src/views/docker/*`、
  `cmd/saopanel/docker_wire.go` 均无 diff；`web/dist/assets/docker-*.js` 的 hash
  变化来自前端构建。
- 本次任务只写本文件与 `docs/plan/15-P3-实施任务.md` 顶部状态块；没有
  `git add`/`commit`。

## 4. 已知偏差

### 4.1 `site.source=panel|agent` 未引入；旧 `/api/site` 未 410

- `internal/config` 没有 `site.source`，`/api/modules` 没有 `site_source`，前端没有按
  source 分支的路径（`web/src/api/site.ts` 直接使用 v1，没有 fallback）。
- 旧 `site` 模块仍由 `mountModuleHandlers` 挂载（`internal/api/router.go:241,266`），
  `/api/site/*` 仍由 panel 本地实现服务（`internal/modules/site/module.go:359`），
  没有 `410 deprecated_endpoint` + replacement。
- panel 启动仍会构造旧 site store（`cmd/saopanel/services.go:181`），旧后台任务/表也仍在。
- 影响：P3d-5“flag + 旧路径退出”未完成；`site.source=agent` 的硬结论没有可验证的回滚
  开关，P3 的“旧表 P5 删除”仍按原计划保留。

### 4.2 证书/备份签发/创建是同步，不是 202 状态机；ACME 失败不回滚已落盘证书

- `POST /v1/sites/{id}/certificates` 在请求内调 `IssueCertificate` 并写 `valid` 行，
  返回 200（`site_certificate_issue.go:61,83`）；没有 `pending|valid|error|absent`
  的 202 + 轮询状态机，也没有 agent 内到期自动续期循环。
- `POST /v1/sites/{id}/backups` 在请求内 tar 完并写 `ready` 行，返回 201
  （`site_backup.go:8,79,107`）；没有 `creating` 行 + 202 + 后台 worker。
- 备份 restore/clone 也是同步完成（`site_backup_restore.go:51`、`site_backup_clone.go:45`）。
- 回滚边界：`installCertificate` 只在写文件、nginx test/reload 失败时恢复旧证书
  （`cert.go:136,142`）。签发成功后，如果 `ensureSiteTLS` 或 `recordSiteCertificate`
  失败（`site_certificate_issue.go:94,97`），已落盘的证书/私钥不会回滚；文件可能留下而
  证书行缺失，或站点仍是非 TLS 状态。

### 4.3 备份不含数据库 dump；前端 `include_db` 开关无效；partial/database 分支不可达

- 备份归档只有 `site.conf` + `root/`（`site_backup.go` 的 bundle layout），没有
  `sp_databases`/dump；行上 `db_included` 固定为 0。
- 前端仍显示 `include_db` 开关并把它传给 `createSiteBackup`
  （`web/src/views/site/components/BackupTab.vue:42,87`），但 `createSiteBackup` 明确
  不发送该字段（`web/src/api/site.ts:937-950`），所以开关对请求无影响。
- restore/clone 返回固定 `state: 'restored'`/`'cloned'`、`db_included: false`，
  没有数据库列表；`BackupTab.vue:116` 的 `state === 'partial'`、
  `:238/:296/:327` 的 `databases`/`db_included` 分支在当前 v1 响应下不可达。

### 4.4 restore 无父站 `If-Match`；root 复制未 chown；clone 不复制证书文件

- `POST .../backups/{backup_id}/restore` 只校验 `confirm=backup_id` 和站点锁，
  没有父站 `If-Match`/`expected_version`；`site_backup_restore.go:17` 明确写
  “no If-Match”。
- restore 的 root 复制只 `MkdirAll` + 写文件（`site_backup_restore.go:295`），
  没有 `chown` 到 web 用户；clone 的 root 创建同样（`site_backup_clone.go:201`）。
  root agent 下复制出的文件可能属 root，web 进程不可写。
- clone 只复制配置与 root，不复制 `state/certs/` 下的证书/私钥；带 TLS 的源站克隆后
  仍渲染 `tls/force_https/hsts`，但没有对应证书文件。

### 4.5 `sp_sites.node_id` 通过 0005 补列；siterepo 仍是直接 SQL 层

- `sp_sites.node_id` 不在 `0002_sites.sql` 的 `CREATE TABLE` 中，而是
  `0005_sites_node_id.sql` 的 `ALTER TABLE ... ADD COLUMN node_id` + 索引；
  这与 plan 15 §3.1“node_id 直接进 CREATE TABLE、无 ALTER”不一致。
- `internal/core/siterepo` 直接拼 SQL、自己开事务（`repo.go:90` 的 `inTx`），
  没有引入 sqlc/query builder；仓储层与 agent API 的 SQL 仍在同一进程内。
- 影响：schema 不是纯绿地的一次性 CREATE；已有 node DB 会走一次 ALTER。功能上可接受，
  但和“绿地 node schema”的验收口径有偏差。

### 4.6 证书/备份 reconcile 未做

- `ReconcileSites` 只列 `sp_site_versions` 的 `pending` 版本（`site_reconcile.go:60-84`），
  按 conf 摘要决定 commit/rollback/failed。
- 没有扫描 `sp_site_trash` 的未完成删除/恢复、`sp_site_certificates` 的 pending/过期、
  `sp_site_backups` 的 creating/中断行；agent 重启后这些状态不会自动收敛。
- 影响：plan P3c-1/P3c-5 的“启动 reconcile + 周期 reconcile（trash/证书/备份）”只完成了
  版本一半。

### 4.7 旧 panel site 表/模块仍在

- `migrations/0014`–`0019`、`0029`、`0036`、`0039` 等旧站点表没有删除；旧
  `internal/modules/site`、旧 `internal/site` store、旧 HTTP/Tools 仍在。
- `cmd/saopanel/services.go:181` 仍构造 `sitemodel.NewStore`/`CertificateStore`；旧
  backfill/reconcile/证书续期路径没有被 `site.source` 关闭（因为该 flag 不存在）。
- 这是 plan 15 允许的“P3 不删旧表”，但在没有 source gate 的情况下，panel 仍能直接写
  站点领域，和“agent 是唯一写入者”的 P3 完成定义有距离。

### 4.8 Docker 源文件未修改

- 未修改 `internal/modules/docker/*`、`internal/dockerctl/*`、`internal/agentcore/docker_*.go`、
  `pkg/protocol/docker*.go`、`web/src/views/docker/*`、`cmd/saopanel/docker_wire.go`。
- `web/dist/assets/docker-*.js` 的增删/改名来自前端构建，不是 Docker 源码改动。

## 5. 代码核对补充（不在给定 8 条内）

以下为实现与 plan 15 字面契约的其它差异，供 P4 判断；不影响本轮“只写证据”的范围。

1. **版本/trash 表没有 `node_id`**：`sp_site_versions`、`sp_site_trash` 的
   `CREATE TABLE`（`0002_sites.sql:57,88`）没有 `node_id`，只有 `site_id` 关联；
   与 plan §3.1“复制 0015 + node_id”不一致。证书/备份表有 inline `node_id`
   （`0004:36,66`）。
2. **证书表没有 `resource_version`**：`sp_site_certificates`（`0004:36`）用
   `updated_at` 派生 ETag（`internal/core/siterepo/certificates.go:9`），而 plan
   §3.1.4 要求 `resource_version`。功能可用，但证书 ETag 与站点/备份的版本语义不同。
3. **站点写审计未落链**：只有 reconcile 写 `site.reconcile` 审计
   （`site_reconcile.go:199`）；create/update/delete/restore/trash/cert/backup 的 handler
   没有 `audit.Emit`。`0003_site_audit.sql` 补了 `approval_jti`/`request_id`，但
   `NodeSink` 的 INSERT（`internal/core/audit/nodesink.go:247`）仍只写 P1 的 9 列，
   两列没有生产者。plan P3c-4 的“全部站点事件 + jti/request_id”未完成。
4. **版本保留 20 未接生产路径**：`siterepo.Prune`/`MaxVersionsPerSite=20` 已实现并有
   仓储测试，但 `internal/agentcore` 没有调用 `.Prune(...)`（只有仓储测试和无关的 Docker 容器
  prune 调用）；写路径不会自动淘汰 superseded 版本。备份 7 份保留已接
   （`site_backup.go:101`）。
5. **capabilities 滞后于端点**：`sites` 域发布 `write=true`，但 `long_tasks=false`，
   `features` 只有 list/get/versions/version/certificates/backups/trash/create/update/
   delete/restore/probe，没有 certificate issue/settings/delete、backup create/
   restore/clone、preview（`internal/agentcore/api_capabilities.go:99-110`）。按
   capabilities 门控的客户端会看不到已实现的证书/备份操作。
6. **fixture CLI 未交付**：P3a-6 的 `cmd/agent fixture site` 与
   `internal/agentcore/site_fixture.go` 不存在；当前只有测试内的
   `internal/agentcore/api_sites_read_fixture_test.go` 直接 seed 行。plan 的
   `--reset`/真实归档 fixture 验收无法用 CLI 复跑。
7. **无 `POST /v1/sites/{id}/reload` 端点**：plan P3b 列了 reload，但代码只在
   `SiteManager.Apply`/`Archive` 内部执行 `nginx -t`/`-s reload`，没有单独的 HTTP
   reload 路由；需要显式 reload 的调用方只能走一次完整 update 或依赖 apply。

## 6. 下一步 P4 建议

1. **先把 P3 收口（优先于扩面）**：
   - 引入 `site.source=panel|agent` + `/api/modules` 的 `site_source`；`panel` 时新路由
     503 `site_source_panel` + replacement，`agent` 时旧 `/api/site/*` 410
     `deprecated_endpoint`；停 panel 侧站点 backfill/reconcile/证书续期。
   - 证书/备份改成 202 + 资源行状态机（`pending/creating` → 轮询 GET），ACME 失败/后续
     写失败要有证书文件回滚；或明确把“同步语义”写进契约并同步 OpenAPI/capabilities。
   - restore 加父站 `If-Match`；root 复制补 chown（web 用户）；clone 复制/重签证书或明确
     克隆后需重新签发；备份纳入数据库 dump 后再启用 `include_db`，否则在 UI 隐藏开关。
   - 补 cert/backup reconcile（启动扫描 pending/creating/过期）和站点写审计
     （`site.create/update/delete/restore/trash/cert/backup` + `approval_jti`/`request_id`
     写入 NodeSink）；接版本保留 20 的生产调用。
2. **P4 数据库纵切**：站点数据库绑定走 agent；`include_db` 的 dump/restore 与
   `partial`/`database` 结果状态；数据库级审批/审计/幂等复用 P2/P3。
3. **契约同步**：更新 `docs/design/agent-api.openapi.yaml` 与 capabilities
   （sites long_tasks/features、cert/backup 202、limits 的版本列表上限），避免 panel/agent
   按不同契约门控。
4. **验收补课**：真实 nginx 的 site E2E、panel+agent Docker 单/双节点、409/428/审批重放/
   agent 重启 reconcile、fixture `--reset` 两次一致性、`site.source` 回滚演练、
   1C1G 资源与延迟；这些目前只有单测，没有可复核输出。
5. **清理**：`site.source=agent` 稳定一个发布周期后再删旧 `internal/modules/site`/
   `internal/site` store/旧表；`siterepo` 的直接 SQL 若要收敛，放到 P5/P6，不与 P4 功能
   混做。

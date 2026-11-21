# M3 S2 实现拆解

- 依据：`docs/design/M3-S2.md`（2026-11-21 评审通过）。
- 原则：先数据层，再模板，再六步，再 API/UI；每一刀都能单独测试、单独提交。
- 代码与文档分开提交；S2 的最终验收必须用官方商店 nginx 包，不能用 apt nginx。

## 总览

| 任务 | 内容 | 依赖 | 预计 |
|---|---|---|---|
| T1 | 版本/回收站表、store、backfill | 无 | 1 天 |
| T2 | 三套模板 + 静态兼容 | 无 | 1 天 |
| T3 | 六步服务、pending/reconcile、agent 扩展 | T1/T2 | 1.5 天 |
| T4 | REST API + AI 工具 | T3 | 0.75 天 |
| T5 | UI 拆分：向导/版本/回收站 | T4 | 1 天 |
| T6 | 干净机验收 + 证据 | T5 + 官方包 | 0.75 天 |

合计约 5 工日。T1/T2 可并行；T6 等 M2 发布包。

## T1 数据层

### 文件

- `migrations/0015_site_versions.sql`（新增）
- `migrations/migrations.go`（嵌入/版本号，如现有机制需要）
- `internal/site/store.go`（扩展）
- `internal/site/version.go`（新增：Version/Trash 类型与状态常量）
- `internal/site/store_test.go`（扩展）
- `internal/site/version_test.go`（新增）

### 内容

1. `sp_sites` 加 `version`、`template`、`template_version`；
2. 建 `sp_site_versions`、`sp_site_trash`，含 `current` 唯一索引；
3. Store 方法：
   - `CreatePending(ctx, Version) error`
   - `CommitVersion(ctx, siteID string, version int) (Site, error)`（事务内旧 current→superseded、pending→current、更新 `sp_sites`）
   - `RollbackVersion(ctx, siteID string, version int) error`
   - `ListVersions(ctx, siteID) ([]VersionMeta, error)`
   - `GetVersion(ctx, siteID string, version int) (Version, error)`
   - `InsertTrash(ctx, Trash) error`
   - `ListTrash(ctx) ([]TrashMeta, error)`
   - `RestoreTrash(ctx, trashID string) (Trash, error)`（只改状态，插行由 service 做）
   - `PurgeTrash(ctx, before time.Time) ([]Trash, error)`
4. `BackfillSiteVersions`：对没有版本行的存量站点，读当前 `site-conf/<id>.conf` 写 `version=1,current`；文件缺失标 `missing`。

### 测试

- 迁移在旧库副本上跑通，S1 数据不丢；
- 同一站点同时只允许一个 `current`；
- commit 事务失败时旧 current 不变；
- rollback 后 current 仍可读；
- 回填：文件存在/缺失两种；
- 版本保留 20 份的淘汰函数（纯函数）。

### 提交

```
site: versions and a trash table, without changing what S1 serves
```

## T2 模板层

### 文件

- `internal/site/template.go`（新增：Registry、Template、TemplateData）
- `internal/site/templates/static.go`、`php.go`、`proxy.go`（新增）
- `internal/site/model.go`（`Normalize` 接受 php/proxy；`Render` 委托）
- `internal/site/model_test.go`（扩展）
- `internal/site/template_test.go`（新增）

### 内容

1. `static@1` 必须与 S1 `Render` 输出逐字节一致；加 `TestStaticTemplateMatchesS1`。
2. `Site` 增 `PHPVersion`、`Upstream`（或等价的 `RuntimeConfig`）；校验：
   - PHP 版本白名单格式；socket 路径由模板生成；
   - upstream 只允许 `host:port` / `unix:/path`；
   - proxy 的 WebSocket map 放 `00-common.conf`，模板只引用 `$connection_upgrade`。
3. 模板变量缺失、未知变量、输出 >64KB 一律 `template_*` 错误；不把用户串直接拼进 nginx。
4. `runtime_unavailable` 只用于必需运行参数缺失；FPM 未安装导致的 502 不算 S2 失败，归 S4。
5. `template`/`template_version` 随渲染结果返回，写进版本行。

### 测试

- 三套模板 golden 输出；
- static 与 S1 逐字节；
- domain/upstream 注入、空变量、超长输出；
- `00-common.conf` 的生成/省略规则（如放 agent 侧，此处测期望内容）。

### 提交

```
site: three templates, and the static one still renders the same bytes
```

## T3 六步与 agent

### 文件

- `internal/modules/site/service.go`（改 `Save` 为 `Change`，加 pending/commit/rollback）
- `internal/modules/site/reconcile.go`（新增）
- `internal/modules/site/module.go`（Deps 加 SnapshotsDir/TrashDir）
- `internal/agentcore/site.go`（Apply 返回 sha/snapshot；Archive/PurgeTrash）
- `internal/agentcore/sitefs.go`（snapshots/trash 目录、原子移动）
- `internal/agentcore/site_types.go`（请求/响应字段）
- `internal/agentcore/site_test.go`（扩展）
- `internal/modules/site/service_test.go`（扩展）
- `cmd/saopanel/serve.go`（启动 reconcile；按现有 wiring 放）

### 内容

1. `Change` 严格按 0–6 步；agent `site.apply` 一次完成快照/写入/`-t`/reload；
2. panel 在调用前插 pending，成功后 commit，失败/DB 错 rollback；
3. `ReconcileSiteVersions` 启动时处理 pending（目标 sha→验证后提交；base sha→rolled_back；未知→failed）；
4. agent 新增 `site.archive`（移入 trash、reload，失败移回）与 `site.purgeTrash`；
5. 每站点一把互斥锁，版本号在事务内分配；并发保存返回 409 `site_busy` 或串行等待（二选一，测试固定）。
6. 现有 S1 的 `site.apply` 行为保持；兼容别名在 T4 处理。

### 测试

- 六步每一步失败矩阵（render/precheck/agent `-t`/reload/commit）；
- apply 成功后 DB commit 失败 → agent 恢复旧文件；
- kill 在 apply 后 commit 前 → 重启 reconcile 三分支；
- archive 失败移回；purge 不碰 `/www`；
- 并发保存只产生一个 current。

### 提交

```
site: a change is six steps, and a pending row survives a crash
```

## T4 API 与 AI 工具

### 文件

- `internal/modules/site/http.go`（新增 routes）
- `internal/modules/site/tools.go`（新工具/兼容别名）
- `internal/modules/site/view.go`（版本/回收站视图）
- `internal/modules/site/*_test.go`
- `web/src/api/site.ts`（新接口类型）

### API

```
GET  /sites/{id}/versions
GET  /sites/{id}/versions/{version}
POST /sites/{id}/restore          {"version": 3}
GET  /trash
POST /trash/{id}/restore
DELETE /trash/{id}
```

错误码：`template_*`、`runtime_unavailable`、`version_not_found`、`trash_not_found`、`trash_expired`、`reconcile_needed`。

### 工具

`site.list/get/preview/versions/create/update/delete/restore/trash.list/trash.restore`；`site.apply` 隐藏别名一版。

### 测试

- API 状态码与 envelope；
- `site.delete` 无 `confirm=id` → 422；
- 工具清单含写工具、risk 正确、schema 预算；
- 旧 `site.apply` 仍可用。

### 提交

```
site: versions and the trash can be read and restored over the API
```

## T5 UI

### 文件

- `web/src/views/site/index.vue`（列表 + 向导入口，≤400 行）
- `web/src/views/site/detail.vue`（详情抽屉/页）
- `web/src/views/site/components/CreateWizard.vue`
- `web/src/views/site/components/PreviewDialog.vue`
- `web/src/views/site/components/ConfigTab.vue`
- `web/src/views/site/components/VersionList.vue`
- `web/src/views/site/components/TrashList.vue`

### 内容

1. 三步向导：域名 → 模板（static/php/proxy）→ 确认（展示 conf + 模板版本 + warnings）；
2. 详情 tabs：概览/配置/版本/回收站；配置页显示当前 sha、diff、恢复；
3. 删除必须输入站点 ID，文案明确 `/www` 保留、配置进回收站 30 天；
4. 全部用现有 parts 包装；不直连 Arco；单 `.vue` ≤400 行。

### 测试

- `lint-web` 0；
- 浏览器走查：创建三模板、坏 conf 提示、版本恢复、回收站恢复、删除确认。

### 提交

```
web: a site gets a wizard, a diff and a trash can
```

## T6 验收与证据

### 前置

- M2 官方 nginx 包可用（arm64 不是本任务前置；本机 amd64 即可）；
- 干净 Debian 12，无 apt nginx、无 sqlite3。

### 验收

1. 商店装 nginx 1.31.9；创建 static/php/proxy 三站点；static 200、proxy 指向本地测试上游 200、php 允许 502（S4 前）；
2. 改域名/root/模板；坏 conf `422`，文件逐字节还原，旧站仍 200；
3. 版本列表/恢复；恢复后新版本号递增，内容与旧版本逐字节相同；
4. 删除→回收站→恢复；`/www` sha256 不变；
5. 重启面板，pending reconcile 无 `failed`；
6. 20 站点 × 20 版本，列表不超时，RSS 增量 <5MB；
7. 写操作有 actor/tool/approval 记录。

### 证据

- `docs/evidence/M3-S2.md`；
- `docs/evidence/logs/M3-S2-*.log`；
- 文档与代码分开提交；没有跑过的项标“未验”。

### 提交

```
docs: M3-S2 acceptance, with the logs that produced it
```

## 门禁

每个代码提交前：

```
make verify-clean
go test ./... -count=1
make lint-arch
make lint-web
make units-check
make build
make verify-version
```

T6 加：

```
make release
sha256sum -c SHA256SUMS
file/ldd/nginx -V
```

## 不做

- 不在 S2 做证书、FPM 安装、PHP pool、反代运行时验证、日志/备份；
- 不新增用户自定义模板；
- 不把 `site-conf` 写权限给 panel；
- 不改 lint 规则、不改 Arco 默认主题、不用 `sh -c`；
- 不用 apt nginx 做验收。

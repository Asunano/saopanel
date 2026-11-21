# M3 S2 T4 — 开工前清单（文件 / 测试 / service.go 边界）

**状态：尚未开工。以下只是清单，不是实现。**

基线：`feat/m3-s2-t3` 分支的 HEAD（T3 已完成并推送，PR #2 待合）。T4 开工时以 `git log --oneline origin/master..feat/m3-s2-t3` 的实际输出为准，不在此处写死哈希 —— 写死的哈希会在第一次 amend 后过期。

设计依据：`docs/design/M3-S2-tasks.md` §T4。

---

## 1. 文件清单

### 1.1 新建

| 文件 | 预计行数 | 内容 |
|---|---|---|
| `internal/modules/site/http_versions.go` | ≤180 | 版本/回收站的 HTTP handler：`handleVersions`、`handleVersion`、`handleVersionRestore`、`handleTrashList`、`handleTrashRestore`、`handleTrashDelete` |
| `internal/modules/site/service_versions.go` | ≤220 | `Module` 层的服务方法：`Versions`、`Version`、`RestoreVersion`、`Trash`、`RestoreTrash`、`PurgeTrash` |
| `internal/modules/site/http_versions_test.go` | ≤300 | HTTP 层测试 |
| `internal/modules/site/service_versions_test.go` | ≤300 | 服务层测试 |
| `internal/modules/site/tools_versions_test.go` | ≤200 | 工具清单测试 |

**为什么要拆两个 HTTP 文件**：`http.go` 现在 139 行，加 6 个 handler 会到 250+；lint-arch 的文件预算是 400 行，但把「已有端点」与「新端点」分开放能让 T4 的 diff 自成一组，回滚 T4 只需删两个文件。

**为什么不塞进 `service.go`**：见 §3。

### 1.2 修改

| 文件 | 改动 |
|---|---|
| `internal/modules/site/module.go` | `HTTP()` 里注册 6 条新路由；`VersionStore` 加 `ListVersions`/`CurrentVersion`；`TrashStore` 加 `ListTrash`/`RestoreTrash`/`PurgeTrash` |
| `internal/modules/site/tools.go` | 工具从 3 个扩到 10 个（见 §2.2）；`site.apply` 保留为 `site.create`/`site.update` 的兼容别名 |
| `internal/modules/site/http.go` | `statusFor` 加新错误码映射（`version_not_found`/`trash_not_found`/`trash_expired`/`reconcile_needed`） |
| `internal/site/version_store.go` | `ListVersions`/`CurrentVersion` 的实现（T2 已有，可能只需补签名对齐） |
| `internal/site/trash_store.go` | `ListTrash`/`RestoreTrash`/`PurgeTrash` 的实现（T1 已有 `ListTrash`/`RestoreTrash`/`PurgeTrash`，需确认签名） |
| `web/src/api/site.ts` | 新增版本/回收站的接口类型 |

### 1.3 明确不动

| 文件 | 理由 |
|---|---|
| `internal/modules/site/change.go` | 六步协议是 T3 的核心，T4 不碰 |
| `internal/modules/site/reconcile.go` / `reconcile_trash.go` | reconcile 语义是 T3 的核心，T4 不碰 |
| `internal/modules/site/archive.go` | 删除编排是 T3 的核心，T4 不碰 |
| `internal/agentcore/*` | agent 侧工具已齐（`site.stat`/`site.archive`/`site.unarchive`/`site.purgeTrash`） |
| `internal/site/archive_store.go` | 真实 SQLite 已验证，不碰 |
| `install.sh` | M2 发布线，不碰 |
| `docs/design/M3-S2.md`、`docs/design/M3-S2-tasks.md` | 设计口径不改（本文件是 T4 的实现清单，不是设计） |

---

## 2. API 与工具

### 2.1 API（6 条）

```
GET    /sites/{id}/versions        → 200 {versions: [...]}
GET    /sites/{id}/versions/{n}    → 200 {version: {...}}
POST   /sites/{id}/restore         {"version": 3}  → 200 {site, versions}
GET    /trash                      → 200 {trash: [...]}
POST   /trash/{id}/restore         → 200 {site, trash}
DELETE /trash/{id}                 → 200 {deleted: id}
```

### 2.2 工具（3 → 10）

| 工具 | Risk | Idempotent | 说明 |
|---|---|---|---|
| `site.list` | read | 是 | 已有 |
| `site.apply` | write | 否 | **保留为兼容别名**，行为不变（设计 §"兼容别名在 T4 处理"） |
| `site.delete` | destructive | 是 | 已有 |
| `site.get` | read | 是 | 新增 |
| `site.preview` | read | 是 | 新增（渲染 conf，不落盘） |
| `site.versions` | read | 是 | 新增 |
| `site.create` | write | 否 | 新增（`site.apply` 的新名） |
| `site.update` | write | 否 | 新增（`site.apply` 的新名） |
| `site.restore` | write | 否 | 新增（恢复某个版本） |
| `site.trash.list` | read | 是 | 新增 |
| `site.trash.restore` | write | 否 | 新增 |

`site.apply` 不删（设计要求"旧 `site.apply` 仍可用"），但它的 schema 要能区分 create/update 吗？**建议不区分** —— `site.apply` 保持现有语义（upsert），`site.create`/`site.update` 只在**站点不存在/已存在**时做显式校验并返回 `site_exists`/`site_not_found`。这样旧行为完全不变。

### 2.3 错误码

| 码 | HTTP | 何时 |
|---|---|---|
| `version_not_found` | 404 | 版本号不存在或已过期 |
| `trash_not_found` | 404 | 回收站条目不存在 |
| `trash_expired` | 410 | 条目过了 30 天 |
| `reconcile_needed` | 409 | 该站点有 pending 版本，必须先 reconcile 完才能改 |
| `site_exists` | 409 | `site.create` 撞已有站点 |
| `confirm_required` | 422 | `site.delete` 缺 `confirm=id` |

---

## 3. `service.go` 的改动边界（**核心约束**）

`internal/modules/site/service.go` 现在 **271 行**。T4 **不改这个文件**。

理由三条：

1. **文件预算**：271 + 新方法 ≈ 380，虽然还在 400 以内，但再挤就贴着上限，而 `lint-arch` 的 60 行函数上限会让新方法写不下。
2. **关注点不同**：`service.go` 现在是「一个站点的读/写/删/probe/preview」；T4 新增的是「版本历史」和「回收站」——**两个新的资源**，不是同一个资源的更多操作。
3. **可回滚**：T4 若要撤回，只删 `service_versions.go` + `http_versions.go` + 改 `module.go` 的路由注册，不碰已稳定的 T3 路径。

### 3.1 `service.go` 里那 5 个方法一个都不动

`List` / `Get` / `Save` / `Delete` / `Probe` / `Preview` —— T4 不改签名、不改语义、不改行为。

### 3.2 `service.go` 内部那 4 个私有助手也不动

`claimCheck` / `conflicts` / `callTool` / `nginx` —— T4 的新方法要复用它们时**调用**，不**修改**。若某个助手不够用（例如需要一个 `versionsStore()` 取版本表），在 `service_versions.go` 里新写一个同名语义的私有方法，**不要去改 `service.go` 里的**。

### 3.3 唯一允许的例外

`service.go` 里的 `Delete` 目前**没有** `confirm=id` 校验（设计要求 `site.delete` 无 `confirm=id` → 422）。

**建议做法**：把 `confirm` 校验放在 **HTTP 层**（`handleDelete` 检查 `r.URL.Query().Get("confirm")`），**不改 `service.go` 的 `Delete`**。理由：
- HTTP 是外部边界，确认口令属于边界语义；
- 工具层（`site.delete`）的确认口径设计文档写的是"工具清单含写工具、risk 正确"，把确认放在工具 schema 里更自然（schema 加一个 `confirm` 字段 + `required`）；
- 改 `service.go` 的 `Delete` 会让 T3 的 `archive_test.go` 全线改动。

**若评审决定确认必须在服务层**，那 `Delete` 的签名要变，会波及 `archive.go` 的调用方 —— 这时需要单独评估，**不在 T4 的默认边界内**。

---

## 4. 测试清单

### 4.1 HTTP 层（`http_versions_test.go`）

| 用例 | 断言 |
|---|---|
| `TestVersionsListsTheHistory` | `GET /sites/{id}/versions` → 200，envelope 是 `{versions: [...]}` |
| `TestOneVersionIsReadable` | `GET /sites/{id}/versions/{n}` → 200，含 conf 与 sha256 |
| `TestAnUnknownVersionIs404` | 不存在的版本号 → 404 `version_not_found` |
| `TestRestoreAVersionPutsItBack` | `POST /sites/{id}/restore` → 200，新版本 current，旧版本 superseded |
| `TestTrashListsTheEntries` | `GET /trash` → 200，含 deleted_at / expires_at |
| `TestRestoreFromTheTrash` | `POST /trash/{id}/restore` → 200，站点回来，条目标 restored |
| `TestDeleteFromTheTrashIsFinal` | `DELETE /trash/{id}` → 200，条目消失 |
| `TestAnUnknownTrashEntryIs404` | → 404 `trash_not_found` |
| `TestAnExpiredEntryIsGone` | 过期条目 → 410 `trash_expired` |
| `TestDeleteWithoutConfirmIs422` | `DELETE /sites/{id}` 无 `confirm` → 422 `confirm_required` |
| `TestDeleteWithTheWrongConfirmIs422` | `confirm=other` → 422 |
| `TestDeleteWithConfirmWorks` | `confirm={id}` → 200 |

### 4.2 服务层（`service_versions_test.go`）

| 用例 | 断言 |
|---|---|
| `TestRestoreAVersionGoesThroughTheSixSteps` | 恢复走完整 `Change`（不是直接写行）：apply 被调 1 次，版本号前进 |
| `TestRestoreAVersionToTheCurrentOneIsANoop` | 恢复到当前版本 → 不产生新版本，或产生一个内容相同的新版本（口径需评审定） |
| `TestRestoreKeepsTheNewerVersions` | 恢复旧版本不删后面的历史 |
| `TestRestoreFromTheTrashBringsTheSiteBack` | 回收站恢复 → 站点行回来、conf 回原位、`/www` 不动 |
| `TestPurgeRemovesTheEntryAndNothingElse` | purge 后条目没了，`/www` 哨兵文件还在 |
| `TestAnExpiredEntryCannotBeRestored` | 过期 → `trash_expired` |

### 4.3 工具层（`tools_versions_test.go`）

| 用例 | 断言 |
|---|---|
| `TestTheToolListHasTheWriteTools` | 工具清单含 `site.create`/`site.update`/`site.restore`/`site.trash.restore` |
| `TestTheToolRisksAreRight` | 读工具 `RiskRead`，写工具 `RiskWrite`，删工具 `RiskDestructive` |
| `TestTheOldApplyToolStillWorks` | `site.apply` 仍能建站（兼容别名） |
| `TestTheApplyAliasAndCreateAgree` | `site.apply` 与 `site.create` 对同一输入产生同样的结果 |
| `TestTheToolSchemasAreWithinBudget` | schema 长度预算 |

### 4.4 门禁

```
make verify-clean
go test ./... -count=1
make lint-arch
make lint-web
make units-check
make build
make verify-version
```

---

## 5. T4 开工前需要评审定的三件事

1. **`site.apply` 的兼容别名怎么做** —— 保留旧名不动（推荐），还是旧名改成新名的转发？
2. **恢复到当前版本的行为** —— 报错（`reconcile_needed`/`version_not_found`），还是生成一个内容相同的新版本？
3. **`confirm=id` 放在 HTTP 层还是服务层** —— 见 §3.3，推荐 HTTP 层。

---

## 6. T4 的真机验收要求（照 T3 的标准）

T3 的教训是 fake 层全绿不算验收。T4 同样要求：

- 真实 SQLite（不是 fake store）
- 真实 nginx 1.24（`/tmp` 独立 prefix）
- 至少验：版本列表、版本恢复（**要看到 `nginx -t` + `nginx -s reload` 的调用原文**，不能只看 sha）、回收站列表、回收站恢复、回收站永久删除、`/www` 哨兵文件在四种操作后都还在、`confirm=id` 的 422/200 分支
- 恢复路径若中途 `kill -9`，reconcile 必须能收拾（**这一条 T3 已经把地基铺好了**：trash reconcile 的 `restored` 分支已验证）

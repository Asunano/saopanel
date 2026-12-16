# P5c 实施证据（按用户决策部分收口）

> 2026-12-06。用户决策：**保留 legacy 功能，P5c 部分收口**。P5c 不再以「删除旧模块/旧表」
> 为交付；已接 `site`/`appstore`/`redis`/`system` 四域单源开关，其余 legacy 保留、不再追删。
> 本文件不构成「P5c 完成」或「P5 完成」的声明；P5c 口径为「按用户决策收口」。

## 0. 决策记录（2026-12-06）

| 项 | 决策 |
|---|---|
| legacy 功能 | **保留**。Docker、cron root、database、file chown、logs lifecycle 等旧能力继续可用 |
| P5c | **不删旧模块/旧表**；只交付已接线的四域 `migrate.<module>` 开关 |
| P5d | **不以「legacy 删除」为 P5 完成条件**；范围见 §4 |
| 代码影响 | 无。本决策只改 docs；旧模块、旧表、旧路由、旧 jobs 按现状保留 |

## 1. 已落地（P5c 收口的实际范围）

### 1.1 开关与有效来源

- `Config.Migrate map[string]string`：`internal/config/config.go:57`
- 允许键 `site`/`appstore`/`redis`/`system`，值 `panel`|`agent`；未知键、非法值一律启动失败：
  `internal/config/migrate.go:50-59`
- `migrate.appstore` 优先于 `appstore.source`，`migrate.site` 优先于 `site.source`；
  显式写法与 `migrate.*` 冲突则启动失败：`internal/config/migrate.go:59-68`
- 有效来源只有一个读取点：`SiteSource()`/`SystemSource()`/`RedisSource()`/`AppstoreSource()`
  （`internal/config/migrate.go:13-48`）；缺省一律 `agent`

### 1.2 四域两态

| 域 | agent 模式（默认） | panel 模式 |
|---|---|---|
| site | 旧 `/api/site` 全方法 410 `deprecated_endpoint`，replacement `/api/v1/sites`；`/api/v1/sites*` 200 | 旧模块照常 200；`/api/v1/sites*` 503 `module_source_panel`，replacement `/api/site/sites` |
| appstore | 旧 `/api/appstore*` 410，replacement `/api/v1/apps`；`/api/v1/apps*` 200 | 旧模块 200；`/api/v1/apps*` 503，replacement `/api/appstore` |
| redis | 旧 `/api/redis` 410，replacement `/api/v1/redis` | 503，replacement `/api/redis` |
| system | 旧 `/api/system` 410，replacement `/api/v1/services` | 503，replacement `/api/system` |

实现位置：

- 旧挂载退役（410）：`internal/api/router.go:262-277`；`site_source.go:68`、
  `appstore_source.go:42`、`redis_source.go:14`
- 反向门（v1 只读面 503）：`internal/api/nodes_proxy.go:58` → `gateAgentReadKind`
  (`internal/api/appstore_source.go:67`)，覆盖 `sites`/`apps`/`redis`/`services`+`processes`
- 门只作用于单域：file/logs/docker 等其余只读 kind 两态都不受影响
  （`site_source_test.go:186`、`appstore_source_test.go:213`）
- dashboard `AssetOverview` 从 `/api/appstore/apps` 改读 `listApps`

### 1.3 测试与证据

| 范围 | 命令 | 结果 |
|---|---|---|
| 四域门 + 配置解析 | `.toolchain/go/bin/go test ./internal/api ./internal/config -count=1`（`-run` 过滤 `Source/Migrate/Appstore/Site/Redis/System`） | 2026-12-06 重跑：两包 `ok` |
| 全量 Go | `umask 022; .toolchain/go/bin/go test ./... -count=1` | 2026-12-06 重跑：无 `FAIL`（注：umask 077 会让 `internal/paneltls` 的 0644 key 断言失效，非代码缺陷） |
| appstore 三态 E2E | `bash scripts/accept-p5c-appstore.sh` | 2026-12-05 通过（agent → panel → agent）；见 `docs/evidence/P5c-appstore.md` |
| 单测分布 | — | site 5 例、appstore 7 例、redis 2 例、system 2 例 |

覆盖缺口（如实记录）：site/redis/system 目前**只有单测，没有 E2E 脚本**；三域的容器级
两态切换未在真实部署中验证。是否需要补 E2E 由 P5d-3 统一决定。

## 2. 保留项（legacy 不删）

| 能力 | 保留内容 | 位置 |
|---|---|---|
| Docker 镜像 | image build / load / build status / build cancel / pull | `internal/modules/docker/http_images_extra.go:129,152,177,189`、`pull.go` |
| Docker 宿主 | host status、install | `internal/modules/docker/host.go`、`http_host.go` |
| cron root | save / toggle / run / root-approval（铸造 + 一次性消费） | `internal/modules/cron/http.go:91,139,174,209`、`rootgate.go:78,98` |
| database | trash、schema、query（SQLite 与 server 两侧） | `internal/modules/database/trash*.go`、`sqlite_schema.go`、`sqlite_query.go`、`remote_schema.go`、`remote_query.go` |
| file | chown | `internal/modules/file/service_perm.go:125` |
| logs | lifecycle（get/put/run）、panel-backups（列表/执行/下载） | `internal/modules/logs/lifecycle_http.go`、`backup_http.go` |

保留理由：这些能力没有对应的 v1 单源面，删掉就是功能回退而不是架构收敛；旧表是它们的
唯一存储，因此删表同样取消。代码层保留现状，不加 flag、不做迁移。

## 3. 原 P5c 任务的重定

| 原任务 | 决策后 |
|---|---|
| P5c-1 通用 `migrate.<module>` flag | **部分完成**：四域已接线（见 §1.1）；其余模块不接线，不再以「九域」为验收 |
| P5c-2 AI 工具目录切 capabilities | **不实施**：它是「删 `internal/modules/<domain>`」的前置，随删除取消 |
| P5c-3/P5c-4 删第一批/第二批 panel 域 | **不实施**：旧模块保留 |
| P5c-5 拆 `internal/jobs`、删 panel 队列 | **不实施**：panel 队列/store 保留 |
| P5c-6 旧表删除 CLI（备份 + DROP） | **不实施**：旧表保留 |
| P5c-7 lintarch 新规则 + registry 收缩 | **不实施**：registry 保留旧域 |
| P5c-8 P5c 验收（`accept-p5-delete.sh`） | **改为**：四域 flag 两态 + appstore E2E 即为 P5c 收口证据；不产出删除类验收 |

## 4. P5d 范围调整

P5d 仍按原六项收尾，**但不包含**「旧模块/旧表删除」：

1. **P5d-1 fixture/reset**：`dev fixture --reset/--seed`，panel 与 node 数据一致，两次重置一致。
   注意：数据清单按「保留旧表」的实际 schema 写，不再以「旧表不存在」为断言。
2. **P5d-2 OpenAPI 对齐**：agent API 路径/认证/错误码、route/spec 漂移测试。
3. **P5d-3 双节点 + 多 panel E2E**：两容器独立 node id、enrollment、A 写 B 读、吊销、重启、Docker smoke。
4. **P5d-4 安全/回滚**：token 不进日志/ps/审计、文件模式、重放/过期、全局 token 截止、
   备份恢复、1C1G 采样；**删除恢复演练取消**，改为「legacy 保留下的备份/回滚」。
5. **P5d-5 测试矩阵 + `scripts/accept-p5.sh`**。
6. **P5d-6 P5 总验收报告**：完成定义逐条证据 + 偏差声明 + P6 门禁。
   计划 §6.1 的完成定义需按本决策改口径：第 8 条「九域两态」缩为四域（site/appstore/redis/system）；
   第 9 条「旧模块/旧路由/旧表已删」**整条作废**；第 10 条「AI 工具目录来自 capabilities」
   是删模块的前置，随删除取消而不再是完成条件。

依赖修正：P5d-1..6 原依赖 P5c-8，现依赖「P5c 按决策收口」（本文件 §1）。

## 5. 已知不一致（未改，记录）

- `internal/config/config.go:54-57` 的 `Migrate` 注释仍写「currently wires appstore here」，
  实际已接四域；注释陈旧，未动代码。
- `docs/plan/17-P5-实施任务.md` 的 §0 结论、§2.3、§4.1.3、§6.1 仍保留决策前的「删除」文本，
  与本决策冲突；本次只改该文件顶部状态块，正文同步留待单独提交。

## 6. 口径

- P5c = **「按用户决策部分收口」**，不是「P5c 完成」。
- 不得表述为「P5 完成」；也不得把「旧模块/旧表仍在」当作 P5 未完成理由。

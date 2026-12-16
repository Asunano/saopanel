# P6 操作逻辑 Agent 化（计划）

> 2026-12-06。用户明确：操作类逻辑（读写）应写在 agent；panel 只做身份、BFF、UI。
> 本计划覆盖此前“保留 legacy”的运行时口径：legacy 可短期回退，但不再作为目标状态。

## 0. 原则

1. **agent 是节点领域事实源**：DB、文件、cron、docker、logs、site/appstore 后台循环都在 agent 执行。
2. **panel 不执行宿主操作**：只做登录/2FA/RBAC/CSRF/审批签发/BFF/聚合/UI；不直接写节点文件、不 exec、不连数据库引擎。
3. **单一事实源**：panel 旧模块只做过渡壳；新功能只加 `/v1` + BFF。
4. **审批在 agent 校验**：panel 签 approval；agent 绑定 tool/risk/body，panel 不能绕过。
5. **OpenAPI 单一清单**：`routes_manifest.go` 为 agent 路由事实源，`scripts/gen-openapi` 生成/漂移测试。
6. **不引入 P6 多写**：仍单写客户端；多 panel 只读保留。

## 1. 批次

### P6-1 jobs/cron 权威

- panel `/api/jobs` 创建路由退役或只读；root 任意 argv 禁止（已做 403）。
- agent `/v1/jobs` 提交能力：受 approval、kind 白名单、路径/参数约束；或 cron/db/site 各自 202 端点。
- agent cron root 确认（已做 create/update body confirm、run ?confirm=）。
- panel cron 旧 root 路径迁移到 v1；删除 panel `internal/jobs` 执行。
- 验收：operator/API key 不能绕过 root 确认；job 创建只走 agent；E2E。

### P6-2 database 权威

- agent v1：server/source 注册、schema CREATE/DROP、query、users/grants/password、backup/restore、trash。
- panel 不保存 DSN/不直连引擎；只 BFF。
- 删除 panel `internal/modules/database` 的引擎执行路径。
- 验收：真实 MariaDB/PostgreSQL E2E 通过 agent；panel 进程无引擎连接。

### P6-3 file 权威

- agent v1：chown、move、trash purge/restore（已有部分）、上传/下载/归档。
- panel file 模块只做旧壳；删除本地文件写。
- 验收：审计/权限/owner 继承；panel 无文件写。

### P6-4 site/appstore 后台循环

- site reconciler、证书续期、trash 清理、appstore index/StartBoot 迁 agent。
- panel 关闭这些后台任务（`migrate` 只关 HTTP 不够）。
- 验收：agent 重启恢复；panel 无 sp_* 写入。

### P6-5 docker/logs

- Docker build/load/host/install 入 v1（P4 非目标转正）。
- logs lifecycle/panel-backups 入 agent（节点日志与自备份）。
- 验收：真实 Engine/日志轮转；panel 无 exec。

### P6-6 legacy 退役

- 删除 panel 领域 service/旧路由/旧表；保留 BFF/UI。
- 每批先 flag 回退，再删代码，最后显式 CLI + 备份删表。
- 验收：panel 进程无节点领域写路径；OpenAPI/BFF 测试全绿。

## 2. 顺序与依赖

P6-1 → P6-2/P6-3 并行 → P6-4 → P6-5 → P6-6。

## 3. 当前进度

- 2026-12-06 用户决策：docker build/load 保留 panel 上传暂存；legacy 后端/旧表暂不删除。
- 运行时单源切面：file/database/cron/site/appstore/redis/system/jobs/docker host 已完成。
- P6 cutover smoke 8/8；全量测试通过。


- 路由清单/OpenAPI：完成（152 routes / 122 paths）。
- panel `/api/jobs` 通用创建：已退役 403；root 分支不可达。
- agent cron root confirm：create/update/run 已加。
- shell job 读取切 `/api/v1/jobs`。
- file chown 已切 agent v1（P6-3 部分）。
- database schema create/delete 已有引擎 DDL（P6-2 部分）。
- `migrate.database` 默认 agent，旧 `/api/database` 410，dashboard/数据库页已切 v1。
- `migrate.file` 默认 agent，旧 `/api/file` 410，panel file Start 跳过。
- `migrate.cron` 默认 agent，旧 `/api/cron` 410，cron scheduler Start/AI tools 跳过。
- site/appstore panel Start/StartBoot 与 AI 工具在 agent 模式下禁用。
- panel 启动跳过 agent 拥有的 site/appstore/redis/system 后台 Start。
- 其余批次未开始。

## 4. 验收口径

每批必须：
1. `go test ./...` + `check-openapi` + lintarch。
2. 真实 Docker/引擎 E2E（适用批次）。
3. panel 进程无对应本地副作用（日志/审计/进程检查）。
4. 更新 `docs/evidence/P6-<batch>.md`。
不写“P6 完成”，直到 P6-6。

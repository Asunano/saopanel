# P6-1 jobs/cron 权威（进行中）

> 2026-12-06。目标：panel 不再通用提交节点 job；cron root 必须二次确认。

## 1. 已完成

| 项 | 行为 | 证据 |
|---|---|---|
| panel `POST /api/jobs` | 403 `deprecated_endpoint`，不进入 JobService | `internal/api/jobs.go`、`TestJobCreateIsRetired` |
| panel job root | 旧 root 分支已不可达；通用提交整体退役 | 同上 |
| panel job cancel/retry | 403 `deprecated_endpoint`；cancel 走 `/api/v1/jobs/{id}/cancel` | `TestJobCancelIsRetired` |
| agent cron root | create/update 需 `confirm=任务名`；run 需 `?confirm=任务名`；缺失 422 | `api_cron.go`、`TestAPICronRootTaskNeedsConfirm` |
| shell job 读取 | `/api/jobs` -> `/api/v1/jobs` | `useShellActivity.ts`、`web/dist` |
| 历史 task | 仍可 list/get/logs/cancel（未删除） | — |

## 2. 创建权

- 节点 job 的创建归领域端点：cron run、app 生命周期、database dump/import、site backup/restore/clone。
- 不提供通用 `POST /v1/jobs`：避免任意 argv/路径再次成为绕过审批的入口。
- 如未来需要通用 job，必须先有 kind 白名单 + 目标根约束 + approval tool，再开放。

## 3. 未完成

- panel `internal/jobs` 队列/执行器仍存在；domain 创建仍走它（不是 agent 权威）。
- cron root 前端 save/run 已切 v1（body `confirm` / query `?confirm=`）；root-approval 仍只是审批 nonce。
- agent v1 cron `system` backend 仍未执行。
- E2E：operator/API key 不能提交 job、root 确认、v1 读取。

## 4. 口径

P6-1 未完成；不写“P5/P6 完成”。

## 2026-12-06 后台循环 owner 修正

`startModules` 现在跳过 agent 拥有的四域模块 Start：

- site：reconcile/cert/trash 循环不再在 panel 运行
- appstore：Start/StartBoot 不再在 panel 运行（`handOverQueue` 同样跳过）
- redis/system：owner=agent 时同样跳过

否则 `migrate` 只关 HTTP，panel 仍会写 `sp_*`/后台状态，违背“操作逻辑归 agent”。

验证：`go build`、`go test ./cmd/saopanel`、全量 `go test ./...` 通过。

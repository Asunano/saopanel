# P6-5 cron 权威（部分）

> 2026-12-06。panel 不再拥有计划任务；旧 `/api/cron` 默认 410。

## 已完成

- `migrate.cron` 默认 `agent`；`Config.CronSource()`。
- 默认 `/api/cron` -> 410 `deprecated_endpoint`，replacement `/api/v1/cron/tasks`。
- `panel` 模式才保留旧 module，v1 cron -> 503 `module_source_panel`。
- panel `startModules` 在 cron owner=agent 时跳过 legacy `Start`（scheduler）。
- 前端：
  - `legacyCronMeta` 移除，backends/presets 用 build 默认值。
  - `rootApproval` 前端调用移除；root save/run 只发 v1 `confirm`。
  - `cron-ui.test` 9/9 通过。
- AI `cron.*` 工具在 agent 模式下禁用（`DisableTools`）。
- 测试：`cron_source_test.go` agent 旧 410 / panel 旧 200+v1 503。

## 验证

```text
go test ./... -count=1                            PASS
go build / go vet / lintarch                      PASS
web typecheck/lint/build                          PASS
cron-ui.test.mjs                                  9/9 PASS
```

## 未完成

- panel cron legacy 代码/表未删除。
- agent v1 cron `system` backend 仍未执行。
- cron root 的 panel approval nonce 已移除；root 只靠 agent `confirm` + BFF approval。
- 真实 root/shell/system 任务 E2E 未跑。

## 2026-12-06 logs AI 工具

- `logs.Deps.DisableTools`，`cmd` 在 `site.source=agent` 时设为 true。
- `logs.sources/query/errors/summary` 不再让 AI 直接读 panel 本地日志。
- logs 读页仍走 v1 BFF；lifecycle/panel-backups 仍是 panel 自身运维。

## 2026-12-06 docker host status

- agent `GET /v1/docker/host`：host installer read。
- BFF `docker` 通用读代理覆盖该路径。
- 前端 `getDockerHostStatus` 从 `/api/docker/host` 切 `/api/v1/docker/host`。
- `host/install`（写）仍未 v1。


## 2026-12-06 docker host install

- agent `POST /v1/docker/host/install`
  - body `{confirm:"install"}`
  - tool `docker.host.install`, destructive
  - 202 `DockerHostStatus`，安装异步继续
- BFF `/v1/docker/host/install` 两种地址形态，risk destructive
- 前端目前只切了 host status；install 无页面入口
- 仍未 v1：docker image build/load、logs lifecycle

## 2026-12-06 真实 cron E2E

`scripts/accept-p6-cron.sh`，`saopanel:formal-latest`：

```text
PASS cron create 201
PASS cron run 202 job=job_1c5b589cc9e53f77
PASS cron job succeeded
PASS cron run history
PASS root create with confirm
PASS root run without confirm rejected
PASS root run with confirm 202
P6 CRON PASS (7 checks)
```

覆盖：v1 create/run、agent 节点 job 执行、runs 历史、root confirm 缺失 422、带 confirm 202。


## 2026-12-06 最终镜像

`saopanel:formal-latest` 重建为 `e1d1672b2ff3`（10:12Z，含 PG introspection 修复与 client_keys 热加载）；
P6 cutover 8/8 复跑通过。

## 2026-12-06 system backend root drop-in

- agent 在系统 backend 任务 create/update/delete/enable/disable 后重写 `/etc/cron.d/saopanel`（0644 root）。
- 只接受 `shell` + 5 段/@reboot 表达式；`@every`、typed task 422。
- 行格式：`<expr> <run_as> <command> # saopanel:<id>`，`%` 转义。
- 无 system 任务时删除 drop-in。
- E2E：`P6 CRON PASS (9 checks)`，含 `system cron drop-in`。
- 最终镜像 `saopanel:formal-latest` = `f0d3c4f9a71c`（11:17Z）。

## 2026-12-06 logs lifecycle 归 agent

- agent `GET /v1/logs/lifecycle`、`PUT /v1/logs/lifecycle`、`POST /v1/logs/lifecycle/run`。
- agent 的 `loglife.Manager` 用 `agent.yaml` 持久化策略；panel 在 `site.source=agent` 时不再创建/启动 panel loglife。
- panel 旧 `/api/logs/lifecycle` 返回 503；UI 切 `/api/v1/logs/lifecycle`。
- BFF 写代理为 `logs.lifecycle.write` / `logs.lifecycle.run`。
- E2E：`P6 LOGS PASS (5 checks)`（GET/PUT/run rotated=1/rotation files/old 503）。
- 最终镜像 `saopanel:formal-latest` = `9829420dee3e`（11:39Z）。

## 2026-12-06 panel-backups 归 agent

- agent `GET /v1/logs/panel-backups`、`POST /v1/logs/panel-backups/run`、`GET /v1/logs/panel-backups/download`。
- agent 用 `selfbackup` 备份 panel DB/auth key 到 `backups/panel`。
- panel 在 `site.source=agent` 时不再创建/启动 panel selfbackup；旧 `/api/logs/panel-backups` 503。
- 前端切 `/api/v1/logs/panel-backups`。
- E2E：`P6 BACKUPS PASS (4 checks)`，下载 266240 bytes。
- 最终镜像 `saopanel:formal-latest` = `a71a9ff7e64b`（11:49Z）。

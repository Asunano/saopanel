# P6 操作逻辑 Agent 化（运行时收口）

> 2026-12-06。用户决策：
> 1. docker image build/load 保留 panel 上传暂存，agent 执行；
> 2. legacy 后端/旧表暂不删除，保留 410 壳与回退能力。

## 1. 已完成

| 域 | 运行时权威 | 旧 HTTP | 后台 |
|---|---|---|---|
| file | agent | `/api/file` 410 | panel Start 跳过；AI 工具禁用 |
| database | agent | `/api/database` 410 | panel Start 跳过；AI 工具禁用 |
| cron | agent | `/api/cron` 410 | panel scheduler Start 跳过；AI 工具禁用 |
| site | agent | `/api/site` 410 | panel Start 跳过；AI 工具禁用 |
| appstore | agent | `/api/appstore` 410 | panel Start/StartBoot 跳过；AI 工具禁用 |
| redis/system | agent | 各自 410 | owner=agent 时 Start 跳过 |
| jobs | agent/domain endpoints | panel create/cancel/retry 403 | 历史 list/get/logs 保留 |
| docker | agent | v1 容器/镜像/网络/卷/compose/host | build/load panel 只做上传暂存 |

其它：

- SQLite 退役。
- database schema create/delete 执行引擎 DDL。
- database schema introspection v1；面板 query/preview/query-enabled 410。
- cron root v1 `confirm`。
- P6 cutover smoke 8/8。
- OpenAPI 122 paths / 152 operations。

## 2. 用户决策的例外

- docker image build/load：panel 接收上传并落暂存，agent 执行 build/load；
  不新增 agent raw 大文件上传协议。
- legacy 后端/旧表：不删除，保留 410 壳与开发回退。

## 3. 未完成/不在本次收口

- logs lifecycle/panel-backups 仍是 panel 自身运维；未按节点域迁移。
- agent v1 cron `system` backend 仍未执行。
- MariaDB DDL/introspection E2E 已跑（6/6）；PostgreSQL DDL/introspection E2E 已跑（6/6）。
- cron shell/root/system E2E 已跑（P6 CRON 9/9）；真 crond 执行未跑。
- legacy 代码/表仍在，未删除（按决策）。
- 工作区大量未提交变更，未 `git add`/`commit`。

## 4. 验证

```text
go test ./... -count=1                            PASS
scripts/gen-openapi / check-openapi               PASS
go build / go vet / lintarch                      PASS
web typecheck/lint/build                          PASS
P6 cutover                                        8/8 PASS
accept-p4.sh                                      SMOKE PASS (skips=5, SQLite retired)
accept-p6-db-ddl.sh                               P6 DB DDL PASS (6 checks)
accept-p6-pg-ddl.sh                               P6 PG DDL PASS (6 checks)
accept-p6-cron.sh                                 P6 CRON PASS (9 checks, incl system drop-in)
accept-p6-logs.sh                                 P6 LOGS PASS (5 checks)
accept-p6-backups.sh                              P6 BACKUPS PASS (4 checks)
```

正式镜像：`saopanel:formal-latest` = `b88bc68a1a86`（2026-12-06 12:20Z）。

> **当前状态补充（2026-12-07，不改写上面的历史记录）**：P8 验收环境报告
> `saopanel:formal-latest` **不存在**（该 tag 查不到），所以上面这行只代表
> 2026-12-06 当时那台主机的状态，不能当作当前可用镜像。使用前必须重新
> `docker image inspect saopanel:formal-latest` 验证；需要时重建并记录新的
> image ID。`b88bc68a1a86` 仍是 P7 代码回滚点的候选，但未验证当前 Docker 里
> 是否还存在。证据：`docs/evidence/P8-acceptance.md` §2 与 §8 第 13 项、
> `docs/evidence/P7-P8-final-report.md` §4 第 1 项、§6 的 P6 镜像条目。

## 5. 口径

P6 运行时单源切面完成；legacy 壳保留，不是“全部代码删除完成”。


## 2026-12-06 多节点补充

- `P5a enrollment/reuse` PASS。
- 同容器双 agent：`PASS nodes=2`，两节点 inventory/processes 均按 NodeID 路由。
- 跨主机 transport 仍未实现。


## 2026-12-06 P5d 补充

- P5b client_keys + read-only JWT：PASS。
- 同容器双 agent：PASS nodes=2。
- P5a enrollment/reuse：PASS。

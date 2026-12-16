# P5d 验收矩阵（进行中）

> 2026-12-06。P5c 已按用户决策保留 legacy；本矩阵不以删除旧模块/旧表为完成条件。

## 1. 编排脚本

`scripts/accept-p5.sh` 顺序执行：

| 步骤 | 脚本/命令 | 覆盖 |
|---|---|---|
| Go 全量 | `umask 022; go test ./... -count=1` | 所有包 |
| P4 | `accept-p4-rollback.sh` | 正式镜像、1C1G、site source 回滚 |
| P5a | `accept-p5a-enroll.sh` | enr -> nct -> 持久化 -> 重连 |
| P5b | `accept-p5b-second-panel.sh` | 第二 panel 只读 JWT |
| P5c | `accept-p5c-appstore.sh` | appstore agent/panel/agent |

可用 `SKIP_GO/SKIP_P4/SKIP_P5A/SKIP_P5B/SKIP_P5C=1` 跳过单项；任一失败返回非零。

## 2. 已有分项证据

- `P4e-rollback-perf.md`
- `P5a-enroll.md`
- `P5b-second-panel.md`
- `P5c-appstore.md`

各分项已单独 PASS；本脚本把同一组命令串成 P5 入口。

## 3. 未完成

- ~~一次完整 `accept-p5.sh` 串联运行记录~~：2026-12-06 已跑，exit=0，P4E/P5a/P5b/P5c 全 PASS。
- ~~fixture/reset CLI~~：2026-12-06 已做（dev-only）。
- OpenAPI：2026-12-06 已全量对齐（152 routes / 122 paths，生成器 + 漂移测试）。
- 安全/回滚演练（legacy 保留下）。
- P5 总报告。

## 3.1 fixture/reset CLI

- `saopanel fixture --root DIR --reset --yes [--seed]`
- 仅 `-tags dev` 编译；release 返回明确错误
- 删除 `state/saopanel.db*`、`node.db*`、site-conf/trash/certs/acme/backups/snapshots/work/db-secrets/ai
- `--seed` 重建空目录
- 实测：dev 删除成功，release 拒绝

## 4. 2026-12-06 完整串联

```text
bash scripts/accept-p5.sh   -> exit 0
P4E PASS (skips=0)
PASS P5a enrollment
PASS P5b second panel
PASS P5c appstore owner
P5 ACCEPTANCE PASS
```

日志：`.tmp-p5-accept.log`（工作区临时文件）。

## 4.1 双节点（P5 镜像）

2026-12-06 `saopanel:formal-latest` 上 `accept-p4-dual-node.sh`：

```text
PASS node 39a6c27f47a30567 inventory/processes
PASS node 7630d9da18ce5395 inventory/processes
PASS nodes=2
```

第二 agent 仍同容器/同内核；跨主机未验证。

## 5. 口径

不得表述为“P5 完成”。

## 6. 2026-12-06 路由清单/OpenAPI 重构

- `internal/agentcore/routes_manifest.go`：152 routes / 13 domains。
- `scripts/gen-openapi` 生成 `docs/design/agent-api.openapi.yaml`（122 paths / 152 operations）。
- `scripts/check-openapi` + `TestRouteManifest*` 双向漂移测试。
- `go test ./internal/agentcore -run RouteManifest`、`check-openapi`、`go build`、lintarch 通过。
- 说明：请求体/成功响应仍是最低承诺；字段级契约以 `agent-api.md` 为准。

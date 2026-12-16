# P4e 双 Agent 冒烟（单容器）

日期：2026-12-05
镜像：`saopanel:formal`（正式 Dockerfile 构建，87.3MB）
容器：`p4e-dual2`，`-p 18082:8080`，全新 volume
范围：多节点注册 + per-node BFF 路由；不是主机隔离测试。

## 结果

- 面板自带 agent：node `4ca42e7ea2d895f1` online
- 第二 agent（同容器，`-data /opt/agent2`、API `127.0.0.1:7444`、共享 `api.token`）：node `726ae37cd2debd91` online
- `GET /api/nodes` -> 2
- 每个节点：
  - `GET /api/nodes/{id}/inventory` 200
  - `GET /api/nodes/{id}/v1/processes?limit=2` 200
- 脚本：`scripts/accept-p4-dual-node.sh`，输出：

```text
PASS node 4ca42e7ea2d895f1 inventory/processes
PASS node 726ae37cd2debd91 inventory/processes
PASS nodes=2
```

## 配置要点

第二 agent 必须显式传 `-data /opt/agent2`：
`agent.yaml` 的 `data_dir` 在该次启动中未改变 `paths.SetRoot`，只写配置会复用
`/opt/saopanel/state/node.db` 与同一 node ID（实测两进程同 ID）。显式 flag 后
node ID/DB 分离。

`agent.api.token_file` 必须指向 panel 的同一份 `etc/agent/api.token`：BFF 只读
一个 token 文件；`agent.api.listen` 必须是 loopback（P1 无 TLS）。

## 未验证 / 限制

1. 两个 agent 在同一容器、同一内核；进程列表相同，不能证明主机级隔离。
2. 文件 API 在 node2 对 `/opt/agent2/www` 返回 `path_denied / outside_zones`：
   agent2 的 policy zones 仍按默认根（`/opt/saopanel`）构建，未随 `-data` 重算。
   因此没有做 per-node 文件隔离验证。
3. 第二 agent 的 `data_dir` 配置项未生效是产品缺陷（应以 config 为准），当前
   脚本用 `-data` workaround。
4. 未验证跨容器/跨主机、多面板、agent 断线重连、节点退休。

---

## 2026-12-05 修正：`SAOPANEL_ROOT` 环境覆盖

双 agent 复用同一 node ID/DB 的原因不是 `data_dir` 配置失效，而是容器镜像设置了
`SAOPANEL_ROOT=/opt/saopanel`，配置层的 `data_dir` 被环境变量覆盖（config 的
env override 语义）。启动第二 agent 时 `env -u SAOPANEL_ROOT` 后：

- `/opt/agent2/etc/agent/agent.id` 与 `/opt/agent2/state/node.db` 独立生成
- `GET /api/nodes` = 2
- node2 `GET /api/nodes/{id}/v1/files?path=/opt/agent2/www` 200（不再 `outside_zones`）

`scripts/accept-p4-dual-node.sh` 已改为 `env -u SAOPANEL_ROOT saopanel-agent -config ...`，不再需要 `-data` workaround。两 agent 仍在同一容器/内核，文件系统隔离只证明各自根可访问，不证明主机隔离。

---

## 2026-12-05 `formal-latest` 复跑

镜像 `saopanel:formal-latest`（34c0237e5ef4），容器 `p4e-final-dual`：

```text
PASS node 33196ed26ca6f146 inventory/processes
PASS node 8268f998a1b8944a inventory/processes
PASS nodes=2
```

第二 agent 由 `env -u SAOPANEL_ROOT` 启动，`/opt/agent2/state/node.db` 与 agent.id 独立。仍在同一容器/内核，跨容器/主机未验证。

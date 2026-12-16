# P5d 双节点 E2E（同容器）

> 2026-12-06。`accept-p4-dual-node.sh` 不是 standalone：它假设 18082 已有 panel+built-in agent 容器。

## 运行

```text
docker run ... saopanel:formal-latest (18082)
BASE_URL=http://127.0.0.1:18082 CONTAINER=p4e-dual2 bash scripts/accept-p4-dual-node.sh
```

结果：

```text
PASS node 663317369530f600 inventory/processes
PASS node bda5b7410a7b0a93 inventory/processes
PASS nodes=2
```

## 覆盖

- panel 多节点注册表同时看到 built-in agent 与第二 agent。
- 每个节点的 `/api/nodes/{id}/inventory` 与 `/api/nodes/{id}/v1/processes` 都按 NodeID 路由。

## 限制

- 同容器/同内核，不是主机隔离。
- 不是跨主机 transport。

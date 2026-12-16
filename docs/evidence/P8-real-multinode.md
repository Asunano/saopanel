# P8 实机多 Docker 容器 / 多节点测试

> 2026-12-07，目标机 `23.94.128.9`（Debian 12, Docker 20.10.24）。
> 未在文档中记录 SSH 密码。

## 1. 拓扑

```text
p8mn-panel  (panel 容器, :8080 -> host :18082)
p8mn-a      (agent 容器, node_id=mn-a, nct tunnel)
p8mn-b      (agent 容器, node_id=mn-b, nct tunnel)
p8mn-net    (独立 bridge network)
```

镜像：`saopanel:multinode`，由当前 linux/amd64 `saopanel`/`saopanel-agent` + `busybox:1.36` 构建。

两个 agent 使用独立 data volume、独立 `agent.id`、独立 nct、独立 API 端口（容器命名空间内 7443）。

## 2. 结果

```text
POST /api/nodes/enroll mn-a -> 201
POST /api/nodes/enroll mn-b -> 201
GET  /api/nodes -> 2 online, api_transport=tunnel
```

独立读写：

```text
GET /api/nodes/mn-a/v1/files?path=/data/www -> 200
GET /api/nodes/mn-b/v1/files?path=/data/www -> 200
POST /api/nodes/mn-a/v1/files/upload ... node-a.txt -> 200 "hello-a"
POST /api/nodes/mn-b/v1/files/upload ... node-b.txt -> 200 "hello-b"
GET  /api/nodes/mn-a/v1/files/content node-a.txt -> 200 hello-a
GET  /api/nodes/mn-b/v1/files/content node-b.txt -> 200 hello-b
```

home 切换：

```text
PUT /api/nodes/home mn-a -> /api/v1/files 看到 node-a.txt
PUT /api/nodes/home mn-b -> /api/v1/files 看到 node-b.txt + big16.bin
```

节点离线/恢复：

```text
docker stop p8mn-b
GET /api/nodes/mn-b/v1/files -> 503 agent_api_unavailable
GET /api/nodes -> mn-b offline
docker start p8mn-b -> 读取恢复 200，mn-b online
```

独立 writer lease：

```text
mn-a lease holder=panel epoch=1
mn-b lease holder=panel epoch=1
POST /api/nodes/mn-b/writer-lease/force -> epoch 2
mn-a 仍 epoch 1，互不影响
```

经 mn-b tunnel 的 16 MiB 分片上传：

```text
init 201 / chunks 0..1 200 / complete 200
node sha256 dcf271abef782fc9031ed4cee447e6230287e5fb7028088b63f9cda5488152f3
expected same
```

## 3. 结论

- 两个独立 agent 容器可同时通过各自 nct tunnel 连接同一 panel。
- 节点级读写、home 路由、离线 503、恢复、独立 writer lease、分片上传均按节点隔离。
- 没有 loopback fallback；`api_transport=tunnel` 保持。
- 多节点场景没有出现跨节点串数据/串 lease。

## 4. 清理

- 删除 `p8mn-panel`、`p8mn-a`、`p8mn-b`、`p8mn-net`、`saopanel:multinode` 和测试 root。
- 生产 `saopanel 0.1.13`/`saopanel-agent` 仍 active，未替换。
- Docker 保留在测试机；未改生产 DB/config。

## 5. 未覆盖

- 两个独立 panel（relay host/direct overview）在本轮未重复；已有 `accept-p8-two-panel.sh`/`accept-p8-direct-overview.sh` 容器证据。
- 跨物理主机 WAN/NAT。
- agent 容器内 Docker（本测试的 agent 容器未挂载 docker.sock）。
- 真实浏览器 UI。

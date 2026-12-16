# 23.94.128.9 部署 P10 0.3.1-dev

> 2026-12-11。版本 `0.3.1-dev`，commit `9d4a759-dirty`。

## 内容

- P10 Docker 功能：守护进程 start/stop/restart、Compose pull/rebuild/restart/backup、私有仓库、批量 stats/卡片墙、线上镜像目录、网络/卷元数据、批量启停、创建网络/资源限额、镜像使用容器、UI 9 tabs。
- Docker UI 打磨：参考式总览 KPI/卡片墙、Compose 双栏、设置行式、DockerPageGate/DockerTabPanels。
- `docker.enabled: true`、`allow_all_containers: true`；生产 Docker socket 可管理。
- 迁移 `0052_docker_registries.sql`。

## 备份

```text
/root/deploy-p10-final-20261211-115920/
```

## 验证

```text
/healthz 200
version=0.3.1-dev
nodes_online=1
panel schema 0052_docker_registries.sql
docker_registries rows=1
saopanel active
saopanel-agent active
docker active
```

API Key 验证：

```text
/api/v1/docker/status -> 200 enabled=true available=true version=20.10.24
/api/v1/docker/host -> 200 installed/daemon/service_managed
/api/v1/containers?all=1 -> 200 containers=[]
/api/v1/docker/registries -> 403 session_required（交互式管理员设计）
```

## 注意

- 生产 Docker 当前无容器/镜像；页面只能显示空状态，真机容器流程未跑。
- 生产管理员密码未提供，未做浏览器登录/UI 点击验收。
- `/api/v1/docker/stats` 在无容器时返回 422，需带容器 ID；页面空状态不调用。
- `saopanel:formal-latest` 仍缺失。
- 工作区未提交，版本 dirty dev。

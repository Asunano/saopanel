# P8 实机 Docker 容器测试与一键安装

> 2026-12-07，目标机 `23.94.128.9`（Debian 12, x86_64, 2 vCPU / 1.9 GiB）。
> 未在文档中记录 SSH 密码。

## 1. 一键安装

测试 root 使用当前二进制，panel `127.0.0.1:18082`，agent `127.0.0.1:17443`。

接口：

```text
GET  /api/v1/docker/host          -> installed=false, package_manager=apt-get
POST /api/v1/docker/host/install  -> 202
{"confirm":"install"}
```

安装步骤：

```text
更新软件源                       done
安装 docker.io 与 apparmor        done
安装 compose 插件（可选）         skipped
启用并启动 docker 服务            done
```

结果：

```text
Docker version 20.10.24+dfsg1
docker info ServerVersion=20.10.24+dfsg1 Driver=overlay2
apparmor_parser /usr/sbin/apparmor_parser
docker.service active
```

## 2. 真实容器生命周期（经 panel BFF/agent）

```text
POST /api/v1/containers
{"image":"busybox:1.36","name":"p7p8-real2","cmd":["sh","-c","echo real-docker-ok2; sleep 120"]}
-> 201 started=true

GET /api/v1/containers/{id}/logs?tail=20
-> 200 "real-docker-ok2\n"

POST /api/v1/containers/{id}/stop
-> 200, elapsed 10.5s

GET /api/v1/containers?all=1
-> 200 state exited

DELETE /api/v1/containers/p7p8-real2?confirm=p7p8-real2
-> 200 removed=true
```

`docker ps -a` 最终为空。

## 3. 本次发现并修复的真实问题

1. 前端一键安装仍调用 legacy `/api/docker/install`；已改为
   `POST /api/v1/docker/host/install`。
2. BFF 没有挂载 v1 install 写路由，返回 405；已补 docker kind 的 POST 分支。
3. agent v1 install 只接受 wire token `"install"`，但内核 installer 要求
   `"安装 Docker"`，导致 422；已在边界转换。
4. Debian 安装 `docker.io` 不自动带 `apparmor`，容器启动报
   `docker-default profile could not be loaded`；apt 计划已改为
   `apt-get install -y docker.io apparmor`，并有回归测试。
5. BFF 对所有 Docker 写用 5s 默认预算，`stop` 在 Docker 10s grace 前返回 504；
   已按路由设置 25s（stop/restart）、65s（create）、95s（remove）、120s（install）。

修复后真实 `stop` 返回 200（10.5s），容器正常退出并可删除。

## 4. 环境状态

- 生产 `saopanel 0.1.13` 与 `saopanel-agent` 仍 active，未替换。
- Docker 已安装在该测试机并保持 active；这是本次唯一的系统级安装。
- 测试 root `/root/p7p8-docker`、测试容器/镜像、临时进程已删除。
- 生产备份保留：`/root/p7p8-backup-20261207-162702/`。
- 未改生产 DB/config；未重启生产 panel/agent。

## 5. 未覆盖

- 浏览器点击一键安装的真实 UI E2E（接口与源码契约已测）。
- Docker Compose 实机（`docker-compose-v2` 在 Debian 12 源中不可用，计划标为 optional/skipped）。
- 跨主机 Docker、mTLS/WSS、生产 systemd 升级。

## 6. 结论

当前实现已能在真实 Debian 主机上一键安装 Docker（含 apparmor），并通过 panel
API 创建、查看日志、停止、列出和删除真实容器。Docker 写超时与安装依赖问题已修复。

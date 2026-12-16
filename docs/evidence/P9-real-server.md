# P9 实机验证（23.94.128.9）

> 2026-12-08。目标机 Debian 12，生产 panel/agent 仍为 `0.1.14-dev`，未替换。
> 测试使用临时 root，验证后删除；未在文档记录 SSH 密码。

## 1. 测试进程

```text
/root/p9-real/bin/saopanel         P9 dev, 127.0.0.1:18084
/root/p9-real/bin/saopanel-agent   P9 dev, node 55f8088b6832d5c7
```

- 临时 panel：`SAOPANEL_ENTRANCE=off`
- agent 通过 loopback 连接，tunnel 1 次后 401（global token 预期）
- 生产 `saopanel 0.1.14-dev`、`saopanel-agent`、`docker` 保持 active

## 2. 全盘文件

经 P9 full-root agent：

```text
GET /api/v1/files/content?path=/etc/hostname
-> 200 "debian-server"

GET /api/v1/files/content?path=/opt/saopanel/state/secrets/auth.key
-> 200（opaque bytes，允许读取）

POST /api/v1/files/upload?path=/tmp/p9-real-file
-> 200
GET  /api/v1/files/content?path=/tmp/p9-real-file
-> 200 "p9-real-write"
```

目标机 `/tmp/p9-real-file` 实际存在，内容一致。

## 3. Docker 主机状态

```text
GET /api/v1/docker/host -> 200
installed=true
server_version=20.10.24+dfsg1
daemon_running=true
socket=/var/run/docker.sock
```

未执行 Docker Engine 卸载、未改 mirror、未重启 docker。

## 4. 本机/agent root shell

经 panel BFF 节点 terminal ticket + WebSocket：

```text
ticket: 200 (cwd=/tmp)
WS opened
shell prompt: root@debian-server:/tmp#
UID:0
```

PTY 实际以 root 运行，起始 cwd 为 `/tmp`；命令 `mkdir -p /tmp/p9-real-shell` 在目标机创建成功。

## 5. 外部 SSH

通过 P9 `/api/v1/ssh-targets` 添加：

```text
name=real-local
host=127.0.0.1 port=22 user=root auth_type=password
probe fingerprint=SHA256:VmRczRgrtSz3TbjgzQcUNXPyZq6DczkHeWrxldbjXNg
host-key confirmed
ticket 200 / WS 101
```

SSH shell 实际以 root 登录，`UID:0`；密码未出现在响应、日志或 URL。

## 6. 清理

- 删除 `/root/p9-real`、临时 `/tmp/p9-*`、SSH target 测试进程和本地隧道。
- 生产 systemd 服务仍 active；生产 DB/config 未改。
- 未 git add/commit，未构建正式镜像。

## 7. 覆盖边界

本轮是实机 P9 smoke：全盘文件、Docker engine 信息、agent root shell、外部 SSH。
未覆盖：

- 真实 MariaDB/PostgreSQL/Redis appstore 安装与管理
- Docker registry mirror 实际拉取、Engine 卸载
- AI 真实模型
- 浏览器多用户
- 生产 P9 部署/回滚

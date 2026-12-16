# 23.94.128.9 部署 Docker 稳定修复 0.2.1-dev

> 2026-12-10。目标机 Debian 12。版本 `0.2.1-dev`，commit `9d4a759-dirty`。

## 部署前

```text
saopanel 0.2.0-dev
panel schema 0049_ai_attachments.sql
node schema  0043_database_backup_scope.sql
```

备份：

```text
/root/deploy-docker-backup-20261210-082822/
  state/ etc/ bin/ VERSION
```

## 部署

- 替换 `/opt/saopanel/bin/saopanel`、`saopanel-agent`
- `VERSION=0.2.1-dev`
- 重启 panel/agent
- schema 不变：panel 0049，node 0043

## 验证

```text
GET external /healthz -> 200
version=0.2.1-dev
nodes_online=1
systemctl saopanel active
systemctl saopanel-agent active
systemctl docker active
```

Agent 直接验证：

```text
/v1/files/content?path=/etc/hostname -> 200 debian-server
/v1/docker/host -> 200 Docker 20.10.24 daemon=true
/v1/containers?all=1 -> 200 containers=[]
/v1/database/programs -> 200 items=[]
/v1/takeover/runtimes -> 404
```

外部入口：

```text
http://23.94.128.9:29872/healthz 200
http://23.94.128.9:29872/ga9CA6FidM/ 200
```

## Docker 修复包含

- v1 Docker enabled/allowlist/read admin 门禁
- 容器 terminal ticket allowlist + socket 时二次校验
- Compose save-only/apply、超时、策略
- 日志最新 512KiB、SSE heartbeat、since 重连、follow/timestamps
- 镜像/网络/卷分页、批量 prune
- 空白容器名自动生成
- 端口冲突 409 + daemon 原文
- Docker 卸载 keep_data 默认 true
- inspect env 脱敏
- 镜像 save/remove/prune 预算
- 网络缓存、UI 镜像源竞态/批量清理/拉取重试/Compose 保护

## 未做

- 生产管理员登录/浏览器 UI 验收（密码未提供）
- 生产真实 Docker 容器/镜像/Compose 流程（当前无镜像/容器）
- Docker mirror 实际拉取、Engine 卸载
- 真实数据库引擎/Redis/AI provider
- 正式镜像 `saopanel:formal-latest` 仍缺失

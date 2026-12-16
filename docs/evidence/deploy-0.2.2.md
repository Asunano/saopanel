# 23.94.128.9 部署 0.2.2-dev

> 2026-12-10。版本 `0.2.2-dev`，commit `9d4a759-dirty`。

## 内容

- Docker 稳定修复 + 日志 follow/heartbeat/since + Docker allowlist/policy
- 账户 API Key 在 entrance gate 下的 `/api`/`/mcp` 放行
- 版本 `0.2.2-dev`

## 备份

```text
/root/deploy-apikey-backup-20261210-132227/
```

## 验证

```text
/healthz 200, version=0.2.2-dev, nodes_online=1
saopanel active, saopanel-agent active, docker active
panel schema 0049_ai_attachments.sql
node schema  0043_database_backup_scope.sql
```

API Key 实测见 `apikey-gate-test.md`。

## 未做

- 生产管理员密码登录/浏览器 UI
- 真实 Docker 容器/镜像/Compose 生产流程
- Docker mirror 拉取/Engine 卸载
- 真实 DB/Redis/AI provider
- 正式镜像 `saopanel:formal-latest`

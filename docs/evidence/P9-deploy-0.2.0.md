# 23.94.128.9 部署 P9 0.2.0-dev

> 2026-12-08。目标机 Debian 12。部署版本 `0.2.0-dev`，commit `9d4a759-dirty`
> （工作区未提交，二进制明确标记 dirty）。

## 1. 部署前

```text
saopanel        0.1.14-dev
saopanel-agent  0.1.14-dev
panel schema    0047_panel_locks.sql
```

备份：

```text
/root/deploy-p9-backup-20261208-075939/
  state/   saopanel.db、node.db、secrets、backups
  etc/     panel.yaml、agent/
  bin/     0.1.14-dev binaries
  VERSION
  saopanel.service
  saopanel-agent.service
```

## 2. 部署

```text
systemctl stop saopanel-agent saopanel
install 0.2.0-dev binaries to /opt/saopanel/bin
install P9 systemd units
VERSION=0.2.0-dev
systemctl daemon-reload
systemctl start saopanel
systemctl start saopanel-agent
```

P9 agent unit no longer has `ProtectSystem=strict`/`ReadWritePaths` and no longer
has MemoryMax/TasksMax ceilings, so the administrator root shell and full-root
file API can use host resources. Panel unit remains sandboxed (`ProtectSystem=strict`,
`User=saopanel`, memory/tasks ceilings).

## 3. 验证

```text
GET external /healthz -> 200
version=0.2.0-dev
commit=9d4a759-dirty
nodes_online=1
panel schema=0049_ai_attachments.sql
node schema=0043_database_backup_scope.sql
systemctl: saopanel active, saopanel-agent active, docker active
```

Agent full-root (static token, direct agent API):

```text
GET /v1/files/content?path=/etc/hostname -> 200 debian-server
GET /v1/files/content?path=/opt/saopanel/state/secrets/auth.key -> 200
GET /v1/docker/host -> 200 Docker 20.10.24, daemon_running=true
GET /v1/database/programs -> 200 items=[] (no appstore DB installed yet)
GET /v1/takeover/runtimes -> 404
```

Panel takeover:

```text
GET /takeover -> 404
```

外部入口：

```text
http://23.94.128.9:29872/healthz -> 200
http://23.94.128.9:29872/ga9CA6FidM/ -> 200 登录入口
```

未用管理员密码登录验证 UI/API；管理员账号、session、站点/数据库数据均保留。

## 4. 回滚

```text
systemctl stop saopanel-agent saopanel
cp -a /root/deploy-p9-backup-20261208-075939/bin/* /opt/saopanel/bin/
cp -a /root/deploy-p9-backup-20261208-075939/state /opt/saopanel/state
cp -a /root/deploy-p9-backup-20261208-075939/etc /opt/saopanel/etc
cp /root/deploy-p9-backup-20261208-075939/VERSION /opt/saopanel/VERSION
cp /root/deploy-p9-backup-20261208-075939/saopanel.service /etc/systemd/system/
cp /root/deploy-p9-backup-20261208-075939/saopanel-agent.service /etc/systemd/system/
systemctl daemon-reload
systemctl start saopanel saopanel-agent
```

回滚到 0.1.14 必须同时恢复旧 DB（新库已 0049/0043，旧二进制不兼容）。

## 5. 当前状态

```text
saopanel       0.2.0-dev (9d4a759-dirty)
saopanel-agent 0.2.0-dev (9d4a759-dirty)
panel schema   0049_ai_attachments.sql
node schema    0043_database_backup_scope.sql
systemd        active
node           34a8aa875582aa1f online
Docker         20.10.24 active
```

## 6. 未覆盖

- 生产管理员密码登录/UI 浏览器验收
- 真实 appstore 数据库安装后的 program card 管理
- Docker mirror 实际拉取/Engine 卸载
- 外部 SSH 生产目标
- AI 真实模型
- 生产管理员登录/浏览器 UI
- 多用户 viewer/operator 权限矩阵

完整缺口清单：`docs/evidence/P9-gap-audit.md`。

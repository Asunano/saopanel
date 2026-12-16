# 23.94.128.9 部署 0.1.14-dev 记录

> 2026-12-07。目标机 Debian 12；部署版本 `0.1.14-dev`，commit `9d4a759-dirty`
> （工作区未提交，二进制明确标记 dirty）。

## 1. 部署前

```text
saopanel        0.1.13
saopanel-agent  0.1.13
saopanel.db     schema 0040_ai_channels.sql
```

备份目录：

```text
/root/deploy-backup-20261207-215257/
  state/   (saopanel.db, node.db, secrets, backups)
  etc/     (panel.yaml, agent/)
  bin/     (0.1.13 binaries)
  VERSION
```

systemd unit 备份：`/root/saopanel.service.pre-0.1.14`。

## 2. 部署

```text
systemctl stop saopanel-agent saopanel
install -m0755 saopanel       /opt/saopanel/bin/saopanel
install -m0755 saopanel-agent /opt/saopanel/bin/saopanel-agent
VERSION=0.1.14-dev
systemctl start saopanel
systemctl start saopanel-agent
```

部署后：

```text
healthz         200
version         0.1.14-dev
commit          9d4a759-dirty
migrations      0047_panel_locks.sql
nodes_online    1
node            34a8aa875582aa1f, active, api_transport=loopback
home            panel_settings=34a8aa875582aa1f
```

P7 迁移按设计删除旧 panel 业务表（`sp_sites`、`sp_database_*`、`jobs` 等）；
原始库已完整备份。`users`、`sessions`、`panel_client_keys`、`audit_logs` 保留。

## 3. systemd 调整

新 panel 需要在 `etc/agent/` 生成 `panel_ed25519.pub` 供 agent 校验审批；
原 unit `ProtectSystem=strict` 下 `/opt/saopanel/etc/agent` 只读，启动时报：

```text
panel approval key unavailable ... read-only file system
```

已在 `saopanel.service` 增加：

```ini
ReadWritePaths=-/opt/saopanel/etc/agent
```

并 `daemon-reload`/重启。该目录仍仅 root:saopanel 可写（0770 sticky），
panel 只写审批公钥/私钥；agent token 仍 0600 root。

## 4. 验证

```text
GET /ga9CA6FidM/           200（登录入口 HTML）
GET /healthz               200
systemctl is-active        saopanel active, saopanel-agent active
nodes table                node 34a8... active
panel_settings home        34a8...
agent log                  link up, api token created, panel approval key loaded
```

未用管理员密码登录验证 UI/API；生产管理员账号/session 保留，用户可继续用原密码登录。
旧版 `/opt/saopanel/etc/agent/token` 保留；新 agent 已生成 `api.token` 和
`panel_ed25519.pub`。

## 5. 回滚

```text
systemctl stop saopanel-agent saopanel
cp -a /root/deploy-backup-20261207-215257/bin/* /opt/saopanel/bin/
cp -a /root/deploy-backup-20261207-215257/state /opt/saopanel/state
cp -a /root/deploy-backup-20261207-215257/etc /opt/saopanel/etc
cp /root/deploy-backup-20261207-215257/VERSION /opt/saopanel/VERSION
cp /root/saopanel.service.pre-0.1.14 /etc/systemd/system/saopanel.service
systemctl daemon-reload
systemctl start saopanel saopanel-agent
```

注意：回滚到 0.1.13 需要恢复旧 DB（新库已 0047，旧二进制不兼容）。

## 6. 当前状态

```text
saopanel       0.1.14-dev (9d4a759-dirty)
saopanel-agent 0.1.14-dev (9d4a759-dirty)
systemd        active
node           34a8aa875582aa1f online
Docker         installed (20.10.24) active
```

## 7. 注意

- 生产旧业务表已按 P7 设计删除；需要旧站点/数据库元数据只能从备份恢复。
- 当前二进制来自未提交工作区，版本带 `-dirty`；正式发布应先提交并重建。
- 未验证管理员登录后的 API/UI（密码未提供）。
- 未做真实浏览器登录、mTLS/WSS 生产切换。

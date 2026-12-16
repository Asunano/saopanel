# Docker UI 跟随全局主题部署

> 2026-12-11。生产 `23.94.128.9`，版本 `0.3.3-dev`。

## 改动

P10 Docker 参考式绿色强调恢复为全局主题：

- Docker tab active：移除 `accent="success"`，使用默认 primary
- 容器卡 CPU/内存进度条、数值、监控图标：`--primary-6`
- 容器端口 pill：primary 边框/底色/文字
- Compose 选中行：primary
- 总览卡片 hover/图标水印：primary
- Compose 模板 hover：primary

保留语义绿色：

- 运行中/健康/完成/已验证 StatusTag / UiTag
- daemon 可用 pulse
- toast.success / UiAlert success
- danger/warning 不变

## 验证

```text
go test ./... -count=1        PASS
lintarch                      0 violations
web typecheck/lint/build      PASS
web tests                     353/353 PASS
```

生产：

```text
/healthz 200
version=0.3.3-dev
nodes_online=1
saopanel active
saopanel-agent active
docker active
```

备份：

```text
/root/deploy-accent-backup-20261211-144237/
```

## 注意

- 未用管理员密码+2FA 做浏览器截图验收；版本/构建已部署。
- 工作区未提交，版本 dirty dev。

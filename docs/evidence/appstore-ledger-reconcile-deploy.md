# 应用商店 Nginx 状态与站点状态同步

> 2026-12-11。生产 `23.94.128.9`，版本 `0.3.4-dev`。

## 现象

- `/site` 显示 nginx 就绪
- `/appstore` 显示 Nginx 未安装
- 原因：`/opt/saopanel/apps/nginx/current` 与 `saopanel-nginx` 服务存在，但
  `sp_appstore_installed` 没有记录（历史/手工安装未写 ledger）

## 修复

Agent 启动时执行一次 installed-app reconciliation：

- 扫描 `share/manifests`
- 检查 `<root>/apps/<id>/current`
- 无 ledger 行时插入：
  - id、version/build（从版本目录，回退 manifest）
  - resolved version_dir
  - first service unit
  - capabilities
  - `running/stopped` 按 unit
  - message `reconciled from installed directory`
- 缺 current/断链不插入
- 已有 `not_installed` 且 current 存在时修复
- 不改已有正常行，幂等

## 生产结果

```text
sp_appstore_installed:
[('nginx','1.31.9','sao-r6','running','saopanel-nginx',
  '/opt/saopanel/apps/nginx/1.31.9-sao-r6')]

GET /v1/apps -> 200
items[0]:
  id=nginx
  app_version=1.31.9
  build=sao-r6
  state=running
  unit=saopanel-nginx
  message=reconciled from installed directory
```

因此应用商店应显示 Nginx 已安装，与站点 nginx 就绪一致。

## 部署

```text
saopanel       0.3.4-dev
saopanel-agent 0.3.4-dev
commit         9d4a759-dirty
```

备份：

```text
/root/deploy-reconcile-backup-20261211-150718/
```

## 验证

```text
go test ./... -count=1        PASS
lintarch                      0 violations
web typecheck/lint/build      PASS
web tests                     PASS
saopanel-nginx active
```

## 注意

- 只对 `/apps/<id>/current` 真实存在且 manifest 可读的应用做 reconciliation；
  其他应用仍显示未安装。
- 未用管理员密码+2FA 做浏览器截图验收；刷新应用商店页面即可看到已安装 Nginx。

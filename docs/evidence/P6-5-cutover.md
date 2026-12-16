# P6 cutover smoke

> 2026-12-06。验证 panel 旧域 module 默认退役，而 agent v1 仍可用。

## 脚本

`scripts/accept-p6-cutover.sh`：一个 panel+agent 容器，setup/login 后检查。

## 结果

```text
PASS old /api/file/roots -> 410 /api/v1/files
PASS old /api/database/servers -> 410 /api/v1/database
PASS old /api/cron/tasks -> 410 /api/v1/cron/tasks
PASS v1 /api/v1/files?path=/opt/saopanel/www -> 200
PASS v1 /api/v1/database/servers -> 200
PASS v1 /api/v1/cron/tasks -> 200
PASS panel job create retired
PASS sqlite register retired (module gone)
P6 CUTOVER PASS (8 checks)
```

镜像：当前树编译的运行时镜像 `saopanel:p6-cutover`（临时，已删除）。

## 说明

- SQLite 注册现在被 `/api/database` 的整体 410 拦住；`database_sqlite_retired`
  只在 panel 模式 module 仍挂载时可达。
- 未覆盖 site/appstore 旧路径（已有各自 source 测试和 E2E）。

## 口径

P6 未完成；本文件只证明本轮 cutover。

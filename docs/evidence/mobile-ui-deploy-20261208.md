# 23.94.128.9 部署 0.2.0-dev（移动端 UI 优化）

> 2026-12-08。目标机 Debian 12，1C1G，systemd。源码为工作区 `9d4a759-dirty`
> （含未提交的 API 重构与本次移动端修复）。SSH root 凭据由操作者提供，本文不记录密码。

## 1. 部署结果

```text
saopanel        0.2.0-dev (commit 9d4a759-dirty, built 2026-12-08T17:18:13Z, linux/amd64)
saopanel-agent  0.2.0-dev (commit 9d4a759-dirty, built 2026-12-08T17:18:13Z, linux/amd64)
/opt/saopanel/VERSION = 0.2.0-dev
```

```text
GET /healthz                              200 ok
GET /api/health                           200 ok, nodes_online=1, db=ok
GET /ga9CA6FidM/                          200（入口登录页）
systemctl is-active saopanel              active
systemctl is-active saopanel-agent        active
systemctl is-active docker                active
```

systemd unit 与仓库 `deploy/systemd/` 逐文件 sha256 一致，本次未替换 unit，只替换二进制。

## 2. 备份

```text
/root/deploy-backup-20261209-012004/
  bin/      0.2.0-dev binaries (build 17:14:01)
  state/    saopanel.db、node.db、secrets、backups
  etc/      panel.yaml、agent/
  systemd/  saopanel.service、saopanel-agent.service
  VERSION
```

本次会话内共部署十一次（05:03、05:14、05:22、05:27、06:06、06:11、11:22、12:17、12:40、17:14、17:18 的 build 迭代），每次都在替换前
`systemctl stop` 并完整备份到 `/root/deploy-backup-<timestamp>/`；只保留最后一次的备份路径
作为回滚点，早期备份同样保留在同一目录下。

## 3. 部署步骤

```text
1. 本地：pnpm build（web/dist，含移动端修复）→ make build（嵌入 dist 的 release 二进制）
2. 上传：/tmp/saopanel.new、/tmp/saopanel-agent.new，远端 sha256 与本地一致
3. 远端：systemctl stop saopanel-agent saopanel
        cp -a 现有 bin/state/etc/systemd/VERSION 到备份目录
        install -m0755 新二进制 → /opt/saopanel/bin
        VERSION=0.2.0-dev
        systemctl start saopanel（轮询 /healthz，失败自动回滚）
        systemctl start saopanel-agent
4. 验证：版本、healthz、入口、systemctl、nodes_online
```

## 4. 本次部署包含的移动端改动

- 文件页：节点行、工具栏（5 行 → 3 行 + 可横滑操作条）、表格窄屏列（名称+时间）、
  树高上限、状态栏换行、点击名称打开、隐藏项开关回到操作条。
- 终端：风险条手机端压成一行（短警告），长说明保留在 `title`。
- 全局：`PageShell`/`AuthLayout`/`UiModal`/`ShellDrawer`/`ChatDrawer`/终端抽屉
  补 `env(safe-area-inset-bottom)`；≤720 表单控件 16px 防 iOS 缩放。
- 图表：`MetricChart` 轻点固定读数，再次轻点取消（不再在手机上隐藏 tooltip）。
- 表格：新增 `composables/useNarrow.ts`；settings 用户/密钥、security 端口、logs 审计、
  monitor 规则/事件、回收站、cron 历史均改为窄屏列集（database 两组原本已有）。
- 顶栏：≤480 收紧间距并移走「检查更新」图标（设置→更新仍在）。
- AI：composer 聚焦后 `scrollIntoView` 兜底 iOS 键盘遮挡；附件按钮移入右侧组，手机上只留图标。
- 文件页：目录树 ≤720 隐藏；节点/视图下拉包 wrapper（Arco Select 的 class 不落根节点，之前的宽度/隐藏规则失效）。
- 终端：三个目标下拉包 wrapper，宽度恢复。
- 文件页顶部压缩：手机隐藏页面级节点行（顶栏 NodeChip 同一入口），工具栏改 grid（导航+面包屑一行、搜索一行、操作条一行）。
- 文件级操作下沉到行：每行最右「⋯」打开同一套菜单（手机为底部 sheet）；工具栏只在多选（>1）时显示「批量操作」，单项不再出现重复条。
- `UiSelect` 包 wrapper：全站下拉的宽度/隐藏 class 开始生效（dashboard/monitor/logs/docker/settings 等）。
- dashboard 手机端 KPI 从 1 列改 2 列；安全二级 Tab 在 ≤1100 统一横滚。

## 5. 回滚

```text
systemctl stop saopanel-agent saopanel
cp -a /root/deploy-backup-20261209-012004/bin/*        /opt/saopanel/bin/
cp -a /root/deploy-backup-20261209-012004/state        /opt/saopanel/state
cp -a /root/deploy-backup-20261209-012004/etc          /opt/saopanel/etc
cp     /root/deploy-backup-20261209-012004/VERSION     /opt/saopanel/VERSION
systemctl start saopanel saopanel-agent
```

本次没有 schema 变更（panel 0049 / node 0043 与部署前一致），旧二进制可直接回滚。

## 6. 未覆盖

- 管理员账号登录后的 UI 浏览器验收（操作者未提供管理员密码；入口页 200 已验）。
- 真机 iOS/Android 键盘、安全区、点击精度；`visualViewport` 未接入。
- 文件页「视图」切换在手机端仍隐藏（详情列已被裁成名称+时间）。

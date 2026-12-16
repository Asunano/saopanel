# 23.94.128.9 部署：首页单节点实时化

> 2026-12-10。目标机 Debian 12。源码工作区 `9d4a759-dirty`。
> 记录 2026-12-10 首页多批改动；监控/设置清理仍是下一批（见 `docs/design/ops-pages-layout-review.md`）。

## 1. 变更

- 首页改为**单节点实时**：
  - 节点身份一行：hostname / OS-arch / agent / 运行时长 / 在线状态；每 5 秒刷新。
  - 4 个实时指标：CPU、内存、根盘、负载（保留 `DashboardResourceCards`）；
  - 网络 / 磁盘 IO 合并为 `NetworkDiskDetails` 一张卡，默认网络、可切换磁盘；
  - 右侧 `DashboardApps` 改为只读“已安装软件”（4 个应用 + 运行/停止/异常计数 + 应用商店入口），删除首页启停按钮。
- 删除首页的“当前告警”/最近事件（`DashboardInsight` 不再挂载）。
- 删除首页的资产概览（`AssetOverview`）、节点与接入 Tab（`DashboardNodes` 与 5 张节点设置卡）、多节点徽标/状态。
- `DashboardView` 不再使用 `UiPageTabs`、`route.query.tab`、`DashboardStatus`。
- 顶栏 `NodeChip` 改为**静态当前节点标签**，移除节点下拉/弹窗；多节点选择留到专属页面。
- 首页页头改为可见标题行（概览 + 说明 + 更新于/刷新），不再渲染空的 `page-header`。
- 网络默认 **全部网卡（汇总）**，不再默认第一块网卡（如 docker0）；磁盘默认全部磁盘汇总（单选，不再多选标签）。
- 网络/磁盘统一为 **4 个速率卡片**：
  - 网络：上行 / 下行 / 总发送 / 总接收；
  - 磁盘：读取 / 写入 / IOPS / await。
- 删除磁盘明细列表，网络/磁盘两种形态结构一致；卡片设置 `min-height: size-420`，切换不再改变高度。
- 页面、顶栏、侧栏、内容区全部改为白色背景，卡片用边框 + 阴影区分。
- 阴影 token 改为两层轻阴影：
  - card: `0 1px 2px rgba(16,24,40,.04), 0 1px 3px rgba(16,24,40,.06)`
  - card-hover: `0 6px 18px rgba(16,24,40,.08), 0 1px 3px rgba(16,24,40,.05)`
  - 参考 Tailwind `shadow-sm` 与 Ant Design Card 的轻量多层阴影思路。
- 触发的结构测试已同步：
  - `scripts/ui-shell.test.mjs` 的 dashboard 断言改为单节点实时；
  - `node-context.test.mjs`、`node-entry-mode.test.mjs`、`node-writer-lease.test.mjs` 改为断言首页不再挂载 `DashboardNodes`。

## 2. 部署结果

```text
saopanel        0.2.0-dev (commit 9d4a759-dirty, built 2026-12-10T15:24:20Z, linux/amd64)
saopanel-agent  0.2.0-dev (commit 9d4a759-dirty, built 2026-12-10T15:24:20Z, linux/amd64)
备份            /root/deploy-backup-20261210-232611
healthz         200 ok，nodes_online=1，db=ok
systemctl       saopanel active / saopanel-agent active
```

部署步骤与 HOST 备份同前：停服务 → `cp -a` bin/state/etc/systemd/VERSION 到备份目录 → 安装新二进制 → 启面板并轮询 healthz（失败自动回滚）→ 启 agent。

## 3. 验证

```text
node scripts/lint-web.mjs       → 0 violation
node --test scripts/*.test.mjs  → 336/336 pass（NodeChip 测试改为静态单节点断言）
pnpm typecheck                  → 通过
pnpm build                      → 成功（dist 已嵌入二进制）
```

## 4. 回滚

```text
systemctl stop saopanel-agent saopanel
cp -a /root/deploy-backup-20261210-232611/bin/*     /opt/saopanel/bin/
cp -a /root/deploy-backup-20261210-232611/state     /opt/saopanel/state
cp -a /root/deploy-backup-20261210-232611/etc       /opt/saopanel/etc
cp     /root/deploy-backup-20261210-232611/VERSION  /opt/saopanel/VERSION
systemctl start saopanel saopanel-agent
```

## 5. 第二批视觉/动效（2026-12-10 22:17）

- 阴影再调淡：`card` = `0 1px 2px rgba(16,24,40,.04), 0 1px 3px rgba(16,24,40,.06)`；hover = `0 6px 18px rgba(16,24,40,.08), 0 1px 3px rgba(16,24,40,.05)`。
- 网络/磁盘卡重排：流量/磁盘 Tab 与范围选择同一行；4 个速率卡；固定 `min-height`；切换时速率块淡入上移、折线淡入。
- MetricChart 使用整体淡入，不再用 `stroke-dashoffset` 绘制（避免折线出现半截）；`prefers-reduced-motion` 下关闭。
- 页面路由切换淡入/上移；`UiPageTabs` 面板切换淡入；侧边栏导航项/激活指示条增加过渡。
- AI 对话首次加载增加骨架屏；其他 AI Tab 已有骨架屏。
- 删除页面顶部多余刷新：Redis、Docker（保留访问设置）、系统、应用商店（保留刷新签名索引）、安全（保留时间提示）、监控。
- 已部署：`2026-12-10T14:15:10Z`，备份 `/root/deploy-backup-20261210-232611`；lint 0 / 336 tests / typecheck / build 通过。

## 6. 第三批：骨架屏 / 30 秒实时窗口（2026-12-10 22:44）

- 页面切换骨架屏改为 **router.beforeEach 即开始**（`useRouteSkeleton`），覆盖 lazy chunk 解析期；至少保持 220ms，同一路径 query 变化不触发。
- AI 审批弹窗：`run` 抛异常时清理 `sentDecisions` 并回滚审批，弹窗不再因重复决策而卡死；弹窗允许右上角关闭（等同拒绝）。
- 折线动画从 dash 绘制改为整体淡入，解决截图中的“半截线”问题。
- 首页移除所有“实时 · 10s 刷新”文案；刷新间隔改为 5 秒。
- 网络/磁盘曲线按**真实 30 秒时间窗**保留（不是固定点数），轴标签在短窗口下显示秒。
- 已部署：`2026-12-10T14:42:13Z`，备份 `/root/deploy-backup-20261210-232611`；lint 0 / 340 tests / typecheck / build 通过。

## 7. 未覆盖 / 下一批

- 监控页仍是“概览+历史+告警”：需按单节点历史化，删除当前快照/节点选择/告警 KPI；告警历史保留。
- 设置页仍有面板健康/右栏状态/最近操作；需按“仅配置”清理。
- 未用管理员登录做浏览器验收；只验证 healthz/版本/服务状态。

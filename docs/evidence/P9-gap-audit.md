# P9 部署后欠缺项审计

> 2026-12-08，审计对象：`23.94.128.9` 当前生产 + 工作区 `9d4a759`。
> 结论：P9 功能代码和本地验收已完成，但**不是正式发布**；以下按优先级列出缺口。

## 1. 发布/仓库缺口（阻塞正式发布）

1. **工作区未提交**：约 1610 条未提交路径，HEAD 仍 `9d4a759`。
2. **版本是 dirty dev**：生产 `0.2.0-dev (commit 9d4a759-dirty)`；不是干净 HEAD/release。
3. **`web/dist` 未提交**：P9 页面已构建但仍在工作树。
4. **无正式镜像**：`saopanel:formal-latest` 不存在；生产直接部署二进制。
5. **无 tag/release notes**：没有可回滚的正式制品清单。

## 2. 生产 UI/权限验收缺口

1. 未使用生产管理员密码登录，未走浏览器验收：
   - 文件资源管理器全盘 UI
   - 终端目标切换/外部 SSH
   - 数据库 program cards/密码 reveal
   - Docker 设置页 mirror/uninstall
   - AI 附件/技能
2. 未做 viewer/operator 生产登录与 403 验证；H-1/M-1/M-6 只有 Go/HTTP 测试。
3. 未做生产入口 2FA/会话/退出验证（未登录）。
4. 未验证生产 `modules=7` 页面/导航与旧数据兼容后的实际 UI。

## 3. 真实引擎 E2E 缺口

### 数据库

- 生产 `sp_appstore_installed=[]`、`sp_database_servers=[]`、`sp_databases=[]`；
  没有安装任何应用商店数据库。
- `GET /v1/database/programs` 返回 `items=[]`；program card 未真实出现。
- 未验证应用商店安装 MariaDB/PostgreSQL → 自动登记 server/DSN → 库/用户/密码/root reset。
- 未验证真实 `mysqldump`/`pg_dumpall` 导出、导入、恢复。
- 未验证 `database_backup` cron 实际调度与保留策略。
- 未验证卸载 `keep_data=false` 对真实数据目录/安全边界。

### Redis

- 生产未安装 Redis；只读 key 浏览器未对真实 Redis 验证。
- 生产没有可验证的 keyspace/key 值。

### Docker

- 生产 Docker 20.10.24/daemon active，但当前无容器/镜像。
- 未验证 registry mirror 实际拉取。
- 未验证 Engine 卸载（破坏性，未执行）。
- 未验证容器创建/删除/日志/卷清理的真实 UI 流程。

## 4. 终端 / SSH 缺口

- 生产 `ssh_targets` 为空；未配置真实外部 SSH 目标。
- 临时环境已验证本机/节点 root shell 与外部 SSH（`P9-real-server.md`），但生产未做。
- 未验证生产终端 `?path` 与文件管理器 cwd 联动、审计 open/close、多标签/重连浏览器行为。

## 5. AI 缺口

- 生产未配置真实模型 provider/key；`site.build` 只用 fake model 验证。
- 未验证真实模型 tool-call 建站、容器拉取/更新、附件上传/多轮上下文。
- 未验证 AI 附件在真实会话中的 UI、TTL、删除级联、跨节点冲突。
- 未验证禁用技能对真实 MCP/AI 客户端的影响。

## 6. 安全/运维缺口

- 生产管理员登录/2FA 未验证。
- 未做 viewer/operator 多用户生产权限矩阵。
- 未做生产审计落盘检查（文件敏感读、密码 reveal、终端 open/close、Docker/DB/SSH）。
- 未做真实服务器备份/恢复/回滚演练。
- 未做生产 P9 → 旧版回滚演练（备份路径已有：`/root/deploy-p9-backup-20261208-075939`）。
- 未做长期运行/内存/大文件/并发 soak。
- 未检查生产防火墙、入口路径、TLS、Docker socket 暴露面。
- 面板仍是 HTTP（29872）+ 入口路径；没有面板 HTTPS 生产配置。

## 7. 已解决/不需重复

- P9-1 接管全删（404 已验证）。
- P9-5 全盘文件策略与 UI（代码/验收；生产 agent 已验证 `/etc/hostname`、`state/secrets` 读和 `/tmp` 写）。
- P9-4 终端/外部 SSH（临时实机已验证；生产未配置目标）。
- P9-2 数据库/Redis 代码/测试（真实引擎未验）。
- P9-3 Docker mirror/uninstall 代码/测试（真实未验）。
- P9-6 AI 附件/技能代码/假模型（真实 provider 未验）。
- H-1/M-1/M-2/M-3/M-4/M-5/M-6 已修复；L-1/L-2/L-3 已修，L-4 只剩未提交状态。

## 8. 建议下一步顺序

1. **提交/清理工作区**，构建 `saopanel:formal-latest`，打 tag。
2. **登录生产 UI**，做管理员/operator/viewer 权限矩阵与文件/终端/数据库/Docker 页面走查。
3. 在生产安装 MariaDB/PostgreSQL（应用商店），验证 program card/密码/root/备份/导出/导入/卸载。
4. 在生产安装 Redis，验证只读 key 浏览器。
5. 配置一个测试外部 SSH target，验证生产 SSH 终端/审计/host key。
6. 配置真实 AI provider，跑“帮我建站”和附件。
7. Docker mirror 实际拉取、容器生命周期；Engine 卸载只在快照/回滚演练中做。
8. 做生产备份/恢复/P9→旧版回滚演练，并检查防火墙/TLS/2FA。

# WP1：单机服务/进程与监控历史

## 范围

- 宿主机 systemd 服务列表与生命周期操作。
- 直接读取 `/proc` 的进程列表与受控终止。
- 60 秒持久化主机指标、1h/24h/7d 历史查询。
- 阈值告警规则、事件、webhook 通知渠道。

## 安全边界

- 面板只发送封闭动作和经过校验的 unit/PID；agent 不接收 shell 行、argv 或任意 systemctl 参数。
- unit 只接受标准 `.service` 名称；拒绝前后空白、路径和 shell 元字符。
- `ssh/sshd/dbus/network/NetworkManager/systemd-*` 的 stop/disable 被拒绝。
- 面板自身 unit（`saopanel*`）的任何动作必须输入完整 unit 名确认。
- 进程结束必须输入目标 PID；PID 1、agent 自身、面板/agent 进程和内核线程被拒绝。
- 进程列表不返回环境变量、打开文件或凭据；上限 500，按 RSS/CPU/PID 排序。
- 所有 `/api/system/*`、`/api/monitor/*` 路由都是管理员专用。
- webhook 仅接受 HTTPS，HTTP 只接受 loopback；重定向同样复核 URL。

## Agent 固定工具

| 工具 | 风险 | 作用 |
|---|---|---|
| `system.services` | read | systemd 服务列表、状态/启用过滤、上限 |
| `system.service` | write | start/stop/restart/reload/enable/disable |
| `system.processes` | read | `/proc` 投影，150ms 二次采样算 CPU% |
| `system.process_kill` | destructive | SIGTERM，confirm 必须等于 PID |

## HTTP

- `GET /api/system/services?state=&query=&limit=`
- `POST /api/system/services/{unit}/{action}`，body 可带 `{"confirm":"..."}`。
- `GET /api/system/processes?sort=rss|cpu|pid&query=&limit=`
- `DELETE /api/system/processes/{pid}?confirm={pid}`
- `GET /api/monitor/overview`
- `GET /api/monitor/history?node=&range=1h|24h|7d&step=auto`
- `GET|POST /api/monitor/alerts/rules`，`PUT|DELETE /api/monitor/alerts/rules/{id}`
- `GET /api/monitor/alerts/events`，`POST .../{id}/ack|close`
- `GET|POST /api/monitor/alerts/channels`，`PUT|DELETE .../{id}`，`POST .../{id}/test`

## 持久化

`0034_metrics_alerts.sql` 新增：

- `sp_metrics_samples`：按 `(node_id, ts)` 幂等写入，保留 7 天。
- `sp_alert_rules`：metric/operator/threshold/duration/severity/channel_ids。
- `sp_alert_events`：每个 rule/node 同时最多一条 firing/acknowledged 事件。
- `sp_notification_channels`：v1 只实现 webhook。

## AI 工具

- `system.info`（保留）
- `system.services`
- `system.service`
- `system.processes`
- `system.process_kill`
- `monitor.history`
- `monitor.alerts.list`
- `monitor.alert_create`
- `monitor.alert_delete`
- `monitor.alert_ack`

写/破坏性工具由 invoke 的审批门负责，模块再检查显式非 admin 角色。

## 未验证

- 真实 systemd 主机上的 stop/restart 冒烟。
- 真实 Docker 容器中 `systemd_unavailable` 的浏览器提示。
- 真实 webhook 端点（HTTPS 证书、超时、重定向）。
- Linux 下 24h 采样/告警浸泡。

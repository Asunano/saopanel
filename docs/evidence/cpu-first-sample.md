# 首页 CPU 首次取样修复

> 2026-12-10。生产 `23.94.128.9`，版本 `0.2.4-dev`。

## 问题

浏览器刷新首页时，CPU 卡片显示“等待取样/预热中”：
- `/proc/stat` 首份快照没有 delta，旧 collector 返回 `warming_up`
- Dashboard 先等 `/api/nodes` 再串行请求 inventory
- 刷新时没有保留上一次有效 CPU

## 修复

Agent：
- 首次 Snapshot 执行 500ms startup prime，立即得到短窗口 CPU
- 首帧 `estimated=true`，不伪装成 5s 完整窗口
- 后续窗口不足时复用上次有效值并保留 estimated
- 5s 后返回完整窗口值，estimated 清除
- `/proc/stat` 不可读仍为 warming_up

Inventory：
- `AgentInventoryHost.CPU` 透传 `warming_up`/`estimated`

Dashboard：
- nodes 与 inventory 同 tick 并发
- 保留同节点上一次有效 CPU；切节点清空
- inventory 失败保留上次 inventory
- estimated 值正常展示并标注“最近有效取样”
- 真正无数据才显示 `—`

## 生产验证

Agent 重启后立即查询：

```json
snapshot.cpu:   {"usage_pct":1}
inventory.cpu:  {"usage_pct":1,"estimated":true}
```

6 秒后：

```json
inventory.cpu:  {"usage_pct":1.1}
```

首页不再需要等待下一次 10s 心跳。

## 部署

```text
saopanel       0.2.4-dev
saopanel-agent 0.2.4-dev
commit         9d4a759-dirty
```

备份：

```text
/root/deploy-cpu-backup-20261210-224812/
```

## 验证

```text
go test ./... -count=1        PASS
lintarch                      0 violations
web typecheck/lint/build      PASS
web tests                     340/340 PASS
/healthz 200 nodes_online=1
```

## 注意

- 首帧 500ms 短窗口会显示 estimated；这是即时值，不是完整 5s 平均。
- 旧 agent 升级前不返回 estimated，前端只按旧契约处理。
- 未做浏览器手工截图验收。

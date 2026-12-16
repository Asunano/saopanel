# 容器操作下拉菜单部署 0.4.4-dev

> 2026-12-12。生产 `23.94.128.9`。

## 变更

- 移除“容器操作”弹窗（`ContainerMoreModal` 不再引用）。
- 表格和卡片视图每行/每卡只有一个“操作”下拉。
- 删除重复的启动、停止、日志、更多按钮。
- 下拉菜单只出现一套动作：
  - 查看详情
  - 查看日志
  - 资源占用
  - 启动/停止
  - 重启
  - 重命名
  - 容器终端（仅 running）
  - 删除（danger，分隔线）
- 重命名、终端弹窗移到容器页父组件。
- busy/白名单/typed confirm 逻辑保持不变。

## 验证

```text
web lint                      0 violations
web typecheck                 PASS
web tests                     366/366 PASS
web build                     PASS
```

## 部署

```text
saopanel 0.4.4-dev
```

备份：

```text
/root/deploy-044-backup-20261212-115729/
```

## 生产

```text
/healthz 200
nodes_online=1
saopanel active
saopanel-agent active
docker active
```

未做浏览器点击验收（管理员 2FA），但构建产物已部署；前端契约测试覆盖 dropdown-only 行为。

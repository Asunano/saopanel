# 容器操作改为单一 dropdown（Container actions dropdown）

> 日期：2026-12-12。范围：仅 `web/` 前端，无后端、无部署、无 `git add/commit`。
> 目标：用每行一个“操作”下拉替换原 `容器操作` 弹窗，并去掉行内重复的
> 启动 / 停止 / 日志 / 更多按钮。

## 0. 结论

- `RowActions.vue` 支持 `maxVisible=0`：所有动作进入菜单，只渲染一个触发按钮。
- `RowActions.vue` 新增可选 `triggerText`：触发按钮显示“操作”+ more 图标；
  不传时保持原来的纯图标按钮，其他页面的 `RowActions` 调用不受影响。
- 容器表格和卡片视图都只剩一个 `RowActions` 触发器，不再有独立的
  停止 / 启动 / 日志 / 更多 / 管理按钮。
- `DockerContainersTab.vue` 只保留一份 `action(container, key)` 接线；
  `ContainerRenameModal`、`ContainerTerminalModal` 上移到父组件，
  重命名 / 终端动作由父组件打开。
- 原 `ContainerMoreModal` 的 import、模板使用、`moreVisible` / `moreTarget`
  以及 `openMore` / `moreLogs` / `moreLifecycle` / `askRestart` 已删除。
- 后端路由、权限、typed confirm、白名单校验均未改。

## 1. 最终 action 集（每个菜单只出现一次）

| 顺序 | key | 文案 | 禁用规则 |
|---:|---|---|---|
| 1 | `inspect` | 查看详情 | 任意容器操作进行中时禁用 |
| 2 | `logs` | 查看日志 | 任意容器操作进行中时禁用 |
| 3 | `stats` | 资源占用 | 任意容器操作进行中时禁用 |
| 4 | `stop` / `start` | 停止 / 启动 | 按 `state` 二选一；操作进行中时禁用 |
| 5 | `restart` | 重启 | 操作进行中时禁用 |
| 6 | `rename` | 重命名 | 操作进行中时禁用 |
| 7 | `terminal` | 容器终端 | `state !== 'running'` 时禁用，提示“容器未运行，无法打开终端”；操作进行中时也禁用 |
| 8 | `remove` | 删除 | 危险项，`danger: true` 且有 `dividerBefore: true`；操作进行中时禁用 |

运行中判定沿用 `format` 之外的就地 helper：`running` / `restarting` / `paused`
视为可停止；`terminal` 严格只在 `running` 时可用（按需求“disabled unless running”）。

忙碌提示：

- 当前行正在操作：`正在操作该容器，请等待完成`
- 其他容器正在操作：`正在操作 ${busyName || '其他容器'}，请等待完成`

`RowActions` 的菜单仍使用 `role="menu"` / `role="menuitem"` /
`role="separator"`，支持 Escape、ArrowUp/Down、Home/End、Tab 关闭以及
点击外部 / 滚动 / resize 关闭；这些逻辑未改。

## 2. 改动文件

| 文件 | 变更 |
|---|---|
| `web/src/components/ui/RowActions.vue` | `limit` 下限从 1 改为 0；新增 `triggerText`；触发按钮支持“操作”+ more 图标，默认仍是图标；菜单/键盘行为不变 |
| `web/src/views/docker/components/ContainerTable.vue` | 删除行内启动/停止/日志/更多/管理按钮；单一 `RowActions`；`actionItems()` 定义 8 项；`action` 统一 emit；操作列 200→112，移动端 84→112，`scrollX` 相应缩为 1140 / 344 |
| `web/src/views/docker/components/ContainerCard.vue` | 卡片 footer 改为单一 `RowActions`；删除重复按钮；`action` 统一 emit |
| `web/src/views/docker/components/DockerContainersTab.vue` | 移除 `ContainerMoreModal` 及 more 状态/handler；新增 `renameVisible/renameTarget`、`terminalVisible/terminalTarget`；`onAction` 路由到 inspect/logs/stats/lifecycle/rename/terminal/remove；父级挂载重命名与终端弹窗 |
| `web/scripts/docker-ui.test.mjs` | 重写容器行操作契约：单触发器、action 集一次、终端 disabled、danger divider、tab 路由、忙碌提示；删除对 `ContainerMoreModal` 的断言 |
| `web/scripts/ds0-contract.test.mjs` | `RowActions` 契约改为允许 0 个可见动作，并断言 `triggerText` 与文本触发器 |

`ContainerMoreModal.vue` 文件本身本次未删除：任务只要求移除其 usage/import 与
重复的 more 状态。详见“残留”。

## 3. 权限与安全保留

- `docker.allowed_containers` 仍是后端最终校验；前端未新增或绕过任何权限判断。
- `ContainerLogsModal` / `ContainerStatsModal` 内的
  “容器不在白名单内”与 `docker.allowed_containers` 提示保留。
- `ContainerRenameModal` 的“新名字同样要命中白名单”提示保留。
- 删除仍走 `DockerConfirmModal` 的 typed confirm（容器名 + force/remove_volumes 选项），
  `removeContainer(target.id, typedValue, force, removeVolumes)` 未改。
- 操作失败仍只报一次 toast：
  `操作容器失败：${container.name}：${describeDockerError(e)}`。
- 清理已停止容器仍保留 `allow_all_containers` 权限说明与 `PRUNE` 确认。

## 4. 验证

工作目录 `web/`，2026-12-12：

```bash
npm run lint        # lint-web: 0 violation(s)
npm run typecheck   # vue-tsc --noEmit, 无输出错误
node --test scripts/docker-ui.test.mjs
# tests 53 / pass 53 / fail 0
node --test scripts/ds0-contract.test.mjs
# tests 12 / pass 12 / fail 0
node --test scripts/*.test.mjs
# tests 366 / pass 366 / fail 0
npm run build       # vite build, ✓ built
```

构建产物位于 `web/dist`，未执行 `git add/commit`。`web/dist` 是受版本控制的目录，
因此 `npm run build` 会留下 bundle 文件名变更；本次未提交这些产物。

## 5. 残留 / 未做

1. `web/src/views/docker/components/ContainerMoreModal.vue` 仍在树中，但已无任何
   import 或模板引用。任务范围写的是“remove usage/import”，因此未删除文件；
   后续可单独清理。当前 UI 不会渲染该弹窗。
2. 按“disable actions while another container is busy”的要求，忙碌期间菜单中的
   只读项（查看详情/日志/资源占用）也一并禁用；这是比旧行内按钮更严格的锁定。
3. 未改 Docker 后端、路由、部署脚本或权限模型；未做真机 Docker E2E。
4. 未执行 `git add` / `git commit`。

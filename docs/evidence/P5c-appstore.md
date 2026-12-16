# P5c 验收证据：`appstore.source` 单所有者切换

日期：2026-12-05（UTC）
基线：`9d4a759` + P5 未提交工作区（`git status` dirty）
命令：`bash scripts/accept-p5c-appstore.sh`
环境：x86_64、Docker 29.10.1、`.toolchain/go` 1.23.12
结果：**通过**。修复脚本自身的一处 grep 断言后，连续两次完整运行均以
`PASS P5c appstore.source acceptance passed (agent -> panel -> agent)` 结束。
本文数值引用最后一次完整运行（第 3 次）；第 2 次的断言集合与状态码相同。

> 本轮只新增 `scripts/accept-p5c-appstore.sh` 与本文；未修改代码、Docker 源或迁移，
> 未 `git add`、未 `commit`。

## 1. 验收目标

验证 P5c 的 app 面单所有者开关：

1. 默认 `appstore.source=agent` 时，旧的 `/api/appstore` 模块挂载退役：
   `GET /api/appstore/apps` 与 `POST /api/appstore/install` 都是
   410 `deprecated_endpoint`，body 的 `replacement` 指向 `/api/v1/apps`；
   `POST` 不会落到模块的安装处理器。
2. agent 模式下 `GET /api/v1/apps` 为 200，返回 agent 应用账本
   （空账本是合法的 `items: []`）。
3. 写 `etc/panel.yaml` 的 `appstore.source: panel` 并重启容器后，旧模块恢复：
   `GET /api/appstore/apps` 为 200；同时 `/api/v1/apps` 为 503
   `module_source_panel`，`replacement` 指向 `/api/appstore`。
4. 把配置切回 `agent` 并重启后，410/200 的行为恢复，证明开关不是单向的，
   也不由数据库状态钉死。
5. `web/dist` 不再包含 `/api/appstore/apps` 字符串（grep 记录）。

## 2. 运行形状

- 起始镜像 `saopanel:formal-latest`，ID
  `1dbb243d579a83dd860bc2b96169cf352eccd012cc4f269a5eaad8c5723ffd59`；
  临时镜像 `saopanel:p5c-appstore` 由当前工作区编译的 `saopanel` 与
  `saopanel-agent` 叠加而成。第 3 次运行镜像 ID
  `d647791e095fac123dae228438e8396ca90cb8f79754fd2e01c48eb61f05aec5`；
  构建前后 `formal-latest` 的 ID 未变化。
- 容器 `p5c-appstore`：`-p 18101:8080`、`SAOPANEL_ENTRANCE=off`、
  `SAOPANEL_LOG_LEVEL=debug`、volume `p5c-appstore-root:/opt/saopanel`。
  使用镜像默认 entrypoint，即**同一容器内 panel + loopback agent**；
  这是 `/api/v1/apps` 能读到 agent 账本所必需的运行形状。
- panel 起后通过 `/api/auth/setup` 建管理员并登录；重启后 cookie 会话仍有效，
  脚本每次都重新检查 `/api/auth/session`。
- 模式切换只改 `/opt/saopanel/etc/panel.yaml`（`docker cp` + `docker restart`）。
  重启后 entrypoint 将文件修为 `0600 saopanel:saopanel`；脚本记录了该模式。
- 容器内本地 agent 上线并成为 home node（`GET /api/nodes` 的
  `home_node_id` 与唯一 online/active 节点一致），因此 v1 读有明确的转发目标。

## 3. 证据

### 3.1 agent 模式（默认）

初始 panel.yaml 不存在，`appstore.source` 取默认值 `agent`。请求均带管理员
session；POST 额外带 CSRF。

| # | 请求 | 状态 | 关键 body |
|---|---|---|---|
| 1 | `GET /api/appstore/apps` | **410** | `error.code=deprecated_endpoint`、`replacement=/api/v1/apps` |
| 2 | `GET /api/v1/apps` | **200** | `ok=true`、`data.items=[]`、`has_more=false` |
| 3 | `POST /api/appstore/install` | **410** | `error.code=deprecated_endpoint`、`replacement=/api/v1/apps` |

原始 body：

```json
{"ok":false,"error":{"code":"deprecated_endpoint","message":"the /api/appstore module is retired in this deployment; use the agent's app API","replacement":"/api/v1/apps"}}
```

```json
{"ok":true,"data":{"items":[],"has_more":false},"error":null,"request_id":"req_de47838ff00b868d"}
```

```json
{"ok":false,"error":{"code":"deprecated_endpoint","message":"the /api/appstore module is retired in this deployment; use the agent's app API","replacement":"/api/v1/apps"}}
```

关键判定：

- 第 1 条说明旧模块的 GET 已被 410 处理器整体接管，而不是继续返回模块数据。
- 第 3 条的 body 与第 1 条一致；脚本还断言响应中不含 `job`、`kind`、`accepted`，
  因此这个 `POST /install` 没有进入模块的任务/安装处理器。
- 第 2 条是 agent 账本的响应形状（`data.items`/`has_more`），不是旧模块的
  `{"apps":[]}`；当次 `GET /api/nodes` 记录 home 节点唯一且 online，说明请求
  确实经 BFF 转发到了本地 agent。

### 3.2 panel 模式

写入：

```yaml
appstore:
  source: panel
```

重启并确认会话后：

| # | 请求 | 状态 | 关键 body |
|---|---|---|---|
| 4 | `GET /api/appstore/apps` | **200** | `apps=[]`（panel 模块） |
| 5 | `GET /api/v1/apps` | **503** | `error.code=module_source_panel`、`replacement=/api/appstore` |

原始 body：

```json
{"apps":[]}
```

```json
{"ok":false,"error":{"code":"module_source_panel","message":"this deployment serves apps from the panel module; the agent app API is closed","replacement":"/api/appstore"}}
```

关键判定：

- 第 4 条由 panel 模块直接应答，body 是模块自己的 `apps` 数组，与 agent 的
  v1 envelope 明显不同。
- 第 4/5 条之前脚本再次确认 `/api/nodes` 的 home 节点仍为 online；因此这个
  503 是 panel 模式的所有权门，而不是“agent 离线”。它把调用方送回
  `/api/appstore`，与 agent 模式下把调用方送回 `/api/v1/apps` 对称。
- 同一 volume、同一节点 id、同一容器，仅改 `panel.yaml` 并重启，说明所有权
  由配置决定，而不是由迁移或数据库里的隐藏状态决定。

### 3.3 切回 agent 与 dist

再次写入 `appstore.source: agent` 并重启：

```text
PASS switched back: GET /api/appstore/apps -> 410 deprecated_endpoint
PASS switched back: GET /api/v1/apps -> 200 items=0
PASS web/dist: old_path_refs=0 v1_path_files=1
```

- 切回后旧挂载重新变为 410，v1 读重新为 200，与 3.1 一致。
- `web/dist` 中引用 `/api/appstore/apps` 的文件数为 0；引用 `/api/v1/apps` 的
  文件数为 1（打包产物中的 v1 客户端）。本次只做 grep，不重建前端。

完整 PASS 清单（第 3 次运行，节选到断言层）：

```text
PASS built saopanel and saopanel-agent from the current checkout
PASS built saopanel:p5c-appstore (d647791e...) from saopanel:formal-latest (base unchanged, ID 1dbb243d...)
PASS agent mode: panel healthy at http://127.0.0.1:18101/healthz
PASS administrator created via /api/auth/setup
PASS GET /api/nodes: home=57c554385d23f4b5 online=1
PASS GET /api/appstore/apps -> 410 deprecated_endpoint replacement=/api/v1/apps
PASS GET /api/v1/apps -> 200 items=0
PASS POST /api/appstore/install -> 410 deprecated_endpoint (never reached the module)
PASS appstore.source=panel: panel healthy at http://127.0.0.1:18101/healthz
PASS panel.yaml appstore.source=panel mode=600 saopanel:saopanel
PASS GET /api/appstore/apps -> 200 apps=0 (panel module)
PASS GET /api/v1/apps -> 503 module_source_panel replacement=/api/appstore
PASS appstore.source=agent: panel healthy at http://127.0.0.1:18101/healthz
PASS panel.yaml appstore.source=agent mode=600 saopanel:saopanel
PASS switched back: GET /api/appstore/apps -> 410 deprecated_endpoint
PASS switched back: GET /api/v1/apps -> 200 items=0
PASS web/dist: old_path_refs=0 v1_path_files=1
PASS removed container p5c-appstore, volume p5c-appstore-root, image saopanel:p5c-appstore
PASS P5c appstore.source acceptance passed (agent -> panel -> agent)
```

### 3.4 重跑与清理

脚本使用固定名称 `p5c-appstore` / `p5c-appstore-root` / `saopanel:p5c-appstore`，
启动前删除残留，`EXIT` trap 删除容器、volume、临时镜像和临时目录；
`KEEP=1` 可保留现场。第 2、3 次运行都是全量重建 volume、管理员、节点 id 和
临时镜像，最终均通过。`KEEP=0` 退出后检查：

```text
$ docker ps -a --format '{{.Names}}' | grep -E '^p5c'     # 无输出
$ docker volume ls --format '{{.Name}}' | grep -E '^p5c'  # 无输出
$ docker images --format '{{.Repository}}:{{.Tag}}' | grep -E '^saopanel:p5c'  # 无输出
```

`formal-latest` 的 ID 在每次构建前后都保持一致。

## 4. 失败记录

1. **脚本首版在 dist 断言处误退出（不是产品失败）。**
   第 1 次运行的全部 410/200/503 断言都已通过，但 `set -o pipefail` 下
   `grep -rIlF '/api/appstore/apps' ... | wc -l` 在“无匹配”时返回 1，
   使脚本在打印 dist 结论前退出。给该 pipeline 加 `|| true` 后，
   第 2、3 次完整运行通过。产品侧未发现失败。
2. 本文不把第 1 次运行当作有效证据引用；其临时镜像 ID 为
   `d3e8855dcf9abb3a2998358941b163c0cf2935b3229ae994db44d642e31d5f3b`，
   `KEEP=0` 已清理。

## 5. 边界

- 验收只覆盖路由所有权与错误契约，不安装真实应用；因此 agent 模式
  `items=[]`、panel 模式 `apps=[]` 都是预期的空账本，不代表目录为空。
- 没有在 panel 模式下调用 `POST /api/appstore/install`，避免触发真实安装；
  agent 模式的 410 已证明该路径不会落到模块。
- 没有测非法 `appstore.source` 值的启动失败（由
  `internal/config/appstore_test.go` 覆盖），也没有测其他模块在两种模式下
  的行为；本验收只关心 app 面。

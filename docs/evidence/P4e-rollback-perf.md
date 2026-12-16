# P4e 回滚与 1C1G 演练证据

日期：2026-12-05（UTC，11:30–11:43）
工作区：`/root/work/saopanel-git`，HEAD `9d4a759`，P4 改动仍在工作区、未提交
主机：Linux 6.1.0-50-cloud-amd64，Docker 29.10.1（overlayfs，cgroup v2）
镜像：`saopanel:formal`，`sha256:662222973218…`，87,252,544 B，构建于 2026-12-05T11:05:47Z
（镜像由父 agent 提供的正式构建产出，本次**未重新构建**，只核对其运行时契约与
`deploy/Dockerfile` 一致：alpine:3.20、`ENTRYPOINT ["/usr/local/bin/entrypoint"]`、
`HEALTHCHECK … healthcheck -addr 127.0.0.1:8080`）
执行：P4e 验收子智能体
新增文件：`scripts/accept-p4-rollback.sh`、`docs/evidence/P4e-rollback-perf.md`
未改 Go/前端/Docker 源/迁移；未 `git add`、未 `commit`。

## 1 结论

- **1C1G 演练通过**：容器以 `--cpus=1 --memory=192m` 启动，容器内读回
  `memory.max=201326592`、`cpu.max=100000 100000`（限额确实落在容器 cgroup 上，
  不是 CLI 标签）。在此预算内跑完 P4 冒烟，**24/24 断言通过**（口径见 §3.1），
  无 OOM 事件（`memory.events` 的 `oom/oom_kill/oom_group_kill` 全为 0）。
- **`site.source` 回滚双向通过**：
  `panel` → `GET /api/site/sites` 200、`GET /api/v1/sites` 503 `module_source_panel`；
  改回 `agent` → `GET /api/site/sites` 410 `deprecated_endpoint`、`GET /api/v1/sites` 200。
  显式节点地址 `/api/nodes/{id}/v1/sites` 同样被 503 拦截；其它代理类型
  （`/api/v1/apps`）两模式都正常，gate 只作用于 site。
- **自检脚本 22 项断言全 PASS，rc=0**（`P4E PASS (skips=0)`），失败项 0。
- 3 个观察项（§5）：面板全局限流 300 请求/分钟/IP；`etc/agent` 的 `1770` 会被
  run-as 作业运行期改成 `0711`（重启恢复）；容器内 `nginx`/`systemd`/`docker.sock`
  缺失导致的能力子集，属镜像形态而非 P4 路由缺陷。
- 未验证项见 §6（双节点、真实 nginx 渲染、redis、docker.sock 等）。

## 2 容器与限额

```bash
docker run -d --name p4e-perf --cpus=1 --memory=192m -p 18081:8080 \
  -e SAOPANEL_ENTRANCE=off -v p4e-perf-root:/opt/saopanel saopanel:formal
```

| 项 | 值 | 来源 |
|---|---|---|
| 不可写内存 | `memory.max=201326592`（192MiB） | 容器内 `/sys/fs/cgroup/memory.max` |
| CPU 配额 | `cpu.max=100000 100000`（1 核） | 容器内 `/sys/fs/cgroup/cpu.max` |
| HostConfig | `NanoCpus=1000000000`、`Memory=201326592` | `docker inspect` |
| 入口 | `SAOPANEL_ENTRANCE=off`（compose 默认） | `docker run -e` |
| 健康 | `/healthz` 200（首轮启动即就绪） | `curl` |

`SAOPANEL_ENTRANCE` 必须显式 `off`：不设时 gate 是 fail-closed（无 path），除
`/healthz` 外全部 404，这一点与 `docs/evidence/P4-docker-smoke.md` §4.2 一致。

## 3 1C1G 演练

### 3.1 “24/24” 的口径

`scripts/accept-p4.sh` 的步骤数取决于它是否自管容器：

- 自管容器（`EXTERNAL=0`）：**24 项**，含 `etc/agent` 权限布局断言
  （`1770 root:saopanel`，脚本内 `[ "$EXTERNAL" = 0 ]` 分支）；
- 指定 `BASE_URL` 的既有容器（本次用法）：**23 项**，该布局断言被跳过。

本次用 `BASE_URL=http://127.0.0.1:18081 CONTAINER=p4e-perf` 跑冒烟，得到
`23 PASS / 0 FAIL / 0 SKIP`；第 24 项由 `accept-p4-rollback.sh` 在容器启动后立即补测
（`1770 root:saopanel`，`api.token` 为 `640 root:saopanel`）。因此**断言覆盖为 24/24**，
但原始输出是 23 行，本文不把 23 记成 24。

```text
[PASS] scripts/accept-p4.sh   expect=24 PASS  got=23 PASS  skips=0 fails=0 (layout asserted above: 1 extra)
```

冒烟覆盖：认证/setup、节点与 inventory、services（503 `systemd_unavailable` 属预期）、
processes/jobs/apps/cron reads、sites read、docker/status（503 `docker_unavailable` 属预期）、
cron 创建→手动运行→job 终态 `succeeded`、sqlite server→database→backup→`ready`。
全部在 192MiB 预算内完成。

### 3.2 资源

| 采样点 | CPU | 内存（RSS+页缓存） | 占限额 | PIDs |
|---|---|---|---|---|
| 冒烟后 | 0.41% | 42.91MiB / 192MiB | 22.35% | 18 |
| 读探针后 | 0.39% | 35.43MiB / 192MiB | 18.45% | 17 |
| 回滚结束（终态） | 0.45% | 32.4MiB / 192MiB | 16.87% | 16 |

- `cgroup memory.peak = 82MiB`（85,995,520 B，含页缓存）；多轮运行区间 82–122MiB，
  始终低于 192MiB。
- `memory.events`：`low 0 high 0 max 0 oom 0 oom_kill 0 oom_group_kill 0`，
  `docker inspect` 的 `OOMKilled=false`、`RestartCount=0`。
- 表中 CPU 是 `docker stats --no-stream` 的空闲瞬时值（探针已结束），**不代表负载**；
  负载下的 CPU 见 §3.4。

### 3.3 冷启动（restart → `/healthz` 200）

| 场景 | 耗时 |
|---|---|
| 冒烟数据就绪后重启 | 4803 ms |
| 切到 `site.source: panel` 后重启 | 4787 ms |
| 切回 `site.source: agent` 后重启 | 4057 ms |
| 恢复默认配置后重启 | 4104 ms |

即带配置重启（面板 + agent 双进程）在 1 核上 4–5 秒可用，预算 180 s。

### 3.4 读探针与限流

登录后 8 并发、240 个请求，混合 `/api/v1/sites`、`/api/v1/apps`、`/api/v1/cron/tasks`、
`/api/v1/jobs?limit=1`、`/healthz`：

```text
requests=240 concurrency=8 wall=0.27s rps=881.0
latency_ms p50=8.1 p95=16.7 p99=21.4 max=23.1
status_codes=200:240
```

单独一轮 400 请求、8 并发（5 条路径轮转，其中 320 条计入限流）出现
`200:380,429:20`——**429 是面板自身的全局限流**（300 请求/分钟/IP，
`internal/api/ratelimit.go`），320−300=20 正好是被拒数量；不是吞吐缺陷。
默认探针因此设 240。

负载下 CPU（`/healthz` 不受限流，12 并发 3000 次）：

```text
n=3000 conc=12 wall=1.99s rps=1505  →  docker stats during: 58.15% CPU, 41.38MiB / 192MiB
```

即 1 核上约 1500 rps 的 `/healthz` 用掉约 58% CPU，内存不增长（41MiB 平台）。
API 路径的持续压测受 300/分钟限流封顶（≈5 rps/IP），单 IP 无法把 API 路径压到满核；
多 IP 场景未测（§6）。8 并发 API 突发在 0.27–0.31 s 内完成，CPU 采样窗口
（`--no-stream` 约 1 s）短于突发，因此没有可信的“API 负载 CPU%”，本文不给该数字。

## 4 `site.source` 回滚

### 4.1 前置事实：容器里没有 `panel.yaml`

`deploy/entrypoint.sh` 只在配置文件存在时才传 `-config`：

```sh
panel_args="serve"
[ -f "$PANEL_CONF" ] && panel_args="serve -config $PANEL_CONF"
```

entrypoint 自己**不生成** `panel.yaml`（只生成 `etc/agent/agent.yaml`）。因此全新
volume 上：

```text
$ docker exec p4e-perf ls -l /opt/saopanel/etc/panel.yaml
ls: /opt/saopanel/etc/panel.yaml: No such file or directory   # 三次全新运行均如此
```

此时 `site` 结构体全空，`Site.EffectiveSource()` 返回 `agent`
（`internal/config/site.go:61`），`/api/site` 挂 410、`/api/v1/sites` 代理——也即
“默认 = agent”。要让 `site.source` 可切换，必须先让配置文件存在。脚本写入的是
**测试配置**（只含 `deploy/config.example.yaml` 里记录的键，值等于面板原有默认）：

```yaml
# Test-only configuration written by scripts/accept-p4-rollback.sh.
data_dir: /opt/saopanel
listen: ":8080"
log_level: info
site:
  source: agent
```

落盘后 `chown saopanel:saopanel` + `chmod 0600`（entrypoint 也会做）。产品默认未改：
文件在演练结束时被删除，volume 回到“没有配置文件”的初始态。

若容器里**已有** operator 的 `panel.yaml`，脚本先 `docker cp` 备份，再用文本级
改写只替换 `site.source`（保留其它键与注释；`site: {…}` flow 形式会被展开成 block，
其它键逐条保留），结束时把原文件放回。该改写逻辑用 5 种 YAML 形状单测过
（`site` 在文件末尾 / 中间 / flow 形式 / 带行尾注释 / 完全没有 `site` 块）。
`config.Load` 用 `KnownFields(true)`，写坏的键会让面板启动失败——因此每次切换都
以“重启后 `/healthz` 200”作为配置被接受的证据，失败会打印容器日志并记 FAIL。

### 4.2 步骤与断言（本次演练最后一次完整运行，rc=0）

| # | 动作 | 期望 | 实测 | 关键 body / 证据 |
|---:|---|---|---|---|
| 1 | 读 `/opt/saopanel/etc/panel.yaml` | 存在或生成 | 不存在 | entrypoint 不生成；写入测试配置 |
| 2 | 写 `site.source: panel` + 重启 | `/healthz` 200 | 200 / 4787 ms | 容器日志 `saopanel started … listen=:8080` |
| 3 | 登录 | 200 | 200 | `{"user":{"id":1,"username":"admin","role":"admin"}}` |
| 4 | `GET /api/site/sites` | 200 | 200 | `{"sites":[],"count":0,"nginx":{"ok":false,"code":"nginx_missing",…},"conf_dir":"/opt/saopanel/state/site-conf","web_root":"/opt/saopanel/www"}` |
| 5 | `GET /api/v1/sites` | 503 `module_source_panel` | 503 | `{"ok":false,"error":{"code":"module_source_panel","message":"this deployment serves sites from the panel module; the agent site API is closed","replacement":"/api/site/sites"}}` |
| 6 | `GET /api/nodes/{id}/v1/sites` | 503 `module_source_panel` | 503 | 同上（显式节点地址同一 gate） |
| 7 | 写 `site.source: agent` + 重启 | `/healthz` 200 | 200 / 4057 ms | 切换由重启生效 |
| 8 | `GET /api/site/sites` | 410 `deprecated_endpoint` | 410 | `{"ok":false,"error":{"code":"deprecated_endpoint","message":"the /api/site module is retired in this deployment; use the agent's site API","replacement":"/api/v1/sites"}}` |
| 9 | `POST /api/site/sites` | 410 `deprecated_endpoint` | 410 | 同一 handler，写方法与读方法一致 |
| 10 | `GET /api/v1/sites` | 200 | 200 | `{"ok":true,"data":{"items":[],"has_more":false,"web_root":"/opt/saopanel/www","conf_dir":"/opt/saopanel/state/site-conf"},"error":null}` |
| 11 | `GET /api/v1/apps` | 200 | 200 | gate 只作用于 site，其它类型不受影响 |
| 12 | 删除测试 `panel.yaml` + 重启 | `/healthz` 200 | 200 / 4104 ms | volume 回到默认（无配置文件） |
| 13 | `GET /api/v1/sites` | 200 | 200 | 终态为默认 agent 模式 |

补充观察：

- 两种模式的拒绝体都带 `replacement`（指向真正服务的那一侧），且 `ok:false`
  信封与常规错误一致；状态码区分“永久迁移”（410）与“本侧暂时关闭”（503）。
- 手动演练时先 `GET /api/auth/session` 取 `saopanel_csrf`、登录后再 `POST`，
  第一次 `POST /api/site/sites` 得到 `403 csrf_invalid`：登录会**轮换 CSRF cookie**，
  必须用登录后的 cookie 值。脚本里 `req()` 每次都重读 cookie，故不触发。
- `panel` 模式下 `/api/site/sites` 返回 200 但 `nginx.ok=false`
  （容器内无 nginx）：这是“面板自有站点模块可读”的证据，**不是**站点渲染验证（§6）。
- `agent` 模式下 `/api/v1/sites` 200 且 `items=[]`（空 volume）。

## 5 观察项（非本次失败的缺陷，但值得跟进）

### 5.1 全局限流 300 请求/分钟/IP

`internal/api/ratelimit.go` 对除 `/healthz`、`/api/health` 外的所有请求做 per-IP 令牌桶
（`requestLimitPerMinute=300`，突发桶满额 300）。8 并发、400 请求实测
`200:380, 429:20`，与 320 计入限流 − 300 令牌吻合；响应带 `Retry-After`。
影响：单 IP 的持续 API 吞吐被设计上封顶在 5 rps，1C1G 压测不能靠单 IP 打满 CPU。
这是产品行为，不是缺陷；但“1C1G 下 API 吞吐上限”因此**无法**在单 IP 下测出。

### 5.2 `etc/agent` 的 `1770` 会被运行期改成 `0711`

- 启动后立即测量：`1770 root:saopanel`（entrypoint `chmod 1770`，
  `internal/agentcore/api_auth.go:51` 的 `apiTokenDirMode` 也会重申）。
- 跑完冒烟（含一次 managed sqlite 的 `database_dump`）后测量：`0711 root:saopanel`
  （sticky 位与组写权限都没了）。再 `docker restart` 后恢复 `1770`。
- 机制：`internal/agentcore/scopejob.go:137` 在 `prepareJobDir` 里对
  `a.opts.DataDir` 与作业目录的父目录 `os.Chmod(p, 0o711)`（“可进不可列”），而 agent 的
  `DataDir` 就是 `paths.AgentDir()`＝`<root>/etc/agent`
  （`cmd/agent/main.go:158`、`internal/paths/paths.go:121`）；数据库 dump 的
  `run_as` 在 managed 模式下是服务账号（`internal/modules/database/server_backup_tools.go:84`），
  于是这条 chmod 落到了 entrypoint 声明为 `1770` 的那个目录上。
- 影响：目录变 `0711` 后面板仍能进入并读 `api.token`（0640），但**不能再在该目录创建文件**
  （`panel_ed25519.pub`）。因为 pub key 在首次启动就已写入、且重启会先由 agent 恢复 `1770`，
  本次演练未出现功能失败；但它使“`1770` 布局”不是稳定不变量，也让
  `accept-p4.sh` 的布局断言变成**顺序相关**（在跑作业之前断言才通过）。
  本次没有改代码；建议在 P4 后续里让 `prepareJobDir` 不要把 chmod 施加到
  `paths.AgentDir()`（或把作业目录移出 `etc/agent`）。

### 5.3 容器内能力子集（预期）

| 接口 | 实测 | 说明 |
|---|---|---|
| `GET /api/v1/services` | 503 `systemd_unavailable` | 容器无 systemd（`deploy/README.md` 容器模式） |
| `GET /api/v1/docker/status` | 503 `docker_unavailable` | 未挂 `docker.sock`（默认不挂） |
| `GET /api/site/sites`（panel 模式） | 200 但 `nginx.ok=false` / `nginx_missing` | 镜像未装 nginx |
| `GET /api/v1/inventory` | 404 | 非路由；inventory 在 `/api/nodes/{id}/inventory` |

## 6 未验证项

- **双节点 / 多面板**：只起了一个容器、一个节点；`nodes` 相关多节点行为、home 切换、
  节点离线重连均未演练。
- **真实 nginx 站点**：容器内无 nginx，panel 模式的站点创建/渲染/证书签发未验证；
  `site.source=panel` 只验证了“模块可读 + v1 被 503 关闭”。
- **redis / 数据库服务**：模块未启用（容器内 redis/mariadb 未起），未验证其读写与备份。
- **`docker.sock`**：未挂载，`docker` 模块只验证了“无 socket 时 503 `docker_unavailable`”。
- **内存上限的其它档位**：只测 192MiB（比 1GiB 更紧）；`-tiny`/`SAOPANEL_GOMEMLIMIT`
  未参与，未测 64MiB 等更低档。
- **持久化与长时间运行**：单次运行数分钟；未做数小时 soak、日志轮转/自备份计划未跨日验证。
- **反向代理与真实域名**：未测 nginx/Cloudflare 前置、`X-Forwarded-For` 下的限流与 gate。
- **多 IP 并发**：单 IP 受 300/min 限流，无法测 API 路径的 CPU 饱和点。
- **`site.source` 运行期热切换**：切换靠重启生效；未验证是否有热加载路径（代码中未见）。

## 7 复现

```bash
# 前置：正式镜像已存在（deploy/Dockerfile 构建）
docker image inspect saopanel:formal >/dev/null

# 全流程：1C1G 容器 → P4 冒烟 → 资源采样 → site.source 双向往返 → 清理
ADMIN_PASS='P4e-Rollback-2026!' ./scripts/accept-p4-rollback.sh

# 保留容器与 volume 供排查
KEEP=1 ADMIN_PASS='P4e-Rollback-2026!' ./scripts/accept-p4-rollback.sh

# 只要回滚、不动负载探针
PERF_REQS=0 ./scripts/accept-p4-rollback.sh
```

脚本环境变量：`IMAGE`（默认 `saopanel:formal`）、`CONTAINER`、`VOLUME`、`HOST_PORT`、
`BASE_URL`、`CPUS`/`MEM`（默认 `1`/`192m`）、`ADMIN_USER`/`ADMIN_PASS`、`RUN_SMOKE`、
`PERF_REQS`/`PERF_CONC`、`WAIT_SECS`、`KEEP`。镜像缺失时脚本**不构建**，打印构建命令
并以 rc=3 结束。容器带 `saopanel.p4e.rollback=1` 标签，脚本只删除自己起的容器。

清理后确认无残留：

```text
$ docker ps -a --filter name=p4e --format '{{.Names}}'; docker volume ls --filter name=p4e --format '{{.Name}}'
（空）
```

## 8 本次运行摘要

```text
image: saopanel:formal sha256:662222973218 83.2MB
limits: cpus=1 mem=192MiB
PASS  container health (1C1G)              200
PASS  cgroup budget enforced               memory.max=201326592 cpu.max=100000 100000
PASS  etc/agent layout                     1770 root:saopanel / api.token 640 root:saopanel
PASS  scripts/accept-p4.sh                 23 PASS, 0 skip, 0 fail (+ 布局断言 = 24/24)
PASS  no OOM kill                          peak=82MiB, oom_kill=0
PASS  cold start                           4803 ms
PASS  read probe                           240/240 200, 881 rps, p95 16.7ms
PASS  write site.source=panel              file accepted
PASS  restart panel                        4787 ms, healthz 200
PASS  GET /api/site/sites (panel)          200
PASS  GET /api/v1/sites (panel)            503 module_source_panel
PASS  GET /api/nodes/{id}/v1/sites (panel) 503 module_source_panel
PASS  restart agent                        4057 ms, healthz 200
PASS  GET /api/site/sites (agent)          410 deprecated_endpoint
PASS  POST /api/site/sites (agent)         410 deprecated_endpoint
PASS  GET /api/v1/sites (agent)            200
PASS  GET /api/v1/apps (agent)             200
PASS  remove test panel.yaml               absent
PASS  restart after restore                4104 ms, healthz 200
PASS  final GET /api/v1/sites               200
P4E PASS (skips=0)   rc=0
```

---

## 2026-12-05 观察项 2 修复

`scopejob` 不再把 `agentcore.Options.DataDir`（`etc/agent`）当作 job 根，也不再 chmod 它：

- job 根改为 `agentRoot(opts)`（Root 优先，回退 DataDir）下的 `<root>/jobs/`；
- 只把 `<root>/jobs` 设为 0711，每个 run 目录 0700；
- `etc/agent` 保持安装器给的 1770+sticky，数据库 dump 后不再变成 0711。

测试：`TestPrepareJobDirKeepsDataDirMode` 等，`go test ./internal/agentcore -run 'Scope|JobDir|PrepareJob'` 通过。此前 1C1G 演练中“dump 后 etc/agent 变 0711”的记录保留为已修复缺陷。

---

## 2026-12-05 `formal-latest` 复跑

用最终源码镜像 `saopanel:formal-latest`（34c0237e5ef4）重跑本脚本：

- `P4E PASS (skips=0)`，22 项全 PASS
- 1C1G：`memory.max=201326592`、`cpu.max=100000 100000`
- etc/agent `1770 root:saopanel`，api.token `640`
- 24/24（23 探针 + 1 布局断言）
- OOM 0，peak 85MiB
- 冷启动 4.8s；读探针 240/240 200，893 rps，p95 17.6ms
- 回滚 panel/agent 双向、旧写 410、新 503/200
- 最终恢复 agent 默认

正式镜像上 1C1G/回滚 caveat 关闭。

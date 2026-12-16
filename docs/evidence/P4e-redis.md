# P4e Redis E2E 验收证据

日期：2026-12-05（UTC，17:24–17:28）
工作区：`/root/work/saopanel-git`，HEAD `9d4a759`（P4 改动仍在工作区，未提交）
宿主：Docker 29.10.1（API 1.57）
执行：P4e 验收子智能体
新增文件：`scripts/accept-p4-redis.sh`（755）、`docs/evidence/P4e-redis.md`
未改 Go/前端/Docker 源/迁移；未 `git add`、未 `commit`；未覆盖 `saopanel:formal-latest`。

## 1 结论

- **当前 `saopanel:formal-latest` 通过真实 Redis E2E：33/33 PASS**（0 failed，
  0 notes，EXIT 0）。面板容器内运行镜像自带的 Alpine 3.20，Redis 二进制来自
  官方 `redis:7-alpine`（Alpine 3.22，Redis 7.4.12），经 `docker cp` 放进
  `/opt/saopanel/apps/redis/current/sbin/`；`ldd` 无缺失，直接执行。
- 完整链路：health → setup/login → 二进制落位 → 目录/密码 → socket 启动与 PING
  → status → keys → `p4e:key=hello` → value → CSRF/confirm 负向 → delete →
  backup → list → HEAD/GET 下载（sha 与 `REDIS` magic 校验）→ 关闭 Redis →
  status 503 fail-closed。
- 复用卷重跑通过：`KEEP=1` 首轮 33/33，第二轮 32/32（跳过 setup），两轮
  EXIT 0；默认成功路径会删除面板容器/卷，已用 `docker ps -a` / `docker volume ls`
  复核为空。
- **发现一个真实限制（本次未修代码，交给 lead 决策）**：Redis 7 默认
  `repl-diskless-sync-delay=5`，而 BFF 同步请求预算是 5s
  （`internal/bff/agentclient.go:48`）。用默认值跑本脚本时
  `POST /api/v1/redis/backups` 返回 **504 `upstream_timeout`**，列表为 0、没有
  留下半成品；fixture 必须显式使用 `--repl-diskless-sync-delay 0` 才能在本
  路由上完成备份。详见 §6.1。
- **`saopanel:formal-latest` 的 Redis BFF 路由在本镜像中是可用的**（status 200
  且 `data.version=7.4.12`），不是旧镜像的 404/405；镜像元数据见 §2。
- 局限：本验收是**合成的 Redis 包布局**，不是通过 appstore 安装真实 Redis 包；
  未测 TLS、cluster/sentinel、AOF/重启持久化、远程节点和 UI（清单见 §6.2）。

## 2 环境与镜像

| 项 | 值 |
|---|---|
| 宿主 Docker | 29.10.1，API 1.57 |
| `saopanel:formal-latest` | `sha256:77c8a80b8e6b…`，created `2026-12-05T16:52:40Z`，87,399,537 B |
| 面板运行层 | Alpine 3.20.10；用户 `saopanel`/`redis`/`saopanel-db` 已存在；`setpriv` 可用 |
| `redis:7-alpine` | `sha256:7f7d30b7fdd0…`，created `2026-11-09T20:09:32Z`，58.5 MB |
| Redis 版本 | `redis-server v=7.4.12`、`redis-cli 7.4.12`（官方镜像 `/usr/local/bin`） |
| Redis 运行层 | Alpine 3.22.8 |
| BFF 同步预算 | 5s（`internal/bff/agentclient.go:48`） |
| 脚本 | `scripts/accept-p4-redis.sh`，`bash -n` 通过 |

### 2.1 为什么需要“造包”

`saopanel:formal-latest` 不含 Redis 包（Dockerfile 只装 ca-certificates/tzdata/
util-linux 和两个 Go 二进制），agent 却按固定布局读取：

```text
<root>/apps/redis/current/sbin/redis-cli
<root>/data/redis/redis.pass
<run>/redis/redis.sock
<root>/state/backups/redis      # 备份产物，不在 data/redis
```

脚本因此从 `redis:7-alpine` 执行 `docker create` + 两次 `docker cp`：

```bash
docker cp  <src>:/usr/local/bin/redis-server <panel>:/opt/saopanel/apps/redis/current/sbin/redis-server
docker cp  <src>:/usr/local/bin/redis-cli    <panel>:/opt/saopanel/apps/redis/current/sbin/redis-cli
```

两条二进制的 `ldd` 都解析到面板自带的 `/lib/libssl.so.3`、`/lib/libcrypto.so.3`
和 `/lib/ld-musl-x86_64.so.1`，无需复制库：

```text
ldd redis-server: libssl.so.3 => /lib/libssl.so.3; libcrypto.so.3 => /lib/libcrypto.so.3
ldd redis-cli   : 同上；/lib/ld-musl-x86_64.so.1
```

脚本仍保留“缺库则从 `redis:7-alpine:/usr/lib` 复制并重跑 ldd”的分支；本次未触发。
复制后大小/哈希与宿主一致（`sha256=9e60db11fd4e0ef7…`），mode 755。

## 3 运行方法

```bash
# 默认：新建容器 + 卷，成功即删除；随机 admin 密码
./scripts/accept-p4-redis.sh

# 指定镜像/端口
IMAGE=saopanel:formal-latest HOST_PORT=18089 ./scripts/accept-p4-redis.sh

# 保留并复用容器/卷；KEEP=1 必须给 ADMIN_PASS（随机密码无法找回）
KEEP=1 ADMIN_PASS='p4e-Redis-Accept-2026' ./scripts/accept-p4-redis.sh
KEEP=1 ADMIN_PASS='p4e-Redis-Accept-2026' ./scripts/accept-p4-redis.sh

# 复现默认 repl-diskless-sync-delay 的备份超时（预期 FAIL）
REDIS_DISKLESS_DELAY=5 ./scripts/accept-p4-redis.sh
```

环境变量：`IMAGE`、`REDIS_IMAGE`、`CONTAINER`（`p4e-redis`）、`SRC_CONTAINER`
（`p4e-redis-src`）、`VOLUME`（`p4e-redis-root`）、`HOST_PORT`（18089）、
`ENTRANCE`（off）、`ADMIN_USER`、`ADMIN_PASS`、`KEEP`、`KEEP_TMP`、
`WAIT_SECS`、`REDIS_DISKLESS_DELAY`（默认 0）。

协议要点（从代码读取，脚本据此断言）：

- `GET /api/auth/session` 发 `saopanel_csrf`；setup/login/delete/backup 都回填
  `X-CSRF-Token`（双提交）。
- 读面只需登录；两个写面（`DELETE .../keys/{key}`、`POST .../backups`）是
  admin + CSRF，BFF 自己签 approval（`internal/api/nodes_redis.go`）。
- `DELETE` 成功返回 **200** + `{"deleted":true}`；`POST backups` 成功返回
  **200** + `{name,size,sha256,created_at}`，不是 202。
- 下载路由是 `GET /api/v1/redis/backups/{name}/download`；HEAD/GET 都支持。
- 密码只从 `<root>/data/redis/redis.pass` 读，且要求 0600；agent 以
  `REDISCLI_AUTH` 传给包内 `redis-cli`（`internal/redisctl/client.go`）。
- 备份目录是 `<root>/state/backups/redis`（`redisctl.BackupDir`）。

## 4 结果 A：`saopanel:formal-latest` 全流程（33/33 PASS）

```text
$ ADMIN_PASS='p4e-Redis-Accept-2026' ./scripts/accept-p4-redis.sh
EXIT=0
REDIS E2E PASS (33 checks, 0 failed, 0 notes) image=saopanel:formal-latest
cleanup: removed container p4e-redis and volume p4e-redis-root
```

| # | step | expected | actual | verdict |
|---:|---|---|---|---|
| 1 | docker run | container up | up（port 18089） | PASS |
| 2 | container health | 200 + nodes_online≥1 | 200 online=1 | PASS |
| 3–6 | session / setup / login / session | 200 | 200，role=admin | PASS |
| 7 | docker create source | created | `redis:7-alpine` | PASS |
| 8 | copy redis binaries | 2 files | 2 files → `apps/redis/current/sbin` | PASS |
| 9 | binary mode/content | 755 + sha | 755 + sha 一致 | PASS |
| 10 | redis-server --version | v7.x | 7.4.12 | PASS |
| 11 | ldd dependencies | no missing | 无 `not found`，用面板 libssl/libcrypto | PASS |
| 12 | runtime directories | 2770/0770/0700 | 2770/0770/0700 | PASS |
| 13 | write redis.pass | 0600 redis:redis | 0600 redis:redis（64 hex） | PASS |
| 14 | redis-server start | PONG | PONG（socket，port=0，delay=0） | PASS |
| 15 | redis-cli -a ping | PONG | PONG | PASS |
| 16 | socket ownership | redis:saopanel-db 770 | redis:saopanel-db 770 | PASS |
| 17 | `GET /api/v1/redis/status` | 200 ok | 200 7.4.12 dbsize=0 | PASS |
| 18 | `GET /api/v1/redis/keys?match=*` | 200 | 200 count=0 | PASS |
| 19 | redis-cli SET `p4e:key` | OK | OK | PASS |
| 20 | keys lists `p4e:key` | yes | yes count=1 | PASS |
| 21 | `GET /api/v1/redis/keys/p4e%3Akey` | 200 value=hello | 200 value=hello type=string | PASS |
| 22 | DELETE 无 CSRF（负向） | 403 csrf_invalid | 403 csrf_invalid | PASS |
| 23 | DELETE confirm 错（负向） | 422 | 422 args_invalid（BFF 拦截） | PASS |
| 24 | 负向删除后 key 仍在 | EXISTS=1 | EXISTS=1 | PASS |
| 25 | `DELETE .../keys/p4e%3Akey?confirm=p4e%3Akey` | 200 deleted=true | 200 deleted=true | PASS |
| 26 | key 真被删除 | EXISTS=0 | EXISTS=0（redis-cli 交叉验证） | PASS |
| 27 | `POST /api/v1/redis/backups` | 200/202 | 200 `redis-20261205-172635.rdb` 172 B | PASS |
| 28 | `GET /api/v1/redis/backups` | 200 含产物 | 200 count=1 | PASS |
| 29 | HEAD 下载 | 200 + Content-Length | 200 len=172，octet-stream | PASS |
| 30 | GET 下载 | 200 + sha + REDIS | 200 172 B，sha 一致，magic=REDIS | PASS |
| 31 | 备份文件落盘 | saopanel:saopanel 0600 | saopanel:saopanel 0600 | PASS |
| 32 | redis shutdown | socket 消失 | socket absent | PASS |
| 33 | 停 Redis 后 status | 503 fail-closed | 503 `redis_unavailable` | PASS |

### 4.1 关键响应与值

- status：`data.version=7.4.12`、`dbsize=0`、`maxmemory=0`、
  `maxmemory_policy=noeviction`、`aof_enabled=false`、`save=""`。
- keys（写 key 前）：`{"ok":true,"data":{"cursor":"0","keys":[],"count":0},…}`。
  写入后 `count=1`，列表含 `p4e:key`。
- value：`{"key":"p4e:key","type":"string","ttl":-1,"memory_usage":72,
  "length":5,"value":"hello","truncated":false}`。
- delete：`{"ok":true,"data":{"deleted":true},…}`；随后 `EXISTS p4e:key` = 0。
- backup：`name=redis-20261205-172635.rdb`、`size=172`、
  `sha256=7923156e2b6dc6d80f6ea802749595c19ce4789f354e76b444e1a99a4098d95e`。
- list：`count=1`，同名产物。
- HEAD：`200`、`Content-Length: 172`、`Content-Type: application/octet-stream`、
  `Content-Disposition: attachment; filename=redis-20261205-172635.rdb`。
- GET：172 B，`head -c 5` = `REDIS`，下载 sha256 与 POST 返回的 sha256 完全一致。
- 落盘：`/opt/saopanel/state/backups/redis/redis-20261205-172635.rdb`
  `saopanel:saopanel 0600`。
- 权限：`/run/saopanel/redis` `redis:saopanel-db 2770`；
  `/opt/saopanel/data/redis` `redis:saopanel-db 0770`；
  `redis.pass` `redis:redis 0600`；socket `redis:saopanel-db 770`。
- 停止后：`GET /api/v1/redis/status` → `503`，
  `{"ok":false,"error":{"code":"redis_unavailable","message":"Redis 未运行或 socket 不可用"}}`。

## 5 结果 B：保留卷重跑（33/33 → 32/32）

```text
$ KEEP=1 ADMIN_PASS='p4e-Redis-Accept-2026' ./scripts/accept-p4-redis.sh
REDIS E2E PASS (33 checks, 0 failed, 0 notes) image=saopanel:formal-latest
cleanup: kept container p4e-redis and volume p4e-redis-root (KEEP=1)

$ KEEP=1 ADMIN_PASS='p4e-Redis-Accept-2026' ./scripts/accept-p4-redis.sh
REDIS E2E PASS (32 checks, 0 failed, 0 notes) image=saopanel:formal-latest
cleanup: kept container p4e-redis and volume p4e-redis-root (KEEP=1)
```

第二轮首行是 `docker run (reused)`，`setup_required=false`，直接 login；32 = 33 −
`POST /api/auth/setup`。第二轮备份 `redis-20261205-172659.rdb` 172 B、
sha256 `69faeba3ae2bd2a353f34ec30d2e132158281f5dc75bbf1dfc88aaf539a5980e`，
下载 sha 一致。两轮结束后手动 `docker rm -f p4e-redis && docker volume rm
p4e-redis-root`；`docker ps -a` / `docker volume ls` 无残留。

默认成功路径（不带 `KEEP`）也实测：

```text
REDIS E2E PASS (33 checks, 0 failed, 0 notes)
cleanup: removed container p4e-redis and volume p4e-redis-root
$ docker ps -a --filter name=p4e-redis      # 空
$ docker volume ls --filter name=p4e-redis  # 空
```

## 6 失败项与未验证边界

### 6.1 已复现失败：默认 `repl-diskless-sync-delay=5` 让备份 504

用脚本的默认 fixture 值 5（Redis 7 默认）复跑：

```text
$ REDIS_DISKLESS_DELAY=5 ./scripts/accept-p4-redis.sh
| 27 | POST /api/v1/redis/backups | 200/202 | 504 | FAIL |
     {"ok":false,"error":{"code":"upstream_timeout","message":"the node agent did not answer in time"}}
| 28 | GET /api/v1/redis/backups | 200 contains artifact | 200 listed=no | FAIL |
     {"ok":true,"data":{"backups":[],"count":0},"error":null,"request_id":"req_2201d7531a570344"}
| 29 | HEAD backup download | 200 + Content-Length | skipped | NOTE |
| 30 | GET backup download   | 200 bytes + sha + REDIS | skipped | NOTE |
REDIS E2E FAIL (32 checks, 2 failed, 2 notes)
```

面板日志同一请求：`path=/api/v1/redis/backups status=504 dur_ms=5001`。原因是
BFF 的同步 HTTP client 固定 5s，而 Redis 默认 diskless sync 先等 5s；agent 的
请求上下文在 BFF 超时后取消（`exec.CommandContext`），备份没有发布，因此列表为 0，
没有留下“API 说失败、文件却在”的半成品。这是**真实语义失败**，不是脚本误判。

本次 fixture 显式 `--repl-diskless-sync-delay 0` 后，同一路由 200、172 B、
下载 sha 一致。是否应在真实 Redis 包配置里设 0，或把 `/api/v1/redis/backups`
改成 node job + 轮询（与长任务口径一致），需要 lead 决策；本任务只记录，未改代码。
**在未设置该参数的真实 Redis 上，面板的备份按钮很可能稳定 504。**

### 6.2 未验证项（不得表述为“Redis 全部完成”）

- **真实 Redis 包安装路径**：未走 appstore manifest、`runtime_directory`、
  systemd unit、真实 `redis.conf`/ACL/AOF；`apps/redis/current` 是脚本创建的
  普通目录，不是包版本树 + symlink。
- **持久化**：本次 `--save "" --appendonly no`；未测 AOF/RDB 重启保留、
  `CONFIG GET save` 非空、`redis_busy` 409 并发备份。
- **TLS**：未测 Redis TLS / stunnel / 证书；只走 Unix socket。
- **Cluster/Sentinel/主从复制**：未测；单机单实例。
- **远程节点**：`/api/v1/redis/*` 只经本机 node 代理；未测 `nodes/{id}` 跨节点
  Redis，也未测多节点路由。
- **UI**：只测 HTTP API，未跑 `/redis` 页面、浏览器或移动端。
- **下载完整性**：HEAD + 完整 GET + sha + `REDIS` magic 已测；未测 Range/断点续传。
- **大数据集**：只测 172 B 的空库备份；即使 `delay=0`，BFF 的 5s 同步预算对
  大 RDB 仍是风险（备份是同步代理，不是 node job + 轮询）。
- **资源受限**：未在 1C1G/内存上限环境跑；容器未设 `vm.overcommit_memory=1`。
- **角色矩阵**：只测 admin；未测 operator/viewer 对写面的 403（代码是 admin gate，
  `nodes_admin_gate_test.go` 有单测，但本 E2E 未覆盖）。
- **密码 argv**：启动使用 `--requirepass`，密码在容器内 `redis-server` argv 中
  短暂可见；宿主侧 `docker exec` 不携带密码（stdin 写文件，容器内读文件），
  真实包应使用 0600 `redis.conf`。这是 fixture 与真实安装的差异。
- **内存告警**：容器未设 `vm.overcommit_memory=1`，启动打印 jemalloc 告警；
  172 B 备份不受影响，大数据集未验证。
- **镜像来源**：`saopanel:formal-latest` 是本工作区 16:52 的构建；本次没有从
  `deploy/Dockerfile` 从零重建，也没有证明镜像内嵌前端与当前 `web/src` 一致。

## 7 脚本断言的可复现性

脚本把每一步写成 `PASS/FAIL/NOTE` 行并返回非零退出码；失败时保留容器/卷供
`docker logs` 检查（`cleanup: kept ... (failed run)`），成功且 `KEEP=0` 时删除。
`KEEP=1` 强制要求 `ADMIN_PASS`，避免随机密码把复用卷锁死。关键断言均为
“API + 真实 Redis 交叉验证”：

- keys/value 不只看 200，还用 `redis-cli EXISTS`/`GET` 侧证。
- delete 返回 `deleted=true` 后必须 `EXISTS=0`。
- backup 的 `size`/`sha256` 必须与下载字节、`head -c 5 == REDIS` 一致。
- 停 Redis 后 status 必须 503 `redis_unavailable`，不允许静默成功。

原始日志在验收期间位于 `.p4e-redis-*.log`/`/tmp/accept-p4e-redis.*`，验收后已删除，
未提交；上表为脚本输出原文（只对过长的 sha 前缀做过展示裁剪，§4.1 保留完整 sha）。

---

## 2026-12-05 BFF 超时修复复验

发现：Redis 默认 `repl-diskless-sync-delay=5` 与 BFF 固定 5s 预算冲突，备份 504。
修复：`bff.ProxyRequest.Timeout` 按调用设置；Redis backup 15min、同步 image pull 2min；
`Client.http` 全局 Timeout 置 0，预算由每次请求 context 承担。

复验（当前树运行时镜像 `saopanel:p4-redis-timeout`，`REDIS_DISKLESS_DELAY=5`）：

```text
POST /api/v1/redis/backups -> 200 redis-20261205-175336.rdb (172B)
REDIS E2E PASS (33 checks, 0 failed, 0 notes)
```

仍存在的硬上限：agent `WriteTimeout: 30s`，超过 30s 的备份/pull 仍会失败；真正长任务应改
node job + 轮询。

---

## 2026-12-05 `formal-latest`（含 BFF timeout 修复）复跑

镜像 `saopanel:formal-latest` 重建为 `e7e04e1f6f76`（17:58Z）。用默认 Redis
`repl-diskless-sync-delay=5`：

```text
REDIS_DISKLESS_DELAY=5
REDIS E2E PASS (33 checks, 0 failed, 0 notes) image=saopanel:formal-latest
```

`accept-p4.sh` 同镜像 `SMOKE PASS (skips=0)` 24/24。

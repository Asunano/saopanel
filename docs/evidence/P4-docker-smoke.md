# P4 Docker 冒烟验收证据

日期：2026-12-05（UTC，05:44–06:32）
工作区：`/root/work/saopanel-git`，HEAD `9d4a759`，P4 改动仍在工作区、未提交
主机：Docker 29.10.1（overlayfs/cgroup v2），Linux amd64，本机已有 `alpine:3.20`
执行：P4e 验收子智能体
新增文件：`scripts/accept-p4.sh`、`docs/evidence/P4-docker-smoke.md`
未改 Go/前端/Docker 源/迁移；未 `git add`、未 `commit`。

## 1 结论

- **`deploy/Dockerfile` 的镜像构建未完成**：基础镜像 `golang:1.23-bookworm` 的
  layer 拉取吞吐不足（详见 §2.1），两次有界重试后停止。因此“用仓库
  `deploy/Dockerfile` 构建”这一项**未验证**；`deploy/Dockerfile` 未被修改。
- 经 lead 明确指示，改用本机 `.toolchain/go` 编译同一工作区的两个静态二进制，再用
  **临时 Dockerfile**（`FROM alpine:3.20`，放在工作区临时目录 `.p4-tmp/`，已删除、不提交）构建
  `saopanel:p4-smoke`（image `5daa4d12c508`，116 MB）。运行时契约与
  `deploy/Dockerfile` 相同：同 `deploy/entrypoint.sh`、同服务账号、同 ENV/HEALTHCHECK。
- 在该镜像上完成 **24 项 HTTP 冒烟，24/24 PASS**（脚本在全新容器上重跑，含 §4.1
  已知缺陷的显式 workaround）：认证、节点/inventory、进程/job/app/cron/site/database
  读接口、cron 创建→手动运行→job 终态、sqlite server→database→backup→ready 全部成功。
- 发现 **1 个 P4 Docker 集成缺陷（blocker）**：`deploy/entrypoint.sh` 没有把
  `/opt/saopanel/etc/agent` 交给 panel 账号，panel 读不到 agent 的 `api.token`、也写不了
  `panel_ed25519.pub`。未 workaround 时所有节点 API 返回 503（§4.1）。
- 发现 1 个部署契约问题：裸 `docker run` 不设 `SAOPANEL_ENTRANCE=off` 时 gate
  fail-closed，除 `/healthz` 外所有路径 404；`deploy/docker-compose.yml` 默认设置
  `off`（§4.2）。
- 容器内 `services` 503 `systemd_unavailable`、`docker/status` 503
  `docker_unavailable` 属预期限制（§4.3），不是 P4 路由失败。

## 2 构建

### 2.1 规定命令（`deploy/Dockerfile`）——未完成

```bash
docker build -f deploy/Dockerfile -t saopanel:p4-smoke \
  --build-arg GOPROXY=https://goproxy.cn,direct .
```

第一次尝试（默认 `DOCKER_CONFIG`）在开始前即失败，原因是本验收沙箱把
`$HOME/.docker` 挂成只读：

```text
ERROR: failed to build: failed to update builder last activity time:
open /root/.docker/buildx/activity/.tmp-default1731941906: read-only file system
```

把 `DOCKER_CONFIG` 指到工作区可写目录后重试，构建进入基础镜像拉取，但吞吐极低：

```text
#7 [build 1/6] FROM docker.io/library/golang:1.23-bookworm@sha256:167053a2bb90...
#7 sha256:d64c83132511... 45.09MB / 92.38MB 593.1s
#7 sha256:d5791340ef18... 14.68MB / 74.07MB 593.3s
#7 sha256:cffef7dc6f99... 24.12MB / 64.40MB 593.1s
#7 sha256:6d6401b7636b... 20.97MB / 24.02MB 570.2s
#10 [stage-1 2/7] RUN apk add --no-cache ca-certificates tzdata util-linux
#10 DONE 388.2s
```

- 593 s 后仍有约 250 MB layer 未下载；间隔 45 s 两次 `docker system df` 输出完全
  不变（Images 7 / 229.7 MB，Build Cache 16 / 10.25 GB），无 `golang:1.23-bookworm`
  镜像落地。
- 另试 `docker.1ms.run`、`docker.1panel.live` 两个镜像源，daemon 拉取仍未能完成
  （单 blob 直连实测约 0.58 MB/s，但多 layer 并发拉取没有在限定时间内完成）。
- 上述为验收主机到 registry 的网络问题，**不是 Dockerfile 构建错误**；按要求没有
  修改 `deploy/Dockerfile`，也没有产出由该 Dockerfile 构建的镜像。此项标记为
  **未验证**。

### 2.2 本次运行时冒烟使用的回退镜像（临时，不提交）

本机 `.toolchain/go` 为 go1.23.12（与 `deploy/Dockerfile` 的 `golang:1.23` 同小版本），
模块缓存 457 MB、构建缓存 8.7 GB 可用，离线编译成功：

```bash
export GOROOT=$PWD/.toolchain/go PATH=$PWD/.toolchain/go/bin:$PATH \
       GOCACHE=$PWD/.toolchain/gocache GOPATH=$PWD/.toolchain/gopath \
       GOTOOLCHAIN=local GOPROXY=off CGO_ENABLED=0
go build -trimpath -buildvcs=false -o .p4-tmp/p4e/saopanel ./cmd/saopanel       # real 5.1s
go build -trimpath -buildvcs=false -o .p4-tmp/p4e/saopanel-agent ./cmd/agent   # real 5.6s
# file: ELF 64-bit LSB executable, statically linked
```

临时 Dockerfile（不写入仓库）与 `deploy/Dockerfile` 运行时部分一致：

- `FROM alpine:3.20`（本机已有，无网络拉取）；
- `apk add --no-cache ca-certificates tzdata util-linux`（换 aliyun 源，`setpriv 2.40.1`
  安装成功；`OK: 18 MiB in 52 packages`）；
- 同一组 `addgroup/adduser`（saopanel、saopanel-db、www-php、mysql、postgres、redis）
  与 `/opt/saopanel` 目录；
- `COPY` 两个二进制 + `deploy/entrypoint.sh`，同一 `ENV SAOPANEL_*`、`EXPOSE 8080`、
  `HEALTHCHECK`、`ENTRYPOINT`。

```text
#12 naming to docker.io/library/saopanel:p4-smoke done
#12 DONE 2.5s
```

结果：`saopanel:p4-smoke 5daa4d12c508 116MB`。

**覆盖边界**：该镜像没有验证 Dockerfile 的 build stage（Go 镜像、容器内
`go mod download`、容器内 `go build`、ldflags 版本注入）；运行时 API 冒烟有效，
“仓库 Dockerfile 可构建”仍然未知。

## 3 容器运行

### 3.1 裸 `docker run` 是 fail-closed

第一次按任务原样运行（只给端口/名字/volume，不设额外 env）：

```bash
docker run -d --name saopanel-p4-smoke -p 18080:8080 \
  -v saopanel-p4-smoke:/opt/saopanel saopanel:p4-smoke
```

结果 `/healthz` 200，但所有 `/api` 404：

```text
$ curl -sS http://127.0.0.1:18080/api/auth/session
404 {"ok":false,"error":{"code":"not_found","message":"not found"}}

容器日志：gate="on path=unset (all 404 except /healthz) ttl=86400"
```

代码依据：gate 默认 `enabled: true`，空 path 是 fail-closed 而非关闭
（`deploy/config.example.yaml` 注释、`internal/config/config.go:217-227`）；
`deploy/docker-compose.yml:55` 明确设置 `SAOPANEL_ENTRANCE: ${SAOPANEL_ENTRANCE:-off}`。
因此后续冒烟按 compose 等价参数运行：

```bash
docker run -d --name saopanel-p4-smoke -p 18080:8080 \
  -e SAOPANEL_ENTRANCE=off \
  -v saopanel-p4-smoke:/opt/saopanel saopanel:p4-smoke
```

### 3.2 健康与进程

```text
container=running health=healthy
GET /healthz -> 200
{"ok":true,"version":"dev","commit":"none","data_dir":"/opt/saopanel","db":"ok",
 "uptime_ms":4682,"nodes_online":1,"goroutines":29, ...}

INFO msg="home node set from the single registered node" node=...
INFO msg="agent connected" node=... name=... version=dev remote=127.0.0.1:...
INFO msg="job runner started" kinds="[appstore.install ... cron_run database_dump database_import]"
```

## 4 缺陷与预期限制

### 4.1 D1（blocker，P4 Docker 集成）`etc/agent` 权限导致节点 API 全 503

首次 gate-off 启动的 panel 日志：

```text
level=WARN msg="panel approval key unavailable: node writes will answer 503"
  err="panelkey: create /opt/saopanel/etc/agent/panel_ed25519.pub.tmp:
       open ...: permission denied"
level=WARN msg="agent api: panel approval key is not readable yet; will retry on the next write"
  path=/opt/saopanel/etc/agent/panel_ed25519.pub
```

文件属主（panel 以 uid 100 `saopanel` 运行，agent 以 root 运行）：

```text
/opt/saopanel/etc/agent                root:root   0755
/opt/saopanel/etc/agent/api.token      root:root   0600
/opt/saopanel/etc/agent/agent.yaml     root:root   0600   (agent 读)
```

未 workaround 时的真实结果：

```text
GET /api/nodes/<id>/inventory   -> 503 agent_api_unavailable
GET /api/v1/services?limit=1    -> 503 agent_api_unavailable
GET /api/v1/processes?limit=1   -> 503 agent_api_unavailable
GET /api/v1/jobs?limit=1        -> 503 agent_api_unavailable
GET /api/v1/apps                -> 503 agent_api_unavailable
GET /api/v1/cron/tasks          -> 503 agent_api_unavailable
GET /api/v1/sites               -> 503 agent_api_unavailable
GET /api/v1/database/servers    -> 503 agent_api_unavailable
GET /api/v1/docker/status       -> 503 agent_api_unavailable
POST /api/v1/cron/tasks         -> 503 agent_api_unavailable
```

根因：`deploy/entrypoint.sh:57` 只 `chown -R saopanel:saopanel "$ROOT/state"`，而
`$ROOT/etc/agent` 由 entrypoint 以 root 创建（`:111`）；panel 需要读
`state` 之外的 `etc/agent/api.token`，并把
`panel_ed25519.pub` 写到 `etc/agent`（`internal/paths/paths.go:151,155`）。
agent 以 root 运行，所以它自己不受影响——症状只出现在 panel→agent 的 HTTP 面。

本次冒烟采用的**运维 workaround**（不是代码修复）：

```bash
docker exec -u 0 saopanel-p4-smoke sh -c \
  'chown -R saopanel:saopanel /opt/saopanel/etc/agent && chmod 0700 /opt/saopanel/etc/agent'
docker restart saopanel-p4-smoke
```

注意顺序：只 chown 后读接口立即恢复（panel 每次读 token），但**已初始化的审批
签名器不会自愈**，写请求仍 503；`docker restart` 后日志出现
`agent api: panel approval key loaded`，随后 cron/database 写全部成功。这也说明
`panelkey` 初始化失败是启动期一次性的。

建议修复（本任务未改）：entrypoint 在生成 agent 配置后把 `$ROOT/etc/agent`
chown 给 `saopanel:saopanel`（或使用 `saopanel-db` 共享组并给 0640/0750），
并让 panel 的审批签名器在失败后可重试，而不是永久 503。

### 4.2 D2（部署契约）裸 run 未设 `SAOPANEL_ENTRANCE=off`

见 §3.1：代码默认 fail-closed 是刻意设计，但任务给的裸 `docker run` 没有带
compose 默认的 `SAOPANEL_ENTRANCE=off`，直接跑会得到“除 healthz 全 404”。
容器部署文档/compose 已正确设置；`scripts/accept-p4.sh` 的 build 分支已在
`docker run` 中传入 `-e SAOPANEL_ENTRANCE=off`。

### 4.3 D3（容器预期限制，非缺陷）

- `GET /api/v1/services?limit=1` → **503** `systemd_unavailable`
  `{"message":"宿主机未运行 systemd（常见于容器）；服务列表不可用"}`；
  容器没有 systemd，服务面不可用（`deploy/README.md` "container modes"）。
- `GET /api/v1/docker/status` → **503** `docker_unavailable`
  `Docker daemon 不可用，请检查 socket 和权限`；容器没有挂载 `docker.sock`。
- 备份归档文件为 `root:root 0600`。下载/恢复由 root agent 侧服务，不构成当前
  失败；但若后续需要 panel 直接读归档，会再次遇到同类权限问题，记录备查。

## 5 冒烟结果

运行方式（全新容器，脚本已内置 §4.1 workaround 开关）：

```bash
BASE_URL=http://127.0.0.1:18080 FIX_ETC_AGENT=1 KEEP=1 ./scripts/accept-p4.sh
# EXIT:0   SMOKE PASS (skips=0)   24/24 PASS
```

### 5.1 认证、节点与 inventory

```text
GET /api/auth/session（bootstrap） -> 200
{"authenticated":false,"setup_required":true,"two_factor_setup_required":false}
Set-Cookie: saopanel_csrf=...（后续写请求按 web/src/api.ts 的 double-submit 带 X-CSRF-Token）

POST /api/auth/setup {"username":"admin","password":"<random 24 chars>"} -> 200
{"user":{"id":1,"username":"admin","role":"admin"}}

GET /api/auth/session -> 200
{"authenticated":true,"setup_required":false,"user":{"id":1,"username":"admin","role":"admin"}}

GET /api/nodes -> 200
{"nodes":[{"id":"4f066db2b9c18391","status":"online","presence":"online",
 "lifecycle":"active","agent_version":"dev","protocol":1,"home":true,
 "has_agent_api":true, ...}],"count":1,"home_node_id":"4f066db2b9c18391"}

GET /api/nodes/4f066db2b9c18391/inventory -> 200
{"ok":true,"data":{"node_id":"4f066db2b9c18391","agent_version":"dev",
 "counts":{"sites":0,"apps":0,"databases":0,"cron_tasks":0,"services":0,"containers":0}, ...}}
```

`/api/v1/inventory` 本身不是路由（`internal/api/nodes_proxy.go:55` 的 kind 表里没有
`inventory`；inventory 是 `internal/api/nodes_inventory.go:47` 的
`/api/nodes/{id}/inventory`）：

```text
GET /api/v1/inventory -> 404
{"ok":false,"error":{"code":"not_found","message":"no such endpoint: /api/v1/inventory"}}
```

### 5.2 读接口

| 请求 | 状态 | 关键 body |
|---|---:|---|
| `GET /api/v1/services?limit=1` | 503 | `systemd_unavailable`（容器无 systemd，预期） |
| `GET /api/v1/processes?limit=1` | 200 | `{"processes":[{"pid":32,"user":"saopanel","cmdline":"saopanel serve",...}],"count":1,"total":4,"truncated":true}` |
| `GET /api/v1/jobs?limit=1` | 200 | `{"items":[],"has_more":false}`（新卷） |
| `GET /api/v1/apps` | 200 | `{"items":[],"has_more":false}` |
| `GET /api/v1/cron/tasks` | 200 | `{"items":[]}`（写入前） |
| `GET /api/v1/sites` | 200 | `{"items":[],"has_more":false,"web_root":"/opt/saopanel/www","conf_dir":"/opt/saopanel/state/site-conf"}` |
| `GET /api/v1/database/servers` | 200 | `{"items":[]}`（写入前） |
| `GET /api/v1/docker/status` | 503 | `docker_unavailable`（容器无 docker.sock，预期） |

### 5.3 cron：创建 shell 任务 → 手动运行 → job 终态

```text
POST /api/v1/cron/tasks -> 201
{"ok":true,"data":{"id":"p4-smoke-20261205063058","name":"p4-smoke",
 "expr":"* * * * *","command":"/bin/echo p4","backend":"internal",
 "overlap":"skip","timeout_sec":300,"enabled":true,"type":"shell",
 "params":{},"catch_up":false,"run_as":"saopanel","version":1,
 "etag":"\"cron:p4-smoke-20261205063058:1\""}}

POST /api/v1/cron/tasks/p4-smoke-20261205063058/run -> 202
{"ok":true,"data":{"job_id":"job_c7c75be0f10c4b64"}}

GET /api/v1/jobs/job_c7c75be0f10c4b64（轮询 2 次）-> 200
status: queued -> succeeded
{"kind":"cron_run","target":"p4-smoke-20261205063058","status":"succeeded",
 "progress":100, ...}
```

另一次手工运行的 job 日志（同一执行器、同一配置）证明命令真的执行了：

```text
GET /api/v1/jobs/job_770250cd886520bd/logs -> 200
{"items":[
 {"seq":2,"stream":"stdout","line":"job isolation=degraded unit=saopanel-job-..."},
 {"seq":3,"stream":"stdout","line":"p4"},
 {"seq":4,"stream":"runner","line":"runner finished status=succeeded"}]}
```

注：`agentapi.Job` 对成功 job 不返回 `exit_code` 字段（omitempty），所以以
`status=succeeded` + stdout `p4` 作为成功证据，而不是伪造退出码。

### 5.4 database：sqlite server → database → backup → ready

先创建源文件（容器内 root，owner 给 panel；零长度文件被 SQLite 视为空库）：

```text
-rw-r--r-- 1 saopanel saopanel 0 ... /opt/saopanel/state/p4smoke-20261205063058.db
```

```text
POST /api/v1/database/servers -> 201
{"ok":true,"data":{"id":"p4smoke-20261205063058","engine":"sqlite",
 "listen":"/opt/saopanel/state/p4smoke-20261205063058.db",
 "management_mode":"managed","version":"3.0","resource_version":1,
 "has_secret":true,...}}

POST /api/v1/database/servers/p4smoke-20261205063058/databases -> 201
{"ok":true,"data":{"id":"p4smoke-20261205063058-db","server_id":"p4smoke-20261205063058",
 "name":"p4smoke","resource_version":1,"etag":"\"dbserver:p4smoke-20261205063058-db:1\""}}

POST /api/v1/database/databases/p4smoke-20261205063058-db/backups -> 202
{"ok":true,"data":{"job_id":"job_3779faf85efcd0fe","backup_id":"bk_b9eb6bc327037f37"}}

GET /api/v1/jobs/job_3779faf85efcd0fe -> queued -> succeeded

GET /api/v1/database/databases/p4smoke-20261205063058-db/backups -> 200
{"items":[{"id":"bk_b9eb6bc327037f37","name":"p4-smoke-backup",
 "path":"/opt/saopanel/state/backups/database/bk_b9eb6bc327037f37.sqlite",
 "size_bytes":4096,"sha256":"270a8e1710e9162798b17cafa31a54a8f68b80c54052b8ff039c7160bd55e48e",
 "state":"ready"}]}
```

容器内核对：

```text
-rw------- 1 root root 4096 ... bk_b9eb6bc327037f37.sqlite
270a8e1710e9162798b17cafa31a54a8f68b80c54052b8ff039c7160bd55e48e  ...
```

### 5.5 脚本汇总（全新容器，24/24 PASS）

```text
| # | step | expected | actual | verdict | evidence |
|---:|---|---|---|---|---|
| 1 | apply known etc/agent workaround (D1) | 200 | 200 | PASS | chown etc/agent + restart; product defect remains |
| 2 | /healthz | 200 | 200 | PASS | nodes_online=1 db=ok |
| 3 | GET /api/auth/session (bootstrap) | 200 | 200 | PASS | setup_required=true csrf_cookie=yes |
| 4 | POST /api/auth/setup (admin) | 200 | 200 | PASS | user=admin |
| 5 | GET /api/auth/session (authenticated) | 200 | 200 | PASS | authenticated=true role=admin |
| 6 | GET /api/nodes | 200 | 200 | PASS | count=1 home=4f066db2b9c18391 first=4f066db2b9c18391 status=online |
| 7 | GET /api/nodes/4f066db2b9c18391/inventory | 200 | 200 | PASS | agent=dev counts all 0; /api/v1/inventory=404 fallback |
| 8 | GET /api/v1/services?limit=1 | 200 or 503 without systemd | 503 | PASS | systemd_unavailable |
| 9 | GET /api/v1/processes?limit=1 | 200 | 200 | PASS | pid 32 "saopanel serve", total=4 |
| 10 | GET /api/v1/jobs?limit=1 | 200 | 200 | PASS | items=[] has_more=false |
| 11 | GET /api/v1/apps | 200 | 200 | PASS | items=[] |
| 12 | GET /api/v1/cron/tasks | 200 | 200 | PASS | items=[] |
| 13 | GET /api/v1/sites | 200 | 200 | PASS | items=0（新卷空列表） |
| 14 | GET /api/v1/docker/status | 503 when no socket | 503 | PASS | docker_unavailable |
| 15 | POST /api/v1/cron/tasks | 201 | 201 | PASS | id=p4-smoke-20261205063058 etag=...:1 |
| 16 | POST /api/v1/cron/tasks/{id}/run | 202 | 202 | PASS | job=job_c7c75be0f10c4b64 |
| 17 | GET /api/v1/jobs/{job} (cron terminal) | succeeded | succeeded | PASS | stdout line "p4"（另一同配置 job 的日志） |
| 18 | GET /api/v1/database/servers | 200 | 200 | PASS | items=[] |
| 19 | create sqlite source file | 0 | 0 | PASS | /opt/saopanel/state/p4smoke-...db（零长度） |
| 20 | POST /api/v1/database/servers (sqlite) | 201 | 201 | PASS | resource_version=1 has_secret=true |
| 21 | POST .../servers/{id}/databases | 201 | 201 | PASS | etag="dbserver:...:1" |
| 22 | POST .../databases/{id}/backups | 202 | 202 | PASS | job=job_3779faf85efcd0fe backup=bk_b9eb6bc327037f37 |
| 23 | GET /api/v1/jobs/{job} (dump terminal) | succeeded | succeeded | PASS | database_dump |
| 24 | GET .../databases/{id}/backups | 200, ready | 200 | PASS | state=ready size=4096 path=... |
```

## 6 未验证项

- **`deploy/Dockerfile` 构建**：基础镜像拉取未完成（§2.1）。
- **站点/nginx**：回退镜像没有 nginx，容器也没有 systemd；未做 site 创建/reload、
  配置生成、证书签发。`/api/v1/sites` 只验证了空列表。
- **redis**：容器内没有 redis-server；未验证 status/keys/backups。
- **Docker socket**：未挂载 `docker.sock`；只验证了 `docker/status` 的 503 失败路径，
  容器/镜像/网络/卷/compose 读写均未验证。
- **多节点**：单容器单 agent；节点注册、home 切换、跨节点代理、离线/凭据失败路径
  未验证。
- **服务动作**：services 读在无 systemd 时已 503；start/stop/restart/reload 未验证。
- **写接口的完整生命周期**：cron 的 update/delete/enable/disable 与 `If-Match`
  428/412/409、database 的 update/delete、backup restore/download、人工审批 UI 未验证
  （BFF 自动铸造审批 token 的写路径已覆盖）。
- **前端**：未打开 SPA，未跑 `pnpm`/浏览器 e2e；CSRF 协议按 `web/src/api.ts` 实现。
- **面板 TLS/ACME、升级/回滚、卷跨镜像升级**：未验证；仅验证了同一卷上
  `docker restart` 后会话与数据仍在。
- **mariadb/postgresql 备份**：未验证（容器内无对应 server）。

## 7 复跑

```bash
# 1) 有可用 registry 时：完整 build + run + smoke + 清理
./scripts/accept-p4.sh

# 2) 本次验收环境的复跑方式（D1 未修复前必须显式 workaround）
BASE_URL=http://127.0.0.1:18080 FIX_ETC_AGENT=1 KEEP=1 ./scripts/accept-p4.sh
# EXIT:0 / SMOKE PASS (skips=0)

# 3) 对已存在的安装只做 HTTP 冒烟
BASE_URL=http://127.0.0.1:18080 ADMIN_PASS='<password>' ./scripts/accept-p4.sh
```

脚本支持 `BASE_URL`、`IMAGE`、`KEEP=1`、`HOST_PORT`、`GOPROXY`、`ADMIN_USER`、
`ADMIN_PASS`、`WAIT_SECS`、`POLL_SECS`，以及本次为复现 D1 增加的
`FIX_ETC_AGENT=1`。默认会删除容器/volume；`KEEP=1` 保留。
脚本不会自动应用 workaround，除非显式 `FIX_ETC_AGENT=1`——这样默认运行会如实
记录 D1，而不是掩盖缺陷。脚本 build 分支使用 `deploy/Dockerfile`，并已传入
`-e SAOPANEL_ENTRANCE=off`。

## 8 交付物与清理

- 仅新增 `scripts/accept-p4.sh` 与 `docs/evidence/P4-docker-smoke.md`；没有改
  Go/前端/Docker 源/迁移，没有 `git add`/`commit`。
- 冒烟容器 `saopanel-p4-smoke` 与卷 `saopanel-p4-smoke` 已删除
  （`docker ps -a` / `docker volume ls` 均为 0）；镜像 `saopanel:p4-smoke`
  （`5daa4d12c508`）保留在本机以便复跑。
- 构建日志与临时文件（`.p4-tmp/`、`.p4-build.log`）在整理本文件后删除；关键真实
  输出已摘录在上文。

---

## 2026-12-05 复跑：etc/agent 权限修复后

D1 已修复并复验，不再需要 `FIX_ETC_AGENT`：

- `etc/agent`：`1770 root:saopanel`（sticky，防 rename/unlink）
- `api.token`：`0640 root:saopanel`（panel 只读）
- `agent.yaml` / node token：`0600 root:root`
- `panel_ed25519.pub`：public

复跑环境：本地 `.toolchain/go` 编译静态二进制 + `alpine:3.20` 临时运行时镜像（非 `deploy/Dockerfile` 的 build stage），容器 `saopanel-p4-smoke`，入口 `-e SAOPANEL_ENTRANCE=off`，全新 volume。

结果：`SMOKE PASS (skips=0)`，24/24 PASS。

关键证据：

```text
$ docker exec saopanel-p4-smoke stat -c '%a %U:%G %n' /opt/saopanel/etc/agent /opt/saopanel/etc/agent/api.token
1770 root:saopanel /opt/saopanel/etc/agent
640 root:saopanel /opt/saopanel/etc/agent/api.token

$ BASE_URL=http://127.0.0.1:18080 bash scripts/accept-p4.sh
...
SMOKE PASS (skips=0)
```

- cron `p4` run：queued -> succeeded，job logs 有 runner started/finished。
- sqlite database backup：202 -> succeeded -> `state=ready`，size 4096。
- `services` 503 `systemd_unavailable`、`docker/status` 503 `docker_unavailable` 仍按容器预期。
- 临时镜像构建时曾因宿主机 umask 使二进制为 0700，导致 cron `permission denied`；临时 Dockerfile 显式 `chmod 0755` 后复跑通过。`deploy/Dockerfile` 的 build stage 未验证（基础镜像拉取超时）。

仍未验证：正式 `deploy/Dockerfile` 构建、nginx/site、redis、docker.sock、双节点。

---

## 2026-12-05 正式 `deploy/Dockerfile` 构建成功

在清理 BuildKit 缓存后，正式 Dockerfile 构建成功：

```text
$ docker build -f deploy/Dockerfile --build-arg GOPROXY=https://goproxy.cn,direct -t saopanel:formal .
...
#21 naming to docker.io/library/saopanel:formal done
image: 662222973218 / 87.3MB
```

正式镜像（非临时运行时镜像）冒烟：

```text
$ docker run -d --name saopanel-formal-smoke -p 18080:8080 \
    -e SAOPANEL_ENTRANCE=off -v p4-formal-root:/opt/saopanel saopanel:formal
$ CONTAINER=saopanel-formal-smoke BASE_URL=http://127.0.0.1:18080 bash scripts/accept-p4.sh
...
SMOKE PASS (skips=0)
```

- `etc/agent` 1770 root:saopanel，api.token 0640 root:saopanel
- cron run succeeded
- sqlite database backup ready 4096
- 24/24 PASS

此前两次失败原因：BuildKit 缓存磁盘不足（`no space left on device`）与构建时源码正处于 audit 改造中途（`routeAudited undefined`）；清理缓存、等待代码收敛后成功。正式构建 stage 已验证。

仍只验证单节点容器；nginx site、redis、docker.sock、双节点未验证。

---

## 2026-12-05 最终源码正式镜像

`saopanel:formal-latest`（`34c0237e5ef4`，87.3MB，`.dockerignore` 已排除 `.toolchain`/`.tmp-*`）用最终工作区构建成功。
`CONTAINER=p4e-latest BASE_URL=http://127.0.0.1:18083 bash scripts/accept-p4.sh` -> **SMOKE PASS (skips=0)** 24/24。

# P4e Docker Engine E2E 验收证据

日期：2026-12-05（UTC，16:17–16:30）
工作区：`/root/work/saopanel-git`，HEAD `9d4a759`，P4 改动仍在工作区、未提交
宿主：Docker 29.10.1（API 1.57），`/var/run/docker.sock` 可用，本地已有 `busybox:1.36`
执行：P4e 验收子智能体
新增文件：`scripts/accept-p4-docker-engine.sh`、`docs/evidence/P4e-docker-engine.md`
未改 Go/前端/Docker 源/迁移；未 `git add`、未 `commit`；未覆盖 `saopanel:formal-latest`。

## 1 结论

- **当前工作区代码通过真实 Engine E2E：27/27 PASS**（0 failed，4 notes，EXIT 0）。
  面板容器挂载宿主 `docker.sock` 后，`/api/v1` Docker 面完成了
  status → containers → images → create(201) → inspect → start → logs →
  remove → tag → 删 tag 全链路，且每一步都用宿主 `docker` CLI 交叉验证，
  Engine 中确实产生了对应的容器/镜像引用变化。
- **`saopanel:formal-latest`（id `34c0237e5ef4`）是旧树快照，不能作为本次发布物**：
  同一脚本对它只有 17 项检查，**3 项 FAIL**，写面全部 405：
  `POST /api/v1/containers` 与 `POST /api/v1/images/tag` 均返回
  `405 method_not_allowed`（"only the documented Docker container/image write
  endpoints are proxied"）。读面（status/containers/images）正常。
- 根因是镜像构建时间早于源码：
  镜像构建于 **12:54:16Z**（`COPY /out/saopanel`、`/out/saopanel-agent`，
  二进制时间 12:45），而写面代码是更晚的未跟踪新文件：
  `internal/api/nodes_docker.go`（13:52）、`internal/api/nodes_docker_images.go`（14:18）、
  `internal/agentcore/api_docker_create.go`（13:43），前端
  `web/src/api/docker.ts` 16:03、`web/dist` 16:05。镜像内嵌前端仍把创建发到
  legacy `/api/docker/containers`、tag 发到 `/api/docker/images/tag`（镜像二进制 strings
  可见），当前前端已改为 `/api/v1/containers`、`/api/v1/images/tag`。
- **发布前必须重建 `saopanel:formal-latest` 并重跑本脚本**；重建后预期 27/27。
- 记录 3 个与任务简报不一致的实现事实（非本任务修复范围，见 §8）：
  DELETE 成功返回 **200**（不是 204）；`confirm` 必须是容器**名称**，
  用 id 作 path 且 `confirm=<id>` 会被 `dockerctl` 拒绝（422
  `docker_confirm_invalid`），id path + name confirm 会被 agent 的 confirm 门拒绝
  （422 `args_invalid`）——只有 name/name 一种形式能成功；
  `GET /api/v1/docker/status` 没有 `enabled` 字段（前端把 `ok:true` 映射为 enabled）。
- 面板 `docker.enabled` 默认 false，`GET /api/docker/status` 返回
  `enabled:false`；`/api/v1` 写面不查这个开关（它由 panel 的 BFF 直接代理给
  agent，agent 自己持有 socket），因此本 E2E 无需 `SAOPANEL_DOCKER_ENABLED`。
  这是既有设计，不是失败。

## 2 环境与镜像

| 项 | 值 |
|---|---|
| 宿主 Docker | 29.10.1，API 1.57，socket `/var/run/docker.sock` |
| `saopanel:formal-latest` | id `34c0237e5ef4`，created `2026-12-05T12:54:16Z`，87.3 MB；内含 12:45 的 `/out` 二进制 |
| `saopanel:p4e-engine-accept` | id `6267aac1bb76`，created `2026-12-05T16:26Z`，149 MB；仅替换两个二进制 |
| 测试镜像 | `busybox:1.36`，`sha256:73aaf090f3d8…`（本地存在，全程不 pull） |
| Go 工具链 | `.toolchain/go` go1.23.12 linux/amd64，模块取自 `.toolchain/gopath`，`GOPROXY=off` |

### 2.1 当前树临时镜像的构建（不覆盖 formal-latest）

写面代码是未提交改动，无法从 registry 取得与工作区一致的正式镜像，因此按 lead
授权构建了一个**只替换二进制**的临时镜像；运行层（alpine、账号、entrypoint、
healthcheck、ENV）与 `formal-latest` 完全相同：

```bash
# 1) 编译当前树（不联网，使用仓库自带 toolchain 缓存）
export GOPATH=$PWD/.toolchain/gopath GOMODCACHE=$PWD/.toolchain/gopath/pkg/mod \
       GOCACHE=$PWD/.toolchain/gocache GOPROXY=off GOFLAGS=-mod=mod CGO_ENABLED=0
.toolchain/go/bin/go build -trimpath -buildvcs=false \
  -ldflags "-s -w -X main.Version=0.1.0-dev -X main.Commit=none" \
  -o .p4e-tmp/build/out/saopanel ./cmd/saopanel
.toolchain/go/bin/go build -trimpath -buildvcs=false \
  -ldflags "-s -w -X main.Version=0.1.0-dev -X main.Commit=none" \
  -o .p4e-tmp/build/out/saopanel-agent ./cmd/agent

# 2) 临时 Dockerfile（.p4e-tmp/build/Dockerfile.fromformal）
#    FROM saopanel:formal-latest
#    COPY out/saopanel /usr/local/bin/saopanel
#    COPY out/saopanel-agent /usr/local/bin/saopanel-agent
#    COPY entrypoint.sh /usr/local/bin/entrypoint
#    RUN chmod 0755 /usr/local/bin/entrypoint
DOCKER_CONFIG=$PWD/.p4e-tmp/docker-config \
  docker build -f .p4e-tmp/build/Dockerfile.fromformal -t saopanel:p4e-engine-accept .p4e-tmp/build
```

二进制大小：`saopanel` 24,735,896 B、`saopanel-agent` 19,529,880 B；
入口脚本复制自 `deploy/entrypoint.sh`（mtime 07:03，早于 formal 镜像构建，内容一致）。

**局限（如实记录）**：先尝试过 `FROM alpine:3.20` + `apk add` 的完整临时
Dockerfile，构建在 apk 层停滞超过 8 分钟未完成，被终止；因此本次**没有**
验证“从零完整重建镜像”。`FROM formal-latest` 的替换法足以隔离“代码版本”
这一变量，但不能替代发布前的完整 `deploy/Dockerfile` 构建。临时构建目录和
Dockerfile 在验收后已删除，未提交。

## 3 运行方法

```bash
# 对任意镜像做真实 Engine E2E（默认 IMAGE=saopanel:formal-latest）
IMAGE=saopanel:p4e-engine-accept ./scripts/accept-p4-docker-engine.sh
IMAGE=saopanel:formal-latest  ./scripts/accept-p4-docker-engine.sh

# 复用已保留的容器/卷（必须提供同一 ADMIN_PASS，否则 login 无法进行）
KEEP=1 ADMIN_PASS=... IMAGE=... ./scripts/accept-p4-docker-engine.sh

# 对已在运行的面板做同一套断言（不创建/删除面板容器）
BASE_URL=http://127.0.0.1:18087 ADMIN_PASS=... ./scripts/accept-p4-docker-engine.sh
```

环境变量：`BASE_URL`、`IMAGE`、`CONTAINER`（默认 `p4e-engine`）、
`VOLUME`（`p4e-engine-root`）、`HOST_PORT`（18087）、`ENTRANCE`（off）、
`ADMIN_USER`、`ADMIN_PASS`、`KEEP`、`WAIT_SECS`、`TEST_IMAGE`、`TAG_TARGET`、
`DOCKER_SOCK`、`KEEP_TMP`。

脚本内置的协议要点：登录后从 cookie 取 `saopanel_csrf` 并回填
`X-CSRF-Token`；`setup` 不会自动登录，脚本随后显式 `login`；
写请求的 approval 由 BFF 自签；每次写后主机侧用 `docker inspect` /
`docker image inspect` 反查，避免“API 说成功、Engine 没变化”。

### 3.1 可重跑验证

同一镜像连续跑了两次完整流程（新卷 + `KEEP=1` 复用卷），均 EXIT 0：

```text
run #1 (fresh volume):   ENGINE E2E PASS (27 checks, 0 failed, 4 notes)
run #2 (KEEP=1, reused): ENGINE E2E PASS (26 checks, 0 failed, 4 notes)
                         # setup_required=false，直接用 ADMIN_PASS login
```

26 与 27 的差异是复用卷时跳过 `POST /api/auth/setup` 一行。脚本最后一次
readiness 重构后又跑了一遍新卷流程，仍是 27/27 PASS。

外部面板模式也实测过：先手工起容器并完成 setup，再
`BASE_URL=http://127.0.0.1:18087 ADMIN_PASS=... ./scripts/accept-p4-docker-engine.sh`
→ `ENGINE E2E PASS (25 checks)`；25 = 27 − `docker run` − `setup`（脚本不管理
容器、卷，也不删除它们）。

## 4 结果 A：`saopanel:formal-latest`（旧树，3 FAIL）

```text
$ IMAGE=saopanel:formal-latest ./scripts/accept-p4-docker-engine.sh
EXIT=1
ENGINE E2E FAIL (17 checks, 3 failed, 3 notes)
```

| # | step | expected | actual | verdict |
|---:|---|---|---|---|
| 1 | docker run | container up | up | PASS |
| 2 | container health | 200 + nodes_online≥1 | 200 online=1 | PASS |
| 3–6 | session/setup/login/session | 200 | 200 | PASS |
| 7 | GET /api/v1/docker/status | 200 + runtime | 200 29.10.1 api=1.57 | PASS |
| 8 | status enabled semantics | enabled=true | ok=true | NOTE |
| 9 | GET /api/docker/status (panel policy) | informational | 200 enabled=false | NOTE |
| 10 | GET /api/v1/containers | 200 含 p4e-engine | 200 total=1 self=yes | PASS |
| 11 | GET /api/v1/images | 200 含 busybox:1.36 | 200 yes | PASS |
| 12 | POST /api/v1/containers | 201 | **405** | **FAIL** |
| 13 | POST /api/v1/images/tag | 200 | **405** | **FAIL** |
| 14 | host docker image inspect (tag) | present | absent | **FAIL** |
| 15 | DELETE /api/v1/images/{ref} (cleanup) | 200 | 404（tag 不存在） | NOTE |
| 16 | host tag removed | absent | absent | PASS |
| 17 | host source image intact | present | present | PASS |

失败体（原样）：

```json
{"ok":false,"error":{"code":"method_not_allowed","message":"only the documented Docker container write endpoints are proxied"}}
{"ok":false,"error":{"code":"method_not_allowed","message":"only the documented Docker image write endpoints are proxied"}}
```

读面成功体（原样，证明 socket、权限、agent 链路均正常）：

```json
{"ok":true,"data":{"version":"29.10.1","api_version":"1.57","containers_total":1,"containers_running":1,"images":11,"compose_projects":0,"socket":"/var/run/docker.sock"},"error":null,"request_id":"req_…"}
```

结论：formal-latest 的读面可用、写面路由不存在；这是**镜像过期**，不是 socket
或权限问题。发布物必须重建。

## 5 结果 B：当前工作区（`saopanel:p4e-engine-accept`，27/27 PASS）

```text
$ IMAGE=saopanel:p4e-engine-accept ./scripts/accept-p4-docker-engine.sh
EXIT=0
ENGINE E2E PASS (27 checks, 0 failed, 4 notes)
```

| # | step | expected | actual | verdict |
|---:|---|---|---|---|
| 1 | docker run | container up | up | PASS |
| 2 | container health | 200 + nodes_online≥1 | 200 online=1 | PASS |
| 3–6 | session/setup/login/session | 200 | 200 | PASS |
| 7 | GET /api/v1/docker/status | 200 + runtime | 200 29.10.1 api=1.57 | PASS |
| 8 | status enabled semantics | enabled=true | ok=true | NOTE |
| 9 | GET /api/docker/status (panel policy) | informational | 200 enabled=false | NOTE |
| 10 | GET /api/v1/containers | 200 含 p4e-engine | 200 total=1 self=yes | PASS |
| 11 | GET /api/v1/images | 200 含 busybox:1.36 | 200 yes | PASS |
| 12 | POST /api/v1/containers | 201 id | 201（`p4e-api-<rand>` started=true） | PASS |
| 13 | host docker inspect（创建结果） | name + busybox:1.36 | 一致 | PASS |
| 14 | GET /api/v1/containers/{id} | 200 name | 200 state=running | PASS |
| 15 | POST /api/v1/containers/{id}/start | 200/202 | 200 action=start | PASS |
| 16 | GET /api/v1/containers/{id}/logs?tail=10 | 200 | 200 bytes=0 truncated=false | PASS |
| 17 | DELETE path=<id> confirm=<id>（负例） | 422 | 422 docker_confirm_invalid | PASS |
| 18 | DELETE path=<id> confirm=<name>（负例） | 422 | 422 args_invalid | PASS |
| 19 | DELETE path=<name> confirm=<name>&force=1 | removed | 200 removed=true | PASS |
| 20 | DELETE status code | 204（简报） | 200 | NOTE |
| 21 | DELETE id contract | id path | 422 | NOTE |
| 22 | host docker inspect（删除结果） | absent | absent | PASS |
| 23 | POST /api/v1/images/tag | 200 target | 200 `p4e/busybox:test` | PASS |
| 24 | host docker image inspect（tag） | present | present | PASS |
| 25 | DELETE /api/v1/images/{ref}（清 tag） | 200 | 200 deleted=[tag] | PASS |
| 26 | host tag removed | absent | absent | PASS |
| 27 | host source image intact | present | present | PASS |

### 5.1 本次运行的容器/镜像记录

- API 创建：`name=p4e-api-dc386603`，id `a8277f5e9b3d…`，`busybox:1.36`，`started=true`；
  宿主 `docker inspect` 返回同名同镜像（Engine 确实创建）。
- inspect 投影：`state=running`，`cmd=["sleep","30"]`，`restart_policy="no"`。
- start：`200 {"id":…,"action":"start"}`。
- logs：`200 {"container":"<id>","logs":"","bytes":0,"truncated":false}`；
  `busybox sleep 30` 无 stdout/stderr，0 字节是正确结果，断言的是路由与容器解析。
- remove：`DELETE /api/v1/containers/p4e-api-dc386603?confirm=p4e-api-dc386603&force=1`
  → `200 {"id":"p4e-api-dc386603","name":"p4e-api-dc386603","removed":true}`；
  随后宿主 `docker inspect p4e-api-dc386603` 失败（已删除）。
- tag：`200 {"source":"busybox:1.36","target":"p4e/busybox:test","id":"sha256:73aaf090f3d8…"}`；
  删 tag（路径段编码为 `p4e%2Fbusybox:test`）→
  `200 {"reference":"p4e/busybox:test","deleted":["p4e/busybox:test"]}`。

## 6 关键响应体（当前树，独立复采）

```json
// GET /api/v1/docker/status
{"ok":true,"data":{"version":"29.10.1","api_version":"1.57","containers_total":1,"containers_running":1,"images":11,"compose_projects":0,"socket":"/var/run/docker.sock"},"error":null,"request_id":"req_…"}

// GET /api/v1/images（busybox 行）
{"id":"sha256:73aaf090f3d85aa34ee199857f03fa3a95c8ede2ffd4cc2cdb5b94e566b11662","repo_tags":["busybox:1.36"],"repo_digests":["busybox@sha256:73aaf090f3d8…"],"created":1684449257,"size":6760879,"shared_size":-1,"containers":0}

// POST /api/v1/containers -> 201
{"ok":true,"data":{"id":"359fd54d82eaf9df3b5d918e1cb8a696c6bad82c49535797f7ac50fe185778a3","name":"p4e-api-capture1","image":"busybox:1.36","started":true},"error":null,"request_id":"req_…"}

// GET /api/v1/containers/{id}
{"ok":true,"data":{"id":"359fd54d…","name":"p4e-api-capture1","image":"busybox:1.36","state":"running","status":"running","platform":"linux","managed":false,"cmd":["sleep","30"],"restart_policy":"no","networks":["bridge"],"pid":1087002,"started_at":"2026-12-05T16:29:45.41513723Z"},"error":null,"request_id":"req_…"}

// POST /api/v1/containers/{id}/start
{"ok":true,"data":{"id":"359fd54d…","action":"start"},"error":null,"request_id":"req_…"}

// GET /api/v1/containers/{id}/logs?tail=10
{"ok":true,"data":{"container":"359fd54d…","logs":"","bytes":0,"truncated":false},"error":null,"request_id":"req_…"}

// DELETE /api/v1/containers/{id}?confirm=<id>&force=1（负例）
{"ok":false,"data":null,"error":{"code":"docker_confirm_invalid","message":"请准确输入容器名称确认删除","request_id":"req_…"},"request_id":"req_…"}

// DELETE /api/v1/containers/p4e-api-capture1?confirm=p4e-api-capture1&force=1 -> 200
{"ok":true,"data":{"id":"p4e-api-capture1","name":"p4e-api-capture1","removed":true},"error":null,"request_id":"req_…"}

// POST /api/v1/images/tag -> 200
{"ok":true,"data":{"source":"busybox:1.36","target":"p4e/busybox:test","id":"sha256:73aaf090f3d8…"},"error":null,"request_id":"req_…"}

// DELETE /api/v1/images/p4e%2Fbusybox:test?confirm=p4e/busybox:test&force=1 -> 200
{"ok":true,"data":{"reference":"p4e/busybox:test","deleted":["p4e/busybox:test"]},"error":null,"request_id":"req_…"}
```

## 7 宿主侧交叉验证（Engine 真值）

验收脚本和复采都用宿主 `docker` 直接对照 API 说法，不只是信 HTTP 200：

| 断言 | 命令 | 结果 |
|---|---|---|
| 创建真的发生 | `docker inspect -f '{{.Name}} {{.Config.Image}}' <api id>` | `p4e-api-… busybox:1.36` |
| 删除真的发生 | `docker inspect p4e-api-…` | 失败/不存在 |
| tag 真的加上 | `docker image inspect p4e/busybox:test` | present |
| tag 真的删除 | `docker image inspect p4e/busybox:test` | absent |
| 宿主镜像未动 | `docker image inspect busybox:1.36` | present |
| 面板自己可见 | `GET /api/v1/containers` | 含 `p4e-engine`（`managed:false`） |

## 8 与任务简报的差异 / 风险（未改代码）

1. **DELETE 状态码**：简报期望 204；实现返回 `200` + `{removed:true}`。
   agent 写面统一用 v1 envelope，本面没有 204。脚本按“功能通过、状态码偏差”
   记为 PASS + NOTE。
2. **DELETE 的 confirm 语义冲突（可复现的产品面问题）**：
   - agent 的 approval 门 `requireDockerConfirm` 要求 `confirm == 路径段`；
   - `dockerctl.RemoveContainer` 要求 `confirm == 引擎解析出的容器名`。
   于是 `path=<id>&confirm=<id>` → 422 `docker_confirm_invalid`（"请准确输入容器名称确认删除"）；
   `path=<id>&confirm=<name>` → 422 `args_invalid`（`confirm_mismatch`）。
   只有 `path=<name>&confirm=<name>` 成功。前端删除框让操作者输入名称时可用，
   但按 id 编程的 API 客户端会撞上这个矛盾。建议二选一统一（BFF 接受 id 或
   dockerctl 接受 id 作为 confirm），本任务未改。
3. **`/api/v1/docker/status` 无 `enabled` 字段**：只有 agent runtime
   （version/api/socket/counters）。前端 `web/src/api/docker.ts` 把 `ok:true`
   映射为 `enabled:true`。简报中的“200 enabled”按此语义通过，脚本用 NOTE 记录。
4. **`docker.enabled` 默认 false**：`GET /api/docker/status` 返回
   `enabled:false`（policy 面），但 `/api/v1` 写面不经过该开关，实际 Engine
   读写正常。这是既有设计；若产品要求 policy 面也 enabled，需要部署时
   `docker.enabled=true`，与本 E2E 结论无关。
5. **logs 为 0 字节**：`busybox sleep 30` 无输出，属预期；要验证日志内容，
   需换成会 echo 的 cmd（本任务按简报固定 `["sleep","30"]`，未擅自改）。
6. **镜像过期风险**：`formal-latest` 12:54 构建后，工作区仍有大量未提交
   改动（HEAD 9d4a759 之后的 P4 写面/前端）。任何“formal-latest 通过”的
   旧结论都不覆盖当前树；发布前必须重建并重跑本脚本。

## 9 清理与可复现性

- 验收结束：`p4e-engine` 容器与 `p4e-engine-root` 卷已删除
  （`docker ps -a --filter name=p4e`、`docker volume ls --filter name=p4e` 均为空）；
  API 创建的测试容器已由脚本删除；`p4e/busybox:test` 已删除；
  宿主 `busybox:1.36` 保留。
- 失败时脚本保留面板容器与卷供排查（本次 formal-latest 失败后即如此），
  下一次默认运行会在启动阶段先删除它们；`KEEP=0` + 下一次运行即可清干净。
- 临时构建目录 `.p4e-tmp/`（二进制、临时 Dockerfile、原始日志、响应体）
  验收后删除，未提交；证据表与关键 body 已固化在本文件。
- `saopanel:formal-latest` 未被覆盖（仍为 `34c0237e5ef4`）。
- `saopanel:p4e-engine-accept`（`6267aac1bb76`）保留在宿主，便于复跑；
  不再需要时：`docker rmi saopanel:p4e-engine-accept`。
- 未执行 `git add` / `git commit`；`git status` 只新增本文件与
  `scripts/accept-p4-docker-engine.sh` 两个未跟踪文件。
- 发布前建议：按 `deploy/Dockerfile` 完整重建正式镜像（本次未验证从零构建，
  见 §2.1 局限），然后
  `IMAGE=saopanel:formal-latest ./scripts/accept-p4-docker-engine.sh`，
  预期 `ENGINE E2E PASS (27 checks, 0 failed)`。

---

## 2026-12-05 容器删除 confirm 修复

`DELETE /v1/containers/{id}?confirm=<id>` 以前通过 approval 门后仍被 dockerctl 拒绝：
dockerctl 要求 confirm 等于容器名，路径可用 id。现已由 agent 先 inspect 解析名称，
再把后端 confirm 改成名称；approval 仍绑定原始路径 id。

证据：`api_docker_name.go`、`api_docker_test.go`；全量测试通过。
正式 `formal-latest` 仍是 12:54 旧树（写面 405），发布前需重建；当前树临时镜像
`saopanel:p4e-engine-accept` 的真实 Engine E2E 27/27 PASS。

---

## 2026-12-05 正式镜像更新与 Engine 通过

- 用最终源码重新构建 `saopanel:formal-current`（77c8a80b8e6b，87.4MB，16:52:40Z，`deploy/Dockerfile`）
- 同一镜像跑本脚本：`ENGINE E2E PASS (23 checks, 0 failed, 2 notes)`
- 已 `docker tag saopanel:formal-current saopanel:formal-latest`；`formal-latest` 现在指向当前源码
- `accept-p4.sh` 对 `formal-latest`：`SMOKE PASS (skips=0)` 24/24
- 删除契约更新：`DELETE /v1/containers/{id}?confirm=<id>` 现为 200 removed=true；agent 先 inspect 解析名称再交给 dockerctl
- 脚本已移除旧的 “id/name 只有 name/name 能删” 负例

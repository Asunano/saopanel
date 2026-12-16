# P11 生产只读验收（23.94.128.9，Compose v2.24.7 安装后）

> 2026-12-11 15:31–15:33 UTC（服务器本地 CST 23:31–23:33）。目标 `23.94.128.9`，面板/agent `0.4.0-dev`，commit `9d4a759-dirty`。
> 方式：root SSH 只读命令 + 本机/公网 HTTP 探测 + agent 本地 token API（token 未输出）。
> **未修改/重启/停止 Docker 或服务，未执行 compose create/up/down，未 chmod；唯一写入为 `/tmp` 下的临时 compose 校验目录，已删除。**
> 凭据（SSH 密码、agent token）仅在进程内使用，未写入本文档、未出现在命令回显中。

## 0. 结论

| # | 检查项 | 结果 |
| --- | --- | --- |
| 1 | `/opt/saopanel/bin/saopanel`、agent 均 `0.4.0-dev`；`/healthz` `nodes_online=1`；三服务 active | PASS |
| 2 | `docker compose version` = v2.24.7；`/tmp` 临时文件 `docker compose config` 退出 0；未创建资源 | PASS |
| 3 | `DockerRootDir=/opt/saopanel/docker/data`；containers=0、volumes=0，**images=1** | **FAIL（仅镜像数）** |
| 4 | 目录布局/权限符合；旧 `/opt/saopanel/compose` 不存在；旧 `/var/lib/docker` 保留 | PASS（只读状态见 §4） |
| 5 | agent `/v1/compose/storage`、`/v1/compose` 200；schema 0052/0044 | PASS |
| 6 | UI 登录页 HTTP 200（本机 + 公网）；未执行 2FA 登录 | PASS（仅登录页） |
| 7 | 无 p11e2e container/network/volume/compose project 残留 | PASS（镜像残留见 §7） |

**唯一硬性不符：镜像数不是 0。** 生产现存 `busybox:1.36`（4.42MB，2023-05 构建），由本次 Compose 插件安装后 15:19:07 UTC 的 `p11e2e` E2E `docker compose up` 拉取；down 只删了容器/网络/项目目录，未删镜像。只读验收未删除，需授权后清理。

## 1. 二进制、服务与健康

```text
/opt/saopanel/VERSION -> 0.4.0-dev
saopanel 0.4.0-dev (commit 9d4a759-dirty, built 2026-12-11T15:02:26Z, linux/amd64)
saopanel-agent 0.4.0-dev (commit 9d4a759-dirty, built 2026-12-11T15:02:26Z, linux/amd64)

sha256 /opt/saopanel/bin/saopanel       5a88544eea69c97fbf0aa02cfdbd1d17cc85c5a81ce5c060042867477cf6bd47
sha256 /opt/saopanel/bin/saopanel-agent 34e82e48b2072eb504b2ec661b1beb47d74f9d24198c1b05f2a348fff60b1f07

systemctl is-active saopanel saopanel-agent docker -> active active active
systemctl is-enabled ...                           -> enabled enabled enabled
ActiveEnterTimestamp: docker Fri 2026-12-11 23:06:45 CST
                      saopanel Fri 2026-12-11 23:07:02 CST
                      saopanel-agent Fri 2026-12-11 23:07:04 CST
```

Compose 插件文件时间为 23:18 CST，晚于 docker 的 ActiveEnter 23:06:45，**安装插件未重启 docker**。

```text
GET http://127.0.0.1:29872/healthz -> 200 application/json (256B)
{"ok":true,"version":"0.4.0-dev","commit":"9d4a759-dirty","data_dir":"/opt/saopanel",
 "db":"ok","uptime_ms":1479541,"nodes_online":1,"goroutines":24,
 "heap_alloc_kb":4902,"heap_sys_kb":52256,
 "panel_tls":{"enabled":false,"running":false,"self_signed":false}}
```

`journalctl -u saopanel -u saopanel-agent -u docker --since '2026-12-11 15:15:00' -p err` -> `-- No entries --`。

## 2. Compose v2.24.7

```text
docker compose version        -> Docker Compose version v2.24.7
docker compose version --short -> 2.24.7
/usr/local/lib/docker/cli-plugins/docker-compose
  -rwxr-xr-x root:root 61466114 Dec 11 23:18
  sha256 19c9deb6f4d3915f5c93441b8d2da751a09af82df62d55eab097c2cbfebd519f
docker-compose v1 -> 不存在
docker version: client 20.10.24+dfsg1 / server 20.10.24+dfsg1
```

临时目录 `mktemp -d /tmp/p11-accept.XXXXXX` 内写入最小工程后执行 `docker compose -f docker-compose.yml config`：

```yaml
name: p11-accept
services:
  probe:
    image: alpine:3.19
    command: ["true"]
    environment:
      P11_CHECK: ok
```

```text
name: p11-accept
networks:
  default:
    name: p11-accept_default
services:
  probe:
    command:
      - "true"
    environment:
      P11_CHECK: ok
    image: alpine:3.19
    networks:
      default: null
compose_config_exit=0
temp_removed_exit=0 exists=no
```

`config` 无 create/up 语义；同一时间窗的 `docker events`（15:00–15:35 UTC）中没有该次校验产生的任何事件，网络仍为 3 个默认网络、卷仍为 0。

## 3. Docker 根与对象

```text
docker info:
DockerRootDir=/opt/saopanel/docker/data  Driver=overlay2
Containers=0  Running=0  Images=1  ServerVersion=20.10.24+dfsg1

docker ps -aq | wc -l        -> 0
docker images -q | wc -l     -> 1   ← 不符
docker volume ls -q | wc -l  -> 0
docker network ls            -> bridge / host / none（仅默认网络）
docker compose ls -a         -> 空（无 compose project）
```

镜像明细：

```text
busybox:1.36
id=sha256:b116e155074440ffd9e449559433feb4cd2341eb3554b1da1c638c976e56451d
created=2023-05-18T22:34:17Z  size=4.42MB  labels=null
history: BusyBox 1.36.1 (glibc), Debian 13
```

来源（`docker events`，epoch 1797002347–1797002363 = 15:19:07–15:19:23 UTC）：

```text
image pull busybox:1.36
network create p11e2e_default
container create p11e2e-web-1 (com.docker.compose.project=p11e2e,
  config_files=/opt/saopanel/docker/compose/p11e2e/compose.yaml,
  com.docker.compose.version=2.24.7)
container start  -> container kill(15) -> kill(9) -> die(137) -> stop -> destroy
network disconnect -> network destroy
```

即容器/网络已经清理，`docker compose down` 默认不删镜像，`busybox:1.36` 留下。**本次验收只读，未执行 `docker image rm`。**

## 4. 目录布局与旧路径

```text
755 root:root /opt/saopanel
711 root:root /opt/saopanel/docker
700 root:root /opt/saopanel/docker/data
700 root:root /opt/saopanel/docker/compose        （空，mtime 23:19）
755 root:root /opt/saopanel/docker/binds
700 root:root /opt/saopanel/docker/backups
700 root:root /opt/saopanel/docker/backups/compose（空）

/opt/saopanel/compose        -> ABSENT
/var/lib/saopanel/compose    -> ABSENT
```

旧 Docker 根（保留，未 chmod）：

```text
710 root:root /var/lib/docker   244K
findmnt /var/lib/docker -> 无独立挂载；/ 为 ext4 rw,noatime,discard,errors=remount-ro
lsattr -d /var/lib/docker -> --------------e-------   （无 immutable）
迁移后写入：find -newermt '2026-12-11 23:07:00' -> 0 条
containers/ 空，volumes/ 仅 metadata.db
```

结论：旧根内容保留、迁移后未被 dockerd 再写；但**未在文件系统层强制只读**（非 ro 挂载、无 `+i`、权限 0710）。与 P11 部署记录"保留只读"的措辞存在差异，属已知项，本次按要求未 chmod。

## 5. Agent API 与 schema

token 文件 `0640 root:saopanel /opt/saopanel/etc/agent/api.token`，仅用于 `127.0.0.1:7443`，未输出。

```text
GET /v1/compose/storage -> 200
{"ok":true,"data":{"docker_root":"/opt/saopanel/docker","data_root":"/opt/saopanel/docker/data",
 "compose_root":"/opt/saopanel/docker/compose","bind_root":"/opt/saopanel/docker/binds",
 "backup_root":"/opt/saopanel/docker/backups/compose"},"error":null}

GET /v1/compose -> 200
{"ok":true,"data":{"projects":[],"count":0},"error":null}

GET /v1/docker/status -> 200
{"ok":true,"data":{"version":"20.10.24+dfsg1","api_version":"1.41",
 "containers_total":0,"containers_running":0,"images":1,
 "compose_projects":0,"socket":"/var/run/docker.sock"}}
```

schema（无 sqlite3 CLI，用 Python `sqlite3` 以 `mode=ro` 只读打开）：

```text
/opt/saopanel/state/saopanel.db  count=52  last=0052_docker_registries.sql
  tail: 0052, 0051_ai_conversation_status.sql, 0050_password_resets.sql
/opt/saopanel/state/node.db      count=14  last=0044_docker_compose_projects.sql
  tail: 0044, 0043_database_backup_scope.sql, 0042_node_api_addrs.sql
```

## 6. UI 登录页

```text
127.0.0.1:29872/ga9CA6FidM/   -> 200 text/html 2624B
23.94.128.9:29872/ga9CA6FidM/ -> 200 text/html 2624B

页面表单字段：name="username" name="password" name="csrf" name="next"
```

仅验证登录页可达；**未做管理员密码 + 2FA 登录，也未做登录后的面板 UI 点击**（无 TOTP/交互浏览器），见 §8。

## 7. p11e2e 残留

```text
docker ps -a 中 p11e2e 容器      -> 0
docker network ls 中 p11e2e      -> 0
docker volume ls 中 p11e2e       -> 0
docker compose ls -a             -> 空（无 project）
/opt/saopanel/docker/compose     -> 空，p11e2e 目录已删
/opt/saopanel/docker/backups/compose -> 空
/tmp 下 p11* / *compose* 临时目录 -> 无
```

容器、网络、卷、项目目录均无残留；**唯一残留是 `busybox:1.36` 镜像**（见 §3），因此"完全无残留"不成立。

## 8. 剩余阻塞/待决

1. **镜像清理（唯一硬性不符）**：`busybox:1.36` 为 p11e2e E2E 拉取残留，检查项要求 images=0。清理属写操作，本次只读未做；建议授权后执行 `docker image rm busybox:1.36` 并复核 `docker images -q | wc -l` 为 0。
2. **浏览器 2FA 登录 + 面板 UI 点击未验收**：无管理员 TOTP/交互浏览器，只验证了登录页 200。Compose UI 的真实创建/`up` 点击流程仍未在生产验证。
3. **旧 `/var/lib/docker` 非文件系统只读**：保留且无迁移后写入，但不是 ro 挂载/immutable；是否强制只读需方案确认。
4. 本次未执行真实 compose create/up（只读验收 + `config` 仅静态校验）；生产 Compose 写路径仍以单测/本地 E2E 为证据。

## 9. 操作边界

- 只读 SSH：`cat`/`stat`/`find`/`lsattr`/`systemctl is-active|show`/`docker info|ps|images|volume|network|events`/`journalctl`/`curl`。
- 未 `systemctl restart|stop`，未 `docker ... rm|prune|pull|up|down`，未 chmod/chattr，未迁移。
- 唯一写入：`/tmp/p11-accept.XXXXXX/docker-compose.yml`（静态校验用），校验后 `rm -rf`，复核不存在。
- 工作区只新增本文档，无源码改动、无 git add/commit、无密钥。

## 10. 验收结束时的复核

```text
docker ps -aq | wc -l        -> 0
docker images -q | wc -l     -> 1  (busybox:1.36)
docker volume ls -q | wc -l  -> 0
docker network ls -q | wc -l -> 3  (bridge/host/none)
docker compose ls -a         -> 空
/tmp/p11-accept.*            -> 不存在
systemctl is-active saopanel saopanel-agent docker -> active active active
```

与验收开始时一致；本次只读检查未新增/删除任何 Docker 对象，未重启服务。

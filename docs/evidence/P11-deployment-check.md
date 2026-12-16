# P11 部署后生产只读核验（23.94.128.9）

> 2026-12-11 15:08–15:17 UTC（服务器本地时间 CST 23:08–23:17）。目标：`23.94.128.9`，`0.4.0-dev`，commit `9d4a759-dirty`。
> 方式：root SSH 只读命令 + 本机 HTTP 探测 + agent 本地 token API。**未修改生产配置/服务/数据，未重启，未迁移 Docker，未执行 compose create/up。**（API 探测仅在 `/tmp` 写过一次临时响应文件，已删除。）
> 凭据：SSH 密码与 agent token 仅在进程内使用，未写入本文档、未出现在命令回显中。

## 0. 结论

| 检查项 | 结果 |
| --- | --- |
| `/healthz` 0.4.0-dev、nodes_online=1、三服务 active | PASS |
| Docker data-root 与 0 容器/0 镜像/0 卷 | PASS |
| 目录布局与权限；旧 compose 根不存在 | PASS |
| 旧 `/var/lib/docker` 保留 | **部分不符**：保留且未再写入，但**未强制只读**（非 ro 挂载、无 immutable、0710） |
| 4 个 agent API + schema 0052/0044 | PASS |
| daemon.json data-root、`/opt/saopanel/etc` helper 脚本 | PASS（脚本 sha256 与仓库一致） |
| UI：health/login 页 HTTP 200 | PASS |
| 与 P11 方案的默认路径/存储 API 值 | PASS |
| 真实 compose E2E | **阻塞**：审批不可用，且机器上无 `docker compose` 插件/`docker-compose` |

结论：P11 部署主体一致；两个需处理项为「旧 `/var/lib/docker` 并未真正只读」和「生产缺少 compose CLI」。浏览器 2FA 与真实 compose E2E 仍是残余验证。

## 1. 健康与版本

```text
GET http://23.94.128.9:29872/healthz -> 200 application/json
{"ok":true,"version":"0.4.0-dev","commit":"9d4a759-dirty","data_dir":"/opt/saopanel",
 "db":"ok","uptime_ms":253537,"nodes_online":1,"panel_tls":{"enabled":false,"running":false}}
```

```text
systemctl is-active saopanel saopanel-agent docker  -> active active active
systemctl is-enabled ...                             -> enabled enabled enabled
ActiveEnterTimestamp: docker 23:06:45 CST / saopanel 23:07:02 CST / agent 23:07:04 CST
/opt/saopanel/VERSION -> 0.4.0-dev
/opt/saopanel/bin/saopanel sha256 5a88544eea69c97fbf0aa02cfdbd1d17cc85c5a81ce5c060042867477cf6bd47
/opt/saopanel/bin/saopanel-agent sha256 34e82e48b2072eb504b2ec661b1beb47d74f9d24198c1b05f2a348fff60b1f07
journalctl -u saopanel -u saopanel-agent --since 15:00 UTC -p err -> -- No entries --
```

进程：`saopanel` 以 `saopanel` 用户运行 `serve -config /opt/saopanel/etc/panel.yaml`；agent 以 root 运行。
agent `/v1/capabilities` 返回 `agent_version=0.4.0-dev`，node_id `34a8aa875582aa1f`。

## 2. Docker 根与对象

```text
docker info:
DockerRootDir=/opt/saopanel/docker/data  Driver=overlay2  ServerVersion=20.10.24+dfsg1
Containers=0  Images=0

docker ps -aq | wc -l      -> 0
docker images -q | wc -l   -> 0
docker volume ls -q | wc -l -> 0
docker system df -> Images 0 / Containers 0 / Local Volumes 0 / Build Cache 0
docker network ls -> bridge, host, none（仅 3 个默认网络）
```

`/v1/docker/host` 同样报告 `engine.root_dir=/opt/saopanel/docker/data`、`containers=0`、`volumes=0`、`networks=3`。

## 3. 目录布局与权限

```text
711 root:root /opt/saopanel/docker
700 root:root /opt/saopanel/docker/data        （292K：overlay2/buildkit/containers/... 已初始化）
700 root:root /opt/saopanel/docker/compose     （空）
755 root:root /opt/saopanel/docker/binds       （空）
700 root:root /opt/saopanel/docker/backups
700 root:root /opt/saopanel/docker/backups/compose （空）
```

与 P11 方案（data 0700、compose 0700、binds 0755、backups 0700、根 0711）一致。

旧 compose 根：

```text
/opt/saopanel/compose        -> No such file or directory
/var/lib/saopanel/compose    -> absent
```

旧 Docker 根：

```text
710 root:root /var/lib/docker    （244K，containers/ 空，volumes/ 仅 metadata.db）
findmnt -> / 是 rw，/var/lib/docker 无独立挂载
lsattr -d /var/lib/docker -> --------------e-------   （无 immutable）
迁移后写入检查：find -newermt "2026-12-11 23:07:00" -> 空
```

判断：**内容保留、迁移后未被 dockerd 再写**；但"保留只读"只是语义上的，**未在文件系统层强制只读**（非 ro 挂载、无 `+i`、目录仍为 0710）。这是与 P11 部署记录措辞的唯一结构差异。

## 4. Agent API（本地 token）

token 来自 `/opt/saopanel/etc/agent/api.token`（0640 root:saopanel），仅用于 `127.0.0.1:7443` 请求，未输出。

```text
GET /v1/compose/storage -> 200
{"ok":true,"data":{"docker_root":"/opt/saopanel/docker","data_root":"/opt/saopanel/docker/data",
"compose_root":"/opt/saopanel/docker/compose","bind_root":"/opt/saopanel/docker/binds",
"backup_root":"/opt/saopanel/docker/backups/compose"}}

GET /v1/compose -> 200 {"ok":true,"data":{"projects":[],"count":0}}
GET /v1/docker/status -> 200
{"version":"20.10.24+dfsg1","api_version":"1.41","containers_total":0,"containers_running":0,
 "images":0,"compose_projects":0,"socket":"/var/run/docker.sock"}
GET /v1/apps/index -> 200
{"configured":true,"mode":"signed","source":"https://cdn.jsdelivr.net/gh/Asunano/saopanel-apps@master/index.json",
 "manifest_count":11,"cached":true,"last_error":""}
```

存储 API 的五个路径与 P11 方案逐字一致。

schema（SQLite `mode=ro` 只读打开）：

```text
/opt/saopanel/state/saopanel.db  count=52  last=0052_docker_registries.sql
/opt/saopanel/state/node.db      count=14  last=0044_docker_compose_projects.sql
```

## 5. daemon.json 与 helper 脚本

```text
/etc/docker/daemon.json  644 root:root  47B
{"data-root": "/opt/saopanel/docker/data"}
```

`/opt/saopanel/etc`：

```text
-rwxr-xr-x docker-data-root.sh          0ff0374517e6a72836bc628452619523ce326a4debdc75625970edbcf6580f02
-rwxr-xr-x migrate-docker-data-root.sh  693c0038a779be023250b002d1888900c773be4d4faa94d91fe32b053970ee40
-rwxr-xr-x install.sh                   039e8df87596b025d30e682ed0645c29a942548ae20b209e5bbd420c863bc18d
```

三个 sha256 与工作区 `deploy/` 同名文件一致。

Compose 插件探测：

```text
docker compose version -> docker: 'compose' is not a docker command
command -v docker-compose -> not found
dpkg: docker.io 20.10.24+dfsg1-1+deb12u1+b6；无 docker-compose-plugin / docker-compose
```

## 6. 面板 UI

```text
http://127.0.0.1:29872/healthz          -> 200 application/json 255B
http://127.0.0.1:29872/ga9CA6FidM/     -> 200 text/html 2624B（saopanel 登录页：username/password/csrf/next）
http://23.94.128.9:29872/healthz        -> 200
http://23.94.128.9:29872/ga9CA6FidM/   -> 200
/ 与 /login -> 404（入口网关按设计隐藏）
/assets/* 未登录 -> 404（同一网关设计）
```

SPA 资产确认内嵌在已部署二进制中：

```text
grep -a "assets/index-*" /opt/saopanel/bin/saopanel ->
assets/index-DYNuQb6R.js（与工作区 web/dist 入口 chunk 同名）等 17 个 index chunk
assets/AppShell-*.js / LoginView-*.js / EntranceGateCard-*.js ...
```

即部署包包含完整 UI 构建；未登录无法直接取 assets 属预期，不代表资产缺失。

## 7. 与 P11 方案比对

| P11 方案 | 生产实际 | 判定 |
| --- | --- | --- |
| `/healthz` 0.4.0-dev、nodes_online=1 | 一致 | PASS |
| `DockerRootDir=/opt/saopanel/docker/data` | 一致 | PASS |
| 容器/镜像/卷 0 | 0/0/0，仅 3 默认网络 | PASS |
| `/opt/saopanel/docker/{data,compose,binds,backups}` 权限 | 0700/0700/0755/0700，根 0711 | PASS |
| 旧 `/opt/saopanel/compose` 不存在 | 不存在 | PASS |
| 旧 `/var/lib/docker` 保留只读 | 保留、未再写入，但未强制只读 | 差异（见 §3） |
| storage API 五路径 | 逐字一致 | PASS |
| `/v1/compose` 空 | projects=[] | PASS |
| schema 0052 / 0044 | 一致 | PASS |
| daemon.json 仅 data-root | 一致 | PASS |
| `/opt/saopanel/etc` helper 脚本 | 三个脚本与仓库 hash 一致 | PASS |
| 默认路径（panel.yaml 未覆盖 docker 根） | `docker.enabled/socket` 之外无自定义根 | PASS |
| Compose 创建可执行 | 机器无 compose CLI | **不一致/阻塞** |

## 8. 残余与建议

1. **真实 Compose E2E 未做**：需要交互式审批，且当前机器缺少 `docker compose`（或 `docker-compose`）。建议安装 `docker-compose-plugin`（或把 compose 安装纳入 Docker 一键安装的 `Optional` 步骤）后再做一次真实 create/up/down；否则 P11 的 compose 功能在生产不可用。
2. **旧 `/var/lib/docker` 非只读**：若要按"只读保留"执行，建议 `chmod -R a-w` 或 `chattr +i`，或迁移到独立只读挂载；当前只是"不再被使用"。
3. **浏览器 2FA 登录未验收**：无管理员密码+2FA 会话，未做 UI 点击与截图；登录页与 health 已 200，SPA 资产已确认内嵌。
4. 除 `/tmp` 临时探测文件外未执行写操作；`/v1/compose` 空、Docker 对象为 0 的状态未改变。

## 9. 只读命令清单（节选）

```bash
curl -s http://127.0.0.1:29872/healthz
systemctl is-active saopanel saopanel-agent docker
docker info --format '{{.DockerRootDir}} {{.Driver}} {{.ServerVersion}} {{.Containers}} {{.Images}}'
docker ps -aq | wc -l; docker images -q | wc -l; docker volume ls -q | wc -l
docker system df; docker network ls
stat -c '%a %U:%G %n' /opt/saopanel/docker{,...}
ls -ld /opt/saopanel/compose /var/lib/docker
stat -c '%A %U:%G %n' /var/lib/docker; lsattr -d /var/lib/docker
find /var/lib/docker -newermt '2026-12-11 23:07:00'
cat /etc/docker/daemon.json; sha256sum /opt/saopanel/etc/*.sh
curl -H "Authorization: Bearer <local-token>" http://127.0.0.1:7443/v1/{compose/storage,compose,docker/status,apps/index}
python3 -c 'sqlite3.connect("file:...?mode=ro", uri=True) ...'   # schema_migrations
curl -s -o /dev/null -w '%{http_code}' http://127.0.0.1:29872/ga9CA6FidM/
docker compose version
```

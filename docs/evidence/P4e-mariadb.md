# P4e MariaDB users/grants/password E2E 验收证据

日期：2026-12-05（UTC，18:12–18:21）
工作区：`/root/work/saopanel-git`，HEAD `9d4a759`，P4 改动仍在工作区、未提交
宿主：Debian 12，kernel 6.1.0-50-cloud-amd64，Docker 29.10.1（API 1.57）
执行：P4e 验收子智能体
新增文件：`scripts/accept-p4-mariadb.sh`、`docs/evidence/P4e-mariadb.md`
未改 Go/前端/Docker 源/迁移；未 `git add`、未 `commit`。

## 1 结论

- **真实 MariaDB 11.8.10 上通过全部必需断言：30/30 PASS，0 failed，1 note，EXIT 0。**
  `users` 列表、`user create(201)`、`grants(204)`、`password(204)`、
  `delete(204)` 全部成功，且每一步都用容器内 `mariadb` 直接查
  `mysql.user` / `SHOW GRANTS` / 真实 TCP 登录做交叉验证。
- **`KEEP=1` 复用同一 panel/MariaDB 卷重跑也通过：29/29 PASS，0 failed，2 notes。**
  复用卷时 `setup_required=false`，已注册的 `maria1` 行被复用而不是重复 POST；
  user create / grants / password / delete 再次完整执行。
- **`saopanel:formal-latest` 是 17:58 构建的新镜像，不是 P4e Docker Engine
  验收时的 12:54 旧快照**（id `e7e04e1f6f76`，created
  `2026-12-05T17:58:11Z`）。镜像内已包含
  `database.user / database.user.delete / database.grant / database.grant.delete /
  database.password` 路由，因此本次不需要像 P4e Docker Engine 验收那样临时
  替换二进制。
- 凭据未泄露：DSN 只出现在创建请求体中，落盘为 `0600` 的
  `state/secrets/databases/maria1.dsn`（46 B）；`GET server` 只返回
  `has_secret=true`，不返回 DSN；panel 日志扫描未发现任何 fixture 密码或 DSN。
- 验收后已清理：无 `p4e-db-panel` / `p4e-mariadb` 容器，无 `p4e-db-net`
  网络，无 `p4e-db-root` / `p4e-db-mariadb` 卷。

## 2 环境与镜像

| 项 | 值 |
|---|---|
| Panel 镜像 | `saopanel:formal-latest`，id `sha256:e7e04e1f6f76…`，created `2026-12-05T17:58:11Z`，87.4 MB |
| MariaDB 镜像 | `mariadb:11`，id `sha256:f9c8e1499321…`；实际版本 `11.8.10-MariaDB-ubu2404` |
| 网络 | `p4e-db-net`（user-defined bridge） |
| MariaDB 容器 | `p4e-mariadb`，卷 `p4e-db-mariadb:/var/lib/mysql` |
| Panel 容器 | `p4e-db-panel`，卷 `p4e-db-root:/opt/saopanel`，`-p 18093:8080`，`SAOPANEL_ENTRANCE=off` |
| 数据库/账号 | schema `appdb`；被测账号 `p4e_user@%` |
| 镜像路由核对 | panel 二进制含 `database.user.delete` 与 account endpoints 文案；agent 二进制含五个 `database.*` tool 名 |

MariaDB 初始化环境（通过 `0600 --env-file` 传入，不进入 `docker run -e` argv）：

```text
MARIADB_ROOT_PASSWORD=<redacted>
MARIADB_ROOT_HOST=%
MARIADB_DATABASE=appdb
```

## 3 运行方法

```bash
# 默认：fresh volume，结束后删除 panel/MariaDB/network/volumes
ADMIN_PASS=<redacted> ./scripts/accept-p4-mariadb.sh

# KEEP=1：保留容器/卷；再次运行会复用（必须提供同一 ADMIN_PASS）
KEEP=1 ADMIN_PASS=<redacted> ./scripts/accept-p4-mariadb.sh

# 只换 panel 镜像
IMAGE=saopanel:formal-latest ./scripts/accept-p4-mariadb.sh
```

环境变量：`IMAGE`、`MARIADB_IMAGE`、`NET`、`MARIADB_CONTAINER`、
`PANEL_CONTAINER`、`PANEL_VOLUME`、`MARIADB_VOLUME`、`HOST_PORT`、
`ENTRANCE`、`ADMIN_USER`、`ADMIN_PASS`、`MARIADB_ROOT_PASS`、
`DB_USER`、`DB_HOST`、`DB_PASS`、`DB_NEW_PASS`、`DB_NAME`、
`SERVER_ID`、`KEEP`、`KEEP_TMP`、`WAIT_SECS`。

脚本内置的协议要点：

- `GET /api/auth/session` 取 `saopanel_csrf` cookie；所有写请求回填
  `X-CSRF-Token`（double submit）。
- `POST /api/auth/setup` 只创建首个 admin，不自动登录；脚本随后显式
  `POST /api/auth/login`。
- `/api/v1/database/*` 是 BFF 到 agent 的代理。读请求只要 session；五个写
  请求需要 admin + CSRF，并由 BFF 自签 approval token。创建/更新注册行是
  `database.write`；user create / grant 是 `write`；user delete / grant revoke /
  password 是 `destructive`。
- 注册行创建时 `dsn` 只进请求体；脚本用 `0600` 临时 JSON 文件和
  `curl --data-binary @file`，DSN 不进入 curl/docker 的 argv。
- MariaDB 容器内查询使用容器自己的 `MARIADB_ROOT_PASSWORD` +
  `MYSQL_PWD`，没有把密码写进 `docker exec ... -p...` 的 argv；等价于
  `mariadb -uroot -e "SELECT ..."` 的交叉验证。
- MariaDB entrypoint 在临时初始化 server 阶段也会响应 `ping`，所以
  “ready” 定义为 root `SELECT 1` 成功，并同时确认 `appdb` 与 `root@%`。
- 任务简报写的是 `docker run -e MARIADB_ROOT_PASSWORD=...`；脚本用等价的
  `0600 --env-file` 传同样三个变量，避免 root 密码进入 `docker run` 的
  argv。容器内查询用 `MYSQL_PWD`，与 `mariadb -uroot -p... -e "SELECT ..."`
  等价，但密码不进入 `docker exec` argv。

## 4 验收结果（fresh run，KEEP=0）

```text
RESULT: MARIADB USERS E2E PASS (30 checks, 0 failed, 1 notes)
reused: panel=0 mariadb=0; KEEP=0
cleanup: removed containers p4e-db-panel/p4e-mariadb, network p4e-db-net and volumes p4e-db-root/p4e-db-mariadb
```

| # | 检查 | 期望 | 实际 | 结果 |
|---|---|---|---|---|
| 1 | docker network | 创建/复用 | created `p4e-db-net` | PASS |
| 2 | MariaDB lifecycle | 容器 up | created `p4e-mariadb` | PASS |
| 3 | MariaDB ready | root `SELECT 1` | `SELECT 1` | PASS |
| 4 | root@% | `%` 存在 | `%,localhost` | PASS |
| 5 | fixture schema | `appdb` 存在 | `appdb` 存在 | PASS |
| 6 | panel lifecycle | 容器 up | created `p4e-db-panel` | PASS |
| 7 | panel health | 200 + `nodes_online>=1` | 200 online=1 | PASS |
| 8 | session | 200 | 200，`setup_required=true`，CSRF cookie yes | PASS |
| 9 | setup | 200 | 200 user=admin | PASS |
| 10 | login | 200 | 200 role=admin | PASS |
| 11 | authenticated session | 200 `authenticated=true` | 200 `authenticated=true` | PASS |
| 12 | `POST /api/v1/database/servers` | 201 `has_secret=true` | 201 `has_secret=true` id=maria1 | PASS |
| 13 | `GET /api/v1/database/servers/maria1` | 200 `has_secret=true`，无 dsn | 200，无 dsn | PASS |
| 14 | stored admin DSN | `0600`，非空 | `600\|46` | PASS |
| 15 | `GET users?database=appdb` | 200，含 root | 200，6 items，root=yes | PASS |
| 16 | `POST users` without CSRF | 403 `csrf_invalid` | 403 `csrf_invalid` | PASS |
| 17 | `POST users` | 201 `p4e_user@%` | 201 `p4e_user@%` | PASS |
| 18 | MariaDB user exists | 1 row | `p4e_user@%` | PASS |
| 19 | created user login | ok | ok | PASS |
| 20 | fixture reset before grant | 无 DML grant | 撤销 create 默认 DML | NOTE |
| 21 | `GET grants?database=appdb&host=%25` | 200 | 200，0 items | PASS |
| 22 | `POST grants` | 204 | 204 select,insert | PASS |
| 23 | MariaDB grant applied | SELECT,INSERT on appdb | ``GRANT SELECT, INSERT ON `appdb`.*`` | PASS |
| 24 | `GET grants` after apply | 200 含 SELECT,INSERT | 200 含 SELECT,INSERT | PASS |
| 25 | `PUT password` | 204 | 204 confirm=p4e_user | PASS |
| 26 | password cross-check | new ok, old fails | new ok, old fails | PASS |
| 27 | `DELETE user` | 204 | 204 `host=%25&confirm=p4e_user` | PASS |
| 28 | MariaDB user deleted | 0 rows | 0 rows | PASS |
| 29 | deleted user login | fails | fails | PASS |
| 30 | panel log hygiene | 无 fixture secret | none | PASS |

### 4.1 `users`

`GET /api/v1/database/servers/maria1/users?database=appdb` 返回 200，`data.items`
共 6 项，包含 `root`；MariaDB 直接查询的 root host 为 `%,localhost`。账号列表
是 server-wide 的，`database` query 只做合法性校验。

### 4.2 create

请求体关键字段（密码不在此复述）：

```json
{"user":"p4e_user","host":"%","password":"<redacted>","database":"appdb"}
```

响应 `201`，关键字段 `data.user=p4e_user`、`data.host=%`、`data.role=login`。
MariaDB 侧 `SELECT ... FROM mysql.user WHERE User='p4e_user'` 返回
`p4e_user@%`；用创建密码做 `127.0.0.1` TCP 登录成功。

### 4.3 grants

`GET .../users/p4e_user/grants?database=appdb&host=%25` 返回 200。`host=%25`
由 Go 解码为 `%`，否则会读到另一个 host 的账号。

`POST .../users/p4e_user/grants` 请求体：

```json
{"user":"p4e_user","host":"%","database":"appdb","privileges":["select","insert"]}
```

响应 `204`（空 body）。MariaDB 侧 `SHOW GRANTS FOR 'p4e_user'@'%'` 包含：

```text
GRANT SELECT, INSERT ON `appdb`.* TO `p4e_user`@`%`
```

再次 `GET grants` 返回 200，`data.items` 同时包含 `SELECT` 与 `INSERT`。

### 4.4 password

`PUT .../users/p4e_user/password` 请求体 `{"host":"%","password":"<redacted>","confirm":"p4e_user"}`，
响应 `204`。两个真实 TCP 登录探针结果：新密码 ok，旧密码失败。MariaDB 日志中
对应两条 `Access denied for user 'p4e_user'@'127.0.0.1'`（旧密码探针），不含密码文本。

### 4.5 delete

`DELETE .../users/p4e_user?host=%25&confirm=p4e_user` 响应 `204`。MariaDB 侧
`SELECT COUNT(*) ... WHERE User='p4e_user' AND Host='%'` 为 `0`；新密码再次登录
失败。没有残留账号。

## 5 凭据与安全边界

- 创建注册行的 DSN 形状为 `root:<redacted>@tcp(p4e-mariadb:3306)/appdb`，
  只存在于 `POST /api/v1/database/servers` 的请求体；脚本用 `0600` 临时文件 +
  `--data-binary @file`，没有放进 curl argv。
- agent 落盘路径 `state/secrets/databases/maria1.dsn`，`stat` 为 `600`、
  46 bytes；脚本只读 `stat`，不读内容。
- `GET /api/v1/database/servers/maria1` 返回 200、`has_secret=true`，响应中
  没有 `dsn` 字段，也没有 root 密码。
- `POST users` 去掉 `X-CSRF-Token` 返回 403 `csrf_invalid`；写请求确实经过
  admin + CSRF + BFF approval。
- 对 `docker logs p4e-db-panel` 扫描 root/user/new/admin 密码与 DSN，结果为
  `none`。证据文档本身不包含任何 fixture 密码或 DSN。

## 6 面板审计日志（关键行）

Panel 日志中的审计行与 API 状态一一对应（已去掉 token/密码）：

```text
audit_event=api.write tool=api.post   path=/v1/database/servers                       status=201
audit_event=api.write tool=api.post   path=/v1/database/servers/maria1/users          status=201
audit_event=api.write tool=api.post   path=/v1/database/servers/maria1/users/p4e_user/grants status=204
audit_event=api.write tool=api.put    path=/v1/database/servers/maria1/users/p4e_user/password status=204
audit_event=api.write tool=api.delete path=/v1/database/servers/maria1/users/p4e_user status=204
```

`/healthz` 返回 `200`、`nodes_online=1`；没有 agent 连接失败，无需记录
agent 连接错误日志。

## 7 可重跑验证

同一脚本在同一 panel/MariaDB 卷上第二次运行（`KEEP=1`）：

```text
| 1 | docker network | exists | reused p4e-db-net | PASS |
| 2 | mariadb lifecycle | up | reused container | PASS |
| 6 | panel lifecycle | up | reused container | PASS |
| 8 | GET /api/auth/session | 200 | 200 setup_required=false | PASS |
| 11 | POST /api/v1/database/servers | 201 on a fresh run | reused registered maria1 | NOTE |
...
RESULT: MARIADB USERS E2E PASS (29 checks, 0 failed, 2 notes)
reused: panel=1 mariadb=1; KEEP=1
```

复用卷时 `maria1` 注册行已存在，脚本先 `GET` 到 `has_secret=true`，记录
NOTE 后复用，不重复 POST；其余 create/grant/password/delete 全部重放并通过。
`KEEP=1` 必须提供与卷一致的 `ADMIN_PASS`；若改了 fixture 的 root/user 密码，
需使用 fresh volume（`KEEP=0`）。

## 8 失败项与迭代记录

最终 fresh run 与 KEEP 复用 run 均 **0 failed**。验收过程中修过两个脚本问题，
均不是产品失败：

1. 第一次运行在 `docker run` 前没有创建 `p4e-db-net`，容器网络启动失败；
   增加 network 生命周期检查后通过。
2. 第二次运行五个 API 状态码均正确，但 grant 交叉验证把 `SHOW GRANTS`
   统一转大写后又用小写 schema 名比较，产生假 FAIL；实际 MariaDB 已有
   ``GRANT SELECT, INSERT ON `appdb`.*``。修正比较后通过。

## 9 观察与未覆盖项

- **create-with-database 自带默认 DML**：`POST users` 带 `database=appdb` 时，
  agent 会同时授予 `SELECT, INSERT, UPDATE, DELETE`。因此紧接着的
  `POST grants` 只给 `select,insert` 在引擎侧是幂等的、不可观察。脚本用
  直接 SQL 撤销这四个默认权限（fixture reset，记录为 NOTE），再走
  `POST grants`，从而证明 grant 端点确实改变了 `SHOW GRANTS`。
- **`SHOW GRANTS` 含认证哈希**：MariaDB 11 的 `SHOW GRANTS` 会带
  `IDENTIFIED BY PASSWORD '<hash>'`，agent 按既有 P4d 契约原样返回给 panel。
  这不是本次改动引入的行为；证据中已把该哈希替换为 `<redacted>`。若后续
  要把 grant 列表当展示数据，建议产品侧评估是否过滤该子句。
- 本次只覆盖 MariaDB 11.8；未跑 MySQL 8.4 / PostgreSQL 16。
- 只做 API E2E，未做浏览器 UI walkthrough。
- 未覆盖 grant revoke、重复用户名 409、非 admin、非法参数、system database
  拒绝等负向分支；本次按任务简报只断言 users/create/grants/password/delete
  与一个 CSRF 负向。
- `KEEP=1` 且容器缺失、卷仍在时，脚本会删除该孤儿卷并以显式 fixture 密码
  重建；这是为了避免“未知 admin 密码的卷”导致不可重跑。

## 10 清理验证

最后一次 `KEEP=0` 运行后：

```text
$ docker ps -a --format '{{.Names}}' | grep -E 'p4e-db|p4e-mariadb'
(no output)
$ docker network ls --format '{{.Name}}' | grep p4e-db
(no output)
$ docker volume ls --format '{{.Name}}' | grep p4e
(no output)
```

脚本可重跑：默认 fresh volume；`KEEP=1` 复用；`KEEP_TMP=1` 保留临时目录。

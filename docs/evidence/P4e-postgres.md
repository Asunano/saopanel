# P4e PostgreSQL users/grants/password E2E 验收证据

日期：2026-12-05（UTC，18:33–18:39）
工作区：`/root/work/saopanel-git`，HEAD `9d4a759`，P4 改动仍在工作区、未提交
宿主：Debian 12，kernel 6.1.0-50-cloud-amd64，Docker 29.10.1（API 1.57）
执行：P4e 验收子智能体
新增文件：`scripts/accept-p4-postgres.sh`、`docs/evidence/P4e-postgres.md`
未改 Go/前端/Docker 源/迁移；未 `git add`、未 `commit`。

## 1 结论

- **真实 PostgreSQL 16.16 上 37 项断言：28 PASS，3 FAIL，6 NOTE，EXIT 1。**
  失败全部集中在 **`DELETE /users/p4e_user`**：
  API 返回 `502 database_error`，角色没有被删除，仍可用新密码登录。
  这是 **PostgreSQL 删除路径的产品缺陷**，不是验收脚本或 fixture 的问题（见 §6）。
- `users` 列表、`user create (201)`、`grants (204)`、`password (204)` 全部成功，
  且每一步都用容器内 `psql` 直接查 `pg_roles` / `has_table_privilege` /
  真实 SCRAM 密码登录做交叉验证。
- **`KEEP=1` 复用同一 panel/PostgreSQL 卷重跑也通过（除同一 DELETE 缺陷外）：
  26 PASS，3 FAIL，8 NOTE。** 复用卷时 `setup_required=false`，已注册的 `pg1`
  行被复用而不是重复 POST；create / grants / password / delete 再次完整执行。
- 凭据未泄露：DSN 只在创建请求体中，落盘为 `0600` 的
  `state/secrets/databases/pg1.dsn`（73 B）；`GET server` 只返回
  `has_secret=true`，不返回 DSN；panel 与 PostgreSQL 日志扫描未发现任何
  fixture 密码或 DSN。
- 验收后已清理：无 `p4e-pg-panel` / `p4e-postgres` 容器，无 `p4e-pg-net`
  网络，无 `p4e-pg-root` / `p4e-pg-data` 卷。

## 2 环境与镜像

| 项 | 值 |
|---|---|
| Panel 镜像 | `saopanel:formal-latest`，id `sha256:e7e04e1f6f76…`，created `2026-12-05T17:58:11Z`，87.4 MB |
| PostgreSQL 镜像 | `postgres:16-alpine`，id `sha256:f2f98726820d…`；服务端 `PostgreSQL 16.16` |
| 网络 | `p4e-pg-net`（user-defined bridge） |
| PostgreSQL 容器 | `p4e-postgres`，卷 `p4e-pg-data:/var/lib/postgresql/data` |
| Panel 容器 | `p4e-pg-panel`，卷 `p4e-pg-root:/opt/saopanel`，`-p 18094:8080`，`SAOPANEL_ENTRANCE=off` |
| 数据库/角色 | schema `appdb`；被测角色 `p4e_user`（PostgreSQL 角色无 host 部分） |
| 镜像路由核对 | panel 二进制含 `database.user.delete` / `database.grant.delete` / `database.password`；agent 二进制含 `ALTER DEFAULT PRIVILEGES` 语句构造 |

PostgreSQL 初始化环境（通过 `0600 --env-file` 传入，不进入 `docker run -e` argv）：

```text
POSTGRES_PASSWORD=<redacted>
POSTGRES_DB=appdb
```

## 3 运行方法

```bash
# 默认：fresh volume，结束后删除 panel/PostgreSQL/network/volumes
ADMIN_PASS=<redacted> ./scripts/accept-p4-postgres.sh

# KEEP=1：保留容器/卷；再次运行会复用（必须提供同一 ADMIN_PASS）
KEEP=1 ADMIN_PASS=<redacted> ./scripts/accept-p4-postgres.sh

# 只换 panel 或数据库镜像
IMAGE=saopanel:formal-latest PG_IMAGE=postgres:16-alpine ./scripts/accept-p4-postgres.sh
```

环境变量：`IMAGE`、`PG_IMAGE`、`NET`、`PG_CONTAINER`、`PANEL_CONTAINER`、
`PANEL_VOLUME`、`PG_VOLUME`、`HOST_PORT`、`ENTRANCE`、`ADMIN_USER`、
`ADMIN_PASS`、`PG_ROOT_PASS`、`DB_USER`、`DB_PASS`、`DB_NEW_PASS`、
`DB_NAME`、`SERVER_ID`、`KEEP`、`KEEP_TMP`、`WAIT_SECS`。

脚本内置的协议与 fixture 要点：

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
- PostgreSQL 角色没有 host：create / grants / password / delete 的 `host`
  全部为空；带 `host:"%"` 的 create 被 422 `args_invalid` 拒绝（负向断言）。
- **pg_hba 的 loopback 是 trust**：`postgres:16-alpine` 的 `pg_hba.conf` 前三条
  对 `127.0.0.1/::1` 是 `trust`，所以“从容器内连 127.0.0.1”的登录探针会接受
  任意密码。脚本改用容器自身的网络地址（`$(hostname)` → eth0 IP）连接，
  命中 `host all all all scram-sha-256`，密码登录才是真的。旧密码失效的断言
  正是在这条路径上得出的。
- `appdb.public` 初始没有表，create 的 `GRANT ... ON ALL TABLES` 与
  `ALTER DEFAULT PRIVILEGES` 没有可观察对象。脚本先建 `public.p4e_probe`，
  再撤销 create 的默认 DML 与 default ACL，使 `POST /grants` 有可归因效果；
  `public.p4e_probe_new` 用于验证 `ALTER DEFAULT PRIVILEGES` 对后续表生效。
- PostgreSQL 的 `GET grants` 是 §9.4 的简化角色视图（属性 + 成员关系），
  不是表 ACL；表 ACL 用 `has_table_privilege` 交叉验证，所以“grant 后 GET
  grants 内容不变”是设计行为，记为 NOTE。
- 日志扫描覆盖 panel 与 PostgreSQL 两侧，检查 `PG_ROOT_PASS`、`ADMIN_PASS`、
  `DB_PASS`、`DB_NEW_PASS` 与完整 DSN。

## 4 验收结果（fresh run，KEEP=0）

```text
RESULT: POSTGRES USERS E2E FAIL (37 checks, 3 failed, 6 notes)
reused: panel=0 postgres=0; KEEP=0
cleanup: removed containers p4e-pg-panel/p4e-postgres, network p4e-pg-net and volumes p4e-pg-root/p4e-pg-data
```

| # | 检查 | 期望 | 实际 | 结果 |
|---|---|---|---|---|
| 1 | docker network | 创建/复用 | created `p4e-pg-net` | PASS |
| 2 | PostgreSQL lifecycle | 容器 up | created `p4e-postgres` | PASS |
| 3 | PostgreSQL ready | `pg_isready` + appdb | `/run/postgresql:5432 - accepting connections` | PASS |
| 4 | fixture database | `appdb` 存在 | `appdb` 存在 | PASS |
| 5 | panel lifecycle | 容器 up | created `p4e-pg-panel` | PASS |
| 6 | panel health | 200 + `nodes_online>=1` | 200 online=1 | PASS |
| 7 | session | 200 | 200，`setup_required=true`，CSRF cookie yes | PASS |
| 8 | setup | 200 | 200 user=admin | PASS |
| 9 | login | 200 | 200 role=admin | PASS |
| 10 | authenticated session | 200 `authenticated=true` | 200 `authenticated=true` | PASS |
| 11 | `POST /api/v1/database/servers` | 201 `has_secret=true` | 201 `has_secret=true` id=pg1 | PASS |
| 12 | `GET /api/v1/database/servers/pg1` | 200 `has_secret=true`，无 dsn | 200，无 dsn | PASS |
| 13 | stored admin DSN | `0600`，非空 | `600\|73` | PASS |
| 14 | `GET users?database=appdb` | 200，含 postgres | 200，1 item，postgres=yes | PASS |
| 15 | fixture reset before create | 无残留角色/表 | clean | NOTE |
| 16 | `POST users` without CSRF | 403 `csrf_invalid` | 403 `csrf_invalid` | PASS |
| 17 | `POST users` with host `%` | 422 `args_invalid` | 422 `args_invalid` | PASS |
| 18 | `POST users` | 201 `p4e_user`（host 空，login） | 201 `p4e_user` role=login | PASS |
| 19 | role exists | 1 row，LOGIN 非 superuser | 1 row，`login\|super=t\|f` | PASS |
| 20 | created role login | ok | SCRAM TCP login ok | PASS |
| 21 | `GET users` after create | 200，含 `p4e_user` | 200，含 `p4e_user` | PASS |
| 22 | fixture reset before grant | `p4e_probe` 无 DML | 撤销 create 的默认 DML | NOTE |
| 23 | `GET grants?database=appdb&host=` | 200，角色视图含 LOGIN | 200，2 items，LOGIN=yes | PASS |
| 24 | `POST grants` select+insert | 204 | 204 | PASS |
| 25 | grant 交叉验证 | SELECT+INSERT yes，UPDATE+DELETE no | `select=t insert=t update=f delete=f` | PASS |
| 26 | default privileges | 后续表仅 SELECT+INSERT | `select=t insert=t update=f` | PASS |
| 27 | `GET grants` after apply | 200 角色视图 | 200，2 items | NOTE |
| 28 | `PUT password` | 204 | 204 | PASS |
| 29 | 密码交叉验证 | 新密码 ok，旧密码失败 | new ok，old fails | PASS |
| 30 | **`DELETE user`** | **204** | **502 `database_error`** | **FAIL** |
| 31 | **role deleted** | **0 rows** | **1 row** | **FAIL** |
| 32 | **deleted role 不能登录** | **登录失败** | **登录成功** | **FAIL** |
| 33 | `DELETE postgres` 负向 | 403 `database_user_protected` | 403 `database_user_protected` | PASS |
| 34 | 引擎删除失败原因 | DROP ROLE 成功 | `cannot be dropped because some objects depend on it` | NOTE |
| 35 | 最小依赖复现 | DROP ROLE 成功 | default-privilege 依赖已足以阻止 | NOTE |
| 36 | 补救证明 | DROP OWNED BY 后 DROP ROLE | works，role gone | NOTE |
| 37 | 日志卫生 | 无 fixture 秘密 | panel=none postgres=none | PASS |

KEEP=1 第二次运行（复用容器与卷）：

```text
RESULT: POSTGRES USERS E2E FAIL (37 checks, 3 failed, 8 notes)
reused: panel=1 postgres=1; KEEP=1
```

新增的两条 NOTE 是 `setup_required=false` 跳过 setup，以及复用已注册的 `pg1`
行；其余断言与 fresh run 一致，DELETE 仍以同样方式失败。

## 5 关键交叉验证证据

```sql
-- 角色与属性（psql -U postgres -d appdb）
SELECT rolcanlogin, rolsuper FROM pg_roles WHERE rolname = 'p4e_user';
--  t | f

-- POST /grants 之后：public.p4e_probe 与后续表
SELECT has_table_privilege('p4e_user', 'public.p4e_probe', 'SELECT');   -- t
SELECT has_table_privilege('p4e_user', 'public.p4e_probe', 'INSERT');   -- t
SELECT has_table_privilege('p4e_user', 'public.p4e_probe', 'UPDATE');   -- f
SELECT has_table_privilege('p4e_user', 'public.p4e_probe_new', 'SELECT'); -- t（default ACL）

-- DELETE 之后
SELECT count(*) FROM pg_roles WHERE rolname = 'p4e_user';               -- 1
```

密码用两条真实 SCRAM TCP 登录验证（不是 loopback trust）：新密码成功，
旧密码 `password authentication failed`，日志命中
`pg_hba.conf` 的 `host all all all scram-sha-256`。

## 6 失败分析：PostgreSQL `DELETE user` 必然 502

失败现象（fresh run，panel 日志原文）：

```text
level=ERROR msg="agent api: delete database user failed"
  err="dbusers: engine rejected the statement: ERROR: role \"p4e_user\"
       cannot be dropped because some objects depend on it (SQLSTATE 2BP01)"
DELETE /api/v1/database/servers/pg1/users/p4e_user -> 502 database_error
```

PostgreSQL 日志 DETAIL：

```text
ERROR:  role "p4e_user" cannot be dropped because some objects depend on it
DETAIL:  privileges for table p4e_probe
         privileges for default privileges on new relations
         belonging to role postgres in schema public
         privileges for table p4e_probe_new
STATEMENT:  DROP ROLE "p4e_user"
```

根因在 PostgreSQL 删除实现：

- `internal/agentcore/db_users.go:212` 的 `DeleteUser` 对 PostgreSQL 直接执行
  `DROP ROLE`（`db_users_sql.go:254` 的 `pgDropRoleSQL`）。
- PostgreSQL 的 `DROP ROLE` 在角色仍持有对象权限或 default ACL 时会以
  SQLSTATE `2BP01` 拒绝；必须先 `DROP OWNED BY <role>`（或逐个 REVOKE）。
- 而 `CREATE ROLE ... LOGIN PASSWORD` 的同一请求带 `database:"appdb"` 时，
  `CreateUser` 一定追加 `GRANT ... ON ALL TABLES` **和**
  `ALTER DEFAULT PRIVILEGES ... GRANT`（`db_users.go:186`、
  `db_users_sql.go:275`）。仅这条 default ACL 就已经足以阻止 `DROP ROLE`：
  脚本用临时角色 `p4e_diag_probe`（只执行 `ALTER DEFAULT PRIVILEGES`，
  不建表、不授任何表权限）复现了同样的 `2BP01`。
- 因此本任务要求的 `POST users {database:"appdb"}` + `DELETE` 组合，
  在 PostgreSQL 上**不使用额外清理就永远无法成功**；这不是 `p4e_probe`
  测试表造成的。
- 补救验证：对 `p4e_user` 执行 `DROP OWNED BY "p4e_user"` 后再
  `DROP ROLE "p4e_user"` 立即成功，`pg_roles` 归零。脚本把这条记为诊断 NOTE，
  不改变 FAIL 判定。

修复方向（供实现方判断，本次未改代码）：agent 的 PostgreSQL `DeleteUser`
不能只发 `DROP ROLE`，需先清除依赖。`DROP OWNED BY` 只作用于当前连接的
数据库，而权限/default ACL 可能分布在多个数据库；稳妥做法是先枚举该角色
在 `pg_shdepend` 中的依赖数据库，逐个连接执行 `DROP OWNED BY`，再
`DROP ROLE`。至少要在该 server 的授权路径覆盖的数据库上先清理。

## 7 凭据与日志

- 创建请求体在 `0600` 临时文件里，DSN 只经 `--data-binary @file` 传给 curl；
  `docker run -e` 的 argv 中没有密码（改用 `0600 --env-file`）。
- 容器内管理查询走 unix socket + `postgres` 角色，不带密码；
  登录探针的密码经 stdin 写入容器内 `0600` pgpass 文件。
- `GET /api/v1/database/servers/pg1` 与证据表从未出现 DSN/password；
  扫描 panel 与 PostgreSQL 日志均未命中任何 fixture 密码或完整 DSN。
- 证据文档与脚本输出中密码一律 `<redacted>`；脚本 `redact` 覆盖
  `PG_ROOT_PASS` / `ADMIN_PASS` / `DB_PASS` / `DB_NEW_PASS` / `DSN_VALUE`。

## 8 复核命令

```bash
bash -n scripts/accept-p4-postgres.sh
ADMIN_PASS=<redacted> ./scripts/accept-p4-postgres.sh; echo "exit=$?"
```

预期：37 checks，3 failed（DELETE 及其两个交叉验证），EXIT 1。
DELETE 缺陷修复后，同一条命令应变为 37/37 PASS、EXIT 0。

---

## 2026-12-05 DROP ROLE 依赖修复复验

修复：PostgreSQL `DeleteUser` 先执行 `DROP OWNED BY <role>`（当前 admin DSN 连接的 appdb），
再 `DROP ROLE`，清掉 table privileges/default ACL 依赖。

复验（当前树运行时镜像 `saopanel:p4-pg-fix`）：

```text
RESULT: POSTGRES USERS E2E PASS (34 checks, 0 failed, 3 notes)
```

限制：`DROP OWNED` 只覆盖当前 admin 数据库；角色在其他数据库的依赖仍需逐库清理。

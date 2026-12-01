<div align="center">

# saopanel

**轻量、AI 原生、BYOK 免费的 Linux 服务器管理面板**

把每一次服务器变更，变成可审计、可验证、可回滚的操作。

[![Go](https://img.shields.io/badge/Go-1.23+-00ADD8?logo=go&logoColor=white)](https://go.dev/)
[![Vue](https://img.shields.io/badge/UI-Vue%203%20%2B%20Arco-42b883?logo=vue.js&logoColor=white)](https://arco.design/vue)
[![SQLite](https://img.shields.io/badge/DB-SQLite-003B57?logo=sqlite&logoColor=white)](https://sqlite.org/)
[![Linux](https://img.shields.io/badge/OS-Linux%20%2B%20systemd-FCC624?logo=linux&logoColor=black)](https://www.kernel.org/)
[![License](https://img.shields.io/badge/License-AGPL--3.0-blue.svg)](#许可)

[产品介绍](#为什么是-saopanel) · [特色功能](#特色功能) · [安装](#安装) · [快速开始](#快速开始) · [从源码构建](#从源码构建) · [设计文档](#文档)

</div>

---

## 为什么是 saopanel

saopanel 是一个面向 AI 时代重新设计的 Linux 服务器管理面板。它围绕一个核心原则构建：**服务器上的每一次变更都应当可审计、可验证、可回滚**。AI 也遵循同一套边界——通过强类型工具执行，写操作需要审批，失败可以恢复。

它用 Go 写成两个二进制：

- **`saopanel`**：控制面。负责 Web UI、REST/SSE API、模块注册、AI 编排、SQLite、审计与调度。
- **`saopanel-agent`**：节点。主动外连控制面，在自己的主机上执行落盘、`nginx -t`、reload、启停服务等特权操作。

控制面不直接改系统文件，节点不开放入站端口。一个控制面可以管理多台节点；没有节点时，面板仍可启动并管理已有数据，但需要节点的操作会明确提示不可用。

saopanel 的取舍很明确：

- **高频运维能力要做全**：网站、文件、日志、计划任务、监控、终端、应用商店、数据库、容器、安全。
- **低频且维护成本高的不做**：邮箱、FTP、WAF、防篡改、Windows、多租户。
- **AI 是可选层，不是必需品**：关闭 AI 后，建站、文件、监控、终端等能力 100% 可用，且不产生 AI 相关内存与连接。

## 特色功能

### 1. 网站管理：把配置当成代码

saopanel 不把站点看成“几个 Nginx 命令”，而是一个可版本化、可回滚的配置对象。

- **三种站点类型**：静态站、PHP 站、反向代理。
- **接管现有 Nginx**：读取 `nginx -T` 的真实输出，识别已有 `server` 块；原配置不删，先备份，再迁移到面板的配置目录。
- **六步变更协议**：预检 → 渲染 → 生成 pending 版本 → agent 落盘 → `nginx -t` → reload → 提交版本。任一步失败都会回滚，并保留 `nginx -t` 原文。
- **不可变配置版本**：每次成功变更保存一份 Nginx 配置快照，**不含 `www/` 网站源码**；可查看 diff、恢复旧配置。恢复只恢复配置字节，不恢复站点行字段（域名、root、runtime 等），并会生成新版本。
- **删除进回收站**：站点配置进入 30 天回收站，`www/` 站点文件保留；可恢复，也可永久删除。
- **配置放在面板自己的树里**：`/opt/saopanel/state/site-conf/` 是事实源，Nginx 只 include 它。卸载或重装 Nginx 不会带走站点配置。

### 2. AI 助手：能执行，但每一步都能收住

saopanel 把 AI 放在受约束的执行层：它通过注册过的工具操作服务器，写操作需要审批，失败可以回滚。

- **BYOK，永久免费**：填自己的 OpenAI 兼容 `base_url`、`key`、`model`；Key 加密落库，日志与 API 只返回掩码。
- **强类型工具**：每个能力都是注册过的工具，内部只拼 `argv`，永不 `sh -c`。
- **风险分级**：`read` 自动放行；AI 的 `write` / `destructive` 需要审批并输入目标名；人类管理员在 UI 上直接执行，破坏性操作二次确认。
- **写前三道闸**：白名单检查 → 审批/确认 → 写前快照；写后校验，失败自动回滚。
- **工具清单反映真实能力**：没装 Nginx 时，`site.*` 工具根本不会出现在清单里，AI 不会“幻想”自己能建站。
- **会话历史（已实现）**：对话与工具调用可回放。
- **A4/A5（代码已实现，部分真机 E2E）**：项目文档记忆、任务看板、五套场景技能包、Token/时延/审批统计、每日只读巡检与 webhook、MCP JSON-RPC 出口均已落地；顶层 `POST /mcp` 已接入，写操作复用审批。MCP 接受 admin/operator/viewer 会话或 `Authorization: Bearer pk_...` API Key，并把 role/key/scopes 传入工具调用：viewer 只读、operator 普通写需审批、destructive 需要 `destructive` scope。Cookie 会话仍要求 CSRF，Bearer Key 不需要。官方 MCP SDK `1.12.0` StreamableHTTP 客户端已实测 initialize / tools.list（viewer 54 工具）/ tools.call `system.info` 成功；Claude Code / Cursor 真实客户端仍未测试。工具目录预算已按工具规模改为 5/8/12/40/64KB 档位，112 个工具约 34.7KB，未再依赖固定 12KB 折叠。

关闭 AI 模块后，不注册工具、不建协程、不占缓冲区；RSS 与“没有这个模块”一致。

### 3. 应用商店：装软件，不绑数据

Nginx、PHP-FPM、MariaDB/PostgreSQL 等运行时由应用商店安装，面板本身不预装、不 bundle；Redis r2 已接入并启用 `requirepass`，`redis.pass` 只允许 `redis`/root 读取。

- **manifest 驱动**：安装、卸载、启停、状态、版本回滚都由应用包描述。
- **签名索引与升级**：`index.json` + `index.json.sig`（Ed25519）、manifest sha256、generation 原子缓存、热刷新与升级 job；`runtime: docker` 应用由安装 job 写入托管标签，Docker 模块自动识别。
- **能力登记**：`nginx` 提供 `web-server` 能力，站点模块声明依赖；没有安装时站点页给出明确空态，而不是假装可用。
- **数据与程序分离**：程序在 `/opt/saopanel/apps/<id>/`（版本化、不可变），应用的可变数据在 `/opt/saopanel/data/<id>/`，站点配置在 `/opt/saopanel/state/site-conf/`。
- **卸载不删数据**：卸载 Nginx 最多让站点暂时不可访问；重装后站点列表、配置、证书、日志、备份原样恢复。
- **应用清单位于独立仓库**：[saopanel-apps](https://github.com/Asunano/saopanel-apps) 维护可安装应用与模板。

数据库也按这个模型接管：MariaDB/PostgreSQL 已完成自动登记、建库/删库、账号/授权/改密和站点绑定；数据库页从服务器级入口操作，而不是先注册一个只读库。服务器级备份/恢复已通过 MariaDB/PG 真机闭环；站点备份含关联库 dump 也已通过真实 E2E。Redis r2 正在运行并启用认证；Redis 模块通过固定 `redis.manage` agent 工具工作，agent 读取 `redis.pass` 并仅以 `REDISCLI_AUTH` 传给包内 `redis-cli`，面板不读密码；v1 仅支持本机/co-located agent。

### 4. 十六个模块，一套导航

菜单、标题、图标、分组和顺序全部由后端模块注册表投影，前端不硬编码。

| 分组 | 模块 |
|---|---|
| 概览 | 首页、监控 |
| 站点 | 网站、应用商店、数据库、Redis、容器 |
| 运维 | 文件、日志、计划任务 |
| 智能 | AI 助手 |
| 系统 | 终端、接管、系统、设置 |
| 安全 | 安全 |

模块是编译集成的：随二进制发布，按需惰性启动，可单独隐藏。每个模块可以注册自己的菜单、路由、工具、权限和校验器。

> **此前实现状态（test12，2026-11-30；当前部署见下方 final4 更新）**：`site`、`database`、`redis`、`ai`、`logs`、`cron`、`appstore`、`file`、`monitor`、`system`、`terminal` 已有真实业务（`takeover` 为 test15 新增，见下方更新）；`dashboard` 已有资产概览/节点；`settings` 已有面板信息/2FA/TLS/会话/AI 操作页，并提供受控的 `panel.yaml` 子集编辑（日志级别、HTTP 端口、`allowed_ips`、`trusted_proxies`、2FA 公网强制、TLS、Docker 白名单）；端口/TLS 修改需重启，其他字段仍需手改；`security` 已有只读安全页、入口门禁、TOTP 2FA、SSH 加固与 ufw 防火墙 v1 写操作。桌面已截图（含 monitor/system/terminal/site/database/appstore/security/redis/settings）；移动端 security/redis 已截图；无 500/pageerror；完整视觉回归未做。数据库已进入 server-first 路径，站点绑定/解绑已在测试机验证；删除/恢复绑定代码/单元/SQLite 测试审核通过（迁移 0029 `bindings_json`；恢复绑定失败只警告，不阻止站点恢复），未做测试机浏览器验收；MariaDB/PG 服务器级备份/恢复、删库前安全 dump、站点备份含库 dump 均已通过真机闭环；远端 adopted/readonly TCP 已联调（adopted 全管理写操作、readonly 写 403）；Redis r2 已启用认证；Redis 模块 v1 已实现（admin-only status/SCAN/key 详情/单 key 删除/RDB 备份下载，本机/co-located）；防火墙 v1 仅 ufw 写操作已实现（测试容器无 ufw，真实 ufw E2E 已在 Debian 12/ufw 0.36.2 通过）；DatabaseServer 解除纳管已完成（`DELETE /api/database/servers/{id}?confirm=id`；adopted/readonly 无绑定可解除，managed 409 `database_server_managed`，未知 mode 403，有关联绑定 409；只清 server/catalog/secret/backup metadata，不删真实数据库/服务/备份文件）；终端 PTY 已从占位变为真实链路：浏览器 WS → panel ticket/WS → agent 出站 WS → `/bin/sh`（测试机实际 shell，root=true），本地 ws 与公网 wss 均 101，`pwd=/root`、echo=`TERM_E2E`、exit reason=`shell_exit`；一次性 ticket 10min、二次使用/无 ticket 401、admin gate；单节点 2 会话、空闲 10min、总时长 30min、256KB 背压、断开清理均有测试；页面/键盘/粘贴/resize/断线重连已过 typecheck/lint/build；命令/输出/ticket 不进审计。terminal 长时/非 root 已用缩短配置验证（test15/test16）；真实 10min idle / 30min lifetime 浸泡已通过（test16 一次性容器，生产默认 idle 10min/lifetime 30min，未设 SAOPANEL_TERMINAL_*；A-idle 600.2s idle_timeout、B-lifetime 1800.3s lifetime_timeout/59 次保活，总耗时约 30m31s；关闭后无 shell/sleep 残留；审计 600208ms/1800001ms；面板无 5xx，/terminal 无 pageerror/console error/失败请求；证据 saopanel-term-soak-result.json、saopanel-term-soak.out.log、soak-terminal-page.png；临时容器/卷已删除，主容器未动）；24h 未做；SSH 加固已实现（HTTP 预演/应用、admin 公钥前置、受控 Include、`sshd -t/-T`、reload、失败回滚、旧端口 24h），真实 host E2E 已通过（Debian 12/OpenSSH 9.2p1/systemd 252；含 UI changed 阻塞修复）；24h 到期真实 VM E2E 已通过（state until 注入 no-op/过期删除/reload/2222关闭/2223可用）；未实际等待24h；真实 systemd unit swap 验证通过；未覆盖原生发行版镜像/该场景浏览器 UI；可选面板 HTTPS 已在测试机最终部署启用（自签名，HTTP 保留，HTTP/HTTPS health 200）；test12 部署 build `2026-11-29T22:23:30Z`，镜像 `saopanel:test12-20261130`（id `d24a65b8431996344297e6b3e1b8ad0985ce43fce48bbcda1eee00db331e7cda`，74,531,517 B），容器 `Up (healthy)`；`make ci` 仍未全绿。
>
> 真机验证补充：test12 部署 build `2026-11-29T22:23:30Z`，镜像 `saopanel:test12-20261130`，容器 `Up (healthy)`，bridge `0.0.0.0:8080->8080` / `127.0.0.1:8443->8443`；panel sha `0fe99d07d907a1556ba985af2c43fd3c6d96f2bc7e2afe1226921b22d908c682`，agent sha `331196cf78678054f33bda7db724c617effc96f4521a0641da81befe5ebf013e`，容器内哈希一致；SSH 代码随最终 build 部署，真实 host E2E 已通过（Debian 12/OpenSSH 9.2p1/systemd 252）；发现并修复 dry-run `plan.changed` 未回填导致 `SecuritySSHHarden.vue`“应用”按钮不可用的 UI 阻塞 bug（`internal/sshdharden/harden.go`，新增 `TestSSHDryRunReportsChangedWithoutWriting`）；migrations 0030/0031 applied；设置页会话管理 `GET /api/auth/sessions`（不含 token_hash）与 `DELETE /api/auth/sessions/{id}`（当前会话 409 `cannot_revoke_current_session`）已实现，迁移 `0031_auth_session_public_id.sql` 增加 `sessions.public_id`；真实测试：会话 A/B，B revoke 后 authenticated=false，当前 A 409；DatabaseServer 解除纳管 200 且 MariaDB 数据库列表不变，managed 409；设置页 chunk 含会话/恢复码。测试机 Appstore：MariaDB r3、PostgreSQL r7、Nginx r4、PHP-FPM r4、phpMyAdmin r7、Redis r2 全部 running。MariaDB 备份 2936 bytes、PG 备份 1332 bytes；站点备份 `text` E2E：size 2304、manifest `databases/0001.sql`、restore 200、DB/index 回滚、`text.conf` 未变、site version=2，临时 sitebak 已清理。远端 adopted/readonly TCP 已联调：adopted 可纳管/列库列账号/建库/建用户/授权/改密/删用户/删库，readonly 读 200、所有写 403，DSN 不回显、secret 0600；临时资源已清理。adopted TCP 无 PATH 工具时回退包内 `mariadb-dump`/`mariadb`（PG 为 `pg_dump`/`psql`），新二进制删库 200、pre-drop dump 2366 bytes、job succeeded、DROP 后库/catalog 不存在；PATH 仍无 `mariadb-dump`。终端本地 ws 与公网 wss 均 101；安全只读接口全部 200；TOTP 2FA 临时实例 E2E 通过；恢复码重生成 `POST /api/auth/2fa/recovery-codes` 需密码+code，旧码失效、新码只显示一次，未启用 409；现有容器 `require_2fa_on_public:false` 是临时联调配置（原配置已备份）。Redis r2：`redis.pass` 0600 `redis:redis` 64 hex，`requirepass` 生效；`www-php` 无密码 TCP `NOAUTH`、socket `Permission denied`，正确密码 TCP `PONG`，AOF/key 重启保留。Linux 目标包矩阵通过（database 136 PASS / 7 SKIP 缺 DSN）；全量 Go 矩阵 57/57 PASS（policy 需 TMPDIR=/tmp，详见 Go 测试矩阵条）；appstore 旧 fixture 已修；包契约 `161 checks, 0 failed`。`make units-check` PASS（`units-check: units match install.sh`）：`Makefile` 已从硬编码 `/etc/nginx/conf.d` 改为 `/etc/nginx`，并收紧为只匹配 `ReadWritePaths=` 行的完整路径 token；`deploy/systemd/*.service` 与 `install.sh` 生成结果逐文件一致；负向回归覆盖 panel unit 写入 `/etc/nginx` 失败、agent unit 缺独立 `-/etc/nginx` 失败。`make ci` 未运行完整流程（工作区 dirty 400+ 条，`verify-clean` 会失败）。Docker 8081 publish 已移除，Cloudflare → 源站的 socat 自签名仍是测试方案；`web/index.html` 与 `web/dist/index.html` 均为 LF，`web/dist` 已重建。容器内 panel 已改为 `saopanel` 运行、agent 仍 root；managed socket/peer 身份匹配，数据库列表不再 stale；测试机 adopted DSN 已迁移为 saopanel socket/peer（备份 `/root/saopanel-dsn-backup-test12/`，不打印密码）。
> **Fresh 全生命周期 E2E（2026-11-30）**：使用 `saopanel:test12-20261130`、全新卷、全新管理员 setup 后 15 模块；MariaDB/PHP-FPM/Nginx/Redis 安装 job `j59c95e1f403d046e254e52b6`/`jfad164bb009c6037d10866b3`/`jcff0520d9239662c99fce724`/`j11728af5529fcf29fbf3735a` 均 succeeded。MariaDB auto managed/socket/running；freshdb/freshuser/授权通过，freshuser 连接 freshdb `SELECT 1` + 建表插入查询通过；freshsite 创建并绑定 freshdb；服务器级备份 job `jbfa53e51d38ed7b2b96f0953` succeeded、size=2215、下载 200、sha256 `fb200a6bac8c66e00059972c79f940b7e90f58484b12468e5809744839627273`；`docker restart` 后 app 四项/服务器/freshdb/freshsite/bind 全部恢复；fresh 容器/卷已清理，主容器与主数据未受影响。
> **Fresh PostgreSQL E2E（2026-11-30）：test12 镜像、全新 `/srv/saopanel-fresh-pg`、临时容器、bridge `127.0.0.1:18081->8080`、share ro；全新 setup 15 模块。PostgreSQL 安装 job `j02487b6a07c4038e386f288c` succeeded；Appstore running；`/run/saopanel/postgresql` 2770 postgres:saopanel-db；socket `.s.PGSQL.5432` 0770 postgres:saopanel-db；`id postgres` 含 saopanel-db。自动登记 `postgresql managed/socket/running`；API 建库 `pgfresh`、用户 `pgfreshuser`、授权均 200；包内 `sbin/psql` 用 TCP+密码连接 `pgfresh` 执行 `SELECT 1` 成功（密码未打印）。`docker restart` 后 postgresql running、server managed/socket/running、列库 200、pgfresh 和 pgfreshuser 保留、SELECT 1 成功；临时容器/卷已清理，主容器 test12 未动。**
> **Fresh E2E 修复**：1) panel 容器改为 `saopanel` 运行、agent 仍 root；entrypoint 用 `setpriv` 并纠正 `state/panel.yaml` 权限，解决 fresh managed MariaDB/PostgreSQL 的 unix_socket/peer 身份不匹配。2) appstore boot 改为 agent job：`Start` no-op，`StartBoot()` 在 `handOverQueue` 后提交 `KindAppStart`，等待 ExecutorReady，失败可重试；主容器 boot 日志 `app.boot.submit` 5 个 job；`appstore.test`/`appinstall.test` PASS。3) DB secret 路径改为 `<root>/state/secrets/databases`；entrypoint 幂等迁移旧 `<root>/secrets/databases`；主容器 adopted DSN 一次性迁移 root/postgres -> saopanel socket/peer（备份 `/root/saopanel-dsn-backup-test12/`，不打印密码）。4) Dockerfile/install.sh/entrypoint 将 mysql/postgres 加入 `saopanel-db`；socket `mysql:saopanel-db 0770`；满足包契约，MariaDB 后 `saopanel` 用户/角色有管理权限。5) fresh appinstall：entrypoint umask 泄漏（子 shell 内 077，之后 022）、appdirs `ensureAppTreeDir` 0755、`TestInstallDirectoriesTraverseUnderUmask077`、Dockerfile `addgroup saopanel www-php`。测试：appinstall 全 PASS、appstore PASS、lintarch 0、Linux build 通过。
> **Fresh 边界**：MariaDB 与 PostgreSQL 已在不同 fresh 卷分别验证 managed/socket 安装、自动登记、建库/用户/授权、连接、重启恢复；MariaDB fresh 同时带 PHP/Nginx/Redis；已在同一 fresh 卷完成 MariaDB+PostgreSQL+Nginx+PHP-FPM+Redis 全栈，卸载重装保留数据（证据 `/root/stack-evidence/`）。正式 Dockerfile 构建验证已通过（saopanel:formal-test4；formal-test3 为历史）；主容器已切换 formal-test4，正式产物 hash 与 test12 不同；24h 到期真实 VM E2E 已通过（state until 注入 no-op/过期删除/reload/2222关闭/2223可用）；未实际等待24h；真实 systemd unit swap 验证通过；未覆盖原生发行版镜像/该场景浏览器 UI；真实浏览器 UI SSH apply 已通过（headless Chromium；截图 ssh-ui-plan/applied/security）；此前 test12 全页矩阵 305 checks / 0 failed；test16 跨浏览器矩阵 308 页面断言 + 14 交互（首轮 322 项中 WebKit /security 4 项因 Cloudflare 边缘/Rocket Loader 竞态空白，定向复跑 14/14 PASS）；test15 仅 smoke 复验 `/takeover`、`/system` 与移动端 `/takeover`；Dashboard 资产概览/节点与 Settings 面板信息/2FA/TLS/会话/AI 操作页已实现；受控的 panel.yaml 子集（日志级别、HTTP 端口、allowed_ips、trusted_proxies、2FA 公网强制、TLS、Docker 白名单）可编辑，其他字段仍需手改；端口/TLS 修改需重启；Firefox/WebKit 桌面与移动视口均已跑；真实移动设备未测；make ci 未全绿（工作区 400+ 条 dirty）；测试机 2FA off/self-signed 仍是临时配置。
>
> **2026-11-30 增量**：模块数 14→15（后续新增 `takeover`，现为 16），新增 `redis` 模块（Order 135，`/redis`，组件 `redis`）；防火墙 v1 仅 ufw 写操作已实现；Redis 模块 v1 已实现；Appstore/direct backend 修复 runtime_directory、net_bind_service、start/stop 失败不清理版本树、files app 判定与 PHP-FPM 日志权限；可选面板 HTTPS 测试机最终部署采用 bridge 网络 + `panel_tls.listen ":8443"` + `-p 127.0.0.1:8443:8443`（HTTP 8080 保留，测试机方式，非产品默认）；test12 部署已完成（build `2026-11-29T22:23:30Z`，镜像 `saopanel:test12-20261130`，容器 `Up (healthy)`）。
>
> **test12 最终部署证据（build `2026-11-29T22:23:30Z`）**：`/api/modules` 15 个含 redis；公开入口 `https://saopanel.losn.cc/b5ee3cabda` 200；HTTP/HTTPS health 200；Redis `/api/redis/status` 200（7.2.9、dbsize=1、aof_enabled=true、maxmemory_policy=noeviction）、`/keys` 返回 `saopanel_persist_key`、`/backups` 200；真实备份 `redis-20261129-171332.rdb` 208 bytes、sha256 `032051de3a89d8238d432d2e4fd4188e0546f7da6c0eb13af7fd01e472a4e06c`，下载 sha 一致、文件头 REDIS，删除后列表 0；PING=PONG，AOF/RDB/key 未删除。SSH dry-run 503 `ssh_config_missing`；防火墙 `GET /rules` 200 `available=false`/`reason_code=firewall_ufw_missing`，dry_run 503；另行 QEMU Debian 12/ufw 0.36.2 真实 E2E 已通过（apply/undo、guard rollback、restart resume、delete failure；TestRealUFWE2E PASS 约 53.8s）；主容器仍无 ufw/503。Appstore 6 应用 running；panel 进程用户 `saopanel`、agent `root`；DB server 行 adopted/secret 均 running；MariaDB 列库 200 count=2、PostgreSQL 列库 200 count=1，stale 缺省/false；服务账号 socket/peer `SELECT 1` 成功；无 `database.secret_dir ... permission denied` 日志；boot job：mariadb `ja667c849042e33655a26564c8`、nginx `j4f25573567ea6899f178ca71c`、php-fpm `jcdd8dfd7b0f6fda6d71caa0f3`、postgresql `jf1b8da10db51001e86fdbc73`、redis `j841dd2cacd37559b6ad9af084`。视觉：桌面 `/monitor`、`/system`、`/terminal`、`/site`、`/database`、`/appstore`、`/security`、`/redis`、`/settings` 全页截图，移动端 390x844 `/security`、`/redis` 已截图；无 500/pageerror；15 菜单、监控节点在线、系统页面板信息正常、终端显示高风险警告和“未连接”、站点/数据库/应用商店正常、移动端侧栏折叠为菜单按钮；截图在 `C:\Users\Asuna\AppData\Local\Temp\saopanel-shots\`（monitor.png/system.png/terminal.png/site.png/database.png/appstore.png/security-mobile.png/redis-mobile.png）；完整多浏览器/多分辨率视觉回归与移动端交互全流程未做。

> **Go 测试矩阵（2026-11-30）：`golang:1.23-bookworm`，`CGO_ENABLED=0`，`GOMAXPROCS=2`，`TMPDIR=/dev/shm`，`go test -p 1 ./... -count=1`；源码打包包含未跟踪文件与 `web/dist`。71 个包，57 个有测试；首轮 56 PASS + 1 个环境性 FAIL：`internal/core/policy` 的 `TestPolicyBypassSet/prefix_trap` 因 `/dev/shm` 本身是策略根被判 `nested_mount`；用 `TMPDIR=/tmp` 复跑 PASS。最终 **57/57 PASS**，14 个无测试文件，无 panic、无编译失败、无真实断言回归。关键包：`internal/agentcore` 11.366s PASS、`internal/modules/database` 43.353s PASS、`internal/modules/site` 6.299s PASS、`internal/site` 19.757s PASS、`internal/jobs` 19.641s PASS。首轮 4m47s（含模块下载）；证据 `C:\Users\Asuna\AppData\Local\Temp\saopanel-gotest.log`、`saopanel-policy-test.log`。边界：未跑 `make ci`，不声称完整 CI 全绿；真实环境测试（Nginx/UFW/sshd E2E）未设置环境变量未执行；非 `-v` 输出无法统计实际 `t.Skip`。`make ci` 仍未全绿；工作区 dirty 400+ 条，`verify-clean` 未跑。**

> **正式 Dockerfile 构建验证（2026-11-30，formal-test4）：当前工作区（含未跟踪文件/web/dist）执行 `deploy/Dockerfile`，`--build-arg VERSION=0.1.0-formal-test4 --build-arg COMMIT=2e31cf9-dirty --build-arg BUILD_TIME=2026-11-30T12:20:37Z`；build RC=0，86s（热缓存）。镜像 `saopanel:formal-test4`，image id `sha256:e6e8e1b1e021e542d14c59fb96ad35fd86b60065b9fd8f8d25f1f573df92f3a1`，size `72,444,352` bytes，amd64/linux；build stage `golang:1.23-bookworm`，runtime `alpine:3.20`。二进制：panel `20,983,960` B sha `c922f54b...8381`；agent `12,066,968` B sha `e0e7b606...cc8f`；`go version -m` = go1.23.12，`-trimpath=true`，`CGO_ENABLED=0`；`-version` 均为 `0.1.0-formal-test4 (commit 2e31cf9-dirty, built 2026-11-30T12:20:37Z, linux/amd64)`。smoke：fresh 卷 + 端口 18089，health 200；`/api/modules` 16 含 takeover；`/takeover` 200；`/dashboard` `/site` `/database` `/settings` `/terminal` `/takeover` 均 200；Chromium 39 项断言 38 PASS，唯一 FAIL 为 `/favicon.ico` 404（浏览器自动请求，非应用错误）；无 pageerror、无应用 4xx/5xx；未挂主数据卷（Dashboard 资产 0）。与 test16 差异：Go 1.23.12 vs 本地 Go 1.26.5，二进制 hash 不同，不能混用；镜像 72.4MB vs test16 124MB（增量构建产物）。**formal-test4 已于 2026-11-30T12:52:56Z 部署到测试机主容器（healthy，16 模块含 takeover，运行证据见“formal-test4，历史部署”记录）；未发布到生产；构建自 dirty 工作区（`2e31cf9-dirty`），不是正式发布产物。** 边界：未跑 `make ci`；仅 Chromium 单次 smoke；构建依赖热缓存，冷启动更久；BuildKit 缓存占用约 0.8GB，未 prune。此前 `saopanel:formal-test3`（`0.1.0-dev`，Go 1.23，15 模块，image id `sha256:f1c67c7f8960ee08a26b8b6e5db2af046f59f05d09fecf596a0454c4afb57b1d`，size `72,222,290`，panel `20,938,904` sha `7f41468a...97af6`，agent `11,952,280` sha `34c77223...dc2`，端口 18084）为历史验证，保留供检查。**

> **真实浏览器 UI SSH apply（2026-11-30）：QEMU Debian 12/OpenSSH 9.2p1/systemd 252；panel `18080/e2eui`，Playwright Chromium 登录；SSH 加固 modal 填 `2223`/`deploy`/禁 root+密码；预演显示 `changed:true`、目标 `2223/2222`、公钥 `found/valid`；hostname 确认后“应用加固”可点；apply 200 `changed/reloaded true`；VM `sshd -T` port `2223+2222`、`permitrootlogin no`、`passwordauthentication no`、`kbdinteractive no`；`ssh -p 2223 deploy` 成功；无 pageerror/console error/5xx。截图：`C:\Users\Asuna\AppData\Local\Temp\saopanel-shots\ssh-ui-plan.png`、`ssh-ui-applied.png`、`ssh-ui-security.png`。`SecuritySSHHarden.vue` 已显示“计划变更 changed”和“公钥检查 found/valid”，安全页 chunk 含“计划变更”/“公钥检查”，随 test12 部署。边界：headless Chromium；桌面 Chromium/Firefox/WebKit + 移动端 Chromium 共 305 checks / 0 failed；24h 到期真实 VM E2E 已通过（state until 注入）；未实际等待24h；reload 失败浏览器提示未重复（后端已测）。**

> **SSH 24h 到期真实 E2E（2026-11-30）：QEMU Debian 12/OpenSSH 9.2p1/systemd 252；VM SSH 2222，apply 到 2223，escape state `port-escape.json` 0600，`until` 约 apply+24h；2222/2223 均监听。把 `until` 改未来（+2h）重启 agent：Expire no-op，2222/2223 仍监听。把 `until` 改过去（-2h）重启 agent：2 秒内 state 文件移除；`sshd -t` OK；`sshd -T` 只剩 port 2223；2222 不再监听，`ssh -p 2222` connection refused，`ssh -p 2223 deploy` 成功；ssh.service active/reload success；managed 配置只剩 Port 2223；无额外端口。未发现新 bug；通过 state 时间注入模拟 24h，不是实际等待；真实 systemd unit swap 验证通过；未覆盖原生发行版镜像/该场景浏览器 UI；删除失败的真实系统级回滚仍未单独造。**

> **SSH sshd.service 变体真实 E2E（2026-11-30）：QEMU Debian 12/OpenSSH 9.2p1/systemd 252；VM 内停用/移除 `ssh.service`，创建真实 systemd unit `/etc/systemd/system/sshd.service`，`systemctl enable --now sshd.service`，`sshd.service active (running)`；另起测试专用 recovery sshd 2999 仅防锁死，随 VM 销毁。dry-run `unit=sshd.service`、current 2222、target 2223+2222、escape 2222、changed=true、公钥 found/valid。apply 200 changed/reloaded=true、unit=sshd.service；`systemctl status sshd` reload 成功；`sshd -T` port 2223+2222、permitrootlogin no、passwordauthentication no；2222/2223 监听；`ssh -p 2223 deploy` 成功；escape state unit=sshd.service。注入 past until 重启 agent：2s 内 state 移除；`sshd -t` OK；`sshd -T` 只剩 2223；2222 关闭/`ssh -p 2222` connection refused；`ssh -p 2223` 成功；`sshd.service` reload 成功；managed 配置只剩 Port 2223。未发现 bug；现有 detectUnit 已支持 sshd.service，apply/Expire 都正确。边界：不是原生只提供 sshd.service 的发行版镜像，而是真实 systemd unit 复制并完全移除 ssh.service 文件后验证；audit API 没有 unit 字段，以 harden plan/apply 的 unit 为准；未在 sshd.service 场景重跑浏览器 UI。**

> **Dashboard/Settings UI（2026-11-30）：test12 主容器；Dashboard 资产概览网站 1、数据库服务器 2（运行 2）、应用 6/6、安全发现 1/1（共 4 项）；Settings 面板信息版本/commit/数据目录/数据库健康/在线节点 1/1/面板 HTTPS 已启用；2FA/TLS/会话/AI 区域保留。移动端 390x844 dashboard/settings 无横向溢出、卡片单列、设置页添加模型弹窗可开/不超宽/Esc 关闭；Playwright 38 项断言 0 失败，无 pageerror/4xx/5xx。截图：`C:\Users\Asuna\AppData\Local\Temp\saopanel-shots\dashboard-ui.png`、`settings-ui.png`、`dashboard-mobile.png`、`settings-mobile.png`、`dashboard-nodes.png`、`settings-dialog.png`、`settings-mobile-dialog.png`、`settings-ai.png`。修复 ProviderDialog Base URL 提示与输入框并排覆盖，改为纵向 field-stack；前端 typecheck/build 通过，test12 已包含。控制台仅 favicon 404 和 Cloudflare 注入脚本被 CSP 拦截（预期，非应用错误）。**

> **Settings 访问与网络（2026-12-01，源码 + 网络验收）：** 设置页新增“访问与网络”Tab（admin-only）：`security.allowed_ips`、`security.trusted_proxies`、日志级别、HTTP 端口、2FA 公网强制、面板 HTTPS 和 Docker 开关/白名单；`GET/PUT /api/settings/panel` 严格 JSON、仅管理员、审计写入；保存只改 YAML 节点并返回 `restart_required=true`，不热生效、不自动重启。空 `allowed_ips` 在 UI 明确提示“不限制”；回环地址与 `/healthz`、`/api/health`、`/agent` 始终保留。配置/网络、API 中间件、设置 HTTP 与模块挂载 Go 测试在 Linux 测试机通过；前端 typecheck/lint/全部 node tests 通过。临时面板网络验收：外部 session 403、health 200、受信 XFF 200、非受信 XFF 403、容器回环 200（`/root/saopanel-ip-allowlist-evidence.txt`）；完整锁出提示浏览器交互仍为部分。

> **2026-11-30 更新（formal-test4，历史部署）**：主容器 `saopanel:formal-test4`（镜像 id `sha256:e6e8e1b1e021e542d14c59fb96ad35fd86b60065b9fd8f8d25f1f573df92f3a1`），容器 `a221a79c509002e9172e81b387ee8c9102efb6181e2eb736d0fdc22c1e61f3c6`，Version `0.1.0-formal-test4`，commit `2e31cf9-dirty`，build `2026-11-30T12:20:37Z`，启动 `2026-11-30T12:52:56Z`；panel sha `c922f54bbd0b18367240442a917a3e2300cd86da43876f1f67b3fd756f558381`，agent sha `e0e7b60648ab68c6441290fc59bed91417ec9c69630b09fc263f963a498acc8f`（Go 1.23.12）。配置未变：bind `/srv/saopanel/data:/opt/saopanel`，`8080:8080`、`127.0.0.1:8443:8443`，`unless-stopped`，bridge，4 个 SAOPANEL env；panel.yaml 未改（sha `b9b6edd8b46acf7cc976d19217a1a55919e51cdfabb4dfaac6a01d7c20a36b27`）。验证：HTTP/HTTPS/公网 health 200，`nodes_online=1`；`/api/modules` 16 含 `takeover`；`/api/takeover/runtimes` 200，nginx `managed_by_panel=true`（1.31.9），`/takeover` 显示“面板已管理”；`/dashboard` `/takeover` `/system` `/site` `/database` `/settings` `/terminal` 全 200 且挂载，无 pageerror/应用 4xx/5xx；移动端 390×844 `/takeover` 无横向溢出；Appstore 6 应用 running；MariaDB/PostgreSQL running；站点列表 200 含 `text`；Redis dbsize=1；`/phpmyadmin/` 200。截图 `C:\Users\Asuna\AppData\Local\Temp\saopanel-shots\formal4-main-{dashboard,takeover,system,site,database,settings,terminal}.png`、`formal4-main-takeover-mobile.png`。回滚：旧 test16 容器 `saopanel-test16-old-20261130T125217Z`（停止，保留），test16 镜像保留；备份 `/root/saopanel-deploy-20261130T125217Z/`（panel.yaml、容器/镜像 inspect）；回滚步骤 `docker rm -f saopanel` → `docker rename saopanel-test16-old-20261130T125217Z saopanel` → `docker start saopanel`。发现：站点 `text` 实际访问 403，原因是旧卷 `/opt/saopanel/www/text` 为 `0770 root:root`，nginx worker `saopanel` 无权穿越；错误日志早于本次部署（2026-11-29 15:51），是旧卷遗留权限，不是 formal-test4 回归，未擅自修改；启动时一次 agent link refused，1 秒内重试恢复；周期性 `database.server_auto_register_skipped adopted` WARN 仍存在。边界：formal-test4 是当时测试机部署，但构建自 dirty 工作区（`2e31cf9-dirty`），不是正式发布产物，未发布到生产；仅 Chromium 验收，Firefox/WebKit 未在 formal-test4 上重跑；容器无 systemd；2FA off/self-signed 临时配置；`make ci` 未跑（工作区约 425 条 dirty）；未 commit/stage。
>
> **此前部署（test16，2026-11-30T05:57:54Z）**：主容器 `saopanel:test16-20261130`（id `sha256:af010806206ca6457513f48ebabe6653b5ef602ba1be081795dd4dd58dfe65aa`），容器 `39bfb91f0fbe04860a216247feaad549d56665296d4cdd14a446e1a2d7cc9943`，Version `0.1.0-test16`，commit `2e31cf9-dirty`，build `2026-11-30T05:57:54Z`；panel sha `0ff7eda45d189d0ee495abc1062d74d339dcdc3b6efa52a2fed84281da5b64f2`，agent sha `ee1d866d83967973d7d7a14c8a57f46a3a22b21b07149cc211032cec9393fd4d13`；`/api/modules` 16 含 `takeover`，HTTP/HTTPS/公网 health 200，`/takeover` 200，移动端 390×844 无横向溢出；回滚点 `/root/saopanel-deploy-20261130T061830Z/`，旧 test15 容器 `saopanel-test15-old-20261130T061830Z`，test15/test13/test12 镜像保留。
>
> **test16 本轮修复**：1) `siteexec.go` 的 setpriv 解析改为 `/usr/bin/setpriv` → `/bin/setpriv` → `exec.LookPath` 兜底，拒绝 busybox applet（Alpine `/bin/setpriv` 是 busybox，不支持 `--reuid`），无可用 setpriv 时按原语义回退；`TestConfigTestRunsAsTheServingAccount` 在 Alpine+util-linux、Debian、golang:1.24 均通过，整包 `agentcore` 139 PASS / 0 FAIL / 2 SKIP。2) takeover P2：`runtime.detect` 的 nginx `managed_by_panel` 现包含“宿主 nginx 已被面板接管”（指针软链 `/etc/nginx/conf.d/saopanel.conf` 或 `/etc/nginx/http.d/saopanel.conf` 指向 `<root>/etc/nginx/saopanel.conf` 且 body 含 site-conf include）；接管成功后 `/takeover` 显示“面板已管理”，不再显示“面板未接管”和“接管 Nginx”按钮；边界：只读指针与 body，不解析宿主 `nginx.conf`，宿主配置回退但软链残留时仍可能显示 managed，真实状态以 plan 为准。3) takeover P3：`NginxTakeoverDialog.vue` 成功态不再显示“预演结果缺少 plan token”警告（条件追加 `!result.applied && !result.rolled_back`）。4) 真实 UI E2E：takeover smoke 36/36 PASS（Alpine `apk add nginx`，预演→hostname→apply→刷新 P2→弹窗 P3→幂等→移动端），主容器 28/28 PASS；截图 `C:\Users\Asuna\AppData\Local\Temp\saopanel-shots\ui16-*`。5) compose 入口门禁：`deploy/docker-compose.yml` 新增 `SAOPANEL_ENTRANCE: ${SAOPANEL_ENTRANCE:-off}`；compose 默认关闭门禁；开启需 `SAOPANEL_ENTRANCE=on` + `SAOPANEL_ENTRANCE_PATH=<随机路径>`；`on` + 空路径是 fail-closed（除 `/healthz` 等白名单外 404），不是关闭；Go 默认行为未改。Compose 真机校验：默认 `/`=200；`on`+path `/`=404、path=200；`on`+空路径全 404 仅 healthz 200；已 `down -v`。6) 终端：`waitTermExit` 测试截止 8s→12s，覆盖 lifetime 1.5s + 7s 清理升级；断言未放宽；`TestTerminalLifetimeTimerExpiresDespiteActivity` ×10 PASS；产品清理预算未改。7) 边界与观察：首次 test16 smoke 预演出现过一次 503，随后两次完整复跑与 curl 正常，未复现、未定位；主容器日志周期性 WARN `database.server_auto_register_skipped ... management_mode=adopted` 是日志噪声，未修；容器无 systemd；2FA off/self-signed 临时配置；fresh Docker 卷 `share/manifests` 为空；多节点远端接管未做；`make ci` 未跑（约 420 dirty，`verify-clean` 会失败）；未 commit/stage。
>
> **test16 跨浏览器矩阵（2026-11-30）**：11 页（dashboard/site/database/appstore/monitor/system/takeover/terminal/security/redis/settings）× 4 组合（Chromium 桌面、Firefox 桌面、WebKit 桌面、Chromium 移动 390×844）× 7 断言 = 308 项；移动端交互抽检 14 项（侧栏开合、settings 添加模型弹窗、database 创建库弹窗、security SSH 弹窗、无 pageerror）= 14/14 PASS。首轮合计 322 项 / 失败 4 项，全部集中在 WebKit `/security`：整页空白、`h1` 为空、2 条 `Failed to load resource: Timeout was reached`；请求为 `GET /assets/index-CtSQWW8e.js :: Load request cancelled`，无 HTTP 4xx/5xx。随后 5 次加载（3 次探测 + 2 次完整断言复跑）全部正常，定向复跑 14/14 PASS。结论：Cloudflare 边缘/Rocket Loader 与 WebKit 模块加载竞态，直连源站 20/20 正常，不是产品代码缺陷；未修复，作为观察记录。截图：`C:\Users\Asuna\AppData\Local\Temp\saopanel-shots\test16-matrix-<page>-<chromium|firefox|webkit|mobile>-20261130104649.png`（44 张）、交互截图、`test16-matrix-security-webkit-rerun1-20261130110046.png`、`...rerun2...png`；结果 JSON `test16-matrix-results-20261130104649.json`、`test16-matrix-webkit-security-rerun-20261130110046.json`。边界：Firefox/WebKit 桌面 1440×900 与移动视口 390×844 均已跑；真实移动设备未测；移动端宽表 960px 局部横向滚动（页面级无溢出）。
>
> **test16 移动视口矩阵（2026-11-30）**：Firefox 移动 390×844 77 checks / 0 failed（11 页 × 7）；WebKit 移动 390×844 77 checks / 0 failed；合计 154 checks / 0 failed；22 张截图 `test16-matrix-<page>-<firefox-mobile|webkit-mobile>-20261130110438.png`。边界：移动视口不等于真实设备（无 isMobile/移动 UA/触摸手势/软键盘/安全区）；未做交互抽检。
>
> **WebKit 空白根因（2026-11-30，Cloudflare 边缘，不是产品代码）**：直连源站 `http://23.94.128.9:8080/b5ee3cabda` 的 WebKit networkidle 20/20 挂载，0 空白，入口 0 失败；域名 `https://saopanel.losn.cc/b5ee3cabda` 9 次 networkidle 中 5 次最终空白（56%），1 次 105s 后才挂载；固定 2s 20/20 空白，空白页 `preloads=0`、入口未执行。域名 HTML 1876B vs 源站 595B；Cloudflare Rocket Loader 把 `type="module"` 改成 `type="<hash>-module"`，注入 `rocket-loader.min.js` + JSD 内联脚本；JSD 被面板 CSP `script-src 'self'` 拦截（`unsafe-inline`）。域名入口 JS 3 个请求、1 个 `Load request cancelled`；源站 2 个请求全 200。用源站干净 HTML + Cloudflare 静态资源仍 10 次仅 6 次挂载；Node HTTP/1.1 代取资源 10 次 9 次挂载。结论：Cloudflare 边缘路径/Rocket Loader 与 WebKit 模块加载竞态，不是 Vite `modulePreload` 或产品构建；未改产品代码，未修复。建议：面板域名改 DNS-only 直连源站，或关闭 Cloudflare Rocket Loader、Speed Brain/Speculation Rules、HTTP/3 后复测；E2E 等待条件改为 `#app` 子节点 > 0 或 `h1` 出现，不用 networkidle/固定 2s；不改 `build.modulePreload`，不改产品代码。证据：`C:\Users\Asuna\AppData\Local\Temp\saopanel-pw\edge-security-raw.html`、`origin-security-raw.html`；`test16-matrix-mobile-firefox-webkit-results-20261130110438.json`、`test16-matrix-webkit-mobile-security-rerun-20261130110848.json`、`test16-matrix-webkit-mobile-flake-probe-20261130111142.json`。
>
> **此前进展（test15，2026-11-30；当前见上方 test16 更新）**：模块数 16，新增 `takeover`（Order 145，Group 系统，路径 `/takeover`，组件 `takeover`，HTTP `/api/takeover`）。宿主运行时探测与 Nginx 接管已实现：固定 agent 工具 `runtime.detect` 与 `nginx.adopt`；`GET /api/takeover/runtimes`、`GET /api/takeover/nginx`、`POST /api/takeover/nginx?dry_run=1`、`POST /api/takeover/nginx`（body `{plan_token, confirm}`，admin-only，无 agent 503）。`nginx:alpine` 真实二进制 5 个子场景通过，单测 27 PASS；主容器 MariaDB/PostgreSQL 探测 `available=true`、`managed_by_panel=true`、版本 10.11.18/16.14。终端新增 `SAOPANEL_TERMINAL_IDLE`/`SAOPANEL_TERMINAL_LIFETIME` 测试缝（显式 Options > env > 生产默认 10m/30m；非法/0/负值忽略；只能缩短，不能放宽），关闭按 session id 清理，HUP→TERM→KILL；Linux 12 个 Terminal/PTY 测试 PASS，非 root agent（uid 1000）PTY/命令/resize/退出通过。同一 fresh 卷全栈 E2E 已通过：MariaDB + PostgreSQL + Nginx + PHP-FPM + Redis，站点同时绑定两库，站点备份含两份 dump（MariaDB 2248、PG 1249/643），restore 200；卸载保留数据、重装恢复。前端 `/takeover` 独立页面已上线，系统页不再重复挂载；此前 test12 全页矩阵 305 checks / 0 failed；test16 smoke 36/36、主容器 28/28；test15 仅 smoke 复验 `/takeover`、`/system` 与移动端 `/takeover`。最终部署 `saopanel:test15-20261130`（id `sha256:e7fc4f7eda7179e6b43517819ffce0f495b6157df68cbbbfe36298af790003e9`），容器 `7e7bf9ad094eff8cc645b72330e0880529fed4a9aefc4e3b0a843ed50328f20b`，Version `0.1.0-test15`，commit `2e31cf9-dirty`，build `2026-11-30T03:53:01Z`；panel sha `41d62e530b2f467e1a4e7592ed8994391f166aae426c03a2127b19be4dcc3833`，agent sha `a1e3640f7777d28041e745f2a00a99c223e38305182b3fbd9210975a621c6315`；`/api/modules` 16，`/takeover` 200，移动端 `/takeover` scrollWidth=390；回滚点 `/root/saopanel-deploy-20261130T040948Z/`，旧容器 `saopanel-test13-old-20261130T040948Z`。边界：容器无 systemd；Alpine 包布局 + Debian 布局已验证，其他发行版待补；多节点远端接管未实现；`takeover` 仅本机/co-located；fresh Docker 卷初始 `share/manifests` 为空，smoke 需从主容器复制 manifests；测试机仍 2FA off/self-signed TLS；`make ci` 未全绿（工作区 dirty，`verify-clean` 会失败）。

### 5. 多节点：控制面与节点解耦

- 控制面与节点之间使用 **WSS 主动外连**，节点不需要开放入站端口，容易穿过反向代理和 NAT。
- agent 上报主机快照、执行被下发的操作；控制面统一鉴权、审计和限制资源。
- v1 的多节点边界是“能看 + 单节点操作”；批量扇出、迁移和滚动升级留给后续版本。

### 6. 为 1C1G 设计

- 控制面目标常驻内存 **25MB 级**，agent 目标 **8MB 级**。
- `--tiny` 低内存档：更低的 `GOGC`、更小的 `GOMEMLIMIT`、60 秒采样，并关闭持久化指标历史。
- 常驻进程只做控制面；备份、解压、扫描等重任务出子进程，避免一个任务拖死整台机器。
- systemd 单元自带 `MemoryHigh` / `MemoryMax` / `CPUQuota` / `TasksMax` 资源穹顶。

### 7. 安全默认拒绝

- **没有 shell**：工具只产出 `argv []string`，不经过 shell，不支持字符串拼接命令。
- **三环路径策略**：系统区永不可写；面板代管区自动登记；用户工作区授权后使用。`..`、符号链接逃逸、不可授权路径全部拒绝。
- **两条写路径**：人类管理员 UI 直接执行，破坏性操作二次确认；AI/工具写操作必须审批；两条路径都先做白名单检查。
- **SSH 加固**：只通过固定工具 `sec.ssh.harden` 下发端口/禁 root/禁密码决策；agent 校验管理用户公钥、备份 0600、写受控 Include、`sshd -t/-T`、reload，失败回滚，旧端口保留 24h。
- **可选面板 HTTPS**：独立第二 listener，HTTP 始终保留；TLS 1.2+、HTTP/2；HTTPS 启动失败不阻断 HTTP，`/api/health` 的 `panel_tls.error` 可见；无外部证书时自签名 ECDSA P-256（2 年，SAN 含监听 host/hostname/localhost/127.0.0.1/::1/本机接口；key 0600，已存在不覆盖）；设置页与系统页有卡片，改配置需重启；不支持面板自身 ACME。
- **快照与回滚**：写前快照、写后校验、失败恢复；审计记录 `request_id`、`argv`、diff 摘要和审批人。
- **入口门禁**：首次访问使用随机路径；登录后下发限时门禁 Cookie；未通过门禁时根路径返回 404。它是反扫描层，不是认证的替代品。
- **会话与 API Key**：浏览器会话 Cookie 为 `HttpOnly; SameSite=Strict`，所有 cookie 认证的写请求走 `X-CSRF-Token` 双提交；脚本使用 `Authorization: Bearer pk_...`，数据库只存 SHA-256，默认不允许 Destructive，admin 需显式加 `destructive` scope。
- **限流与连接上限**：每客户端 IP 300 req/min；HTTP/HTTPS listener 共享 500 全局 / 50 单 IP 连接预算，超限直接断开。`/healthz`、`/api/health` 豁免限流，回环地址不受单 IP 连接限制。
- **无外部资源**：前端不加载 CDN、web font、分析脚本；CSP 默认 `default-src 'self'`。

> 可选面板 HTTPS 已在测试机最终部署启用（自签名，HTTP 保留，settings 页截图已做），不支持面板自身 ACME 自动签发；防火墙 v1 写操作已实现（仅 ufw；测试容器无 ufw，真实 ufw E2E 已在 Debian 12/ufw 0.36.2 通过）；SSH 加固已实现，真实 host E2E 已通过（Debian 12/OpenSSH 9.2p1/systemd 252）；24h 到期真实 VM E2E 已通过（state until 注入 no-op/过期删除/reload/2222关闭/2223可用）；未实际等待24h；真实 systemd unit swap 验证通过；未覆盖原生发行版镜像/该场景浏览器 UI；TOTP 2FA、设置页会话与恢复码重生成已在隔离实例/测试机验证，现有测试容器为联调临时关闭 public 强制；桌面已截图（含 monitor/system/terminal/site/database/appstore/security/redis/settings）；移动端 security/redis 已截图；无 500/pageerror；生产认证未做；Fresh 全生命周期：MariaDB/PHP-FPM/Nginx/Redis 通过；MariaDB 与 PostgreSQL 已在不同 fresh 卷分别验证 managed/socket 安装、自动登记、建库/用户/授权、连接、重启恢复；MariaDB fresh 同时带 PHP/Nginx/Redis；已在同一 fresh 卷完成 MariaDB+PostgreSQL+Nginx+PHP-FPM+Redis 全栈，卸载重装保留数据（证据 `/root/stack-evidence/`）。正式 Dockerfile 构建验证已通过（saopanel:formal-test4；formal-test3 为历史）；主容器已切换 formal-test4，正式产物 hash 与 test12 不同。

### 8. 移动端可用的界面

- Go 二进制内嵌前端资源，发布不需要额外的静态文件服务。
- Vue 3 + Vite + TypeScript + Arco Design Vue 原版默认主题，不覆盖组件样式。
- 页面只使用受控的 UI 包装层和三套页面模板，避免每个模块长成不同的后台。
- 手机宽度下侧栏变抽屉，事实块折叠为单列；目标是“在手机上完成一次建站和一次回滚”。

## 当前实现状态（2026-12-01）

> 下表描述**当前工作区代码**，不是已发布版本。工作区仍有大量未提交改动（2026-12-01 最终核对 775 项 dirty），`make ci` 的 `verify-clean` 必然失败；正式发布前必须在干净 commit 上重跑。标“未验证”的项目表示代码或单测存在，但没有对应的真机/浏览器 E2E 证据。

> **2026-12-01 final4 证据快照**：测试机 `23.94.128.9` 已部署 `0.1.0-final5-20261201T104233Z`，容器 healthy；panel SHA256 `FC128288AA685CD85766E63E855B269DFB59EF998C071455C291B7E57F8A257C`，agent SHA256 `8544182A948101BD02246C9C8D6316994EF17CF93E5C6138132C766E56F3F158`；回滚容器 `saopanel-before-final5-20261201T104233Z`。final4 日志生命周期真实 E2E 通过：RUN1 超限/过期日志 rotated=2 compressed=2 errors=0；RUN2 将归档 mtime 调为 3 天前、max_age_days=1、无新轮转，deleted=2 errors=0（`/root/saopanel-log-lifecycle-evidence.txt`），并修复“无轮转时不清理旧归档”的真实缺陷。Chromium/Firefox/WebKit 96 项矩阵为 final3 产物，final4 未重跑。qemu-user-static 下 arm64/armv7 二进制及临时实例健康检查通过（非真机）。Docker 200 容器、SeaweedFS S3、bytemark WebDAV、真实 HTTP 签名索引、IP 白名单网络验收均有测试机证据；24h soak 已在 final4 重新启动（PID 1483906，`/root/saopanel-soak-final5/soak.tsv`），未满 24h。

| 能力 | 状态 | 证据与边界 |
|---|---|---|
| 文件 v1 | 已完成 | list/stat/read/write/mkdir/rename/delete/copy/move/search、流式上传下载；上传/下载已加管理员鉴权，下载强制 `Content-Disposition: attachment` |
| 文件 v2 | 代码完成（真实后端 E2E 通过） | chmod/chown、tar.gz/zip 压缩解压（路径逃逸/符号链接校验）、回收站恢复/彻底删除/保留期；真实后端 E2E 已完成 mkdir/write/stat/chmod 0640/tar.gz 压缩/删除进回收站/恢复/解压/彻底删除/目录删除，全部 PASS（`/root/saopanel-file-v2-evidence.txt`）。`chown` 成功路径仍需 root/足够权限；浏览器 UI 交互未单独覆盖 |
| 计划任务类型 | 代码完成 | `shell` / `backup` / `url` / `log`；Linux 测试机 `cron`/`store`/`scheduler`/`jobs` 测试 PASS；备份是目录级 tar.gz，不自动生成数据库 dump；日志清理只允许面板日志目录与 `/var/log` |
| 服务 / 进程 | 代码完成 | systemd unit 列表 + start/stop/restart/reload/enable/disable（固定 `system.service*`，禁止任意 shell）；`/proc` 进程列表 + SIGTERM（PID 1/agent/面板/内核线程受保护）；systemd-enabled 容器 agent E2E 已验证：node 在线、`system.services` 200、stop/start 200、`systemd-journald` stop 拒绝；真实裸机 systemd 浏览器 E2E 未做 |
| 日志生命周期 | 已验证（手动 Run，final4） | `internal/loglife` + `deploy/install.sh` logrotate fallback；final4 真实 E2E：RUN1 超限/过期日志 rotated=2 compressed=2 errors=0；RUN2 归档 mtime 置 3 天前、max_age_days=1、无新轮转 deleted=2 errors=0（`/root/saopanel-log-lifecycle-evidence.txt`）；修复“无轮转不清旧归档”缺陷。真实 systemd 主机跨日定时调度、磁盘满未验证 |
| 监控历史 / 告警 | 代码完成 | 60s 采样、SQLite 7 天、1h/24h/7d 降采样、规则 CRUD、事件 ack/close、webhook 渠道；24h 采样/告警浸泡进行中（final4，未满 24h）；真实 HTTPS webhook E2E 未做 |
| Settings | 代码完成 | 面板/账户安全/访问与网络/用户与密钥/云备份/更新/维护/AI 模型；`GET/PUT /api/settings/panel` 可编辑日志级别、HTTP 端口、`allowed_ips`、`trusted_proxies`、2FA 公网强制、TLS、Docker 白名单；其他 `panel.yaml` 字段仍需手改；端口/TLS 修改需重启。IP 白名单/trusted_proxies 已在临时面板完成网络验收（外部 session 403、health 200、受信 XFF 200、非受信 XFF 403、容器回环 200；证据 `/root/saopanel-ip-allowlist-evidence.txt`）；锁出提示的完整浏览器交互仍为部分 |
| 应用商店 v1 | 代码完成（本地签名源已验证） | Ed25519 签名索引、原子缓存、热刷新、升级 job、失败保留旧版本；`runtime: docker` 已通过真实 Docker daemon 完成安装/升级/失败回滚/卸载 E2E。真实 HTTP 签名索引源已验证 `mode=signed/manifest_count=1`、refresh 200，篡改返回 `422 appstore_index_signature_invalid` 且旧缓存保留；证据 `/root/saopanel-appstore-index-evidence.txt`。公网镜像和真实应用包升级 E2E 仍未做 |
| Docker / 容器 | 代码完成 | Docker Engine API over Unix socket；容器/镜像/网络/Compose；默认关闭、admin-only、白名单、typed confirm；真实 daemon E2E 已完成（Docker 29.10.1/API 1.57，含 `runtime: docker` 生命周期）。分页/缓存已实现；真实 daemon 218 个容器（200 bench+18）下首屏 50 条 3.6–4.9ms、200 条 21ms、搜索 3ms，证据 `/root/saopanel-docker-bench-evidence.txt`；仅本机/co-located |
| M7 发布 | 部分完成 | `latest.txt` / `SHA256SUMS` / `versions.json` Ed25519 签名、三架构构建与 ELF/build-info 校验、安装器验签、安装器已安装版本比较与降级门禁、离线包公钥验签、升级前 DB 备份、面板每日更新检查与设置页 UI 已实现；`tests/release-signature-test.sh` 22 PASS、`tests/installer-downgrade-test.sh` 35 PASS。arm64/armv7 已在 qemu-user-static 下运行二进制与临时实例（modules=16/tools=127，非真机）；生产 key/公网镜像未上线；24h soak 进行中；真实 HTTPS 升级/降级 E2E 未做 |
| AI 工具覆盖率 | 基本完成 | database 32、security 14、redis 6、site 22（13/13 计划操作）、appstore 9、docker 14、file 17、cron 8、system 5、monitor 5、logs 4、backup 4（`backup.site/database/panel/list`，无菜单 tool-provider）；security 的 firewall enable/disable/flush 按设计不提供；terminal/settings 仍为 human-only，尚未形成正式书面豁免 |
| AI A4/A5 | 代码完成 | 文档记忆、任务看板、五套技能包、统计、每日巡检、顶层 `/mcp` 已实现；MCP 支持会话/API Key 与 role/scope 传播，viewer 只读、operator 写审批、destructive 需 scope；工具目录 40KB/64KB 档位已通过测试（112 工具约 34.7KB）；页面已进 final3 96 项跨浏览器矩阵；官方 MCP SDK 客户端已验证，真实模型 Provider 与 Claude Code/Cursor 未做 |
| RBAC / 子账号 / API Key | 代码完成 | admin/operator/viewer 三角色；API Key `pk_` + scope，默认禁 Destructive；会话角色每次请求从数据库读取，角色变更立即生效。2FA 已按用户拆分（迁移 `0038_per_user_totp.sql`，`auth_totp(user_id)` / `auth_recovery_codes(user_id, code_hash)`；旧单例归最小 admin）；真实多用户浏览器 E2E 未做；operator 的模块 REST 写操作仍保守地仅限 admin |
| 云备份（S3/WebDAV/rclone） | 代码完成（部分真机） | local/S3/WebDAV/rclone Provider、站点/数据库备份自动上传/prune、远端恢复、Settings“云备份”Tab、`saopanel backup remote status/test` 已实现；rclone 使用已运行 `rclone rcd`，真实 `v1.76.0` local backend 已验证上传/分块读取/stat/list/delete；SeaweedFS S3 兼容与 bytemark WebDAV 已验证 `backup remote test: ok`（证据 `/root/saopanel-storage-evidence/s3.txt`、`webdav.txt`）；真实 AWS/OSS/COS/R2/OneDrive 仍未验证 |
| 选定节点 invoke | 代码完成 | `POST /api/invoke` 支持 `node_id`，新增 `POST /api/nodes/{id}/invoke`；未知节点 404、离线 409、非法 422；页面节点上下文与 AI chat `node_id` 已接入；多节点批量扇出仍未做 |
| stable/beta 更新通道 | 代码完成（生产未上线） | 面板每日检查签名 `versions.json`（默认 24h，后台可调）、stable/beta、降级标记与设置页 UI 已实现；安装器已比较已安装版本并拦截降级，生产发布源/公钥未上线，真实 HTTPS 升级 E2E 未做 |
| 跨浏览器 / 24h soak | 跨浏览器已验证（final4）；24h 进行中 | final4：Chromium/Firefox/WebKit × 1920/390 × 16 页共 96 用例，0 横向溢出；WebKit `/security`、`/settings` 首轮出现导航中断 fetch 的 pageerror，fresh rerun 0 错误；临时实例无 Redis，`/redis` 503 console 错误为预期。证据 `/root/saopanel-final4-matrix-evidence.txt`。final4b 浸泡 PID 1504693，`/root/saopanel-soak-final5/soak.tsv`，未满 24h |

可重复的验证命令（Linux 或目标机执行更可靠）：

```bash
go test ./internal/modules/file ./internal/cron/... ./internal/modules/system \
  ./internal/modules/monitor ./internal/metrics ./internal/modules/settings \
  ./internal/appstore/index ./internal/dockerctl ./internal/modules/docker \
  ./internal/auth ./internal/update ./internal/storage ./internal/ai/loop -count=1
go run ./internal/tools/lintarch
cd web && pnpm typecheck && node scripts/lint-web.mjs && node --test scripts/*.test.mjs
```

`web/dist` 只在最终集成时统一构建一次；不要用旧的 `web/dist` 判断新页面是否已交付。

## 架构

```text
                         ┌──────────────────────────────┐
  浏览器 ── REST / SSE ──▶│        saopanel 控制面        │
                         │  WebUI · API · 模块注册表      │
                         │  AI 编排 · 审计 · 调度         │
                         └──────────────┬───────────────┘
                                        │ SQLite (WAL)
                                        │ WSS（agent 主动外连）
                         ┌──────────────▼───────────────┐
                         │       saopanel-agent          │
                         │  落盘 · nginx -t · reload     │
                         │  systemd · 子进程 · 探活       │
                         └──────────────┬───────────────┘
                                        │
              ┌─────────────────────────┼─────────────────────────┐
              ▼                         ▼                         ▼
          Nginx / OpenResty        PHP-FPM / MySQL / Redis    Docker / 系统服务
```

技术基线：

| 层 | 选择 |
|---|---|
| 语言 | Go 1.23+，不引入 AI 框架 |
| 进程 | 两个常驻二进制 + 按需短命 job；不拆微服务 |
| 数据库 | SQLite WAL；单写者队列；接口预留 PostgreSQL 扩展位 |
| 前端 | Vue 3 + Vite + TypeScript + Arco Design Vue |
| 通信 | 浏览器 REST + SSE；节点 WSS 主动外连 |
| 部署 | 一键脚本（systemd）、Docker Compose、手动二进制 |
| 架构 | x86_64 主，arm64 / armv7 同步构建；不依赖 CGO |

## 安装

### 环境要求

| 项 | 要求 |
|---|---|
| 系统 | Linux + systemd |
| 架构 | x86_64 / arm64 / armv7 |
| 权限 | 安装脚本需要 root |
| 磁盘 | 至少 200MB 可用空间 |
| 内存 | 1C1G 可运行；`--tiny` 为低内存档 |
| 容器 | Docker + Docker Compose（可选） |

### 方式一：GitHub Releases（当前公开签名源，推荐）

```bash
curl -fsSL https://github.com/Asunano/saopanel/releases/download/v0.1.0/install.sh | sudo bash
```

`install.sh` 内置本次发布的 Ed25519 公钥
（`msOYiZh3S30zZsWcpahH9kPLzRQ/pXN7ZONdDFeO6lA=`），会强制验签 `latest.txt`、
`SHA256SUMS`、`versions.json`。Release 资产是扁平布局（`RELEASE_LAYOUT=flat`），
安装器会依次尝试 `<base>/<channel>/...` 与 `<base>/...`，两种布局不会混用。

已在 Debian 12 + systemd 252 真机完成安装、重启、同版本幂等升级与 systemd
服务启停验证；证据见 [`docs/evidence/v0.1.0-release.md`](docs/evidence/v0.1.0-release.md)。

### 方式二：自建静态镜像（任意 HTTPS 站点）

安装器同样只依赖一个稳定的 HTTPS 目录。把签名后的 `make mirror` 产物
`dist/mirror/` 上传到任意静态站点后，执行：

```bash
BASE=https://<host>/saopanel
# 从独立可信渠道取得并固定 Ed25519 公钥；不要只信同一下载站上的 pubkey 文件。
PUBKEY='<base64 Ed25519 公钥>'
if [ -f /usr/bin/curl ]; then curl -fsSLO "$BASE/install.sh"; else wget -O install.sh "$BASE/install.sh"; fi
sudo SAOPANEL_BASE_URL="$BASE" bash install.sh --pubkey "$PUBKEY" --tiny
```

镜像目录结构：

```text
install.sh
install.sh.sha256
stable/latest.txt
stable/latest.txt.sig
stable/saopanel_<version>_linux_<arch>.tar.gz
stable/SHA256SUMS
stable/SHA256SUMS.sig
stable/release-manifest.json
stable/release-pubkey.txt
```

`make release` 默认要求 Ed25519 签名 key；没有 key 时只有显式 `ALLOW_UNSIGNED=1`
才会生成无签名测试包。生成方式：

```bash
SAOPANEL_RELEASE_SIGNING_KEY=/secure/release-signing-key.pem make mirror VERSION=0.1.0
# 然后上传 dist/mirror/ 到 https://<host>/saopanel/
```

安装器在解析版本前先验 `latest.txt.sig`，在计算包哈希前先验 `SHA256SUMS.sig`；
签名缺失、坏签名或公钥不匹配都会中止。未提供 `SAOPANEL_RELEASE_PUBKEY`（或
`--pubkey`）时仍会做 HTTPS 和 SHA256，但会明确打印“未验签（UNSIGNED）”，不会
声称已验签。`release-manifest.json` 只作清单，安装器不把它当信任根。
`--offline` 在提供 `--pubkey` / `SAOPANEL_RELEASE_PUBKEY` 时强制要求
`SHA256SUMS` + `SHA256SUMS.sig`；目录里有 `latest.txt` 时先验 `latest.txt.sig`。
未提供公钥时仍只校验本地 SHA256，并明确打印“未验签（UNSIGNED）”。

签名 key 的生成/保存、公钥分发和本地校验命令见 [`deploy/README.md`](deploy/README.md#发布包)。
arm64/armv7 已通过 ELF class/machine 与 Go build-info 校验（`GOARCH`、`CGO_ENABLED=0`、
`GOARM=7`），但本轮没有在真机执行；需要运行时证据时按 qemu 或真机另行验证。
systemd 路径已在 Debian 12 / systemd 252 真机验证：unit 安装、重启恢复、
同版本在线升级、systemd 服务列表与启停均通过；测试实例 root 为
`/opt/saopanel-sysd`，端口 18088，不影响主容器。
24h soak 已随 0.1.0 主容器重新开始（`/root/saopanel-soak-0.1.0/soak.tsv`），
起始 `2026-12-01T13:13:59Z`，未满 24 小时，仍不能写“已通过”。

本地测试 Ed25519 key 已跑过完整 `scripts/mirror.sh`：生成 amd64/arm64/armv7 三个包、`latest.txt.sig`、`SHA256SUMS.sig`、`versions.json.sig` 与 `release-pubkey.txt`；`verify-release.sh` 对 latest/SHA256SUMS/versions 均验证通过，`sha256sum -c` 三个包全部 OK，`versions.json` 含三架构 URL/哈希。该签名离线目录已在 `jrei/systemd-debian:12` systemd-enabled 容器中执行 `install.sh --offline --pubkey`：RC=0，`saopanel.service`/`saopanel-agent.service` active、agent backend=systemd、healthcheck `db=ok`；同版本 `--upgrade` 再次执行 RC=0 且服务健康。证据 `/root/saopanel-installer-evidence.txt`。仍是测试 key + 容器，不代表生产 key、裸机发行版或公网镜像已发布。

仓库目前是私有的，`get.saopanel.com` 也没有上线，所以 `<host>` 必须换成你自己的可访问地址；没有这个地址时，使用下面的仓库内安装或离线包安装。

### 方式二：仓库内一键安装

在仓库根目录执行：

```bash
git clone https://github.com/Asunano/saopanel.git
cd saopanel
sudo bash install.sh --tiny
```

`install.sh` 会检查 `dist/` 里有没有当前架构的发布包；没有就用 `make release` 构建，然后调用 `deploy/install.sh --offline` 完成安装。构建需要 Go 1.23+，前端 `web/dist` 已提交，不需要 Node。没有设置 `SAOPANEL_RELEASE_SIGNING_KEY` / `SAOPANEL_RELEASE_SIGNING_KEY_B64` 时，根脚本会自动以 `ALLOW_UNSIGNED=1` 构建，并明确打印“本地未签名构建，不可用于生产”；设置 key 后同一命令会自动签名。生产分发请使用带签名 key 的 `make mirror`。

如果已经有发布包，不需要 clone：

```bash
sudo bash install.sh --package ./saopanel_<version>_linux_<arch>.tar.gz --tiny
```

发布包放在 HTTPS 地址时：

```bash
sudo bash install.sh \
  --package https://<host>/saopanel_<version>_linux_<arch>.tar.gz \
  --sha256 <sha256> --tiny
```

没有 `.sha256` 或 `SHA256SUMS` 时必须显式传 `--sha256`；脚本拒绝安装未校验的包。

如果机器上没有仓库、也没有发布包，但装有 Go 和 make：

```bash
sudo bash install.sh --from-source --tiny
```

从源码构建的包没有发布签名，安装器会提示未验签；生产部署应改用签名镜像。

私有 GitHub 仓库需要设置 `GITHUB_TOKEN`；用 `sudo -E bash install.sh ...` 或在命令中显式传入，避免 `sudo` 清掉环境变量。安装脚本的完整参数见 `deploy/README.md` 或 `bash install.sh --help`。

安装脚本只安装 `saopanel` 和 `saopanel-agent` 两个二进制，以及对应的 systemd unit。

它**不会**安装 Nginx、PHP、MySQL、Redis 或 Docker，也**不会**修改 SSH、防火墙或 crontab。Web 运行时由应用商店负责。

安装完成后：

1. 脚本会打印首次访问地址：`http://<ip>:<port>/<随机路径>`。
2. 打开该地址，创建管理员账号和密码。
3. 之后访问根路径 `/`；门禁 Cookie 过期时，已登录用户会被无感引导回入口页。
4. 忘记地址时执行：

```bash
saopanel url
```

首次安装会随机选择 `20000–31999` 的端口和 10 位入口路径，并写入 `/opt/saopanel/etc/panel.yaml`；重复安装/升级不会重新随机，也不会重置密码。

### 方式三：Docker Compose

容器默认**同时运行控制面和节点 agent**（同一容器、回环连接），开箱即有节点；容器里没有 systemd，应用的启停与站点配置仍需宿主机 agent（见备注）：

> Docker 是独立的部署/管理轨道，不进入 v1.0 服务器接管验收。容器内面板只能管理容器内那棵树；要直接管理宿主机 systemd、站点、数据库，必须使用模式 B 的宿主机 agent。

```bash
docker compose -f deploy/docker-compose.yml up -d
```

镜像默认使用 `ghcr.io/asunano/saopanel:<tag>`，也可以从源码构建：

```bash
docker build -f deploy/Dockerfile -t saopanel:v0.1.0 .
```

容器不挂载 `docker.sock`、不使用特权模式。要管理宿主机，请在宿主机安装 agent，让容器通过节点链路与它通信：

```bash
sudo bash deploy/install.sh \
  --offline ./saopanel_<version>_linux_<arch>.tar.gz \
  --agent-only --server ws://<panel-host>:8080/agent
```

### 方式四：手动二进制

```bash
cd saopanel
make build
sudo install -m 0755 bin/saopanel /usr/local/bin/saopanel
sudo install -m 0755 bin/saopanel-agent /usr/local/bin/saopanel-agent
```

再按 `deploy/systemd/README.md` 选择对应的 unit 文件。手动安装时请自行创建配置目录、数据目录和服务用户。

### 升级与卸载

以下命令在仓库根目录执行：

```bash
# 在线升级（推荐）：重新解析 latest.txt，验签后再替换
PUBKEY='<base64 Ed25519 公钥>'
sudo SAOPANEL_BASE_URL=https://<host>/saopanel \
  bash deploy/install.sh --upgrade --pubkey "$PUBKEY" --tiny

# 离线升级：先做签名发布包；提供公钥时安装器强制验 latest/SHA256SUMS 签名
SAOPANEL_RELEASE_SIGNING_KEY=/secure/release-signing-key.pem make release VERSION=<new-version>
sudo bash deploy/install.sh --upgrade \
  --offline dist/mirror/stable --pubkey "$PUBKEY" --tiny

# 卸载：保留数据、配置和站点
sudo bash deploy/install.sh --uninstall

# 卸载并删除数据（谨慎）
sudo bash deploy/install.sh --uninstall --purge
```

## 配置与数据目录

配置文件默认是 `/opt/saopanel/etc/panel.yaml`（权限 `0600`）。优先级为：默认值 < 命令行参数 < 配置文件 < 环境变量。未知配置键会在启动时直接报错，避免拼写错误被静默忽略。

常用环境变量：`SAOPANEL_ROOT`（安装根，`SAOPANEL_DATA` 是它的旧名）、`SAOPANEL_LISTEN`、`SAOPANEL_LOG_LEVEL`、`SAOPANEL_ENTRANCE_PATH`、`SAOPANEL_ENTRANCE_TTL`、`SAOPANEL_GOGC`、`SAOPANEL_GOMEMLIMIT`。

整个安装只有一棵树：`/opt/saopanel`（可用 `--root` 换）。树外只留三处指针——`/etc/systemd/system/saopanel-*.service`（软链）、接管宿主 nginx 时的 `/etc/nginx/conf.d/saopanel.conf`（软链）、以及 `/run/saopanel` 的 socket。`saopanel paths` 会把这张表打出来，`saopanel paths --check` 核对属主与模式。

| 路径 | 内容 |
|---|---|
| `/opt/saopanel/etc/panel.yaml` | 面板配置；安装脚本首次写入 |
| `/opt/saopanel/etc/agent/` | 节点 agent 的配置、token 与 node id（root-only） |
| `/opt/saopanel/state/` | SQLite、节点 token、AI 主密钥、数据库 DSN、站点配置、证书、快照、回收站 |
| `/opt/saopanel/apps/<id>/` | 应用包（版本化，`current` 指向当前版本） |
| `/opt/saopanel/data/<id>/` | 应用的可变数据；卸载应用不删除 |
| `/opt/saopanel/www/<site>/` | 站点文件根目录 |
| `/opt/saopanel/log/` | 站点日志与托管应用的日志 |

## 快速开始

1. **安装面板**，用脚本打印的地址登录并设置管理员密码。
2. 打开 **应用商店**，安装 Nginx、PHP、MariaDB/PostgreSQL 与 Redis。站点和数据库模块分别依赖 `web-server`、数据库能力；未安装时页面给出安装引导。Redis r2 已启用认证，`redis.pass` 仅 `redis`/root 可读。
3. 打开 **网站**，创建一个静态站、PHP 站或反向代理站。
4. 打开 **数据库**，从已安装的服务器直接建库、建用户；需要时把站点绑定到数据库。
5. 修改站点配置并观察 diff；保存时走六步协议，失败会保留 `nginx -t` 原文并自动回滚。
6. 在版本历史中恢复旧配置，或把删除的站点从回收站恢复；数据库服务器级备份/恢复走独立入口，MariaDB/PG 真机闭环已通过，删库前会先生成安全 dump。
7. 可选：打开 **AI 助手**，填入自己的 Key，问“这个站点为什么 502”；读取类工具自动执行，AI 写操作会弹审批。

## 从源码构建

### 依赖

- Go 1.23+
- Node.js 22+
- pnpm
- Linux / macOS 开发环境；Windows 可用于代码编辑，但构建与验收以 Linux 为准

### 常用命令

```bash
# 构建控制面与 agent（前端 dist 已提交，无需 Node）
make build

# 带 dev tag 构建，启用 -dev 本地调试
make build-dev

# 完整门禁：干净树 + 测试 + 架构 lint + 前端 lint + unit 漂移检查 + 构建 + 版本校验
make ci

# 只跑单元测试
make test

# 重新构建前端并嵌入
make web

# 生成签名发布包
SAOPANEL_RELEASE_SIGNING_KEY=/secure/release-signing-key.pem \
  make release VERSION=v0.1.0
# 仅本地测试（无 .sig）：
# ALLOW_UNSIGNED=1 make release VERSION=0.1.0-dev
```

本地启动一个隔离实例：

```bash
mkdir -p /tmp/spdev/data
./bin/saopanel -dev -listen 127.0.0.1:8121 -data /tmp/spdev/data
```

前端开发：

```bash
cd web
pnpm install
pnpm dev
```

Vite 开发服务器会把 `/api` 代理到 `127.0.0.1:8080`；控制面用 `-dev` 启动时可以跳过登录。

## 目录结构

```text
install.sh             一键引导脚本：构建或获取发布包后调用 deploy/install.sh
cmd/saopanel/          控制面入口（serve / job / healthcheck / url / entrance）
cmd/agent/             节点入口
internal/api/          HTTP/SSE 路由与中间件
internal/modules/      16 个模块（菜单、路由、工具、权限、校验）
internal/core/         注册表、路径策略、安全网、运行时、存储、supervisor
internal/site/         站点模型、模板、版本、回收站、Nginx 适配
internal/agentcore/    agent 侧工具与文件操作
internal/jobs/         job 状态机、队列、子进程隔离
web/src/               Vue 应用（api / views / components / composables / types）
web/dist/              构建产物，嵌入 Go 二进制
deploy/                install.sh、Dockerfile、Compose、systemd unit
docs/plan/             产品、架构、网站、AI、安装等设计文档
docs/design/           里程碑设计与实现清单
docs/evidence/         真机验收记录与日志
```

模块扩展的入口是 `internal/modules/<name>/`：一个模块通常包含 `module.go`（元数据/路由/依赖）、`tools.go`（AI 工具）和对应的 handler/service 文件。模块之间不互相 import，共享能力下沉到 `internal/core`。

## 设计原则

1. **AI 可关**：关掉 AI，其余功能完整可用；AI 模块关闭时不注册工具，也不占常驻资源。
2. **没有 shell**：工具只传 `argv`，永不 `sh -c`。
3. **直接接管优先**：面板自建/托管的资源默认全生命周期；只读只用于外部、无凭据或明确只读的资源。
4. **默认拒绝**：工具、命令、资源、出站连接都使用白名单；不在白名单里的操作不能执行。
5. **写操作可回滚**：人类确认或 AI 审批、快照、校验、回滚、审计是一条完整链路。
6. **数据先于运行时**：卸载软件不删数据；站点配置、证书、备份、站点代码与运行时分离。
7. **模块不互相 import**：边界用 lint 和脚本守住，避免“一个大文件 + 隐式依赖”。
8. **低内存优先**：常驻进程少、重任务出子进程、资源上限交给 cgroup。

## 路线图

| 阶段 | 目标 |
|---|---|
| **v1.0** | 单机完整可运维：建站 + 数据库 + 文件/日志/任务 + 监控/终端/系统/设置 + 安全基线；AI 可选 |
| **v1.x** | 应用商店 v1、Docker/容器、AI A4/A5、RBAC/API Key、节点选择/单节点 invoke、S3/WebDAV/rclone 云备份、stable/beta 更新检查均已在当前工作区实现（部分待真机 E2E）；剩余：多节点批量扇出、跨节点站点迁移、旧 0.x 迁移/导出 |

明确的非目标（v1）：

- 邮箱服务、FTP、WAF、防篡改
- Windows 与无 systemd 发行版
- 多租户与组织级隔离（admin/operator/viewer + API Key scope 已实现）
- 一键整机迁移
- 预装 Nginx / PHP / MySQL / Redis

## 文档

| 文档 | 内容 |
|---|---|
| [`docs/plan/00-总体计划书.md`](docs/plan/00-总体计划书.md) | 定位、技术基线、路线、决策记录 |
| [`docs/plan/01-架构详设.md`](docs/plan/01-架构详设.md) | 进程与内存、模块契约、多节点、应用商店、安全、测试 |
| [`docs/plan/02-网站管理模块.md`](docs/plan/02-网站管理模块.md) | 站点模型、Nginx 接管、六步协议、SSL、备份 |
| [`docs/plan/03-AI管理模块.md`](docs/plan/03-AI管理模块.md) | 编排、工具体系、安全网、记忆、技能、观测 |
| [`docs/plan/04-jzpanel对照与路线.md`](docs/plan/04-jzpanel对照与路线.md) | 竞品对照、宝塔直接控制思路 |
| [`docs/plan/06-安装与部署.md`](docs/plan/06-安装与部署.md) | 目录约定、install.sh、Docker、systemd、升级回滚 |
| [`docs/plan/07-其他模块规格.md`](docs/plan/07-其他模块规格.md) | 数据库、安全、备份、容器边界 |
| [`docs/plan/08-交接说明（新助手接力）.md`](docs/plan/08-交接说明（新助手接力）.md) | 当前状态与下一步 |
| [`docs/plan/09-方向修正-服务器直接接管.md`](docs/plan/09-方向修正-服务器直接接管.md) | 服务器直接接管、数据库生命周期、任务包 |
| [`docs/plan/10-完成状态矩阵.md`](docs/plan/10-完成状态矩阵.md) | 逐项完成状态、证据命令与未验证边界 |
| [`deploy/README.md`](deploy/README.md) | 三种安装方式与发布包 |
| [`web/README.md`](web/README.md) | 前端结构、构建与 lint 规则 |

## 许可

saopanel 采用 **AGPL-3.0 + 商业授权** 模式；应用包单独授权。完整许可证文本见根目录 [`LICENSE`](LICENSE)（AGPL-3.0 标准文本，版权行 `Copyright (C) 2026 SAOP`）。

商业授权咨询：`sales@example.com`（占位地址，发布前请替换为真实联系方式）。

---

> 本文描述 saopanel 的产品方向与目标形态，不代替实现进度说明。具体实现状态、验收记录与未验项以仓库代码、`docs/design/` 和 `docs/evidence/` 为准。


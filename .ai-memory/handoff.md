# Handoff Checkpoint

更新时间: 2026-11-30
当前目标: 按 `docs/plan/09-方向修正-服务器直接接管.md` 收口 M4 server-first 数据库、Redis 模块、宿主运行时/Nginx 接管、终端、M5 安全基线（SSH/ufw/2FA/HTTPS）与最终部署验收
当前基线: `master` HEAD `2e31cf9`；工作区有未提交、未 stage 的改动
当前阶段: 最终部署已完成（formal-test4 build `2026-11-30T12:20:37Z`，镜像 `saopanel:formal-test4`，容器 `Up (healthy)`，bridge 8080/8443，启动 2026-11-30T12:52:56Z）；16 个模块（新增 redis、takeover）；Redis 模块 v1 真实 API/备份验证通过；防火墙 v1 仅 ufw（最终容器 rules 200 available=false/dry_run 503，真实 ufw E2E 已在 Debian 12/ufw 0.36.2 通过）；Appstore 6 应用 running；桌面已截图（含 monitor/system/terminal/site/database/appstore/security/redis/takeover/settings）；此前 test12 全页矩阵 305 checks / 0 failed；test16 跨浏览器矩阵 308 页面断言 + 14 交互（首轮 322 项中 WebKit /security 4 项因 Cloudflare 边缘/Rocket Loader 竞态空白，定向复跑 14/14 PASS）；test15 仅 smoke 复验 `/takeover`、`/system` 与移动端 `/takeover`；无 500/pageerror；SSH 代码随最终 build 部署，真实 host E2E 已通过（Debian 12/OpenSSH 9.2p1/systemd 252；含 UI changed 阻塞修复）；24h 到期真实 VM E2E 已通过（state until 注入 no-op/过期删除/reload/2222关闭/2223可用）；未实际等待24h；真实 systemd unit swap 验证通过；未覆盖原生发行版镜像/该场景浏览器 UI；Fresh 全生命周期 E2E：MariaDB/PHP-FPM/Nginx/Redis 安装、freshdb/freshuser/授权、应用连接、freshsite 绑定、服务器级备份、docker restart 恢复均通过；MariaDB 与 PostgreSQL 已在不同 fresh 卷分别验证 managed/socket 安装、自动登记、建库/用户/授权、连接、重启恢复；MariaDB fresh 同时带 PHP/Nginx/Redis；已在同一 fresh 卷完成 MariaDB+PostgreSQL+Nginx+PHP-FPM+Redis 全栈，卸载重装保留数据（证据 `/root/stack-evidence/`）。panel 改 saopanel 运行（setpriv）、appstore boot 改 agent job、DB secret 路径迁移、mysql/postgres 加入 `saopanel-db`、fresh appinstall 权限修复均已落地；Dashboard 资产概览/节点与 Settings 面板信息/2FA/TLS/会话/AI 操作页已实现；通用 panel.yaml 参数仍不在 UI 编辑，修改需重启；takeover 已完成固定 `runtime.detect`/`nginx.adopt`、Debian/Alpine 布局指针、备份回滚与 `/takeover` 独立页面（真实 `nginx:alpine` 5/5，单测 27 PASS；多节点远端未做）；终端 `SAOPANEL_TERMINAL_IDLE`/`SAOPANEL_TERMINAL_LIFETIME` 只能缩短、session id 清理、HUP→TERM→KILL，Linux 12 个 Terminal/PTY 测试 PASS，非 root agent 通过；真实 10min idle / 30min lifetime 浸泡已通过（test16 一次性容器，A-idle 600.2s、B-lifetime 1800.3s/59 次保活、总耗时约 30m31s，关闭后无 shell/sleep 残留；24h 未做，非 root 仍为缩短配置 45s/90s）；回滚点 `/root/saopanel-deploy-20261130T125217Z/`，旧 test16 容器 `saopanel-test16-old-20261130T125217Z`；make ci 未全绿；test16 修复 setpriv 跨发行版、takeover P2/P3、compose 入口门禁、终端测试截止 12s；等待提交与最终验收

方向不变：面板对自己安装/托管的资源默认直接控制完整生命周期；只读纳管仅用于外部/无凭据资源；Docker 仍为独立轨道。

## formal-test4 当前部署（2026-11-30）

- 部署：主容器 `saopanel:formal-test4`（镜像 id `sha256:e6e8e1b1e021e542d14c59fb96ad35fd86b60065b9fd8f8d25f1f573df92f3a1`），容器 `a221a79c509002e9172e81b387ee8c9102efb6181e2eb736d0fdc22c1e61f3c6`，Version `0.1.0-formal-test4`，commit `2e31cf9-dirty`，build `2026-11-30T12:20:37Z`，启动 `2026-11-30T12:52:56Z`；panel sha `c922f54bbd0b18367240442a917a3e2300cd86da43876f1f67b3fd756f558381`，agent sha `e0e7b60648ab68c6441290fc59bed91417ec9c69630b09fc263f963a498acc8f`（Go 1.23.12）。
- 配置：未变；bind `/srv/saopanel/data:/opt/saopanel`，`8080:8080`、`127.0.0.1:8443:8443`，`unless-stopped`，bridge，4 个 SAOPANEL env；panel.yaml 未改（sha `b9b6edd8b46acf7cc976d19217a1a55919e51cdfabb4dfaac6a01d7c20a36b27`）。
- 验证：HTTP/HTTPS/公网 health 200，`nodes_online=1`；`/api/modules` 16 含 `takeover`；`/api/takeover/runtimes` 200，nginx `managed_by_panel=true`（1.31.9），`/takeover` 显示“面板已管理”；`/dashboard` `/takeover` `/system` `/site` `/database` `/settings` `/terminal` 全 200 且挂载，无 pageerror/应用 4xx/5xx；移动端 390×844 `/takeover` 无横向溢出；Appstore 6 应用 running；MariaDB/PostgreSQL running；站点列表 200 含 `text`；Redis dbsize=1；`/phpmyadmin/` 200。截图 `C:\Users\Asuna\AppData\Local\Temp\saopanel-shots\formal4-main-{dashboard,takeover,system,site,database,settings,terminal}.png`、`formal4-main-takeover-mobile.png`。
- 回滚：旧 test16 容器 `saopanel-test16-old-20261130T125217Z`（停止，保留），test16 镜像保留；备份 `/root/saopanel-deploy-20261130T125217Z/`（panel.yaml、容器/镜像 inspect）；回滚步骤 `docker rm -f saopanel` → `docker rename saopanel-test16-old-20261130T125217Z saopanel` → `docker start saopanel`。
- 发现：站点 `text` 实际访问 403，原因是旧卷 `/opt/saopanel/www/text` 为 `0770 root:root`，nginx worker `saopanel` 无权穿越；错误日志早于本次部署（2026-11-29 15:51），是旧卷遗留权限，不是 formal-test4 回归，未擅自修改；启动时一次 agent link refused，1 秒内重试恢复；周期性 `database.server_auto_register_skipped adopted` WARN 仍存在。
- 边界：formal-test4 是当前测试机部署，但构建自 dirty 工作区（`2e31cf9-dirty`），不是正式发布产物，未发布到生产；仅 Chromium 验收，Firefox/WebKit 未在 formal-test4 上重跑；容器无 systemd；2FA off/self-signed 临时配置；`make ci` 未跑（工作区约 425 条 dirty）；未 commit/stage。

## test16 部署与本轮修复（2026-11-30，此前部署）

- 主容器 `saopanel:test16-20261130`（id `sha256:af010806206ca6457513f48ebabe6653b5ef602ba1be081795dd4dd58dfe65aa`），容器 `39bfb91f0fbe04860a216247feaad549d56665296d4cdd14a446e1a2d7cc9943`，Version `0.1.0-test16`，commit `2e31cf9-dirty`，build `2026-11-30T05:57:54Z`；panel sha `0ff7eda45d189d0ee495abc1062d74d339dcdc3b6efa52a2fed84281da5b64f2`，agent sha `ee1d866d83967973d7d7a14c8a57f46a3a22b21b07149cc211032cec9393fd4d13`；`/api/modules` 16 含 `takeover`，HTTP/HTTPS/公网 health 200，`/takeover` 200，移动端 390×844 无横向溢出；回滚点 `/root/saopanel-deploy-20261130T061830Z/`，旧 test15 容器 `saopanel-test15-old-20261130T061830Z`，test15/test13/test12 镜像保留。
- 此前部署（test15，历史）：镜像 `saopanel:test15-20261130`（id `sha256:e7fc4f7eda7179e6b43517819ffce0f495b6157df68cbbbfe36298af790003e9`），容器 `7e7bf9ad094eff8cc645b72330e0880529fed4a9aefc4e3b0a843ed50328f20b`，Version `0.1.0-test15`，build `2026-11-30T03:53:01Z`；panel sha `41d62e530b2f467e1a4e7592ed8994391f166aae426c03a2127b19be4dcc3833`，agent sha `a1e3640f7777d28041e745f2a00a99c223e38305182b3fbd9210975a621c6315`；回滚点 `/root/saopanel-deploy-20261130T040948Z/`，旧 test13 容器 `saopanel-test13-old-20261130T040948Z`。
- setpriv：`siteexec.go` 按 `/usr/bin/setpriv` → `/bin/setpriv` → `exec.LookPath` 解析，拒绝 busybox applet（Alpine `/bin/setpriv` 是 busybox，不支持 `--reuid`），无可用时按原语义回退；`TestConfigTestRunsAsTheServingAccount` 在 Alpine+util-linux、Debian、golang:1.24 均通过，整包 `agentcore` 139 PASS / 0 FAIL / 2 SKIP。边界：纯 busybox（无 util-linux）仍回退 root；正式镜像有 util-linux。
- takeover P2/P3：P2 `runtime.detect` 的 nginx `managed_by_panel` 包含宿主 nginx 已接管（指针软链 `/etc/nginx/conf.d/saopanel.conf` 或 `/etc/nginx/http.d/saopanel.conf` 指向 `<root>/etc/nginx/saopanel.conf` 且 body 含 site-conf include）；接管后 `/takeover` 显示“面板已管理”，不再显示“面板未接管”和“接管 Nginx”按钮；边界：只读指针与 body，不解析宿主 `nginx.conf`，宿主配置回退但软链残留时仍可能显示 managed，真实状态以 plan 为准。P3 `NginxTakeoverDialog.vue` 成功态不再显示“预演结果缺少 plan token”警告（追加 `!result.applied && !result.rolled_back`）。
- UI E2E：takeover smoke 36/36 PASS（Alpine `apk add nginx`，预演→hostname→apply→刷新 P2→弹窗 P3→幂等→移动端），主容器 28/28 PASS；截图 `C:\Users\Asuna\AppData\Local\Temp\saopanel-shots\ui16-*`。证据：apply 后 `managed_by_panel=true`、`nginx -t` 通过、18099 返回 `ui16-ok`、`nginx.conf` 前后 hash 一致、`/etc/nginx/conf.d` 未创建、`/etc/nginx/http.d/saopanel.conf` 指向 panel include、二次 dry-run `changed=false`/adopted。
- compose 入口门禁：`deploy/docker-compose.yml` 新增 `SAOPANEL_ENTRANCE: ${SAOPANEL_ENTRANCE:-off}`；compose 默认关闭门禁；开启需 `SAOPANEL_ENTRANCE=on` + `SAOPANEL_ENTRANCE_PATH=<随机路径>`；`on` + 空路径是 fail-closed（除 `/healthz` 等白名单外 404），不是关闭；Go 默认行为未改。Compose 真机校验：默认 `/`=200；`on`+path `/`=404、path=200；`on`+空路径全 404 仅 healthz 200；已 `down -v`。
- 终端：`waitTermExit` 测试截止 8s→12s，覆盖 lifetime 1.5s + 7s 清理升级；断言未放宽；`TestTerminalLifetimeTimerExpiresDespiteActivity` ×10 PASS；产品清理预算未改。真实 10min idle / 30min lifetime 浸泡已通过（test16 一次性容器，生产默认 idle 10min/lifetime 30min，未设 `SAOPANEL_TERMINAL_*`；A-idle 600.2s `idle_timeout`、B-lifetime 1800.3s `lifetime_timeout`/59 次保活，总耗时约 30m31s；关闭后无 shell/sleep 残留；审计 600208ms/1800001ms；面板无 5xx，`/terminal` 无 pageerror/console error/失败请求；证据 `saopanel-term-soak-result.json`、`saopanel-term-soak.out.log`、`soak-terminal-page.png`；临时容器/卷已删除，主容器未动）；非 root 仍为缩短配置 45s/90s；24h 未做。
- 观察与边界：首次 test16 smoke 预演出现过一次 503，随后两次完整复跑与 curl 正常，未复现、未定位；主容器日志周期性 WARN `database.server_auto_register_skipped ... management_mode=adopted` 是日志噪声，未修；容器无 systemd；2FA off/self-signed 临时配置；fresh Docker 卷 `share/manifests` 为空；多节点远端接管未做；`make ci` 未跑（约 420 dirty，`verify-clean` 会失败）；未 commit/stage。
- 下一步：决定 commit 与完整 `make ci`；formal Dockerfile 构建/发布；可选 settings 通用 panel.yaml 编辑、Docker 独立轨道、真实 24h 浸泡（30min 已通过）。

## test16 跨浏览器矩阵（2026-11-30）

- 页面矩阵：11 页（dashboard/site/database/appstore/monitor/system/takeover/terminal/security/redis/settings）× 4 组合（Chromium 桌面、Firefox 桌面、WebKit 桌面、Chromium 移动 390×844）× 7 断言 = 308 项；移动端交互抽检 14 项（侧栏开合、settings 添加模型弹窗、database 创建库弹窗、security SSH 弹窗、无 pageerror）= 14/14 PASS。
- 首轮结果：322 项 / 失败 4 项，全部集中在 WebKit `/security`：整页空白、`h1` 为空、2 条 `Failed to load resource: Timeout was reached`；请求为 `GET /assets/index-CtSQWW8e.js :: Load request cancelled`，无 HTTP 4xx/5xx。
- 复跑：随后 5 次加载（3 次探测 + 2 次完整断言复跑）全部正常，定向复跑 14/14 PASS；结论为 Cloudflare 边缘/Rocket Loader 与 WebKit 模块加载竞态，直连源站 20/20 正常，不是产品代码缺陷；未修复，作为观察记录。
- 截图与 JSON：`C:\Users\Asuna\AppData\Local\Temp\saopanel-shots\test16-matrix-<page>-<chromium|firefox|webkit|mobile>-20261130104649.png`（44 张）、交互截图、`test16-matrix-security-webkit-rerun1-20261130110046.png`、`...rerun2...png`；结果 JSON `test16-matrix-results-20261130104649.json`、`test16-matrix-webkit-security-rerun-20261130110046.json`。
- 边界：Firefox/WebKit 桌面 1440×900 与移动视口 390×844 均已跑；真实移动设备未测；移动端宽表 960px 局部横向滚动（页面级无溢出）。

## test16 移动视口矩阵与 WebKit 空白根因（2026-11-30）

- 移动视口矩阵：Firefox 移动 390×844 77 checks / 0 failed（11 页 × 7）；WebKit 移动 390×844 77 checks / 0 failed；合计 154 checks / 0 failed；22 张截图 `test16-matrix-<page>-<firefox-mobile|webkit-mobile>-20261130110438.png`。
- 边界：移动视口不等于真实设备（无 isMobile/移动 UA/触摸手势/软键盘/安全区）；未做交互抽检。
- 直连源站：`http://23.94.128.9:8080/b5ee3cabda` 的 WebKit networkidle 20/20 挂载，0 空白，入口 0 失败。
- 域名：`https://saopanel.losn.cc/b5ee3cabda` 9 次 networkidle 中 5 次最终空白（56%），1 次 105s 后才挂载；固定 2s 20/20 空白，空白页 `preloads=0`、入口未执行。
- HTML/资源差异：域名 HTML 1876B vs 源站 595B；Cloudflare Rocket Loader 把 `type="module"` 改成 `type="<hash>-module"`，注入 `rocket-loader.min.js` + JSD 内联脚本；JSD 被面板 CSP `script-src 'self'` 拦截（`unsafe-inline`）。域名入口 JS 3 个请求、1 个 `Load request cancelled`；源站 2 个请求全 200。
- 对照：用源站干净 HTML + Cloudflare 静态资源仍 10 次仅 6 次挂载；Node HTTP/1.1 代取资源 10 次 9 次挂载。结论：Cloudflare 边缘路径/Rocket Loader 与 WebKit 模块加载竞态，不是 Vite `modulePreload` 或产品构建；未改产品代码，未修复。
- 建议：面板域名改 DNS-only 直连源站，或关闭 Cloudflare Rocket Loader、Speed Brain/Speculation Rules、HTTP/3 后复测；E2E 等待条件改为 `#app` 子节点 > 0 或 `h1` 出现，不用 networkidle/固定 2s；不改 `build.modulePreload`，不改产品代码。
- 证据：`C:\Users\Asuna\AppData\Local\Temp\saopanel-pw\edge-security-raw.html`、`origin-security-raw.html`；`test16-matrix-mobile-firefox-webkit-results-20261130110438.json`、`test16-matrix-webkit-mobile-security-rerun-20261130110848.json`、`test16-matrix-webkit-mobile-flake-probe-20261130111142.json`。

## 当前工作区

- 主仓库 HEAD：`2e31cf9`
- 工作区状态：dirty；未提交、未 stage
- 当前改动包含数据库、appstore、phpMyAdmin、部署、前端和计划文档；不要用 `verify-clean` 判断代码是否回归
- `make ci` 的 `verify-clean` 会在提交前失败，这是工作区状态，不是测试失败
- `go run ./internal/tools/lintarch` = `0 violation(s)`；Linux 目标包矩阵通过：backup 7、jobs 60、jobs/appinstall 47、modules/appstore 34、modules/database 136/7 skip（缺 DSN）、modules/site 101、internal/site 74、lintarch 1；均 0 FAIL；全量 Go 矩阵 57/57 PASS（policy 需 TMPDIR=/tmp）。database 在 `/tmp` 慢盘曾触 10m 包超时，切 `/dev/shm` 后 35.5s 全套通过；appstore 旧 fixture 缺 `runtime.executable`，已修 fixture（非业务代码）。`scripts/gen-units.sh` 生成的四个 unit 与 `deploy/systemd/*.service` 在测试机 byte-identical（先转 LF）；`go vet ./...` Linux 通过；Linux 目标测试 sshdharden/security/agentcore/redisctl/modules/redis/appinstall/appstore 全 PASS。`make units-check` PASS（`units-check: units match install.sh`）：`Makefile` 已从硬编码 `/etc/nginx/conf.d` 改为 `/etc/nginx`，并收紧为只匹配 `ReadWritePaths=` 行的完整路径 token；`deploy/systemd/*.service` 与 `install.sh` 生成结果逐文件一致；负向回归覆盖 panel unit 写入 `/etc/nginx` 失败、agent unit 缺独立 `-/etc/nginx` 失败。`make ci` 未运行完整流程（工作区 dirty 400+ 条，`verify-clean` 会失败）；SSH 加固目标包 fixture/隔离测试通过，真实 host E2E 已通过（Debian 12/OpenSSH 9.2p1/systemd 252；UI changed 阻塞修复、reload 失败回滚）；面板 HTTPS internal/paneltls 10 个测试通过，隔离 HTTP/HTTPS 200；防火墙 v1 目标/Linux 测试通过，测试容器无 ufw；另行 Debian 12/ufw 0.36.2 real E2E 已通过；Redis 模块 internal/redisctl/internal/modules/redis 与 Linux agentcore/redis 测试通过，临时 root E2E 通过；当前部署 formal-test4（build 2026-11-30T12:20:37Z）
- **Go 测试矩阵（2026-11-30）：`golang:1.23-bookworm`，`CGO_ENABLED=0`，`GOMAXPROCS=2`，`TMPDIR=/dev/shm`，`go test -p 1 ./... -count=1`；源码打包包含未跟踪文件与 `web/dist`。71 个包，57 个有测试；首轮 56 PASS + 1 个环境性 FAIL：`internal/core/policy` 的 `TestPolicyBypassSet/prefix_trap` 因 `/dev/shm` 本身是策略根被判 `nested_mount`；用 `TMPDIR=/tmp` 复跑 PASS。最终 **57/57 PASS**，14 个无测试文件，无 panic、无编译失败、无真实断言回归。关键包：`internal/agentcore` 11.366s PASS、`internal/modules/database` 43.353s PASS、`internal/modules/site` 6.299s PASS、`internal/site` 19.757s PASS、`internal/jobs` 19.641s PASS。首轮 4m47s（含模块下载）；证据 `C:\Users\Asuna\AppData\Local\Temp\saopanel-gotest.log`、`saopanel-policy-test.log`。边界：未跑 `make ci`，不声称完整 CI 全绿；真实环境测试（Nginx/UFW/sshd E2E）未设置环境变量未执行；非 `-v` 输出无法统计实际 `t.Skip`。`make units-check` PASS；`make ci` 仍未全绿；工作区 dirty 400+ 条，`verify-clean` 未跑。**
- `web/index.html` 已统一 LF，`web/dist` 已重建

## 已完成（工作区，未提交）

### 数据库：server-first 生命周期

- 自动发现并登记商店安装的 MariaDB / PostgreSQL
- 支持建库、删库
- 支持账号列表、创建、删除
- 支持授权、撤权、改密
- PostgreSQL 的 `CreateServerUser` 拒绝 `pg_` 前缀账号/角色名（系统保留前缀）；验证 `pg_user` 返回 422
- 人类 admin 在面板直接执行，不走 AI approval
- `POST /api/database/servers` 提供 adopted / readonly 纳管；UI 已有“纳管已有服务器”对话框
- 测试机已用 MariaDB/PostgreSQL 本地 socket DSN 和远端 TCP DSN 纳管成功；远端 adopted 可纳管、列库/列账号、建库、建用户、授权、改密、删用户、删库，readonly 读 200、所有写 403
- DSN 不回显、secret 0600；临时 managed 行、远端临时 server/DB/user/secret/backup/job/cookie、`drop_probe` 库、backup/job/secret、临时 symlink 已清理，保留 adopted `mariadb`/`postgresql` 行
- 测试机 MariaDB 和 PostgreSQL 都实际做过建用户、授权、改密、删用户/库

### DatabaseServer 解除纳管

- `DELETE /api/database/servers/{id}?confirm=id`
- adopted/readonly 无绑定返回 200；managed 409 `database_server_managed`；未知 mode 403；有关联绑定 409
- 只清理 server/catalog/secret/backup metadata，不删除真实数据库/服务/备份文件
- 真实测试：server unregister 200 且 MariaDB 数据库列表不变

### 站点绑定数据库

- 迁移 `0027_site_databases.sql`；API/UI 绑定、创建绑定、解绑
- 测试机已验证绑定与解绑
- 迁移 `0029_site_trash_bindings.sql` 保存删除站点的 `bindings_json`；站点删除/恢复绑定代码/单元/SQLite 测试审核通过（恢复绑定失败只警告，不阻止站点恢复；未做测试机浏览器验收）

### 数据库服务器级备份/恢复

- 迁移 `0028_database_server_backups.sql`；API/UI/下载
- MariaDB managed socket：备份 job succeeded，2936 bytes，下载 sha 一致，restore succeeded，`.safety` 清理
- PostgreSQL r7 managed socket：备份 job succeeded，1332 bytes，下载 sha 一致，restore succeeded，恢复后数据正确，`.safety` 清理
- 目录权限实测：父目录 `710 root:saopanel`、库目录 `700 saopanel:saopanel`、文件 `600 saopanel:saopanel`

### 站点备份含关联库 dump

- `text` 站点真实 E2E：backup 200、size 2304、`db_included=true`、database_bytes 2260、manifest `databases/0001.sql`、job succeeded
- 修改 DB 与 index.html 后 restore 200 `state=restored`：DB 回到 `before-site-backup`，index.html 回到备份 sha，`text.conf` 未变，site version=2，nginx managed
- 临时 DB/绑定/备份/job 已清理；站点备份流程视觉验收未做

### 删库前安全 dump

- adopted MariaDB root socket：`pre-drop-20261129T054532.sql`，2235 bytes，job succeeded；DROP 成功、catalog 移除、dump 保留
- adopted TCP 在 PATH 无工具时 fallback 到包内 `mariadb-dump`/`mariadb`（PostgreSQL 为 `pg_dump`/`psql`）；新二进制删库 200、pre-drop dump 2366 bytes、job succeeded、DROP 后库/catalog 不存在；PATH 仍无 `mariadb-dump`
- dump job failed/timeout/canceled/提交失败/文件空或缺失时不会 DROP
- 7 天全局清理在 `ListServers` 触发

### Appstore

- 启动时自恢复状态
- files 应用安装/卸载后自动 reload web-server
- 服务升级先 Stop 旧进程，再 Start 新进程
- 升级失败回滚旧版本

### phpMyAdmin

- 面板提供 `/phpmyadmin/` 反代，只允许 admin 会话
- 包 vhost 只监听 `127.0.0.1:8081`
- 安装时 render 到 `payload/config.inc.php`
- 配置写入 `PmaAbsoluteUri`
- 测试机已登录成功，页面显示 `Server: 127.0.0.1 via TCP/IP`
- 当前包为 phpMyAdmin r7，tar 内无 `payload/config.inc.php`

### 监控 / 系统页

- `monitor`、`system` 已有真实 Vue 页面，调用现有 `/api/nodes`、`/api/health`、appstore API
- 已过 `vue-tsc`、`lint-web`、`vite build`
- 桌面已截图（含 monitor/system/terminal/takeover）；此前 test12 全页矩阵 305 checks / 0 failed；test16 跨浏览器矩阵 308 页面断言 + 14 交互（首轮 322 项中 WebKit /security 4 项因 Cloudflare 边缘/Rocket Loader 竞态空白，定向复跑 14/14 PASS）；test15 仅 smoke 复验 `/takeover`、`/system` 与移动端 `/takeover`；无 500/pageerror

### 安全中心只读与 2FA

- `/api/security/baseline`、`/api/security/ports`、`/api/security/ssh/audit`、`/api/security/firewall/status` 全部 200
- 测试机 baseline overall=risk、panel public、ports 4、firewall inactive、ssh unavailable（容器无 `sshd_config`）、2FA disabled；页面/文本 chunk 已构建；桌面已截图（含 security）；此前 test12 全页矩阵 305 checks / 0 failed；test16 跨浏览器矩阵 308 页面断言 + 14 交互（首轮 322 项中 WebKit /security 4 项因 Cloudflare 边缘/Rocket Loader 竞态空白，定向复跑 14/14 PASS）；test15 仅 smoke 复验 `/takeover`、`/system` 与移动端 `/takeover`；无 500/pageerror；入口门禁设置仍在安全页
- TOTP 2FA：迁移 `0030_auth_totp.sql`；AES-256-GCM secret + `state/secrets/auth.key` 0600；10 个一次性恢复码；两阶段登录；public-bind 默认强制
- 独立临时实例 E2E 通过 setup/enable/recovery/disable；现有容器临时 `security.require_2fa_on_public:false`（原配置已备份），不是生产默认

### SSH 加固

- `POST /api/security/ssh/harden?dry_run=1` 预演；POST 应用需 hostname typed confirm；admin。
- 经 panel→agent WebSocket 固定工具 `sec.ssh.harden`，请求只含端口/禁 root/禁密码/管理用户，不接受 shell/任意路径/argv。
- agent 校验管理用户公钥；禁用认证项时拒绝 Match；改端口时拒绝 foreign Include 中的 Port；备份文件 0600；写 `/etc/ssh/saopanel/99-hardening.conf` + 受控 Include；`sshd -t/-T`、reload；失败回滚；旧端口保留 24h。
- 代码：`internal/sshdharden`、`internal/modules/security/ssh_harden*`、`internal/agentcore/ssh_host.go`、UI `SecuritySSHHarden.vue`；fixture/目标包 Linux 测试、lintarch 0、build/vet、前端检查通过。
- **真实 host E2E 已通过（2026-11-30）**：QEMU 11.1.3 一次性 Debian 12 bookworm VM（内核 6.1.0-56-cloud-amd64、OpenSSH 9.2p1 Debian-2+deb12u10、systemd 252.39）；VM SSH 2222，hostfwd 仅 127.0.0.1:22222；宿主机 sshd/22 未触碰，VM 已销毁。
- 真实 panel+agent：`saopanel serve -root /tmp/... -listen 127.0.0.1:18080` + `saopanel-agent`；`GET /api/security/ssh/audit` available=true，读到 `/etc/ssh/sshd_config` 及 Includes；settings ports [2222]。
- dry-run：目标 2223、disable_root/password true、admin_user=deploy；current [2222]、target [2223,2222]、escape [2222]、public_key found/valid/1 key、changed=true。
- 产品 bug：修复前 dry-run `changed=false`，`SecuritySSHHarden.vue` 用 `plan.changed` 控制“应用”按钮，真实 agent 下 UI 永远不能应用；修复 `internal/sshdharden/harden.go` 的 plan 阶段 `plan.result.Changed = plan.changed`，新增 `TestSSHDryRunReportsChangedWithoutWriting`；agent 随新 build 部署。
- apply：HTTP 200，changed/reloaded true、rolled_back false；`sshd -T` 显示 port 2223+2222、permitrootlogin no、passwordauthentication no、kbdinteractiveauthentication no、pubkeyauthentication yes；`ss -ltnp` 2222/2223 均监听；`ssh -p 2223 deploy` 与 `ssh -p 2222 escape` 均成功；受控 Include `/etc/ssh/saopanel/99-hardening.conf`；备份 700/700/600，备份配置 hash 与 apply 前一致；`systemctl reload ssh` 成功。
- 负向：nokey 用户 `ssh_public_key_missing` 422，`/etc/ssh` 无差异；Match 块 `ssh_config_invalid` 422；Include Port `ssh_include_port_unsupported` 422；均无写入。reload 失败：真实 systemd ssh.service + 一次性 ExecReload 失败脚本，apply 502 `ssh_reload_failed`，配置完全恢复，2222/2223 仍监听、无 2224，`ssh -p 2223` 仍成功；移除 override 后 reload 恢复。
- 边界：24h 到期真实 VM E2E 已通过（state until 注入 no-op/过期删除/reload/2222关闭/2223可用）；未实际等待24h；真实 systemd unit swap 验证通过；未覆盖原生发行版镜像/该场景浏览器 UI；reload 失败为注入故障；真实 systemd unit swap 验证通过；未覆盖原生发行版镜像/该场景浏览器 UI；真实浏览器 UI apply 已通过（headless Chromium；截图 ssh-ui-plan/applied/security）；security 页桌面截图已做。

### 防火墙 v1（仅 ufw）

- `GET /api/security/firewall/status` 保留只读；`GET /rules`；`POST /rules?dry_run=1` 返回 5 分钟一次性 `plan_token`；`POST /rules` 需 plan_token + typed hostname confirm，60 秒后生效；`GET /changes/{id}`、`POST /changes/{id}/undo`。
- pending 取消不跑 ufw；applied 按 `saopanel:<16hex>` 注释精确删除；failed 残留可清理。只管理带 `saopanel:` 注释的 ufw 规则，绝不 enable/disable/flush，不删无标记用户规则；ufw >=0.35；firewalld/nft/iptables 只读。
- guard 端口本机 TCP 自检失败自动回滚；回滚删除失败状态 `failed`，不冒充 `rolled_back`；agent 固定工具 `sec.firewall`，严格 JSON，无 shell/argv/路径。
- 测试：`internal/firewall`、Linux security/agentcore、lintarch 0、Linux build/vet 通过；测试容器无 ufw，返回 `firewall_ufw_missing`，**真实 ufw E2E 已在 Debian 12/ufw 0.36.2 通过（TestRealUFWE2E PASS，约 53.8s）**。
- 真实 ufw E2E：QEMU 11.1.3 TCG VM Debian 12 genericcloud amd64 ufw 0.36.2 root；apply/undo、guard rollback、restart resume、delete failure 全部 PASS（~53.8s）；undo 删除 v4/v6 受管规则并保留用户 2222/tcp # user-rule；删除失败 failed/RolledBack=false/firewall_rollback_failed；最终仅 22/tcp，ufw active；VM 已停止并删除临时磁盘/ISO/QEMU 文件，主容器未触碰。
- 新增 `internal/agentcore/firewall_real_ufw_test.go` 默认 skip（`SAOPANEL_REAL_UFW_E2E=1` + root）；生产二进制未变，最终 build/sha 仍 22:23:30Z/0fe99d07.../331196cf...。边界：仅 Debian 12/ufw 0.36.2；删除失败为 Host 层注入；编号并发改号仅 fake host 单测；guard 仅 loopback；主容器仍无 ufw/503；firewalld/nft/iptables 只读。

### 面板 HTTPS（可选监听）

- 配置：`panel_tls.enabled/listen/cert_file/key_file/self_signed`；环境变量 `SAOPANEL_PANEL_TLS_*`。
- HTTP 监听始终保留；TLS 最低 1.2，支持 HTTP/2；HTTPS 启动失败不阻断 HTTP，`/api/health` 的 `panel_tls.error` 可见。
- 无外部证书时自签名 ECDSA P-256，2 年；SAN 含监听 host/hostname/localhost/127.0.0.1/::1/本机接口；key 0600，已存在不覆盖。
- 设置页与系统页有“面板 HTTPS”卡片；不支持运行时热切换，改配置需重启。
- 已有测试：`internal/paneltls` 10 个测试 PASS；隔离全量进程 HTTP 200 + HTTPS 200；前端 typecheck/lint/build PASS。
- 当前部署 formal-test4：镜像 `saopanel:formal-test4`，容器 `Up (healthy)`，bridge `0.0.0.0:8080->8080` / `127.0.0.1:8443->8443`，HTTP/HTTPS health 200；settings 页截图显示已启用/自签名/`:8443`；桌面已截图（含 settings）；移动端 security/redis 已截图；无 500/pageerror；不支持面板自身 ACME 自动签发；错误文本可能包含本地证书/私钥路径；未跑 `make ci`（工作区 dirty，`verify-clean` 会失败）。

### 设置页会话与恢复码

- 迁移 `0031_auth_session_public_id.sql` 增加 `sessions.public_id`
- `GET /api/auth/sessions` 不返回 token_hash；`DELETE /api/auth/sessions/{id}` 撤销其他会话，当前会话 409 `cannot_revoke_current_session`
- 真实测试会话 A/B：B revoke 后 authenticated=false，当前 A 409
- 2FA 恢复码重生成：`POST /api/auth/2fa/recovery-codes`，需密码+code，旧码失效、新码只显示一次；未启用 409
- 设置页文本 chunk 已包含会话/恢复码入口

### 终端 PTY

- 浏览器 WS → panel ticket/WS → agent 出站 WS → `/bin/bash`（测试机实际 `/bin/sh`，root=true）
- 本地 ws 和公网 `wss://saopanel.losn.cc` 均 101；`pwd=/root`、echo=`TERM_E2E`、exit reason=`shell_exit`；无残留 sh/bash
- `POST /api/terminal/sessions` 一次性 ticket 10min；二次 ticket/无 ticket 401；admin gate；单节点 2 会话、空闲 10min、总时长 30min、输出背压 256KB、断开清理；命令/输出/ticket 不进审计
- 已实现 `SAOPANEL_TERMINAL_IDLE`/`SAOPANEL_TERMINAL_LIFETIME` 测试缝（显式 Options > env > 生产默认 10m/30m；非法/0/负值忽略；只能缩短，不能放宽）
- 关闭按 session id 清理整个终端会话，解决交互 shell 把后台 job 放到独立 pgid 后的残留；HUP→TERM→KILL，每级等待 shell 回收且会话内无进程；清理幂等，exit 帧在清理完成后发送
- 页面/键盘/粘贴/resize/断线重连已过 typecheck/lint/build；桌面截图已做；Linux 12 个 Terminal/PTY 测试 PASS；测试机临时容器 45s/90s 缩短配置实测 idle/lifetime、活动不误杀、进程清理；非 root agent（uid 1000）PTY/命令/resize/退出成功，读 `/etc/shadow`、`/root` 被拒；无 agent WS 503 `terminal_agent_unavailable`
- 真实 30 分钟浸泡（2026-11-30）：test16 一次性容器、fresh 卷、端口 18099、`--memory=384m`、`--tmpfs /dev/shm:rw,exec,size=128m`，生产默认 idle 10min/lifetime 30min，未设 `SAOPANEL_TERMINAL_*`。A-idle `reason=idle_timeout`、elapsed 600206ms（600.2s），仅初始 `echo SOAK_IDLE`；B-lifetime `reason=lifetime_timeout`、elapsed 1800320ms（1800.3s），59 次保活（每 30s 一个空格），持续输入仍被总时长切断。时间线 18:09:04 两个会话 opened → 18:19:04 A 关闭 → 18:39:04 B 关闭，总耗时约 30m31s。清理：A 关闭后仅剩 B shell；B 关闭后无 shell/sleep 残留。审计：`session=t3 reason=idle_timeout exit_code=0 duration_ms=600208`；`session=t2 reason=lifetime_timeout exit_code=0 duration_ms=1800001`。面板无 5xx；Playwright `/terminal` 无 pageerror/console error/失败请求。证据：`C:\Users\Asuna\AppData\Local\Temp\saopanel-term-soak-result.json`、`saopanel-term-soak.out.log`、截图 `C:\Users\Asuna\AppData\Local\Temp\saopanel-shots\soak-terminal-page.png`。临时容器/卷已删除，主容器未动。观察：策略关闭的 exit 帧不携带 exit_code，审计记 0；不影响 reason/时长/清理判定。
- 边界：非 root 仍为缩短配置 45s/90s；24h 未做；PID 复用理论竞态；未覆盖 systemd/PAM/SELinux；`/proc` 扫描成本；面板侧 env 未加（用 Deps 注入）

### 宿主运行时探测与 Nginx 接管

- 模块 `takeover`（Order 145，Group 系统，路径 `/takeover`，组件 `takeover`，HTTP `/api/takeover`）；页面 `web/src/views/takeover/index.vue` 复用 `HostTakeover`，系统页不再重复挂载
- 固定 agent 工具 `runtime.detect`：固定候选二进制/版本参数/systemd unit，2s 超时、4KiB 输出上限；容器无 systemd 返回 `systemd_unavailable`；面板管理的包内运行时读 `<current>/manifest.json` 版本，不裸 exec，修复 PostgreSQL `libzstd.so.1` 与 MariaDB 探测不可用
- 固定 agent 工具 `nginx.adopt`：`nginx -V` 解析 conf-path；写 `<root>/etc/nginx/saopanel.conf`；Debian 布局指针 `/etc/nginx/conf.d/saopanel.conf`，Alpine 包布局指针 `/etc/nginx/http.d/saopanel.conf` 且不改 `nginx.conf`；必要时在 http{} 插入 include；备份 `<root>/state/backups/nginx/<UTC>/`（nginx.conf + manifest 0600）；`nginx -t`/`nginx -s reload`；失败恢复并重试；绝不 start/stop/enable/disable nginx；plan token 5 分钟一次性 + 主机名 confirm
- HTTP：`GET /api/takeover/runtimes`、`GET /api/takeover/nginx`、`POST /api/takeover/nginx?dry_run=1`、`POST /api/takeover/nginx`（`{plan_token, confirm}`），admin-only，无 agent 503
- systemd `ReadWritePaths` 从 `-/etc/nginx/conf.d` 改为 `-/etc/nginx`
- 真实 E2E：`nginx:alpine` 真实二进制 5/5 子场景通过，单测 27 PASS；test16 主容器 MariaDB/PostgreSQL `available=true`、`managed_by_panel=true`、版本 10.11.18/16.14
- 边界：容器无 systemd；Alpine 包布局 + Debian 布局已验证，其他发行版待补；多节点远端接管未实现；`takeover` 仅本机/co-located；回滚的“真实 reload 失败”未单独造

### Redis 模块与运行时

- 包 `7.2.9-sao-r2`，size `7591503`，sha256 `514ad3870913d7b774886bfbcfd24b65822749b102c46f8631cee8674f83ba30`
- 包契约 `161 checks, 0 failed`；appstore running，PING/PONG，AOF/key 重启保留；socket 2770/770
- `redis.pass` 0600 `redis:redis` 64 hex；`redis.conf` 0600；`requirepass` 生效；`sbin/redis-cli` 使用 `REDISCLI_AUTH`
- `www-php` 无密码 TCP 得到 `NOAUTH`、socket 得到 `Permission denied`，正确密码 TCP 得到 `PONG`
- 边界：面板不读 `redis.pass`；agent 读取 `<root>/data/redis/redis.pass`，仅经 `REDISCLI_AUTH` 传给包内 `redis-cli`，不进 argv/日志/API；`redis.pass` 0600，拒绝 symlink。
- 模块：`redis`（Order 135，路径 `/redis`，组件 `redis`）；admin-only `/api/redis/status`、`/keys`、`/key`、`DELETE /key`、`/backups`、`/backups/{name}`。
- 能力：INFO/DBSIZE/CONFIG/SLOWLOG、SCAN、key 详情（string/hash/list/set/zset/stream，带上限）、单 key DEL（confirm==key，审计只记 hash/长度）、RDB 备份/列表/下载；不做 restore/FLUSH/CONFIG SET/SHUTDOWN/ACL。
- 路径：panel `Deps.DataDir=b.dataDir`；standalone agent `Options.DataDir=/opt/saopanel/etc/agent`、`Options.Root=/opt/saopanel`；备份 `<root>/state/backups/redis`；v1 仅本机/co-located agent，多节点远程 Redis 未支持。
- 测试：`internal/redisctl` / `internal/modules/redis`、Linux agentcore/redis 测试通过；最终主容器真实 API：status 200（7.2.9、dbsize=1、aof=true、maxmemory noeviction）、keys 返回 `saopanel_persist_key`、backups 200；真实备份 `redis-20261129-171332.rdb` 208 bytes sha256 `032051de3a89d8238d432d2e4fd4188e0546f7da6c0eb13af7fd01e472a4e06c`，下载 sha 一致/头 REDIS，删除后列表 0；PING=PONG，AOF/RDB/key 未删除。

### MariaDB 启动恢复

- stale pid 从只 `kill -0` 改为校验 `/proc/<pid>/cmdline` 匹配本包 `mariadbd`
- direct backend 增加 500ms settle，提前退出返回 `start_failed`
- `app.boot` 再次 Running 确认后才记录 `app.boot.started`
- 连续两次 restart A/B 均 1s 内 MariaDB ready，PID/socket 正常

### Appstore / direct backend

- direct backend 通用创建 manifest `runtime.runtime_directory`（Redis `/run/saopanel/redis` redis:saopanel-db 2770），支持 `net_bind_service` ambient capability（Nginx 非 root bind 80），不再依赖手工 setcap。
- start/stop/reload 失败不再 Cleanup 删除已安装版本树；install/uninstall 才清理；job 成功但进程不在写 stopped；boot 恢复也校验进程；files app installed 判定用 payload 目录而不是硬编码 sbin/nginx；PHP-FPM log 目录组权限修复。
- 最终部署后 Appstore 6 个应用均 running：mariadb/nginx/php-fpm/phpmyadmin/postgresql/redis；Redis PONG、Nginx 80/8081、PHP-FPM、MariaDB/PG 进程已确认。

### Fresh 全生命周期 E2E（2026-11-30）

- 使用 `saopanel:test12-20261130`、全新卷、全新管理员 setup 后 15 模块；MariaDB/PHP-FPM/Nginx/Redis 安装 job `j59c95e1f403d046e254e52b6`/`jfad164bb009c6037d10866b3`/`jcff0520d9239662c99fce724`/`j11728af5529fcf29fbf3735a` 均 succeeded。MariaDB auto managed/socket/running；freshdb/freshuser/授权通过，freshuser 连接 freshdb `SELECT 1` + 建表插入查询通过；freshsite 创建并绑定 freshdb；服务器级备份 job `jbfa53e51d38ed7b2b96f0953` succeeded、size=2215、下载 200、sha256 `fb200a6bac8c66e00059972c79f940b7e90f58484b12468e5809744839627273`；`docker restart` 后 app 四项/服务器/freshdb/freshsite/bind 全部恢复；fresh 容器/卷已清理，主容器与主数据未受影响。
- Fresh PostgreSQL E2E（2026-11-30）：test12 镜像、全新 `/srv/saopanel-fresh-pg`、临时容器、bridge `127.0.0.1:18081->8080`、share ro；全新 setup 15 模块。PostgreSQL 安装 job `j02487b6a07c4038e386f288c` succeeded；Appstore running；`/run/saopanel/postgresql` 2770 postgres:saopanel-db；socket `.s.PGSQL.5432` 0770 postgres:saopanel-db；`id postgres` 含 saopanel-db。自动登记 `postgresql managed/socket/running`；API 建库 `pgfresh`、用户 `pgfreshuser`、授权均 200；包内 `sbin/psql` 用 TCP+密码连接 `pgfresh` 执行 `SELECT 1` 成功（密码未打印）。`docker restart` 后 postgresql running、server managed/socket/running、列库 200、pgfresh 和 pgfreshuser 保留、SELECT 1 成功；临时容器/卷已清理，主容器 test12 未动。
- Fresh E2E 修复：1) panel 容器改为 `saopanel` 运行、agent 仍 root；entrypoint 用 `setpriv` 并纠正 `state/panel.yaml` 权限，解决 fresh managed MariaDB/PostgreSQL 的 unix_socket/peer 身份不匹配。2) appstore boot 改为 agent job：`Start` no-op，`StartBoot()` 在 `handOverQueue` 后提交 `KindAppStart`，等待 ExecutorReady，失败可重试；主容器 boot 日志 `app.boot.submit` 5 个 job；`appstore.test`/`appinstall.test` PASS。3) DB secret 路径改为 `<root>/state/secrets/databases`；entrypoint 幂等迁移旧 `<root>/secrets/databases`；主容器 adopted DSN 一次性迁移 root/postgres -> saopanel socket/peer（备份 `/root/saopanel-dsn-backup-test12/`，不打印密码）。4) Dockerfile/install.sh/entrypoint 将 mysql/postgres 加入 `saopanel-db`；socket `mysql:saopanel-db 0770`；满足包契约，MariaDB 后 `saopanel` 用户/角色有管理权限。5) fresh appinstall：entrypoint umask 泄漏（子 shell 内 077，之后 022）、appdirs `ensureAppTreeDir` 0755、`TestInstallDirectoriesTraverseUnderUmask077`、Dockerfile `addgroup saopanel www-php`。测试：appinstall 全 PASS、appstore PASS、lintarch 0、Linux build 通过。
- Fresh 边界：MariaDB 与 PostgreSQL 已在不同 fresh 卷分别验证 managed/socket 安装、自动登记、建库/用户/授权、连接、重启恢复；MariaDB fresh 同时带 PHP/Nginx/Redis；已在同一 fresh 卷完成 MariaDB+PostgreSQL+Nginx+PHP-FPM+Redis 全栈，卸载重装保留数据（证据 `/root/stack-evidence/`）。正式 Dockerfile 构建验证已通过（saopanel:formal-test4；formal-test3 为历史）；主容器已切换 formal-test4，正式产物 hash 与 test12 不同；24h 到期真实 VM E2E 已通过（state until 注入 no-op/过期删除/reload/2222关闭/2223可用）；未实际等待24h；真实 systemd unit swap 验证通过；未覆盖原生发行版镜像/该场景浏览器 UI；真实浏览器 UI SSH apply 已通过（headless Chromium；截图 ssh-ui-plan/applied/security）；此前 test12 全页矩阵 305 checks / 0 failed；test16 跨浏览器矩阵 308 页面断言 + 14 交互（首轮 322 项中 WebKit /security 4 项因 Cloudflare 边缘/Rocket Loader 竞态空白，定向复跑 14/14 PASS）；test15 仅 smoke 复验 `/takeover`、`/system` 与移动端 `/takeover`；Dashboard 资产概览/节点与 Settings 面板信息/2FA/TLS/会话/AI 操作页已实现；通用 panel.yaml 参数仍不在 UI 编辑，修改需重启；Firefox/WebKit 桌面与移动视口均已跑；真实移动设备未测；make ci 未全绿（工作区 400+ 条 dirty）；测试机 2FA off/self-signed 仍是临时配置。

### 正式 Dockerfile 构建验证（2026-11-30）

- 正式 Dockerfile 构建验证（2026-11-30，formal-test4）：当前工作区（含未跟踪文件/web/dist）执行 `deploy/Dockerfile`，`--build-arg VERSION=0.1.0-formal-test4 --build-arg COMMIT=2e31cf9-dirty --build-arg BUILD_TIME=2026-11-30T12:20:37Z`；build RC=0，86s（热缓存）。镜像 `saopanel:formal-test4`，image id `sha256:e6e8e1b1e021e542d14c59fb96ad35fd86b60065b9fd8f8d25f1f573df92f3a1`，size `72,444,352` bytes，amd64/linux；build stage `golang:1.23-bookworm`，runtime `alpine:3.20`。二进制：panel `20,983,960` B sha `c922f54b...8381`；agent `12,066,968` B sha `e0e7b606...cc8f`；`go version -m` = go1.23.12，`-trimpath=true`，`CGO_ENABLED=0`；`-version` 均为 `0.1.0-formal-test4 (commit 2e31cf9-dirty, built 2026-11-30T12:20:37Z, linux/amd64)`。smoke：fresh 卷 + 端口 18089，health 200；`/api/modules` 16 含 takeover；`/takeover` 200；`/dashboard` `/site` `/database` `/settings` `/terminal` `/takeover` 均 200；Chromium 39 项断言 38 PASS，唯一 FAIL 为 `/favicon.ico` 404（浏览器自动请求，非应用错误）；无 pageerror、无应用 4xx/5xx；未挂主数据卷（Dashboard 资产 0）。与 test16 差异：Go 1.23.12 vs 本地 Go 1.26.5，二进制 hash 不同，不能混用；镜像 72.4MB vs test16 124MB（增量构建产物）。**formal-test4 已于 2026-11-30T12:52:56Z 部署到测试机主容器（healthy，16 模块含 takeover，运行证据见“formal-test4 当前部署”节）；未发布到生产；构建自 dirty 工作区（`2e31cf9-dirty`），不是正式发布产物。** 边界：未跑 `make ci`；仅 Chromium 单次 smoke；构建依赖热缓存，冷启动更久；BuildKit 缓存占用约 0.8GB，未 prune。此前 `saopanel:formal-test3`（`0.1.0-dev`，Go 1.23，15 模块，image id `sha256:f1c67c7f8960ee08a26b8b6e5db2af046f59f05d09fecf596a0454c4afb57b1d`，size `72,222,290`，panel `20,938,904` sha `7f41468a...97af6`，agent `11,952,280` sha `34c77223...dc2`，端口 18084）为历史验证，保留供检查。

### 真实浏览器 UI SSH apply（2026-11-30）

- 真实浏览器 UI SSH apply（2026-11-30）：QEMU Debian 12/OpenSSH 9.2p1/systemd 252；panel `18080/e2eui`，Playwright Chromium 登录；SSH 加固 modal 填 `2223`/`deploy`/禁 root+密码；预演显示 `changed:true`、目标 `2223/2222`、公钥 `found/valid`；hostname 确认后“应用加固”可点；apply 200 `changed/reloaded true`；VM `sshd -T` port `2223+2222`、`permitrootlogin no`、`passwordauthentication no`、`kbdinteractive no`；`ssh -p 2223 deploy` 成功；无 pageerror/console error/5xx。截图：`C:\Users\Asuna\AppData\Local\Temp\saopanel-shots\ssh-ui-plan.png`、`ssh-ui-applied.png`、`ssh-ui-security.png`。`SecuritySSHHarden.vue` 已显示“计划变更 changed”和“公钥检查 found/valid”，安全页 chunk 含“计划变更”/“公钥检查”，随 test12 部署。边界：headless Chromium；未做 Firefox/WebKit/移动端弹窗；24h 到期真实 VM E2E 已通过（state until 注入）；未实际等待24h；reload 失败浏览器提示未重复（后端已测）。

### SSH 24h 到期真实 E2E（2026-11-30）

- SSH 24h 到期真实 E2E（2026-11-30）：QEMU Debian 12/OpenSSH 9.2p1/systemd 252；VM SSH 2222，apply 到 2223，escape state `port-escape.json` 0600，`until` 约 apply+24h；2222/2223 均监听。把 `until` 改未来（+2h）重启 agent：Expire no-op，2222/2223 仍监听。把 `until` 改过去（-2h）重启 agent：2 秒内 state 文件移除；`sshd -t` OK；`sshd -T` 只剩 port 2223；2222 不再监听，`ssh -p 2222` connection refused，`ssh -p 2223 deploy` 成功；ssh.service active/reload success；managed 配置只剩 Port 2223；无额外端口。未发现新 bug；通过 state 时间注入模拟 24h，不是实际等待；真实 systemd unit swap 验证通过；未覆盖原生发行版镜像/该场景浏览器 UI；删除失败的真实系统级回滚仍未单独造。

### SSH sshd.service 变体真实 E2E（2026-11-30）

- SSH sshd.service 变体真实 E2E（2026-11-30）：QEMU Debian 12/OpenSSH 9.2p1/systemd 252；VM 内停用/移除 `ssh.service`，创建真实 systemd unit `/etc/systemd/system/sshd.service`，`systemctl enable --now sshd.service`，`sshd.service active (running)`；另起测试专用 recovery sshd 2999 仅防锁死，随 VM 销毁。dry-run `unit=sshd.service`、current 2222、target 2223+2222、escape 2222、changed=true、公钥 found/valid。apply 200 changed/reloaded=true、unit=sshd.service；`systemctl status sshd` reload 成功；`sshd -T` port 2223+2222、permitrootlogin no、passwordauthentication no；2222/2223 监听；`ssh -p 2223 deploy` 成功；escape state unit=sshd.service。注入 past until 重启 agent：2s 内 state 移除；`sshd -t` OK；`sshd -T` 只剩 2223；2222 关闭/`ssh -p 2222` connection refused；`ssh -p 2223` 成功；`sshd.service` reload 成功；managed 配置只剩 Port 2223。未发现 bug；现有 detectUnit 已支持 sshd.service，apply/Expire 都正确。边界：不是原生只提供 sshd.service 的发行版镜像，而是真实 systemd unit 复制并完全移除 ssh.service 文件后验证；audit API 没有 unit 字段，以 harden plan/apply 的 unit 为准；未在 sshd.service 场景重跑浏览器 UI。

### Dashboard/Settings UI（2026-11-30）

- Dashboard/Settings UI（2026-11-30）：test12 主容器；Dashboard 资产概览网站 1、数据库服务器 2（运行 2）、应用 6/6、安全发现 1/1（共 4 项）；Settings 面板信息版本/commit/数据目录/数据库健康/在线节点 1/1/面板 HTTPS 已启用；2FA/TLS/会话/AI 区域保留。移动端 390x844 dashboard/settings 无横向溢出、卡片单列、设置页添加模型弹窗可开/不超宽/Esc 关闭；Playwright 38 项断言 0 失败，无 pageerror/4xx/5xx。截图：`C:\Users\Asuna\AppData\Local\Temp\saopanel-shots\dashboard-ui.png`、`settings-ui.png`、`dashboard-mobile.png`、`settings-mobile.png`、`dashboard-nodes.png`、`settings-dialog.png`、`settings-mobile-dialog.png`、`settings-ai.png`。修复 ProviderDialog Base URL 提示与输入框并排覆盖，改为纵向 field-stack；前端 typecheck/build 通过，test12 已包含。控制台仅 favicon 404 和 Cloudflare 注入脚本被 CSP 拦截（预期，非应用错误）。

## 测试机快照（2026-11-30，formal-test4）

| 项 | 当前值 |
|---|---|
| 面板入口 | `https://saopanel.losn.cc/b5ee3cabda` |
| 版本 / commit | `0.1.0-formal-test4` / `2e31cf9-dirty` |
| 构建时间 | formal-test4 build `2026-11-30T12:20:37Z`；启动 `2026-11-30T12:52:56Z` |
| 镜像 / 容器 | `saopanel:formal-test4`（id `sha256:e6e8e1b1e021e542d14c59fb96ad35fd86b60065b9fd8f8d25f1f573df92f3a1`）；容器 `a221a79c509002e9172e81b387ee8c9102efb6181e2eb736d0fdc22c1e61f3c6`，`Up (healthy)`；启动 `2026-11-30T12:52:56Z` |
| 回滚点 | `/root/saopanel-deploy-20261130T125217Z/`（panel.yaml、容器/镜像 inspect）；旧容器 `saopanel-test16-old-20261130T125217Z`（停止，保留），test16 镜像保留；回滚：`docker rm -f saopanel` → `docker rename saopanel-test16-old-20261130T125217Z saopanel` → `docker start saopanel` |
| 网络 / 端口 | bridge；`0.0.0.0:8080->8080`、`127.0.0.1:8443->8443` |
| 运行身份 | 容器 panel 进程用户 `saopanel`，agent `root` |
| DB 身份 | server 行 adopted/secret 均 running；MariaDB 列库 count=2、PostgreSQL count=1，stale 缺省/false；服务账号 socket/peer `SELECT 1` 成功；无 `database.secret_dir ... permission denied` 日志 |
| boot jobs | mariadb `ja667c849042e33655a26564c8`、nginx `j4f25573567ea6899f178ca71c`、php-fpm `jcdd8dfd7b0f6fda6d71caa0f3`、postgresql `jf1b8da10db51001e86fdbc73`、redis `j841dd2cacd37559b6ad9af084` |
| 模块数 | 16（新增 `redis` Order 135 `/redis`、`takeover` Order 145 `/takeover`） |
| 部署 SHA | panel `c922f54bbd0b18367240442a917a3e2300cd86da43876f1f67b3fd756f558381`，agent `e0e7b60648ab68c6441290fc59bed91417ec9c69630b09fc263f963a498acc8f`（Go 1.23.12）；与构建记录一致（agent 容器内实测一致） |
| 迁移 | `0030_auth_totp.sql`、`0031_auth_session_public_id.sql` applied |
| 2FA | `security.require_2fa_on_public:false` 仍是测试临时配置 |
| Appstore | 6 应用 running：mariadb/nginx/php-fpm/phpmyadmin/postgresql/redis；Redis PONG、Nginx 80/8081、PHP-FPM、MariaDB/PG 进程已确认 |
| Redis 验证 | status 200（7.2.9、dbsize=1、aof=true、maxmemory noeviction）；key `saopanel_persist_key`；backup `redis-20261129-171332.rdb` 208 bytes sha256 `032051de3a89d8238d432d2e4fd4188e0546f7da6c0eb13af7fd01e472a4e06c`；下载 sha 一致/头 REDIS；删除后列表 0 |
| 防火墙 | rules 200 `available=false`/`reason_code=firewall_ufw_missing`；dry_run 503；容器无 ufw |
| 浏览器验收 | 桌面 `/monitor`、`/system`、`/terminal`、`/site`、`/database`、`/appstore`、`/security`、`/redis`、`/settings` 全页截图；移动端 390x844 `/security`、`/redis` 已截图；无 500/pageerror；16 菜单、监控节点在线、系统页面板信息正常、终端显示高风险警告和“未连接”、站点/数据库/应用商店正常、移动端侧栏折叠为菜单按钮；截图在 `C:\Users\Asuna\AppData\Local\Temp\saopanel-shots\`（monitor.png/system.png/terminal.png/site.png/database.png/appstore.png/security-mobile.png/redis-mobile.png）；此前 test12 全页矩阵 305 checks / 0 failed；test16 跨浏览器矩阵 308 页面断言 + 14 交互（首轮 322 项中 WebKit /security 4 项因 Cloudflare 边缘/Rocket Loader 竞态空白，定向复跑 14/14 PASS）；test15 仅 smoke 复验 `/takeover`、`/system` 与移动端 `/takeover`；Firefox/WebKit 桌面与移动视口均已跑；真实移动设备未测；formal-test4 主容器 Chromium 验收：`/dashboard` `/takeover` `/system` `/site` `/database` `/settings` `/terminal` 全 200 且挂载，无 pageerror/应用 4xx/5xx，移动端 390×844 `/takeover` 无横向溢出，截图 `formal4-main-*.png`；Firefox/WebKit 未在 formal-test4 上重跑 |
| 测试站 | `text` version=2，站点列表 200；**实际访问 403**：旧卷 `/opt/saopanel/www/text` 为 `0770 root:root`，nginx worker `saopanel` 无权穿越；错误日志早于 formal-test4 部署（2026-11-29 15:51），是旧卷遗留权限，不是回归，未修改；mariadb/postgresql adopted running |

## 测试机包证据

| 包 | 证据 |
|---|---|
| MariaDB r3 | `10.11.18-sao-r3`；sha256 `283175b3fdcda2027346836115e7074535cb86ea039d9711df01a467268ec302`；size `35490110`；测试机运行中 |
| PostgreSQL r7 | sha256 `6cfb8d473f94854d5359929d116163780617e15bb48e8501dcd9e92b6eae193e`；size `23201630`；已安装并 running，包内 `pg_dump`/`psql` 可执行 |
| phpMyAdmin r7 | sha256 `d6c0b972...`；size `13854896`；tar 内无 `payload/config.inc.php` |
| Redis r2 | `7.2.9-sao-r2`；sha256 `514ad3870913d7b774886bfbcfd24b65822749b102c46f8631cee8674f83ba30`；size `7591503`；已安装并 running |

包契约检查：`161 checks, 0 failed`。

## 测试专用 workaround / 风险

- 容器内 panel 已改为 `saopanel` 运行、agent 仍 root；entrypoint 用 `setpriv` 并纠正 `state/panel.yaml` 权限；managed socket/peer 身份匹配，数据库列表不再 stale；测试机 adopted DSN 已迁移为 saopanel socket/peer（备份 `/root/saopanel-dsn-backup-test12/`，不打印密码）
- 测试机保留 adopted `mariadb`/`postgresql` 行（DSN 已迁移为 saopanel socket/peer，备份 `/root/saopanel-dsn-backup-test12/`，不打印密码）；临时 managed 行、`drop_probe` 库、backup/job/secret、临时 symlink 已清理
- 生产宿主面板应以 `saopanel` 用户运行，并走 managed socket
- Docker 8081 publish 已移除；容器内 nginx 只听回环
- Cloudflare → 源站 443 仍是 socat 自签名测试
- 站点备份 `include_db` 已通过真实 E2E；仍缺浏览器视觉验收
- Redis r2 已启用 `requirepass`；`redis.pass` 0600 `redis:redis` 64 hex，`www-php` 无密码 TCP `NOAUTH`、socket `Permission denied`，正确密码 TCP `PONG`；面板不读 `redis.pass`，agent 读取后仅经 `REDISCLI_AUTH` 传给包内 `redis-cli`
- terminal 已完成 PTY 实测；缩短配置 + 真实 10min idle / 30min lifetime 均通过（非 root 仍为缩短配置 45s/90s）；24h 未做；Dashboard 资产概览/节点与 Settings 面板信息/2FA/TLS/会话/AI 操作页已实现；通用 panel.yaml 参数仍不在 UI 编辑，修改需重启；Fresh 全生命周期：MariaDB/PHP-FPM/Nginx/Redis 通过；MariaDB 与 PostgreSQL 已在不同 fresh 卷分别验证 managed/socket 安装、自动登记、建库/用户/授权、连接、重启恢复；MariaDB fresh 同时带 PHP/Nginx/Redis；已在同一 fresh 卷完成 MariaDB+PostgreSQL+Nginx+PHP-FPM+Redis 全栈，卸载重装保留数据（证据 `/root/stack-evidence/`）。正式 Dockerfile 构建验证已通过（saopanel:formal-test4；formal-test3 为历史）；主容器已切换 formal-test4，正式产物 hash 与 test12 不同；防火墙 v1 已实现（仅 ufw，真实 ufw E2E 已在 Debian 12/ufw 0.36.2 通过）；Redis 模块 v1 已实现并在最终容器验证；可选面板 HTTPS 已在最终容器启用；SSH 加固已实现，真实 host E2E 已通过（Debian 12/OpenSSH 9.2p1/systemd 252；24h 到期真实 VM E2E 已通过（state until 注入 no-op/过期删除/reload/2222关闭/2223可用）；未实际等待24h；真实 systemd unit swap 验证通过；未覆盖原生发行版镜像/该场景浏览器 UI）；桌面已截图（含 monitor/system/terminal/site/database/appstore/security/redis/takeover/settings）；此前 test12 全页矩阵 305 checks / 0 failed；test16 跨浏览器矩阵 308 页面断言 + 14 交互（首轮 322 项中 WebKit /security 4 项因 Cloudflare 边缘/Rocket Loader 竞态空白，定向复跑 14/14 PASS）；test15 仅 smoke 复验 `/takeover`、`/system` 与移动端 `/takeover`
- 现有容器临时 `security.require_2fa_on_public:false`（原配置已备份），不是生产默认
- `lintarch` 为 0；`make units-check` PASS；`make ci` 未运行完整流程

## 下一步

1. 站点备份 include_db 浏览器视觉、settings 通用 panel.yaml 编辑（如要做）、移动端其余页面逐页截图
2. Redis secret/ACL 边界复核；settings 剩余项
3. `takeover` 多节点远端与其他发行版布局；终端 systemd/PAM/SELinux；其他发行版/ufw 版本覆盖；firewalld/nft/iptables 写支持（仍只读）；正式发布需用最终 commit/tag 通过 formal Dockerfile 重建并记录 image id/hash（formal-test4 已部署测试机，但构建自 dirty 工作区）；处理旧卷 `text` 站点 `0770 root:root` 权限导致的 403（未修）
4. 提交前完整执行 `make ci`（Linux 目标包矩阵已通过；全量 Go 矩阵 57/57 PASS（policy 需 TMPDIR=/tmp，详见 0.4））

## 恢复入口

- 先读：`docs/plan/08-交接说明（新助手接力）.md` → `docs/plan/09-方向修正-服务器直接接管.md`
- 先看：`git status --short --branch`、`git diff --stat`、`git log -1 --oneline`
- 验证：先跑目标包测试，再在提交后跑 `make ci`；不要在当前 dirty 工作区执行 `verify-clean`

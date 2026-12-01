# 路径模型修复计划

状态：执行中，2026-11-27。目标布局见 `path-model.md`；本文只讲**怎么改、改什么、怎么验收**。

> 2026-11-28 更新：代码与包定义已完成；`saopanel-apps` 已出现 `sao-r4/r5` 等 tag，但干净机器/容器验收仍未完成。当前测试阶段不做旧布局兼容，检测到旧布局直接重建。

前置决定（已拍板）：

1. 根 = `/opt/saopanel`，`www` 进根；
2. php-fpm 换独立用户 `www-php`；
3. **不做迁移**：0.x 测试期，检测到旧布局直接要求重装；
4. phpMyAdmin 安装前弹窗询问监听范围与端口。

---

## 0. 工作包总览

| 包 | 内容 | 优先级 | 状态 |
|---|---|---|---|
| WP-0 | 写 `path-model.md` 与本文 | P0 | ✅ 本次 |
| WP-1 | php-fpm 换 `www-php`，站点目录组权限，PHP 会话目录 | **P0** | ✅ 代码/包定义已完成；容器验收待补 |
| WP-2 | 根迁移到 `/opt/saopanel`（含 `www`）、`internal/paths` 包、`saopanel paths`、`.layout` | **P0** | ✅ 代码/部署/CLI 已完成；真机验收待补 |
| WP-3 | policy 修正：删 `/opt/saopanel/apps` 死授权，`trash` → `site-trash` | P0 | ✅ 本次 |
| WP-4 | agent 配置/token 收敛到 `etc/agent/`，删代码里的旧默认值 | P1 | ✅ |
| WP-5 | nginx 两条 include 路径写进事实源，代码注释与 02 文档对齐 | P1 | ✅ |
| WP-6 | 收尾：socket 拼写、两套 snapshots 改名、`/var/www` 处置、`www/` 权限 | P2 | ✅ |
| WP-7 | phpMyAdmin：`kind: files` + `requires` + `install.render` + 安装弹窗 + 按钮 | P1 | ◐ 面板侧/包定义已完成；安全暴露与容器验收待补 |

执行顺序：`WP-3（已完成）→ WP-1 → WP-2 → WP-4/5/6 → WP-7`。
WP-7 的开发可以与 WP-2 并行，但**上线**必须在 WP-2 之后。

---

## 1. WP-1 php-fpm 独立用户

范围：把「执行用户 PHP 的 UID」与「面板 UID」分开，这是唯一一条安全性质的工作包。

进度（2026-11-27）：面板侧与包侧都已完成，**只剩重建包 `sao-r4` 与容器内验收**。

- `manifest.runtime.user` 字段与校验（拒绝 `root`）；安装器按应用取账号（unit 的 `User=`/`Group=`、
  runtime dirs 的 chown、安装前的配置测试、卸载时的 `RunAs`）；
- `deploy/install.sh` 创建 `www-php` 账号与同名组（显式建组，不依赖 `USERGROUPS_ENAB`），
  把 `saopanel` 加入该组，卸载保留账号；
- `internal/agentcore`：新建站点根 chown 给 `www-php` + `0770|setgid`，账号缺失时回退到服务账号；
- `saopanel-apps/apps/php-fpm`：manifest 加 `user: www-php`，pool 去掉 `user/group/listen.owner/listen.group`，
  构建期 `-t` 加 `-R`，`BUILD` 默认 `sao-r4`。

待办：重建 `php-fpm-8.3.36-sao-r4` 两个架构的包并重新渲染清单；容器验收（以 `www-php` 读
`state/saopanel.db` 必须 EACCES；站点上传/删除正常；备份恢复后属主仍正确）。

改动点：

- `saopanel-apps/apps/php-fpm/build.sh`：pool `user/group` 改 `www-php`，`listen.owner/group` 同步；
- `deploy/install.sh`：创建 `www-php` 系统用户（无家目录、nologin），把 `saopanel` 加入 `www-php` 组；
- `internal/agentcore/sitefs.go`：站点根 chown 目标从服务用户改为 `www-php`，模式 0770；
- `deploy/systemd/saopanel*.service`：确认 `ReadWritePaths` 与组权限一致；
- `internal/modules/file`：走组权限写站点文件，不再依赖同 UID。

验收：

- 以 `www-php` 身份 `cat /opt/saopanel/state/saopanel.db` → **Permission denied**；
- 同一身份 `cat /opt/saopanel/state/ai/master.key` → Permission denied；
- 站点内上传、编辑、删除文件正常（面板文件模块 + PHP 双向）；
- 备份 → 恢复后站点文件属主仍是 `www-php`。

风险：站点文件所有权在升级时需要一次性 chown；备份/恢复必须携带并恢复属主，否则恢复后站点不可写。

## 2. WP-2 根迁移与 `internal/paths`

范围：把 34 个面板文件、6 个 apps 文件里的路径常量收到 `internal/paths`，根切到 `/opt/saopanel`。

进度（2026-11-27，分支 `feat/path-model`）：Go 侧与部署层已切到单根（`internal/envpaths` 删除，
lint-arch 第 14 条已开启，`saopanel paths` 与启动时的 `.layout` 自检已实现）。**剩余**：
`saopanel-apps` 里 nginx / php-fpm 的路径与 `sao-r4` 重出、`deploy/systemd/README.md` 与
`scripts/accept-*.sh` 里的旧路径。

改动点：

- 新增 `internal/paths`（接口见 `path-model.md` §8），`envpaths` 并入后删除；
- `internal/config`：`--root` 取代 `--data`（保留 `--data` 一个版本做别名），`SAOPANEL_ROOT` 生效；
- `internal/core/policy/zones.go`：managed 根改为 `paths.` 派生（`state/`、`www/`、`log/`、`apps/`、`data/`），floor 路径改 `state/saopanel.db`、`state/node.token`；
- `internal/site/*`：WebRoot、LogDir、CertDir、AcmeRoot 默认值改派生；`PHPSocketFor` 改用 `paths.PHPSocket`；
- `internal/agentcore/*`：SiteOptions 默认值改派生，`ensureTrashDir` 指向 `state/site-trash`；
- `internal/jobs/appinstall`：AppsRoot、UnitDir、日志根改派生；
- `deploy/install.sh`：目录创建、属主、`ReadWritePaths`、软链三件套；检测到旧根存在时**拒绝安装**并提示；
- `deploy/Dockerfile`、`docker-compose.yml`：单挂载 `/opt/saopanel`；
- `saopanel-apps`：nginx / php-fpm 出 `sao-r4`（`--error-log-path`、`include` 路径、pool 日志与 socket），清单重新渲染；
- 新增 `saopanel paths` 与 `--check` 子命令、`.layout` 版本检查。

验收：

- 新装一台干净机器后 `find / -path /proc -prune -o -name 'saopanel*' -print` 只落在 `/opt/saopanel` 与三处软链；
- `make ci` 全绿；
- 站点创建/版本回滚/证书签发/备份恢复/应用安装卸载全链路通过（容器内跑一遍 M3 验收脚本）；
- `saopanel paths --check` 无漂移。

风险：最大的一块；DB 里 9 个带路径的列（`sp_sites.root`、`sp_site_versions.conf`、`sp_site_trash.conf`、
`sp_backups.path`、`sp_appstore.version_dir`、`sp_jobs.log_path`、`sp_jobs.command`、`sp_cron.command`、
`sp_database_sources.sqlite_path`）在**新装**场景下天然正确，不需要迁移代码；但测试机上已有数据，
验收一律用全新 `--root`。

## 3. WP-3 policy 修正（已完成）

- `internal/core/policy/zones.go`：删除 `"/opt/saopanel/apps"`（没有任何代码产生这个路径，白送一个可写根）；
- `dataDir/trash` → `dataDir/site-trash`，与 agent 的默认一致（`internal/agentcore/site.go:82`）。

验收：`go test ./internal/core/policy/` 全绿；`/opt/saopanel/deploy` 等宿主路径仍被拒。

## 4. WP-4 agent 配置与 token

- `cmd/agent/main.go` 的 `defaultConfigPath` / `defaultTokenPath` 改 `paths.AgentConfig()` / `paths.AgentToken()`；
- 删除 `internal/config` 注释里 `/etc/saopanel/agent.yaml` 的说法；
- `deploy/install.sh` 的 `migrate_agent_files` 删除（不再需要），改为直接生成 `etc/agent/`。

验收：不带 `-config` 手动启动 agent，不会去读面板的 `panel.yaml`；`saopanel paths` 能打印出实际路径。

## 5. WP-5 nginx include 的两条路

- 在 `path-model.md` §5 已登记，本节只做代码与文档对齐；
- `docs/plan/02-网站管理模块.md` 补一句：`site-conf` 是事实源；`/etc/nginx/conf.d/saopanel.conf`
  只在接管宿主 nginx 时存在，且是指向 `etc/nginx/` 的软链；
- `internal/agentcore/site.go` 的默认值加注释指向本文。

验收：文档里能查到这条分叉，且与实际 include 关系一致。

## 6. WP-6 收尾

| 项 | 处理 |
|---|---|
| socket 拼写 | 统一 `/run/saopanel/php/...`，删除 `/var/run` 写法 |
| 两套 snapshots | `state/snapshots`（写前快照）与 `state/site-conf/.backup`（配置改动前的副本）改名区分 |
| `/var/www` | 从 policy、site 校验、unit 里删除（`www` 在根内） |
| `www/` 顶层权限 | 顶层由 agent 建；面板文件模块不建顶层目录（或给组写），二选一并写进验收 |

## 7. WP-7 phpMyAdmin

已完成（2026-11-27）：

- manifest 的 `kind: files`（无 unit、无端口探测、无配置测试）与 `ports`；
- `requires` 预检：缺少能力时返回 `environment_missing` 并列出缺项，已安装（含已停止）的应用提供能力；
- `install.render`：安装时渲染 `config.inc.php`，blowfish secret 每个安装独立生成，0640，模板里残留占位符则拒绝安装；
- `saopanel-apps`：phpMyAdmin 包改为 `kind: files` + `requires: [web-server, php83_fpm, mysql]` +
  `ports: [8081]`，随包提供 `conf/config.inc.php.tmpl` 与 `conf/nginx/phpmyadmin.conf`（8081 vhost），
  nginx 包改为 include `apps/*/current/conf/nginx/*.conf`；
- 前端：安装前弹窗（依赖清单、端口、HTTP 风险），数据库页在已安装时出现「打开 phpMyAdmin」。

接管（宿主自带 nginx/PHP/MySQL）：**单机版已完成**——面板自检本机的 nginx 路径、
`/run/php/php<ver>-fpm.sock`（能力名按版本生成，`php83_fpm`）与 `mysql`（socket 或 3306），
与商店安装的能力合并后再判 `requires`。远端节点上的接管需要 agent 上报能力（协议改动），未开始。

剩余：`sao-r4` 包的实际构建与发布（需要 Docker）。

---

## 8. 不做

- 不写迁移代码（检测到旧布局直接要求重装）；
- 不为了「纯」去改 systemd、nginx、内核的既定位置（三处指针已登记）；
- 不在 WP-2 里顺手改业务逻辑；路径改动与功能改动分开提交；
- 不开 lint-arch 第 14 条（路径字面量）直到 WP-2 完成，否则 CI 立刻全红。

## 9. 每个工作包共同的验收底线

1. `taskset -c 0-15 make ci` 全绿（含 lint-arch 400/60 行预算）；
2. 至少一条**反向探针**证明旧行为已不可用（例如「以 `www-php` 读面板 DB 必须失败」）；
3. `docs/evidence/` 留一次容器内真机证据；
4. 路径变化同步更新 `path-model.md`——文档不是事后补充，是验收项。

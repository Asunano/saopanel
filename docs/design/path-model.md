# 路径模型（唯一事实源）

状态：定稿，2026-11-27。所有关于「什么放在哪里」的问题以本文为准；代码注释、`docs/plan/02`、
`docs/plan/06` 与 `README` 只能引用本文，不得各写一份。

本文描述的是目标布局。落地进度见 `path-model-fix-plan.md`；在 WP-2 完成前，代码仍按旧布局运行。

---

## 1. 一个根：`/opt/saopanel`

面板的全部内容——程序、数据、站点源码、日志、配置、unit 真身——都在这棵树里。

选它的理由（按权重）：这棵树九成是**必须可执行**的程序，`/srv` 在加固基线里常被 `noexec` 挂载；
`/opt` 不被发行版升级触碰，image-based 发行版的 `/usr` 是只读的；单根让备份、卸载、迁机、
磁盘配额都变成一次 `rsync` 或一次 `rm -rf`。

FHS 对齐情况：`/opt/<package>` 要求静态文件集中在一棵树，本布局满足；FHS 同时要求包的可变数据
放 `/var/opt/<package>`，**本文主动偏离这一条**，理由就是上一条。这是有意的选择，不是疏忽；
因此 `README` 必须写明「本产品不通过发行版包管理器分发，布局自成一套」。

根可以被 `--root` / `SAOPANEL_ROOT` 覆盖（测试、容器、异机部署都靠它），代码里不得出现字面量。

**已知边界**：应用商店的包（nginx/php-fpm）里写的是默认根 `/opt/saopanel`——二进制在构建期编入的
错误日志路径、包内 nginx 的 `include` 都是绝对路径。`--root` 目前只保证面板自身的树跟着走；
要让商店包也跟随，需要把根作为安装参数传给包（manifest 变更），不是换几个字符串。

## 2. 布局

```text
/opt/saopanel/                       root:root 0755
├── .layout                         布局版本，内容为一个整数（当前 1）
├── bin/                            saopanel, saopanel-agent
├── etc/                            配置
│   ├── panel.yaml                  面板配置（saopanel:saopanel 0600）
│   ├── agent/                      agent 的目录（root:saopanel 1770，sticky）
│   │   ├── agent.yaml              agent 配置（root:root 0600）
│   │   ├── token                   节点凭据（root:root 0600）
│   │   ├── api.token               agent HTTP API 凭据（root:saopanel 0640，面板只读）
│   │   └── panel_ed25519.pub       面板审批公钥（0644，面板写）
│   └── nginx/saopanel.conf         接管宿主 nginx 时的 include，真身在这
├── share/manifests/<id>.yaml       应用清单（只读事实源）
├── units/saopanel-*.service        unit 真身（/etc 下只放软链）
├── apps/<id>/<version>-<build>/    程序包（不可变）
│   └── current -> <version>-<build>
├── data/<id>/                      应用的**可变数据**，卸载保留
├── state/                          面板自身状态
│   ├── saopanel.db                 SQLite（WAL）
│   ├── node.token                  面板生成、发给 agent 的节点凭据
│   ├── ai/master.key               BYOK 主密钥
│   ├── secrets/databases/*.dsn     数据库 DSN
│   ├── site-conf/*.conf            渲染后的站点配置（事实源）+ .backup/
│   ├── site-trash/                 删除站点的配置（30 天）
│   ├── certs/  acme/               证书与 HTTP-01
│   ├── backups/{<site>/,databases/}
│   ├── snapshots/                  写前快照（7 天）
│   └── work/<job-id>/              任务暂存（导入、导出、备份中间文件）
├── www/<site-id>/                  站点源码
└── log/
    ├── sites/<site-id>.{access,error}.log
    └── apps/<id>.log               nginx/php-fpm 等应用的日志
```

## 3. 槽位表

九个一级槽，语义固定。新增功能只能落进已有槽。

| 槽 | 放什么 | 备份 | 卸载时 | 说明 |
|---|---|---|---|---|
| `bin/` | 面板自己的二进制 | 否 | 删 | 只有安装器写 |
| `etc/` | 配置与凭据 | 是 | 保留 | 含 agent 目录；其内文件 root 所有，只有 `api.token` 组可读 |
| `share/` | 只读资产（manifest、内置模板） | 否 | 删 | 随版本替换 |
| `units/` | unit 真身 | 否 | 删 | `/etc` 里只是软链 |
| `apps/` | 程序包版本树 | 否 | 删 | 不可变；`current` 是唯一的指针 |
| `data/` | 应用的可变数据 | 是 | **保留** | 卸载不丢数据 |
| `state/` | 面板自身状态与机密 | 是 | 保留 DB/机密 | 对 `www-php` 不可读 |
| `www/` | 站点源码 | 是 | **保留** | 操作者的数据 |
| `log/` | 日志 | 否 | 删 | 站点与应用分开 |

## 4. 权限矩阵

三个身份：`saopanel`（面板 + nginx 主进程）、`www-php`（php-fpm 与站点 PHP）、`root`（agent）。

| 主体 | 读 | 写 |
|---|---|---|
| `saopanel` | 除 `etc/agent/agent.yaml`、`etc/agent/token` 外全根；可读 `etc/agent/api.token`（组读） | `state/`、`log/`、`www/`（组写）、`etc/agent/` 目录（组写，只用于写 `panel_ed25519.pub`）；不可写 `etc/agent/agent.yaml` 与 `etc/agent/token` |
| `www-php` | `www/<site>`、`apps/phpmyadmin/*/payload`、`data/php-fpm8*/` | `www/<site>`、`data/php-fpm8*/sessions/`、`log/apps/php-fpm*` |
| `root`（agent） | 全根 | `state/`、`log/`、`www/`、`apps/`、`data/`、`units/`、`etc/agent/`、`/etc/nginx`（含 conf.d/http.d 指针） |

落到模式上：

| 路径 | 属主 | 模式 | 原因 |
|---|---|---|---|
| `/opt/saopanel` | root:root | 0755 | 可读、不可写 |
| `etc/agent/` | root:saopanel | 1770（sticky） | 面板可进入，以便读 `api.token`、写 `panel_ed25519.pub`；目录本身不给面板（仍 root 所有）。sticky 位让面板**不能** rename/unlink root 所有的 `agent.yaml` 与 `token`：组写权限只换来「进目录 + 建自己的文件」，换不掉节点身份 |
| `etc/agent/api.token` | root:saopanel | 0640 | **面板组读（每个节点调用都要用），面板不可写** |
| `etc/agent/agent.yaml`、`etc/agent/token` | root:root | 0600 | agent 配置与节点凭据：面板既不可读也不可写 |
| `etc/agent/panel_ed25519.pub` | saopanel:saopanel | 0644 | 公钥，agent 读它验审批签名 |
| `state/` | saopanel:saopanel | 0750 | **`www-php` 不在组里，读不到 DB 与密钥** |
| `state/certs/`、`state/secrets/` | saopanel:saopanel | 0700 | 机密 |
| `www/` | root:root | 0755 | 顶层由 agent 建 |
| `www/<site>/` | www-php:www-php | 2770（setgid） | 站点可写；`saopanel` 在 `www-php` 组里，面板文件模块也能写；setgid 让子目录继承组 |
| `apps/<id>/` | root:root | 0755 | 程序不可被面板改 |
| `apps/phpmyadmin/payload/` | www-php:www-php | 0750 | PHP 要能读自己的代码 |
| `data/<id>/` | 应用需要时 chown | 0750 | 按应用定 |
| `log/` | saopanel:saopanel | 0750 | nginx/面板写 |

**不变量**：`www-php` 对 `state/` 的任何一次读取都必须失败。这是「站点 PHP 拿不到面板凭据」的验收口径，
也是 phpMyAdmin 能上线的前提。

**应用怎么声明自己的账号**：manifest 的 `runtime.user`。留空表示跑面板的服务账号；只有需要执行他人代码的
应用（PHP-FPM）才写自己的账号。安装器只按名字使用，不创建账号——账号由部署方（install.sh）提供。
`root` 被显式拒绝：一个 root 的托管 unit 是这条字段唯一不能表达的东西。

## 5. 根外只有三个指针

| 路径 | 为什么在外面 | 我们放什么 |
|---|---|---|
| `/etc/systemd/system/saopanel-*.service` | systemd 只认这里 | **软链**指向 `units/` |
| `/etc/nginx/conf.d/saopanel.conf`（Debian 布局）或 `/etc/nginx/http.d/saopanel.conf`（Alpine 包布局） | 宿主 nginx 的 include 目录由 nginx 决定 | **软链**指向 `etc/nginx/saopanel.conf`，由安装脚本创建；面板不再修改宿主 `nginx.conf` |
| `/run/saopanel/` | 必须 tmpfs（socket、pid） | 运行时目录，`RuntimeDirectory=` 创建 |

除此之外不得有第五处。新增一处必须进本文并在评审里说明。

## 6. 命名约定

- `apps/<id>` 与 `data/<id>` 用同一个 id（manifest 的 `id`），一一对应；
- 站点 id 同时是 `www/<site-id>`、`state/site-conf/<site-id>.conf`、`log/sites/<site-id>.*` 的名字来源；
- 应用日志 `log/apps/<id>.log`，不再用 `php-fpm83-error.log` 这种把版本写进文件名的写法（版本在 `apps/<id>/<ver>` 里）；
- PHP 会话 `data/php-fpm8*/sessions/`，不放 `/tmp`；
- 临时文件 `state/work/<job-id>/`，任务结束即删。

## 7. 迭代规则（以后加功能怎么办）

**新增一个应用** = 新增一个 `<id>`，永远不新增一级目录。五步：

1. manifest 写 `id`、`capabilities`（我提供什么）、`requires`（我需要什么）；
   只放文件、没有自己进程的应用写 `kind: files`，并用 `ports` 声明它由哪个端口提供；
2. 程序落 `apps/<id>/<version>-<build>/`，用 `{prefix}` 占位，不写绝对路径；
3. 数据落 `data/<id>/`；只读资产落 `share/`；配置落 `etc/<id>/`；日志落 `log/apps/<id>.log`；
4. 自己的守护进程用 `services[].ports` 声明端口；`kind: files` 的应用用 `ports`；
   需要被 nginx 托管就把 server 块放在 `conf/nginx/*.conf`，仓库里的 nginx 包会
   `include /opt/saopanel/apps/*/current/conf/nginx/*.conf` 收进来；
5. `uninstall.remove` 必须显式列出，且只能落在 `<id>` 自己的 `apps/`、`data/` 与已登记的宿主指针上；
   **任何包都不能写 `state/` 与 `www/`**（要写 `www/` 的必须单独登记）。

**新增一类功能**（不是应用）：先看下面这张落位预案，它们全部是已有槽下的子目录：

| 未来功能 | 落点 |
|---|---|
| MySQL / MariaDB / Redis 应用 | `apps/mysql-8.4/`、`data/mysql-8.4/`（datadir） |
| 多 PHP 版本并存 | `apps/php-fpm-8.2/`、`apps/php-fpm-8.3/`；socket 在 `/run/saopanel/php/` |
| 容器 | `apps/docker-*/`；不自管引擎就不需要 `data/` |
| 站点备份上云 | 本地缓冲仍在 `state/backups/`，远端对象不落盘 |
| 任务工作目录 | `state/work/<job-id>/` |
| 审计/事件导出 | `state/audit/` |
| 多节点 | agent 用同一布局；远端快照进 `state/nodes/<id>/` |
| 第三方工具包 | `share/manifests/<id>.yaml` + `apps/<id>/` |
| 站点级独立 PHP 池 | `data/<id>/pool.conf` |

**新增一级槽是例外**，必须同时做到四件事：更新本文、递增 `.layout`、在启动自检里登记、
写明备份与卸载语义。门槛高是故意的，但不关闭。

**布局版本**：`.layout` 存一个整数，面板启动时读；不匹配给明确错误而不是静默跑。
因为 0.x 阶段不做迁移（见 fix-plan），现在的规则是「版本不符 → 拒绝启动并提示重装」。

## 8. `internal/paths` 接口

唯一允许知道根在哪里的包，其余代码只调它。方法名即路径语义，不提供 `Path(anything)` 这种万能入口。

```go
const LayoutVersion = 1

// 根与槽位
func Root() string            // SAOPANEL_ROOT / --root，默认 /opt/saopanel
func Bin() string             // Root/bin
func Etc() string             // Root/etc
func Share() string           // Root/share
func Manifests() string       // Root/share/manifests
func Units() string           // Root/units
func Apps() string            // Root/apps
func Data() string            // Root/data
func State() string           // Root/state
func WWW() string             // Root/www
func Log() string             // Root/log

// 按 id 派生
func App(id string) string                  // apps/<id>
func AppVersion(id, dir string) string      // apps/<id>/<version>-<build>
func AppCurrent(id string) string           // apps/<id>/current
func AppLog(id string) string               // log/apps/<id>.log
func DataDir(id string) string              // data/<id>
func SiteRoot(id string) string             // www/<id>
func SiteConfFile(id string) string         // state/site-conf/<id>.conf
func SiteLogs(id string) (access, errLog string)

// 面板状态
func DB() string              // state/saopanel.db
func NodeToken() string       // state/node.token
func AIKey() string           // state/ai/master.key
func Secrets() string         // state/secrets
func Certs() string           // state/certs
func Acme() string            // state/acme
func Backups() string         // state/backups
func Snapshots() string       // state/snapshots
func Work() string            // state/work
func SiteTrash() string       // state/site-trash
func SiteConf() string        // state/site-conf

// 配置
func PanelConfig() string     // etc/panel.yaml
func AgentDir() string        // etc/agent
func AgentConfig() string     // etc/agent/agent.yaml
func AgentToken() string      // etc/agent/token

// 根外指针（唯三）
func RunDir() string                    // /run/saopanel
func PHPSocket(version string) string   // /run/saopanel/php/php-fpm<ver>.sock
func UnitDir() string                   // /etc/systemd/system
func NginxConfDir() string              // /etc/nginx/conf.d（Debian 默认；Alpine 包布局指针落 /etc/nginx/http.d）
```

## 9. 校验机制

| 机制 | 作用 | 生效时机 |
|---|---|---|
| lint-arch 第 14 条 | `internal/paths` 之外的 Go 字符串出现根路径字面量即失败；测试文件豁免（fixture 里的 `/www` 是它在模拟的宿主，不是面板要用的树） | 已开启 |
| `saopanel paths` | 打印整张槽位表；文档、运维、排障同源 | 已实现 |
| `saopanel paths --check` | 核对属主/模式，漂移时非零退出（显式校验用；启动不做） | 已实现 |
| 启动自检 | 读 `.layout`，版本不符拒绝启动；文件缺失视为未部署（checkout/容器/测试） | 已实现 |
| manifest 校验 | `uninstall.remove` 只允许落在自己的 id 下；禁止写 `state/`、`www/` | WP-2 |

## 10. 不变量

1. 卸载应用：删 `apps/<id>`，**保留** `data/<id>`、`www/`、数据库；
2. 站点删除进回收站：配置进 `state/site-trash`，`www/<id>` 保留；
3. 站点配置版本只存配置字节，**不含** `www/` 源码；
4. 备份只覆盖 `state/` 与 `www/`（`data/` 由应用自己负责，应用备份策略写在 manifest 里）；
5. 日志不备份、不迁移，轮转由 systemd/journald 或 logrotate 负责；
6. `www-php` 读不到 `state/`——每次评审路径改动都要重新确认这一条。
7. `saopanel` 对 `etc/agent/` 只有「进目录 + 读 `api.token` + 写自己的公钥」这一份授权：
   `agent.yaml` 与 `token` 是 0600 root:root，面板不可读写；目录本身归 root，
   面板只靠 `saopanel` 组进入（1770 + sticky）。**sticky 位是这条不变量的一部分**：
   只有组写权限、没有 sticky 时，面板虽读不到那两个文件，却能 rename/unlink 后用
   自己的同名文件替换——那等于改写节点身份。组可写的目录一律配 sticky，`0770` 不算合规。
8. `www-php` 读不到 `etc/agent/`：它不在 `saopanel` 组里，`1770` 目录不给它任何权限——
   面板的审批公钥虽然是 0644，`www-php` 也进不去父目录。sticky 位对 `www-php`
   没有额外影响（它本来就连目录都进不去）。

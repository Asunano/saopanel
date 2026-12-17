<div align="center">

# saopanel

**轻量、AI 原生、BYOK 免费的 Linux 服务器管理面板**

把每一次服务器变更，变成可审计、可验证、可回滚的操作。

[![Go](https://img.shields.io/badge/Go-1.23+-00ADD8?logo=go&logoColor=white)](https://go.dev/) [![Vue](https://img.shields.io/badge/UI-Vue%203%20%2B%20Arco-42b883?logo=vue.js&logoColor=white)](https://arco.design/vue) [![SQLite](https://img.shields.io/badge/DB-SQLite-003B57?logo=sqlite&logoColor=white)](https://sqlite.org/)
[![Linux](https://img.shields.io/badge/OS-Linux%20%2B%20systemd-FCC624?logo=linux&logoColor=black)](https://www.kernel.org/) [![License](https://img.shields.io/badge/License-AGPL--3.0-blue.svg)](#许可)

[产品介绍](#为什么是-saopanel) · [特色功能](#特色功能) · [安装](#安装) · [快速开始](#快速开始) · [从源码构建](#从源码构建) · [设计文档](#文档)

</div>

---

## 为什么是 saopanel

saopanel 是一个面向 AI 时代设计的 Linux 服务器管理面板。它围绕一个核心原则构建：**服务器上的每一次变更都应当可审计、可验证、可回滚**。AI 也遵循同一套边界：通过强类型工具执行，写操作需要审批，失败可以恢复。

它由两个 Go 二进制组成：

- **`saopanel`**：控制面，负责 Web UI、REST/SSE API、模块注册、AI 编排、SQLite、审计与面板自备份。
- **`saopanel-agent`**：节点，主动外连控制面，在所在主机执行落盘、`nginx -t`、reload、启停服务等特权操作。

控制面不直接修改系统文件，节点不开放入站端口。一个控制面可以管理多台节点；没有节点时面板仍可启动并管理已有数据，但需要节点的操作会明确提示不可用。

取舍很明确：高频运维做全（网站、文件、日志、计划任务、监控、终端、应用商店、数据库、容器、安全）；邮箱、FTP、WAF、防篡改、Windows 和多租户不做；AI 是可选层，关闭后建站、文件、监控、终端等能力不受影响，也不占用 AI 相关内存与连接。

## 特色功能

### 1. 网站管理：把配置当成代码

- **三种站点类型**：静态站、PHP 站、反向代理。
- **接管现有 Nginx**：读取 `nginx -T` 识别已有 `server` 块；原配置先备份，再迁移到面板配置目录。
- **六步变更协议**：预检 → 渲染 → pending 版本 → agent 落盘 → `nginx -t` → reload → 提交；任一步失败都会回滚，并保留 `nginx -t` 原文。
- **配置版本与回收站**：每次成功变更保存 Nginx 配置快照，可查看 diff、恢复旧配置；删除站点时配置进入回收站（站点配置默认保留 30 天，文件回收站默认 7 天），`www/` 文件保留。
- **配置自有事实源**：`/opt/saopanel/state/site-conf/` 是事实源，Nginx 只 include 它；重装 Nginx 不会带走站点配置。

### 2. AI 助手：能执行，也能收住

- **BYOK，永久免费**：按渠道保存 OpenAI 兼容 `base_url` 与 `key`，一个渠道下可以拉取上游 `/v1/models` 多选添加多个模型，也可以手动填写模型名；Key 加密落库，日志与 API 只返回掩码。
- **强类型工具与风险分级**：每个能力都是注册过的工具，内部只拼 `argv`，不经过 `sh -c`；`read` 自动放行，`write` / `destructive` 需要审批并输入确认名称；工具清单按真实能力生成，没启用 Docker 时 `docker.*` 不会出现。
- **可回滚的写链路**：白名单检查 → 审批或确认 → 写前快照 → 写后校验；失败自动回滚，审计记录操作与审批人。
- **会话与扩展**：对话和工具调用可回放；提供文档记忆、任务看板、技能包、统计、每日只读巡检与 webhook，并支持 MCP 出口。
- **MCP 受同一套权限约束**：`/mcp` 接受登录会话或 `Authorization: Bearer pk_...` API Key；viewer 只读，operator 普通写需审批，destructive 需要对应 scope。

### 3. 应用商店：装软件，不绑数据

- **manifest 驱动**：Nginx、PHP-FPM、MariaDB/PostgreSQL、Redis 等运行时的安装、卸载、启停、状态和版本回滚都由应用包描述。
- **签名索引与升级**：`index.json` + `index.json.sig`（Ed25519）、manifest 哈希、原子缓存、热刷新和升级 job；`runtime: docker` 应用由安装 job 托管，容器模块自动识别。安装器在 agent 单元内置默认签名索引 `https://cdn.jsdelivr.net/gh/Asunano/saopanel-apps@master/index.json` 与公钥 `E6oDf+l5FlJpce2MW+RVsZ2qY5/dtjJUzJTmoeQe8+o=`，agent 启动后后台预热一次，因此全新安装即显示「已签名」；`cmd/agent` 在环境变量都为空时也回退到同一默认值，保证从旧版首次升级同样生效。可用 systemd drop-in 覆盖两个 `SAOPANEL_APPSTORE_INDEX_*` 环境变量（设置 `SAOPANEL_APPSTORE_INDEX_URL=local` 或 `off` 仅用本地内置清单）。
- **能力登记与数据分离**：`nginx` 提供 `web-server` 能力，站点模块声明依赖；程序在 `/opt/saopanel/apps/<id>/`（版本化、不可变），可变数据在 `/opt/saopanel/data/<id>/`，卸载应用不删除数据。
- **应用清单独立维护**：可安装应用与模板位于 [saopanel-apps](https://github.com/Asunano/saopanel-apps)。

### 4. 十六个页面，八个模块

页面目录（`internal/panelnav`）是静态的：菜单、标题、图标、分组和顺序都来自它，前端不硬编码，删掉一个后端模块也不会删掉页面。面板只保留八个模块——AI、概览、容器、监控、安全、设置、终端、接管；网站、应用商店、数据库、Redis、文件、日志、计划任务、系统这些页面继续存在，能力由 agent 的 `/api/v1` 提供，面板只做 BFF 代理。

| 分组 | 页面 |
|---|---|
| 概览 | 首页、监控 |
| 站点 | 网站、应用商店、数据库、Redis、容器 |
| 运维 | 文件、日志、计划任务 |
| 智能 | AI 助手 |
| 系统 | 终端、接管、系统、设置 |
| 安全 | 安全 |

### 5. 多节点：控制面与节点解耦

- 控制面与节点之间使用 **WSS 主动外连**，节点不需要开放入站端口，容易穿过反向代理和 NAT；agent 上报主机快照、执行被下发的操作，控制面统一鉴权、审计和限制资源。
- 页面支持节点上下文，AI 和 API 都可以选择具体节点执行操作；一个控制面可以连接和管理多台节点。

### 6. 为 1C1G 设计

- 控制面空闲 RSS 约 **50–60MB**，agent 约 **15–20MB**；容器统计包含页缓存会更高。两个二进制均为 `CGO_ENABLED=0` 的静态构建。面板 systemd 单元带 `MemoryHigh=96M`、`MemoryMax=160M`、`CPUQuota=100%`、`TasksMax=256` 资源上限；agent 单元只保留 `CPUQuota=100%` 等限制，不设内存和任务上限（root 终端与宿主机共享资源）。
- **内存档位**在面板「设置 → 面板 → 内存档位」切换，写入 `panel.yaml` 的 `memory_profile`（`standard` / `tiny`，默认 `standard`）。安装固定使用标准 systemd 单元；1C1G 安装后切换到低内存档 `tiny` 并保存，重启面板（`sp restart` 或 `systemctl restart saopanel`）后生效，节点 agent 重连握手时自动同步。低内存档使用更低的 `GOGC`、更小的 `GOMEMLIMIT`、60 秒采样并关闭持久化指标历史；常驻进程只做控制面，备份、解压、扫描等重任务交给子进程。systemd cgroup 上限保持标准档。

### 7. 安全默认拒绝

- **没有 shell**：工具只产出 `argv []string`，不经过 shell，不支持字符串拼接命令。
- **三环路径策略**：系统区永不可写；面板代管区自动登记；用户目录授权后使用；`..`、符号链接逃逸和不可授权路径全部拒绝。
- **两条可回滚写路径**：管理员在 UI 直接执行，破坏性操作二次确认；AI/工具写操作必须审批；两条路径都先做白名单检查，并记录写前快照、写后校验与审计。
- **SSH 加固**：只通过固定工具 `sec.ssh.harden` 下发端口、禁 root、禁密码决策；agent 校验公钥、备份 `0600`、写受控 Include、执行 `sshd -t/-T`、reload，失败回滚。
- **可选面板 HTTPS**：独立第二 listener，HTTP 始终保留；无外部证书时使用自签名 ECDSA P-256；HTTPS 启动失败不阻断 HTTP。
- **入口、会话与限流**：随机入口路径与限时门禁 Cookie；会话使用 `HttpOnly; SameSite=Strict` 与 `X-CSRF-Token`；API Key 只存哈希，默认禁止 Destructive；每客户端 IP 300 req/min，HTTP/HTTPS listener 共享连接上限。
- **无外部资源**：前端不加载 CDN、web font、分析脚本；CSP 默认 `default-src 'self'`。

### 8. 移动端可用的界面

- Go 二进制内嵌前端资源；Vue 3 + Vite + TypeScript + Arco Design Vue，使用原版默认主题。
- 页面只使用受控的 UI 包装层和三套页面模板，避免每个模块长成不同的后台。
- 手机宽度下侧栏变抽屉，事实块折叠为单列，建站和回滚表单按移动端宽度布局。

## 架构

```text
浏览器 ── REST / SSE ──▶ saopanel 控制面
                        WebUI · API · 模块注册 · AI 编排 · 审计 · SQLite (WAL)
                                   │ WSS（agent 主动外连）
                                   ▼
                        saopanel-agent
                        落盘 · nginx -t · reload · systemd · 子进程
                                   │
        ┌──────────────────────────┼──────────────────────────┐
        ▼                          ▼                          ▼
  Nginx / OpenResty        PHP-FPM / MySQL / Redis      Docker / 系统服务
```

技术基线：Go 1.23+、SQLite WAL、Vue 3 + Vite + TypeScript + Arco Design Vue；两个常驻二进制，浏览器使用 REST + SSE，节点使用 WSS 主动外连；`CGO_ENABLED=0`，同步构建 x86_64 / arm64 / armv7。

## 安装

### 环境要求

Linux + systemd；x86_64 / arm64 / armv7；安装脚本需要 root；1C1G 可运行，安装后可在面板「设置 → 面板 → 内存档位」切换低内存档；Docker + Docker Compose 可选。

### 方式一：GitHub Releases（推荐）

一键安装（下载到临时文件再执行，宝塔 / 1Panel 同款）：

```bash
curl -fsSL https://github.com/Asunano/saopanel/releases/latest/download/install.sh -o /tmp/install.sh && sudo bash /tmp/install.sh
```

安装器与面板更新默认使用镜像源模式 `auto`：先直连 GitHub，超时/不响应/失败后依次切换官方镜像 `https://mirror-axis.drxian.qzz.io/`、`https://v4.gh-proxy.org/`（均按 HubProxy 风格拼接完整 GitHub URL，安装器仍用内置 Ed25519 公钥验签，镜像无法篡改发布物）。可在后台「设置 → 更新 → 镜像源」选择 `auto` / `direct` / `mirror`，安装时对应 `--mirror-mode auto|direct|mirror` 或 `SAOPANEL_MIRROR_MODE`；`direct` 只直连，`mirror` 只用镜像，非 GitHub 的自定义 `--base-url` 始终原样使用。手工从镜像下载脚本也可：

```bash
curl -fsSL https://mirror-axis.drxian.qzz.io/https://github.com/Asunano/saopanel/releases/latest/download/install.sh -o /tmp/install.sh && sudo bash /tmp/install.sh
```

自定义镜像根时仍可用 `--base-url`：

```bash
curl -fsSL https://mirror-axis.drxian.qzz.io/https://github.com/Asunano/saopanel/releases/latest/download/install.sh -o /tmp/install.sh && sudo bash /tmp/install.sh --base-url https://mirror-axis.drxian.qzz.io/https://github.com/Asunano/saopanel/releases/latest/download
```

安装默认使用标准内存档；1C1G 请在安装后到面板「设置 → 面板 → 内存档位」切换低内存档，保存后重启面板生效（节点 agent 自动重连应用）。`--port 8888` 指定端口，`--verbose` 显示每条命令。安装/更新完成后的登录摘要会优先探测公网 IPv4（NAT/云服务器不再显示内网或本地地址）；探测失败或需要指定域名/IP 时用 `--public-ip <ip|host>` 或 `SAOPANEL_PUBLIC_IP=...`，`saopanel url --host <ip>` 也可覆盖。安装成功后会清屏并显示摘要；`--no-clear` 保留完整安装日志。最短的管道形式：

```bash
curl -fsSL https://github.com/Asunano/saopanel/releases/latest/download/install.sh | sudo bash
```

要额外校验安装脚本本身：

```bash
curl -fsSL https://github.com/Asunano/saopanel/releases/latest/download/install.sh -o /tmp/install.sh
curl -fsSL https://github.com/Asunano/saopanel/releases/latest/download/install.sh.sha256 -o /tmp/install.sh.sha256
(cd /tmp && sha256sum -c install.sh.sha256)
sudo bash /tmp/install.sh
```

发布版 `install.sh` 默认以 `auto` 镜像模式从 GitHub Release（失败后官方镜像）下载，并内置下载根地址与 Ed25519 公钥 `eL9kj8Njr1dy+vES2Cxem0o+7+6BfrzKDhmp2t3BU6Q=`；签名缺失、签名损坏、公钥不匹配或哈希不符都会在落盘前中止。指定固定镜像或自建镜像根用 `--base-url`，切换策略用 `--mirror-mode`。

安装完成后脚本会打印面板地址（随机端口）和一次性入口路径；没有默认密码，首次访问设置管理员账号。

两步验证默认不强制，可在「设置 → 账户安全」为账号开启；公网部署建议开启。面板右上角版本号是更新入口：可检查签名发布源、点击「立即更新」由本机 root updater 执行，或在「设置 → 更新」开启自动检查/自动安装；同一页的「镜像源」（`panel.yaml` 的 `mirror.mode`，默认 `auto`）控制更新检查、root updater 与 `sp update` 的下载来源；后台检查到新版本会弹窗提示。

### 方式二：自建静态镜像

安装器只依赖一个稳定的 HTTPS 目录。生成签名镜像并上传到任意静态站点后，执行：

```bash
# 生成 dist/mirror/ 并上传到 https://<host>/saopanel/；公钥必须从独立可信渠道固定。
# RELEASE_BASE_URL 会烘焙进 install.sh，装包时不必再传 SAOPANEL_BASE_URL。
BASE=https://<host>/saopanel
RELEASE_BASE_URL="$BASE" \
SAOPANEL_RELEASE_SIGNING_KEY=/secure/release-signing-key.pem \
make mirror VERSION=0.1.8
curl -fsSLO "$BASE/install.sh"
curl -fsSLO "$BASE/install.sh.sha256"
sha256sum -c install.sh.sha256
sudo bash install.sh --pubkey '<base64 Ed25519 公钥>'
```

### 方式三：Docker Compose

```bash
git clone https://github.com/Asunano/saopanel.git
cd saopanel
docker compose -f deploy/docker-compose.yml up -d
```

compose 默认从本仓库构建，镜像标签可用 `SAOPANEL_TAG` 覆盖；只有该标签被推送到 GHCR 后，才能直接拉取 `ghcr.io/asunano/saopanel:<tag>`。容器同时运行控制面和节点 agent（回环连接），不挂载 `docker.sock`，不使用特权模式。容器内没有 systemd；需要管理宿主机时，请在宿主机安装 agent，具体方式见 [`deploy/README.md`](deploy/README.md)。

### 方式四：手动二进制

```bash
make build
sudo install -m 0755 bin/saopanel /usr/local/bin/saopanel
sudo install -m 0755 bin/saopanel-agent /usr/local/bin/saopanel-agent
```

再按 [`deploy/systemd/README.md`](deploy/systemd/README.md) 安装 systemd unit。手动安装时请自行创建配置目录、数据目录和服务用户。

### 安装后管理：sp

安装器会把管理命令 `sp` 装到 `/usr/local/bin/sp`（相当于宝塔的 `bt`）：

```bash
sp                      # 状态；在终端里打开菜单
sp status               # 服务、健康与访问地址
sp start|stop|restart
sp logs -f              # journalctl -u saopanel -f
sp update               # 沿用当前配置升级到最新 GitHub Release
sp uninstall            # 保留数据；sp uninstall --purge 连数据一起删
sp doctor               # 路径与健康检查
```

升级/卸载仍然由同一个签名安装器执行；`sp` 只是入口，不另写一套逻辑。`sp update` 与 root updater 会读取后台「设置 → 更新 → 镜像源」写入的 `mirror.mode`（缺省 `auto`），下载安装器与发布包时按该模式在 GitHub 与两个官方镜像间回退；手工传入 `--mirror-mode` 可覆盖。

### 升级与卸载（不用 sp 时）

重复执行安装器是幂等升级。以下命令在仓库根目录执行：

```bash
# 在线升级：重新下载 install.sh（它自带下载根地址和公钥）再执行
curl -fsSL https://github.com/Asunano/saopanel/releases/latest/download/install.sh -o /tmp/install.sh && sudo bash /tmp/install.sh --upgrade

# 卸载：保留数据、配置和站点
sudo bash deploy/install.sh --uninstall

# 卸载并删除数据（谨慎）
sudo bash deploy/install.sh --uninstall --purge
```

离线升级时把 `--base-url` 换成 `--offline <发布目录>`。降级默认被拒绝；需要时显式使用 `--allow-downgrade` 或 `--force-downgrade`。

> **v0.7.0 公钥轮换**：本版起发布签名为 `eL9kj8Njr1dy+vES2Cxem0o+7+6BfrzKDhmp2t3BU6Q=`。从旧版升级的现有安装，请重新运行新版 `install.sh`（会自动更新 `panel.yaml` 的 `update.pubkey`），或手动把 `update.pubkey` 改为该值；否则更新检查会拒绝 v0.7.0 的签名元数据。

## 配置与数据目录

配置文件默认是 `/opt/saopanel/etc/panel.yaml`（权限 `0600`）。优先级为：默认值 < 命令行参数 < 配置文件 < 环境变量。未知配置键会在启动时直接报错，避免拼写错误被静默忽略。

常用环境变量：`SAOPANEL_ROOT`、`SAOPANEL_LISTEN`、`SAOPANEL_LOG_LEVEL`、`SAOPANEL_ENTRANCE_PATH`、`SAOPANEL_ENTRANCE_TTL`、`SAOPANEL_PANEL_ID`、`SAOPANEL_PUBLIC_IP`、`SAOPANEL_GOGC`、`SAOPANEL_GOMEMLIMIT`。镜像源配置为 `panel.yaml` 的 `mirror.mode`（`auto` / `direct` / `mirror`，缺省 `auto`），安装器可用 `SAOPANEL_MIRROR_MODE` 覆盖。内存档位由 `panel.yaml` 的 `memory_profile`（`standard` / `tiny`，缺省 `standard`）控制，可在面板设置中修改；`SAOPANEL_GOGC` / `SAOPANEL_GOMEMLIMIT` 仅作为显式运行时覆盖，systemd 单元默认不写入它们。

`SAOPANEL_PANEL_ID`（对应 `panel.id`）是面板在节点单写 lease 中的身份，必须跨重启稳定；留空时使用主机名。容器每次重建会换主机名，写入共享节点时应显式设置。

整个安装只有一棵树 `/opt/saopanel`（可用 `--root` 替换）。树外只留三处指针：`/etc/systemd/system/saopanel-*.service`、接管宿主 Nginx 时的 `/etc/nginx/conf.d/saopanel.conf`，以及 `/run/saopanel` 的 socket。`saopanel paths` 会打印路径表，`saopanel paths --check` 核对属主与模式。

| 路径 | 内容 |
|---|---|
| `/opt/saopanel/etc/` | `panel.yaml` 面板配置；`agent/` 节点配置、token 与 node id（root-only） |
| `/opt/saopanel/state/` | SQLite、节点 token、AI 主密钥、DSN、站点配置、证书、快照、回收站 |
| `/opt/saopanel/apps/<id>/`、`data/<id>/` | 版本化程序包与可变数据；卸载应用不删除数据 |
| `/opt/saopanel/www/<site>/`、`log/` | 站点文件根目录、站点日志与托管应用日志 |

## 快速开始

1. 安装面板，打开脚本打印的 `http://<ip>:<port>/<随机路径>`，创建管理员账号。
2. 打开 **应用商店**，安装 Nginx、PHP、MariaDB/PostgreSQL 和 Redis；网站和数据库页面分别依赖 `web-server` 与数据库能力（安装由节点 agent 执行）。
3. 打开 **网站**，创建静态站、PHP 站或反向代理站。
4. 打开 **数据库**，从已安装的服务器建库、建用户；需要时把站点绑定到数据库。
5. 修改站点配置并观察 diff；保存走六步协议，失败会保留 `nginx -t` 原文并自动回滚。
6. 在版本历史恢复旧配置，或把删除的站点从回收站恢复；忘记入口地址时执行 `saopanel url`。
7. 可选：打开 **AI 助手**，填入自己的 Key，问“这个站点为什么 502”；读取类工具自动执行，AI 写操作会弹审批。

## 从源码构建

### 依赖

Go 1.23+；Node.js 22+ 与 pnpm（只在前端改动时需要）；Linux / macOS 用于本地构建，Windows 可交叉编译（`CGO_ENABLED=0`）。

### 构建与运行

```bash
make build        # 构建控制面与 agent；web/dist 已提交，无需 Node
make build-dev    # 同上，但带 dev 构建标签：-dev 只在 dev 构建里存在
make web          # 修改前端后重新构建并嵌入
mkdir -p /tmp/spdev/data
./bin/saopanel -dev -listen 127.0.0.1:8121 -data /tmp/spdev/data   # 需先 make build-dev
```

前端开发：

```bash
cd web && pnpm install && pnpm dev
```

Vite 开发服务器会把 `/api` 代理到 `127.0.0.1:8080`；控制面用 `-dev` 启动时可以跳过登录。

## 目录结构

```text
install.sh             一键引导脚本：构建或获取发布包后调用 deploy/install.sh
cmd/saopanel/          控制面入口（serve / restore / backup / paths / module / healthcheck / url）
cmd/agent/             节点入口
internal/api/          HTTP/SSE 路由与中间件
internal/modules/      8 个面板模块（能力、工具、权限、校验）
internal/panelnav/     16 个页面的静态目录（路由、侧栏、分组、顺序）
internal/core/         注册表、路径策略、安全网、运行时、存储、supervisor
internal/site/         站点模型、模板、版本、回收站、Nginx 适配
internal/agentcore/    agent 侧工具与文件操作
internal/jobs/         agent 侧 job 状态机、子进程隔离、应用安装（panel 已无队列）
web/src/               Vue 应用（api / views / components / composables / types）
web/dist/              构建产物，嵌入 Go 二进制
deploy/                install.sh、Dockerfile、Compose、systemd unit
docs/plan/             产品、架构、网站、AI、安装等设计文档
docs/design/           里程碑设计文档
```

模块扩展入口是 `internal/modules/<name>/`：一个模块通常包含 `module.go`、`tools.go` 和对应的 handler/service 文件。页面入口是 `internal/panelnav/default.go`，加一行就是一个菜单项；模块之间不互相 import，共享能力下沉到 `internal/core`。

## 设计原则

1. **AI 可关**：关掉 AI，其余功能完整可用；AI 模块关闭时不注册工具，也不占常驻资源。
2. **没有 shell**：工具只传 `argv`，永不 `sh -c`。
3. **直接接管优先**：面板自建或托管的资源默认全生命周期管理；只读只用于外部、无凭据或明确只读的资源。
4. **默认拒绝**：工具、命令、资源、出站连接都使用白名单；不在白名单里的操作不能执行。
5. **写操作可回滚**：人类确认或 AI 审批、快照、校验、回滚、审计是一条完整链路。
6. **数据先于运行时**：卸载软件不删数据；站点配置、证书、备份、站点代码与运行时分离。
7. **模块不互相 import**：边界用 lint 和脚本守住，避免“一个大文件 + 隐式依赖”。
8. **低内存优先**：常驻进程少、重任务出子进程、资源上限交给 cgroup。

## 文档

| 文档 | 内容 |
|---|---|
| [`docs/plan/00-总体计划书.md`](docs/plan/00-总体计划书.md) | 定位、技术基线、架构决策 |
| [`docs/plan/01-架构详设.md`](docs/plan/01-架构详设.md) | 进程与内存、模块契约、多节点、应用商店、安全 |
| [`docs/plan/02-网站管理模块.md`](docs/plan/02-网站管理模块.md) | 站点模型、Nginx 接管、六步协议、SSL、备份 |
| [`docs/plan/03-AI管理模块.md`](docs/plan/03-AI管理模块.md) | 编排、工具体系、安全网、记忆、技能、观测 |
| [`docs/plan/06-安装与部署.md`](docs/plan/06-安装与部署.md) | 目录约定、install.sh、Docker、systemd、升级回滚 |
| [`docs/plan/10-完成状态矩阵.md`](docs/plan/10-完成状态矩阵.md) | 当前完成度、已验证/未验证边界 |
| [`docs/plan/11-开发入口与代码地图.md`](docs/plan/11-开发入口与代码地图.md) | 常见改动入口、代码地图、验证命令 |
| [`docs/plan/12-面板与Agent职责重构计划.md`](docs/plan/12-面板与Agent职责重构计划.md) | agent 拥有节点领域、panel 收缩为 BFF/UI 的分阶段计划 |
| [`deploy/README.md`](deploy/README.md) | 安装器、发布包、签名与验签 |
| [`web/README.md`](web/README.md) | 前端结构、构建与 lint 规则 |

## 许可

saopanel 采用 **AGPL-3.0 + 商业授权** 模式，应用包单独授权。完整许可证文本见根目录 [`LICENSE`](LICENSE)（AGPL-3.0 标准文本，版权行 `Copyright (C) 2026 SAOP`）。商业授权请联系项目维护者。

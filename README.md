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
- **风险分级**：`read` 自动放行，`write` 需要审批，`destructive` 需要审批并输入目标名。
- **写前三道闸**：白名单检查 → 人工审批 → 写前快照；写后校验，失败自动回滚。
- **工具清单反映真实能力**：没装 Nginx 时，`site.*` 工具根本不会出现在清单里，AI 不会“幻想”自己能建站。
- **两层记忆**：会话历史 + 项目文档；跨对话保留上下文，而不是每次从零开始。
- **场景化技能**：诊断、性能、安全、部署、备份等场景包，本质是系统提示 + 工具白名单 + 检查清单。
- **可选的 MCP 出口**：把面板工具暴露给外部 AI 客户端，同时保留同一套审批与审计。

关闭 AI 模块后，不注册工具、不建协程、不占缓冲区；RSS 与“没有这个模块”一致。

### 3. 应用商店：装软件，不绑数据

Nginx、PHP-FPM、MySQL、Redis 等运行时由应用商店安装，面板本身不预装、不 bundle。

- **manifest 驱动**：安装、卸载、启停、状态、版本回滚都由应用包描述。
- **能力登记**：`nginx` 提供 `web-server` 能力，站点模块声明依赖；没有安装时站点页给出明确空态，而不是假装可用。
- **数据与程序分离**：程序在 `/opt/saopanel/apps/<id>/`（版本化、不可变），应用的可变数据在 `/opt/saopanel/data/<id>/`，站点配置在 `/opt/saopanel/state/site-conf/`。
- **卸载不删数据**：卸载 Nginx 最多让站点暂时不可访问；重装后站点列表、配置、证书、日志、备份原样恢复。
- **应用清单位于独立仓库**：[saopanel-apps](https://github.com/Asunano/saopanel-apps) 维护可安装应用与模板。

### 4. 十四个模块，一套导航

菜单、标题、图标、分组和顺序全部由后端模块注册表投影，前端不硬编码。

| 分组 | 模块 |
|---|---|
| 概览 | 首页、监控 |
| 站点 | 网站、应用商店、数据库、容器 |
| 运维 | 文件、日志、计划任务 |
| 智能 | AI 助手 |
| 系统 | 终端、系统、设置 |
| 安全 | 安全 |

模块是编译集成的：随二进制发布，按需惰性启动，可单独隐藏。每个模块可以注册自己的菜单、路由、工具、权限和校验器。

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
- **写操作审批**：`write` / `destructive` 工具必须审批；审批前先做白名单检查，避免“批了也做不了”。
- **快照与回滚**：写前快照、写后校验、失败恢复；审计记录 `request_id`、`argv`、diff 摘要和审批人。
- **入口门禁**：首次访问使用随机路径；登录后下发限时门禁 Cookie；未通过门禁时根路径返回 404。它是反扫描层，不是认证的替代品。
- **无外部资源**：前端不加载 CDN、web font、分析脚本；CSP 默认 `default-src 'self'`。

### 8. 移动端可用的界面

- Go 二进制内嵌前端资源，发布不需要额外的静态文件服务。
- Vue 3 + Vite + TypeScript + Arco Design Vue 原版默认主题，不覆盖组件样式。
- 页面只使用受控的 UI 包装层和三套页面模板，避免每个模块长成不同的后台。
- 手机宽度下侧栏变抽屉，事实块折叠为单列；目标是“在手机上完成一次建站和一次回滚”。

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

### 方式一：一行命令安装（推荐，需要 HTTPS 镜像）

和常见面板一样，安装器只依赖一个稳定的 HTTPS 目录。把 `make mirror` 生成的 `dist/mirror/` 上传到任意静态站点后，执行：

```bash
BASE=https://<host>/saopanel;if [ -f /usr/bin/curl ];then curl -fsSLO "$BASE/install.sh";else wget -O install.sh "$BASE/install.sh";fi;sudo SAOPANEL_BASE_URL="$BASE" bash install.sh --tiny
```

镜像目录结构：

```text
install.sh
stable/latest.txt
stable/saopanel_<version>_linux_<arch>.tar.gz
stable/SHA256SUMS
```

生成方式：

```bash
make mirror VERSION=0.1.0
# 然后上传 dist/mirror/ 到 https://<host>/saopanel/
```

仓库目前是私有的，`get.saopanel.com` 也没有上线，所以 `<host>` 必须换成你自己的可访问地址；没有这个地址时，使用下面的仓库内安装或离线包安装。

### 方式二：仓库内一键安装

在仓库根目录执行：

```bash
git clone https://github.com/Asunano/saopanel.git
cd saopanel
sudo bash install.sh --tiny
```

`install.sh` 会检查 `dist/` 里有没有当前架构的发布包；没有就用 `make release` 构建，然后调用 `deploy/install.sh --offline` 完成安装。构建需要 Go 1.23+，前端 `web/dist` 已提交，不需要 Node。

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

首次安装会随机选择 `20000–31999` 的端口和 10 位入口路径，并写入 `/etc/saopanel/config.yaml`；重复安装/升级不会重新随机，也不会重置密码。

### 方式三：Docker Compose

容器默认**同时运行控制面和节点 agent**（同一容器、回环连接），开箱即有节点；容器里没有 systemd，应用的启停与站点配置仍需宿主机 agent（见备注）：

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
# 升级：先构建新版本离线包，再用同一条安装命令覆盖
make release VERSION=<new-version>
sudo bash deploy/install.sh --upgrade \
  --offline dist/saopanel_<new-version>_linux_<arch>.tar.gz --tiny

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
2. 打开 **应用商店**，安装 Nginx。站点模块依赖 `web-server` 能力，Nginx 未安装时不会显示可建站状态。
3. 打开 **网站**，创建一个静态站、PHP 站或反向代理站。
4. 修改配置并观察 diff；保存时走六步协议，失败会保留 `nginx -t` 原文并自动回滚。
5. 在版本历史中恢复旧配置（只恢复配置字节，不改站点行字段），或把删除的站点从回收站恢复。
6. 可选：打开 **AI 助手**，填入自己的 Key，问“这个站点为什么 502”；读取类工具自动执行，写操作会弹审批。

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

# 生成发布包
make release VERSION=v0.1.0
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
internal/modules/      14 个模块（菜单、路由、工具、权限、校验）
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
3. **默认拒绝**：工具、命令、资源、出站连接都使用白名单；不在白名单里的操作不能执行。
4. **写操作可回滚**：审批、快照、校验、回滚、审计是一条完整链路，不是单个功能自己实现。
5. **数据先于运行时**：卸载软件不删数据；站点配置、证书、备份、站点代码与运行时分离。
6. **模块不互相 import**：边界用 lint 和脚本守住，避免“一个大文件 + 隐式依赖”。
7. **低内存优先**：常驻进程少、重任务出子进程、资源上限交给 cgroup。

## 路线图

| 阶段 | 目标 |
|---|---|
| **v1.0** | WebUI + 基础建站（静态/PHP/反代）+ SSL + 回滚 + 可选 AI 助手 |
| **v1.x** | 数据库、容器、应用商店 v1、安全中心、2FA、面板 HTTPS、日志切割 |
| **后续** | 多节点批量运维、站点克隆/迁移、子账号 RBAC、云存储备份 |

明确的非目标（v1）：

- 邮箱服务、FTP、WAF、防篡改
- Windows 与无 systemd 发行版
- 多租户与细粒度 RBAC
- 一键整机迁移
- 预装 Nginx / PHP / MySQL / Redis

## 文档

| 文档 | 内容 |
|---|---|
| [`docs/plan/00-总体计划书.md`](docs/plan/00-总体计划书.md) | 定位、技术基线、路线、决策记录 |
| [`docs/plan/01-架构详设.md`](docs/plan/01-架构详设.md) | 进程与内存、模块契约、多节点、应用商店、安全、测试 |
| [`docs/plan/02-网站管理模块.md`](docs/plan/02-网站管理模块.md) | 站点模型、Nginx 接管、六步协议、SSL、备份 |
| [`docs/plan/03-AI管理模块.md`](docs/plan/03-AI管理模块.md) | 编排、工具体系、安全网、记忆、技能、观测 |
| [`docs/plan/06-安装与部署.md`](docs/plan/06-安装与部署.md) | 目录约定、install.sh、Docker、systemd、升级回滚 |
| [`deploy/README.md`](deploy/README.md) | 三种安装方式与发布包 |
| [`web/README.md`](web/README.md) | 前端结构、构建与 lint 规则 |

## 许可

saopanel 采用 **AGPL-3.0 + 商业授权** 模式；应用包单独授权。

---

> 本文描述 saopanel 的产品方向与目标形态，不代替实现进度说明。具体实现状态、验收记录与未验项以仓库代码、`docs/design/` 和 `docs/evidence/` 为准。

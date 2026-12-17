# deploy

三种装法（06 §1）都从这里出发，共用同一份二进制与同一套目录约定。目录布局的唯一事实源是
`docs/design/path-model.md`：面板的全部内容都在一个根 `/opt/saopanel` 里。

> 根目录的 `../install.sh` 是引导脚本：从源码构建或下载发布包后，调用本目录的 `install.sh`。本目录的 `install.sh` 是实际安装器，也随每个发布包分发。

> `SAOPANEL_RELEASE_SIGNING_KEY=/secure/release-signing-key.pem make mirror VERSION=0.1.0`
> 会生成 `dist/mirror/`：根目录放本目录的 `install.sh`，`stable/` 放包、`SHA256SUMS`、`latest.txt`、对应的 Ed25519 签名、`release-pubkey.txt` 和 `release-manifest.json`。把这个目录上传到 HTTPS 静态站点，即可使用 README 里的一行安装命令。

| 方式 | 入口 | 适用 |
|---|---|---|
| 一键脚本 | `install.sh` | 单机 VPS / NAS，有 systemd |
| 容器 | `Dockerfile` + `docker-compose.yml` | 已有 Docker，想隔离：默认**面板 + agent 同容器**（`SAOPANEL_AGENT=off` 可退回纯控制面） |
| 手动 | `systemd/*.service` + `config.example.yaml` | 离线、特殊发行版 |

## 目录布局

一个根，根外只有三个指针（`docs/design/path-model.md` §1、§2、§5）：

```text
/opt/saopanel/                       root:root 0755，.layout = 1
├── bin/                             saopanel, saopanel-agent
├── etc/                             panel.yaml；agent/（root:root 0700）；nginx/saopanel.conf
├── share/manifests/                 应用清单（只读事实源）
├── units/                           unit 真身
├── apps/<id>/<version>-<build>/     程序包（不可变，current 是唯一指针）
├── data/<id>/                       应用可变数据（卸载保留）
├── state/                           saopanel:saopanel 0750：db、node.token、ai/、secrets/、
│                                    site-conf/、site-trash/、certs/、acme/、backups/、
│                                    snapshots/、work/
├── www/<site>/                      站点源码（root:root 0755，站点子目录归 www-php）
└── log/{sites,apps}/                saopanel:saopanel 0750

/etc/systemd/system/saopanel-*.service   -> /opt/saopanel/units/*.service
/etc/nginx/conf.d/saopanel.conf          -> /opt/saopanel/etc/nginx/saopanel.conf
/run/saopanel/                           socket，tmpfs
```

- **旧布局不迁移**：`/var/lib/saopanel` 或 `/www` 存在、而 `/opt/saopanel` 不存在时，`install.sh`
  拒绝安装，提示备份后删除旧目录再重装（0.x 不做迁移）。`--force-clean` 只是跳过这条检查：
  它把新根装在旁边，既不迁移也不删除旧数据。
- 根可以用 `--root` / `SAOPANEL_ROOT` 覆盖（测试、容器、异机部署都靠它）。
- 面板账号 `saopanel`、站点账号 `www-php` 在卸载时都保留：站点文件属于后者，重建账号会换 UID。
- 本产品不通过发行版包管理器分发，布局自成一套（`path-model.md` §1 说明了为什么偏离
  FHS 的 `/var/opt`）。

## Docker 引擎数据（P11）

Docker 的镜像层、容器、命名卷和容器日志是**全局**数据，不属于某个 Compose 项目。
P11 把 daemon 的 `data-root` 统一到安装根下，面板托管的 Docker 数据因此和面板状态在
同一棵树里；用户自己的 Compose 文件、绝对 bind、`www/` 和 `data/` 不被搬动。

```text
/opt/saopanel/docker/
├── data/                 dockerd data-root（root:root 0700）
├── compose/<project>/    面板创建的 Compose 项目（0700）
├── binds/<container>/    单容器默认 bind 根（0755）
└── backups/compose/      Compose 文件备份（0700）
```

`/opt/saopanel/docker` 本身是 `0711`（可穿越、不可列目录）：容器里的非 root 用户要能
穿过它到达 `binds/` 下的挂载点，但站点账号不能枚举项目名。

### 安装器做什么

`install.sh` 每次都创建上面的目录（`--dry-run` 也会打印权限），然后按情况处理
`/etc/docker/daemon.json`：

| 主机状态 | 行为 |
|---|---|
| 没有 Docker，且 `daemon.json` 不存在 | 写入 `"data-root": "<root>/docker/data"`，之后首次启动 dockerd 直接建在新根 |
| Docker 已安装，但 `/var/lib/docker` 从未初始化 | 写入 `data-root`，没有数据要搬 |
| 已有 `data-root` = 目标 | 不重写文件，不产生新备份 |
| 已有 `data-root` = 别的路径（含 `-g` 启动的 daemon） | **不覆盖**，警告并要求人工确认 |
| 运行中的 daemon 使用 `/var/lib/docker` 且其中已有数据 | **不切换**，提示先跑迁移 runbook |
| `daemon.json` 不是合法 JSON | **不覆盖**，警告并保留原文件 |

合并规则：只新增或替换 `data-root` 一个键；`registry-mirrors`、`log-driver`、
`log-opts`、`proxies`、`features` 及未知键原样保留。原文件先备份为
`daemon.json.bak.<UTC>`（保留 5 份），合并结果重新解析校验后才原子替换。
合并使用 `python3`，没有时用 `jq`；两者都没有则跳过并提示（安装不会因此失败）。

安装器**不会**启动、重启或停止 dockerd，也**不会**移动 `/var/lib/docker`。
`--no-docker-data-root` 跳过 daemon.json 写入（目录仍创建）；
`--force-docker-data-root` 用于迁移 runbook 已复制完数据之后，或明确知道该 Docker
尚未使用（只有空元数据、没有容器/镜像/卷）时跳过保守检查。

### 独立 helper

```bash
sudo bash deploy/docker-data-root.sh ensure    # 默认：建目录 + 安全合并
sudo bash deploy/docker-data-root.sh check     # 打印 configured/running/expected；未生效时退出 3
sudo bash deploy/docker-data-root.sh layout    # 只建目录
sudo bash deploy/docker-data-root.sh merge --force   # 显式改 data-root（先备份）
```

helper 通过 `install.sh` 的库模式复用同一套函数，因此两个文件必须放在同一目录；
发布包和 `/opt/saopanel/etc/` 都会同时带 `install.sh`、`docker-data-root.sh` 和
`migrate-docker-data-root.sh`。

### 迁移 runbook（仅维护窗口）

```bash
sudo bash deploy/migrate-docker-data-root.sh            # 只打印计划并检查磁盘
sudo bash deploy/migrate-docker-data-root.sh --execute  # 停 panel/agent/容器/dockerd → rsync → 写配置 → 启动验证
```

前置条件与行为：

- 源 `--source`（默认 `/var/lib/docker`）存在；目标必须为空（`lost+found` 除外）；
- 目标文件系统剩余空间 ≥ 源大小 + 10% + 64 MiB；
- 仅在 `--execute` 且 root 下执行；`rsync`、`docker`、`systemctl`、`python3|jq` 缺一即拒绝；
- 先停 `saopanel-agent`、`saopanel`（只停原本 active 的），再 `docker stop` 全部运行容器，
  最后停 `docker.socket`/`docker`；
- `rsync -aHAX --numeric-ids` 保留硬链接、ACL、xattr（overlay2 需要）；
- 用 helper 备份并合并 `daemon.json`，启动后校验 `DockerRootDir` 及容器/镜像/卷数量与迁移前一致；
- 任一步失败：恢复迁移前的 `daemon.json`，在旧根上重启 Docker，并重启原本 active 的 panel/agent；
  旧 `/var/lib/docker` 只读、从未删除，目标副本保留供检查。

迁移成功后旧目录保留一个验收周期，确认面板容器列表、Compose 列表和
`docker info --format '{{.DockerRootDir}}'` 都正常后再手工删除。Compose 项目文件不变，
但容器需要重新 `docker compose up -d`（或面板的“保存并启动”）刷新 `working_dir` label。

`--uninstall --purge` 会拒绝删除非空、或正被 dockerd 使用的 `<root>/docker/data`：那里
可能是整机 Docker 引擎数据。需要停止 Docker 并人工移走后才能 purge。

## 容器

```bash
docker build -f deploy/Dockerfile -t saopanel:v0.1.0 .
docker compose -f deploy/docker-compose.yml up -d
```

- **一个容器，两个进程**：`deploy/entrypoint.sh` 先起面板，等它写出 `state/node.token`（0600）后
  用回环地址起 agent；任一进程退出，容器退出并由 `restart` 策略把两个一起拉回来。
- 镜像基于 alpine（`ca-certificates` + `tzdata`），root 只在容器内用；没有特权、不挂宿主路径，
  除数据卷外不碰宿主机。
- 卷挂在单根 `/opt/saopanel` 上（不是某一个子目录）：面板的 state 与 agent 的 trees 都在里面，
  换镜像不丢数据。
- `HEALTHCHECK` 调 `saopanel healthcheck`：镜像里没有 curl。
- **容器里没有 systemd**，所以 agent 用 `direct` 后端直接起应用进程（`setsid` 子进程 + pid 文件 +
  `log/apps/<id>.log`）：商店的安装与启停在这个容器里可用。仍然没有的是 `journalctl` 日志源、
  宿主机的 unit（要管本机就把 agent 装成宿主 unit 并设 `SAOPANEL_AGENT=off`）：
  `sudo bash install.sh --agent-only --server ws://<panel-host>:8080/agent`。
  特权容器（挂 `docker.sock`）仍然不提供。
- 入口门禁：二进制的代码默认是 `enabled: true`，路径为空时 fail-closed（除 `/healthz`、`/api/health`
  等白名单外全部 404，启动日志 `gate="on path=unset ..."`），不是"关闭"。`docker-compose.yml`
  显式设 `SAOPANEL_ENTRANCE=off`，所以 `docker compose up` 默认 `"/"` 可直达（等价 `--no-secret`）。
  要开启门禁必须同时设置 `SAOPANEL_ENTRANCE=on` 和 `SAOPANEL_ENTRANCE_PATH=<随机路径>`；
  只设 `on` 不给路径仍是 fail-closed。`SAOPANEL_ENTRANCE_TTL` 调有效期。
- 网络受限时构建：`GOPROXY=https://goproxy.cn,direct docker compose build`。

## 发布包

发布构建默认必须签名；没有签名 key 时只允许显式 `ALLOW_UNSIGNED=1` 的本地测试包。
签名构建和带公钥的客户端验签依赖支持 Ed25519 的 OpenSSL（建议 3.x）；脚本会检测，
不会自动安装。只做 SHA256 的未验签安装不需要 OpenSSL。

### 生成与保存签名 key

```bash
umask 077
mkdir -p "$HOME/.config/saopanel-release"
openssl genpkey -algorithm ED25519 \
  -out "$HOME/.config/saopanel-release/release-signing-key.pem"
chmod 600 "$HOME/.config/saopanel-release/release-signing-key.pem"
openssl pkey -in "$HOME/.config/saopanel-release/release-signing-key.pem" \
  -pubout -out "$HOME/.config/saopanel-release/release-signing-key.pub.pem"
```

- key 是不加密的 PKCS#8 PEM/DER，只放在发布机或密钥系统里；不要提交仓库，不要随镜像上传。
- 私钥至少离线备份两份；丢失后只能发布新的公钥并让客户端手动更换 pin。
- 公钥可从 `dist/release-pubkey.txt` 取得，也可独立推导：

```bash
openssl pkey -pubin -in release-signing-key.pub.pem -outform DER |
  tail -c 32 | openssl base64 -A
```

### 构建签名发布

```bash
SAOPANEL_RELEASE_SIGNING_KEY=/secure/release-signing-key.pem \
  make release VERSION=v0.1.0
# dist/saopanel_v0.1.0_linux_amd64.tar.gz  (arm64 / armv7 同批)
# dist/SHA256SUMS + SHA256SUMS.sig
# dist/latest.txt + latest.txt.sig
# dist/release-manifest.json, release-pubkey.txt
# dist/install.sh + install.sh.sha256
```

也可以把同一份 PKCS#8 key 做 base64 后放进 `SAOPANEL_RELEASE_SIGNING_KEY_B64`。
签名是 base64 的原始 64 字节 Ed25519 签名；`sign-release.sh` 会在写完 `.sig` 前自验，
签名失败、key 类型不符、OpenSSL 不可用都会让 release 失败：

```bash
SAOPANEL_RELEASE_SIGNING_KEY_B64="$(openssl base64 -A -in /secure/release-signing-key.pem)" \
  make release VERSION=v0.1.0
```

未设置 key 时只允许显式生成无签名测试包：

```bash
# 仅本地测试；产物没有 SHA256SUMS.sig / latest.txt.sig
ALLOW_UNSIGNED=1 make release VERSION=0.1.0-dev
```

仓库根 `install.sh` 的“从源码构建并安装”也是本地开发路径，因此需要由调用方显式设置
`ALLOW_UNSIGNED=1`（README 的源码安装命令已这样写）；生产镜像不要走无签名构建。

`release.sh` 会逐个检查 panel/agent 的 ELF class、ELF machine 和 Go build info
（`GOOS=linux`、`GOARCH`、`CGO_ENABLED=0`，armv7 还要求 `GOARM=7`）。失败即 release
失败。这里只证明产物格式正确，**未在本机执行 arm64/armv7**，不能替代真实设备/qemu smoke。

包内是平铺的二进制 + `install.sh` + `sp` + `docker-data-root.sh` +
`migrate-docker-data-root.sh` + `config.example.yaml` + `systemd/`，`tar xzf` 后直接
`sudo bash install.sh --offline ./saopanel_v0.1.0_linux_amd64.tar.gz`。`--offline` 也接受
一个发布目录（例如 `dist/mirror/stable`），会按当前架构和 `latest.txt` 选包。
带 `--pubkey` 时离线安装同样强制校验 `SHA256SUMS.sig`；目录里若有 `latest.txt`，它的
`.sig` 也必须在解析版本前通过。未提供公钥时仍只校验 SHA256，并明确打印
“未验签（UNSIGNED）”；发布者认证不能被静默跳过。

### 生成镜像

```bash
SAOPANEL_RELEASE_SIGNING_KEY=/secure/release-signing-key.pem \
  make mirror VERSION=v0.1.0
```

`dist/mirror/` 根目录是安装器与 `install.sh.sha256`；`stable/` 保留
`latest.txt`、`latest.txt.sig`、`SHA256SUMS`、`SHA256SUMS.sig`、三架构包、
`release-pubkey.txt` 和 `release-manifest.json`。`mirror.sh` 不会重新生成
`latest.txt`，因此签名字节和发布版本不会漂移。`release-manifest.json` 是运维清单，
不是安装器的信任根；安装器只信任 `latest.txt.sig`、`SHA256SUMS.sig` 和签名覆盖的哈希。

### 客户端验签

公钥必须通过独立可信渠道固定，不能只从同一个 HTTPS 镜像取：

```bash
PUBKEY='<base64 Ed25519 公钥>'
sudo SAOPANEL_BASE_URL="https://<host>/saopanel" \
  SAOPANEL_RELEASE_PUBKEY="$PUBKEY" \
  bash install.sh

# 或显式传参（公钥本身不是秘密；不要在这里传私钥）
sudo SAOPANEL_BASE_URL="https://<host>/saopanel" \
  bash install.sh --pubkey "$PUBKEY"
```

验证顺序是：`latest.txt.sig` → 解析/校验版本 → 下载包和 `SHA256SUMS` →
`SHA256SUMS.sig` → 包 SHA256 → 解包。签名文件缺失、签名损坏、公钥不符或哈希不符
都会在落盘前失败。验签需要目标机有支持 Ed25519 的 `openssl`；设置了公钥但没有
OpenSSL 会直接拒绝安装。`--offline` 目录复用同一顺序，只是文件来自本地目录。

没有 `SAOPANEL_RELEASE_PUBKEY` / `--pubkey` 时，安装器保持旧行为，但会明确打印
“未验签（UNSIGNED）”：HTTPS + SHA256 只能证明传输/字节一致，不能证明发布者身份。
带公钥的 `--offline` 会读取并强制校验签名；不带公钥时仍打印该警告。初始下载的
`install.sh` 本身仍需通过独立 checksum/可信通道固定；发布签名覆盖的是 `latest.txt`、
`SHA256SUMS` 以及由后者校验的包。

### 镜像源与自动回退

GitHub 直连较慢时，安装器、面板更新检查、root updater 与 `sp update` 默认使用 `mirror.mode: auto`
（`panel.yaml` 可在后台「设置 → 更新 → 镜像源」修改，合法值 `auto` / `direct` / `mirror`）：

- `auto`：先直连 `https://github.com/...`，超时、不响应或失败后依次回退到
  `https://mirror-axis.drxian.qzz.io/`、`https://v4.gh-proxy.org/`；
- `direct`：只直连 GitHub；
- `mirror`：只走两个官方镜像。

镜像前缀采用 HubProxy 风格：前缀 + 完整 GitHub URL。安装、升级与验签仍是同一套信任：
`latest.txt` 与其 `.sig`、`SHA256SUMS` 与其 `.sig`、安装包都来自同一个 base，签名文件缺失/损坏
或公钥不符仍直接失败，不会因回退跳过验签。非 GitHub 的 `--base-url` / `update.url`
（自建静态镜像、回环测试地址）不套镜像，始终原样使用。

安装器新增 `--mirror-mode <auto|direct|mirror>` 和 `SAOPANEL_MIRROR_MODE`（默认 `auto`）；
`sp update` 与 root updater 从 `panel.yaml` 的 `mirror.mode` 读取模式并追加 `--mirror-mode`，
手动传入的 `--mirror-mode` 优先。`sp update` 下载 `install.sh` 时也按该模式依次尝试 GitHub 与
镜像，任一来源完整下载且 `install.sh.sha256` 校验通过即成功。更新检查（`internal/update`）
对 `versions.json` 与 `.sig` 各自按模式回退，自定义 `update.url` 非 GitHub 时只直连。

### 升级、降级与数据库备份

安装器把“重复执行”当作升级。升级顺序是：

1. 解析并验签发布元数据，解包后读取包内 `VERSION`；
2. 与已安装版本比较；`<root>/bin/saopanel -version` 优先，取不到时读
   `<root>/VERSION`（安装器写入），再退回 `saopanel-agent -version`；
3. 规则不通过时在改任何文件前退出；
4. 把 `state/saopanel.db` 复制到 `state/backups/saopanel-<ver>-<ts>.db`，保留最新 5 份
   （同版本重跑不迁移，跳过这一步）；
5. 面板只在新二进制启动并通过健康检查后写 `<root>/VERSION`；`--agent-only` 在二进制
   安装后写。

版本比较不依赖 GNU `sort -V`：忽略前导 `v`，先比较数字点分核心，预发布版本低于正式版，
`+build` 元数据不参与排序。降级规则：

| 目标版本 | 默认 | 显式参数 |
|---|---|---|
| 高于已安装 | 允许 | — |
| 等于已安装 | 允许，幂等升级 | — |
| 低于已安装、同 major | 拒绝 `downgrade_blocked` | `--allow-downgrade` |
| 低于已安装、跨 major | 拒绝 `downgrade_blocked` | 仅 `--force-downgrade`，并打印数据不可逆警告 |

跨 major 不会因为 `--allow-downgrade` 放行。`--force-downgrade` 也不会让 schema 回退，
它只是承认“旧二进制可能读不了新数据”；执行前仍应保留独立备份。数据库备份失败会中止
安装，不会带着未备份的数据库继续迁移。有 `sqlite3` 时用 `.backup`；没有时短暂停止面板，
复制 db/WAL/SHM 后再启动。

### 本地校验

```bash
bash tests/release-signature-test.sh
bash tests/installer-downgrade-test.sh
bash tests/docker-data-root-test.sh
# 临时生成 Ed25519 key；覆盖 PEM/DER/B64 key、原始/DER/PEM 公钥、
# 正向签名、篡改文件、坏签名、缺签名、错公钥，以及安装器的真实验签函数。
# 第二个脚本覆盖版本比较、降级门禁、数据库备份保留 5 份、离线验签/UNSIGNED 边界。
# 第三个脚本覆盖 daemon.json 合并/备份/幂等/非法 JSON、Docker 目录权限、
# ensure/check、--purge 保护和迁移 runbook 的 plan/拒绝条件；不需要 root、
# 不改 /etc/docker、不启动 Docker。有 shellcheck 时会额外跑 shellcheck。

bash scripts/verify-release.sh --pubkey "$PUBKEY" \
  dist/latest.txt dist/SHA256SUMS
(cd dist && awk '/saopanel_/ {print}' SHA256SUMS | sha256sum -c -)
```

`verify-release.sh` 只做 detached signature 校验；校验包时还要用**已验签的**
`SHA256SUMS` 做 SHA256。离线环境可把 `latest.txt`、`SHA256SUMS`、`.sig` 和公钥
一起带到目标机；`install.sh --offline` 在提供公钥时会自动做同样的校验。

## systemd 单元

`systemd/*.service` 由 `make units` 从 `install.sh` 的模板生成，`make units-check`（在 `make ci` 里）保证不漂移。
安装器把它们写到 `/opt/saopanel/units/`，`/etc/systemd/system/saopanel-*.service` 只是软链。
穹顶数值（MemoryHigh/Max、TasksMax、LimitNOFILE、CPUQuota）见 `systemd/README.md`。
其中 agent 单元不设内存/TasksMax 上限（root shell 与主机同量级），只保留
CPUQuota/IOWeight/LimitNOFILE；面板单元的上限不变。

## 尚未在真机验证

签名发布链路已做本地自动化测试；尚未使用生产密钥发布、未在真实公网镜像验证，
GitHub Releases 是默认发布源；独立镜像需显式设置 `RELEASE_BASE_URL`。arm64/armv7 只做 ELF/build-info 格式校验，未实跑/
未在本机 qemu smoke。`systemd-cgtop`、1C1G 计时和 **24h soak 仍未完成**；不把
短时测试结果写成 24h 通过。降级门禁和离线验签目前也只有临时目录自动化测试，
未在真实发布镜像、生产 key 或真实 HTTPS 升级路径上验证。详见 `docs/evidence/M0-6.md` §7。

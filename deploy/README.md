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

包内是平铺的二进制 + `install.sh` + `config.example.yaml` + `systemd/`，`tar xzf` 后直接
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
  bash install.sh --tiny

# 或显式传参（公钥本身不是秘密；不要在这里传私钥）
sudo SAOPANEL_BASE_URL="https://<host>/saopanel" \
  bash install.sh --pubkey "$PUBKEY" --tiny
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
# 临时生成 Ed25519 key；覆盖 PEM/DER/B64 key、原始/DER/PEM 公钥、
# 正向签名、篡改文件、坏签名、缺签名、错公钥，以及安装器的真实验签函数。
# 第二个脚本覆盖版本比较、降级门禁、数据库备份保留 5 份、离线验签/UNSIGNED 边界。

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

## 尚未在真机验证

签名发布链路已做本地自动化测试；尚未使用生产密钥发布、未在真实公网镜像验证，
GitHub Releases 是默认发布源；独立镜像需显式设置 `RELEASE_BASE_URL`。arm64/armv7 只做 ELF/build-info 格式校验，未实跑/
未在本机 qemu smoke。`systemd-cgtop`、1C1G 计时和 **24h soak 仍未完成**；不把
短时测试结果写成 24h 通过。降级门禁和离线验签目前也只有临时目录自动化测试，
未在真实发布镜像、生产 key 或真实 HTTPS 升级路径上验证。详见 `docs/evidence/M0-6.md` §7。

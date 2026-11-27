# deploy

三种装法（06 §1）都从这里出发，共用同一份二进制与同一套目录约定。目录布局的唯一事实源是
`docs/design/path-model.md`：面板的全部内容都在一个根 `/opt/saopanel` 里。

> 根目录的 `../install.sh` 是引导脚本：从源码构建或下载发布包后，调用本目录的 `install.sh`。本目录的 `install.sh` 是实际安装器，也随每个发布包分发。

> `make mirror VERSION=0.1.0` 会生成 `dist/mirror/`：根目录放本目录的 `install.sh`，`stable/` 放包、`SHA256SUMS` 和 `latest.txt`。把这个目录上传到 HTTPS 静态站点，即可使用 README 里的一行安装命令。

| 方式 | 入口 | 适用 |
|---|---|---|
| 一键脚本 | `install.sh` | 单机 VPS / NAS，有 systemd |
| 容器 | `Dockerfile` + `docker-compose.yml` | 已有 Docker，想隔离（默认只跑控制面） |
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

## install.sh

```bash
sudo bash install.sh --dry-run            # 打印计划，不落盘
sudo bash install.sh --tiny               # 1C1G 低内存档
sudo bash install.sh --path MySecret1234  # 指定入口；默认随机 10 位
sudo bash install.sh --no-secret          # 关闭入口门禁（内网 / 反代后）
sudo bash install.sh --upgrade            # 同一条命令，幂等
sudo bash install.sh --uninstall          # 删二进制与 unit，数据全留
sudo bash install.sh --uninstall --purge  # 连数据一起删
```

- 12 步流程见 06 §3.3；失败自动回滚到 `*.prev`，回滚前会 `reset-failed` 清掉 StartLimit。
- 只装 `saopanel` + `saopanel-agent`，**不装** nginx / PHP / MySQL / Redis / Docker，不动 SSH、防火墙、crontab。
- 端口与入口：端口随机取 20000–31999（`--port` 优先），入口随机 10 位（`--path` 优先）；
  两者写进 `/opt/saopanel/etc/panel.yaml` 的 `http.port` / `security.entrance.path`，重装沿用，不重新随机。
- 装完打印两条地址（首次入口与门禁后的根路径），并写 `/root/saopanel-url.txt`（0600）。
  入口**不**进 journal：面板访问日志里它是 `/***`。
- 首次访问在入口页创建管理员（`/<path>` 上的服务端登录页，不经过 SPA）；脚本不生成、不打印任何口令或 token。
- 节点 token 由面板生成在 `/opt/saopanel/state/node.token`，安装器复制到
  `/opt/saopanel/etc/agent/token`（0600 root:root，目录 0700 仅 root），值不进 stdout 与 journal。
  agent 的配置是同目录的 `agent.yaml`，面板账号读不到这个目录。
- unit 真身写在 `/opt/saopanel/units/`，`/etc/systemd/system/` 下只放软链（安装、升级、卸载都维护它）。
- 宿主有 nginx 时接管它的 include：真身 `/opt/saopanel/etc/nginx/saopanel.conf`，
  `/etc/nginx/conf.d/saopanel.conf` 是软链；宿主没有这个目录就跳过并说明。

### 入口门禁（一次性，不是前缀）

```
第一次  GET /<path>   → 登录页；命中未通过门禁的 "/" 一律 404
登录后  sp_session + sp_gate，302 → /
之后    GET /         → 面板；所有页面与 API 都在根路径，地址里不再出现 <path>
```

| 情况 | 行为 |
|---|---|
| 未过门禁 | `/` 404，不重定向、不提示 |
| 门禁过期、会话有效 | `/` 302 到 `/<path>?next=…`，补门禁后 302 回原路径（无感） |
| 门禁过期、会话也失效 | 404（和任意未命中路径一致） |
| 退出登录 | 同时清 `sp_session` 与 `sp_gate` |
| 重置入口 | 后台一键；`path_epoch + 1`，旧门禁全部失效，会话保留 |
| `/healthz`、`/agent` | 永不受门禁影响 |
| 门禁 Cookie | `HttpOnly`、`SameSite=Strict`、`Path=/`、HTTPS 下 `Secure`，默认 24h |
| 日志 | 入口段脱敏为 `/***` |

后台「安全 → 入口门禁」可开关、改 `gate_ttl`（1h / 24h / 7d / 30d）、重置入口；
`path` 只读显示，只有「重置」会改它。`saopanel url` 可随时打印两条地址。

## 容器

```bash
docker build -f deploy/Dockerfile -t saopanel:v0.1.0 .
docker compose -f deploy/docker-compose.yml up -d
```

- 多阶段 + `FROM scratch`，镜像 11.8MB（预算 30MB），非 root（65534），只读根 + `cap_drop: ALL`。
- 卷挂在单根 `/opt/saopanel` 上（不是某一个子目录）：只有 `state/` 属于 65534，其余 root 只读。
- `HEALTHCHECK` 调 `/saopanel healthcheck`：scratch 里没有 curl。
- 默认只跑控制面（模式 A）。要管本机，用宿主机 unit，而不是挂 `docker.sock`（模式 C 不提供）。
- 容器里没有 `panel.yaml`，入口门禁默认**关闭**（等价 `--no-secret`）：
  compose 的 `SAOPANEL_ENTRANCE_PATH` 非空即开启，`SAOPANEL_ENTRANCE_TTL` 调有效期。
- 网络受限时构建：`GOPROXY=https://goproxy.cn,direct docker compose build`。

## 发布包

```bash
make release VERSION=v0.1.0
# dist/saopanel_v0.1.0_linux_amd64.tar.gz  (arm64 / armv7 同批)
# dist/SHA256SUMS, dist/install.sh + install.sh.sha256
```

包内是平铺的二进制 + `install.sh` + `config.example.yaml` + `systemd/`，`tar xzf` 后直接
`sudo bash install.sh --offline ./saopanel_v0.1.0_linux_amd64.tar.gz`。

## systemd 单元

`systemd/*.service` 由 `make units` 从 `install.sh` 的模板生成，`make units-check`（在 `make ci` 里）保证不漂移。
安装器把它们写到 `/opt/saopanel/units/`，`/etc/systemd/system/saopanel-*.service` 只是软链。
穹顶数值（MemoryHigh/Max、TasksMax、LimitNOFILE、CPUQuota）见 `systemd/README.md`。

## 尚未在真机验证

`systemd-cgtop` 读数、1C1G 计时、arm64/armv7 实跑、公网 `latest.txt` 与 ed25519 签名——详见
`docs/evidence/M0-6.md` §7，未用沙箱数字替代。

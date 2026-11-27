# deploy

三种装法（06 §1）都从这里出发，共用同一份二进制与同一套目录约定。目录布局的唯一事实源是
`docs/design/path-model.md`：面板的全部内容都在一个根 `/opt/saopanel` 里。

> 根目录的 `../install.sh` 是引导脚本：从源码构建或下载发布包后，调用本目录的 `install.sh`。本目录的 `install.sh` 是实际安装器，也随每个发布包分发。

> `make mirror VERSION=0.1.0` 会生成 `dist/mirror/`：根目录放本目录的 `install.sh`，`stable/` 放包、`SHA256SUMS` 和 `latest.txt`。把这个目录上传到 HTTPS 静态站点，即可使用 README 里的一行安装命令。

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
- 容器里没有 `panel.yaml` 时，入口门禁默认**关闭**（等价 `--no-secret`）：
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

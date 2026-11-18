# deploy

三种装法（06 §1）都从这里出发，共用同一份二进制与同一套目录约定。

| 方式 | 入口 | 适用 |
|---|---|---|
| 一键脚本 | `install.sh` | 单机 VPS / NAS，有 systemd |
| 容器 | `Dockerfile` + `docker-compose.yml` | 已有 Docker，想隔离（默认只跑控制面） |
| 手动 | `systemd/*.service` + `config.example.yaml` | 离线、特殊发行版 |

## install.sh

```bash
sudo bash install.sh --dry-run            # 打印计划，不落盘
sudo bash install.sh --tiny               # 1C1G 低内存档
sudo bash install.sh --upgrade            # 同一条命令，幂等
sudo bash install.sh --uninstall          # 删二进制与 unit，数据全留
sudo bash install.sh --uninstall --purge  # 连数据一起删
```

- 12 步流程见 06 §3.3；失败自动回滚到 `*.prev`，回滚前会 `reset-failed` 清掉 StartLimit。
- 只装 `saopanel` + `saopanel-agent`，**不装** nginx / PHP / MySQL / Redis / Docker，不动 SSH、防火墙、crontab。
- 首次访问走面板自带向导创建管理员；脚本不生成、不打印任何口令或 token。
- 节点 token 从面板数据目录复制到 `/etc/saopanel/agent.token`（0600 root:root），值不进 stdout 与 journal。

## 容器

```bash
docker build -f deploy/Dockerfile -t saopanel:v0.1.0 .
docker compose -f deploy/docker-compose.yml up -d
```

- 多阶段 + `FROM scratch`，镜像 11.8MB（预算 30MB），非 root（65534），只读根 + `cap_drop: ALL`。
- `HEALTHCHECK` 调 `/saopanel healthcheck`：scratch 里没有 curl。
- 默认只跑控制面（模式 A）。要管本机，用宿主机 unit，而不是挂 `docker.sock`（模式 C 不提供）。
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
穹顶数值（MemoryHigh/Max、TasksMax、LimitNOFILE、CPUQuota）见 `systemd/README.md`。

## 尚未在真机验证

`systemd-cgtop` 读数、1C1G 计时、arm64/armv7 实跑、公网 `latest.txt` 与 ed25519 签名——详见
`docs/evidence/M0-6.md` §7，未用沙箱数字替代。

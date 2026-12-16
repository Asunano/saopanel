# P8 实机测试记录

> 2026-12-07。目标机 `23.94.128.9`（Debian 12, x86_64, 2 vCPU / 1.9 GiB RAM）。
> 未在文档中记录 SSH 密码。

## 1. 环境

- 生产 panel/agent 原版本 `0.1.13`，systemd 运行中，panel `127.0.0.1:29872`。
- 测试前备份：
  - `/root/p7p8-backup-20261207-162702/`
  - 旧 binaries、panel.yaml、agent.yaml、saopanel.db
- 未安装 Docker；未替换生产 systemd 服务。
- 测试中一次 agent 配置错误曾短暂创建 `/opt/saopanel/etc/agent/api.token`（原文件不存在）；
  已删除，生产服务仍 active，恢复原状态。未修改生产 DB/binaries/config。

## 2. 新二进制临时实例

当前工作区编译：

```text
saopanel dev (commit none, built unknown, linux/amd64)
saopanel-agent dev
```

临时 root：`/root/p7p8-test`，panel `127.0.0.1:18082`，agent API `127.0.0.1:17443`。

结果：

```text
healthz                       200
/api/modules                  16 pages
/api/jobs                     404
/api/file/roots               404
/api/database/servers         404
/api/v1/files                 200
/api/v1/cron/tasks            200
/api/v1/logs/lifecycle        200
/api/v1/sites                 200
/api/v1/apps                  200
/api/v1/database/servers      200
```

## 3. 生产 DB 副本升级

复制生产 `saopanel.db` 到独立 root，当前 panel 启动：

```text
healthz                       200
migrations max                0047_panel_locks.sql
sp_sites                      0
sp_database_servers           0
sp_cron_tasks                 0
sp_appstore_installed         0
jobs / job_attempts / job_logs 0
nodes                         1
panel_client_keys             1
audit_head                    present
```

说明 P7 的 0044 drop 与 P8 的 0043/0046/0047 能在真实旧库上升级；生产原库未被修改。

## 4. 真实 70 MiB 分片上传

经 panel BFF → agent：

```text
init                          201
chunks 0..8                   200
complete                      200
node file size                73400320
sha256                        7e686cfa1897d5b82c594d0fbb45cb5d8fa907c4f7bb4237ab6dc3b30973866c
expected                      same
```

## 5. 真实 nct tunnel + 70 MiB 上传

额外 agent `real-b`：

```text
POST /api/nodes/enroll        201
nct persisted                 48 bytes, 0600
/agent/tunnel                 connected
/api/nodes/real-b/v1/files    200
```

经 tunnel 再传 70 MiB：

```text
init 201 / chunks 200 / complete 200
sha256                        same
```

证明当前 tunnel、nct、BFF、chunked upload 在本机真实进程上可用，不只是容器/单测。

## 6. 清理

- 停止并删除 `/root/p7p8-test`、`/root/p7p8-upgrade`、临时 70MiB 文件。
- 生产服务保持 active，原版本 `0.1.13` 未替换。
- 保留备份 `/root/p7p8-backup-20261207-162702`。
- 未安装 Docker；未改生产 `/etc/cron.d`、site、数据库。

## 7. 未覆盖

- Docker 镜像/容器实机测试（目标机无 Docker）。
- 真实跨主机 WSS/mTLS、DNS、防火墙。
- 生产 systemd 升级/回滚（只做临时 root）。
- 浏览器 UI 走查。
- 证书签发/轮换/CRL。

## 8. 结论

当前 P7/P8 代码在真实 Debian 主机上可启动、可升级旧 panel DB、可执行 v1、可完成 70 MiB 分片上传，并可通过 nct tunnel 完成同一上传。生产安装升级仍需备份、替换 binaries、重启服务和回滚演练。

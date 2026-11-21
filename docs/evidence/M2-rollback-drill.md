# M2 回滚演练（2026-11-21）

> 口径：这是 M2 发布清单里“升级/回滚演练”那一格的证据。自动回滚与手动退回都
> 跑通了；演练还抓到并修掉了一个 install.sh 的真缺陷（`b2ca677`）。
> 环境是沙箱容器（Debian 12，无 apt nginx、无 sqlite3），不是测试机；编译全部在
> 沙箱宿主完成，测试机零编译。

## 1. 环境

- 容器 `rbdrill`：`saopanel/cdeb12:clean`（Debian 12，systemd，`--privileged`）；
- 面板：`0.3.0-s1`，commit `b2ca677`，包 sha256
  `3ec8d2ba0af3a30dfb5f00174b8297701f0137b0bd92d44dc3e0fc38a7448e4a`，
  `install.sh --offline … --tiny`（端口 29460，tiny 档）；
- 基线：在这台容器上先跑了完整的 `accept-s1.sh`（fails 0，商店 nginx + `blog`
  站点探针 200），再开始本演练。

## 2. 故障注入方式

升级包里的 `saopanel` 二进制换成一个脚本，模拟“新版本起不来”：

```sh
#!/bin/sh
case "$1 $2" in
"entrance ensure") exit 0;;          # 安装器在步骤 7 会调它
esac
case "$1" in
-version) echo "saopanel 0.3.1-broken (drill, not a real build)"; exit 0;;
healthcheck) exit 1;;                # 让 health_wait 判失败
esac
sleep 2
exit 1                               # 作为服务启动后 2 秒退出
```

坏包 `saopanel_0.3.1-broken_linux_amd64.tar.gz`，sha256
`a68b480231ca7bf56be8e7c6869e584c00f078e8a73d62d06406ef8a7e6dcbe6`，与正式包同构
（同布局、同 SHA256SUMS 校验流程）。

## 3. 演练抓到的缺陷（修复前）

第一遍坏升级（修复前的安装器）输出（`bash -x` 轨迹见
`logs/M2-rollback-trace.log`，1119 行）：

```
==> 9/12 start and health check
warning: saopanel did not answer /healthz within 10s
    restoring the previous binary
warning: rollback also failed to become healthy — service left stopped
```

journal 证明回滚本身**成功了**：好二进制已恢复、`saopanel started
version=0.3.0-s1`、agent 已连接——但脚本把正在正常服务的好服务停掉了。

trace 定位（`logs/M2-rollback-trace.log` 第 1020 行起，共 40 处）：

```
+ /usr/local/bin/saopanel healthcheck -addr 127.0.0.1: -quiet -timeout 1s
```

`$PORT` 是空的。根因在步骤 7：`entrance_ensure` 把二进制回显的 `path=`/`port=`
无条件解析回 `PORT`/`ENTRANCE_PATH`；二进制回显缺这两行时 PORT 被清空，之后
health_wait 永远拨空端口，`AGENT_URL` 也成了 `ws://127.0.0.1:/agent`（只是被
“agent cfg exists, keeping it as-is” 挡住没落盘）。

修复（`b2ca677`，deploy: a silent entrance ensure no longer blanks the port）：
解析结果为空时不覆盖已持有的值。正常路径不变——真实二进制总是回显两行。

另记两条**未修**的观察（如实标注，不属于本轮范围）：

1. 升级在步骤 7 之前 `die`（如磁盘满、包损坏）时，坏二进制已落盘、旧进程还在跑，
   回滚不会触发——重启后面板起不来。`.prev` 在，可手动退回。
2. 运行中的二进制不能用 `>` 原地覆写（`Text file busy`）；`install(1)` 会先
   unlink，可以。操作员手册值得写一句。

## 4. 自动回滚（修复后，原文）

`bash /root/rbpkg/install.sh --offline …-broken….tar.gz --tiny`，完整输出见
`logs/M2-rollback-auto.log`：

```
==> 9/12 start and health check
warning: saopanel did not answer /healthz within 10s
    restoring the previous binary
warning: install failed; the previous version is running again

warning: diagnose with: journalctl -u saopanel -n 50 --no-pager
warning: logs may also be under /var/log/saopanel
install-exit=1
```

回滚后状态（命令实测）：

```
saopanel 0.3.0-s1 (commit b2ca677, built 2026-11-21T04:20:21Z, linux/amd64)
active      # saopanel / saopanel-agent / saopanel-nginx 三个单元
healthcheck=0
site=200    # Host: blog.example.com
```

对照实验：同一安装器 + 好包的正常升级 `install-exit=0`、`node : local agent
connected`（`logs/M2-upgrade-good.log`），证明修复没有破坏正常路径。

## 5. 手动退回（原文）

场景：二进制在安装器不在场时被破坏。完整输出见 `logs/M2-rollback-manual.log`：

```
--- 1. stop, corrupt, start -> it cannot come up
stop-exit=0
corrupt-exit=0
activating                      # systemd 在自动重启循环里
healthcheck-while-down-exit=1 (expect non-zero)
--- 2. manual restore from saopanel.prev
install-exit=0
reset-failed-exit=0
restart-exit=0
healthcheck-exit=0
--- 3. the site answers again
probe=200
blog
saopanel 0.3.0-s1 (commit b2ca677, built 2026-11-21T04:20:21Z, linux/amd64)
```

三步命令：

```sh
install -m 0755 /usr/local/bin/saopanel.prev /usr/local/bin/saopanel
systemctl reset-failed saopanel     # 失败重启烧掉了 StartLimitBurst，必须清
systemctl restart saopanel
```

`reset-failed` 不可省：注入阶段 systemd 已把单元打成 failed，不清掉的话
restart 会报 "start request repeated too quickly"。

## 6. 结论

- 自动回滚：**通过**（exit 1、旧版本恢复运行、站点探针 200）；
- 手动退回：**通过**（三命令、退出码全 0、探针 200、正文 `blog`）；
- 演练本身抓到 1 个真缺陷并已修复（`b2ca677`）；
- 本演练用的安装器/包来自 `b2ca677` 树（`make verify-clean` + `make release`），
  **尚未 push、尚未进入正式发布包**。

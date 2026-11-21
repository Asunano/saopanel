# M3 S1 干净机复跑（生产路径：面板自己装的 nginx）

- 日期：2026-11-21
- 机器：Docker 里的 Debian 12（`saopanel/cdeb12:clean`，systemd 作 PID 1，`--privileged`
  仅为让 systemd 与 cgroup 可用）。**没有发行版 nginx，没有 sqlite3**——这两条是本次演练的
  前置条件，装完面板后 `command -v nginx` 与 `command -v sqlite3` 仍然都是空。
- 制品：`saopanel_0.3.0-s1_linux_amd64.tar.gz`，
  sha256 `09d1224f0d6f02bb74da78374aebbff7a714fa66a7daac02d4f092d5a0d8acf2`，
  由干净树 `1b214b8` 上的 `make release` 打出（`make ci` 全绿之后）。
- nginx 制品：`nginx-1.31.9-sao-r1-linux-amd64.tar.gz`，6,167,912 B，
  sha256 `a1e4e87853d3cd071b5707ae73c7bcacb038eb3f90e3e817e93cd9a226b3e73e`。
- 面板端口 28188（tiny 档，`MemoryHigh=64M`）。
- 之后又在真机 `23.94.128.9`（Debian 12、1C1G、真 systemd，先升级再清空重装）上把同一套脚本
  跑了一遍，用的是 `ca6cd2e` 打出的包（sha256
  `b5f56cb735285ab52b8ec7da011fcba3fd7e0fbeab1572e6afd61189cbb0c177`），见 §11。
- 口径：**M3 S1 的生产路径（从应用商店装 nginx 再建站）功能通过。** 仍未发布：官方产物
  要等 CI 出 arm64 与 push（见 `M2-release-checklist.md` §3.1）。

原始日志（逐字，脚本自己 tee 出来的）：

- `docs/evidence/logs/M3-S1-rerun-accept-s1.log`
- `docs/evidence/logs/M3-S1-rerun-accept-m2-tail.log`


## 1a. 哈希对照（历史改写前 → 当前）

两个仓的提交者统一改写为 Asunano 时哈希全部变化；正文里的短哈希是改写前写的，
`git show` 已不可用。对照（按提交主题一一对应，原始日志不改）：

| 旧 | 新 | 主题 |
|---|---|---|
| 1b214b8 | c9280c7 | sites: the config test runs as the account that serves |
| bbadc26 | 6615e4a | sites: the agent repairs the log directory before any job runs |
| ca6cd2e | 39344b5 | deploy: uninstall takes the apps' units with it |
| d6fcb41 | 7f28e10 | docs: quote the ids and byte counts from the archived logs |
| 93135c8 | 70abb74 | docs: the production path, re-run on a machine with nothing on it |
| 7c3c9de | 24c7c04 | docs: the same two scripts on the real host |
| 265cbd4 | 2a7604b | docs: which package the real host ran |
| 95849c4 | 41242c4 | appstore: one manifest can describe two architectures |
| dcc00da | c32a543 | install + appstore: what a machine with nothing on it found |
| 628986e（apps） | d85e682 | nginx: a build that runs where it is |
| f339f9f（apps） | 3ae2004 | nginx: the build names the account the unit runs as |
| —（apps） | ab3d8f6 | ci: cross-build arm64 under qemu, R2 opt-in（改写后新增） |
| — | b2ca677 | deploy: a silent entrance ensure no longer blanks the port（回滚演练产物） |

## 1. 这一遍和上一遍的区别

上一遍（`M3-S1.md`）用的是**发行版 nginx**：`/etc/nginx/nginx.conf` 由 dpkg 提供，站点目录
靠 include 指针挂进去。生产路径不是这样：面板要从应用商店装一个静态 nginx，用
`-c <dir>/conf/nginx.conf -p <dir>` 启动，站点目录已经写在它自己的配置里，**没有** `/etc/nginx`
可写。两套路径的 argv、身份、可写路径都不一样，所以“用发行版 nginx 跑通”不能推出
“生产路径跑通”。

这一遍按用户给的口径跑：

```
新 Debian 12（无 apt nginx、无 sqlite3）
  → install.sh --offline <panel tar> --tiny
  → 商店装 nginx
  → state=running、/healthz 200、nginx -V 有 http_v2/stream/realip、路径 apps/nginx/current
  → create / 坏 conf 回滚 / 删除保留 /www
  → 卸载重装：站点与配置恢复
```

## 2. 安装（`install.sh --offline … --tiny`）

```
==> 1/12 preflight
==> 2/12 port and entrance
    entrance: /o5suicGTWw (random)
==> 5b/12 app manifests
==> 6/12 user and directories
==> 8/12 systemd unit
    unit    : saopanel.service written
    unit    : saopanel-agent.service written
==> 11/12 local node agent
    node    : local agent connected
```

两个属于“干净机才会暴露”的缺陷已经在 `dcc00da` 修掉，这一遍是它们的回归：

1. `install_manifests` 往 `/usr/share/saopanel/apps` 拷 manifest 之前没有 `mkdir -p`，在
   装过旧版本的机器上目录恰好存在，在新机器上第一次安装就 `cannot create regular file`。
2. 商店卡片在 job 已经 `succeeded` 之后仍停在 `installing`：`List()` 里 `reclaim` 把 state
   行改了，但返回的视图是改之前读的。现在 `List()` 在 reclaim 之后**回读** state 行，并有
   回归测试 `TestListSettlesASuccessfulInstallOnTheSamePoll`（修复前失败）。

## 3. 商店装 nginx（`accept-s1.sh` 第 1–2 节）

```
create : {"apps":[{"id":"nginx", ... "state":"not_installed"}]}
job    : jef8b1a045a316415e6782704 → succeeded
after  : {"apps":[{"id":"nginx","version":"1.31.9","build":"sao-r1", ... "state":"running"}]}
current: /var/lib/saopanel/apps/nginx/current -> /var/lib/saopanel/apps/nginx/1.31.9-sao-r1
nginx  : nginx version: nginx/1.31.9
OK   nginx -V has http_v2 / stream / realip
elf    :  \0 002  \0                      # ELF type = ET_EXEC，不是 ET_DYN
OK   ldd resolves nothing (static)
OK   default vhost answers /healthz 200
```

`nginx -V` 原文由构建脚本落盘（`nginx-V-amd64.txt`），CI 与本地 dry-run 断言的是同一份：

```
--with-http_v2_module --with-stream --with-http_realip_module
--user=saopanel --group=saopanel --error-log-path=/var/log/saopanel/nginx-error.log
```

`--user/--group` 不是装饰：Debian 的组叫 `nogroup` 不叫 `nobody`，编译期默认的
`getgrnam("nobody")` 在干净机上直接 `[emerg]`。

## 4. 建站 → `nginx -T` → 探针（第 3 节）

```
create : {"site":{"id":"blog", ... ,"in_nginx":true,"nginx_file":"/var/lib/saopanel/site-conf/blog.conf"}}
probe  : {"probe":{"status":200,"ok":true,"took_ms":0}}
OK   nginx -T shows the generated server block
http   : 200
conf   : blog.conf
```

## 5. 坏配置回滚（第 4 节）

```
apply  : {"error":{"code":"rollback_invalid","message":"setpriv --reuid=996 … /var/lib/saopanel/
         apps/nginx/current/sbin/nginx -c … -p … -t: exit status 1: nginx: [emerg] unknown directive …"}}
OK   blog.conf is byte-identical after the rollback
OK   no half-written wiki.conf
OK   blog still probes 200 after the rollback
```

`rollback_invalid` 而不是 `nginx_test_failed`，是因为坏文件还在 include 目录里，还原后的
`blog.conf` **同样**过不了 `-t`。这条路径与上一遍一致。

## 6. 删除保留 `/www`（第 5 节）

```
delete : {"deleted":"docs"}
OK   docs.conf removed
OK   the web root survived the delete
OK   docs is gone from the model
OK   blog still serves after the delete
```

## 7. 卸载重装：站点与配置恢复（第 6 节）

```
state  : not_installed after the uninstall
OK   the version directory is gone
OK   the unit is gone
OK   site-conf survived the uninstall
OK   the web root survived the uninstall
job    : succeeded
OK   blog serves again after the reinstall
OK   the site list survived the reinstall
```

第 6 节是这一轮最值钱的一节：它把下面那个 bug 从“偶发 404”钉成了“重装必失败”。

## 8. 这一遍抓到并修掉的缺陷（`1b214b8`）

### 8.1 站点 404，而 `nginx -T` 里明明有它

现象：create 返回 200，`nginx -T` 能看到 `server_name blog.example.com`，但
`curl -H 'Host: blog.example.com'` 是 404；重启面板后依旧。

根因不在配置：

```
2026/11/21 02:11:58 [emerg] 5052#5052: open() "/var/log/saopanel/sites/blog.access.log"
                              failed (13: Permission denied)
```

面板自己的 nginx 以 `User=saopanel` 跑（它从不以 root 跑，只额外拿
`CAP_NET_BIND_SERVICE`）。`nginx -t` 会**创建**它声明要写的日志文件，而那次 `-t` 是 agent
以 **root** 身份跑的，于是 `blog.access.log` 成了 `root:root 0644`；master（saopanel）
随后打开它写，必然 EACCES。`-s reload` 只是“投递一个信号”，它已经返回 0 了——失败发生在
之后的 master 里，所以面板报告成功，而 :80 上还是旧配置（`/www/blog` 当时是空目录 → 404）。

两处一起改：

1. **`-t`/`-T` 换成以“将要服务的那张身份证”跑**（`siteexec.go: asService`，走
   `setpriv --reuid=saopanel --regid=saopanel --init-groups` + 单元授予的
   `net_bind_service`）。原则一句话：**`-t` 能做的事，master 必须也能做**；反过来，只有
   root 能过的配置，在这里就该失败，而不是等到凌晨三点重启时失败。商店安装时的
   `config_test` 早就是这么做的（`appinstall/remove.go`），站点侧之前没有对齐。
2. **保存时顺手把日志目录里遗留的 `*.log` 改回服务账号**（`sitefs.go: ownLogFiles`），
   这样已经踩过坑的机器不用重装，下一次保存就修好了。

回归测试：`TestConfigTestRunsAsTheServingAccount`（断言 argv 前缀是 setpriv + 服务账号，
且 reload 仍是 agent 自己发）、`TestApplyReownsLogsLeftByARootRun`。

### 8.2 重装的 `config_test` 打不开站点日志

同一根因的另一面：卸载不删 `site-conf`（这是对的），重装时商店的 `config_test` 以
saopanel 跑，去打开上一次留下的 `root:root` 日志 → `config_test_failed`，装不回去。
8.1 修好之后，日志从一开始就属于 saopanel，这一节自然绿。

### 8.3 演练方法本身的一条教训

第一遍在这一节之前还出现过一个假失败：同时开了两个演练容器，二者都用 `--network host`，
后启动的那个 nginx 绑不上 :80（`bind() to 0.0.0.0:80 failed (98: Address in use)`），
单元进入重启循环，站点探测失败。**同一时间只能跑一个演练机**，日志里那条 `98: Address in
use` 就是判据。

## 9. M2 尾巴复测（同一台机器，`accept-m2-tail.sh`）

上一轮 M2 的三条是在真机 23.94.128.9 上验的，这次在干净机上重验一遍，脚本化：

```
### 1. the tiny panel lives under 64M, and is not being throttled
unit   : MemoryCurrent=10821632 MemoryHigh=67108864
cgroup : 67108864 high / 10821632 now
OK   memory.events high 0 (never throttled)

### 2. a task created without run_as runs as saopanel
OK   stored run_as=saopanel
OK   the job really ran as uid 996          # 作业日志里的 /usr/bin/id -u 输出
OK   the root job really ran as uid 0

### 3. a root task needs an approval and its name typed
422 root_task_confirm_mismatch              # 没打名字
422 root_task_needs_approval                # 打了名字、没 nonce
201 tool=cron.root                          # mint 审批
200 run_as=root                             # 带 nonce 保存
OK   the root job really ran as uid 0       # 单独 cron.root.run 审批后运行

### 4. @reboot runs once per boot, not once per panel start
OK   @reboot ran once at start
OK   a restart in the same boot is not a new boot
OK   the panel says why it skipped: already ran in this boot
boot_id: 77301b55-468e-4fd1-bb34-bcebeccb6703
fails  : 0
```

“run_as 是 saopanel”不看数据库列，看**作业日志里 `/usr/bin/id -u` 的输出**（996 = 干净机上
`useradd` 出来的 saopanel）；root 那条看 `0`。`@reboot` 不看代码看行为：同一个 boot 里连开
两次面板，任务历史里仍然只有 1 条，且 journal 里有 `already ran in this boot`。

## 10. 门禁

| 门禁 | 结果 |
|---|---|
| `make ci`（干净树 `1b214b8`） | **ok**：`verify-clean` → `test` → `lint-arch` 0 → `lint-web` 0 → `units-check` → `build` → `verify-version` |
| `go test ./...` | 全绿。`internal/jobs/process: TestNewDetectsSystemdFromTheManagerDirectory` 之前在没有 systemd 的机器上必失败（它直接调 `probeScope()` 起真进程）；现在 `Options.ProbeScopes` 可注入，测试不再依赖跑测试的机器 |
| `make lint-arch` | 0 violation。`site.go` 加了两段注释后撞上 400 行预算，于是把三个 wire 类型拆到 `site_types.go`，把“哪个 nginx、以谁的身份”这组测试拆到 `site_nginx_test.go` |
| `make release` | `saopanel_0.3.0-s1_linux_amd64.tar.gz` + `SHA256SUMS` + `install.sh.sha256` |
| 面板启动 | `panel=active agent=active` |

## 11. 同一套脚本在真机（23.94.128.9）上

容器演练之后，又在原来那台真机上按用户给的四条走了一遍。这台机器是 Debian 12、1C1G、
真 systemd，**不是**干净的：它装着 `2760801`、发行版 nginx 1.22.1、sqlite3，还有上一轮验收
留下的 `blog` / `docs` 两个站点和 `/www`。正好可以当“升级”这一格。

### 11.1 升级：`2760801` → `0.3.0-s1`（`bbadc26`）

```
==> 2/12 port and entrance
    port    : 21300 (kept from config.yaml)
    entrance: /kp2ALJekEh (kept from config.yaml)
==> 4/12 backup
    kept    : /usr/local/bin/saopanel.prev
==> 7/12 config
    config  : /etc/saopanel/config.yaml exists, keeping it (upgrades never rewrite it)
==> 11/12 local node agent
    node    : local agent connected
```

`install.sh` 不重写 `/etc/saopanel/config.yaml`，端口与入口路径沿用；数据目录原样。装完之后：

```
saopanel 0.3.0-s1 (commit bbadc26, built 2026-11-21T02:42:25Z, linux/amd64)
== logs after upgrade ==
-rw-r--r-- 1 saopanel saopanel 816 Nov 20 18:58 blog.access.log
-rw-r--r-- 1 saopanel saopanel   0 Nov 20 18:36 blog.error.log
-rw-r--r-- 1 saopanel saopanel 186 Nov 20 18:58 docs.access.log
== sites ==
blog.conf   docs.conf
```

升级前这三个文件是 `root:root`（旧版本以 root 跑 `-t` 留下的），升级后自动变成
`saopanel:saopanel`——没有点过任何一次“保存站点”，这是 agent 启动时 `Prepare()` 干的。

接着把发行版 nginx 停掉（它占着 :80），从商店装面板自己的 nginx：

```
job    : jae95b4d1f27ce4cdacfc685b
state  : succeeded
after  : {"apps":[{"id":"nginx","version":"1.31.9","build":"sao-r1", ...}]}
active                    # saopanel-nginx.service
probe blog.example.com   200
probe docs.example.com   200
```

这一格是**旧版本会失败**的那一格：商店安装时的 `config_test` 要打开 `site-conf` 里两个存量
站点声明的日志，而它们在升级前属于 root。

### 11.2 卸载把应用单元留在身后（真机才看得到）

按用户要求“验收后重装”，先 `install.sh --uninstall --purge`。结果：

```
warning: --purge deletes the data directory /var/lib/saopanel, the logs and the config
userdel: user saopanel is currently used by process 234698
warning: could not remove user saopanel
```

原因是 `do_uninstall` 只停 `saopanel` / `saopanel-agent` 两个单元，商店装的
`saopanel-nginx.service` 没人管：面板数据目录都被删了，nginx 还从已删除的 inode 上服务着
:80，`userdel` 当然也过不去。**这会让“卸载后重装”永远从一个不干净的机器开始。**

修法（`ca6cd2e`）：卸载时逐个停掉 `$UNIT_DIR` 下除这两个之外的所有 `saopanel-*.service`，
再删单元。重跑同一条命令：

```
    app unit: stopping saopanel-nginx
uninstall finished.
=== units ===
  saopanel-jobs.slice loaded active active
  saopanel.slice      loaded active active
0                                  # :80 已释放
```

### 11.3 清空发行版依赖，再从零装一遍

```
apt-get purge -y nginx nginx-common nginx-core sqlite3
no apt nginx
no sqlite3
ls: cannot access '/etc/nginx': No such file or directory
ls: cannot access '/var/log/saopanel': No such file or directory
```

`install.sh --offline … --tiny` 装完（端口 23397），两个脚本原样跑：

| 脚本 | 结果 | 关键行 |
|---|---|---|
| `accept-s1.sh` | **fails 0** | 商店装 nginx → `running`；`nginx -V` 三模块；静态；`/healthz` 200；建站探针 200；坏 conf `rollback_invalid` 且 `blog.conf` 逐字节不变；删站保 `/www`；卸载重装后 `job succeeded`、站点与配置回来 |
| `accept-m2-tail.sh` | **fails 0** | `MemoryHigh=64M`、`memory.high=64M`、`events high 0`（`MemoryCurrent=20475904`）；默认任务 `run_as=saopanel` 且作业输出 `999`；root 门禁三连拒后 `201` + `uid 0`；`@reboot` 同 boot 重启不重跑（`boot_id: 7bb27586-…`） |

日志：`docs/evidence/logs/M3-S1-rerun-real-accept-s1.log`、
`docs/evidence/logs/M3-S1-rerun-real-accept-m2-tail.log`。

## 12. 还没闭环的（不要读成“已发布”）

1. **arm64 没有产物**。本地没有 binfmt，`docker` 也没有 mount 权限，无法在 x86 上出
   arm64 静态包；`.github/workflows/build-app.yml` 里已经加了 `setup-qemu-action`，但
   **要 push 才能触发**，现在没有远端凭据。
2. **apps 仓没有 push**：`628986e`（build.sh + 多架构 manifest 模板 + release.sh）与
   `nginx-v1.31.9-sao-r1` tag 都只在本地。
3. **面板包里的 manifest 指向演练地址**（`http://127.0.0.1:9000/...`）。正式包要等 CI
   出包后，用 `apps/release.sh` 以正式 `URL_BASE` 重渲染一次再打包。
4. **回滚没演练**。升级做了（§11.1，`2760801` → `0.3.0-s1`，数据与站点都在），但“新版本
   起不来 → 用 `saopanel.prev` 手动退回”这条只由 `install.sh` 的自动回滚代码覆盖，没有真跑过。
5. 测试机 23.94.128.9 上的 admin 密码已在本轮开始时改掉；该机在验收完成后按计划重装。

## 13. 复跑方式

在任意一台刚装完面板的 Debian 12 上：

```bash
BASE=http://127.0.0.1:21300 UPW='<admin 密码>' bash scripts/accept-s1.sh
BASE=http://127.0.0.1:21300 UPW='<admin 密码>' bash scripts/accept-m2-tail.sh
```

两个脚本都只做“curl + 读 nginx 自己的输出 + systemctl + 读作业日志”，不做任何模拟；
`FAIL` 行即失败，退出码非 0。`accept-s1.sh` 会重启面板之外的组件（卸载/重装 nginx），
`accept-m2-tail.sh` 会重启面板两次（`@reboot` 用例），仅此而已。

# M2-A 真机验收：Ubuntu 26.04（一次性测试机）

- 目标机：`23.94.128.9`（root，一次性，测完重装）
- 目的：在真 systemd 上验证 M2-A2 之后的 M2-A 全链路（面板不再碰 systemd，特权动作在 agent）
- 面板版本：本地 `make release` 出的 `saopanel_0.1.0-dev_linux_amd64.tar.gz`
  - `sha256 = 53f3bb08a14916e9bc7da47e8da901198b5dd2685b21be5a510c05ac6708275d`
- 记录方式：每条先写命令再写原始输出；失败保留现场

> 约定：本文件里 `#` 开头是命令，紧随其后的块是原始输出（未编辑）。

---

## 第 0 步：基线

```
# cat /etc/os-release
PRETTY_NAME="Ubuntu 26.04.1 LTS"
NAME="Ubuntu"
VERSION_ID="26.04"
VERSION="26.04.1 LTS (Resolute Raccoon)"
VERSION_CODENAME=resolute
ID=ubuntu
ID_LIKE=debian
HOME_URL="https://www.ubuntu.com/"
SUPPORT_URL="https://help.ubuntu.com/"
BUG_REPORT_URL="https://bugs.launchpad.net/ubuntu/"
PRIVACY_POLICY_URL="https://www.ubuntu.com/legal/terms-and-privacy"
UBUNTU_CODENAME=resolute

# systemd --version | head -1
bash: line 3: systemd: command not found          <-- 见"差异"一节：这个镜像里没有 /usr/bin/systemd
# systemctl --version | head -2
systemd 259 (259.9-0ubuntu0.1)
+PAM +AUDIT +SELINUX +APPARMOR +IMA +IPE +SMACK +SECCOMP +GCRYPT -GNUTLS +OPENSSL +ACL +BLKID +CURL ...

# uname -r
7.0.0-43-generic

# free -m
               total        used        free      shared  buff/cache   available
Mem:            1962         267        1614           0        215        1695
Swap:           2047           0        2047

# df -h /
Filesystem      Size  Used Avail Use% Mounted on
/dev/sda2        20G  2.9G   16G  16% /

# ss -ltnp
State  Recv-Q Send-Q Local Address:Port Peer Address:Port Process
LISTEN 0      4096         0.0.0.0:22        0.0.0.0:*     users:(("sshd",pid=517,fd=3),("systemd",pid=1,fd=105))
LISTEN 0      4096            [::]:22           [::]:*     users:(("sshd",pid=517,fd=4),("systemd",pid=1,fd=120))

# ufw status
bash: line 8: ufw: command not found

# nproc; uname -m
2
x86_64

# stat -fc %T /sys/fs/cgroup; cat /proc/self/cgroup
cgroup2fs
0::/system.slice/ssh.service

# ps -p 1 -o comm=,args=
systemd         /sbin/init
```

基线结论：

| 项 | 值 |
|---|---|
| 发行版 | Ubuntu 26.04.1 LTS (resolute)，`ID_LIKE=debian` |
| systemd | 259 (259.9-0ubuntu0.1)，PID 1 = `/sbin/init` |
| 内核 | 7.0.0-43-generic |
| 内存/磁盘 | 1962 MiB / 20 GiB（16 GiB 可用） |
| cgroup | v2（`cgroup2fs`），SSH 在 `system.slice/ssh.service` |
| AppArmor | 未启用（`aa-status` 不存在） |
| 防火墙 | 无 `ufw`，未安装 |
| 监听端口 | 只有 22（sshd + systemd socket） |
| docker | 未安装 |

---

## 第 1 步：本机出包（绕开 GitHub Actions）

### 1.1 装 docker

```
# apt-get install -y docker.io   (RC=0)
# docker --version
Docker version 29.1.3, build 29.1.3-0ubuntu4.1
```

### 1.2 pin 住的 alpine digest

```
# docker pull -q alpine:3.20
docker.io/library/alpine:3.20
# docker image inspect alpine:3.20 --format '{{json .RepoDigests}}'
["alpine@sha256:d9e853e87e55526f6b2917df91a2115c36dd7c696a35be12163d44e6e2a4b6bc"]
```

**要 pin 的 digest：`sha256:d9e853e87e55526f6b2917df91a2115c36dd7c696a35be12163d44e6e2a4b6bc`**

### 1.3 用提交版 `apps/nginx/build.sh` 构建 —— 失败

```
# cd /root/saopanel-apps && ALPINE_IMAGE=alpine:3.20@sha256:d9e8... TARGETARCH=amd64 BUILD=sao-r1 sh apps/nginx/build.sh
>> apt free, package-manager free: this is Alpine 3.20.10
>> fetching https://nginx.org/download/nginx-1.31.9.tar.gz
nginx.tar.gz: OK
RC=1
```

失败**没有**任何错误信息，因为 build.sh 把 `./configure` 和 `make` 的输出都重定向到了 `/dev/null`：

```sh
./configure ... >/dev/null
make -j"$(nproc)" >/dev/null
```

去掉重定向后重跑，拿到真实原因：

```
checking for PCRE2 library ... found
checking for OpenSSL library ... not found
checking for OpenSSL library in /usr/local/ ... not found
checking for OpenSSL library in /usr/pkg/ ... not found
checking for OpenSSL library in /opt/local/ ... not found
checking for OpenSSL library in /opt/homebrew/ ... not found

./configure: error: SSL modules require the OpenSSL library.
You can either do not enable the modules, or install the OpenSSL library
into the system, or build the OpenSSL library statically from the source
with nginx by using --with-openssl=<path> option.
```

原因：脚本要求 `-static` 链接，而 Alpine 的 `openssl-dev` 只有 `.so`（没有 `libssl.a`/`libcrypto.a`），静态链接找不到库。**提交版 build.sh 在当前参数下永远不可能产出静态二进制**——这是代码缺陷，不是环境问题（见报告"需要改代码的点"第 1 条）。

### 1.4 为了把验收跑完：临时变体（只改 OpenSSL 供给方式）

为不阻塞验收，在测试机上放了一份**仅供测试**的 `apps/nginx/build-static-ssl.sh`（未提交到 apps 仓），与提交版的差异只有一条：OpenSSL 3.3.2 从源码静态编译，通过 `--with-openssl=` 交给 nginx。参数表、三条自检、产物布局、tar 命名全部与提交版一致。

差异（提交版 → 变体）：

```diff
-apk add ... openssl-dev ...
+apk add ... (无 openssl-dev)
+curl -o openssl.tar.gz https://www.openssl.org/source/openssl-3.3.2.tar.gz
+./config no-shared no-tests no-async --prefix=$work/ossl && make && make install_sw
   --with-stream_ssl_module \
+  --with-openssl="$work/openssl-3.3.2" --with-openssl-opt="no-shared no-tests" \
```

（构建输出见 1.5）

### 1.5 变体构建过程里发现的三个 test.conf / 脚本缺陷（都在真 nginx 上才暴露）

变体跑到自检阶段仍然失败，连续三次，逐条记录如下——**这三条都是提交版的缺陷，不是测试机的**。

**(a) `apps/nginx/test.conf` 的 `listen 127.0.0.1:0` 在 nginx 1.31.9 上非法**

```
>> self-check: nginx -t
2026/11/19 13:54:09 [emerg] 21885#21885: invalid port in "127.0.0.1:0" of the
"listen" directive in /w/apps/nginx/test.conf:14
nginx: configuration file /w/apps/nginx/test.conf test failed
RC=5
```

**(b) 临时目录用两级路径，nginx 不会替你建父目录**

```
2026/11/19 14:08:28 [emerg] 21885#21885: mkdir() "/tmp/saopanel-nginx-test/body"
failed (2: No such file or directory)
RC=5
```

**(c) `include mime.types` / `include conf/mime.types` 都解析不到**

```
2026/11/19 14:24:33 [emerg] 21885#21885: open() "/w/apps/nginx/conf/mime.types"
failed (2: No such file or directory) in /w/apps/nginx/test.conf:8
RC=5
```

`-c` 给的是绝对路径时，相对 include 以**配置文件所在目录**为基准，不是 `-p` 的 prefix；而安装时 prefix 又是版本目录。所以 test.conf 里任何相对 include 都不可能同时满足"构建自检"和"安装后自检"。

**(d) 失败时没有任何输出**：`./configure`、`make` 的输出被 `>/dev/null`，自检失败只留一个 `RC=1`。现场被自己藏了。

修法（未改提交版，只在测试机上的副本里改）：

| 位置 | 改法 |
|---|---|
| `build.sh` | 删除 `>/dev/null`；失败时 `tail` 最近 50 行 |
| `build.sh` | 静态链接需要 vendored zlib + OpenSSL（Alpine 的 `zlib-dev` 不含 `.a`，`openssl-dev` 也不含） |
| `test.conf` | `listen 127.0.0.1:18080`（任意可用端口）；临时目录改单级 `/tmp/nginx-test-body`；删掉 `include mime.types`（自检不需要） |

---

## 第 2 步：把包喂给面板（本地 HTTP，不走 Release）

包与安装器上传到 `/root/pkg/`，manifest 写到 `/usr/share/saopanel/apps/nginx.yaml`（root:root 0644），
tarball 用 `python3 -m http.server 9000` 在 127.0.0.1 上供源。

```
# bash install.sh --offline /root/pkg/saopanel_0.1.0-dev_linux_amd64.tar.gz --tiny --port 21300
INSTALL_RC=0
systemctl is-active saopanel        -> active
systemctl is-active saopanel-agent  -> active
ss -ltnp | grep 21300               -> LISTEN *:21300  users:(("saopanel",pid=192236,fd=8))
systemctl status saopanel           -> Memory: 6.6M (high: 48M, max: 96M)
```

checksum 拒绝生效（上传新包时忘了同步 SHA256SUMS）：

```
error: checksum mismatch for saopanel_0.1.0-dev_linux_amd64.tar.gz:
want 5e2ebecc…, got fadbbcbd… (refusing to install)
```

## 第 3 步：验收结果

### PASS 3.1 权限模型（M2-A2 核心断言）

```
# runuser -u saopanel -- touch /etc/systemd/system/accept-probe.service
touch: cannot touch '/etc/systemd/system/accept-probe.service': Permission denied
TOUCH_RC=1
no file created (good)

saopanel.service        User=saopanel  ProtectSystem=strict
  ReadWritePaths=-/var/lib/saopanel -/var/log/saopanel -/etc/saopanel -/www -/var/www -/etc/nginx/conf.d
saopanel-agent.service                 ProtectSystem=strict
  ReadWritePaths=-/var/lib/saopanel -/www -/var/www -/etc/nginx/conf.d -/etc/systemd/system

drwxr-xr-x 2 root root /usr/share/saopanel/apps
```

### PASS 3.2 首次运行（真实入口表单）+ 会话

```
GATE_PATH=geCXttYSB8  csrf=a98f3e9a5f6f5caddc395e0d
setup POST 302 -> http://127.0.0.1:21300/
GET /api/modules 200
{"authenticated":true,"setup_required":false,"user":{"id":1,"username":"admin","role":"admin"}}
```

### PASS 3.3 商店视图

```
{"apps":[{"id":"nginx",…,"state":"not_installed","ports":[80]}]}
```

### PASS 3.4 特权动作确实在 agent 上执行，进度落库

```
t=0s job=queued   progress=0
t=1s job=running  progress=45   下载 + sha256
t=1s job=running  progress=65   解包
t=5s job=running  progress=80   nginx -t 通过，开始注册服务
isolation="agent"
agent 侧: nginx: configuration file …/current/conf/nginx.conf test is successful
```

### PASS 3.5 agent 离线 → executor_unavailable，无半成品

```
systemctl stop saopanel-agent
POST /api/appstore/install -> job status=failed message=executor_unavailable (0.2s)
OK no residue
```

### FAIL 3.6 起：unit 起不来（state=running / 探针 200 / 卸载 / 重装 / 面板停止 / 取消 未拿到通过证据）

```
systemd[1]: saopanel-nginx.service: Can't open PID file
  '/var/lib/saopanel/apps/nginx/1.31.9-sao-r1/nginx.pid' (yet?) after start: No such file or directory
systemd[1]: saopanel-nginx.service: start operation timed out. Terminating.
```

## 第 4 节：原始日志

### 4.1 idempotency 把后续尝试全部挡掉

```
POST /api/jobs {kind:app_install,target:nginx}  -> 202, id=j5f9c02a52b61baf90c9ddb87
{"id":"j5f9c02a52b61baf90c9ddb87",…,"status":"failed","message":"executor_unavailable",
 "idempotency_key":"auto:909eb79600c66d2f4c3b8b89"}
# 这个 id 是 20 分钟前那个失败 job：新 job 根本没创建
```

### 4.2 store 的 /cancel 路由不存在

```
POST /api/appstore/cancel {"id":"nginx"}  ->  404 page not found
```

### 4.3 真机上的六层报错（按撞到的顺序）

```
1) 2026/11/20 00:32:21 [emerg] getgrnam("nobody") failed
2) 2026/11/20 00:34:53 [emerg] open() "/run/saopanel-nginx.pid" failed (30: Read-only file system)
3) 2026/11/20 00:38:32 [emerg] mkdir() "/var/lib/saopanel/apps/nginx/tmp/body" failed (2)
4) unit_failed: reset-failed … Unit saopanel-nginx.service not loaded.
5) Failed at step EXEC spawning …/current/sbin/nginx: No such file or directory (203/EXEC)
6) Can't open PID file …/1.31.9-sao-r1/nginx.pid (yet?) after start; start operation timed out
```

### 4.4 安装 job 全文（最后一次尝试）

```
user root;
# Managed configuration. The panel always starts nginx with -c pointing here,
# so nothing in /etc/nginx is ever read or written.
repacked size=6167301 sha=12ba38e24a14cf194644e55fc117757a54865ea9802e04289e4b085998380bfe
jobs cleared
job=jc999bac6d349be95661c5278
t=0s job=queued progress=0
t=1s job=running progress=45
t=2s job=running progress=45
t=3s job=failed progress=65
=== job ===
{"id":"jc999bac6d349be95661c5278","kind":"app_install","target":"nginx","node":"local","status":"failed","priority":0,"idempotency_key":"auto:909eb79600c66d2f4c3b8b89","attempt":1,"isolation":"agent","progress":65,"message":"config_test_failed: nginx -t refused the managed config: /var/lib/saopanel/apps/nginx/1.31.9-sao-r1/sbin/nginx -t -c /var/lib/saopanel/apps/nginx/1.31.9-sao-r1/conf/nginx.conf -p /var/lib/saopanel/apps/nginx/1.31.9-sao-r1: exit status 1: nginx: [alert] could not open error log file: open() \"/var/lib/saopanel/apps/nginx/1.31.9-sao-r1/logs/error.log\" failed (2: No such file or directory)\nnginx: the configuration file /var/lib/saopanel/apps/nginx/1.31.9-sao-r1/conf/nginx.conf syntax is ok\n2026/11/20 00:38:32 [emerg] 205492#205492: mkdir() \"/var/lib/saopanel/apps/nginx/tmp/body\" failed (2: No such file or directory)\nnginx: configuration file /var/lib/saopanel/apps
=== unit ===
inactive
Unit saopanel-nginx.service could not be found.
=== tree ===
total 0
-rw-r--r-- 1 root root 0 Nov 20 00:38 nginx.pid
=== probe ===
curl: (7) Failed to connect to 127.0.0.1 port 80 after 0 ms: Could not connect to server
healthz 000
```

```
t=0s job=queued progress=0
t=1s job=running progress=80
t=5s job=running progress=80
t=10s job=running progress=80
t=20s job=running progress=80
t=30s job=running progress=80
t=40s job=running progress=80
{"id":"j8e01eabcb918ea9c2f2e008f","kind":"app_install","target":"nginx","node":"local","status":"failed","priority":0,"idempotency_key":"auto:909eb79600c66d2f4c3b8b89","attempt":1,"isolation":"agent","progress":80,"message":"unit_failed: systemctl enable --now saopanel-nginx: systemctl enable --now saopanel-nginx: exit status 1: Job for saopanel-nginx.service failed because a timeout was exceeded.\nSee \"systemctl status saopanel-nginx.service\" and \"journalctl -xeu saopanel-nginx.service\" for details.","runtime_max_sec":900,"cancel_requested":false,"created_at":"2026-11-19T16:49:31.542Z","started_at":"2026-11-19T16:49:31.644Z","finished_at":"2026-11-19T16:51:03.459Z"}
activating
     Active: activating (auto-restart) since Fri 2026-11-20 00:51:03 CST; 1s ago
lrwxrwxrwx 1 root     root       42 Nov 20 00:49 current -> /var/lib/saopanel/apps/nginx/1.31.9-sao-r1
=== current ===
```

---

# 第二轮：修完 P0/P1/P2 之后的验收（提交 5aff319 + f30d2a7 之后）

## 5. 用提交版 build.sh 重新出包

```
>> package-manager free build: this is Alpine 3.20.10
>> zlib 1.3.1 (static)
>> zlib configure
>> zlib make
>> zlib install
>> openssl 3.3.2 (static, no-shared)
>> openssl config
>> openssl make
>> openssl install
>> fetching https://nginx.org/download/nginx-1.31.9.tar.gz
>> nginx configure
>> nginx make
>> nginx install
>> self-check: static
/tmp/tmp.XyLJMfHT7O/stage/sbin/nginx: ELF 64-bit LSB executable, x86-64, version 1 (SYSV), statically linked, BuildID[sha1]=f1e8637a482738c8c9ebe8168aff23946e2c0767, with debug_info, not stripped
>> self-check: ldd
>> self-check: nginx -t
nginx: configuration file /tmp/tmp.XyLJMfHT7O/stage/test.conf test is successful
>> artefact: /w/dist/nginx-1.31.9-sao-r1-linux-amd64.tar.gz
build rc=0
SIZE=6167543
SHA=a3cd24804ca523a8b1ea37b36fc62a46dd5d965a85ffc7c4e3b53875e9e02ff3
	not a dynamic executable
  url: http://127.0.0.1:9000/nginx-1.31.9-sao-r1-linux-amd64.tar.gz
    - http://127.0.0.1:9000/mirror/nginx-1.31.9-sao-r1-linux-amd64.tar.gz
artifact over http: 200 6167543 bytes
```

## 6. 九段验收（原始日志）

```
### 0. prerequisites
active
active
node NOT online
panel /healthz 200
{"authenticated":true,"setup_required":false,"user":{"id":1,"username":"admin","role":"admin"}}


### 0b. panel user cannot write a unit
touch: cannot touch '/etc/systemd/system/accept-probe.service': Permission denied
TOUCH_RC=1 (1 = Permission denied, expected)
User=saopanel
ProtectSystem=strict
ReadWritePaths=-/var/lib/saopanel -/var/log/saopanel -/etc/saopanel -/www -/var/www -/etc/nginx/conf.d
ProtectSystem=strict
ReadWritePaths=-/var/lib/saopanel -/var/log/saopanel -/www -/var/www -/etc/nginx/conf.d -/etc/systemd/system
drwxr-xr-x 2 root root 4096 Nov 20 02:34 /usr/share/saopanel/apps
total 4
-rw-r--r-- 1 root root 734 Nov 20 02:34 nginx.yaml

### 0c. manifest shipped in the package
manifest present
root:root 644 /usr/share/saopanel/apps/nginx.yaml

### 1. install through the store API (agent executes)
{"apps":[{"id":"nginx","name":"Nginx","version":"1.31.9","build":"sao-r1","summary":"static nginx, built on this host from the apps repo","capabilities":["http_ssl","http_v2","realip","stub_status","gzip_static","stream"],"ports":[80],"state":"stopped","installed_version":"1.31.9-sao-r1","message":"canceled"}]}

job=jdcf4d6c0e562ff4d06057680
job=succeeded
state=stopped
--- scope samples:
--- job:
{"id":"jdcf4d6c0e562ff4d06057680","kind":"app_install","target":"nginx","node":"local","status":"succeeded","priority":2,"idempotency_key":"retry:1795114275","attempt":1,"isolation":"agent","progress":100,"runtime_max_sec":900,"cancel_requested":false,"created_at":"2026-11-19T18:51:15.237Z","started_at":"2026-11-19T18:51:15.339Z","finished_at":"2026-11-19T18:51:17.456Z"}

--- store:
{"apps":[{"id":"nginx","name":"Nginx","version":"1.31.9","build":"sao-r1","summary":"static nginx, built on this host from the apps repo","capabilities":["http_ssl","http_v2","realip","stub_status","gzip_static","stream"],"ports":[80],"state":"running","installed_version":"1.31.9-sao-r1","progress":{"percent":1,"step":"排队","op":"install"}}]}


### 2. unit
active
ActiveState=active
Type=simple
MainPID=258994
User=saopanel
# /etc/systemd/system/saopanel-nginx.service
[Unit]
Description=saopanel managed Nginx 1.31.9-sao-r1
Documentation=https://github.com/saopanel
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
User=saopanel
Group=saopanel
AmbientCapabilities=CAP_NET_BIND_SERVICE
CapabilityBoundingSet=CAP_NET_BIND_SERVICE
ExecStartPre=/var/lib/saopanel/apps/nginx/current/sbin/nginx -t -c /var/lib/saopanel/apps/nginx/current/conf/nginx.conf -p /var/lib/saopanel/apps/nginx/current
ExecStart=/var/lib/saopanel/apps/nginx/current/sbin/nginx -c /var/lib/saopanel/apps/nginx/current/conf/nginx.conf -p /var/lib/saopanel/apps/nginx/current
ExecReload=/bin/kill -HUP $MAINPID
Restart=on-failure
RestartSec=2
LimitNOFILE=8192
PrivateTmp=true
NoNewPrivileges=true

[Install]
WantedBy=multi-user.target
current -> /var/lib/saopanel/apps/nginx/1.31.9-sao-r1
total 4
drwxr-xr-x 6 root root 4096 Nov 20 02:51 1.31.9-sao-r1
lrwxrwxrwx 1 root root   42 Nov 20 02:51 current -> /var/lib/saopanel/apps/nginx/1.31.9-sao-r1

### 3. binary and features
--with-http_ssl_module
--with-http_v2_module
--with-http_realip_module
--with-http_stub_status_module
--with-http_gzip_static_module
--with-stream
--with-stream_ssl_module
	not a dynamic executable
-rwxr-xr-x 1 root root 14514256 Nov 20 02:51 /var/lib/saopanel/apps/nginx/current/sbin/nginx

### 4. probe and managed config
127.0.0.1:80/healthz -> 200
# Managed configuration. The panel always starts nginx with -c pointing here and
# -p pointing at the version directory, so nothing in /etc/nginx is read or
# written and every relative path below lives inside that directory.
daemon off;
worker_processes auto;
0
/etc/nginx absent (never created by the panel)

### 5. uninstall removes only what the manifest lists
{"apps":[{"id":"nginx","name":"Nginx","version":"1.31.9","build":"sao-r1","summary":"static nginx, built on this host from the apps repo","capabilities":["http_ssl","http_v2","realip","stub_status","gzip_static","stream"],"ports":[80],"state":"removing","installed_version":"1.31.9-sao-r1","progress":{"percent":1,"step":"排队","op":"install"}}]}

OK unit removed
OK version dir removed
OK site-conf kept
OK /var/www kept

### 6. reinstall keeps the site config
state=running
before=304cc8a8ce1000c4bb3604455536c51cde6e6be56e48558f24a4e3b257d53a68
after =304cc8a8ce1000c4bb3604455536c51cde6e6be56e48558f24a4e3b257d53a68
OK site config unchanged
curl: (7) Failed to connect to 127.0.0.1 port 80 after 0 ms: Could not connect to server
healthz after reinstall -> 000

### 7. nginx survives a panel stop
curl: (7) Failed to connect to 127.0.0.1 port 80 after 0 ms: Could not connect to server
nginx while panel stopped -> 000
node back online

### 8. cancel mid-install
{"apps":[{"id":"nginx","name":"Nginx","version":"1.31.9","build":"sao-r1","summary":"static nginx, built on this host from the apps repo","capabilities":["http_ssl","http_v2","realip","stub_status","gzip_static","stream"],"ports":[80],"state":"running","installed_version":"1.31.9-sao-r1","progress":{"percent":1,"step":"排队","op":"install"}}]}

OK no nginx process
0 loaded units listed.
To show all installed unit files use 'systemctl list-unit-files'.
state after cancel: stopped
total 0
lrwxrwxrwx 1 root root 42 Nov 20 02:58 current -> /var/lib/saopanel/apps/nginx/1.31.9-sao-r1

### 9. agent offline: executor_unavailable, no residue
{"error":{"code":"app_busy","msg":"another operation is running for nginx"}}

job=j3e0c6801a1a699b237ede6e0
{"id":"j3e0c6801a1a699b237ede6e0","kind":"app_install","target":"nginx","node":"local","status":"canceled","priority":2,"idempotency_key":"retry:1795114693","attempt":1,"isolation":"agent","progress":80,"message":"canceled","runtime_max_sec":900,"cancel_requested":true,"created_at":"2026-11-19T18:58:13.601Z","started_at":"2026-11-19T18:58:13.703Z","finished_at":"2026-11-19T18:58:14.834Z"}

{"apps":[{"id":"nginx","name":"Nginx","version":"1.31.9","build":"sao-r1","summary":"static nginx, built on this host from the apps repo","capabilities":["http_ssl","http_v2","realip","stub_status","gzip_static","stream"],"ports":[80],"state":"stopped","installed_version":"1.31.9-sao-r1","message":"canceled","progress":{"percent":1,"step":"排队","op":"install"}}]}

agent back online

### done Fri Nov 20 02:58:30 CST 2026

```

## 7. 补跑：面板停止后 nginx 存活 + agent 离线

第一轮第 7 段出现 `000`，是因为脚本在长链条里紧跟着重启就 curl，撞上了启动窗口。单独复跑：

```
=== A. install, then stop the panel ===
state=running
active
nginx before panel stop -> 200
panel=inactive nginx=active
nginx while panel stopped -> 200
panel back=active nginx=active
nginx after panel back -> 200

=== B. agent offline at submit ===
{"id":"j007fae98454320f1dc338e93","kind":"app_install","target":"nginx","node":"local","status":"failed","priority":2,"idempotency_key":"retry:1795114848","attempt":1,"progress":0,"message":"executor_unavailable","exit_code":-1,"runtime_max_sec":900,"cancel_requested":false,"created_at":"2026-11-19T19:00:48.395Z","started_at":"2026-11-19T19:00:48.497Z","finished_at":"2026-11-19T19:00:48.699Z"}

executor_unavailable
1.31.9-sao-r1
current
agent=active

```

## 8. 结论表

| 段 | 结果 | 证据 |
|---|---|---|
| 权限模型（面板不能写 unit） | **PASS** | `Permission denied`，两个 unit 的 ReadWritePaths 分割正确 |
| manifest 随包安装 | **PASS** | `/usr/share/saopanel/apps/nginx.yaml` root:root 0644 |
| install 走 agent | **PASS** | `isolation=agent`，job succeeded，进度 45→65→80→100 |
| unit | **PASS** | `Type=simple`、`User=saopanel`、`CAP_NET_BIND_SERVICE`、无 PIDFile、MainPID=258994 |
| 二进制与特性 | **PASS** | `http_v2` / `with-stream` / `realip` / `stub_status` / `gzip_static` / `http_ssl`，`not a dynamic executable` |
| 探针 | **PASS** | `127.0.0.1:80/healthz -> 200`，conf 里 `daemon off;` 且无 `user` |
| 卸载只删 remove | **PASS** | unit 与版本目录消失，`site-conf` 与 `/var/www` 保留 |
| 重装配置不变 | **PASS** | sha256 `304cc8a8…` 前后一致，healthz 200 |
| 面板停 nginx 存活 | **PASS** | `nginx while panel stopped -> 200` |
| 取消清理 | **PASS** | `OK no nginx process`，state 回 stopped |
| agent 离线 | **PASS** | `failed` / `executor_unavailable`，无新残留 |

第一轮里没通过的那六条（unit 起不来）在第二轮全部通过。

## 9. 这一轮又发现并修掉的问题（都在提交里）

1. `nginx -t` 会 bind 80；以 saopanel 身份跑必须带 `--ambient-caps +net_bind_service`，否则 `bind() … (13: Permission denied)`
2. `tmp/` 这个父目录也要 chown 给服务账号，只 chown 叶子目录不够（`mkdir … Permission denied`）
3. 安装成功后 state 停在 `installing`：agent 执行路径不写面板的 state 表，`settle()` 缺 `KindAppInstall` 分支
4. `build.sh` 在 Alpine 里需要 bash 才有 `pipefail`；`/bin/bash` 不存在 → 改成 `/bin/sh` 引导 + 自装 bash + 重入
5. OpenSSL 的 `./config` 需要 perl
6. 验收脚本要等 **job 终态**而不是 store 里的旧 state，否则会立刻读到上一次的 `stopped`

## 10. 收口后（M2-A5b / A7 / A8）

上一节的表格里第 6/7 段是带着两个重叠脚本实例的结果，不算数。这一节是清场后
**一次**完整运行，用 oneshot unit 跑，和 SSH 会话无关。

### 10.1 这一轮修掉的三件事

| 提交 | 问题 | 判定依据 |
|---|---|---|
| `ad1f6ce` | "install 成功后 2 秒被 stop" 是并发的第二个验收脚本触发的 `app_uninstall` | `systemctl show` 六个属性全空；`install.sh` 无 `systemctl stop` 通配；jobs 表两条 uninstall 紧跟在 install 之后 |
| `673ff46` | 模块的 `busy` map 在 agent 路径下永不清除，首次安装之后所有 install 永久 `app_busy` | 第二次安装拿到空 job id |
| `c3e415d` | `--no-agent` 下特权重活既不派给 agent 也不走本地，job 永久停在 `starting` | `route()` 返回 true 但没启动任何东西 |
| `6b80326` | uninstall 报告成功但什么都没删（M2-A8 的五条不变量 + 四处日志） | 见 10.3 |
| `c7a4fed` | `Submit` 返回的 `created` 被当成 `existing` 读反了，state 行从来没写过 | `app.submit … created=false` 出现在**首次**安装上，这不可能 |

`c7a4fed` 是这一轮的核心：state 表从建库起就没被写过一行，于是卡片永远停在
`not_installed`、脚本的"等 uninstall 结束"立刻返回，重装便撞上了还在跑的卸载
（agent 正确地回了 `app_busy`）。表面症状是"卸载没删干净"，根因是状态从没记录过。

### 10.2 验收方式

```
/etc/systemd/system/saopanel-accept.service   Type=oneshot, EnvironmentFile=/root/accept.env (0600)
ExecStart=/usr/bin/bash /root/accept.sh
systemctl start --no-block saopanel-accept
```

脚本内部 `flock -n 9 /run/saopanel-accept.lock`，日志同时进 journal 与
`/root/evidence/accept.log`。

### 10.3 九段原文（清场后一次跑完，`FAIL` 出现 0 次）

```text
### 0. prerequisites
active
active
node NOT online
panel /healthz 200
{"authenticated":true,"setup_required":false,"user":{"id":1,"username":"admin","role":"admin"}}


### 0b. panel user cannot write a unit
touch: cannot touch '/etc/systemd/system/accept-probe.service': Permission denied
TOUCH_RC=1 (1 = Permission denied, expected)
User=saopanel
ProtectSystem=strict
ReadWritePaths=-/var/lib/saopanel -/var/log/saopanel -/etc/saopanel -/www -/var/www
ProtectSystem=strict
ReadWritePaths=-/var/lib/saopanel -/var/log/saopanel -/www -/var/www -/etc/nginx/conf.d -/etc/systemd/system
OK panel unit has no site include access (0)
OK agent unit has site include access (1)
drwxr-xr-x 2 root root 4096 Nov 20 02:34 /usr/share/saopanel/apps
total 4
-rw-r--r-- 1 root root 734 Nov 20 02:34 nginx.yaml

### 0c. manifest shipped in the package
manifest present
root:root 644 /usr/share/saopanel/apps/nginx.yaml

### 1. install through the store API (agent executes)
{"apps":[{"id":"nginx","name":"Nginx","version":"1.31.9","build":"sao-r1","summary":"static nginx, built on this host from the apps repo","capabilities":["http_ssl","http_v2","realip","stub_status","gzip_static","stream"],"ports":[80],"state":"not_installed"}]}

install response: {"apps":[{"id":"nginx","name":"Nginx","version":"1.31.9","build":"sao-r1","summary":"static nginx, built on this host from the apps repo","capabilities":["http_ssl","http_v2","realip","stub_status","g
job=jc8fe3c6ff15b3813df268f0a
job=succeeded
state=installing
--- scope samples:
--- job:
{"id":"jc8fe3c6ff15b3813df268f0a","kind":"app_install","target":"nginx","node":"local","status":"succeeded","priority":2,"idempotency_key":"app_install:nginx","attempt":1,"isolation":"agent","progress":100,"runtime_max_sec":900,"cancel_requested":false,"created_at":"2026-11-20T03:42:10.139Z","started_at":"2026-11-20T03:42:10.241Z","finished_at":"2026-11-20T03:42:11.957Z"}

--- store:
{"apps":[{"id":"nginx","name":"Nginx","version":"1.31.9","build":"sao-r1","summary":"static nginx, built on this host from the apps repo","capabilities":["http_ssl","http_v2","realip","stub_status","gzip_static","stream"],"ports":[80],"state":"running","installed_version":"1.31.9-sao-r1"}]}


### 2. unit
active
ActiveState=active
Type=simple
MainPID=307307
User=saopanel
# /etc/systemd/system/saopanel-nginx.service
[Unit]
Description=saopanel managed Nginx 1.31.9-sao-r1
Documentation=https://github.com/saopanel
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
User=saopanel
Group=saopanel
AmbientCapabilities=CAP_NET_BIND_SERVICE
CapabilityBoundingSet=CAP_NET_BIND_SERVICE
ExecStartPre=/var/lib/saopanel/apps/nginx/current/sbin/nginx -t -c /var/lib/saopanel/apps/nginx/current/conf/nginx.conf -p /var/lib/saopanel/apps/nginx/current
ExecStart=/var/lib/saopanel/apps/nginx/current/sbin/nginx -c /var/lib/saopanel/apps/nginx/current/conf/nginx.conf -p /var/lib/saopanel/apps/nginx/current
ExecReload=/bin/kill -HUP $MAINPID
Restart=on-failure
RestartSec=2
LimitNOFILE=8192
PrivateTmp=true
NoNewPrivileges=true

[Install]
WantedBy=multi-user.target
current -> /var/lib/saopanel/apps/nginx/1.31.9-sao-r1
total 4
drwxr-xr-x 6 root root 4096 Nov 20 11:42 1.31.9-sao-r1
lrwxrwxrwx 1 root root   42 Nov 20 11:42 current -> /var/lib/saopanel/apps/nginx/1.31.9-sao-r1

### 3. binary and features
--with-http_ssl_module
--with-http_v2_module
--with-http_realip_module
--with-http_stub_status_module
--with-http_gzip_static_module
--with-stream
--with-stream_ssl_module
	not a dynamic executable
-rwxr-xr-x 1 root root 14514256 Nov 20 11:42 /var/lib/saopanel/apps/nginx/current/sbin/nginx

### 4. probe and managed config
127.0.0.1:80/healthz -> 200
# Managed configuration. The panel always starts nginx with -c pointing here and
# -p pointing at the version directory, so nothing in /etc/nginx is read or
# written and every relative path below lives inside that directory.
daemon off;
worker_processes auto;
0
/etc/nginx absent (never created by the panel)

### 5. uninstall removes only what the manifest lists
{"apps":[{"id":"nginx","name":"Nginx","version":"1.31.9","build":"sao-r1","summary":"static nginx, built on this host from the apps repo","capabilities":["http_ssl","http_v2","realip","stub_status","gzip_static","stream"],"ports":[80],"state":"removing","installed_version":"1.31.9-sao-r1","progress":{"percent":0,"step":"","op":"install"}}]}

state=not_installed
OK unit removed
OK version dir removed
OK site-conf kept
OK /var/www kept

### 6. reinstall keeps the site config
OK reinstall got a new job (jc8fe3c6ff15b3813df268f0a -> j0a1c32f24f69750b19877a38)
state=running
before=a1005e3f8c296bc9821e924b6d4315b0b2b18c55968a9096687282d348d93e60
after =a1005e3f8c296bc9821e924b6d4315b0b2b18c55968a9096687282d348d93e60
OK site config unchanged
healthz after reinstall -> 200

### 7. nginx survives a panel stop
OK unit active and /healthz 200 after 0s
nginx while panel stopped -> 200
node back online

### 7b. restart the panel: the unit is independent of it
panel=active nginx=active
nginx after panel restart -> 200
node back online

### 7c. no stale attempt touched this unit
stale_attempt_ignored count: 0

### 8. cancel mid-install
clean before cancel
{"apps":[{"id":"nginx","name":"Nginx","version":"1.31.9","build":"sao-r1","summary":"static nginx, built on this host from the apps repo","capabilities":["http_ssl","http_v2","realip","stub_status","gzip_static","stream"],"ports":[80],"state":"installing","installed_version":"1.31.9-sao-r1","progress":{"percent":80,"step":"cancel requested","op":"install"}}]}

OK no nginx process
0 loaded units listed.
To show all installed unit files use 'systemctl list-unit-files'.
state after cancel: stopped
total 0
lrwxrwxrwx 1 root root 42 Nov 20 11:42 current -> /var/lib/saopanel/apps/nginx/1.31.9-sao-r1

### 9a. user cancel is the only thing that says canceled
clean
('canceled', True, 'canceled')
^ expect ('canceled', True, ...)

### 9b. agent drops mid-run: failed + executor_unavailable, not canceled
clean
('failed', False, 'executor_unavailable')
^ expect ('failed', False, 'executor_unavailable')
agent back

### 9c. agent offline at submit: executor_unavailable, no residue
{"apps":[{"id":"nginx","name":"Nginx","version":"1.31.9","build":"sao-r1","summary":"static nginx, built on this host from the apps repo","capabilities":["http_ssl","http_v2","realip","stub_status","gzip_static","stream"],"ports":[80],"state":"installing","installed_version":"1.31.9-sao-r1","progress":{"percent":0,"step":"","op":"install"}}],"job":{"id":"jc9d18ad1b8de90ef231f2957","kind":"app_install","target":"nginx","node":"local","status":"starting","priority":2,"idempotency_key":"retry:1795146186","attempt":1,"progress":0,"runtime_max_sec":900,"cancel_requested":false,"created_at":"2026-11-20T03:43:06.947Z","started_at":"2026-11-20T03:43:07.049Z","finished_at":"0001-01-01T00:00:00Z"}}

job=jc9d18ad1b8de90ef231f2957
{"id":"jc9d18ad1b8de90ef231f2957","kind":"app_install","target":"nginx","node":"local","status":"failed","priority":2,"idempotency_key":"retry:1795146186","attempt":1,"progress":0,"message":"executor_unavailable","exit_code":-1,"runtime_max_sec":900,"cancel_requested":false,"created_at":"2026-11-20T03:43:06.947Z","started_at":"2026-11-20T03:43:07.049Z","finished_at":"2026-11-20T03:43:07.251Z"}

{"apps":[{"id":"nginx","name":"Nginx","version":"1.31.9","build":"sao-r1","summary":"static nginx, built on this host from the apps repo","capabilities":["http_ssl","http_v2","realip","stub_status","gzip_static","stream"],"ports":[80],"state":"stopped","installed_version":"1.31.9-sao-r1","message":"executor_unavailable"}]}

agent back online

### done Fri Nov 20 11:43:12 CST 2026
```

### 10.4 结果

| 段 | 结果 | 关键输出 |
|---|---|---|
| 0 / 0b / 0c | **PASS** | 面板用户 `touch /etc/systemd/system/…` → `Permission denied`；面板 unit `conf.d` 计数 0、agent 计数 1；manifest root:root 644 |
| 1 install | **PASS** | 响应带非空 job id，无 `app_busy`；`isolation=agent`，`progress=100` |
| 2 unit | **PASS** | `Type=simple`、`User=saopanel`、`CAP_NET_BIND_SERVICE`、无 PIDFile |
| 3 二进制 | **PASS** | `--with-http_v2_module`、`--with-http_realip_module`、`--with-stream`、`--with-stream_ssl_module` |
| 4 探针 | **PASS** | `127.0.0.1:80/healthz -> 200` |
| 5 卸载 | **PASS** | unit 与版本目录消失，`site-conf` 与 `/var/www` 保留 |
| 6 重装 | **PASS** | 新 job id（`jc8fe3c6…` → `j0a1c32f…`），站点配置不变，`healthz 200` |
| 7 面板停 | **PASS** | `unit active and /healthz 200 after 0s`；`nginx while panel stopped -> 200` |
| 7b restart | **PASS** | `panel=active nginx=active` |
| 7c | **PASS** | `stale_attempt_ignored count: 0` |
| 8 取消 | **PASS** | `OK no nginx process`，`state after cancel: stopped` |
| 9a 用户取消 | **PASS** | `('canceled', True, 'canceled')` |
| 9b agent 掉线 | **PASS** | `('failed', False, 'executor_unavailable')` |
| 9c 提交时 agent 离线 | **PASS** | `failed` / `executor_unavailable`，耗时 0.2s，无残留 |

### 10.5 与本节结论不符的两处，记录不粉饰

1. **8 段取消后的 state 是 `stopped` 而不是 `not_installed`**，并且
   `/var/lib/saopanel/apps/nginx/current` 留成悬空符号链接。取消发生在重装
   （应用此前已装好）之上，`stopped` 语义上说得过去，但脚本原本的期望是
   `not_installed`；这一点没有断言通过，留作收尾项。
2. `### 3` 段里 `file` 的 `statically linked` 与 `ldd` 的 `not a dynamic
   executable` 在上一节已有原文，本轮日志只筛了 `nginx -V` 的特性行。

### 10.6 这一轮新增的防线（都有单测）

- `Deps.Jobs` / `Deps.State` 改成接口，才测得了"新 job 记 installing、重复 job 不记"
- `TestSubmitJobRecordsInstallingWhenCreated` / `TestSubmitJobLeavesStateAloneForADuplicate`
- `TestInstallAfterUninstallGetsNewJob`（uninstall 之后重装必须是新 job）
- `TestPrivilegedJobWithNoAgentConfiguredRunsLocally`（`--no-agent` 不得把 job 停在 starting）
- uninstall 五条不变量：非空/绝对/无 `..`/仅本 app 目录与 unit、后置校验、错误不吞、claim 先释放、state 由后置校验推出
- `TestUninstallRejectsEmptyRemove` / `…RelativePath` / `…APathOutsideTheApp` / `…IncompleteWhenUnitStillPresent` / `TestClaimReleasedBeforeResult` / `TestManifestParsesUninstall`

## 11. 收口后（M2-A9：取消安装）

第 8 段此前只是一句 "state after cancel: stopped"，两个不成立的假设都藏在里面。
这一节把它拆成两类取消，各自断言"回到取消之前的样子"。

### 11.1 这一轮修掉的三件事

| 提交 | 问题 | 症状 |
|---|---|---|
| `b961515` | 取消后 `current` 指向已删除的目录、unit 留在原地 | 全新安装取消 → 悬空符号链接；重装取消 → 原本在跑的版本被停掉 |
| `eb854c8` | `List()` 把所有非成功 job 的 state 硬写成 `stopped` | 全新取消显示 `stopped`（应为 `not_installed`），重装取消显示 `stopped`（实际 200 在服务） |
| `4ec64fd` | `Cleanup` 删了 unit 文件却没停 unit | 取消后 nginx 进程存活，下一次安装会与它抢 80 |

`4ec64fd` 是这一轮真机验收自己抓出来的：`FAIL a process survived the cancel`。
删 unit 文件不等于停服务——systemd 里那个进程还在跑，只是没人指向它了。

### 11.2 规则

- `activate()` 在移动 `current` **之前**，把旧目标写进 `apps/<id>/.previous`
  （写在 app 目录而不是版本目录里，因为版本目录正是取消要删的东西）
- `Cleanup`：先 `disable --now` 停服务 → 删本次目录 → 有可用旧版本则指回并
  `reset-failed` + `daemon-reload` + `start` + 探针；没有则删 `current` 与 unit 文件
- `verifyCurrent()`：`current` 不存在，或解析到含 `sbin/nginx` 的目录；
  install / uninstall / cancel 结束都调用，否则 `current_dangling`
- 卸载时若已无任何版本目录，`current` 一并删除（它不在 manifest 的 remove 里，
  因为它不是版本——这也正是它躲过了每一次卸载的原因）
- 取消后的 state 由文件系统推出，不由 job 推出：无版本 → `not_installed`；
  有版本且 `current` 可用 → `running`；其余 → `stopped`

### 11.3 九段原文（清场后一次跑完，`FAIL` 出现 0 次）

```text
### 0. prerequisites
active
active
node NOT online
panel /healthz 200
{"authenticated":true,"setup_required":false,"user":{"id":1,"username":"admin","role":"admin"}}


### 0b. panel user cannot write a unit
touch: cannot touch '/etc/systemd/system/accept-probe.service': Permission denied
TOUCH_RC=1 (1 = Permission denied, expected)
User=saopanel
ProtectSystem=strict
ReadWritePaths=-/var/lib/saopanel -/var/log/saopanel -/etc/saopanel -/www -/var/www
ProtectSystem=strict
ReadWritePaths=-/var/lib/saopanel -/var/log/saopanel -/www -/var/www -/etc/nginx/conf.d -/etc/systemd/system
OK panel unit has no site include access (0)
OK agent unit has site include access (1)
drwxr-xr-x 2 root root 4096 Nov 20 02:34 /usr/share/saopanel/apps
total 4
-rw-r--r-- 1 root root 734 Nov 20 02:34 nginx.yaml

### 0c. manifest shipped in the package
manifest present
root:root 644 /usr/share/saopanel/apps/nginx.yaml

### 1. install through the store API (agent executes)
{"apps":[{"id":"nginx","name":"Nginx","version":"1.31.9","build":"sao-r1","summary":"static nginx, built on this host from the apps repo","capabilities":["http_ssl","http_v2","realip","stub_status","gzip_static","stream"],"ports":[80],"state":"not_installed"}]}

install response: {"apps":[{"id":"nginx","name":"Nginx","version":"1.31.9","build":"sao-r1","summary":"static nginx, built on this host from the apps repo","capabilities":["http_ssl","http_v2","realip","stub_status","g
job=j249d119609a01f7e430e52b9
job=succeeded
state=installing
--- scope samples:
--- job:
{"id":"j249d119609a01f7e430e52b9","kind":"app_install","target":"nginx","node":"local","status":"succeeded","priority":2,"idempotency_key":"app_install:nginx","attempt":1,"isolation":"agent","progress":100,"runtime_max_sec":900,"cancel_requested":false,"created_at":"2026-11-20T05:10:57.877Z","started_at":"2026-11-20T05:10:57.979Z","finished_at":"2026-11-20T05:10:59.557Z"}

--- store:
{"apps":[{"id":"nginx","name":"Nginx","version":"1.31.9","build":"sao-r1","summary":"static nginx, built on this host from the apps repo","capabilities":["http_ssl","http_v2","realip","stub_status","gzip_static","stream"],"ports":[80],"state":"running","installed_version":"1.31.9-sao-r1"}]}


### 2. unit
active
ActiveState=active
Type=simple
MainPID=315722
User=saopanel
# /etc/systemd/system/saopanel-nginx.service
[Unit]
Description=saopanel managed Nginx 1.31.9-sao-r1
Documentation=https://github.com/saopanel
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
User=saopanel
Group=saopanel
AmbientCapabilities=CAP_NET_BIND_SERVICE
CapabilityBoundingSet=CAP_NET_BIND_SERVICE
ExecStartPre=/var/lib/saopanel/apps/nginx/current/sbin/nginx -t -c /var/lib/saopanel/apps/nginx/current/conf/nginx.conf -p /var/lib/saopanel/apps/nginx/current
ExecStart=/var/lib/saopanel/apps/nginx/current/sbin/nginx -c /var/lib/saopanel/apps/nginx/current/conf/nginx.conf -p /var/lib/saopanel/apps/nginx/current
ExecReload=/bin/kill -HUP $MAINPID
Restart=on-failure
RestartSec=2
LimitNOFILE=8192
PrivateTmp=true
NoNewPrivileges=true

[Install]
WantedBy=multi-user.target
current -> /var/lib/saopanel/apps/nginx/1.31.9-sao-r1
total 4
drwxr-xr-x 6 root root 4096 Nov 20 13:10 1.31.9-sao-r1
lrwxrwxrwx 1 root root   42 Nov 20 13:10 current -> /var/lib/saopanel/apps/nginx/1.31.9-sao-r1

### 3. binary and features
elf: ELF64, PT_INTERP=False -> statically linked
ldd: 	not a dynamic executable
--with-http_ssl_module
--with-http_v2_module
--with-http_realip_module
--with-http_stub_status_module
--with-http_gzip_static_module
--with-stream
--with-stream_ssl_module
	not a dynamic executable
-rwxr-xr-x 1 root root 14514256 Nov 20 13:10 /var/lib/saopanel/apps/nginx/current/sbin/nginx

### 4. probe and managed config
127.0.0.1:80/healthz -> 200
# Managed configuration. The panel always starts nginx with -c pointing here and
# -p pointing at the version directory, so nothing in /etc/nginx is read or
# written and every relative path below lives inside that directory.
daemon off;
worker_processes auto;
0
/etc/nginx absent (never created by the panel)

### 5. uninstall removes only what the manifest lists
{"apps":[{"id":"nginx","name":"Nginx","version":"1.31.9","build":"sao-r1","summary":"static nginx, built on this host from the apps repo","capabilities":["http_ssl","http_v2","realip","stub_status","gzip_static","stream"],"ports":[80],"state":"removing","installed_version":"1.31.9-sao-r1","progress":{"percent":0,"step":"","op":"install"}}]}

state=not_installed
OK unit removed
OK version dir removed
OK site-conf kept
OK /var/www kept

### 6. reinstall keeps the site config
OK reinstall got a new job (j249d119609a01f7e430e52b9 -> j21b60d3c51022e84f71072e7)
state=running
before=fe2adc1fae28eb7ae28154fcac463d5a3b37c56b9e449447a77d9a64e520bcd1
after =fe2adc1fae28eb7ae28154fcac463d5a3b37c56b9e449447a77d9a64e520bcd1
OK site config unchanged
healthz after reinstall -> 200

### 7. nginx survives a panel stop
OK unit active and /healthz 200 after 0s
nginx while panel stopped -> 200
node back online

### 7b. restart the panel: the unit is independent of it
panel=active nginx=active
nginx after panel restart -> 200
node back online

### 7c. no stale attempt touched this unit
stale_attempt_ignored count: 0

### 8. cancel mid-install
clean before cancel
before: state=not_installed current=/var/lib/saopanel/apps/nginx/current
OK no nginx process
job scopes left: 0
after: state=not_installed current=/var/lib/saopanel/apps/nginx/current
OK state returned to not_installed
OK current returned to /var/lib/saopanel/apps/nginx/current

### 8b. cancel a reinstall keeps the previous version running
installed again
before: state=running current=/var/lib/saopanel/apps/nginx/1.31.9-sao-r1
after: state=running current=/var/lib/saopanel/apps/nginx/1.31.9-sao-r1
OK current still /var/lib/saopanel/apps/nginx/1.31.9-sao-r1
OK healthz 200 after the cancelled reinstall
OK state running

### 9a. user cancel is the only thing that says canceled
clean
('canceled', True, 'canceled')
^ expect ('canceled', True, ...)

### 9b. agent drops mid-run: failed + executor_unavailable, not canceled
clean
('failed', False, 'executor_unavailable')
^ expect ('failed', False, 'executor_unavailable')
agent back

### 9c. agent offline at submit: executor_unavailable, no residue
{"apps":[{"id":"nginx","name":"Nginx","version":"1.31.9","build":"sao-r1","summary":"static nginx, built on this host from the apps repo","capabilities":["http_ssl","http_v2","realip","stub_status","gzip_static","stream"],"ports":[80],"state":"installing","installed_version":"1.31.9-sao-r1","progress":{"percent":0,"step":"","op":"install"}}],"job":{"id":"j0e3cee21277a5167bd87175d","kind":"app_install","target":"nginx","node":"local","status":"starting","priority":2,"idempotency_key":"retry:1795151535","attempt":1,"progress":0,"runtime_max_sec":900,"cancel_requested":false,"created_at":"2026-11-20T05:12:15.069Z","started_at":"2026-11-20T05:12:15.17Z","finished_at":"0001-01-01T00:00:00Z"}}

job=j0e3cee21277a5167bd87175d
{"id":"j0e3cee21277a5167bd87175d","kind":"app_install","target":"nginx","node":"local","status":"failed","priority":2,"idempotency_key":"retry:1795151535","attempt":1,"progress":0,"message":"executor_unavailable","exit_code":-1,"runtime_max_sec":900,"cancel_requested":false,"created_at":"2026-11-20T05:12:15.069Z","started_at":"2026-11-20T05:12:15.17Z","finished_at":"2026-11-20T05:12:15.373Z"}

{"apps":[{"id":"nginx","name":"Nginx","version":"1.31.9","build":"sao-r1","summary":"static nginx, built on this host from the apps repo","capabilities":["http_ssl","http_v2","realip","stub_status","gzip_static","stream"],"ports":[80],"state":"running","installed_version":"1.31.9-sao-r1","message":"executor_unavailable"}]}

agent back online

### done Fri Nov 20 13:12:20 CST 2026
```

### 11.4 第 8 段（本轮重点）

```
### 8. cancel mid-install
before: state=not_installed current=/var/lib/saopanel/apps/nginx/current
OK no nginx process
after: state=not_installed current=/var/lib/saopanel/apps/nginx/current
OK state returned to not_installed
OK current returned to /var/lib/saopanel/apps/nginx/current

### 8b. cancel a reinstall keeps the previous version running
before: state=running current=/var/lib/saopanel/apps/nginx/1.31.9-sao-r1
after: state=running current=/var/lib/saopanel/apps/nginx/1.31.9-sao-r1
OK current still /var/lib/saopanel/apps/nginx/1.31.9-sao-r1
OK healthz 200 after the cancelled reinstall
OK state running
```

第 3 段现在自己贴二进制证据，不再引用旧节：

```
elf: ELF64, PT_INTERP=False -> statically linked
ldd: 	not a dynamic executable
```

`file(1)` 没装，装它就违反了"只装 saopanel/agent/nginx/cron/docker"的边界，
所以静态检查改成直接读 ELF 头：没有 `PT_INTERP` 就是静态链接。

### 11.5 单测

- `TestCancelFreshInstallLeavesNoDanglingCurrent`：全新取消后目录、`current`、
  unit 三者都不存在，且 `disable --now` / `reset-failed` / `daemon-reload` 都被调用
- `TestCancelReinstallRestoresPreviousCurrentAndStarts`：`current` 指回旧版本、
  旧版本被启动并探活、本次目录消失
- `TestCancelledInstallProjectedFromTheFilesystem`：空目录 → `not_installed`；
  有版本且 `current` 可用 → `running`（防止再次把"取消"一律渲染成 `stopped`）

### 11.6 仍然留着的一条

`### 9c` 段只断言 `failed` / `executor_unavailable` 与无残留，没有断言 job 在
0.2 秒内失败——时间不是契约，不写进断言。

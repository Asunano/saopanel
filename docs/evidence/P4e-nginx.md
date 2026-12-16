# P4e nginx 站点 E2E 验收证据

日期：2026-12-05（UTC，18:51–18:56）
工作区：`/root/work/saopanel-git`，HEAD `9d4a759`（P4 改动仍在工作区，未提交）
宿主：Linux `6.1.0-50-cloud-amd64`，Docker 29.10.1（API 1.57）
执行：P4e 验收子智能体
新增文件：`scripts/accept-p4-nginx.sh`（755）、`docs/evidence/P4e-nginx.md`
未改 Go/前端/Docker 源/迁移；未 `git add`、未 `commit`；未覆盖 `saopanel:formal-latest`。

## 1 结论

- **真实 nginx 的站点链路已跑通**：从 `nginx:alpine` 复制 nginx 1.31.10 到
  `saopanel:formal-latest` 之上，`nginx -t` 在站点创建前后均为成功；面板
  `POST /api/v1/sites` 让 agent 渲染站点文件、执行 `nginx -t` 和
  `nginx -s reload`；`Host: nginx.test` 经宿主 `18096 -> 80` 返回
  **200 `hello-p4e`**；更新 `index.html` 并 reload 后返回
  **200 `hello-p4e-v2`**。
- 脚本结果：**35 checks / 34 PASS / 1 FAIL / 0 NOTE**，EXIT 1。唯一的 FAIL
  不是 nginx 故障，而是**创建站点的 API 前置条件与文档不一致**：按
  `docs/design/agent-api.md` §7.2，`POST /v1/sites`（集合创建）不需要
  `If-None-Match`，但当前 agent 的 `handleSiteCreate` 调用了
  `RequireSiteCreatePrecondition`，body-only 请求得到
  **428 `precondition_required`**。补 `If-None-Match: *` 后同一请求
  **201**，后续 nginx 全链路通过。详见 §5.1；本验收未改产品代码。
- **空 include 文件不可用**（按任务描述的第 4 步会失败）：当前 agent 的
  `ensureInclude` 会比对 include 内容，空文件得到 **422 `include_conflict`**。
  脚本按 `install.sh` 的生产布局写入真身
  `<root>/etc/nginx/saopanel.conf`，再建
  `/etc/nginx/conf.d/saopanel.conf -> 真身` 的软链。实测空文件被拒绝、恢复
  真身内容后 `nginx -t` 成功，详见 §5.2。
- **配置要写两份**：`panel.yaml` 的 `site:` 只是面板的部署策略；真正执行
  nginx 的是 `saopanel-agent`，它读 `etc/agent/agent.yaml`。脚本两份都写，
  并在 agent 侧把 `nginx_bin` / `include_path` 显式指向真实路径。
- 复用/重跑：默认每轮从新卷开始，成功或“有记录失败”的完整运行都会删除
  容器/卷/派生镜像；`KEEP=1` 保留三者，下一轮默认运行会先清理残留再重建。
  本轮最后已复核 `docker ps -a`、`docker volume ls`、`docker images` 均为空。
- 局限：这是**合成的发行版 nginx 布局**，不是 appstore 安装的真实 nginx 包；
  未测 TLS/证书签发、systemd、takeover、远程 agent、PHP/proxy runtime
  （清单见 §6）。

## 2 环境与镜像

| 项 | 值 |
|---|---|
| 宿主 Docker | 29.10.1，API 1.57 |
| 宿主内核 | `6.1.0-50-cloud-amd64` |
| `saopanel:formal-latest` | `sha256:1dbb243d579a83dd860bc2b96169cf352eccd012cc4f269a5eaad8c5723ffd59`，created `2026-12-05T18:46:40Z` |
| 面板运行层 | Alpine 3.20.10；`saopanel`/`www-php` 等账号已存在；`/usr/sbin` 在 PATH |
| `nginx:alpine` | `sha256:7fc0fb4af7bf006aeb31aea88069976060f8f0a0a86b667126742cc17f4e31ae`，created `2026-11-23T20:09:45Z` |
| nginx 版本 | `nginx version: nginx/1.31.10`（Alpine 3.24） |
| 派生镜像 | `saopanel:p4-nginx`，最终运行 `sha256:e212e8a490f2…`，约 124 MB |
| 端口 | 面板 `18097 -> 8080`，nginx `18096 -> 80` |
| 脚本 | `scripts/accept-p4-nginx.sh`，mode 755，`bash -n` 通过 |

> `formal-latest` 在本次工作期间被重新构建过。上面记录的是实际参与本轮
> 35 项检查的镜像 ID；复跑前请以 `docker image inspect` 为准。

## 3 方法

### 3.1 派生镜像

`saopanel:formal-latest` 不含 nginx，且本验收不访问网络。脚本生成
`.p4e-nginx/Dockerfile`，从本地 `nginx:alpine` 复制；脚本会把
`IMAGE`/`NGINX_IMAGE` 替换进 Dockerfile，下面写默认值的展开结果：

```dockerfile
FROM saopanel:formal-latest
USER root
COPY --from=nginx:alpine /usr/sbin/nginx /usr/sbin/nginx
COPY --from=nginx:alpine /usr/lib/nginx /usr/lib/nginx
COPY --from=nginx:alpine /etc/nginx /etc/nginx
COPY --from=nginx:alpine /usr/lib/libpcre2-8.so.0* /opt/p4e-nginx/lib/
COPY --from=nginx:alpine /usr/lib/libz.so.1* /opt/p4e-nginx/lib/
COPY --from=nginx:alpine /usr/lib/libssl.so.3 /usr/lib/libcrypto.so.3 /opt/p4e-nginx/lib/
COPY --from=nginx:alpine /usr/lib/libgcc_s.so.1* /opt/p4e-nginx/lib/
RUN (getent group nginx || addgroup -S nginx) \
 && (getent passwd nginx || adduser -S -D -H -G nginx nginx) \
 && mkdir -p /var/cache/nginx/client_temp /var/cache/nginx/proxy_temp \
      /var/cache/nginx/fastcgi_temp /var/cache/nginx/uwsgi_temp /var/cache/nginx/scgi_temp \
      /var/log/nginx \
 && chown -R nginx:nginx /var/cache/nginx \
 && ln -sf /dev/stdout /var/log/nginx/access.log \
 && ln -sf /dev/stderr /var/log/nginx/error.log
ENV LD_LIBRARY_PATH=/opt/p4e-nginx/lib
```

两点是刻意为之：

- **库放私有目录 + `LD_LIBRARY_PATH`**，不覆盖面板镜像自己的
  `libssl.so.3` / `libcrypto.so.3`。`ldd` 必须全部解析到
  `/opt/p4e-nginx/lib`；任一 `not found` 脚本立即报 FAIL 并停止。
- **`/var/cache/nginx/*` 和 `/var/log/nginx/*`** 是 nginx:alpine 入口脚本
  平时创建的东西；本镜像手动启动 nginx，所以由 Dockerfile 补齐。缺少
  `client_temp` 时 `nginx -t` 会直接 `mkdir() ... failed (2: No such file or
  directory)`，脚本会原样打印并停止。

实测二进制/库/账号：

```text
$ docker run --rm --entrypoint sh saopanel:p4-nginx -c 'nginx -v; ldd /usr/sbin/nginx; id nginx'
nginx version: nginx/1.31.10
	/lib/ld-musl-x86_64.so.1 (0x...)
	libpcre2-8.so.0 => /opt/p4e-nginx/lib/libpcre2-8.so.0 (0x...)
	libssl.so.3 => /opt/p4e-nginx/lib/libssl.so.3 (0x...)
	libcrypto.so.3 => /opt/p4e-nginx/lib/libcrypto.so.3 (0x...)
	libz.so.1 => /opt/p4e-nginx/lib/libz.so.1 (0x...)
	libc.musl-x86_64.so.1 => /lib/ld-musl-x86_64.so.1 (0x...)
uid=105(nginx) gid=107(nginx) groups=107(nginx)
```

### 3.2 两份配置与 include 指针

面板和 agent 是两个进程（镜像入口 `entrypoint` 同时启动
`saopanel serve` 与 `saopanel-agent`），因此配置也分两份：

```yaml
# /opt/saopanel/etc/panel.yaml
data_dir: /opt/saopanel
listen: :8080
site:
  source: agent
  nginx_bin: /usr/sbin/nginx
  site_conf_dir: /opt/saopanel/state/site-conf
  include_path: /etc/nginx/conf.d/saopanel.conf
  web_root: /opt/saopanel/www
  log_dir: /opt/saopanel/log/sites
```

```yaml
# /opt/saopanel/etc/agent/agent.yaml
data_dir: "/opt/saopanel"
server: "ws://127.0.0.1:8080/agent"
site:
  nginx_bin: /usr/sbin/nginx
  include_path: "/opt/saopanel/etc/nginx/saopanel.conf"
  site_conf_dir: "/opt/saopanel/state/site-conf"
  web_root: "/opt/saopanel/www"
  log_dir: "/opt/saopanel/log/sites"
  site_trash_dir: "/opt/saopanel/state/site-trash"
  cert_dir: "/opt/saopanel/state/certs"
  acme_root: "/opt/saopanel/state/acme"
```

原因：

- `panel.yaml` 的 `site:` 来自 `internal/config/site.go`，面板只用它做部署
  策略；**执行 `nginx -t` / `-s reload` 的是 agent**，见
  `cmd/agent/main.go:278-294` 的 `agentSiteOptions`。
- 镜像入口生成的 `agent.yaml` 不写 `nginx_bin`/`include_path`
  （`deploy/entrypoint.sh:138-145`）；`include_path` 的默认值是
  `paths.NginxInclude()` = `<root>/etc/nginx/saopanel.conf`
  （`internal/paths/paths.go:131`），不是 `/etc/nginx/conf.d/...`。
- 生产 `install.sh` 写 `<root>/etc/nginx/saopanel.conf` 真身，再建
  `/etc/nginx/conf.d/saopanel.conf -> 真身` 软链
  （`deploy/install.sh:2078-2110`）。本脚本复刻这个布局；agent 的
  `include_path` 指向真身，软链只给宿主 nginx 读。

include 真身内容必须与 `agentcore.includeBody` 逐字节一致：

```text
# Managed by saopanel; do not edit. Site files live in /opt/saopanel/state/site-conf.
include /opt/saopanel/state/site-conf/*.conf;
```

实测软链与真身：

```text
$ docker exec p4e-nginx ls -l /etc/nginx/conf.d/saopanel.conf
lrwxrwxrwx 1 root root 37 ... /etc/nginx/conf.d/saopanel.conf -> /opt/saopanel/etc/nginx/saopanel.conf

$ docker exec p4e-nginx cat /opt/saopanel/etc/nginx/saopanel.conf
# Managed by saopanel; do not edit. Site files live in /opt/saopanel/state/site-conf.
include /opt/saopanel/state/site-conf/*.conf;
```

### 3.3 运行

```bash
# 默认：新建容器 + 卷，完成/失败记录后清理；随机 admin 密码
./scripts/accept-p4-nginx.sh

# 保留派生镜像、容器和卷，便于登录/检查
KEEP=1 ./scripts/accept-p4-nginx.sh

# 保留生成的 Dockerfile 和临时日志
KEEP_TMP=1 ./scripts/accept-p4-nginx.sh

# 指定镜像/端口
IMAGE=saopanel:formal-latest NGINX_IMAGE=nginx:alpine \
HOST_PORT=18097 HOST_HTTP_PORT=18096 ./scripts/accept-p4-nginx.sh
```

环境变量：`IMAGE`、`NGINX_IMAGE`、`BUILD_IMAGE`、`CONTAINER`、`VOLUME`、
`HOST_PORT`、`HOST_HTTP_PORT`、`ENTRANCE`、`ADMIN_USER`、`ADMIN_PASS`、
`KEEP`、`KEEP_TMP`、`WAIT_SECS`、`SITE_ID`、`SITE_DOMAIN`。

## 4 结果

### 4.1 汇总

```text
$ ./scripts/accept-p4-nginx.sh
NGINX E2E FAIL (35 checks, 1 failed, 0 notes) image=saopanel:p4-nginx
cleanup: removed container p4e-nginx
cleanup: removed volume p4e-nginx-root
cleanup: removed image saopanel:p4-nginx
EXIT=1
```

| # | 步骤 | 期望 | 实际 | 判定 | 证据 |
|---:|---|---|---|---|---|
| 1 | build saopanel:p4-nginx | image built | built | PASS | from saopanel:formal-latest + nginx:alpine; id=sha256:e212e8a490f2 |
| 2 | nginx binary | nginx -v prints a version | ok | PASS | nginx version: nginx/1.31.10 |
| 3 | nginx dynamic libraries | ldd resolves the private copies | ok | PASS | libpcre2-8.so.0 -> /opt/p4e-nginx/lib/libpcre2-8.so.0;libssl.so.3 -> /opt/p4e-nginx/lib/libssl.so.3;libcrypto.so.3 -> /opt/p4e-nginx/lib/libcrypto.so.3;libz.so.1 -> /opt/p4e-nginx/lib/libz.so.1;libc.musl-x86_64.so.1 -> /lib/ld-musl-x86_64.so.1 |
| 4 | nginx account | nginx user exists | uid=105(nginx) gid=107(nginx) groups=107(nginx),107(nginx) | PASS | adduser created it in the derived image |
| 5 | nginx -t (image, empty conf.d) | syntax ok + test successful | ok | PASS | nginx: the configuration file /etc/nginx/nginx.conf syntax is ok nginx: configuration file /etc/nginx/nginx.conf test is successful |
| 6 | seed volume | panel.yaml + agent.yaml + include body + index.html | seeded | PASS | volume=p4e-nginx-root root=/opt/saopanel |
| 7 | docker run | container up | up | PASS | panel :18097 -> 8080, nginx :18096 -> 80 |
| 8 | container health | 200 + nodes_online>=1 | 200 online=1 | PASS | healthz ready, agent linked |
| 9 | nginx include pointer | /etc/nginx/conf.d/saopanel.conf -> /opt/saopanel/etc/nginx/saopanel.conf | symlink | PASS | the agent's include_path is the real file, matching install.sh |
| 10 | nginx -t (before site) | syntax ok + test successful | ok | PASS | nginx: the configuration file /etc/nginx/nginx.conf syntax is ok nginx: configuration file /etc/nginx/nginx.conf test is successful |
| 11 | start nginx master | master pid in /run/nginx.pid | pid=83 | PASS | 2026/12/05 18:55:41 [notice] 77#77: using the "epoll" event method 2026/12/05 18:55:41 [notice] 77#77: nginx/1.31.10 2026/12/05 18:55:41 [notice] 77#77: built by gcc 15.2.0 (Alpine 15.2.0) 2026/12/05  |
| 12 | HTTP before site create | not served yet | 404 | PASS | Host: nginx.test did not return the new site |
| 13 | GET /api/auth/session | 200 | 200 | PASS | setup_required=true csrf_cookie=yes |
| 14 | POST /api/auth/setup | 200 | 200 | PASS | user=admin |
| 15 | POST /api/auth/login | 200 | 200 | PASS | user=admin role=admin |
| 16 | GET /api/auth/session (authenticated) | 200 authenticated=true | 200 authenticated=true | PASS | role=admin |
| 17 | GET /api/v1/sites (before create) | 200 empty list | 200 items=[] | PASS | web_root=/opt/saopanel/www conf_dir=/opt/saopanel/state/site-conf |
| 18 | POST /api/v1/sites (body only) | 201 (agent-api §7.2: no precondition) | 428 precondition_required | FAIL | {"ok":false,"data":null,"error":{"code":"precondition_required","message":"creating a site needs If-None-Match: *","details":{"hint":"create through POST /v1/sites, or GET the id first","method":"POST","resource":"site:nginx-test"},"request |
| 19 | POST /api/v1/sites (If-None-Match: *) | 201 | 201 | PASS | workaround for the precondition finding; id=nginx-test version=1 etag="site:nginx-test:1" |
| 20 | site create payload | id/root/template/version | id=nginx-test root=/opt/saopanel/www/nginx-test template=static/1 version=1 config_version=1 | PASS | etag="site:nginx-test:1" |
| 21 | GET /api/v1/sites/nginx-test | 200 id=nginx-test | 200 | PASS | etag="site:nginx-test:1" config_version=1 |
| 22 | rendered site file | server_name/root/access_log | /opt/saopanel/state/site-conf/nginx-test.conf | PASS | bytes=608 |
| 23 | nginx -t (after create) | syntax ok + test successful | ok | PASS | nginx: the configuration file /etc/nginx/nginx.conf syntax is ok nginx: configuration file /etc/nginx/nginx.conf test is successful |
| 24 | nginx -T | dump includes the new server | ok | PASS | server_name nginx.test + root /opt/saopanel/www/nginx-test |
| 25 | agent reload | same master, new workers | master=83 workers=[131 132 ] | PASS | before=[84 85 ] |
| 26 | GET / (Host: nginx.test) | 200 hello-p4e | 200 hello-p4e | PASS | server=nginx/1.31.10 content-type=text/html |
| 27 | HTTP Server header | nginx/<version> | nginx/1.31.10 | PASS | response came from nginx, not the panel |
| 28 | Host routing (negative) | wrong Host is not the new site | 404 | PASS | Host: not-the-site.invalid did not return hello-p4e |
| 29 | site access log | at least 1 x 200 | 1 x 200 | PASS | /opt/saopanel/log/sites/nginx-test.access.log |
| 30 | update index.html | hello-p4e-v2 | written | PASS | /opt/saopanel/www/nginx-test/index.html |
| 31 | nginx -s reload | signal process started | ok | PASS | 2026/12/05 18:55:47 [notice] 224#224: signal process started |
| 32 | reload worker replacement | same master, new workers | master=83 workers=[230 231 ] | PASS | before=[131 132 ] |
| 33 | nginx -t (after update) | syntax ok + test successful | ok | PASS | nginx: the configuration file /etc/nginx/nginx.conf syntax is ok nginx: configuration file /etc/nginx/nginx.conf test is successful |
| 34 | GET / after reload | 200 hello-p4e-v2 | 200 hello-p4e-v2 | PASS | the reloaded workers serve the new bytes |
| 35 | container logs | no level=ERROR | 0 | PASS | panel and agent ran without structured errors |

> 唯一的 FAIL 是第 18 项，见 §5.1；第 19 项是同一请求补
> `If-None-Match: *` 后的 201，nginx 后续步骤全部 PASS。

### 4.2 `nginx -t`

站点创建前（空 `site-conf`）和创建后（agent 已写入 `nginx-test.conf`）
各执行一次，均为：

```text
nginx: the configuration file /etc/nginx/nginx.conf syntax is ok
nginx: configuration file /etc/nginx/nginx.conf test is successful
```

第 33 项在手动 reload 后再次执行，输出相同。

### 4.3 站点创建

请求体（脚本按任务给定字段生成，未额外加 id/name 之外的东西）：

```json
{"id":"nginx-test","name":"nginx-test","domains":["nginx.test"],"root":"/opt/saopanel/www/nginx-test","runtime":"static","template":"static","template_version":1}
```

body-only 响应（第 18 项，FAIL）：

```http
HTTP/1.1 428 Precondition Required
```

```json
{"ok":false,"data":null,"error":{"code":"precondition_required","message":"creating a site needs If-None-Match: *","details":{"hint":"create through POST /v1/sites, or GET the id first","method":"POST","resource":"site:nginx-test"},"request_id":"req_..."},"request_id":"req_..."}
```

补 `If-None-Match: *` 后（第 19 项，PASS）：

```http
HTTP/1.1 201 Created
ETag: "site:nginx-test:1"
Location: /api/v1/sites/nginx-test
```

```json
{"ok":true,"data":{"id":"nginx-test","name":"nginx-test","domains":["nginx.test"],"root":"/opt/saopanel/www/nginx-test","runtime":"static","listen":80,"version":1,"config_version":1,"etag":"\"site:nginx-test:1\"","template":"static","template_version":1,"tls":false,"force_https":false,"hsts":false,"php_version":"","upstream":"","category":"默认分类","created_at":"...","updated_at":"..."},"error":null,"request_id":"req_..."}
```

### 4.4 agent 写出的站点文件

`/opt/saopanel/state/site-conf/nginx-test.conf`（608 bytes）：

```nginx
# Generated by saopanel for site nginx-test. Do not edit: the next save replaces this file.
# The model is the row in sp_sites; this file is its rendering.
server {
    listen 80;
    server_name nginx.test;

    root /opt/saopanel/www/nginx-test;
    index index.html index.htm;

    access_log /opt/saopanel/log/sites/nginx-test.access.log;
    error_log  /opt/saopanel/log/sites/nginx-test.error.log warn;

    location / {
        try_files $uri $uri/ =404;
    }

    # Keep .git, .env and friends unreadable even when they land in the root.
    location ~ /\.(?!well-known) {
        deny all;
    }
}
```

`nginx -T` 的配置链（第 24 项）：

```text
# configuration file /etc/nginx/nginx.conf:
# configuration file /etc/nginx/mime.types:
# configuration file /etc/nginx/conf.d/default.conf:
# configuration file /etc/nginx/conf.d/saopanel.conf:
# configuration file /opt/saopanel/state/site-conf/nginx-test.conf:
    server_name nginx.test;
    root /opt/saopanel/www/nginx-test;
    access_log /opt/saopanel/log/sites/nginx-test.access.log;
```

### 4.5 首次 HTTP

```text
$ curl -H 'Host: nginx.test' http://127.0.0.1:18096/
HTTP/1.1 200 OK
Server: nginx/1.31.10
Content-Type: text/html
Content-Length: 10
ETag: "6b145c63-a"

hello-p4e
```

- 第 26/27 项：200、`Server: nginx/1.31.10`，不是面板进程。
- 第 28 项负向：`Host: not-the-site.invalid` 返回 404，未返回
  `hello-p4e`，说明 `server_name nginx.test` 确实在隔离站点。
- 第 29 项：`/opt/saopanel/log/sites/nginx-test.access.log` 中出现
  `"GET / HTTP/1.1" 200`。

### 4.6 reload 与更新

```text
$ docker exec p4e-nginx nginx -s reload
2026/12/05 18:55:47 [notice] 224#224: signal process started
```

worker 替换（master 不变）：

```text
before       master=83 workers=[84 85]
after-create master=83 workers=[131 132]
after-reload master=83 workers=[230 231]
```

更新后的响应：

```text
$ curl -H 'Host: nginx.test' http://127.0.0.1:18096/
HTTP/1.1 200 OK
Server: nginx/1.31.10
Content-Length: 13

hello-p4e-v2
```

第 34 项 PASS：reload 后新 worker 提供新的字节。第 35 项：容器日志
`grep -c 'level=ERROR'` = 0。

## 5 失败、偏差与需要知道的事实

### 5.1 F1：`POST /v1/sites` body-only 被要求 `If-None-Match`（唯一 FAIL）

- 期望：`docs/design/agent-api.md:830` 明确写“创建（`POST` 集合）不需要
  前置条件；`PUT` 创建用 `If-None-Match: *`”。
- 实际：`internal/agentcore/site_create.go:67` 在处理 POST 创建时调用
  `RequireSiteCreatePrecondition`；该函数在
  `internal/agentcore/site_precondition.go:204-224` 要求恰好一个
  `If-None-Match: *`，否则 **428 `precondition_required`**。函数注释本身也
  写的是“a PUT that asserts…”，与本调用点不一致。
- 影响：按文档实现的 API 客户端（以及本任务给定的 body-only 创建）会失败；
  面板 BFF 的白名单包含 `If-None-Match`，所以补头后能正常转发。
- 本次处理：先用 body-only 记录 FAIL，再补 `If-None-Match: *` 得到 201，
  继续验证 nginx；**未改产品代码**。建议二选一：POST 集合按文档去掉该
  前置条件，或把文档/所有调用方改成必须带 `If-None-Match: *`。

### 5.2 F2：空 include 文件 → 422 `include_conflict`（设计如此，任务第 4 步需修正）

在 KEEP=1 的容器上单独做了负向验证（不计入 35 项）：

```text
$ docker exec p4e-nginx sh -c ': > /opt/saopanel/etc/nginx/saopanel.conf'
$ # 登录后 POST 第二个站点 nginx-test2，带 If-None-Match: *
HTTP/1.1 422 Unprocessable Entity
{"ok":false,"data":null,"error":{"code":"include_conflict","message":"/opt/saopanel/etc/nginx/saopanel.conf exists and was not written by saopanel; refusing to replace it","details":{"resource":"site:nginx-test2","restored":false},"request_id":"req_..."},"request_id":"req_..."}
```

原因：`internal/agentcore/site_include.go:27-34` 会读 include 路径并与
`includeBody(confDir)` 逐字节比较；空文件不是它写的，拒绝覆盖。恢复真身内容
后 `nginx -t` 再次成功。

因此任务描述里的“创建空文件”会稳定导致站点创建失败。正确做法是：

1. 不创建该文件，让 agent 在第一次 Apply 时写入；或
2. 按 `install.sh` 写 `<root>/etc/nginx/saopanel.conf` 真身（内容见 §3.2），
   再让 `/etc/nginx/conf.d/saopanel.conf` 指向它。

本脚本采用第 2 种，且把 agent 的 `include_path` 指向真身，避免
`writeAtomic` 把软链替换成普通文件。

### 5.3 F3：配置归属（panel.yaml 不够）

任务给出的 `panel.yaml` 片段本身合法，但**不能让 agent 使用它**。agent 读
`etc/agent/agent.yaml`，并把 `config.Site` 映射为 `SiteOptions`
（`cmd/agent/main.go:278-294`）。如果只写 `panel.yaml`：

- `nginx_bin` 走默认 `"nginx"`，本镜像 PATH 含 `/usr/sbin`，仍能解析；
- `include_path` 走默认 `<root>/etc/nginx/saopanel.conf`，与
  `/etc/nginx/conf.d/saopanel.conf` 不是同一个路径；
- 若再按任务描述把 `/etc/nginx/conf.d/saopanel.conf` 写成空文件，agent 读的
  是默认真身（可能不存在而由 agent 创建），行为会与预期不同。

脚本两份都写，并在证据里保留差异，避免“配置看似生效、实际读的是另一份”。

### 5.4 F4：容器内 `nginx -t` 以 root 运行，站点日志 root:root

发行版 nginx 的 `nginxTarget` 没有 service user（`siteexec.go:73-85` 的
`namedNginx` 返回空 `user`），所以 `runTest` 不降权；本次站点日志由 root
打开，`ls -l` 为 `root root 0644`。容器内 master 也是 root，读写正常；生产
环境 systemd 单元以 `saopanel` 运行并给 `net_bind_service`，`asService` 会在
有该账号时降权测试（`siteexec.go` 的 `asService`）。这是容器布局与生产布局
的差异，不是本次 FAIL；但若在容器里把 master 改成非 root，需要同时处理 80
端口 capability 和日志属主。

## 6 未验证 / 明确不在本轮范围

- **TLS / 证书签发 / ACME**：只建了 static、HTTP、端口 80 的站点；没有
  `tls: true`、443、`force_https`/`hsts`、证书申请/续期、HTTP-01。
- **真实 appstore nginx 包**：没有 `apps/nginx/current/sbin/nginx`，未走
  `owned` 分支（`-c <dir>/conf/nginx.conf -p <dir>`）。本轮验证的是发行版布局
  的 `namedNginx`。
- **systemd**：容器内没有 unit；nginx 是脚本用
  `nginx -c /etc/nginx/nginx.conf` 手动启动的，未验证
  `systemctl start/reload`、`ReadWritePaths`、`User=saopanel` 和 capability。
- **takeover / runtime detection**：未验证面板接管宿主 nginx、Alpine
  `http.d` 指针、`nginx.conf` 备份/插入 include 等路径。
- **远程 agent**：面板和 agent 在同一容器走 `ws://127.0.0.1:8080/agent`；
  未验证跨机 WSS、节点重连、远程文件系统权限。
- **PHP / proxy runtime**：只验证 static 模板 v1；未验证 php-fpm socket、
  `proxy_pass`、上游健康检查。
- **容器重启**：nginx 是手动启动的，容器 restart 后不会自动拉起 nginx；
  未验证 entrypoint 托管 nginx 的形态。
- **nginx 动态模块**：`/usr/lib/nginx/modules` 已复制，但默认
  `nginx.conf` 不加载它们；未验证 acme/js/geoip 等模块。
- **多站点/并发**：只建一个站点；未压测 reload 竞态、多站点
  `00-common.conf`、删除/恢复/备份。

## 7 清理与复现

默认运行结束（无论 34/35 PASS 还是有记录 FAIL）都会清理：

```text
cleanup: removed container p4e-nginx
cleanup: removed volume p4e-nginx-root
cleanup: removed image saopanel:p4-nginx
```

复核：

```text
$ docker ps -a --filter name=p4e-nginx --format '{{.Names}} {{.Status}}'
(empty)
$ docker volume ls --filter name=p4e-nginx-root --format '{{.Name}}'
(empty)
$ docker images --format '{{.Repository}}:{{.Tag}}' | grep '^saopanel:p4-nginx$'
(empty)
```

`KEEP=1` 会保留三者并打印 admin 密码；下一轮默认运行会先删除残留容器/卷，
再重建。`KEEP_TMP=1` 保留 `.p4e-nginx/`（Dockerfile、临时 cookie/日志）。
若在 FAIL 中途异常退出（不是完整跑完的记录失败），脚本会保留容器/卷并打印
`docker logs` 与手动清理命令，便于定位。

复现命令：

```bash
bash -n scripts/accept-p4-nginx.sh
./scripts/accept-p4-nginx.sh
```

在 F1 未修复前，预期结果是 **34 PASS / 1 FAIL（第 18 项）**；修复后
body-only 应直接 201，预期 35 PASS。若 `nginx -t`、动态库或 `nginx` 用户
失败，脚本会打印原始输出并以非零退出，不会继续伪造 HTTP 200。

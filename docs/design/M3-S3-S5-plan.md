# M3 S3–S5 设计与交付计划

状态：**设计稿，不包含实现代码**。S3/S4/S5 各自独立分支、独立 PR、独立验收；
合并顺序固定为 **S3 → S4 → S5**，前一项未合并不开始后一项的合并。

当前基线：`master` 已包含 S2（配置版本、回收站、T6 验收）和
`site.update` 版本回读修复。本文件不改变任何现有 migration、schema 或 API。

## 1. 共同边界

- 不把 `/www` 网站源码写进版本或配置快照。
- 配置版本恢复只恢复 `site-conf/<id>.conf` 字节，不恢复 `sp_sites` 行字段。
- 所有写操作经过审批和审计；面板不执行 shell，不直接写 `/etc/nginx`。
- 站点配置仍由 agent 落盘；面板只负责模型、调度、审批和观察。
- 不把证书私钥、备份内容或日志全文放进面板日志。
- 每个功能分支从当时最新 `master` 开工；合并前 rebase 到最新 master，不 squash。
- 发现跨轨冲突时停止，不在一个分支里顺手修改另一个轨道的边界。

## 2. 共享文件与迁移顺序

### 2.1 共享文件

| 区域 | 共享文件 | 谁必须审阅 |
|---|---|---|
| 站点模型 | `internal/site/model.go`、`internal/site/store.go`、`internal/site/version.go` | S3/S4 |
| 站点模块 | `internal/modules/site/module.go`、`service*.go`、`change*.go`、`tools.go` | S3/S4/S5 |
| agent 站点 | `internal/agentcore/site*.go`、`site_types.go`、`site_include.go` | S3/S4 |
| 日志 | `internal/modules/logs/*` | S5 |
| 任务/备份 | `internal/jobs/*`、`cmd/saopanel/*` | S4/S5 |
| 前端 API | `web/src/api/site.ts`、`web/src/api/logs.ts` | 各轨道只加自己的类型/函数 |
| 前端站点页 | `web/src/views/site/detail.vue`、`ConfigTab.vue`、`components/*` | S3/S4/S5 |
| 生成资源 | `web/dist/` | 每次 UI 变更单独提交重建结果 |
| migration | `migrations/00xx_*.sql`、`migrations/migrations.go` | 各轨道只拥有自己的编号 |
| 发布 | `deploy/`、`scripts/release.sh`、`saopanel-apps` | release 轨与 S4 |

### 2.2 migration 顺序

迁移编号在分支开工时按最新 master 顺延；不允许三个分支各自占用同一编号。

| 顺序 | 分支 | migration | 内容 |
|---|---|---|---|
| 1 | `feat/m3-s3-cert` | `0016_site_certificates.sql` | 证书元数据、域名、到期时间、ACME 状态 |
| 2 | `feat/m3-s4-php-runtime` | `0017_site_php_runtime.sql` | 持久化站点 PHP 版本和 pool 标识 |
| 3 | `feat/m3-s5-logs-backup` | `0018_backup_catalog.sql` | 备份目录、来源、大小、状态、保留策略 |
| 3a | `feat/m3-s5-logs-backup` | `0019_site_upstream.sql` | 持久化 proxy 站点的 `upstream`，并由启动回填补齐旧行 |

每个 migration 必须有：

- 旧库升级测试；
- 新库初始化测试；
- 回退/失败安全说明；
- 不在迁移中写业务数据或文件。

### 2.3 合并顺序

1. S3 合并并更新 master；
2. S4 rebase 到新 master，合并；
3. S5 rebase 到新 master，合并；
4. 最后做正式 release/mirror 和跨轨回归。

## 3. S3：证书

### 3.1 范围

- lego ACME 客户端；
- HTTP-01 为默认挑战；DNS-01 只保留接口，不在 S3 实现；
- `security.acme.email` 必填；空 email 不启动签发；
- 默认使用 production directory；测试用 staging 或 Pebble，可通过
  `SAOPANEL_ACME_DIRECTORY` 覆盖 directory URL；
- Let's Encrypt staging 或 pebble 验收，不使用生产证书做测试；
- 证书落盘 `/var/lib/saopanel/certs/<domain>/`，私钥 `0600`；
- 续期检查、到期提醒；
- 强制 HTTPS、HSTS 开关；HSTS 默认关闭；
- `site.ssl.status`、`site.ssl.issue`、`site.ssl.renew` 工具；
- 站点详情证书 tab；
- 真实 `nginx -t` + reload。

只对 DNS 域名签发证书；IP 字面量返回 `tls_domain_required`，不尝试 ACME。

### 3.2 文件边界

新增：

- `internal/site/certificate.go`：证书元数据和状态类型；
- `internal/site/certificate_store.go`：证书元数据读写；
- `internal/modules/site/cert_service.go`：签发、续期、状态；
- `internal/modules/site/cert_http.go`、`tools_ssl.go`；
- `internal/agentcore/cert.go`、`cert_acme.go`：agent 侧 ACME 和文件落盘；
- `web/src/views/site/components/CertTab.vue`；
- `web/src/api/site.ts` 的证书类型和 API。

共享但只做局部扩展：

- `internal/modules/site/module.go`：路由、Start 的续期 ticker；
- `internal/agentcore/site_types.go`：证书请求/响应；
- `internal/site/templates_*.go`：TLS/HSTS 渲染；
- `web/src/views/site/detail.vue`：证书 tab。

### 3.3 证书与密钥

```text
/var/lib/saopanel/certs/<domain>/fullchain.pem   0644
/var/lib/saopanel/certs/<domain>/privkey.pem     0600
/var/lib/saopanel/acme/account.key               0600
/var/lib/saopanel/acme/challenge/                0700, transient
```

面板不读取私钥内容；状态通过 agent 返回的元数据（域名、到期、spki/sha 指纹、
签发时间、状态）读取。证书替换先写临时文件、`nginx -t` 通过后再原子替换；
失败时旧证书和旧配置继续服务。

### 3.4 HTTP-01

agent 在发证窗口内创建仅包含 challenge 的临时 include（例如
`00-acme.conf`），完成 `nginx -t` 后 reload；成功后删除临时文件并再次 reload。
挑战不得依赖面板能绑定 80 端口，也不得覆盖 blog 或其他站点配置。

### 3.5 续期与提醒

- `Start` 后做一次检查；之后每天一次（随机抖动），不在请求路径中续期。
- 到期前 30 天续期；失败保留旧证书，记录审计和日志，不 reload 失败配置。
- 到期前 14 天在 UI 和日志里提示；不发送邮件（邮件不在 S3）。

### 3.6 API、工具与 UI

```text
GET  /api/site/sites/{id}/cert
POST /api/site/sites/{id}/cert/issue
POST /api/site/sites/{id}/cert/renew
PUT  /api/site/sites/{id}/cert/settings

site.ssl.status   read
site.ssl.issue    write, approval
site.ssl.renew    write, approval
site.ssl.settings write, approval
```

UI tab 显示域名、签发状态、到期时间、最近错误、强制 HTTPS/HSTS 开关；
私钥永不显示。

### 3.7 测试与验收

- lego 用 fake issuer 测接口；pebble 做真实 HTTP-01 集成；
- 证书文件权限 `0600`；
- 过期/续期失败保留旧证书；
- HSTS 默认关闭，开启才出现在渲染结果；
- 证书 issue/renew 需要审批，审计有 actor/tool/approval；
- `nginx -t` 失败不替换证书，不 reload；
- IP 域名拒绝；
- 真实 nginx reload 后 HTTPS 200。

## 4. S4：PHP 运行时

### 4.1 范围

- `saopanel-apps` 增加官方 `php-fpm` app 包；
- 站点级 PHP 版本 + 共享 PHP 8.3 FPM pool；
- socket 路径与 PHP 模板的 `fastcgi_pass` 对接；
- 卸载 PHP 不删除站点数据；站点返回 502，而不是产生坏配置；
- `site.runtime` 工具和 UI；
- 不碰 S3 证书、不碰 S5 备份。

### 4.2 文件边界

- `saopanel-apps/apps/php-fpm/`：manifest 模板、构建、unit、pool 目录；
- `internal/site/runtime_config.go`：版本、pool、socket；
- `internal/site/model.go`：持久化字段；
- `internal/site/templates_php.go`：使用共享 PHP 8.3 socket；
- `internal/agentcore/php*.go`：pool 文件、`php-fpm -t`、启动/停止；
- `internal/modules/site/runtime*.go`、`tools_runtime.go`；
- `web/src/views/site/components/RuntimeTab.vue`、`web/src/api/site.ts`；
- migration `0017_site_php_runtime.sql`。

面板只保存 PHP 版本和共享 pool 标识；socket 和 pool 文件由 agent 创建。

### 4.3 运行时语义

- 站点行保存 `php_version`；
- **首版只做 PHP 8.3 单版本**，所有 PHP 站点共享一个 FPM pool；多版本切换后续再做；
- 首版 socket 固定为 `/var/run/saopanel/php/php-fpm83.sock`；
- PHP 站点只改 `fastcgi_pass` 到共享 socket，不改站点根/域名；
- PHP app 未安装或停止时，站点仍可渲染，请求返回 502；
- 卸载 PHP 不删 `sp_sites`、`/www` 或站点配置；重装后恢复可用；
- pool 配置变更走 agent `php.apply`，`nginx -t`/reload 仍由站点六步统一控制。

### 4.4 测试与验收

- 商店安装 php-fpm；
- 真实 PHP 页面返回 200；
- PHP 8.3 站点使用共享 socket；多版本切换留后续；
- 卸载/重装后站点和 `/www` 文件仍在；
- PHP 不在时站点请求 502，nginx 配置仍通过；
- 并发版本切换有站点锁；
- 不删站点数据，不碰证书/备份。

## 5. S5：日志与备份

### 5.1 范围

- 站点日志增量解析：状态码、Top URL/IP、按小时流量；
- 大文件只读尾部窗口，不整文件入内存；
- 本地备份/恢复/克隆；
- 存储提供者接口，v1 只实现本地；
- 磁盘水位守卫、限速、保留策略；
- 不碰 S3 证书、不碰 S4 PHP runtime。

### 5.2 文件边界

- `internal/modules/logs/parser*.go`、`rollup*.go`、`analytics_http.go`；
- `internal/backup/`：Provider 接口、本地实现、manifest、保留策略；
- `internal/jobs/backup*.go`、`restore*.go`、`clone*.go`；
- `internal/modules/site/backup*.go`、`tools_backup.go`；
- `web/src/views/site/components/LogsTab.vue`、`BackupTab.vue`；
- migration `0018_backup_catalog.sql`、`0019_site_upstream.sql`。S5 第一版不持久化日志 rollup。

### 5.3 日志解析

- 只读每个日志尾部窗口（默认 2–8 MiB），逐行增量；
- 第一次扫描只解析窗口，不读取整个文件；
- 状态码、Top URL/IP、小时流量有硬上限（例如 Top 20、24 个小时桶）；
- 20 站点连续读取时 RSS 增量 <5MB；
- 日志轮转后重新定位，不重复不丢尾。

### 5.4 备份、恢复、克隆

- 备份默认包含 `site-conf` 与 `/www/<id>`；数据库默认不包含，可由用户显式选择；
- 备份 manifest 记录站点 id、配置 sha、文件树 sha、创建时间、节点；
- 恢复先校验 manifest 和 sha，再走 agent/站点锁；
- 克隆只允许同一节点，目标 id 和域名必须重新输入确认；
- 存储提供者首版只实现本地；接口为后续 S3/WebDAV 等 provider 留位；
- 备份失败不修改原站点；恢复失败保留当前站点；
- 磁盘水位低于阈值拒绝新备份；复制限速；保留策略最后执行。

### 5.5 测试与验收

- 20 站点日志读取 RSS 增量可控；
- 备份/恢复后配置与文件逐字节一致；
- 克隆同节点成功，跨节点拒绝；
- 备份失败不破坏原站点；
- 恢复中断可重试，不覆盖正在使用的站点；
- 本地 provider 通过接口测试，未来对象存储只新增实现。

### 5.6 升级与回填

启动顺序固定为：

```text
migrations → BackfillSiteVersions → BackfillSiteUpstream → reconcile
```

- `BackfillSiteVersions` 只处理没有版本行的站点。本地面板从
  `site-conf/<id>.conf` 读取当前字节；文件读不到时写一条 `missing` 版本，
  不阻塞启动；已有版本不重复插入。
- 本地 `site-conf` 目录不存在时视为远程/agent-backed 节点，明确记录
  `skip_versions`，不把每个站点误标为 missing。
- 旧库的 `template` 列由 0015 统一默认为 `static`；回填时
  `runtime=php/proxy` 的旧行按 runtime 选择模板，避免版本行写成
  `static`。
- `BackfillSiteUpstream` 只处理 `runtime=proxy AND upstream=''` 的行，
  从当前版本 `conf` 解析唯一的 `proxy_pass`；支持
  `http://host:port` 和 `http://unix:/path:/`。它只更新索引行，
  不渲染配置、不新增版本；第二次启动应为 0 更新。
- proxy 站点在 upstream 仍为空时拒绝创建备份：
  `backup_site_incomplete`，不写 catalog，不产生半成品。

## 6. 正式 release 与 mirror

release 验证不写进功能分支，使用最新 master 的 Linux 环境：

```bash
make release VERSION=<version>
make mirror VERSION=<version>
```

- `APPS_MANIFEST_DIR` 使用 `saopanel-apps/dist/apps` 的官方 manifest；
- 包内必须有 `share/apps/nginx.yaml`，且与官方文件逐字节一致；
- 验证 `dist/SHA256SUMS`、`dist/install.sh.sha256`、`stable/SHA256SUMS`、
  `latest.txt` 和 `install.sh`；
- 不手写 manifest，不手改校验和；
- 正式发布在 Linux 流水线执行，Windows checkout 的 CRLF 规范化只用于本地验证。

## 7. 跨轨回归

每个合并点都要跑：

```text
go test ./... -count=1
lint-arch
go vet ./...
lint-web
verify-clean
make build
```

S3/S4/S5 合并后，再用真实测试机回归：

- 证书：HTTP-01 staging/pebble、nginx -t/reload、失败保留旧证书；
- PHP：真实 PHP 页面 200、共享 8.3 pool、卸载/重装；
- 日志/备份：20 站点 RSS、备份/恢复/克隆；
- 现有 blog、SpeedTest 和 `/www` 内容不受影响。

## 8. 明确不做

- 不在 S3 做 PHP-FPM、日志分析或备份；
- 不在 S4 做证书或备份；
- 不在 S5 改证书或 PHP 安装；
- 不在本计划中实现版本行 `site_json`；
- 不把 nginx 1.24 兼容性当成本轮门槛；
- 不开 M4/M5。

## 9. 已定决策

1. S3：HTTP-01 先行，DNS-01 后续；ACME email 必填；默认 production
   directory，测试用 staging/Pebble；不签 IP 证书。
2. S4：首版只做 PHP 8.3，共享 FPM pool，socket 为
   `/var/run/saopanel/php/php-fpm83.sock`；多版本后续。
3. S5：备份默认包含 `site-conf` 和 `/www/<id>`，DB 可选；克隆必须输入新
   ID/域名；首版只实现本地 provider。
4. 合并顺序固定为 S3 → S4 → S5。
5. nginx 1.24 兼容性仍不作为当前门槛，另开验证。

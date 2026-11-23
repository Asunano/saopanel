# M3 integration acceptance: 0.7.0-m3

Status: functional acceptance passed in a clean Debian 12 + systemd container.
The release and mirror artifacts were built on the Linux test host. This is
not a merge approval and `master` was not changed by this run.

The release commit is `924bcd0` (`logs: discover site logs created after
boot`), which is on `fix/m3-logs-discovery` and in PR #15. It is based on
`origin/master` `20335e1` and was not merged at the time of this run. This
matters because the release package embeds that commit; the PR must be merged
for the release commit to become part of `master`.

## 1. Release identity

The final mirror was built from a clean clone of `924bcd0`:

```text
VERSION=0.7.0-m3 COMMIT=924bcd0
BUILD_TIME=2026-11-23T12:53:55Z
```

`saopanel -version` in both acceptance containers:

```text
saopanel 0.7.0-m3 (commit 924bcd0, built 2026-11-23T12:53:55Z, linux/amd64)
```

The package contents are:

[`logs/package-contents.log`](M3-integration/logs/package-contents.log)

```text
VERSION
config.example.yaml
install.sh
saopanel
saopanel-agent
share/apps/nginx.yaml
share/apps/php-fpm.yaml
systemd/...
```

## 2. Official app manifests

The manifests were downloaded from the official `saopanel-apps` releases and
checked against `SHA256SUMS`; no manifest was hand-written and no checksum was
hand-edited.

| App | Release | Manifest SHA-256 |
|---|---|---|
| nginx | `nginx-v1.31.9-sao-r3` | `348113f73b88bbcd82235905492f0f43847c11138295981f987ad79951d1e044` |
| php-fpm | `php-fpm-v8.3.36-sao-r1` | `91484d7d69d08e52bc30ea4fbe3d4be7d4467d98fbd1b2ed4b0407ef69c6efb4` |

The package's embedded manifests have exactly those hashes:

[`logs/package-manifests.sha`](M3-integration/logs/package-manifests.sha)

The official tarballs were checked with `sha256sum -c`:

[`logs/nginx-sha256.log`](M3-integration/logs/nginx-sha256.log)
[`logs/php-fpm-sha256.log`](M3-integration/logs/php-fpm-sha256.log)

## 3. Release and mirror

Build log:

[`logs/release-final.log`](M3-integration/logs/release-final.log)

Mirror log:

[`logs/mirror-final.log`](M3-integration/logs/mirror-final.log)

The final `dist/mirror/stable` is the authoritative artifact. `make mirror`
runs `make release` again, so the earlier `release-final.log` checksums are not
the mirror checksums.

`latest.txt`:

```text
0.7.0-m3
```

`SHA256SUMS` (all three files verified with `sha256sum -c` from the `stable`
directory):

```text
3ace3100ccc48c0b9e865f47df2ad60ee53ecb4266d7b5c7c129bfdf357dcd76  saopanel_0.7.0-m3_linux_amd64.tar.gz
818561c56740ad897e4b1311aa154651e58abcff1461fb302c91e749667b0694  saopanel_0.7.0-m3_linux_arm64.tar.gz
4ab8ed96eeacb9fb90f4434a754abf12cccec52b96467f47c4fb6aa600392170  saopanel_0.7.0-m3_linux_armv7.tar.gz
```

The mirror's `install.sh` is byte-identical to the `install.sh` in all three
packages:

[`logs/install-sha256.txt`](M3-integration/logs/install-sha256.txt)

The amd64 package was installed offline into a fresh container from the mirror;
the installer reached step 12/12 and started the panel and agent units:

[`logs/offline-install.log`](M3-integration/logs/offline-install.log)

`arm64` and `armv7` were only checked as files and checksums. No arm runtime
was available.

## 4. Clean integration environment

The integration instance is a one-off container, not the existing
`0.3.0-s1` instance:

[`logs/container.txt`](M3-integration/logs/container.txt)

```text
name:      saopanel-m3-int
image:     saopanel-s4-systemd:12 (Debian 12.15 + systemd)
isolation: privileged, cgroupns=host, bridge, restart count 0
panel:     0.7.0-m3 (commit 924bcd0)
ports:     18100 panel, 15002 -> nginx 5002, 18443 -> nginx 8443
units:     saopanel, saopanel-agent, saopanel-nginx, saopanel-php-fpm active
```

The host's `0.3.0-s1` panel, `/www/blog`, SpeedTest and their nginx were not
used as the T6/M3 data source. The container has its own
`/var/lib/saopanel`, and the only bind mount is the read-only release mirror.

## 5. App store installation

Both apps were installed through the app store and are running:

[`logs/apps-after.json`](M3-integration/logs/apps-after.json)

```text
nginx   1.31.9-sao-r3   running
php-fpm 8.3.36-sao-r1   running
```

The installed units are `saopanel-nginx.service` and
`saopanel-php-fpm.service`; both are active. The panel, agent and both app
units were active at the end of the run.

### Test-only mirror deviation

The container's `/usr/share/saopanel/apps/*.yaml` are test-only variants of
the official manifests. They add a local mirror as the first entry:

```yaml
mirrors:
  - http://172.17.0.1:19001/nginx-v1.31.9-sao-r3/
  - https://gh-proxy.com/https://github.com/...
```

The package-embedded manifests are the official ones and were checked by
SHA-256. The **official URL download path was not exercised**; the app store
installation used the test-only local mirror. This must not be written as
"official URL verified".

## 6. Site runtimes

Three site runtimes were created and served through the managed nginx:

[`logs/site-static.json`](M3-integration/logs/site-static.json)
[`logs/site-php.json`](M3-integration/logs/site-php.json)
[`logs/site-proxy.json`](M3-integration/logs/site-proxy.json)

| Site | Runtime | Template | Result |
|---|---|---|---|
| `m3-static` | static | static@2 | HTTP 200, `M3-STATIC-OK` |
| `m3-php` | php 8.3 | php@2 | HTTP 200, `M3-PHP-OK 8.3.36` |
| `m3-proxy` | proxy to `127.0.0.1:18100` | proxy@2 | HTTP 200, panel HTML upstream |

Bodies:

[`logs/static-page.txt`](M3-integration/logs/static-page.txt)
[`logs/php-page.txt`](M3-integration/logs/php-page.txt)
[`logs/proxy-page.txt`](M3-integration/logs/proxy-page.txt)

## 7. Certificate

The TLS site `m3-tls` uses `s3.test` and a Pebble-issued certificate. No
public Let's Encrypt staging or production certificate was requested.

[`logs/cert-issue.json`](M3-integration/logs/cert-issue.json)

```text
status:       valid
not_before:   2026-11-23T11:24:55Z
not_after:    2027-02-21T11:24:54Z
serial:       1a55f8fc73a7a7bb
SHA-256:      966c016d842c9b33ff4243e31931d5b0b375d5b192bde110411b3f757b6fedad
renew_in_days: 89
```

The site's HTTP listener returned `301` to
`https://s3.test:8443/`; the TLS listener returned `200`:

[`logs/http-headers.txt`](M3-integration/logs/http-headers.txt)

This proves the TLS block, redirect and nginx reload path. It does not prove
public ACME issuance.

## 8. Logs

The panel discovered site logs created after boot (the `924bcd0` fix):

[`logs/log-sources-final.json`](M3-integration/logs/log-sources-final.json)

The summary and SSE tail worked for the static site:

[`logs/log-summary.json`](M3-integration/logs/log-summary.json)
[`logs/log-tail.txt`](M3-integration/logs/log-tail.txt)

The browser view showed status counts, Top URL, Top IP, hourly bytes,
User-Agent and tail lines.

20 sites with 4.2 MiB access logs each were probed through
`/api/logs/summary`; the panel RSS delta was:

[`logs/rss-final.log`](M3-integration/logs/rss-final.log)

```text
rss_before_kb=35052
rss_after_kb=36888
delta_kb=1836
```

This is below the 5 MiB acceptance bound.

## 9. Backup, restore and clone

The static site backup:

[`logs/backup-static.json`](M3-integration/logs/backup-static.json)

```text
id:            b20261123T121201b32f21bc3d53
size_bytes:    1148
sha256:        ca77f70955b5e7296979e7f458fb0bb4b98f583b194b1c0ece9b1ca535c85768
config_sha256: c585341d4754e110c312cd3d9fd0e961356018ddf4927e197f50f090fd1d8daf
files_sha256:  08476b344bb3a635c28485b2e612ba06d33dce08414eb989fa67e79d1b9f92d4
files_count:   1
db_included:   false
```

The site file was modified, then restored. The restored file SHA-256 is the
pre-change value:

[`logs/static-before.sha`](M3-integration/logs/static-before.sha)

```text
1cee949318f2da9b8f0118e1a1b66f1bf3274ed629cb159120e5d1ea30de0235  /www/m3-static/index.html
```

The clone used the backup and a new id/domain:

[`logs/clone-static.json`](M3-integration/logs/clone-static.json)

```text
m3-static-copy / m3-static-copy.test -> HTTP 200, M3-STATIC-OK
```

All site backup/restore/clone jobs succeeded; there were no failed jobs:

[`logs/jobs-summary.txt`](M3-integration/logs/jobs-summary.txt)

## 10. Browser evidence

The browser run was performed against the integration panel through a
temporary socat entry on `0.0.0.0:18103` forwarding to
`127.0.0.1:18100`. The socat was stopped after the run.

Final script result:

```json
{
  "url": "http://23.94.128.9:18103/site",
  "errors": [],
  "cert": true,
  "runtime": true,
  "logs": true,
  "backup": true
}
```

Screenshots:

- [证书 tab](M3-integration/cert-tab.png)
- [运行时 tab](M3-integration/runtime-tab.png)
- [日志 tab](M3-integration/logs-tab.png)
- [备份 tab](M3-integration/backup-tab.png)

Network HAR:

[`browser.har`](M3-integration/browser.har)

The HAR is sanitized: cookies, `Set-Cookie` and authorization headers are
removed, and static asset bodies are trimmed. It contains 101 entries and the
API responses for `/api/site`, `/api/appstore/apps`, `/api/logs`,
`/api/site/trash` and the site tabs.

### Known UI issue observed while capturing evidence

While `RuntimeTab` is loading the app list (about 1.3-1.7 s on this 1C test
box), it renders `清单未加载` and a false warning "PHP-FPM 未运行". The final
state is correct once `/api/appstore/apps` returns, and the screenshot above
waits for `运行中`. This is a transient UI defect; it is not fixed in this
release branch.

`BackupTab` also shows the empty state until its list request returns. The
screenshot waits for `可恢复`.

## 11. 0.3.0-s1 data-copy upgrade

The source instance was not modified. Its `saopanel.db` mtime is
`2026-11-23 08:52:05Z`, before the copy at 13:10Z, and the source files still
have their 2026-11-21 mtimes:

[`logs/upgrade/source-hashes.txt`](M3-integration/logs/upgrade/source-hashes.txt)

```text
4fbeacf28f00f6de2738e26ff713dcb861e42303f1569db5b0da55e2b9a9be39  /var/lib/saopanel/saopanel.db
0f867c2421309accfdeb3aaf199b034840bfcd500c057d386a6e8e92086cf94f  /var/lib/saopanel/site-conf/blog.conf
0d3325c556d34722c759507b2cdd339ef720804f18d032481a3a0b20b4cea715  /www/blog/index.html
```

The source database was at `0014_sites.sql` with `blog` and `speedtest`:

[`logs/upgrade/source-db.json`](M3-integration/logs/upgrade/source-db.json)

The copy was upgraded to `0019_site_upstream.sql`:

[`logs/upgrade/upgrade-db.json`](M3-integration/logs/upgrade/upgrade-db.json)

Startup backfill (migrations -> versions -> upstream -> reconcile):

```text
site.backfill.versions count=3
site.backfill.upstreams count=1
saopanel started ... version=0.7.0-m3 ...
```

[`logs/upgrade/upgrade-panel.log`](M3-integration/logs/upgrade/upgrade-panel.log)

Version rows:

| Site | Version | Status | Template | Config SHA-256 |
|---|---:|---|---|---|
| `blog` | 1 | current | static@1 | `0f867c242130...` |
| `speedtest` | 1 | current | static@1 | `e2a900b42f78...` |
| `legacy-proxy` | 1 | current | proxy@1 | `aeb10a1491c6...` |

API payloads:

[`versions-blog.json`](M3-integration/logs/upgrade/upgrade-versions-blog.json)
[`versions-speedtest.json`](M3-integration/logs/upgrade/upgrade-versions-speedtest.json)
[`versions-legacy-proxy.json`](M3-integration/logs/upgrade/upgrade-versions-legacy-proxy.json)

`legacy-proxy` is an explicit fixture in the copy, not a source site. The
source 0.3.0-s1 has no proxy site. Its conf was:

```text
proxy_pass http://127.0.0.1:18097;
```

After backfill the row has `upstream=127.0.0.1:18097`.

Backup and restore of `blog` and `legacy-proxy` both returned 200. The
restored file and conf hashes match the pre-restore values:

```text
0d3325c556d34722c759507b2cdd339ef720804f18d032481a3a0b20b4cea715  blog/index.html
0f867c2421309accfdeb3aaf199b034840bfcd500c057d386a6e8e92086cf94f  blog.conf
766323446e806fd1eab13d0d9e67e5e89eb29abce7914d42a0ab973918e3d060  legacy-proxy/index.html
aeb10a1491c608a5bee5a64c627e4f802566e9c2c8d6d92d79df4e7b710611fe  legacy-proxy.conf
```

[`logs/upgrade/upgrade-backup-blog.json`](M3-integration/logs/upgrade/upgrade-backup-blog.json)
[`logs/upgrade/upgrade-restore-blog.json`](M3-integration/logs/upgrade/upgrade-restore-blog.json)
[`logs/upgrade/upgrade-backup-proxy.json`](M3-integration/logs/upgrade/upgrade-backup-proxy.json)
[`logs/upgrade/upgrade-restore-proxy.json`](M3-integration/logs/upgrade/upgrade-restore-proxy.json)

The upgrade container had one environment-only failure: the bind-mounted
`/etc/saopanel/config.yaml` was `0600 root`, so the panel could not read it;
the installer restored the previous binary and left the service stopped. It
was changed to `0640 root:saopanel` and started manually; the final panel,
agent and nginx are active. The failed first attempt is kept as
[`logs/upgrade/install-first-attempt.log`](M3-integration/logs/upgrade/install-first-attempt.log)
and is not a product-code failure.

### Version restore limitation

The restore still restores only the configuration bytes. It does not restore
row fields (`template`, `runtime`, `root`, domains or upstream). In the
`legacy-proxy` copy the row still reports `template=static` after the restore,
even though the restored conf and upstream are correct. This is the known
pre-T6 limitation and is out of scope for this run.

## 12. Gates

The Linux clean-clone gate output is:

[`logs/gate.log`](M3-integration/logs/gate.log)

```text
go test -count=1 ./...   41/41 packages ok, 0 fail
make lint-arch           0 violations
go vet ./...             passed
make verify-clean        tree matches HEAD (924bcd0)
GOOS=linux make build    passed
make units-check         passed
make lint-web            0 violations
```

`pnpm typecheck` and `pnpm build` also passed locally. The local Windows
rebuild produced different Vite chunk names from the committed `web/dist`
toolchain output; no web source changed, and the release used the committed
`web/dist` in the clean Linux clone.

## 13. Explicitly unverified

- Official GitHub/gh-proxy app download: the container used the test-only
  local mirror. Only the official manifest files and tarball checksums were
  verified.
- `arm64` and `armv7` runtime: assets and checksums exist; no arm runtime was
  available.
- Public Let's Encrypt staging/production: only Pebble was used.
- Browser create/edit/delete walkthrough: T5 covered site CRUD; this run
  covered the certificate, runtime, logs and backup tabs.
- Remote-agent/multi-node backup: not in M3 scope.
- nginx 1.24 compatibility: not tested.
- The systemd containers do not permit systemd scopes; jobs ran on the
  documented rlimit fallback instead of a cgroup memory cap. This is an
  environment limitation, not a functional failure.
- The M3 test panel was exposed for the browser run through a temporary
  socat; it was stopped. The panel container itself remains on loopback for
  inspection.

## 14. Evidence index

- [Release build](M3-integration/logs/release-final.log)
- [Mirror build](M3-integration/logs/mirror-final.log)
- [Mirror checksums](M3-integration/logs/SHA256SUMS)
- [Mirror latest](M3-integration/logs/latest.txt)
- [Offline install](M3-integration/logs/offline-install.log)
- [Gate log](M3-integration/logs/gate.log)
- [Container](M3-integration/logs/container.txt)
- [App state](M3-integration/logs/apps-after.json)
- [Logs sources](M3-integration/logs/log-sources-final.json)
- [RSS](M3-integration/logs/rss-final.log)
- [Backup](M3-integration/logs/backup-static.json)
- [Restore](M3-integration/logs/restore-static.json)
- [Clone](M3-integration/logs/clone-static.json)
- [Upgrade panel](M3-integration/logs/upgrade/upgrade-panel.log)
- [Upgrade source hashes](M3-integration/logs/upgrade/source-hashes.txt)
- [Upgrade source DB](M3-integration/logs/upgrade/source-db.json)
- [Upgrade DB](M3-integration/logs/upgrade/upgrade-db.json)
- [Browser HAR](M3-integration/browser.har)

# M3 integration acceptance: 0.7.0-m3 and 0.7.1-m3

Status: functional acceptance passed in a clean Debian 12 + systemd container.
The public app mirror and the public panel mirror are live; both were used
without a test-only mirror. The RuntimeTab loading state is fixed in the
0.7.1-m3 patch release.

PR #15 was fast-forward merged; PR #16 (evidence) was rebase-merged; PR #17
(RuntimeTab fix + public mirror evidence) was fast-forward merged as the
0.7.1-m3 patch release; PR #18 (0.7.1 evidence) was fast-forward merged at
`06d1501`.

The test-host mirrors are **release candidates**, not the v1.0 production
source. No R2/S3/object-storage client or credentials were available, so the
stable object-storage/CDN mirror remains a v1.0 task.

## 1. Release identity

```text
v0.7.0-m3 -> 924bcd0   (initial M3 release)
v0.7.1-m3 -> acfb0af   (patch release: RuntimeTab + public mirror evidence)
```

The 0.7.1-m3 package binary is:

```text
saopanel 0.7.1-m3 (commit acfb0af, built 2026-11-24T00:35:04Z, linux/amd64)
```

[`public-panel-mirror/install.log`](M3-integration/public-panel-mirror/install.log)

The 0.7.0-m3 binary is kept for history:

[`public-mirror/package-version.txt`](M3-integration/public-mirror/package-version.txt)

The 0.7.1-m3 package was built from a clean clone of `acfb0af` with
`APPS_MANIFEST_DIR=/root/m3-public-apps`, so its `share/apps` manifests include
the public mirror described in section 3a.

| Item | Value |
|---|---|
| tags | `v0.7.0-m3` -> `924bcd0`; `v0.7.1-m3` -> `acfb0af` |
| master docs | `06d1501` (PR #18 merge) |
| app manifest input | `/root/m3-public-apps` (official + public mirror) |
| release package | `0.7.1-m3` (checksums in section 3) |
| panel mirror | `https://saopanel.losn.cc/saopanel/` (RC), `latest.txt` = `0.7.1-m3` |
| app mirror | `https://saopanel.losn.cc/apps/` (RC) |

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
hand-edited. The final package adds exactly one public-mirror line to each
manifest; the rest of the file, including every tarball URL, size and SHA-256,
is unchanged.

| App | Release | Manifest SHA-256 |
|---|---|---|
| nginx | `nginx-v1.31.9-sao-r3` | `348113f73b88bbcd82235905492f0f43847c11138295981f987ad79951d1e044` |
| php-fpm | `php-fpm-v8.3.36-sao-r1` | `91484d7d69d08e52bc30ea4fbe3d4be7d4467d98fbd1b2ed4b0407ef69c6efb4` |

The upstream official manifests have exactly those hashes:

[`logs/package-manifests.sha`](M3-integration/logs/package-manifests.sha)

That file records the initial official-only package. The final package's
embedded manifests are listed below.

With the public-mirror line, the packaged manifests are:

| App | Public-mirror manifest SHA-256 |
|---|---|
| nginx | `81c502a9256544e1340bada97ca34f551294bc4421aa5f6c02e1f7d31b8f0809` |
| php-fpm | `a92f1982bc128be20a0012288d23cf6271f02f5f4f5bdc9420f1e59efee04a20` |

The complete diff and hashes are:

[`public-mirror/manifest-diff.txt`](M3-integration/public-mirror/manifest-diff.txt)
[`public-mirror/manifest-sha256.txt`](M3-integration/public-mirror/manifest-sha256.txt)

The official tarballs were checked with `sha256sum -c`:

[`logs/nginx-sha256.log`](M3-integration/logs/nginx-sha256.log)
[`logs/php-fpm-sha256.log`](M3-integration/logs/php-fpm-sha256.log)

## 3. Release and mirror

### 0.7.0-m3 (initial release)

The initial official-only mirror is documented in
[`logs/release-final.log`](M3-integration/logs/release-final.log) and
[`logs/mirror-final.log`](M3-integration/logs/mirror-final.log). It was
followed by a public-mirror rebuild. The old artifact is kept on the test host
at `/root/m3-release-0.7.0-m3-official-only` for audit.

```text
0.7.0-m3 public-mirror checksums
a1779bddd19425dc62242008c0bcdf90e73a530f9d2e0315f1a8de247654cd4e  saopanel_0.7.0-m3_linux_amd64.tar.gz
f9b7b1440ee319964645cd89dd016a4cab1f4488f20943e82d585be6fc56b60d  saopanel_0.7.0-m3_linux_arm64.tar.gz
bce13da184a63cf47b95dee8b8f5ef2003b624cfc967e1f77f5934e6d49f221b  saopanel_0.7.0-m3_linux_armv7.tar.gz
```

The 0.7.0-m3 tag remains at `924bcd0`; it was not moved.

### 0.7.1-m3 (patch release)

The final `0.7.1-m3` mirror is the authoritative artifact:

[`public-panel-mirror/package.txt`](M3-integration/public-panel-mirror/package.txt)

`latest.txt`:

```text
0.7.1-m3
```

`SHA256SUMS` (all three files verified with `sha256sum -c` from the `stable`
directory):

```text
ecb1a4dbd3dc652effa4b21b9114a6e12c1f5eec20108a61e1ce3cd8d806db10  saopanel_0.7.1-m3_linux_amd64.tar.gz
d1b56e4e107b845fd5eb35f08746d9473b77c612aca67cc7a93928b13ecb847f  saopanel_0.7.1-m3_linux_arm64.tar.gz
f5c32b03f9544853f4b4e55c1556e5c5efd6115ff0c139d4e1ec4c2815d4f3e9  saopanel_0.7.1-m3_linux_armv7.tar.gz
```

The mirror's `install.sh` is byte-identical to the `install.sh` in all three
packages and to the public panel mirror's `install.sh`:

[`public-panel-mirror/install-sha256.txt`](M3-integration/public-panel-mirror/install-sha256.txt)

The amd64 package was installed from the public panel URL with the one-line
installer in section 3b. `arm64` and `armv7` were only checked as files and
checksums.

## 3a. Public app mirror

The public mirror base is:

```text
https://saopanel.losn.cc/apps/
```

The directory is `/www/saopanel-intro/apps/` on the test host and is served by
the existing `saopanel.losn.cc` 443 site; no new nginx server block was added.

It contains:

```text
nginx.yaml
php-fpm.yaml
SHA256SUMS
nginx-v1.31.9-sao-r3/nginx-1.31.9-sao-r3-linux-amd64.tar.gz
nginx-v1.31.9-sao-r3/nginx-1.31.9-sao-r3-linux-arm64.tar.gz
php-fpm-v8.3.36-sao-r1/php-fpm-8.3.36-sao-r1-linux-amd64.tar.gz
php-fpm-v8.3.36-sao-r1/php-fpm-8.3.36-sao-r1-linux-arm64.tar.gz
```

The six files were downloaded again from the public URL and checked with
`sha256sum -c`; all passed:

[`public-mirror/public-verify.txt`](M3-integration/public-mirror/public-verify.txt)
[`public-mirror/public-url.txt`](M3-integration/public-mirror/public-url.txt)

The public manifests are the official manifests plus one mirror entry. The
only diff is:

```text
+    - https://saopanel.losn.cc/apps/nginx-v1.31.9-sao-r3/
+    - https://saopanel.losn.cc/apps/php-fpm-v8.3.36-sao-r1/
```

The public manifest hashes, the official manifest hashes and the unchanged
tarball hashes are in:

[`public-mirror/manifest-sha256.txt`](M3-integration/public-mirror/manifest-sha256.txt)
[`public-mirror/manifest-diff.txt`](M3-integration/public-mirror/manifest-diff.txt)

### Public-URL installation

A fresh Debian 12 + systemd container `saopanel-m3-public` installed the
`0.7.0-m3` package:

[`public-mirror/container.txt`](M3-integration/public-mirror/container.txt)

To prove the public mirror, `github.com` and `gh-proxy.com` were pointed at
`127.0.0.1` in the container's `/etc/hosts`:

[`public-mirror/hosts.txt`](M3-integration/public-mirror/hosts.txt)

The canonical GitHub URL failed and the app store then used the public mirror.
The job logs show the canonical failure; the installs succeeded and both units
are active:

[`public-mirror/job-logs.txt`](M3-integration/public-mirror/job-logs.txt)

The container's `/usr/share/saopanel/apps` has no test-only mirror:

[`public-mirror/panel-manifests.txt`](M3-integration/public-mirror/panel-manifests.txt)

Both apps are running:

[`public-mirror/apps-after.json`](M3-integration/public-mirror/apps-after.json)

```text
nginx   1.31.9-sao-r3   running
php-fpm 8.3.36-sao-r1   running
```

The static, PHP and proxy sites all return 200 through the managed nginx:

[`public-mirror/http-checks.txt`](M3-integration/public-mirror/http-checks.txt)

```text
M3-PUBLIC-STATIC        200
M3-PUBLIC-PHP 8.3.36    200
proxy                   200 (panel upstream)
```

This test used the public mirror, not `172.17.0.1:19001` or any other
test-only mirror. The canonical GitHub/gh-proxy URL path was deliberately
blocked in this test and is not re-verified here.

The existing `saopanel.losn.cc` intro page, blog and SpeedTest were still
200 after the directory was published; the blog config and index hashes did
not change:

[`public-mirror/old-sites.txt`](M3-integration/public-mirror/old-sites.txt)

## 3b. Public panel mirror

The public panel mirror is:

```text
https://saopanel.losn.cc/saopanel/
```

It is served from `/www/saopanel-intro/saopanel/` by the same existing 443
site. It contains:

```text
install.sh
stable/latest.txt
stable/SHA256SUMS
stable/saopanel_0.7.1-m3_linux_amd64.tar.gz
stable/saopanel_0.7.1-m3_linux_arm64.tar.gz
stable/saopanel_0.7.1-m3_linux_armv7.tar.gz
```

All six public URLs returned 200 with the expected sizes:

[`public-panel-mirror/public-panel-url.txt`](M3-integration/public-panel-mirror/public-panel-url.txt)

The three packages were downloaded from the public URL and checked with
`sha256sum -c`:

[`public-panel-mirror/public-panel-verify.txt`](M3-integration/public-panel-mirror/public-panel-verify.txt)

The public `install.sh` is byte-identical to the package's `install.sh`.

### One-line public install

A fresh Debian 12 + systemd container `saopanel-m3-release` ran:

```bash
curl -fsSL https://saopanel.losn.cc/saopanel/install.sh | \
  SAOPANEL_BASE_URL=https://saopanel.losn.cc/saopanel \
  bash -s -- --tiny --port 18120 --no-secret
```

The installer log shows `stable/latest.txt` resolution, the package download
from the public URL, `sha256 : ok`, and the panel/agent start:

[`public-panel-mirror/install.log`](M3-integration/public-panel-mirror/install.log)

Installed version:

```text
saopanel 0.7.1-m3 (commit acfb0af, built 2026-11-24T00:35:04Z, linux/amd64)
```

### Store install from the public app mirror

The same container was used with `github.com` and `gh-proxy.com` pointed at
`127.0.0.1`; the app store then installed nginx and php-fpm from
`https://saopanel.losn.cc/apps/`:

[`public-panel-mirror/hosts.txt`](M3-integration/public-panel-mirror/hosts.txt)
[`public-panel-mirror/job-logs.txt`](M3-integration/public-panel-mirror/job-logs.txt)

The job logs show the canonical GitHub failure; both installs succeeded. The
container's manifests contain the public app mirror and no test-only mirror:

[`public-panel-mirror/panel-manifests.txt`](M3-integration/public-panel-mirror/panel-manifests.txt)

Both apps and all four units are active:

[`public-panel-mirror/apps-after.json`](M3-integration/public-panel-mirror/apps-after.json)
[`public-panel-mirror/runtime.txt`](M3-integration/public-panel-mirror/runtime.txt)

Site results:

```text
m3rel-static  -> 200  M3-RELEASE-STATIC
m3rel-php     -> 200  M3-RELEASE-PHP 8.3.36
m3rel-proxy   -> 200  panel upstream
```

[`public-panel-mirror/http-checks.txt`](M3-integration/public-panel-mirror/http-checks.txt)

### Intro page

`https://saopanel.losn.cc/` now says
`SAOPanel · v0.7.1-m3 preview · RC mirror`, marks the test-host mirror as a
release candidate, links to `https://saopanel.losn.cc/saopanel/` for
installation and `https://saopanel.losn.cc/apps/` for the app mirror, and has
no private GitHub link:

[`public-panel-mirror/intro.txt`](M3-integration/public-panel-mirror/intro.txt)
[`public-panel-mirror/intro.html`](M3-integration/public-panel-mirror/intro.html)

### Mirror stability

The public mirrors are hosted by the test host's existing 443 site. There is
no R2/S3/object-storage client or credential in this environment:

[`stable-mirror-probe.txt`](M3-integration/stable-mirror-probe.txt)

Therefore the test-host `https://saopanel.losn.cc/saopanel/` and
`https://saopanel.losn.cc/apps/` are **release candidates**, not the v1.0
production source. The intro page says so explicitly. A stable
object-storage/CDN mirror is a v1.0 task and is not claimed as done.

## 4. Clean integration environment

This section records the initial 0.7.0-m3 integration. The 0.7.1-m3 public
install is section 3b.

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

This section records the initial integration run. The public-mirror
acceptance is section 3a and does not use the test-only mirror described here.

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

The package-embedded manifests in this initial package were the official ones
and were checked by SHA-256. The app store installation used the test-only
local mirror. The public mirror was exercised separately in section 3a; the
canonical GitHub/gh-proxy URL path remains unverified.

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

### RuntimeTab loading-state fix

The initial run exposed a transient UI defect: while `RuntimeTab` was loading
the app list (about 1.3-1.7 s on this 1C test box), it rendered `清单未加载`
and a false warning "PHP-FPM 未运行". It is fixed in commit `ebadf5c`
(`web: keep the runtime tab honest while it loads`):

- `loading` starts true;
- the tab shows `正在检查运行时状态…` and `正在检查…` facts;
- the "PHP-FPM 未运行" warning is gated on `!loading && !error`;
- a missing manifest gets its own warning after loading.

The fix was verified with `/api/appstore/apps` delayed by 5 s:

- [Loading screenshot](M3-integration/runtime-loading.png)
- [Loaded screenshot](M3-integration/runtime-loaded.png)

The check reported `loadingOK=true`, `loadedOK=true`, `errors=[]` and the
page title shows `v0.7.0-m3-ui`.

This fix is included in **0.7.1-m3** (`v0.7.1-m3` -> `acfb0af`).
`v0.7.0-m3` remains at `924bcd0` and does not include `ebadf5c`; the old tag
was not moved.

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

The post-tag RuntimeTab fix was checked with `pnpm typecheck`, `pnpm build`
and `node web/scripts/lint-web.mjs` (0 violations). The browser check reported
`loadingOK=true`, `loadedOK=true`, `errors=[]`.

## 13. Explicitly unverified

- Official GitHub/gh-proxy app download: the container used the test-only
  local mirror in the initial run. The public mirror was verified separately
  in section 3a; the canonical GitHub/gh-proxy path was blocked there and is
  not re-verified.
- The public mirror is hosted on the test host's existing HTTPS site, not a
  CDN or an HA production mirror.
- No object-storage client or credential was available; the test-host mirrors
  are release candidates, not the v1.0 production source.
- The public panel mirror was verified at `https://saopanel.losn.cc/saopanel/`;
  arm64/armv7 panel packages were checksum-only.
- `arm64` and `armv7` runtime: the panel packages and app arm64 tarballs exist;
  no arm runtime was available.
- Public Let's Encrypt staging/production: only Pebble was used.
- Browser create/edit/delete walkthrough: T5 covered site CRUD; this run
  covered the certificate, runtime, logs and backup tabs.
- Remote-agent/multi-node backup: not in M3 scope.
- nginx 1.24 compatibility: not tested.
- The RuntimeTab fix is in `0.7.1-m3`; `v0.7.0-m3` does not include `ebadf5c`
  and was not moved.
- M4-A is a design freeze only; no M4 product code and no M4-B.
- The systemd containers do not permit systemd scopes; jobs ran on the
  documented rlimit fallback instead of a cgroup memory cap. This is an
  environment limitation, not a functional failure.
- The M3 test panel was exposed for the browser run through a temporary
  socat; it was stopped. The panel container itself remains on loopback for
  inspection.

## 14. Evidence index

- [Release build](M3-integration/logs/release-final.log)
- [Initial official-only mirror build](M3-integration/logs/mirror-final.log)
- [Initial official-only checksums](M3-integration/logs/SHA256SUMS)
- [Mirror latest](M3-integration/logs/latest.txt)
- [Final package and checksums](M3-integration/public-mirror/package.txt)
- [Public mirror verification](M3-integration/public-mirror/public-verify.txt)
- [Public manifest diff](M3-integration/public-mirror/manifest-diff.txt)
- [Public URL app install](M3-integration/public-mirror/job-logs.txt)
- [Public URL HTTP checks](M3-integration/public-mirror/http-checks.txt)
- [Public panel package and checksums](M3-integration/public-panel-mirror/package.txt)
- [Public panel URL checks](M3-integration/public-panel-mirror/public-panel-url.txt)
- [Public panel SHA256 verification](M3-integration/public-panel-mirror/public-panel-verify.txt)
- [Public panel one-line install](M3-integration/public-panel-mirror/install.log)
- [Public panel store install](M3-integration/public-panel-mirror/job-logs.txt)
- [Public panel site checks](M3-integration/public-panel-mirror/http-checks.txt)
- [Intro page after update](M3-integration/public-panel-mirror/intro.txt)
- [Object-storage probe](M3-integration/stable-mirror-probe.txt)
- [M4-A design freeze](../design/M4-A-database-readonly.md)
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
- [Runtime loading screenshot](M3-integration/runtime-loading.png)
- [Runtime loaded screenshot](M3-integration/runtime-loaded.png)

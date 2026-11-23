# M3-S5 upgrade acceptance: 0.3.0-s1 data copy

This run upgrades a **copy** of the existing 0.3.0-s1 data. The source instance
and its `/www` were not modified.

## Source and copy

- Source host: `23.94.128.9`
- Source data: `/var/lib/saopanel`
- Source schema: `schema_migrations` ended at `0014_sites.sql`
- Source sites: `blog` (static), `speedtest` (static)
- Source read: SQLite backup API in read-only mode to
  `/root/s1-upgrade/data/saopanel.db`
- Copied files: `site-conf/`, `/www/blog`, `/www/speedtest`, agent token/config
- Source hashes before/after:
  [`M3-S5-upgrade/hashes/host-source-hashes-before.txt`](M3-S5-upgrade/hashes/host-source-hashes-before.txt),
  [`M3-S5-upgrade/hashes/host-source-hashes-after.txt`](M3-S5-upgrade/hashes/host-source-hashes-after.txt)
  (both `OK`)

The 0.3.0-s1 data has no proxy site. To exercise the 0019 backfill, the copy
contains one explicit legacy fixture:

- site id `legacy-proxy`, runtime `proxy`
- `site-conf/legacy-proxy.conf` with
  `proxy_pass http://127.0.0.1:18098;`
- `/www/legacy-proxy/index.html`

This fixture exists only in the copy; it is not claimed to be part of the
source database.

## Environment

- Panel: S5 master `312ce07`, `0.6.0-s5-test`, Linux amd64.
- Container: `saopanel-upgrade-s1`, Debian 12 systemd image
  `saopanel-s4-systemd:12`, privileged/cgroup host, loopback ports:
  panel `127.0.0.1:18098`, nginx `127.0.0.1:18099`→container `80`.
- Data: bind-mounted copy at `/var/lib/saopanel`; web roots bind-mounted at
  `/www`.
- Nginx: installed through the app store from the **test-only local mirror**
  `172.17.0.1:19000` as `nginx 1.31.9-sao-r3`.

Container details:
[`M3-S5-upgrade/container.txt`](M3-S5-upgrade/container.txt).

## Startup backfill

Panel log:

```text
site.backfill.versions count=3
site.backfill.upstreams count=1
saopanel started ... version=0.6.0-s5-test ...
```

The observed order was migrations → version backfill → upstream backfill →
module/reconcile start. Full log:
[`M3-S5-upgrade/logs/upgrade-panel.log`](M3-S5-upgrade/logs/upgrade-panel.log).

## Version rows

| Site | Current version | Status | Template | Config SHA-256 |
|---|---:|---|---|---|
| blog | 1 | current | static@1 | `0f867c242130...` |
| speedtest | 1 | current | static@1 | `e2a900b42f78...` |
| legacy-proxy | 1 | current | proxy@1 | `3477f4f35a76...` |

API payloads:
[`versions-blog.json`](M3-S5-upgrade/api/versions-blog.json),
[`versions-speedtest.json`](M3-S5-upgrade/api/versions-speedtest.json),
[`versions-legacy-proxy.json`](M3-S5-upgrade/api/versions-legacy-proxy.json).

The proxy row after backfill:

```text
legacy-proxy proxy 127.0.0.1:18098 version 1
```

## Backup and restore

### blog (static)

- Backup: `200`, `state=ready`, 1 file, SHA-256
  `f7333b344d72...`, config SHA-256 `0f867c242130...`
- Mutated `/www/blog/index.html`, then restore with `confirm=blog`: `200`
- Restored file SHA-256 and config SHA-256 equal the pre-mutation values
- Site version moved 1 → 2

Payloads:
[`backup-blog.json`](M3-S5-upgrade/api/backup-blog.json),
[`restore-blog.json`](M3-S5-upgrade/api/restore-blog.json).

### legacy-proxy (proxy)

- Backup: `200`, `state=ready`, config SHA-256 `3477f4f35a76...`
- Mutated `/www/legacy-proxy/index.html`, then restore with
  `confirm=legacy-proxy`: `200`
- Restored file and `legacy-proxy.conf` hashes equal the pre-mutation values
- Upstream remained `127.0.0.1:18098`; site version moved 1 → 2

Payloads:
[`backup-proxy.json`](M3-S5-upgrade/api/backup-proxy.json),
[`restore-proxy.json`](M3-S5-upgrade/api/restore-proxy.json).

Nginx `-t` after the app install and restores:

```text
nginx: the configuration file ... syntax is ok
nginx: configuration file ... test is successful
```

Full hash checks and nginx output:
[`M3-S5-upgrade/logs/nginx-and-copy-hashes.txt`](M3-S5-upgrade/logs/nginx-and-copy-hashes.txt).

## Explicit limits

- The source 0.3.0-s1 database had no proxy site; `legacy-proxy` is a
  synthetic copy fixture for the upstream backfill path.
- Nginx was installed from the test-only local app mirror; the official
  release URL was not used for this upgrade run.
- This was an API/curl acceptance, not a browser walkthrough.
- The original 0.3.0-s1 panel, nginx, `/www/blog`, `blog.conf` and data were
  left running/untouched. Only the copied data was upgraded.

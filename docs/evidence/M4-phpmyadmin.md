# phpMyAdmin Web App: acceptance evidence

Date: 2026-11-26
Branch: `feat/phpmyadmin-webapp`
Code under test: `ba088c8` (after the size-gate refactor; no behaviour change)
Docs commit: `06dd35b`
Panel PR: #29
Apps packaging PR: `saopanel-apps#4`

## 1. Environment

- Disposable Debian 12 + systemd container `saopanel-pma-clean`, privileged,
  cgroup namespace host, isolated data/rootfs.
- Panel: `127.0.0.1:18200` in the container, published on the test host's
  loopback only.
- Site nginx: HTTP `5002` -> host `127.0.0.1:15040`; TLS `8443` -> host
  `127.0.0.1:18483`.
- Pebble: ACME `127.0.0.1:14000`, management `127.0.0.1:15000`, DNS helper
  `127.0.0.1:8053`, HTTP-01 validation port `5002`. The DNS helper's own HTTP
  listeners were disabled so it could not occupy the site port.
- Test domain: `pma.test` -> `127.0.0.1` (container `/etc/hosts` and Pebble
  DNS).
- MySQL 8.4 at host `13307` (bridge-only socat to `127.0.0.1:13306`), Postgres
  16 at host `15433`, and a real SQLite file under the panel data directory.
- Existing `0.3.0-s1`, blog and SpeedTest services were not touched.

## 2. App package and mirror

phpMyAdmin 5.2.2 was packaged by `apps/phpmyadmin/build.sh` and
`apps/phpmyadmin/release.sh` in `saopanel-apps`:

- build: `sao-r1`
- amd64: 13,840,768 bytes, sha256
  `b0fe040cef07b1621d353251f98c9b0870e201e9d7554bea4dc8d42f2352da73`
- arm64: 13,840,771 bytes, sha256
  `aaff2462844c55dc29ecdeced1801e117dfca34051b1b17ff23ec924ebc72bd6`
- manifest: `https://saopanel.losn.cc/apps/phpmyadmin.yaml`
- artefacts:
  `https://saopanel.losn.cc/apps/phpmyadmin/5.2.2-sao-r1/`

The amd64 and arm64 tarballs contain the same architecture-independent payload;
both are listed and checksummed so the existing per-architecture manifest shape
does not need a special case. The arm64 artefact was not executed.

The public mirror is the test machine, not a CDN or an HA production source.

## 3. Clean-room result

Commands were driven from the host against the panel API and the published
ports. The full output is in `logs/M4-phpmyadmin-accept.log`.

Passed:

1. Installed nginx `1.31.9-sao-r3` and PHP-FPM `8.3.36-sao-r3` from the public
   app mirror; both units active.
1a. Created a separate `phpcheck` PHP site and served a real `index.php`
   through PHP-FPM: HTTP `200`, body `php-ok` (see
   `logs/M4-phpmyadmin-php-page.log`).
2. Installed phpMyAdmin from the public app mirror with domain `pma.test`.
   App state became `running`, URL `https://pma.test:8443/`.
3. HTTPS without basic auth returned `401`; with the one-time credential
   returned `200` and the phpMyAdmin page.
4. HTTP returned `301` to HTTPS. A nonexistent ACME challenge path returned
   `404`, proving it is outside basic auth and the redirect.
5. `/www/phpmyadmin/index.php` and `config.inc.php` exist.
   `blowfish_secret` and `htpasswd` are mode `0600`.
   `config.inc.php` contains no database user, password or DSN.
6. Logged in to phpMyAdmin with a real MySQL account entered in the phpMyAdmin
   form (`pma_test`) and opened the `appdb` database page. The panel never
   received that database password.
7. Database module list shows `webapp_url` for the read-only MySQL source and
   no `webapp_url` for Postgres or SQLite sources.
8. Uninstall removed the app state and the site row, and kept
   `/www/phpmyadmin` and the site-conf snapshot. See
   `logs/M4-phpmyadmin-accept.log`.
9. Failure rollback: with Pebble stopped, install returned `500`; no site row,
   no `site-conf/phpmyadmin.conf` and no `/www/phpmyadmin` remained. Restarting
   Pebble and reinstalling produced HTTPS `200`. See
   `logs/M4-phpmyadmin-failure.log`.

## 4. Gate

Linux `golang:1.23` host (`/root/pma-src` at `ba088c8`):

- `go test ./...` PASS
- `make units-check` PASS
- `make lint-arch` 0 violations
- `go vet ./...` PASS
- `make verify-clean` PASS
- `make build` PASS
- `make verify-version` PASS

Web on Windows development host (no Node on the Linux test host):

- `pnpm typecheck` PASS
- `pnpm build` PASS (the resulting `web/dist` is in the first app commit)
- `node web/scripts/lint-web.mjs` 0 violations

Log: `logs/M4-phpmyadmin-gate.log`.

## 5. Unverified

- No browser UI walkthrough for the app-store Web App modal or the database
  page link: this environment has no Chromium/Playwright and the test host has
  too little free disk to install one. The functional HTTPS/basic-auth,
  phpMyAdmin login and database browse were verified with HTTP requests, not a
  browser screenshot.
- arm64 phpMyAdmin artefact: checksum and manifest entry only; not executed.
- Let's Encrypt production/staging: not used. Acceptance used Pebble only.
- MariaDB 11: not separately tested. MySQL 8.4 and Postgres 16 were used.
- The public mirror is the test machine, not a stable object-storage/CDN
  source.
- The browser UI for the new phpMyAdmin/appstore screens remains unverified
  visually; all API and type/build checks passed.

## 6. Evidence files

- `logs/M4-phpmyadmin-accept.log`
- `logs/M4-phpmyadmin-failure.log`
- `logs/M4-phpmyadmin-gate.log`
- `logs/M4-phpmyadmin-app-build.log`
- `logs/M4-phpmyadmin-php-page.log`


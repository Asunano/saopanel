# phpMyAdmin Web App: design

Status: design only. No product code in this document. It assumes the M4
database management gate and the `php-fpm-v8.3.36-sao-r2` package.

## 1. Goal

Install phpMyAdmin as a managed PHP site from the app store, expose it only to
the panel administrator, and keep database passwords out of the panel and the
browser.

The database module does not proxy phpMyAdmin and does not log anyone in. It
only shows an “打开 phpMyAdmin” link for MySQL/MariaDB sources once the Web App
is installed and has a URL. PostgreSQL and SQLite get no phpMyAdmin entry.

## 2. Ownership

| Component | Owns |
|---|---|
| appstore | manifest, download/verify, install/remove job |
| site module | site row, nginx server block, TLS, reload |
| database module | “open” link, source engine check |
| phpMyAdmin Web App | PHP files, `config.inc.php`, blowfish secret |

The appstore must not import the site module. The composition root provides a
small `WebAppInstaller` interface:

```go
EnsureWebApp(ctx context.Context, spec WebAppSpec) (WebAppURL, error)
RemoveWebApp(ctx context.Context, siteID string) error
```

`WebAppSpec` carries the site id, domains, root, PHP runtime id, TLS mode and
the basic-auth credential file. The site module creates the site, renders the
PHP config, runs `nginx -t` and reloads. A failure rolls the site and files
back; a half-installed Web App is not left registered.

## 3. Package shape

```text
phpmyadmin/
  index.php ...            upstream phpMyAdmin files
  config.inc.php           generated at install, never shipped
manifest.json              id/version/build/arch
```

The app manifest adds a Web App kind:

```yaml
id: phpmyadmin
name: phpMyAdmin
kind: webapp
runtime: { php: php-fpm, site: php }
web:
  root: /www/phpmyadmin
  auth: basic
  tls: required
  hsts: false
  admin_only: true
```

The tarball contains no credentials and no `config.inc.php`.

## 4. Install flow

1. App store downloads the pinned phpMyAdmin tarball, verifies sha256 and
   unpacks it into the app payload directory.
2. It generates a random 32-byte `blowfish_secret`, writes
   `<data>/webapps/phpmyadmin/blowfish_secret` with `0600`, and renders
   `config.inc.php` with:

```php
$cfg['blowfish_secret'] = '<generated>';
$cfg['Servers'][1]['host'] = '127.0.0.1';
$cfg['Servers'][1]['port'] = '<mysql-port>';
$cfg['Servers'][1]['auth_type'] = 'cookie';
$cfg['Servers'][1]['AllowNoPassword'] = false;
```

   No database user or password is written. phpMyAdmin uses cookie auth, so
   the operator enters the database password into phpMyAdmin directly.
3. The appstore calls `EnsureWebApp`: a PHP site is created with the generated
   root, HTTPS required and HTTP → HTTPS, HSTS off. A random basic-auth user
   and password are generated; the password is written `0600` and shown once
   in the install result, never in logs/audit.
4. `nginx -t` succeeds, nginx reloads, and the app store records the site URL.
5. The database list shows “打开 phpMyAdmin” only for MySQL/MariaDB sources.

## 5. Security rules

- Panel admin role is required to install, open or remove the Web App.
- The site is not anonymous: `auth_basic` is enabled by default and the
  credential is generated, not user-chosen.
- HTTPS is mandatory; HSTS remains off until the operator enables it.
- No database password, DSN, admin DSN or blowfish secret is returned by the
  database API, stored in `sp_database_sources`, written to audit or included
  in job argv.
- `blowfish_secret` is `0600` under the panel data dir; it is not committed,
  not in the tarball and not shown in the UI after install.
- The install uses the same domain/certificate flow as any PHP site. It does
  not reuse the panel's own certificate or session.
- Uninstall removes the Web App site and payload but keeps `/www` and
  `site-conf` snapshots until the operator confirms; database data is never
  touched.
- Optional IP allowlist may be added later; it is not the only authentication.

## 6. API and UI

App store:

```text
POST /api/appstore/apps/phpmyadmin/install
POST /api/appstore/apps/phpmyadmin/remove
```

Database list:

```text
GET /api/database/databases
  -> each MySQL/MariaDB source may carry webapp_url
```

UI:

- app store card shows install state, URL and the one-time basic-auth
  credential;
- database source card shows “打开 phpMyAdmin” only when the engine is
  MySQL/MariaDB and `webapp_url` is present;
- no modal asks for a database password; the database module never stores one
  for this feature.

## 7. Acceptance

- Install from the official app mirror with the pinned phpMyAdmin tarball.
- `https://<site>/` returns 200; HTTP returns 301.
- The basic-auth prompt appears; wrong credentials are rejected.
- Login to MySQL/MariaDB works with a real database account entered in
  phpMyAdmin.
- `blowfish_secret` exists with mode `0600`; no DB password is present in the
  panel data dir, API response, audit or logs.
- PostgreSQL and SQLite sources have no phpMyAdmin link.
- Uninstall removes the site and keeps `/www` and existing databases.
- A failed install leaves no site row, no nginx include and no half-unpacked
  payload.

## 8. Out of scope

- automatic login or password injection;
- storing database passwords for phpMyAdmin;
- exposing phpMyAdmin anonymously to the public internet;
- Postgres phpMyAdmin (Adminer/pgAdmin is a later design);
- phpMyAdmin for SQLite;
- table/row editing inside the panel.

## 9. v1 implementation notes

The shipped vertical slice keeps the design's ownership boundary and makes the
following concrete choices:

- The manifest uses `kind: webapp` plus `web`:

```yaml
kind: webapp
web:
  root: /www/phpmyadmin
  auth: basic
  tls: true
  hsts: false
  admin_only: true
  php_version: "8.3"
```

  The package has no `runtime.executable` and no unit; `runtime` is reserved for
  service packages.
- The downloaded tarball contains `payload/` and `manifest.json`. The panel
  verifies and unpacks it under
  `<apps>/<id>/<version>-<build>/payload`, then the agent copies it into the
  site root through `site.webappStage`. The copy is staged and renamed; a root
  without the panel's marker is never replaced.
- The site is rendered from `php-webapp@2`, a PHP template that adds
  `auth_basic` and `auth_basic_user_file` inside the application and PHP
  locations. The ACME challenge location stays outside auth.
- `<data>/webapps/<id>/` holds `htpasswd`, `blowfish_secret`, `webapp.json`
  and the PHP temp directory. The htpasswd and secret files are `0600`; the API
  returns the generated basic-auth password only in the install response.
- The panel renders `config.inc.php` with cookie auth and a host/port only.
  It never renders a database user, password or DSN.
- Install is synchronous in the app-store request because it also creates the
  site and issues the certificate. The app card records `installing` and then
  `running`; the site module's normal six-step change remains the only writer
  of nginx configuration.
- A failed certificate or site step removes the site row, the nginx file and
  the staged root. Uninstall removes the site and payload but keeps `/www` and
  the site-conf snapshot in the trash.

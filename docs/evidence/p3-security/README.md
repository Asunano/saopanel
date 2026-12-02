# P3 security + system UI verification

Date: 2026-12-02 (Asia/Shanghai)

## Information architecture

The security page now has six primary categories. Each category keeps its
sub-pages behind a second, lighter segmented tab bar:

| Primary tab | Secondary tabs |
| --- | --- |
| 总览 | — |
| 访问控制 | 入口门禁 / SSH 加固 / IP 白名单 / 登录会话 |
| 边界防护 | 防火墙 / 端口暴露 |
| 证书资产 | 证书 / 磁盘与资源 |
| 审计事件 | 安全发现 / 操作审计 |
| 系统加固 | 基线检查 / SSH 加固详情 |

URL state is `?tab=<primary>&sub=<secondary>`. The previous flat keys
(`ssh`, `firewall`, `ports`, `whitelist`, `sessions`, `audit`, `assets`,
`entrance`) are still accepted and rewritten to the canonical pair.

## Behaviour changes

- The IP allowlist tab is read-only and links to `设置 → 访问与网络`. It no
  longer echoes a whole settings object back, so it cannot roll back TLS,
  Docker or log-level changes made in another tab.
- The login-session tab is a read-only summary. Two-factor setup and session
  revocation stay in `设置 → 账户安全`.
- The overview no longer repeats the same risk signal in a "next steps" card
  and a full findings table. It shows risk counters, the protection matrix and
  the five most recent findings; the complete table lives under
  `审计事件 → 安全发现`.
- Unreadable collectors are displayed as `未审计`/`不可用`, never as a green
  "通过".
- Mobile findings drop the separate source column and show the source inside
  the finding cell, so the table no longer needs a hidden horizontal scroll.
- System service/process lists now keep their work surface at viewport height
  and pin the footer to the bottom of the card.

## Verification

Commands run in `saopanel/web`:

```text
pnpm typecheck                     PASS
node scripts/lint-web.mjs          PASS (0 violations)
node --test scripts/*.test.mjs     195 / 196 pass
```

The only failure is `scripts/cron-ui.test.mjs:67`, which asserts the old static
`:scroll-x="1116"` in the cron page (another work package changed it to a
responsive value). Security/system suites pass 46/46.

Playwright matrix against the test machine data (real `ui-review` API data):

- 1920×1080, 1366×768, 390×844
- 13 security routes + 3 system routes per viewport = 48 runs
- 0 page errors, 0 horizontal page overflow, all markers present
- 8/8 legacy flat security URLs redirected to the expected `tab` + `sub`
- System services shows the expected `systemd 不可用` state on the container
  instance (HTTP 503); the page renders its error/empty state instead of
  breaking.

Screenshots are in this directory:

- `1920-security-overview.png`
- `1920-access-entrance.png`, `1920-access-ssh.png`,
  `1920-access-whitelist.png`, `1920-access-sessions.png`
- `1920-edge-firewall.png`, `1920-edge-ports.png`
- `1920-assets-certs.png`, `1920-assets-resources.png`
- `1920-audit-findings.png`, `1920-audit-trail.png`
- `1920-hardening-baseline.png`, `1920-hardening-ssh.png`
- `1920-system-overview.png`, `1920-services.png`, `1920-processes.png`
- corresponding `1366-*` and `390-*` captures for the key pages
- `report.json` contains the per-route result matrix

## Cleanup

The temporary `p3-review` account and its sessions were removed after the
matrix run. The live database is back to `admin` and `ui-review`; the `admin`
password was not changed. No source or release artifact was committed.

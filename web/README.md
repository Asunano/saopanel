# web — saopanel UI

Vue 3 + Vite + TypeScript + Naive UI. The build output (`dist/`) is embedded
into the Go binary by `web/embed.go`, so a release has no external assets.

## Build

```bash
make web          # pnpm install + vite build → web/dist
make build        # embeds dist into bin/saopanel
```

`web/dist` is committed on purpose: `make build` works on a machine without
Node, and a binary can always be traced back to the exact assets it shipped.
Rebuild and commit `dist/` whenever `src/` changes.

## Rules this app follows

- **No hard-coded menu.** Navigation, titles, icons, groups and order all come
  from `GET /api/modules`, which projects the Go registry. A disabled module
  disappears from the menu without a frontend change.
- **No external resources.** No CDN, no web fonts, no analytics. The CSP is
  `default-src 'self'`; the only relaxations are `style-src 'unsafe-inline'`
  (Naive UI injects component CSS at runtime) and `img-src data:`.
- **One chart-free dashboard.** Load/memory/disk use CSS bars, not a chart
  library, to stay under the 3MB binary budget.
- **Mobile first.** The acceptance target is a phone on a 1C1G box: two cards
  per row at 390px, the sidebar becomes a drawer under 900px.

## Dev server

```bash
pnpm dev          # http://127.0.0.1:5173, proxies /api to :8080
```

Run the panel with `-dev` (dev build) to skip login while iterating.

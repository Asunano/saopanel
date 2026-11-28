# web — saopanel UI

Vue 3 + Vite + TypeScript + Arco Design Vue. The build output (`dist/`) is
embedded into the Go binary by `web/embed.go`, so a release has no external
assets.

## Build

```bash
make web          # pnpm install + vite build → web/dist
make build        # embeds dist into bin/saopanel
node web/scripts/lint-web.mjs   # component-library and layout rules
```

`web/dist` is committed on purpose: `make build` works on a machine without
Node, and a binary can always be traced back to the exact assets it shipped.
Rebuild and commit `dist/` whenever `src/` changes.

## The UI layer

Arco's default theme is the design. Nothing in this project recolours it:

- `src/components/ui/` holds the only components that know Arco exists. Each
  one forwards props, slots and events and adds no style of its own.
- `src/tokens.ts` owns the spacing and type scale (`SPACE`, `FONT`, `PAGE`).
  It publishes them as CSS variables, and `lint-web` rejects any other px in a
  padding/margin/gap/font-size declaration.
- `ListPage`, `FormPage`, `DetailPage` are the only page skeletons. A view
  fills slots; it never lays out its own header, toolbar or action bar.
- `ui.yaml` page types map through `components/ui/templates.ts`
  (`list | form | detail` → the three skeletons).
- Dark mode is `<body arco-theme="dark">`, Arco's own switch. There is no
  palette file and no theme override object in the tree.

`node web/scripts/lint-web.mjs` enforces seven rules (no `naive-ui`, no
`themeOverrides`, no `.arco-` selectors, no inline styles in views, no
`!important`, token-only spacing, 400-line/200-line budgets) plus one guard:
only `components/ui` may import Arco.

## Rules this app follows

- **No hard-coded menu.** Navigation, titles, icons, groups and order all come
  from `GET /api/modules`, which projects the Go registry. A disabled module
  disappears from the menu without a frontend change.
- **No external resources.** No CDN, no web fonts, no analytics. The CSP is
  `default-src 'self'`; the only relaxations are `style-src 'unsafe-inline'`
  (Vue and Arco bind a few style attributes) and `img-src data:`.
- **One chart-free dashboard.** Load/memory/disk use Arco's progress bar, not a
  chart library, to stay inside the binary budget.
- **Mobile first.** The acceptance target is a phone on a 1C1G box: the sidebar
  becomes a drawer under 900px, the fact block collapses to one column.

## Messages: toast or inline

One rule decides it: **a message about something the user just did is a toast;
a message about the state of the thing they are looking at stays inline.**

| Situation | Where | Why |
|---|---|---|
| An action succeeded or failed (save, delete, start, stop, register, import, restore) | `reportError(e)` / `toast.success(...)` | It is about one click. Embedding it pushes the form down and the message outlives the moment it describes. |
| The page or a panel could not load at all | inline (`ListPage :error`, `UiAlert type="error"`) | There is no content to show; a toast that disappears leaves an empty page with no explanation. |
| A prerequisite or a standing state ("management not enabled", "deleting is irreversible", "stream reconnecting") | inline `UiAlert type="info"|"warning"` | It describes the current situation, not a moment. It must be readable at any time. |
| One form field is wrong | inline, next to the field | The message belongs to the input it is about. |
| Credentials rejected on the login/setup page | inline | The user is looking at the form and will retype in it. |

`reportError` lives in `components/ui/toast.ts`: it takes whatever an api call
threw (each module's client throws `{code, message}`), formats it as
`code: message`, shows one toast and returns the text.

## Dev server

```bash
pnpm dev          # http://127.0.0.1:5173, proxies /api to :8080
```

Run the panel with `-dev` (dev build) to skip login while iterating.

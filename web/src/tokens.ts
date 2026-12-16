// Design tokens. These are the only spacing and type numbers a page may use;
// lint-web rejects any other px value in a padding/margin/gap/font-size
// declaration, which is what keeps seven pages from inventing seven rhythms.
//
// The numbers are published as CSS custom properties by applyTokens(), so a
// stylesheet never repeats them — `var(--sp-16)` and `SPACE[3]` are the same
// value by construction, not by convention.

export const SPACE = [4, 8, 12, 16, 24, 32] as const

// The panel ships no webfont: no @font-face, no .woff in the bundle, and the
// CSP forbids a CDN. Both stacks therefore name fonts the host already has, so
// the first paint and the finished page use the same typeface on every OS.
//
// Arco's own reset asks for "Inter" first. That name is never downloaded here,
// which means machines that happen to have Inter installed render text
// differently from machines that do not — hence the explicit override below.
export const FONT_SANS =
  "system-ui, -apple-system, 'Segoe UI', 'PingFang SC', 'Hiragino Sans GB', 'Microsoft YaHei', 'Noto Sans CJK SC', 'Helvetica Neue', Arial, sans-serif"
export const FONT_MONO =
  "ui-monospace, SFMono-Regular, 'SF Mono', Menlo, Consolas, 'Liberation Mono', monospace"
export const FONT = {
  metric: 28,
  hero: 24,
  page: 20,
  section: 16,
  body: 14,
  hint: 12,
  table: 13,
} as const
// Work surfaces use the whole content pane. Forms stay readable, so only the
// form layout keeps a fixed cap instead of centring every page at 1920px.
export const PAGE = { maxWidth: '100%', formWidth: 960 } as const
export const LAYOUT = { sider: 208, rail: 64, topbar: 56 } as const
export const DENSITY = {
  rowHeight: 44,
  tableHeaderHeight: 40,
  controlHeight: 32,
  controlHeightSmall: 28,
  tagHeight: 20,
  tableFont: FONT.table,
  pageGap: 16,
  pagePadding: 24,
  pageTabsHeight: 52,
} as const
export const SCROLLBAR = { size: 8, radius: 4 } as const

// Geometry that repeats is a decision, not data: a width or height used three
// times or more becomes one of these, so "220px" cannot drift to "224px" in one
// page. Values are the ones the panel already used — this scale is a snapshot,
// not an aspiration.
export const SIZE = [18, 20, 48, 64, 96, 120, 140, 150, 160, 180, 200, 220, 240, 260, 280, 300, 320, 360, 420, 480, 560] as const

// The stacking ladder. Every value here already existed in the stylesheets; the
// names make a new z-index a decision about the layer it joins, and keep the
// whole ladder readable in one file. Collapsing the near-duplicates (5/6,
// 30/31, 60/70) needs a stacking-context audit and is deliberately not done.
export const Z = {
  raised: 1,
  local: 2,
  sticky: 3,
  tabs: 5,
  lift: 20,
  popover: 30,
  popoverTop: 31,
  scrim: 40,
  sider: 50,
  drawer: 60,
  topmenu: 70,
  console: 80,
  skip: 100,
  menu: 1000,
  appDrawer: 1100,
  palette: 1200,
} as const

// Six elevations plus two state rings. A shadow is no longer a number a page
// invents: a floating surface picks a rung, and dark mode re-points the rungs in
// styles.css instead of every component carrying its own rgba.
export const SHADOW = {
  card: '0 1px 2px rgba(16, 24, 40, 0.04), 0 1px 3px rgba(16, 24, 40, 0.06)',
  cardHover: '0 6px 18px rgba(16, 24, 40, 0.08), 0 1px 3px rgba(16, 24, 40, 0.05)',
  raised: '0 2px 8px rgba(16, 24, 40, 0.06), 0 1px 2px rgba(16, 24, 40, 0.04)',
  tooltip: '0 8px 24px rgba(0, 0, 0, 0.14)',
  menu: '0 10px 28px rgba(0, 0, 0, 0.12)',
  overlay: '0 18px 48px rgba(0, 0, 0, 0.18)',
  // The auth card is the only surface that sits alone on an empty page, so it
  // takes the overlay geometry with a quarter of the density.
  overlaySoft: '0 18px 48px rgba(0, 0, 0, 0.08)',
  drawer: '-8px 0 28px rgba(0, 0, 0, 0.14)',
  focusRing: '0 0 0 3px rgba(var(--primary-6), 0.18)',
  statusRing: '0 0 0 4px rgba(var(--success-6), 0.14)',
} as const

export type Space = (typeof SPACE)[number]

/** The px numbers allowed in a spacing declaration (lint-web reads the same list). */
export const SPACE_PX: readonly number[] = SPACE
/** The px numbers allowed in a font-size declaration. */
export const FONT_PX: readonly number[] = Object.values(FONT)

export function applyTokens(): void {
  const style = document.documentElement.style
  for (const value of SPACE) style.setProperty(`--sp-${value}`, `${value}px`)
  style.setProperty('--fs-page', `${FONT.page}px`)
  style.setProperty('--fs-hero', `${FONT.hero}px`)
  style.setProperty('--fs-metric', `${FONT.metric}px`)
  style.setProperty('--fs-section', `${FONT.section}px`)
  style.setProperty('--fs-body', `${FONT.body}px`)
  style.setProperty('--fs-hint', `${FONT.hint}px`)
  style.setProperty('--fs-table', `${FONT.table}px`)
  style.setProperty('--row-height', `${DENSITY.rowHeight}px`)
  style.setProperty('--table-header-height', `${DENSITY.tableHeaderHeight}px`)
  style.setProperty('--control-height', `${DENSITY.controlHeight}px`)
  style.setProperty('--control-height-sm', `${DENSITY.controlHeightSmall}px`)
  style.setProperty('--tag-height', `${DENSITY.tagHeight}px`)
  style.setProperty('--table-font', `${DENSITY.tableFont}px`)
  style.setProperty('--page-gap', `${DENSITY.pageGap}px`)
  style.setProperty('--page-padding', `${DENSITY.pagePadding}px`)
  style.setProperty('--page-max', PAGE.maxWidth)
  style.setProperty('--page-form', `${PAGE.formWidth}px`)
  style.setProperty('--page-tabs-height', `${DENSITY.pageTabsHeight}px`)
  style.setProperty('--sider-w', `${LAYOUT.sider}px`)
  style.setProperty('--sider-rail-w', `${LAYOUT.rail}px`)
  style.setProperty('--topbar-h', `${LAYOUT.topbar}px`)
  style.setProperty('--scrollbar-size', `${SCROLLBAR.size}px`)
  style.setProperty('--scrollbar-radius', `${SCROLLBAR.radius}px`)
  // Arco publishes small/medium/large (2/4/8) and circle (50%) but no pill
  // radius, and fifteen call sites spell `var(--border-radius-round)`. Without
  // this line that substitution is invalid, so status tags render as rectangles
  // and the 4px status dot renders as a square.
  style.setProperty('--border-radius-round', '999px')
  // One sans stack for the whole panel and one monospace stack for keys, paths,
  // logs and fingerprints (fifteen files had private copies of each).
  style.setProperty('--font-sans', FONT_SANS)
  style.setProperty('--font-mono', FONT_MONO)
  for (const value of SIZE) style.setProperty(`--size-${value}`, `${value}px`)
  for (const [name, value] of Object.entries(Z)) {
    style.setProperty(`--z-${camelToKebab(name)}`, String(value))
  }
  for (const [name, value] of Object.entries(SHADOW)) {
    style.setProperty(`--shadow-${camelToKebab(name)}`, value)
  }
}

function camelToKebab(name: string): string {
  return name.replace(/[A-Z]/g, (letter) => `-${letter.toLowerCase()}`)
}

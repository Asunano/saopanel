// Design tokens. These are the only spacing and type numbers a page may use;
// lint-web rejects any other px value in a padding/margin/gap/font-size
// declaration, which is what keeps seven pages from inventing seven rhythms.
//
// The numbers are published as CSS custom properties by applyTokens(), so a
// stylesheet never repeats them — `var(--sp-16)` and `SPACE[3]` are the same
// value by construction, not by convention.

export const SPACE = [4, 8, 12, 16, 24, 32] as const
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
}

// Design tokens. These are the only spacing and type numbers a page may use;
// lint-web rejects any other px value in a padding/margin/gap/font-size
// declaration, which is what keeps seven pages from inventing seven rhythms.
//
// The numbers are published as CSS custom properties by applyTokens(), so a
// stylesheet never repeats them — `var(--sp-16)` and `SPACE[3]` are the same
// value by construction, not by convention.

export const SPACE = [4, 8, 12, 16, 24, 32] as const
export const FONT = { page: 20, section: 16, body: 14, hint: 12 } as const
export const PAGE = { maxWidth: 1280 } as const

export type Space = (typeof SPACE)[number]

/** The px numbers allowed in a spacing declaration (lint-web reads the same list). */
export const SPACE_PX: readonly number[] = SPACE
/** The px numbers allowed in a font-size declaration. */
export const FONT_PX: readonly number[] = Object.values(FONT)

export function applyTokens(): void {
  const style = document.documentElement.style
  for (const value of SPACE) style.setProperty(`--sp-${value}`, `${value}px`)
  style.setProperty('--fs-page', `${FONT.page}px`)
  style.setProperty('--fs-section', `${FONT.section}px`)
  style.setProperty('--fs-body', `${FONT.body}px`)
  style.setProperty('--fs-hint', `${FONT.hint}px`)
  style.setProperty('--page-max', `${PAGE.maxWidth}px`)
}

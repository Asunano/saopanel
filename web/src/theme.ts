// Dark mode is Arco's own switch: one attribute on <body>, no palette of ours
// and no second stylesheet. The choice is remembered per browser.
const KEY = 'saopanel.theme'

export function initTheme(): void {
  if (localStorage.getItem(KEY) === 'dark') document.body.setAttribute('arco-theme', 'dark')
}

export function isDark(): boolean {
  return document.body.getAttribute('arco-theme') === 'dark'
}

/** toggleTheme flips the attribute and returns the state after the flip. */
export function toggleTheme(): boolean {
  const dark = !isDark()
  if (dark) document.body.setAttribute('arco-theme', 'dark')
  else document.body.removeAttribute('arco-theme')
  localStorage.setItem(KEY, dark ? 'dark' : 'light')
  return dark
}

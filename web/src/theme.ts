// Dark mode is Arco's own switch: one attribute on <body>, no palette of ours
// and no second stylesheet. The choice is remembered per browser.
const KEY = 'saopanel.theme'

function applyChrome(dark: boolean): void {
  document.documentElement.style.colorScheme = dark ? 'dark' : 'light'
  document.querySelector('meta[name="color-scheme"]')?.setAttribute('content', dark ? 'dark' : 'light')
  document
    .querySelector('meta[name="theme-color"]')
    ?.setAttribute('content', dark ? '#17171a' : '#ffffff')
}

export function initTheme(): void {
  const dark = localStorage.getItem(KEY) === 'dark'
  if (dark) document.body.setAttribute('arco-theme', 'dark')
  applyChrome(dark)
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
  applyChrome(dark)
  return dark
}

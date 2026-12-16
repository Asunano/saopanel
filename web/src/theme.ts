// Dark mode is Arco's own switch: one attribute on <body>, no palette of ours
// and no second stylesheet. The choice is remembered per browser.
const KEY = 'saopanel.theme'

// Arco's dark selector is `body[arco-theme='dark']`, so <body> is where the
// app's own flag lives. <html> carries the same flag for the one moment
// <body> does not exist: public/boot-theme.js runs in <head> and paints the
// skeleton from it. Keeping both in step here means a reload after a toggle
// starts on the skeleton the choice asks for, with no frame of the other one.
function applyChrome(dark: boolean): void {
  const root = document.documentElement
  if (dark) root.setAttribute('arco-theme', 'dark')
  else root.removeAttribute('arco-theme')
  root.style.colorScheme = dark ? 'dark' : 'light'
  document.querySelector('meta[name="color-scheme"]')?.setAttribute('content', dark ? 'dark' : 'light')
  document
    .querySelector('meta[name="theme-color"]')
    ?.setAttribute('content', dark ? '#17171a' : '#ffffff')
}

// Storage can be unavailable (private mode, blocked cookies, a sandboxed
// frame). public/boot-theme.js swallows that for the first frame; the app must
// not die on it either, so a failed read means "light" and a failed write only
// costs the choice on the next reload.
function readStored(): string | null {
  try {
    return localStorage.getItem(KEY)
  } catch {
    return null
  }
}

function writeStored(dark: boolean): void {
  try {
    localStorage.setItem(KEY, dark ? 'dark' : 'light')
  } catch {
    // The choice simply does not survive a reload.
  }
}

export function initTheme(): void {
  const dark = readStored() === 'dark'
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
  writeStored(dark)
  applyChrome(dark)
  return dark
}

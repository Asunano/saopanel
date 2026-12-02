// Structural regression checks for the shell, page tabs, security categories
// and settings categories. Visual review still needs a browser screenshot.

import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import test from 'node:test'
import { fileURLToPath } from 'node:url'

const root = join(dirname(fileURLToPath(import.meta.url)), '..')
const read = (path) => readFileSync(join(root, path), 'utf8')

test('layout tokens publish the wider workspace and form cap', () => {
  const tokens = read('src/tokens.ts')
  assert.match(tokens, /PAGE = \{ maxWidth: '100%', formWidth: 960 \}/)
  assert.match(tokens, /LAYOUT = \{ sider: 208, rail: 64, topbar: 56 \}/)
  assert.match(tokens, /--page-max/)
  assert.match(tokens, /--page-form/)
  assert.match(tokens, /--sider-rail-w/)
})

test('PageShell fills the content pane and FormPage opts into the form cap', () => {
  const shell = read('src/components/ui/PageShell.vue')
  const form = read('src/components/ui/FormPage.vue')
  assert.match(shell, /width: 100%/)
  assert.match(shell, /max-width: var\(--page-max\)/)
  assert.doesNotMatch(shell, /margin: 0 auto/)
  assert.match(shell, /margin-inline: auto/)
  assert.match(shell, /page-shell-form/)
  assert.match(form, /<PageShell form>/)
})

test('PageHeader keeps page actions at the far edge on desktop', () => {
  const header = read('src/components/ui/PageHeader.vue')
  assert.match(header, /\.page-header-extra \{[\s\S]*?margin-left: auto;/)
  assert.match(header, /@media \(max-width: 720px\) \{[\s\S]*?\.page-header-extra \{\s*margin-left: 0;/)
})

test('ListPage uses a fluid table with a readable narrow-screen floor', () => {
  const list = read('src/components/ui/ListPage.vue')
  assert.match(list, /scrollX\?: number/)
  assert.match(list, /scrollX: 960/)
  assert.match(list, /:scroll="\{ x: '100%', minWidth: scrollX \}"/)
})

test('topbar and page content use the full content width', () => {
  const css = read('src/styles.css')
  const block = css.match(/\.topbar-inner \{([\s\S]*?)\n\}/)?.[1] ?? ''
  assert.match(block, /width: 100%/)
  assert.doesNotMatch(block, /max-width:/)
  assert.doesNotMatch(block, /margin: 0 auto/)
  assert.match(css, /height: 100dvh/)
  assert.match(css, /width: var\(--sider-w\)/)
  assert.match(css, /@media \(max-width: 900px\)/)
})

test('keyboard focus is visible even for Arco-rendered buttons', () => {
  const css = read('src/styles.css')
  assert.match(css, /button:not\(:disabled\):focus-visible/)
  assert.match(css, /button\.ui-button\.ui-button:focus-visible/)
  assert.match(css, /outline: 2px solid rgba\(var\(--primary-6\), 0\.9\)/)
})

test('AppShell normalizes the home route and exposes accessible navigation', () => {
  const shell = read('src/components/AppShell.vue')
  assert.match(shell, /route\.path === '\/'/)
  assert.match(shell, /return '\/dashboard'/)
  assert.match(shell, /<a class="skip-link" href="#main">/)
  assert.match(shell, /<main id="main"/)
  assert.match(shell, /aria-controls="sider"/)
  assert.match(shell, /:aria-expanded="drawerOpen"/)
  assert.match(shell, /event\.key === 'Escape'/)
  assert.match(shell, /event\.key !== 'Tab' \|\| !drawerOpen\.value/)
  assert.match(shell, /last\.focus\(\)/)
  assert.match(shell, /first\.focus\(\)/)
  assert.match(shell, /document\.title = title \?/)
  assert.match(shell, /groupTitle !== pageTitle/)
})

test('UiPageTabs exposes an accessible tablist and lazy-mounts category content', () => {
  const tabs = read('src/components/ui/UiPageTabs.vue')
  assert.match(tabs, /role="tablist"/)
  assert.match(tabs, /role="tab"/)
  assert.match(tabs, /:aria-selected="item.key === active"/)
  assert.match(tabs, /v-if="mounted.has\(item.key\)"/)
  assert.match(tabs, /@keydown="onKeydown"/)
  assert.match(tabs, /slot :name="`tab-\$\{item\.key\}`"/)
})

test('UiPageTabs supports count/status badges and scrolls instead of wrapping', () => {
  const tabs = read('src/components/ui/UiPageTabs.vue')
  assert.match(tabs, /badge\?: string \| number/)
  assert.match(tabs, /tone\?: StatusTone/)
  assert.match(tabs, /<StatusTag/)
  assert.match(tabs, /overflow-x: auto/)
  assert.match(tabs, /flex-wrap: nowrap/)
  assert.doesNotMatch(
    tabs,
    /@media \(max-width: 720px\) \{[\s\S]*?\.ui-page-tabs-track \{[\s\S]*?flex-wrap: wrap;/,
  )
})

test('UiPageTabs owns the full-height chain and can render as a category strip', () => {
  const tabs = read('src/components/ui/UiPageTabs.vue')
  assert.match(tabs, /fill\?: boolean/)
  assert.match(tabs, /panels\?: boolean/)
  // A page that does not opt in must render exactly as before.
  assert.match(tabs, /fill: false/)
  assert.match(tabs, /panels: true/)
  assert.match(tabs, /:class="\{ 'is-fill': fill, 'is-sticky': sticky \}"/)
  assert.match(tabs, /sticky\?: boolean/)
  assert.match(tabs, /\.ui-page-tabs\.is-sticky > \.ui-page-tabs-head\s*\{[^}]*position: sticky/)
  assert.match(
    tabs,
    /\.ui-page-tabs\.is-fill\s*\{[\s\S]*?display: flex;[\s\S]*?flex-direction: column;[\s\S]*?flex: 1 1 auto;[\s\S]*?min-height: 0;/,
  )
  assert.match(
    tabs,
    /\.ui-page-tabs\.is-fill > \.ui-page-tabs-panel\s*\{[\s\S]*?display: flex;[\s\S]*?flex: 1 1 auto;[\s\S]*?min-height: 0;/,
  )
  assert.match(
    tabs,
    /\.ui-page-tabs\.is-fill > \.ui-page-tabs-panel > \.ui-tab-panel\s*\{[\s\S]*?flex: 1 1 auto;[\s\S]*?min-width: 0;[\s\S]*?min-height: 0;/,
  )
  assert.match(tabs, /\.ui-page-tabs-panel\[hidden\]\s*\{\s*display: none;/)
  assert.match(tabs, /v-for="item in panels \? items : \[\]"/)
})

test('security page is split into six URL-backed top categories', () => {
  const security = read('src/views/security/index.vue')
  const categories = read('src/views/security/categories.ts')
  for (const key of ['overview', 'access', 'edge', 'assets', 'audit', 'hardening']) {
    assert.match(categories, new RegExp(`key: '${key}'`))
  }
  for (const key of ['ssh', 'firewall', 'ports', 'entrance']) {
    assert.match(categories, new RegExp(`${key}: \\{ tab:`))
  }
  assert.match(security, /route\.query\.tab/)
  assert.match(security, /<UiPageTabs/)
  assert.match(security, /<EntrancePanel embedded/)
  assert.match(security, /session\.user\?\.role === 'admin'/)
  assert.match(security, /当前账号不会发起任何安全请求/)
  assert.match(security, /main-content/)
})

test('security categories carry live counts and entrance status', () => {
  const security = read('src/views/security/index.vue')
  const categories = read('src/views/security/categories.ts')
  const entrance = read('src/views/security/components/EntranceSettings.vue')
  assert.match(security, /groupItems/)
  assert.match(categories, /badge: high \? String\(high\)/)
  assert.match(categories, /badge: String\(baseline\.ports\.count\)/)
  assert.match(security, /entranceEnabled/)
  assert.match(security, /<EntrancePanel embedded @status="entranceEnabled = \$event" \/>/)
  assert.match(entrance, /emit\('status', info\.value\.enabled\)/)
})

test('dashboard uses top categories, compact node context and URL-backed node view', () => {
  const dashboard = read('src/views/dashboard/DashboardView.vue')
  const home = read('src/views/HomeView.vue')
  assert.match(home, /import DashboardView from '\.\/dashboard\/DashboardView\.vue'/)
  assert.match(dashboard, /<PageShell class="dashboard-page" fill>/)
  assert.match(dashboard, /<UiPageTabs/)
  assert.match(dashboard, /route\.query\.tab/)
  assert.match(dashboard, /<DashboardStatus/)
  assert.match(dashboard, /<template #extra>[\s\S]*<DashboardStatus/)
  assert.match(dashboard, /<DashboardNodes/)
  assert.match(dashboard, /<UiSkeleton v-if="loading && !hasData"/)
  assert.match(dashboard, /<UiEmpty description="暂时无法读取主机状态">/)
  assert.match(dashboard, /Promise\.allSettled/)
})

test('auth pages are one centred card with no marketing panel', () => {
  const auth = read('src/components/ui/AuthLayout.vue')
  const login = read('src/views/LoginView.vue')
  const setup = read('src/views/SetupView.vue')
  assert.match(auth, /<slot name="footer" \/>/)
  // One column, one card: the split hero was removed, so nothing may reintroduce
  // a grid or an aside in this frame.
  assert.doesNotMatch(auth, /grid-template-columns/)
  assert.doesNotMatch(auth, /<aside/)
  assert.match(auth, /\.auth-layout \{[\s\S]*?align-items: center;[\s\S]*?justify-content: center;/)
  assert.match(auth, /\.auth-main \{[\s\S]*?max-width: 460px;/)
  assert.match(auth, /@media \(max-width: 480px\)/)
  assert.match(login, /<AuthLayout/)
  assert.match(login, /aria-live="polite"/)
  assert.match(setup, /<AuthLayout/)
})

test('settings page is split into URL-backed categories with legacy hash support', () => {
  const settings = read('src/views/settings/index.vue')
  assert.match(settings, /title: '面板'/)
  assert.match(settings, /title: '账户安全'/)
  assert.match(settings, /title: 'AI 模型'/)
  assert.match(settings, /route\.query\.tab/)
  assert.match(settings, /route\.hash === '#ai'/)
  assert.match(settings, /session\.twoFactorSetupRequired/)
  assert.match(settings, /<UiPageTabs/)
})

test('defined CSS tokens replace the stale spacing and font variables', () => {
  const files = [
    read('src/views/settings/components/ActiveSessionsCard.vue'),
    read('src/views/system/components/NginxTakeoverDialog.vue'),
    read('src/views/database/index.vue'),
    read('src/views/security/components/SecurityFirewallRules.vue'),
    read('src/views/security/components/SecuritySSHHarden.vue'),
  ].join('\n')
  assert.doesNotMatch(files, /var\(--sp-20\)/)
  assert.doesNotMatch(files, /var\(--sp-2\)/)
  assert.doesNotMatch(files, /var\(--fs-small\)/)
})

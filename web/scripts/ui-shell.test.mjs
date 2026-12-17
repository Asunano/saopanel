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

test('Toolbar keeps page actions at the far edge on desktop', () => {
  const toolbar = read('src/components/ui/Toolbar.vue')
  assert.match(toolbar, /\.ui-toolbar-end \{[\s\S]*?grid-column: 3;[\s\S]*?justify-content: flex-end;/)
  assert.match(
    toolbar,
    /@media \(max-width: 720px\) \{[\s\S]*?\.ui-toolbar-end \{\s*grid-column: 1;[\s\S]*?justify-content: flex-start;/,
  )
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

test('the shell trail is an Arco breadcrumb that still shows group and current page', () => {
  const shell = read('src/components/AppShell.vue')
  // UiBreadcrumb owns the <nav> landmark and marks the last crumb as the
  // current page, which the hand-written span did with aria-current by hand.
  assert.match(shell, /<UiBreadcrumb label="面包屑">/)
  assert.match(shell, /<UiBreadcrumbItem v-if="groupTitle && groupTitle !== pageTitle">/)
  assert.match(shell, /<span class="crumb-group">\{\{ groupTitle \}\}<\/span>/)
  assert.match(shell, /<span class="crumb-current">\{\{ pageTitle \}\}<\/span>/)
  assert.doesNotMatch(shell, /<nav v-if="pageTitle" class="crumbs"/)
  assert.doesNotMatch(shell, /crumb-sep/)
  // The box the shell stylesheet hides under 720px is still the outer .crumbs.
  assert.match(shell, /<div v-if="pageTitle" class="crumbs">/)
  const css = read('src/components/AppShell.css')
  assert.match(css, /@media \(max-width: 720px\)[\s\S]*?\.crumbs \{\s*display: none/)
})

test('the update red dot is an Arco badge with a name', () => {
  const entry = read('src/components/shell/UpdateEntry.vue')
  const badge = read('src/components/ui/UiBadge.vue')
  // `dot` alone draws a count badge in Arco 2.59, so a count selects the dot.
  // The badge wraps the download icon so it is a corner mark, not an inline
  // sibling in the button's flow.
  assert.equal(
    (entry.match(/<UiBadge v-if="available" :count="1" dot label="有新版本可用">/g) ?? []).length,
    2,
  )
  assert.match(
    entry,
    /<UiBadge v-if="available" :count="1" dot label="有新版本可用">\s*<UiIcon name="download"/,
  )
  assert.doesNotMatch(entry, /update-dot/)
  // The icon button's own label would otherwise swallow the badge's name.
  assert.match(entry, /:aria-label="available \? '检查更新，有新版本可用' : '检查更新'"/)
  assert.match(badge, /mark\.setAttribute\('role', 'img'\)/)
  assert.match(badge, /mark\.setAttribute\('aria-label', props\.label\)/)
})

test('UiPageTabs exposes an accessible tablist and lazy-mounts category content', () => {
  const tabs = read('src/components/ui/UiPageTabs.vue')
  const strip = read('src/components/ui/UiTabs.vue')
  // The strip is Arco's tab nav now. Arco 2.59 ships no role, no aria state and
  // no roving tabindex on it, so the wrapper layer owns them and the page
  // component must keep composing it rather than hand-writing a tablist again.
  assert.match(tabs, /<UiTabs/)
  assert.match(tabs, /:active-key="active"/)
  assert.match(tabs, /:tab-id="tabID"/)
  assert.match(tabs, /:panel-id="controlledPanelID"/)
  assert.match(strip, /put\(list, 'role', 'tablist'\)/)
  assert.match(strip, /put\(tab, 'role', 'tab'\)/)
  assert.match(strip, /put\(tab, 'aria-selected', String\(active\)\)/)
  assert.match(strip, /put\(tab, 'aria-controls',/)
  assert.match(strip, /put\(pane, 'role', 'tabpanel'\)/)
  assert.match(strip, /put\(pane, 'aria-labelledby', id\)/)
  assert.match(strip, /put\(tab, 'tabindex', tab === stop \? '0' : '-1'\)/)
  assert.match(strip, /ArrowLeft/)
  assert.match(strip, /'Home'/)
  // The page component keeps what the strip does not own: the panel role, the
  // lazy mounting and the slot every page fills.
  assert.match(tabs, /role="tabpanel"/)
  assert.match(tabs, /:aria-labelledby="tabID\(item.key\)"/)
  assert.match(tabs, /v-if="mounted.has\(item.key\)"/)
  assert.match(tabs, /slot :name="`tab-\$\{item\.key\}`"/)
})

test('UiPageTabs supports count/status badges and scrolls instead of wrapping', () => {
  const tabs = read('src/components/ui/UiPageTabs.vue')
  assert.match(tabs, /badge\?: string \| number/)
  assert.match(tabs, /tone\?: StatusTone/)
  assert.match(tabs, /<UiTag/)
  assert.match(tabs, /:color="statusColor\(item\.tone \?\? 'neutral'\)"/)
  // An overflowing strip is Arco's own business: its nav keeps the list on one
  // line and scrolls it with its own buttons, so the page ships no scroller,
  // no gradient mask and no wrap rule of its own.
  assert.doesNotMatch(tabs, /overflow-x: auto/)
  assert.doesNotMatch(tabs, /flex-wrap: wrap/)
  assert.doesNotMatch(tabs, /canLeft|canRight|mask-image/)
})

test('UiPageTabs owns the full-height chain and can render as a category strip', () => {
  const tabs = read('src/components/ui/UiPageTabs.vue')
  assert.match(tabs, /fill\?: boolean/)
  assert.match(tabs, /panels\?: boolean/)
  // A page that does not opt in must render exactly as before.
  assert.match(tabs, /fill: false/)
  assert.match(tabs, /panels: true/)
  // The strip binds each state off its own prop; the optional accent
  // (`is-success`, used by the Docker page) is additive and must stay.
  assert.match(tabs, /'is-fill': fill/)
  assert.match(tabs, /'is-sticky': sticky/)
  assert.match(tabs, /'is-success': accent === 'success'/)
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
  // The gate is read-only here and is edited in Settings; this page only shows
  // its state and links to the one writer.
  assert.match(security, /<SecurityEntrance \/>/)
  assert.match(security, /session\.user\?\.role === 'admin'/)
  assert.match(security, /当前账号不会发起任何安全请求/)
  assert.match(security, /main-content/)
})

test('security categories carry live counts and the entrance stays in settings', () => {
  const security = read('src/views/security/index.vue')
  const categories = read('src/views/security/categories.ts')
  const entrance = read('src/views/security/components/SecurityEntrance.vue')
  assert.match(security, /groupItems/)
  assert.match(categories, /badge: high \? String\(high\)/)
  assert.match(categories, /badge: String\(baseline\.ports\.count\)/)
  assert.match(entrance, /api\.entrance\(\)/)
  assert.match(entrance, /path: '\/settings', query: \{ tab: 'access' \}/)
})

test('dashboard is a single-node live surface without tabs or node management', () => {
  const dashboard = read('src/views/dashboard/DashboardView.vue')
  const home = read('src/views/HomeView.vue')
  assert.match(home, /import DashboardView from '\.\/dashboard\/DashboardView\.vue'/)
  assert.match(dashboard, /<PageShell class="dashboard-page">/)
  assert.match(dashboard, /<DashboardResourceCards/)
  assert.match(dashboard, /<NetworkDiskDetails/)
  assert.match(dashboard, /<DashboardApps/)
  assert.doesNotMatch(dashboard, /<UiPageTabs/)
  assert.doesNotMatch(dashboard, /DashboardNodes/)
  assert.doesNotMatch(dashboard, /AssetOverview/)
  assert.doesNotMatch(dashboard, /DashboardInsight/)
  assert.match(dashboard, /<UiSkeleton v-if="loading && !hasData"/)
  assert.match(dashboard, /<UiEmpty description="暂时无法读取当前节点状态">/)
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
  // Model configuration lives on the assistant page it configures; the old
  // settings tab is retired, and #ai bookmarks redirect there.
  assert.match(settings, /path: '\/ai', query: \{ tab: 'models' \}/)
  assert.doesNotMatch(settings, /title: 'AI 模型'/)
  assert.match(settings, /title: '维护'/)
  assert.match(settings, /route\.query\.tab/)
  assert.match(settings, /route\.hash === '#ai'/)
  assert.match(settings, /session\.twoFactorSetupRequired/)
  assert.match(settings, /<UiPageTabs/)
})

test('defined CSS tokens replace the stale spacing and font variables', () => {
  const files = [
    read('src/views/settings/components/ActiveSessionsCard.vue'),
    read('src/views/database/index.vue'),
    read('src/views/security/components/SecurityFirewallRules.vue'),
    read('src/views/security/components/SecuritySSHHarden.vue'),
  ].join('\n')
  assert.doesNotMatch(files, /var\(--sp-20\)/)
  assert.doesNotMatch(files, /var\(--sp-2\)/)
  assert.doesNotMatch(files, /var\(--fs-small\)/)
})

test('update entry version chip is an Arco round button', () => {
  const entry = read('src/components/shell/UpdateEntry.vue')
  // A real button keeps the focus, Enter and Space a hand-written chip had.
  assert.match(entry, /<UiButton[\s\S]*class="update-version"[\s\S]*shape="round"/)
  assert.match(entry, /:type="available \? 'outline' : 'secondary'"/)
  assert.doesNotMatch(entry, /<button/)
})

// Structural contract of the Arco tab strip: the wrapper layer owns the
// accessibility Arco 2.59 does not ship (no role, no aria state, one tab stop
// per tab, Enter only), the four hand-written tab bars are gone, and the one
// behaviour Arco's own panes cannot express — two tabs over one panel — still
// points at the right element. Browser behaviour is checked separately.

import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import test from 'node:test'
import { fileURLToPath } from 'node:url'

const root = join(dirname(fileURLToPath(import.meta.url)), '..')
const read = (path) => readFileSync(join(root, path), 'utf8')

const tabs = read('src/components/ui/UiTabs.vue')
const pane = read('src/components/ui/UiTabPane.vue')
const pageTabs = read('src/components/ui/UiPageTabs.vue')
const popconfirm = read('src/components/ui/UiPopconfirm.vue')
const barrel = read('src/components/ui/index.ts')

test('UiTabs is exported beside the other wrappers and adds no style of its own', () => {
  assert.match(barrel, /export \{ default as UiTabs \} from '\.\/UiTabs\.vue'/)
  assert.match(barrel, /export \{ default as UiTabPane \} from '\.\/UiTabPane\.vue'/)
  // The look is Arco's: the wrapper declares no <style> block at all, so there
  // is nothing in it that could drift from the library.
  assert.doesNotMatch(tabs, /<style/)
  assert.doesNotMatch(pane, /<style/)
  // Every other prop, event and slot travels unchanged.
  assert.match(tabs, /v-bind="\$attrs"/)
  assert.match(tabs, /<a-tabs/)
})

test('UiTabs writes the tablist contract onto the DOM Arco rendered', () => {
  // Roles and state, read from Arco's own classes so the wrapper cannot drift
  // from what the operator sees.
  assert.match(tabs, /const LIST = '\.arco-tabs-nav-tab-list'/)
  assert.match(tabs, /const TAB = '\.arco-tabs-tab'/)
  assert.match(tabs, /const PANE = '\.arco-tabs-content-item'/)
  assert.match(tabs, /put\(list, 'role', 'tablist'\)/)
  assert.match(tabs, /put\(list, 'aria-orientation', vertical \? 'vertical' : 'horizontal'\)/)
  assert.match(tabs, /put\(list, 'aria-label', props\.ariaLabel\)/)
  assert.match(tabs, /put\(tab, 'role', 'tab'\)/)
  assert.match(tabs, /put\(tab, 'id', id\)/)
  assert.match(tabs, /put\(tab, 'aria-selected', String\(active\)\)/)
  assert.match(tabs, /put\(tab, 'aria-disabled',/)
  assert.match(tabs, /put\(pane, 'role', 'tabpanel'\)/)
  assert.match(tabs, /put\(pane, 'id', ownPanelId\(key\)\)/)
  assert.match(tabs, /put\(pane, 'aria-labelledby', id\)/)
  // The pane id/role/name are written before a tab points at them: on the
  // first sync the pane has no id yet, and an aria-controls checked in the
  // same pass as that write would be dropped until an unrelated re-sync.
  const paneNameAt = tabs.indexOf("put(pane, 'aria-labelledby', id)")
  const controlsAt = tabs.indexOf("put(tab, 'aria-controls',")
  assert.ok(paneNameAt > 0 && controlsAt > paneNameAt, 'pane naming must precede tab aria-controls')
  // Roving tabindex: exactly one tab stop, the selected enabled tab's.
  assert.match(tabs, /put\(tab, 'tabindex', tab === stop \? '0' : '-1'\)/)
  assert.match(tabs, /tabs\.find\(\(tab\) => tab\.classList\.contains\('arco-tabs-tab-active'\) && enabled\(tab\)\)/)
  // Arco keeps inactive panes in the tree and focusable (height:0 + overflow
  // hidden), so they are taken out of both.
  assert.match(tabs, /put\(pane, 'inert', active \? undefined : ''\)/)
  assert.match(tabs, /put\(pane, 'aria-hidden', active \? undefined : 'true'\)/)
  // A reference to a panel that is not rendered would dangle.
  assert.match(tabs, /document\.getElementById\(controlled\)/)
  // Hidden content, or a panel the caller owns, means no pane to decorate.
  assert.match(tabs, /arco-tabs-content-hide/)
  assert.match(tabs, /if \(!contentHidden && !props\.panelId\)/)
})

test('UiTabs keys the strip by DOM, not by two lists staying in order', () => {
  assert.match(tabs, /const KEYED = '\[data-ui-tab-key\]'/)
  assert.match(tabs, /tab\.querySelector<HTMLElement>\(KEYED\)\?\.dataset\.uiTabKey/)
  assert.match(tabs, /pane\.dataset\.uiTabKey/)
  // Arco builds the strip after its own onMounted, so the wrapper watches the
  // DOM instead of assuming which render it is in.
  assert.match(tabs, /new MutationObserver\(sync\)/)
  assert.match(tabs, /onUpdated\(\(\) => \{ void nextTick\(sync\) \}\)/)
  assert.match(tabs, /watch\(\(\) => props\.activeKey/)
})

test('UiTabs answers the keys Arco does not, and activates once', () => {
  // Arco's tab handles Enter alone; a capture listener on the strip root takes
  // the key first so Enter and Space share one activation path.
  assert.match(tabs, /addEventListener\('keydown', onKeydown, true\)/)
  assert.match(tabs, /removeEventListener\('keydown', onKeydown, true\)/)
  assert.match(tabs, /event\.key !== 'Enter' && event\.key !== ' '/)
  assert.match(tabs, /event\.stopPropagation\(\)/)
  assert.match(tabs, /destination\.focus\(\)/)
  assert.match(tabs, /destination\.click\(\)/)
  // Horizontal: Left/Right. Vertical: Up/Down, with Left/Right kept for the
  // dialog whose column used to answer all four.
  assert.match(tabs, /\['ArrowUp', 'ArrowLeft'\] : \['ArrowLeft'\]/)
  assert.match(tabs, /\['ArrowDown', 'ArrowRight'\] : \['ArrowRight'\]/)
  assert.match(tabs, /event\.key === 'Home'/)
  assert.match(tabs, /event\.key === 'End'/)
  // Disabled tabs are skipped, and the strip wraps.
  assert.match(tabs, /arco-tabs-tab-disabled/)
  assert.match(tabs, /for \(let hop = 1; hop <= tabs\.length; hop \+= 1\)/)
})

test('UiTabPane hands Arco the key and marks both lists with it', () => {
  // key is a reserved vnode prop: it never reaches props or $attrs. A numeric
  // key stays numeric for Arco's strict activeKey comparison, while only the
  // DOM marker is its string form (data attributes have no number type).
  assert.match(pane, /const rawKey = instance\?\.vnode\.key/)
  assert.match(pane, /typeof rawKey === 'string' \|\| typeof rawKey === 'number' \? rawKey : ''/)
  assert.match(pane, /const marker = String\(paneKey\)/)
  assert.match(pane, /:key="paneKey"/)
  assert.match(pane, /'data-ui-tab-key': marker/)
  assert.match(pane, /<a-tab-pane/)
  // A pane without a key would collapse every tab onto one panel.
  assert.match(pane, /if \(marker === ''\)/)
  assert.match(pane, /console\.warn/)

  // UiTabs re-emits Arco's key type unchanged: a numeric key comes back as a
  // number, a string key as a string, rather than being coerced to one type.
  assert.match(tabs, /generic="T extends string \| number = string"/)
  assert.match(tabs, /const forward = \(key: string \| number\) => emit\('update:activeKey', key as T\)/)
})

test('UiPageTabs supports density, a disabled strip, result-panel links and initial write-back', () => {
  // This is the Appstore/Cron filter pattern: a compact strip (size=small,
  // count badges), no panels of its own, and one result region linked by
  // panelId so every tab's aria-controls names that tabpanel.
  // Density is a closed set with the existing 52px rhythm (Arco large) as the
  // default, so every current caller renders exactly as before.
  assert.match(pageTabs, /size\?: 'small' \| 'medium' \| 'large'/)
  assert.match(pageTabs, /size: 'large'/)
  assert.match(pageTabs, /:size="size"/)
  assert.match(pageTabs, /:header-padding="false"/)
  // Disabling the strip reaches every pane and stops selection, without
  // erasing the selected category or blocking the fallback first key.
  assert.match(pageTabs, /disabled\?: boolean/)
  assert.match(pageTabs, /disabled: false/)
  assert.match(pageTabs, /:disabled="disabled \|\| item\.disabled"/)
  assert.match(pageTabs, /if \(!item \|\| item\.disabled \|\| props\.disabled \|\| wanted === active\.value\) return/)
  // With panels off, a caller-owned result region is linked through panelId;
  // otherwise the tab points at nothing rather than at a missing panel.
  assert.match(pageTabs, /panelId\?: string/)
  assert.match(pageTabs, /const controlledPanelID = \(key: string\): string \| undefined =>/)
  assert.match(pageTabs, /props\.panels \? panelID\(key\) : props\.panelId/)
  assert.match(pageTabs, /:panel-id="controlledPanelID"/)
  assert.doesNotMatch(pageTabs, /:panel-id="panels \? panelID : undefined"/)
  // An invalid or disabled activeKey is written back immediately on mount,
  // not only when items later change, and the selected fallback is enabled.
  assert.match(pageTabs, /const enabled = \(item: PageTab\) => !item\.disabled/)
  assert.match(pageTabs, /const active = computed\(\(\) => \{[\s\S]*?item && enabled\(item\) \? item\.key : firstEnabledKey\(\)/)
  assert.match(pageTabs, /function syncActiveKey\(\)/)
  assert.match(pageTabs, /emit\('update:activeKey', first\)/)
  assert.match(pageTabs, /syncActiveKey,\s*\{ immediate: true \}/)
})

test('Appstore/Cron filters and ServiceDialog use the shared tab wrappers', () => {
  const appFilters = read('src/views/appstore/components/AppStoreFilters.vue')
  const cronFilters = read('src/views/cron/CronFilters.vue')
  const service = read('src/views/service/ServiceDialog.vue')
  for (const source of [appFilters, cronFilters]) {
    assert.match(source, /<UiPageTabs/)
    assert.match(source, /:panels="false"/)
    assert.match(source, /size="small"/)
    assert.doesNotMatch(source, /aria-pressed|<UiButton/)
  }
  // ServiceDialog's section menu is a vertical UiTabs strip over the one
  // result panel; the wrapper owns roles, roving tabindex and arrow keys.
  assert.match(service, /<UiTabs/)
  assert.match(service, /direction="vertical"/)
  assert.match(service, /<UiTabPane v-for="item in sections"/)
  assert.match(service, /hide-content/)
  assert.match(service, /:tab-id="tabId"/)
  assert.match(service, /:panel-id="panelId"/)
  assert.match(service, /role="tabpanel"/)
  assert.match(service, /:aria-labelledby="tabId\(section\)"/)
  assert.doesNotMatch(service, /UiMenu|UiMenuItem|role="tablist"|role="tab"/)
  // Read failure is inline (with retry), loading is a spin, empty is EmptyState,
  // and the read no longer fires a second toast over its own alert.
  assert.match(service, /<UiSpin tip="正在读取应用状态…" \/>/)
  assert.match(service, /<EmptyState/)
  assert.match(service, /title="应用状态读取失败"/)
  assert.doesNotMatch(service, /reportError\(e\)\s*\n/)
})

test('UiPopconfirm owns focus entry, Escape close, focus return and dialog semantics', () => {
  // No style of its own: the popup look stays Arco's.
  assert.doesNotMatch(popconfirm, /<style/)
  assert.match(popconfirm, /v-bind="\$attrs"/)
  assert.match(popconfirm, /<a-popconfirm/)
  // Visibility is controlled so Escape can close the popup through the same
  // controlled/uncontrolled contract Arco exposes.
  assert.match(popconfirm, /popupVisible\?: boolean/)
  assert.match(popconfirm, /defaultPopupVisible\?: boolean/)
  assert.match(popconfirm, /const visible = computed\(\(\) => props\.popupVisible \?\? open\.value\)/)
  assert.match(popconfirm, /:popup-visible="visible"/)
  assert.match(popconfirm, /'update:popupVisible'/)
  assert.match(popconfirm, /'popupVisibleChange'/)
  // Dialog semantics named by the message, plus focusable native buttons.
  assert.match(popconfirm, /setAttribute\('role', 'alertdialog'\)/)
  assert.match(popconfirm, /setAttribute\('aria-labelledby', message\.id\)/)
  assert.match(popconfirm, /querySelectorAll<HTMLElement>\(/)
  assert.match(popconfirm, /button:not\(\[disabled\]\)/)
  // Focus enters the popup after it opens.
  assert.match(popconfirm, /const target = focusable\(popup\)\[0\] \?\? popup/)
  assert.match(popconfirm, /target\.focus\(\{ preventScroll: true \}\)/)
  // Escape is captured on the document while open and released on close.
  assert.match(popconfirm, /addEventListener\('keydown', onDocumentKeydown, true\)/)
  assert.match(popconfirm, /removeEventListener\('keydown', onDocumentKeydown, true\)/)
  assert.match(popconfirm, /event\.key !== 'Escape'/)
  assert.match(popconfirm, /event\.stopPropagation\(\)/)
  // Closing hands focus back to the opener unless an outside click took it.
  assert.match(popconfirm, /opener = active instanceof HTMLElement/)
  assert.match(popconfirm, /if \(target\.isConnected\) target\.focus\(\{ preventScroll: true \}\)/)
  assert.match(popconfirm, /restoreOnClose = false/)
  assert.match(popconfirm, /onBeforeUnmount\(\(\) => \{/)
  assert.match(popconfirm, /unbindDocument\(\)/)
})

test('the four hand-written tab bars are Arco strips now', () => {
  const form = read('src/views/docker/components/ComposeCreateForm.vue')
  const shell = read('src/views/docker/components/CreateContainerModal.vue')
  const panel = read('src/views/docker/components/ComposeFilePanel.vue')
  const alerts = read('src/views/monitor/components/MonitorAlertsTab.vue')

  for (const source of [form, shell, panel, alerts]) {
    assert.match(source, /<UiTabs/)
    assert.match(source, /<UiTabPane/)
    // No page writes a tablist, a tab or a tabpanel role by hand any more.
    assert.doesNotMatch(source, /role="tablist"/)
    assert.doesNotMatch(source, /role="tab"/)
  }

  // ComposeCreateForm: two panes, and the old one-panel-at-a-time behaviour.
  assert.match(form, /<UiTabs v-model:active-key="activeTab" size="small" aria-label="Compose 文件">/)
  assert.match(form, /<UiTabPane key="yaml" title="配置文件">/)
  assert.match(form, /<UiTabPane key="env" title="\.env">/)
  assert.match(form, /v-if="activeTab === 'yaml'"/)
  assert.match(form, /v-if="activeTab === 'env'"/)
  assert.doesNotMatch(form, /onTabKeydown/)

  // CreateContainerModal: a vertical strip in the left column, disabled while a
  // request is in flight, over the one panel both modes share.
  assert.match(shell, /<UiTabs\s+:active-key="mode"\s+direction="vertical"/)
  assert.match(shell, /:panel-id="panelId"\s+hide-content/)
  assert.match(shell, /<UiTabPane key="single" title="单容器" :disabled="busy" \/>/)
  assert.match(shell, /<UiTabPane key="compose" title="Compose 项目" :disabled="busy" \/>/)
  assert.match(shell, /@update:active-key="\(k\) => setMode\(k as CreateMode\)"/)
  assert.match(shell, /:id="panelId\(\)" role="tabpanel" :aria-labelledby="tabId\(mode\)"/)
  assert.doesNotMatch(shell, /onModeKeydown/)

  // ComposeFilePanel: the same single-panel shape, and no reference at all
  // while the project is not managed by the panel.
  assert.match(panel, /hide-content/)
  assert.match(panel, /:panel-id="editable \? panelId : undefined"/)
  assert.doesNotMatch(panel, /onTabKeydown/)

  // MonitorAlertsTab: three panes, URL-backed, one panel component at a time.
  assert.match(alerts, /<UiTabs v-model:active-key="subtab" size="small" aria-label="告警分类">/)
  assert.match(alerts, /<AlertRulesPanel v-if="subtab === 'rules'"/)
  assert.match(alerts, /<AlertEventsPanel v-if="subtab === 'events'"/)
  assert.match(alerts, /<NotificationChannelsPanel v-if="subtab === 'channels'"/)
  assert.doesNotMatch(alerts, /onTabKeydown/)
})

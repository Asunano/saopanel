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
  // Roving tabindex: exactly one tab stop, the selected tab's.
  assert.match(tabs, /put\(tab, 'tabindex', tab === stop \? '0' : '-1'\)/)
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
  // key is a reserved vnode prop: it never reaches props or $attrs.
  assert.match(pane, /const paneKey = String\(instance\?\.vnode\.key \?\? ''\)/)
  assert.match(pane, /:key="paneKey"/)
  assert.match(pane, /'data-ui-tab-key': paneKey/)
  assert.match(pane, /'data-ui-tab-key': paneKey/)
  assert.match(pane, /<a-tab-pane/)
  // A pane without a key would collapse every tab onto one panel.
  assert.match(pane, /console\.warn/)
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

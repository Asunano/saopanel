// Source-level guards for WP1's System and Monitor pages. The backend contract
// is exercised by Go tests; these keep the browser from drifting to another
// route, confirmation rule or tab shape.

import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import test from 'node:test'
import { fileURLToPath } from 'node:url'

const root = join(dirname(fileURLToPath(import.meta.url)), '..')
const read = (path) => readFileSync(join(root, path), 'utf8')

test('system API uses the fixed service and process routes', () => {
  const api = read('src/api/system.ts')
  assert.match(api, /\/api\/v1\/services\?\$\{params\.toString\(\)\}/)
  assert.match(api, /\/api\/v1\/services\/\$\{encodeURIComponent\(unit\)\}\/\$\{action\}/)
  assert.match(api, /body: JSON\.stringify\(\{ confirm \}\)/)
  assert.match(api, /\/api\/v1\/processes\?\$\{params\.toString\(\)\}/)
  assert.match(api, /\/api\/v1\/processes\/\$\{pid\}\?\$\{params\.toString\(\)\}/)
  assert.match(api, /method: 'DELETE'/)
  assert.match(api, /systemd_unavailable/)
  assert.match(api, /system_process_protected/)
  assert.match(api, /export function describeSystemError/)
})

test('system page has URL-backed overview/services/processes tabs and an admin gate', () => {
  const page = read('src/views/system/index.vue')
  for (const key of ['overview', 'services', 'processes']) {
    assert.match(page, new RegExp(`key: '${key}'`))
  }
  assert.match(page, /route\.query\.tab/)
  assert.match(page, /<UiPageTabs/)
  assert.match(page, /session\.user\?\.role === 'admin'/)
  assert.match(page, /管理能力仅开放给管理员/)
  assert.match(page, /<SystemServicesTab v-if="isAdmin"/)
  assert.match(page, /<SystemProcessesTab v-if="isAdmin"/)
})

test('service actions are row-scoped, protected units are refused and panel units need confirmation', () => {
  const tab = read('src/views/system/components/SystemServicesTab.vue')
  assert.match(tab, /function needsConfirm\(unit: string\)/)
  assert.match(tab, /unit\.startsWith\('saopanel'\)/)
  assert.match(tab, /ssh\|sshd\|dbus\|network\|NetworkManager\|systemd-/)
  assert.match(tab, /<UiTypedConfirm/)
  assert.match(tab, /:expected="pending\?\.unit \?\? ''"/)
  assert.match(tab, /serviceAction\(unit, action, confirm\)/)
  assert.match(tab, /<UiTable/)
  assert.match(tab, /x: 860/)
  assert.match(tab, /visibleColumns/)
  assert.match(tab, /title: '状态', slotName: 'state'/)
  assert.match(tab, /overflow-x: auto/)
  // One visible row action plus the overflow menu: everything else lives in
  // RowActions' dropdown instead of opening a second modal.
  assert.match(tab, /<RowActions/)
  assert.match(tab, /:actions="rowActions\(record\)"/)
  assert.match(tab, /:max-visible="1"/)
  assert.match(tab, /@action="onRowAction\(record, \$event\)"/)
  assert.doesNotMatch(tab, /openMore|moreOpen|moreTarget|<UiModal/)
  assert.doesNotMatch(tab, /^import .*@arco-design/m)
})

test('process kill uses typed PID confirmation and warns about protected processes', () => {
  const tab = read('src/views/system/components/SystemProcessesTab.vue')
  const format = read('src/views/system/components/processFormat.ts')
  assert.match(tab, /function protectedProcess\(proc: SystemProcess\)/)
  assert.match(tab, /proc\.kernel_thread === true/)
  assert.match(tab, /proc\.cmdline\.toLowerCase\(\)\.includes\('saopanel'\)/)
  assert.match(tab, /<UiTypedConfirm/)
  assert.match(tab, /:expected="String\(target\?\.pid \?\? ''\)"/)
  assert.match(tab, /killProcess\(target\.value\.pid, typed\)/)
  assert.match(tab, /发送 SIGTERM/)
  assert.match(tab, /minWidth: 980/)
  assert.match(tab, /slotName: 'mobileProc'/)
  assert.match(tab, /visibleColumns/)
  assert.match(tab + format, /slotName: 'user'/)
  assert.match(tab + format, /slotName: 'cpu_pct'/)
  assert.match(tab + format, /slotName: 'rss_kb'/)
  assert.match(tab + format, /slotName: 'cmdline'/)
})

test('monitor API covers overview, history, rules, events and channels', () => {
  const api = read('src/api/monitor.ts')
  assert.match(api, /request<MonitorOverview>\('\/api\/monitor\/overview'/)
  assert.match(api, /\/api\/monitor\/history\?\$\{params\.toString\(\)\}/)
  assert.match(api, /'\/api\/monitor\/alerts\/rules'/)
  assert.match(api, /\/api\/monitor\/alerts\/rules\/\$\{encodeURIComponent\(id\)\}/)
  assert.match(api, /\/api\/monitor\/alerts\/events\?\$\{params\.toString\(\)\}/)
  assert.match(api, /\/ack`/)
  assert.match(api, /\/close`/)
  assert.match(api, /'\/api\/monitor\/alerts\/channels'/)
  assert.match(api, /\/test`/)
  assert.match(api, /monitor_channel_invalid/)
})

test('monitor page is URL-backed and hides all tabs from non-admins', () => {
  const page = read('src/views/monitor/index.vue')
  for (const key of ['overview', 'history', 'alerts']) {
    assert.match(page, new RegExp(`key: '${key}'`))
  }
  assert.match(page, /route\.query\.tab/)
  assert.match(page, /<UiPageTabs/)
  assert.match(page, /仅管理员可查看监控/)
  assert.match(page, /current account|当前账号不会发起监控请求/)
})

test('history uses an inline SVG chart with 1h/24h/7d ranges', () => {
  const tab = read('src/views/monitor/components/MonitorHistoryTab.vue')
  for (const range of ['1h', '24h', '7d']) {
    assert.match(tab, new RegExp(`value: '${range}'`))
  }
  assert.match(tab, /getHistory\(node\.value, range\.value\)/)
  assert.match(tab, /<MetricChart/)
  const chart = read('src/views/monitor/components/MetricChart.vue')
  assert.match(chart, /<svg/)
  assert.match(chart, /<polyline/)
  assert.match(chart, /class="y-axis"/)
  assert.match(chart, /const ticks = computed/)
  assert.match(chart, /vector-effect: non-scaling-stroke/)
  assert.doesNotMatch(chart, /chart\.js|echarts/i)
})

test('monitor overview adds a bounded one-hour trend from the history endpoint', () => {
  const tab = read('src/views/monitor/components/MonitorOverviewTab.vue')
  assert.match(tab, /getHistory\(id, '1h'\)/)
  assert.match(tab, /<ChartCard/)
  assert.match(tab, /<MetricChart/)
  assert.match(tab, /最近 1 小时负载/)
  assert.match(tab, /:refreshable="false"/)
})

test('alert rules, events and channels are separated into sub-tabs', () => {
  const tab = read('src/views/monitor/components/MonitorAlertsTab.vue')
  // The strip is Arco's own (UiTabs supplies the roles, the roving tabindex and
  // the arrow keys); the selection still lives in the URL.
  assert.match(tab, /<UiTabs v-model:active-key="subtab"/)
  assert.match(tab, /aria-label="告警分类"/)
  for (const key of ['rules', 'events', 'channels']) {
    assert.match(tab, new RegExp(`<UiTabPane key="${key}"`))
  }
  assert.doesNotMatch(tab, /role="tablist"/)
  assert.match(tab, /route\.query\.sub/)
  assert.match(tab, /router\.replace\(\{ query \}\)/)
  const rules = read('src/views/monitor/components/AlertRulesPanel.vue')
  assert.match(rules, /createRule|updateRule/)
  assert.match(rules, /deleteRule\(removeTarget\.value\.id, typed\)/)
  assert.match(rules, /<UiTypedConfirm/)
  assert.match(rules, /slotName: 'duration'/)
  assert.match(rules, /slotName: 'severity'/)
  assert.match(rules, /slotName: 'enabled'/)
  const events = read('src/views/monitor/components/AlertEventsPanel.vue')
  assert.match(events, /ackEvent\(event\.id\)/)
  assert.match(events, /closeEvent\(event\.id\)/)
  assert.match(events, /slotName: 'severity'/)
  assert.match(events, /slotName: 'status'/)
  const channels = read('src/views/monitor/components/NotificationChannelsPanel.vue')
  assert.match(channels, /testChannel\(channel\.id\)/)
  assert.match(channels, /channel\.url/)
  assert.match(channels, /HTTPS/)
})

test('system selects have accessible names and node switching exposes selection', () => {
  const services = read('src/views/system/components/SystemServicesTab.vue')
  const processes = read('src/views/system/components/SystemProcessesTab.vue')
  const overview = read('src/views/system/components/SystemOverviewTab.vue')
  assert.match(services, /<UiSelect v-model="state" :options="stateOptions" aria-label="服务状态筛选" \/>/)
  assert.match(processes, /<UiSelect v-model="sort" :options="sortOptions" aria-label="进程排序" \/>/)
  assert.match(overview, /class="node-tabs" role="group" aria-label="选择节点"/)
  assert.match(overview, /:aria-pressed="selectedNode\?\.id === node\.id"/)
})

test('ModuleView resolves both builtin pages', () => {
  const view = read('src/views/ModuleView.vue')
  assert.match(view, /const MonitorView = defineAsyncComponent\(\(\) => import\('\.\/monitor\/index\.vue'\)\)/)
  assert.match(view, /const SystemView = defineAsyncComponent\(\(\) => import\('\.\/system\/index\.vue'\)\)/)
  assert.match(view, /<MonitorView v-else-if="current\?\.component === 'monitor'" \/>/)
  assert.match(view, /<SystemView v-else-if="current\?\.component === 'system'" \/>/)
})

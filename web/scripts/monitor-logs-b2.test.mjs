// Contract guard for B2: monitor/log range controls, page clamping, empty
// states, refresh loading, alert/channel form validation, webhook URL policy,
// audit page-size behavior and lifecycle policy validation.

import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import test from 'node:test'
import { fileURLToPath } from 'node:url'
import ts from 'typescript'

const root = join(dirname(fileURLToPath(import.meta.url)), '..')
const read = (path) => readFileSync(join(root, path), 'utf8')

async function loadTs(path) {
  const source = read(path)
  const { outputText } = ts.transpileModule(source, {
    compilerOptions: { module: ts.ModuleKind.ESNext, target: ts.ScriptTarget.ES2020 },
  })
  assert.doesNotMatch(outputText, /^\s*import\s/m, `${path} must stay runtime-import free`)
  return import(`data:text/javascript;base64,${Buffer.from(outputText).toString('base64')}`)
}

function callbackError(call) {
  let error
  call((value) => {
    error = value
  })
  return error
}

test('history range is a UiRadioGroup button strip with real aria labels', () => {
  const tab = read('src/views/monitor/components/MonitorHistoryTab.vue')
  assert.match(tab, /import \{[^}]*UiRadioGroup/)
  assert.match(tab, /<UiRadioGroup[^>]*v-model="range"[^>]*type="button"[^>]*aria-label="时间范围"/)
  assert.match(tab, /<UiRadio v-for="item in rangeOptions"/)
  assert.match(tab, /:value="item.value"/)
  assert.doesNotMatch(tab, /setRange\(/)
  assert.doesNotMatch(tab, /aria-label="'/)
  assert.match(tab, /aria-label="历史指标范围"/)
  assert.match(tab, /<UiSelect[\s\S]*?aria-label="节点"/)
  assert.match(tab, /getHistory\(node\.value, range\.value\)/)
})

test('monitor refresh surfaces loading instead of an invisible refreshing flag', () => {
  const overview = read('src/views/monitor/components/MonitorOverviewTab.vue')
  assert.match(overview, /:loading="refreshing"[^>]*@click="refresh"/)
  assert.match(overview, /:loading="loading \|\| refreshing"/)
  assert.doesNotMatch(overview, /aria-label="'/)
  assert.match(overview, /aria-label="节点"/)
  assert.match(overview, /:aria-pressed="record\.id === selected\?\.id"/)

  const kpi = read('src/views/monitor/components/AlertKpiStrip.vue')
  assert.match(kpi, /const refreshing = ref\(false\)/)
  assert.match(kpi, /UiSpin/)
  assert.match(kpi, /v-if="refreshing && !loading"/)
  assert.match(kpi, /正在刷新告警摘要/)

  for (const path of [
    'src/views/monitor/components/AlertRulesPanel.vue',
    'src/views/monitor/components/AlertEventsPanel.vue',
    'src/views/monitor/components/NotificationChannelsPanel.vue',
  ]) {
    const source = read(path)
    assert.match(source, /const refreshing = ref\(false\)/, `${path} needs refreshing`)
    assert.match(source, /:loading="loading \|\| refreshing"/, `${path} refresh control must show loading`)
    assert.match(source, /refreshing\.value = true/, `${path} must set refreshing`)
    assert.match(source, /refreshing\.value = false/, `${path} must clear refreshing`)
  }
})

test('alert rule and event panels clamp pages instead of showing an empty overrun page', () => {
  for (const path of [
    'src/views/monitor/components/AlertRulesPanel.vue',
    'src/views/monitor/components/AlertEventsPanel.vue',
  ]) {
    const source = read(path)
    assert.match(source, /clampPage/, `${path} must clamp the page`)
    assert.match(source, /pageSlice/, `${path} must slice the clamped page`)
    assert.match(source, /const safePage = computed\(/, `${path} needs safePage`)
    assert.match(source, /watch\(safePage, \(next\) => \{/, `${path} must write the clamp back`)
    assert.match(source, /:page="safePage"/, `${path} footer must receive the clamped page`)
  }
  const rules = read('src/views/monitor/components/AlertRulesPanel.vue')
  assert.match(rules, /const pagedRules = computed\(\(\) => pageSlice\(filteredRules\.value, page\.value, pageSize\.value\)\)/)
  const events = read('src/views/monitor/components/AlertEventsPanel.vue')
  assert.match(events, /const paged = computed\(\(\) => pageSlice\(filtered\.value, page\.value, pageSize\.value\)\)/)
  assert.match(events, /query\.value\.trim\(\) !== '' \|\| severity\.value !== 'all' \|\| status\.value !== 'all'/)
  assert.match(events, /:kind="error \? 'error' : filterActive \? 'filtered' : 'empty'"/)
  assert.match(events, /:reason="error \|\| \(filterActive \? '当前状态、级别或搜索条件下没有告警事件。'/)
})

test('alert and channel forms declare fields/rules and validate before submit', () => {
  const ruleModal = read('src/views/monitor/components/AlertRuleModal.vue')
  assert.match(ruleModal, /const form = reactive\(\{ name, nodeID, metric, operator, threshold, duration, severity, channelIDs, enabled \}\)/)
  assert.match(ruleModal, /<UiForm ref="formRef" :model="form" :rules="rules" layout="vertical"/)
  for (const field of ['name', 'nodeID', 'metric', 'operator', 'threshold', 'duration', 'severity', 'channelIDs', 'enabled']) {
    assert.match(ruleModal, new RegExp(`<UiFormItem[^>]*field="${field}"`), `rule field ${field}`)
  }
  assert.match(ruleModal, /if \(await formRef\.value\?\.validate\(\)\) return/)
  assert.match(ruleModal, /持续时间必须是 0\.\.86400 的整数秒/)
  assert.match(ruleModal, /:busy="busy"/)
  assert.match(ruleModal, /<template #footer>/)
  assert.doesNotMatch(ruleModal, /:footer="false"/)
  assert.doesNotMatch(ruleModal, /:mask-closable=/)

  const channelModal = read('src/views/monitor/components/ChannelModal.vue')
  assert.match(channelModal, /const form = reactive\(\{ name, url, enabled \}\)/)
  assert.match(channelModal, /const rules = computed\(\(\) => \(\{/)
  assert.match(channelModal, /<UiForm ref="formRef" :model="form" :rules="rules" layout="vertical"/)
  assert.match(channelModal, /<UiFormItem field="name" label="名称" required>/)
  assert.match(channelModal, /<UiFormItem field="url" label="Webhook URL"/)
  assert.match(channelModal, /<UiFormItem field="enabled" label="启用">/)
  assert.match(channelModal, /validateWebhookUrl\(raw\)/)
  assert.match(channelModal, /if \(await formRef\.value\?\.validate\(\)\) return/)
  assert.match(channelModal, /:busy="busy"/)
  assert.match(channelModal, /<template #footer>/)
  assert.doesNotMatch(channelModal, /:footer="false"/)
  assert.doesNotMatch(channelModal, /:mask-closable=/)
})

test('channel URL validation matches the server loopback/HTTPS policy', async () => {
  const { loopbackHost, validateWebhookUrl } = await loadTs('src/views/monitor/channelUrl.ts')
  assert.equal(validateWebhookUrl('https://hooks.example.com/saop'), '')
  assert.equal(validateWebhookUrl('http://127.0.0.1:9000/hook'), '')
  assert.equal(validateWebhookUrl('http://127.8.9.10/hook'), '')
  assert.equal(validateWebhookUrl('http://localhost:9000/hook'), '')
  assert.equal(validateWebhookUrl('http://[::1]:9000/hook'), '')
  assert.equal(
    validateWebhookUrl('http://example.com/hook'),
    'webhook 只允许 HTTPS；HTTP 仅限 loopback 测试地址',
  )
  assert.equal(
    validateWebhookUrl('ftp://localhost/hook'),
    'webhook 只允许 HTTPS；HTTP 仅限 loopback 测试地址',
  )
  assert.equal(
    validateWebhookUrl('https://user:pass@example.com/hook'),
    'webhook URL 不允许用户信息或片段',
  )
  assert.equal(
    validateWebhookUrl('https://hooks.example.com/hook#frag'),
    'webhook URL 不允许用户信息或片段',
  )
  assert.equal(validateWebhookUrl('not a url'), 'webhook URL 无法解析')
  assert.equal(validateWebhookUrl(''), '请输入 Webhook URL')
  assert.equal(loopbackHost('localhost'), true)
  assert.equal(loopbackHost('[::1]'), true)
  assert.equal(loopbackHost('127.0.0.1'), true)
  assert.equal(loopbackHost('10.0.0.1'), false)

  const go = readFileSync(join(root, '..', 'internal/metrics/validate.go'), 'utf8')
  assert.match(go, /webhook 只允许 HTTPS；HTTP 仅限 loopback 测试地址/)
  assert.match(go, /webhook URL 不允许用户信息或片段/)
})

test('pagination helpers clamp deleted/filtered lists back to the last page', async () => {
  const { clampPage, pageCountOf, pageSlice } = await loadTs('src/views/monitor/pagination.ts')
  assert.equal(pageCountOf(0, 20), 1)
  assert.equal(pageCountOf(21, 10), 3)
  assert.equal(clampPage(3, 20, 10), 2)
  assert.equal(clampPage(4, 20, 10), 2)
  assert.equal(clampPage(0, 20, 10), 1)
  assert.equal(clampPage(3, 21, 10), 3)
  const items = Array.from({ length: 21 }, (_, index) => index + 1)
  assert.deepEqual(pageSlice(items, 3, 10), [21])
  assert.deepEqual(pageSlice(items, 99, 10), [21])
  assert.deepEqual(pageSlice(items.slice(0, 20), 3, 10), [11, 12, 13, 14, 15, 16, 17, 18, 19, 20])
})

test('AuditPanel queries once on page-size change and distinguishes error/filtered empty states', () => {
  const panel = read('src/views/logs/components/AuditPanel.vue')
  assert.match(panel, /const filtered = computed\(\(\) => event\.value\.trim\(\) !== '' \|\| actor\.value\.trim\(\) !== ''\)/)
  const changeSize = panel.slice(panel.indexOf('function changeSize'), panel.indexOf('function openDetail'))
  assert.match(changeSize, /if \(sizeNext === size\.value\) return/)
  assert.equal((changeSize.match(/load\(/g) ?? []).length, 1, 'page-size change must query once')
  assert.match(panel, /:kind="error \? 'error' : filtered \? 'filtered' : 'empty'"/)
  assert.match(panel, /:title="error \? '审计查询失败' : filtered \? '没有匹配的审计记录'/)
  assert.match(panel, /error \|\| \(filtered \? '当前事件或操作者筛选下没有记录。'/)
  assert.match(panel, /v-if="error && items\.length"/)
  assert.match(panel, /aria-label="审计时间范围"/)
})

test('LifecyclePanel uses UiForm rules for numeric ranges and directory paths', async () => {
  const panel = read('src/views/logs/components/LifecyclePanel.vue')
  assert.match(panel, /<UiForm ref="formRef" :model="form" :rules="rules" layout="vertical"/)
  for (const field of ['enabled', 'schedule', 'max_size_mb', 'max_age_days', 'keep_files', 'compress', 'dirs']) {
    assert.match(panel, new RegExp(`<UiFormItem[^>]*field="${field}"`), `lifecycle field ${field}`)
  }
  assert.match(panel, /if \(await formRef\.value\?\.validate\(\)\) return/)
  assert.match(panel, /integerRangeError\(value, 1, 1024/)
  assert.match(panel, /integerRangeError\(value, 1, 3650/)
  assert.match(panel, /integerRangeError\(value, 1, 100/)
  assert.match(panel, /lifecycleDirsError\(value\)/)
  assert.match(panel, /dirs: \[\.\.\.new Set\(lifecycleDirs\(form\.dirs\)\)\]/)
  assert.match(panel, /class="switch-wrap"><UiSwitch v-model="form\.enabled"/)
  assert.match(panel, /class="switch-wrap"><UiSwitch v-model="form\.compress"/)
  assert.match(panel, /日志根目录/)

  const { integerRangeError, lifecycleDirs, lifecycleDirsError } = await loadTs('src/views/logs/lifecycleForm.ts')
  assert.equal(integerRangeError('10', 1, 1024, '单文件阈值（MB）'), '')
  assert.match(integerRangeError('0', 1, 1024, '单文件阈值（MB）'), /1\.\.1024/)
  assert.match(integerRangeError('1025', 1, 1024, '单文件阈值（MB）'), /1\.\.1024/)
  assert.match(integerRangeError('1.5', 1, 1024, '单文件阈值（MB）'), /整数/)
  assert.equal(integerRangeError('3650', 1, 3650, '保留天数'), '')
  assert.equal(integerRangeError('100', 1, 100, '保留份数'), '')
  assert.match(integerRangeError('', 1, 100, '保留份数'), /请输入/)
  assert.deepEqual(lifecycleDirs(' /var/log/a \n\n/var/log/b '), ['/var/log/a', '/var/log/b'])
  assert.equal(lifecycleDirsError(''), '')
  assert.equal(lifecycleDirsError('/var/log/a\n/var/log/b'), '')
  assert.match(lifecycleDirsError('relative/path'), /绝对路径/)
  assert.match(lifecycleDirsError('/var/log/../etc'), /\.\. 段/)
  assert.match(lifecycleDirsError('/var/log/a\u0001b'), /控制字符/)
  assert.match(lifecycleDirsError(Array.from({ length: 33 }, (_, index) => `/var/log/${index}`).join('\n')), /最多 32 个/)
})

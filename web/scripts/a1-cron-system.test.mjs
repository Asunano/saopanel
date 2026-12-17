// Regression contracts for A1: the root confirmation gate is a real async
// callback, system actions use the shared row menu, form controls keep their
// names, and the shell/dashboard copy and badge shape stay fixed.

import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import test from 'node:test'
import { fileURLToPath } from 'node:url'

const root = join(dirname(fileURLToPath(import.meta.url)), '..')
const read = (path) => readFileSync(join(root, path), 'utf8')

test('RootGateModal awaits the parent confirm callback and only closes on true', () => {
  const modal = read('src/views/cron/RootGateModal.vue')
  const page = read('src/views/cron/useCronPage.ts')
  const view = read('src/views/cron/index.vue')
  const api = read('src/api/cron.ts')
  // No fake emit: the callback is a prop that resolves to a real boolean.
  assert.match(modal, /confirm: \(gate: RootGate, task: CronTask\) => Promise<boolean>/)
  assert.match(modal, /const done = await props\.confirm\(/)
  assert.match(modal, /if \(!done\) \{[\s\S]*?return false/)
  assert.match(modal, /emit\('update:visible', false\)/)
  assert.match(modal, /:busy="busy"/)
  assert.match(modal, /role="alert"/)
  assert.doesNotMatch(modal, /emit\('confirmed'/)
  assert.doesNotMatch(modal, /approval|one-shot approval nonce/)
  // Parent returns Promise<boolean>, does not clear the gate before success,
  // and rejects with the operator-facing error for the dialog to show.
  assert.match(page, /async function onRootConfirmed\(gate: \{ confirm: string \}, task: CronTask\): Promise<boolean>/)
  assert.match(page, /catch \(e\) \{\s*throw new Error\(describeCronError\(e\)\)/)
  assert.match(page, /if \(!action\) return false/)
  assert.doesNotMatch(page, /approval/)
  assert.match(view, /:confirm="onRootConfirmed"/)
  assert.doesNotMatch(view, /@confirmed=/)
  // The stale approval token fields are gone from the cron write contract.
  assert.doesNotMatch(api, /approval\?: string/)
  assert.doesNotMatch(api, /gate\?: \{ confirm: string; approval: string \}/)
  assert.match(api, /gate\?: \{ confirm: string \}/)
})

test('system services use RowActions for the overflow instead of a modal menu', () => {
  const tab = read('src/views/system/components/SystemServicesTab.vue')
  assert.match(tab, /<RowActions/)
  assert.match(tab, /:actions="rowActions\(record\)"/)
  assert.match(tab, /:max-visible="1"/)
  assert.doesNotMatch(tab, /<UiModal|openMore|moreOpen|moreTarget|more-grid/)
  for (const key of ['start', 'stop', 'restart', 'reload', 'enable', 'disable']) {
    assert.match(tab, new RegExp(`key: '${key}'`))
  }
})

test('node switching and the system/cron/dashboard controls expose names', () => {
  const overview = read('src/views/system/components/SystemOverviewTab.vue')
  assert.match(overview, /role="group" aria-label="选择节点"/)
  assert.match(overview, /:aria-pressed="selectedNode\?\.id === node\.id"/)

  const controls = [
    ['src/views/system/components/SystemServicesTab.vue', ['aria-label="服务状态筛选"']],
    ['src/views/system/components/SystemProcessesTab.vue', ['aria-label="进程排序"']],
    ['src/views/cron/CronTaskModal.vue', ['aria-label="任务类型"', 'aria-label="调度后端"', 'aria-label="运行用户"', 'aria-label="并发策略"', 'aria-label="错过窗口后补跑（默认跳过）"']],
    ['src/views/cron/TaskParamsFields.vue', ['aria-label="从站点选择"', 'aria-label="快捷目标"', 'aria-label="请求方法"', 'aria-label="允许访问内网或回环地址"', 'aria-label="包含子目录"', 'aria-label="仅演练（只记录将删除的文件）"']],
  ]
  for (const [file, labels] of controls) {
    const source = read(file)
    for (const label of labels) assert.ok(source.includes(label), `${file} missing ${label}`)
  }
  assert.match(overview, /<UiButton[\s\S]*?:aria-pressed=/)
})

test('update badge is a corner mark and the dashboard aria-label has no quotes', () => {
  const entry = read('src/components/shell/UpdateEntry.vue')
  assert.match(entry, /<UiBadge v-if="available" :count="1" dot label="有新版本可用">\s*<UiIcon name="download" :size="12"/)
  assert.match(entry, /<UiBadge v-if="available" :count="1" dot label="有新版本可用">\s*<UiIcon name="download" :size="16"/)
  assert.doesNotMatch(entry, /<UiBadge[^>]*\/>/)
  const details = read('src/views/dashboard/NetworkDiskDetails.vue')
  assert.match(details, /aria-label="详情类型"/)
  assert.doesNotMatch(details, /aria-label="'详情类型'"/)
  assert.match(details, /aria-label="网卡"/)
  assert.match(details, /aria-label="磁盘"/)
})

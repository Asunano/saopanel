// Source-level contract checks for the scheduled-task page. The backend
// contracts are fixed; these tests keep the UI from drifting back to a
// shell-only form or dropping the SSRF wording.

import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import test from 'node:test'
import { fileURLToPath } from 'node:url'

const root = join(dirname(fileURLToPath(import.meta.url)), '..')
const read = (path) => readFileSync(join(root, path), 'utf8')

test('cron API carries the four task types and the newest run fields', () => {
  const api = read('src/api/cron.ts')
  assert.match(api, /export type TaskType = 'shell' \| 'backup' \| 'url' \| 'log'/)
  assert.match(api, /export interface CronParams/)
  assert.match(api, /source\?: string/)
  assert.match(api, /expect_contains\?: string/)
  assert.match(api, /older_than_days\?: number/)
  assert.match(api, /last_duration_ms: number/)
  assert.match(api, /last_error\?: string/)
  assert.match(api, /\/api\/v1\/cron\/runs\?\$\{query\}/)
})

test('cron reads and writes use the v1 envelope and conditional writes', () => {
  const api = read('src/api/cron.ts')
  for (const path of [
    '/api/v1/cron/tasks',
    '/api/v1/cron/tasks/',
    '/api/v1/cron/runs',
  ]) {
    assert.ok(api.includes(path), `missing v1 path ${path}`)
  }
  assert.match(api, /ok !== true/)
  assert.match(api, /etag: string/)
  assert.match(api, /resource_version\?: number/)
  assert.match(api, /'If-Match': etag/)
  assert.match(api, /expected_version/)
  // The panel module is retired: no old cron route and no legacy meta read.
  assert.doesNotMatch(api, /\/api\/cron\/tasks\/root-approval/)
  assert.doesNotMatch(api, /legacyCronMeta/)
  assert.match(api, /documented defaults/)
})

test('cron errors get an operator-facing Chinese hint', () => {
  const api = read('src/api/cron.ts')
  for (const code of ['args_invalid', 'cron_unavailable', 'root_requires_human', 'unsupported_for_backend']) {
    assert.match(api, new RegExp(`${code}: '[^']*[\\u4e00-\\u9fff]`))
  }
  assert.match(api, /export function describeCronError/)
})

test('the form switches fields by type instead of showing one shell form', () => {
  const modal = read('src/views/cron/CronTaskModal.vue')
  for (const value of ['shell', 'backup', 'url', 'log']) {
    assert.match(modal, new RegExp(`value: '${value}'`))
  }
  assert.match(modal, /v-model:params="paramsModel"/)
  assert.match(modal, /if \(task.type !== 'shell'\) task.command = ''/)

  const fields = read('src/views/cron/TaskParamsFields.vue')
  assert.match(fields, /type === 'backup'/)
  assert.match(fields, /type === 'url'/)
  assert.match(fields, /保留份数/)
  assert.match(fields, /期望状态码/)
  assert.match(fields, /早于（天）/)
  assert.match(fields, /只记录将删除的文件/)
})

test('the URL form states the SSRF rule and keeps the opt-in', () => {
  const fields = read('src/views/cron/TaskParamsFields.vue')
  assert.match(fields, /默认拒绝 loopback、私有地址、链路本地与云元数据地址/)
  assert.match(fields, /params.allow_private/)
  assert.match(fields, /元数据地址/)
})

test('the list shows type, latest result and a readable failure', () => {
  const page = read('src/views/cron/index.vue')
  assert.match(page, /typeTone\(record.type\)/)
  assert.match(page, /record.last_duration_ms/)
  assert.match(page, /record.last_error/)
  assert.match(page, /durationText/)
  assert.match(page, /CronHistoryModal/)
})

test('rows use RowActions with run first, overflow actions and typed delete', () => {
  const page = read('src/views/cron/index.vue')
  assert.match(page, /const scrollX = computed\(\(\) => \(compact\.value \? 256 : 1120\)\)/)
  assert.match(page, /:scroll-x="scrollX"/)
  assert.match(page, /<RowActions/)
  assert.match(page, /:actions="rowActions\(record\)"/)
  assert.match(page, /:max-visible="1"/)
  assert.match(page, /@action="onRowAction\(record, \$event\)"/)
  assert.doesNotMatch(page, /@click="openMore\(record\)"/)
  assert.doesNotMatch(page, /@click="startEdit\(record\)"/)
  assert.doesNotMatch(page, /@click="remove\(record\)"/)
  assert.match(page, /<UiTypedConfirm/)
  assert.match(page, /title="删除计划任务"/)
  assert.match(page, /不再按计划触发/)
  assert.match(page, /历史记录仍保留/)
  assert.match(page, /@confirm="remove"/)
})

test('cron columns reserve readable widths and render a compact next run', () => {
  const format = read('src/views/cron/format.ts')
  assert.match(format, /width: 230/)
  assert.match(format, /width: 170/)
  assert.match(format, /title: '上次执行'/)
  assert.match(format, /slotName: 'lastRun'/)
  assert.match(format, /export const nextWhen/)
  assert.match(format, /export function lastRunWhen/)
  const page = read('src/views/cron/index.vue')
  assert.match(page, /nextWhen\(record\.next_run\)/)
  assert.match(page, /lastRunWhen\(record\.last_run_at\)/)
  assert.match(page, /:title="record\.next_run \? when\(record\.next_run\) : undefined"/)
})

test('cron keeps type filters and page actions in one compact toolbar', () => {
  const page = read('src/views/cron/index.vue')
  const filters = read('src/views/cron/CronFilters.vue')
  assert.match(page, /<template #toolbar>\s*<Toolbar/)
  assert.match(page, /<CronFilters v-model:type-filter="typeFilter" :counts="typeCounts" panel-id="cron-tasks" \/>/)
  assert.doesNotMatch(page, /class="cron-toolbar"/)
  // Same compact shared tab strip as the app store, counts as badges; the
  // table below is the linked tabpanel.
  assert.match(filters, /<UiPageTabs/)
  assert.match(filters, /:panels="false"/)
  assert.match(filters, /size="small"/)
  assert.match(filters, /:panel-id="panelId"/)
  assert.match(filters, /aria-label="任务类型筛选"/)
  assert.match(filters, /badge: props\.counts\?\.all \?\? 0/)
  assert.doesNotMatch(filters, /aria-pressed|<UiButton|class="chips"/)
  assert.match(page, /id="cron-tasks"[\s\S]*?role="tabpanel"/)
  assert.match(page, /class="hint cron-count"/)
  assert.match(page, /@media \(max-width: 720px\)[\s\S]*?flex: 1 1 var\(--size-160\)/)
})

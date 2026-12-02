// Source-level regression guard for the 日志 page. The browser E2E covers the
// running SSE stream; these checks pin the API contract and the admin gate.
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import test from 'node:test'
import { fileURLToPath } from 'node:url'

const root = join(dirname(fileURLToPath(import.meta.url)), '..')
const read = (path) => readFileSync(join(root, path), 'utf8')

test('logs API keeps sources/summary and adds query, errors and the SSE url', () => {
  const api = read('src/api/logs.ts')
  assert.match(api, /export interface LogSource/)
  assert.match(api, /export interface LogSummary/)
  assert.match(api, /export async function listLogSources\(\)/)
  assert.match(api, /export async function getLogSummary\(source: string, window = 4 \* 1024 \* 1024\)/)
  assert.match(api, /export async function queryLogs\(source: string, opts: LogQueryOptions = \{\}\)/)
  assert.match(api, /\/api\/logs\/query\?\$\{query\}/)
  assert.match(api, /export async function getErrorBuckets/)
  assert.match(api, /\/api\/logs\/errors\?\$\{query\}/)
  assert.match(api, /export function tailUrl\(source: string, offset = 0\)/)
  assert.match(api, /\/api\/logs\/tail\?source=\$\{encodeURIComponent\(source\)\}&offset=\$\{offset\}/)
})

test('logs API errors stay ApiError and explain the stable codes in Chinese', () => {
  const api = read('src/api/logs.ts')
  assert.match(api, /import \{ ApiError, request \} from '\.\.\/api'/)
  assert.match(api, /if \(!\(e instanceof ApiError\)\) throw e/)
  for (const code of [
    'logs_admin_required',
    'not_found',
    'args_invalid',
    'not_file',
    'not_access_log',
    'read_failed',
    'internal',
  ]) {
    assert.match(api, new RegExp(`${code}: '[^']*[\\u4e00-\\u9fff]`))
  }
  assert.match(api, /throw new ApiError\(e\.status, e\.code, `\$\{hint\}\$\{detail\}`\)/)
})

test('ModuleView resolves the logs builtin component', () => {
  const view = read('src/views/ModuleView.vue')
  assert.match(view, /const LogsView = defineAsyncComponent\(\(\) => import\('.\/logs\/index\.vue'\)\)/)
  assert.match(view, /<LogsView v-else-if="current\?\.component === 'logs'" \/>/)
})

test('logs page is admin-only and makes no request for a non-admin', () => {
  const page = read('src/views/logs/index.vue')
  assert.match(page, /const isAdmin = computed\(\(\) => session\.user\?\.role === 'admin'\)/)
  assert.match(page, /<PageHeader[\s\S]*title="日志"/)
  assert.match(page, /<UiAlert v-if="!isAdmin" type="warning"/)
  assert.match(page, /if \(admin && !loaded\.value\) void loadSources\(\)/)
  assert.match(page, /<template v-else>/)
  // The four panels live inside the admin branch, so a non-admin mounts none.
  assert.match(page, /<LogSourceBar v-model="selected"/)
  assert.match(page, /<LogSummaryPanel v-if="isAccess"/)
  assert.match(page, /<LogTailPanel :key="`tail-\$\{selected\}`"/)
  assert.match(page, /<LogQueryPanel :key="`query-\$\{selected\}`"/)
})

test('summary offers only the windows the backend honours', () => {
  const format = read('src/views/logs/format.ts')
  assert.match(format, /maxAnalyticsWindow/)
  assert.match(format, /label: '1 MiB', value: 1 \* 1024 \* 1024/)
  assert.match(format, /label: '4 MiB', value: 4 \* 1024 \* 1024/)
  assert.match(format, /label: '8 MiB', value: 8 \* 1024 \* 1024/)
  assert.doesNotMatch(format, /16 MiB/)
  const summary = read('src/views/logs/components/LogSummaryPanel.vue')
  assert.match(summary, /props\.source\.stream !== 'access'/)
  assert.match(summary, /getLogSummary\(props\.source\.id, windowSize\.value\)/)
  assert.match(summary, /summary\.value\?\.top_urls\.slice\(0, 10\)/)
  assert.match(summary, /summary\.value\?\.top_ips\.slice\(0, 10\)/)
  assert.match(summary, /UiProgress :percent="percent\(hour\.requests\)"/)
})

test('tail is capped, follows the bottom only when the operator is there, and closes', () => {
  const tail = read('src/views/logs/useLogTail.ts')
  assert.match(tail, /export function useLogTail\(maxLines = 500\)/)
  assert.match(tail, /lines\.value\.splice\(0, lines\.value\.length - maxLines\)/)
  assert.match(tail, /stream\?\.close\(\)/)
  assert.match(tail, /if \(lastOffset\.value > 0\) \{\s*open\(lastOffset\.value\)/)
  assert.match(tail, /stream\.onerror = \(\) => \{/)
  assert.match(tail, /failures >= MAX_FAILURES/)

  const panel = read('src/views/logs/components/LogTailPanel.vue')
  assert.match(panel, /onBeforeUnmount\(\(\) => tail\.dispose\(\)\)/)
  assert.match(panel, /follow\.value = el\.scrollHeight - el\.scrollTop - el\.clientHeight < 24/)
  assert.match(panel, /@click="toggleFollow"/)
  assert.match(panel, /跟随中/)
  for (const action of ['pause', 'resume', 'clear', 'reconnect']) {
    assert.match(panel, new RegExp(`tail\\.${action}\\(\\)`))
  }
  assert.match(panel, /overflow-x: auto/)
  assert.match(panel, /overflow-y: auto/)
})

test('query validates the line limit and aggregates errors by count', () => {
  const query = read('src/views/logs/components/LogQueryPanel.vue')
  assert.match(query, /limit < 1 \|\| limit > 2000/)
  assert.match(query, /行数必须是 1 到 2000 之间的整数/)
  assert.match(query, /queryLogs\(props\.source\.id, \{ since: sinceValue, lines: limit \}\)/)
  assert.match(query, /getErrorBuckets\(props\.source\.id, \{ since: sinceValue, lines: limit \}\)/)
  assert.match(query, /\[\.\.\.errors\.buckets\]\.sort\(\(a, b\) => b\.count - a\.count\)/)
  assert.match(query, /v-for="bucket in buckets"/)
})

test('the log content panels never offer a write action', () => {
  for (const path of [
    'src/views/logs/components/LogSourceBar.vue',
    'src/views/logs/components/LogSummaryPanel.vue',
    'src/views/logs/components/LogTailPanel.vue',
    'src/views/logs/components/LogQueryPanel.vue',
  ]) {
    const text = read(path)
    assert.doesNotMatch(text, /method:\s*'POST'|method:\s*'DELETE'|method:\s*'PUT'/)
    assert.doesNotMatch(text, /\/api\/logs\/(delete|clear|truncate)/)
  }
})

test('log mutations are limited to lifecycle and panel backups', () => {
  const api = read('src/api/logs.ts')
  assert.match(api, /updateLogLifecycle/)
  assert.match(api, /runLogLifecycle/)
  assert.match(api, /runPanelBackup/)
  assert.doesNotMatch(api, /\/api\/logs\/(delete|clear|truncate)/)
  assert.doesNotMatch(api, /method:\s*'DELETE'/)
})

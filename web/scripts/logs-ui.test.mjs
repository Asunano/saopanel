// Source-level regression guard for the 日志 page. The browser E2E covers the
// running SSE stream; these checks pin the API contract and the admin gate.
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import test from 'node:test'
import { fileURLToPath } from 'node:url'
import ts from 'typescript'

const root = join(dirname(fileURLToPath(import.meta.url)), '..')
const read = (path) => readFileSync(join(root, path), 'utf8')

test('log reads use /api/v1/logs and drop the legacy since parameter', async () => {
  const api = await loadLogsApi()
  const state = mockLogsApi((call) => {
    const { pathname } = queryOf(call.path)
    if (pathname === '/api/v1/logs/sources') {
      return envelope({
        sources: [{ id: 'site:access.log', title: '站点访问', kind: 'file', stream: 'access' }],
      })
    }
    if (pathname === '/api/v1/logs/summary') {
      return envelope({
        source: 'site:access.log',
        window: 1024,
        lines: 2,
        status: {},
        top_urls: [],
        top_ips: [],
        hours: [],
        user_agents: [],
      })
    }
    if (pathname === '/api/v1/logs/query') {
      // count is optional on the wire; the page falls back to lines.length.
      return envelope({ source: 'site:access.log', lines: ['one', 'two'] })
    }
    if (pathname === '/api/v1/logs/errors') {
      return envelope({
        source: 'site:access.log',
        buckets: [{ fingerprint: 'fp', count: 2, sample: 'boom' }],
      })
    }
    throw new Error(`unexpected path: ${call.path}`)
  })

  const sources = await api.listLogSources()
  assert.deepEqual(sources.map((source) => source.id), ['site:access.log'])
  assert.equal(state.calls[0].path, '/api/v1/logs/sources')

  const summary = await api.getLogSummary('site:access.log', 1024)
  const summaryURL = queryOf(state.calls[1].path)
  assert.equal(summaryURL.pathname, '/api/v1/logs/summary')
  assert.equal(summaryURL.params.get('source'), 'site:access.log')
  assert.equal(summaryURL.params.get('window'), '1024')
  assert.equal(summary.lines, 2)

  const query = await api.queryLogs('site:access.log', {
    since: '2026-12-01T00:00:00Z',
    grep: 'GET /x',
    lines: 50,
  })
  const queryURL = queryOf(state.calls[2].path)
  assert.equal(queryURL.pathname, '/api/v1/logs/query')
  assert.equal(queryURL.params.get('source'), 'site:access.log')
  assert.equal(queryURL.params.get('grep'), 'GET /x')
  assert.equal(queryURL.params.get('lines'), '50')
  assert.equal(queryURL.params.has('since'), false)
  assert.deepEqual(query, { source: 'site:access.log', lines: ['one', 'two'], count: 2 })

  const errors = await api.getErrorBuckets('site:access.log', {
    since: '2026-12-01T00:00:00Z',
    lines: 50,
  })
  const errorsURL = queryOf(state.calls[3].path)
  assert.equal(errorsURL.pathname, '/api/v1/logs/errors')
  assert.equal(errorsURL.params.get('source'), 'site:access.log')
  assert.equal(errorsURL.params.get('lines'), '50')
  assert.equal(errorsURL.params.has('since'), false)
  assert.equal(errors.buckets[0].count, 2)
})

test('tailUrl points EventSource at the v1 stream and encodes the source', async () => {
  const api = await loadLogsApi()
  assert.equal(
    api.tailUrl('site:site.log', 42),
    '/api/v1/logs/tail/stream?source=site%3Asite.log&offset=42',
  )
  assert.equal(
    api.tailUrl('journal:nginx'),
    '/api/v1/logs/tail/stream?source=journal%3Anginx&offset=0',
  )

  // A source id with & or a space cannot inject another query field.
  const url = queryOf(api.tailUrl('a b&c=d', 7))
  assert.equal(url.pathname, '/api/v1/logs/tail/stream')
  assert.equal(url.params.get('source'), 'a b&c=d')
  assert.equal(url.params.get('offset'), '7')
})

test('lifecycle and panel backups are v1 agent documents read through the envelope', async () => {
  const api = await loadLogsApi()
  const policy = {
    enabled: true,
    dirs: ['/var/log/nginx'],
    max_size_mb: 100,
    max_age_days: 14,
    keep_files: 5,
    compress: true,
    schedule: 'daily',
  }
  const report = {
    started_at: '2026-12-04T00:00:00Z',
    finished_at: '2026-12-04T00:00:01Z',
    dirs: [],
    rotated: 2,
    compressed: 0,
    deleted: 1,
    errors: 0,
  }
  const backup = { name: 'panel-2026.db', path: '/x', size: 1, created_at: '' }
  const state = mockLogsApi((call) => {
    const { pathname } = queryOf(call.path)
    if (pathname === '/api/v1/logs/lifecycle') {
      // The agent answers {ok,data}; reading the envelope as the bare status
      // would leave policy undefined and the panel editing defaults.
      return envelope({ policy, next_run: '2026-12-05T00:00:00Z', running: false, dirs: [] })
    }
    if (pathname === '/api/v1/logs/lifecycle/run') return envelope(report)
    if (pathname === '/api/v1/logs/audit') {
      return envelope({
        items: [],
        total: 0,
        page: 2,
        size: 50,
        retention_days: 30,
        archive_dir: '/var/lib/saopanel/audit',
        archives: [],
      })
    }
    if (pathname === '/api/v1/logs/panel-backups') {
      return envelope({
        enabled: true,
        dir: '/var/lib/saopanel/backups',
        keep: 7,
        at: '03:00',
        next_run: '',
        running: false,
        backups: [],
      })
    }
    if (pathname === '/api/v1/logs/panel-backups/run') return envelope(backup)
    throw new Error(`unexpected path: ${call.path}`)
  })

  const status = await api.getLogLifecycle()
  assert.equal(status.policy.keep_files, 5)
  assert.equal(status.running, false)
  const saved = await api.updateLogLifecycle(policy)
  assert.equal(saved.policy.schedule, 'daily')
  const run = await api.runLogLifecycle()
  assert.equal(run.rotated, 2)
  const audit = await api.queryAudit({
    from: '2026-12-01',
    to: '2026-12-02',
    event: 'login',
    actor: 'admin',
    page: 2,
    size: 50,
  })
  assert.equal(audit.page, 2)
  assert.equal(audit.retention_days, 30)
  assert.equal(audit.archive_dir, '/var/lib/saopanel/audit')
  const backups = await api.getPanelBackups()
  assert.equal(backups.keep, 7)
  const created = await api.runPanelBackup()
  assert.equal(created.name, 'panel-2026.db')

  assert.deepEqual(
    state.calls.map((call) => queryOf(call.path).pathname),
    [
      '/api/v1/logs/lifecycle',
      '/api/v1/logs/lifecycle',
      '/api/v1/logs/lifecycle/run',
      '/api/v1/logs/audit',
      '/api/v1/logs/panel-backups',
      '/api/v1/logs/panel-backups/run',
    ],
  )
  // P7 retired the panel's own /api/logs module: every call, including the
  // agent-owned rotation and self-backup documents, is on /api/v1/logs.
  assert.equal(state.calls.every((call) => call.path.startsWith('/api/v1/logs/')), true)

  assert.equal(state.calls[0].method, 'GET')
  assert.equal(state.calls[1].method, 'PUT')
  assert.deepEqual(JSON.parse(state.calls[1].init.body), policy)
  assert.equal(state.calls[2].method, 'POST')

  const auditURL = queryOf(state.calls[3].path)
  assert.equal(auditURL.params.get('from'), '2026-12-01')
  assert.equal(auditURL.params.get('to'), '2026-12-02')
  assert.equal(auditURL.params.get('event'), 'login')
  assert.equal(auditURL.params.get('actor'), 'admin')
  assert.equal(auditURL.params.get('page'), '2')
  assert.equal(auditURL.params.get('size'), '50')

  assert.equal(state.calls[5].method, 'POST')
  assert.equal(
    api.panelBackupDownloadUrl('panel 2026.db'),
    '/api/v1/logs/panel-backups/download?name=panel%202026.db',
  )
})

test('log errors keep their code and explain the stable codes in Chinese', async () => {
  const api = await loadLogsApi()
  let thrown = null
  const state = mockLogsApi(() => {
    throw thrown
  })

  thrown = new api.ApiError(403, 'logs_admin_required', 'admin only')
  await assert.rejects(api.listLogSources(), (err) => {
    assert.equal(err instanceof api.ApiError, true)
    assert.equal(err.code, 'logs_admin_required')
    assert.equal(err.message, '仅管理员可查看日志')
    return true
  })

  thrown = new api.ApiError(500, 'internal', 'boom')
  await assert.rejects(api.listLogSources(), (err) => err.message === '日志服务暂时不可用：boom')

  thrown = new api.ApiError(400, 'unknown_code', 'raw detail')
  await assert.rejects(api.listLogSources(), (err) => {
    assert.equal(err.code, 'unknown_code')
    assert.equal(err.message, 'raw detail')
    return true
  })

  thrown = new Error('offline')
  await assert.rejects(api.listLogSources(), (err) => err.message === 'offline')

  // A v1 envelope can answer HTTP 200 with ok:false; it takes the same hint path.
  state.onRequest = async () => failure('args_invalid', 'bad source')
  await assert.rejects(api.queryLogs('missing', {}), (err) => {
    assert.equal(err.code, 'args_invalid')
    assert.equal(err.message, '查询参数不合法')
    return true
  })

  state.onRequest = async () => failure('log_source_not_found', 'gone')
  await assert.rejects(api.listLogSources(), (err) => err.code === 'log_source_not_found')

  // The two agent-owned documents share the envelope and the same hint table,
  // so an unconfigured rotation/backup says so instead of "internal".
  state.onRequest = async () => failure('lifecycle_unavailable', 'no manager')
  await assert.rejects(api.getLogLifecycle(), (err) => {
    assert.equal(err.code, 'lifecycle_unavailable')
    assert.equal(err.message, '日志切割未启用或不可用')
    return true
  })

  state.onRequest = async () => failure('backup_unavailable', 'no service')
  await assert.rejects(api.runPanelBackup(), (err) => {
    assert.equal(err.code, 'backup_unavailable')
    assert.equal(err.message, '面板备份未启用或不可用')
    return true
  })
})

// The logs API is TypeScript, so the runner cannot import it directly.
// Transpile it, replace its single runtime import with stubs, and evaluate the
// real module so every URL, method and envelope is asserted by calling it.
let logsApiPromise
function loadLogsApi() {
  logsApiPromise ??= (async () => {
    const source = read('src/api/logs.ts').replace(
      /import\s*\{[^}]*\}\s*from\s*'\.\.\/api'/,
      '',
    )
    const { outputText } = ts.transpileModule(source, {
      compilerOptions: { module: ts.ModuleKind.ESNext, target: ts.ScriptTarget.ES2020 },
    })
    assert.doesNotMatch(outputText, /^\s*import\s/m)
    const stub = `export class ApiError extends Error {
  constructor(status, code, message) {
    super(message)
    this.status = status
    this.code = code
    this.rawMessage = message
  }
}
export function request(path, init = {}) {
  return globalThis.__logsTest.onRequest(path, init)
}
`
    const url = `data:text/javascript;base64,${Buffer.from(stub + outputText).toString('base64')}`
    return import(url)
  })()
  return logsApiPromise
}

const envelope = (data) => ({ ok: true, data })
const failure = (code, message) => ({ ok: false, error: { code, message } })

function mockLogsApi(handler) {
  const state = { calls: [] }
  state.onRequest = async (path, init = {}) => {
    const call = { path, method: init.method ?? 'GET', init }
    state.calls.push(call)
    return handler(call, state)
  }
  globalThis.__logsTest = state
  return state
}

function queryOf(path) {
  const url = new URL(path, 'http://panel.test')
  return { pathname: url.pathname, params: url.searchParams }
}

test('ModuleView resolves the logs builtin component', () => {
  const view = read('src/views/ModuleView.vue')
  assert.match(view, /const LogsView = defineAsyncComponent\(\(\) => import\('.\/logs\/index\.vue'\)\)/)
  assert.match(view, /<LogsView v-else-if="current\?\.component === 'logs'" \/>/)
})

test('logs page is admin-only and makes no request for a non-admin', () => {
  const page = read('src/views/logs/index.vue')
  assert.match(page, /const isAdmin = computed\(\(\) => session\.user\?\.role === 'admin'\)/)
  assert.match(page, /<PageShell[^>]*class="logs-page"/)
  assert.match(page, /aria-label="日志分类"/)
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
  // The panel still offers a since field; the v1 API ignores it (covered
  // above), so this pins the call shape the API must keep tolerating.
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

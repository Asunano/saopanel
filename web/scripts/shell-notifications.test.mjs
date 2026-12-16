// Contracts for the notification/task tray: real endpoints, slow polling,
// visibility pause, three states per section and a jump target for every row.

import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import test from 'node:test'
import { fileURLToPath } from 'node:url'
import ts from 'typescript'

const root = join(dirname(fileURLToPath(import.meta.url)), '..')
const read = (path) => readFileSync(join(root, path), 'utf8')

async function model() {
  const source = read('src/components/shell/notificationModel.ts')
  const { outputText } = ts.transpileModule(source, {
    compilerOptions: { module: ts.ModuleKind.ESNext, target: ts.ScriptTarget.ES2020 },
  })
  const url = `data:text/javascript;base64,${Buffer.from(outputText).toString('base64')}`
  return import(url)
}

test('activity poller reads the v1 jobs envelope and the monitor events', () => {
  const poller = read('src/composables/useShellActivity.ts')
  // P7 removed the panel's own /api/jobs: jobs are the agent read surface, and
  // the poller must unwrap {ok,data.items} like every other v1 reader.
  assert.match(poller, /request<NodeJobList>\('\/api\/v1\/jobs\?limit=50'/)
  assert.match(poller, /body\.data\.items \?\? \[\]/)
  assert.doesNotMatch(poller, /['"`]\/api\/jobs/)
  assert.match(poller, /listEvents\('all', '', 100\)/)
  assert.match(poller, /SHELL_POLL_MS = 30_000/)
  assert.match(poller, /Promise\.allSettled/)
  assert.match(poller, /isRunningJob/)
  assert.match(poller, /isOpenAlert/)
  assert.match(poller, /openAlertCount/)
  assert.match(poller, /badgeCount/)
})

test('polling pauses while the document is hidden and resumes with a refresh', () => {
  const poller = read('src/composables/useShellActivity.ts')
  assert.match(poller, /document\.hidden/)
  assert.match(poller, /visibilitychange/)
  assert.match(poller, /clearInterval\(timer\)/)
  assert.match(poller, /setInterval\(\(\) => void refresh\(\), SHELL_POLL_MS\)/)
  assert.match(poller, /startTimer\(\)\s*void refresh\(\)/)
})

test('notification tray renders both sections with loading, empty and error states', () => {
  const tray = read('src/components/shell/NotificationCenter.vue')
  assert.match(tray, /运行中的任务/)
  assert.match(tray, /最近告警/)
  assert.match(tray, /正在读取任务与告警/)
  assert.match(tray, /没有运行中的任务/)
  assert.match(tray, /最近没有未关闭的告警/)
  assert.match(tray, /<UiAlert v-if="error" type="error"/)
  assert.match(tray, /jobPagePath\(job\)/)
  assert.match(tray, /go\(ALERT_PAGE\)/)
  assert.match(tray, /badgeCount\.value/)
  assert.match(tray, /aria-label="通知与任务"/)
})

test('notification drawer is modal, locks scrolling and respects reduced motion', () => {
  const drawer = read('src/components/shell/ShellDrawer.vue')
  const overlay = read('src/composables/useShellOverlay.ts')
  assert.match(drawer, /role="dialog"/)
  assert.match(drawer, /aria-modal="true"/)
  assert.match(drawer, /aria-label="关闭"/)
  assert.match(overlay, /document\.body\.style\.overflow = 'hidden'/)
  assert.match(overlay, /event\.key === 'Escape'/)
  assert.match(drawer, /prefers-reduced-motion: reduce/)
})

test('job kinds resolve to real pages and open alerts include every non-closed status', async () => {
  const { jobPagePath, jobKindLabel, isRunningJob, isOpenAlert } = await model()
  assert.equal(jobPagePath({ kind: 'cron_run' }), '/cron')
  assert.equal(jobPagePath({ kind: 'site_backup' }), '/site')
  assert.equal(jobPagePath({ kind: 'database_dump' }), '/database')
  assert.equal(jobPagePath({ kind: 'scan' }), '/security')
  assert.equal(jobPagePath({ kind: 'app_install' }), '/appstore')
  assert.equal(jobPagePath({ kind: 'probe' }), '/system')
  assert.equal(jobPagePath({ kind: 'unknown' }), '/dashboard')
  assert.equal(jobKindLabel('cron_run'), '计划任务')
  assert.equal(isRunningJob({ status: 'running' }), true)
  assert.equal(isRunningJob({ status: 'starting' }), true)
  assert.equal(isRunningJob({ status: 'queued' }), true)
  assert.equal(isRunningJob({ status: 'succeeded' }), false)
  for (const kind of ['appstore.install', 'appstore.upgrade', 'appstore.uninstall']) {
    assert.equal(jobPagePath({ kind }), '/appstore')
  }
  assert.equal(jobKindLabel('appstore.install'), '安装应用')
  assert.equal(jobKindLabel('appstore.upgrade'), '升级应用')
  assert.equal(isOpenAlert({ status: 'firing' }), true)
  assert.equal(isOpenAlert({ status: 'acknowledged' }), true)
  assert.equal(isOpenAlert({ status: 'resolved' }), true)
  assert.equal(isOpenAlert({ status: 'closed' }), false)
})

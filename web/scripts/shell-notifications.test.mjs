// Contracts for the notification/task tray: real endpoints, slow polling,
// visibility pause, retained task history, detail/log view and panel install
// tasks.

import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import test from 'node:test'
import { fileURLToPath } from 'node:url'
import ts from 'typescript'

const root = join(dirname(fileURLToPath(import.meta.url)), '..')
const read = (path) => readFileSync(join(root, path), 'utf8')

async function transpile(path) {
  const source = read(path)
  const { outputText } = ts.transpileModule(source, {
    compilerOptions: { module: ts.ModuleKind.ESNext, target: ts.ScriptTarget.ES2020 },
  })
  const url = `data:text/javascript;base64,${Buffer.from(outputText).toString('base64')}`
  return import(url)
}

const model = () => transpile('src/components/shell/notificationModel.ts')
const detailModel = () => transpile('src/components/shell/jobDetailModel.ts')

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

test('activity poller merges panel install tasks and keeps finished history', () => {
  const poller = read('src/composables/useShellActivity.ts')
  assert.match(poller, /listInstallTasks\(20\)/)
  assert.match(poller, /origin: 'node'/)
  assert.match(poller, /origin: 'panel'/)
  assert.match(poller, /finished_at: job\.finished_at/)
  assert.match(poller, /exit_code: job\.exit_code/)
  assert.match(poller, /finished_at: task\.finished_at/)
  assert.match(poller, /recentJobs/)
  assert.match(poller, /!isRunningJob/)
  assert.match(poller, /created_at/)
  assert.match(poller, /\.sort\(/)
  assert.match(poller, /saopanel:tasks-refresh/)
  assert.match(poller, /window\.addEventListener\('saopanel:tasks-refresh'/)
  assert.match(poller, /window\.removeEventListener\('saopanel:tasks-refresh'/)
})

test('polling pauses while the document is hidden and resumes with a refresh', () => {
  const poller = read('src/composables/useShellActivity.ts')
  assert.match(poller, /document\.hidden/)
  assert.match(poller, /visibilitychange/)
  assert.match(poller, /clearInterval\(timer\)/)
  assert.match(poller, /setInterval\(\(\) => void refresh\(\), SHELL_POLL_MS\)/)
  assert.match(poller, /startTimer\(\)\s*void refresh\(\)/)
})

test('notification tray renders running, history and alert sections with states', () => {
  const tray = read('src/components/shell/NotificationCenter.vue')
  assert.match(tray, /运行中的任务/)
  assert.match(tray, /最近任务/)
  assert.match(tray, /历史任务/)
  assert.match(tray, /最近告警/)
  assert.match(tray, /正在读取任务与告警/)
  assert.match(tray, /没有运行中的任务/)
  assert.match(tray, /暂无任务记录/)
  assert.match(tray, /最近没有未关闭的告警/)
  assert.match(tray, /<UiAlert v-if="error" type="error"/)
  assert.match(tray, /go\(ALERT_PAGE\)/)
  assert.match(tray, /badgeCount\.value/)
  assert.match(tray, /aria-label="通知与任务"/)
  // The tray now opens a detail view instead of routing to a business page.
  assert.doesNotMatch(tray, /go\(jobPagePath/)
  assert.match(tray, /<ShellJobList/)
  assert.match(tray, /:jobs="runningJobs"/)
  assert.match(tray, /:jobs="recentJobs"/)
  assert.match(tray, /<ShellJobDetail/)
  assert.match(tray, /const selected = ref<ShellJob \| null>\(null\)/)
  assert.match(tray, /selected \? '任务详情' : '通知与任务'/)
  assert.match(tray, /selected\.value = job/)
  assert.match(tray, /@back="selected = null"/)
  assert.match(tray, /运行中的任务会自动刷新日志/)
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
  const { jobPagePath, jobKindLabel, jobStatusLabel, jobStatusTone, isRunningJob, isOpenAlert } =
    await model()
  assert.equal(jobPagePath({ kind: 'cron_run' }), '/cron')
  assert.equal(jobPagePath({ kind: 'site_backup' }), '/site')
  assert.equal(jobPagePath({ kind: 'database_dump' }), '/database')
  assert.equal(jobPagePath({ kind: 'scan' }), '/security')
  assert.equal(jobPagePath({ kind: 'app_install' }), '/appstore')
  assert.equal(jobPagePath({ kind: 'probe' }), '/system')
  assert.equal(jobPagePath({ kind: 'unknown' }), '/dashboard')
  assert.equal(jobPagePath({ kind: 'panel_install' }), '/settings?tab=update')
  assert.equal(jobPagePath({ kind: 'panel_update' }), '/settings?tab=update')
  assert.equal(jobKindLabel('cron_run'), '计划任务')
  assert.equal(jobKindLabel('panel_install'), '安装面板')
  assert.equal(jobKindLabel('panel_update'), '升级面板')
  assert.equal(jobStatusLabel('queued'), '排队中')
  assert.equal(jobStatusLabel('starting'), '启动中')
  assert.equal(jobStatusLabel('running'), '运行中')
  assert.equal(jobStatusLabel('succeeded'), '成功')
  assert.equal(jobStatusLabel('failed'), '失败')
  assert.equal(jobStatusLabel('canceled'), '已取消')
  assert.equal(jobStatusLabel('timeout'), '超时')
  assert.equal(jobStatusLabel('interrupted'), '已中断')
  assert.equal(jobStatusTone('succeeded'), 'success')
  assert.equal(jobStatusTone('failed'), 'danger')
  assert.equal(jobStatusTone('timeout'), 'warning')
  assert.equal(jobStatusTone('canceled'), 'neutral')
  assert.equal(jobStatusTone('interrupted'), 'neutral')
  assert.equal(jobStatusTone('queued'), 'info')
  assert.equal(jobStatusTone('starting'), 'info')
  assert.equal(jobStatusTone('running'), 'info')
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

test('detail model merges install and node job updates and formats versions', async () => {
  const { mergeInstallTask, mergeNodeJob, jobOriginText, jobVersionText, jobExitCodeText } =
    await detailModel()
  const base = {
    id: 'update-1',
    kind: 'panel_update',
    target: '0.7.5',
    node: 'panel',
    status: 'queued',
    progress: 0,
    created_at: '2026-12-17T12:00:00Z',
    origin: 'panel',
  }
  const merged = mergeInstallTask(
    {
      id: 'update-1',
      kind: 'panel_update',
      target: '0.7.5',
      from_version: '0.7.4',
      node_id: 'panel',
      status: 'running',
      progress: 42,
      message: '3/12 package',
      exit_code: 0,
      trigger: 'panel',
      created_at: '2026-12-17T12:00:00Z',
      started_at: '2026-12-17T12:00:01Z',
      finished_at: '2026-12-17T12:00:20Z',
    },
    base,
  )
  assert.equal(merged.status, 'running')
  assert.equal(merged.progress, 42)
  assert.equal(merged.message, '3/12 package')
  assert.equal(merged.from_version, '0.7.4')
  assert.equal(merged.finished_at, '2026-12-17T12:00:20Z')
  assert.equal(merged.origin, 'panel')
  assert.equal(jobVersionText(merged), '0.7.4 → 0.7.5')
  assert.equal(jobOriginText(merged), '面板')
  assert.equal(jobExitCodeText(merged), '0')

  const node = mergeNodeJob(
    {
      id: 'job-1',
      kind: 'backup',
      target: 'site',
      node_id: 'node-a',
      status: 'succeeded',
      progress: 100,
      message: 'done',
      exit_code: 0,
      created_at: '2026-12-17T12:00:00Z',
      finished_at: '2026-12-17T12:00:05Z',
    },
    {
      id: 'job-1',
      kind: 'backup',
      target: 'site',
      node: 'node-a',
      status: 'running',
      progress: 50,
      created_at: '2026-12-17T12:00:00Z',
      origin: 'node',
    },
  )
  assert.equal(node.status, 'succeeded')
  assert.equal(node.progress, 100)
  assert.equal(node.exit_code, 0)
  assert.equal(node.origin, 'node')
  assert.equal(jobOriginText(node), '节点：node-a')
  assert.equal(jobVersionText(node), 'site')
})

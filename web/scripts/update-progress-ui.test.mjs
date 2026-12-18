// Contracts for the live panel-update progress view, the restart-aware polling
// loop, and the UpdateDialog hand-off from apply -> task progress.

import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import test from 'node:test'
import { fileURLToPath } from 'node:url'

const root = join(dirname(fileURLToPath(import.meta.url)), '..')
const read = (path) => readFileSync(join(root, path), 'utf8')

function scriptOf(source) {
  return source.match(/<script[^>]*>([\s\S]*?)<\/script>/)?.[1] ?? ''
}

test('update apply result carries the install task id while staying optional', () => {
  const api = read('src/api/settings.ts')
  assert.match(api, /export interface UpdateApplyResult\s*\{[^}]*started: boolean[^}]*version: string[^}]*task_id\?: string/s)
  assert.match(api, /\/api\/settings\/update\/apply/)
})

test('UpdateProgress stays inside the component budgets and never imports Arco', () => {
  const progress = read('src/views/settings/components/UpdateProgress.vue')
  assert.ok(progress.split('\n').length <= 400, 'UpdateProgress exceeds 400 lines')
  const script = scriptOf(progress)
  assert.ok(script.split('\n').length - 2 <= 160, 'UpdateProgress script exceeds 160 lines')
  assert.doesNotMatch(progress, /from\s+['"]@arco-design/)
  assert.doesNotMatch(progress, /<a-[a-z]/)
  assert.doesNotMatch(progress, /style="/)
})

test('UpdateProgress polls task and logs on one cadence with per-request tolerance', () => {
  const progress = read('src/views/settings/components/UpdateProgress.vue')
  const script = scriptOf(progress)
  assert.match(script, /defineProps<\{ taskId: string; version: string; fromVersion\?: string \}>\(\)/)
  assert.match(script, /defineEmits<\{ done: \[task: InstallTask\]; reload: \[\]; close: \[\]; retry: \[\] \}>\(\)/)
  assert.match(script, /POLL_MS = 1000/)
  assert.match(script, /Promise\.allSettled\(\[/)
  assert.match(script, /getInstallTask\(id\)/)
  assert.match(script, /getInstallTaskLogs\(id, 1000\)/)
  assert.match(script, /setTimeout\(/)
  assert.match(script, /clearTimeout\(timer\)/)
  assert.match(script, /onBeforeUnmount/)
  assert.match(script, /watch\(\(\) => props\.taskId, reset\)/)
  // One failed read keeps the other settled answer; a failed task read still
  // goes through the retry path.
  assert.match(script, /if \(logResult\.status === 'fulfilled'\) applyLogs\(logResult\.value\)/)
  assert.match(script, /if \(taskResult\.status !== 'fulfilled'\) return handleFailure\(taskResult\.reason\)/)
})

test('terminal tasks stop polling and notify both parent and the task tray', () => {
  const progress = read('src/views/settings/components/UpdateProgress.vue')
  const script = scriptOf(progress)
  assert.match(script, /TERMINAL = new Set\(\['succeeded', 'failed', 'canceled', 'timeout'\]\)/)
  assert.match(script, /if \(TERMINAL\.has\(next\.status\)\)/)
  assert.match(script, /finished = true[\s\S]*stopTimer\(\)[\s\S]*emit\('done', next\)/)
  assert.match(script, /window\.dispatchEvent\(new Event\('saopanel:tasks-refresh'\)\)/)
  // Terminal outcomes are toasts, not duplication beside progress/logs.
  assert.match(script, /notifyUpdateTerminal\(next, props\.version\)/)
  const helper = read('src/views/settings/components/updateProgressToast.ts')
  assert.match(helper, /toast\.success\(`更新成功，面板已升级到 v/)
  assert.match(helper, /toast\.error\(`\$\{title\}：/)
  assert.doesNotMatch(progress, /<UiAlert v-if="succeeded"/)
  assert.doesNotMatch(progress, /v-if="failed"/)
})

test('failed polls wait for a restarting panel, retry, and cap the wait', () => {
  const progress = read('src/views/settings/components/UpdateProgress.vue')
  const script = scriptOf(progress)
  assert.match(script, /OFFLINE_MAX_MS = 150_000/)
  assert.match(script, /NOT_FOUND_GRACE_MS = 10_000/)
  assert.match(script, /reason instanceof ApiError \? reason\.status : 0/)
  assert.match(script, /code === 403/)
  assert.match(script, /code === 404/)
  assert.match(script, /offline\.value = true/)
  assert.match(script, /offlineSince\.value = ms/)
  assert.match(script, /等待面板恢复超时，请稍后重试/)
  assert.match(script, /找不到该更新任务/)
  assert.match(script, /clearOffline\(\)/)
  assert.match(script, /function retryPolling\(\)/)
  assert.match(progress, /title="面板正在重启，等待恢复…"/)
  assert.match(progress, /正在等待重新连接，已等待 \{\{ offlineSeconds \}\} 秒/)
  assert.match(progress, /@click="retryPolling">重试/)
  // The offline banner must not replace an already loaded task/log view.
  assert.match(progress, /v-if="task\?\.message"/)
  assert.match(progress, /v-for="line in logs"/)
})

test('progress view shows versions, status, progress, meta and terminal actions', () => {
  const progress = read('src/views/settings/components/UpdateProgress.vue')
  for (const text of [
    "v{{ fromVersion || task?.from_version || '—' }} → v{{ version || task?.target || '—' }}",
    'jobStatusLabel(task.status)',
    'statusColor(jobStatusTone(task.status))',
    ':percent="(task?.progress ?? 0) / 100"',
    '任务 ID',
    '状态',
    '进度',
    '开始时间',
    '结束时间',
    '退出码',
    '更新源',
    '消息',
    '刷新页面',
    '重新检查更新',
    '后台运行',
    '可在后台继续，关闭弹窗后可在通知与任务查看',
    "emit('reload')",
    "emit('retry')",
    "emit('close')",
    'formatJobTime',
    'formatJobLogTime',
    'jobLogLevelClass',
  ]) {
    assert.ok(progress.includes(text), `UpdateProgress must include ${text}`)
  }
  assert.match(progress, /<div class="info">[\s\S]*<section class="logs"/)
  assert.match(progress, /刷新页面/)
  assert.match(progress, /重新检查更新/)
  assert.match(read('src/views/settings/components/updateProgressToast.ts'), /安装器未返回详细消息/)
  assert.match(read('src/views/settings/components/updateProgressToast.ts'), /退出码 \$\{task\.exit_code\}/)
})

test('install log panel is accessible, scrollable, bounded and handles empty/truncated states', () => {
  const progress = read('src/views/settings/components/UpdateProgress.vue')
  const css = read('src/views/settings/components/UpdateProgress.css')
  assert.match(progress, /<section class="logs"[\s\S]*?安装日志/)
  assert.match(progress, /role="log"/)
  assert.match(progress, /aria-live="polite"/)
  assert.match(progress, /@scroll="onScroll"/)
  assert.match(progress, /等待安装器输出日志…/)
  assert.match(progress, /暂无日志输出/)
  assert.match(progress, /较早日志已截断/)
  assert.match(progress, /@click="retryPolling"/)
  assert.match(progress, /autoScroll/)
  assert.match(progress, /scrollTop = el\.scrollHeight/)
  assert.match(progress, /nextTick/)
  assert.match(progress, /line\.ts/)
  assert.match(progress, /line\.level/)
  assert.match(progress, /line\.line/)
  assert.match(css, /\.log-box\s*\{[^}]*max-height: min\(54vh, 500px\)/s)
  assert.match(css, /\.log-box\s*\{[^}]*font-family: var\(--font-mono\)/s)
  assert.match(css, /\.log-box\s*\{[^}]*white-space: pre-wrap/s)
  assert.match(css, /overflow-wrap: anywhere/)
  assert.match(css, /\.log-line\.is-error[\s\S]*?--danger-6/)
  assert.match(css, /\.log-line\.is-warn[\s\S]*?--warning-6/)
})

test('UpdateProgress lays info on the left and logs on the right, stacking on phones', () => {
  const progress = read('src/views/settings/components/UpdateProgress.vue')
  const css = read('src/views/settings/components/UpdateProgress.css')
  assert.match(progress, /<div class="update-progress">\s*<div class="info">[\s\S]*?<\/div>\s*<section class="logs"/)
  assert.match(css, /\.update-progress\s*\{[^}]*display: grid;[^}]*grid-template-columns: minmax\(230px, 300px\) minmax\(0, 1fr\)/s)
  assert.match(css, /\.info\s*\{[^}]*display: flex;[^}]*flex-direction: column/s)
  assert.match(css, /\.logs\s*\{[^}]*min-width: 0/s)
  assert.match(css, /@media \(max-width: 760px\)[\s\S]*?\.update-progress\s*\{[^}]*grid-template-columns: minmax\(0, 1fr\)/s)
})

test('UpdateDialog starts the live view from apply and renders UpdateProgress', () => {
  const dialog = read('src/views/settings/components/UpdateDialog.vue')
  const script = scriptOf(dialog)
  assert.match(script, /const res = await applyUpdate\(status\.value\.latest\)/)
  assert.match(script, /taskFrom\.value = status\.value\.current/)
  assert.match(script, /taskVersion\.value = res\.version \|\| status\.value\.latest/)
  assert.match(script, /activeTask\.value = res\.task_id \|\| ''/)
  assert.match(script, /started\.value = true/)
  assert.match(script, /if \(!res\.task_id\) toast\.info\('更新已开始，请稍后刷新页面'\)/)
  assert.match(script, /window\.dispatchEvent\(new Event\('saopanel:tasks-refresh'\)\)/)
  assert.match(dialog, /<UpdateProgress[\s\S]*?:task-id="activeTask"[\s\S]*?:version="taskVersion"[\s\S]*?:from-version="taskFrom"/)
  assert.match(dialog, /@done="onTaskDone"/)
  assert.match(dialog, /@reload="reloadPage"/)
  assert.match(dialog, /@close="close"/)
  assert.match(dialog, /@retry="retryUpdate"/)
  assert.match(dialog, /:width="960"/)
  assert.match(dialog, /:busy="checking \|\| applying"/)
  // Legacy backends without task_id get a toast and the refresh action.
  assert.doesNotMatch(dialog, /title="更新已开始"/)
  assert.match(script, /function notifyCheck\(next: UpdateStatus\)[\s\S]*toast\.success\(`发现新版本/)
  assert.match(script, /toast\.error\('检查完成，但发布源返回错误'\)/)
  assert.match(script, /toast\.error\(updateMessageOf\(e\)\)/)
  assert.match(dialog, /v-if="started" type="primary" @click="reloadPage">刷新页面/)
})

test('UpdateDialog retries, closes, records done and restores running tasks', () => {
  const dialog = read('src/views/settings/components/UpdateDialog.vue')
  const model = read('src/views/settings/components/updateDialogModel.ts')
  const script = scriptOf(dialog)
  assert.match(script, /function onTaskDone\(task: InstallTask\)[\s\S]*?doneTask\.value = task[\s\S]*?saopanel:tasks-refresh/)
  assert.match(script, /function retryUpdate\(\)[\s\S]*?activeTask\.value = ''[\s\S]*?started\.value = false[\s\S]*?void runCheck\(\)/)
  assert.match(script, /function close\(\) \{\s*if \(checking\.value \|\| applying\.value\) return\s*emit\('update:open', false\)/)
  // An in-flight install can be backgrounded; only checking/applying block.
  const closeBody = script.match(/function close\(\) \{[\s\S]*?\n\}/)?.[0] ?? ''
  assert.ok(closeBody.includes('checking.value || applying.value'))
  assert.doesNotMatch(closeBody, /activeTask/)
  assert.match(script, /listInstallTasks\(10\)/)
  assert.match(script, /function runningUpdateTask\(tasks: InstallTask\[\]\)/)
  assert.match(dialog, /void load\(\)\.then\(\(\) => restoreRunningTask\(\)\)/)
  assert.match(script, /activeTask\.value = ''[\s\S]*?taskFrom\.value = ''[\s\S]*?started\.value = false/)
  assert.match(script, /task\.kind !== 'panel_update'/)
  assert.match(script, /task\.status !== 'queued' && task\.status !== 'running'/)
  assert.match(script, /task\.status === 'running'\) return true/)
  assert.match(script, /task\.target \|\| ''\)\.replace\(\/\^v\//)
  assert.match(model, /export function updateMessageOf/)
  assert.match(model, /export function readableUpdateStatus/)
})

test('UpdateDialog keeps existing update UI contracts and script budget', () => {
  const dialog = read('src/views/settings/components/UpdateDialog.vue')
  assert.ok(dialog.split('\n').length <= 400, 'UpdateDialog exceeds 400 lines')
  assert.ok(scriptOf(dialog).split('\n').length - 2 <= 200, 'UpdateDialog script exceeds 200 lines')
  assert.doesNotMatch(dialog, /from\s+['"]@arco-design/)
  assert.doesNotMatch(dialog, /<a-[a-z]/)
  for (const text of [
    '自动检查已关闭',
    '发布源检查失败',
    '发现新版本',
    '已是最新版本',
    '检查更新',
    '立即更新',
    '复制命令',
    '打开 Release',
    '更新设置',
    'sudo sp update',
    'tip="正在读取更新状态…"',
  ]) {
    assert.ok(dialog.includes(text), `UpdateDialog must keep ${text}`)
  }
})

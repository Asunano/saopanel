// Contracts for the task detail/log view and the install-task API client.

import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import test from 'node:test'
import { fileURLToPath } from 'node:url'

const root = join(dirname(fileURLToPath(import.meta.url)), '..')
const read = (path) => readFileSync(join(root, path), 'utf8')

test('tasks API covers install task list/detail/logs and node job detail/logs', () => {
  const api = read('src/api/tasks.ts')
  for (const text of [
    'JobLogLine',
    'JobLogPage',
    'InstallTask',
    'V1Envelope',
    'listInstallTasks',
    'getInstallTask',
    'getInstallTaskLogs',
    'getNodeJob',
    'getNodeJobLogs',
    '/api/install-tasks?limit=',
    '/api/install-tasks/${encodeURIComponent(id)}',
    '/api/install-tasks/${encodeURIComponent(id)}/logs?limit=${limit}',
    '/api/v1/jobs/${encodeURIComponent(id)}',
    '/api/v1/jobs/${encodeURIComponent(id)}/logs?limit=${limit}',
    'body.ok === true',
    'body.data',
    'throw new Error',
  ]) {
    assert.ok(api.includes(text), `tasks API must include ${text}`)
  }
  assert.match(api, /e instanceof ApiError/)
  assert.match(api, /e\.status === 403 \|\| e\.status === 503/)
  assert.match(api, /return \[\]/)
  assert.match(api, /items \?\? \[\]/)
})

test('task list rows are clickable and show kind, status, progress and origin', () => {
  const list = read('src/components/shell/ShellJobList.vue')
  assert.match(list, /defineProps<\{ jobs: ShellJob\[\]; empty: string \}>\(\)/)
  assert.match(list, /emit\('select', job\)/)
  assert.match(list, /jobKindLabel\(job\.kind\)/)
  assert.match(list, /job\.target \|\| job\.from_version \|\| job\.node \|\| job\.id/)
  assert.match(list, /jobStatusLabel\(job\.status\)/)
  assert.match(list, /jobStatusTone\(job\.status\)/)
  assert.match(list, /statusColor\(jobStatusTone\(job\.status\)\)/)
  assert.match(list, /job\.origin === 'panel' \? '面板'/)
  assert.match(list, /job\.progress \?\? 0/)
  assert.match(list, /job\.message/)
  assert.match(list, /<UiTag/)
})

test('task detail loads panel and node detail plus logs and polls running tasks', () => {
  const detail = read('src/components/shell/ShellJobDetail.vue')
  const surface = detail
  assert.match(detail, /defineProps<\{ job: ShellJob \}>\(\)/)
  assert.match(detail, /defineEmits<\{ back: \[\]; changed: \[\] \}>\(\)/)
  assert.match(detail, /getInstallTask\(job\.id\)/)
  assert.match(detail, /getInstallTaskLogs\(job\.id, 1000\)/)
  assert.match(detail, /getNodeJob\(job\.id\)/)
  assert.match(detail, /getNodeJobLogs\(job\.id, 1000\)/)
  assert.match(detail, /DETAIL_POLL_MS = 1500/)
  assert.match(detail, /setInterval\(\(\) => void load\(\), DETAIL_POLL_MS\)/)
  assert.match(detail, /clearInterval\(timer\)/)
  assert.match(detail, /document\.hidden/)
  assert.match(detail, /visibilitychange/)
  assert.match(detail, /onBeforeUnmount/)
  assert.match(detail, /isRunningJob\(current\.value\)/)
  assert.match(detail, /Promise\.allSettled/)
  assert.match(detail, /describeApiError/)
  assert.match(detail, /<UiAlert v-if="error" type="error"/)
  assert.match(detail, /重试/)
  assert.match(detail, /刷新/)
  assert.match(detail, /<UiProgress/)
  assert.match(detail, /:percent="percent"/)
  assert.match(detail, /\/ 100/)
  assert.match(detail, /jobStatusLabel\(current\.status\)/)
  assert.match(detail, /statusColor\(jobStatusTone\(current\.status\)\)/)
  assert.match(detail, /任务日志/)
  assert.match(detail, /role="log"/)
  assert.match(detail, /暂无日志输出/)
  assert.match(detail, /较早日志已截断/)
  assert.match(detail, /← 返回任务列表/)
  assert.match(detail, /jobPagePath\(current\.value\)/)
  assert.match(detail, /router\.push/)
  assert.match(detail, /openPage/)
  for (const label of [
    '任务 ID',
    '来源',
    '目标',
    '状态',
    '进度',
    '触发',
    '版本',
    '创建时间',
    '开始时间',
    '结束时间',
    '退出码',
    '消息',
  ]) {
    assert.ok(detail.includes(label), `detail must show ${label}`)
  }
  assert.match(detail, /autoScroll/)
  assert.match(detail, /@scroll="onScroll"/)
  assert.match(surface, /white-space: pre-wrap/)
  assert.match(surface, /overflow-wrap: anywhere/)
  assert.match(surface, /max-height: 45vh/)
})

test('applying a panel update wakes the task tray immediately', () => {
  const dialog = read('src/views/settings/components/UpdateDialog.vue')
  assert.match(dialog, /await applyUpdate\(/)
  assert.match(dialog, /window\.dispatchEvent\(new Event\('saopanel:tasks-refresh'\)\)/)
})

test('new shell task components stay inside size budget and never import Arco', () => {
  for (const file of [
    'src/components/shell/NotificationCenter.vue',
    'src/components/shell/ShellJobList.vue',
    'src/components/shell/ShellJobDetail.vue',
  ]) {
    const text = read(file)
    assert.ok(text.split('\n').length <= 400, `${file} exceeds 400 lines`)
    const script = text.match(/<script[^>]*>([\s\S]*?)<\/script>/)?.[1] ?? ''
    assert.ok(script.split('\n').length - 2 <= 200, `${file} script exceeds 200 lines`)
    assert.doesNotMatch(text, /from\s+['"]@arco-design/)
    assert.doesNotMatch(text, /<a-[a-z]/)
  }
})

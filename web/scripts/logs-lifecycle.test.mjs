// Source-level guard for the log lifecycle, audit trail and panel self-backup
// surfaces. The real HTTP/browser runs are separate; these checks keep the
// routes, admin gating and destructive-action wording from drifting.

import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import test from 'node:test'
import { fileURLToPath } from 'node:url'

const root = join(dirname(fileURLToPath(import.meta.url)), '..')
const read = (path) => readFileSync(join(root, path), 'utf8')

test('logs API names every maintenance endpoint on the v1 agent surface', () => {
  const api = read('src/api/logs.ts')
  for (const path of [
    '/api/v1/logs/lifecycle',
    '/api/v1/logs/lifecycle/run',
    '/api/v1/logs/audit',
    '/api/v1/logs/panel-backups',
    '/api/v1/logs/panel-backups/run',
    '/api/v1/logs/panel-backups/download',
  ]) {
    assert.match(api, new RegExp(path.replaceAll('/', '\\/').replaceAll('.', '\\.')))
  }
  // P7 retired the panel's own /api/logs module endpoints: the panel answers
  // 404 there now, so no client string may still name one.
  assert.doesNotMatch(api, /['"`]\/api\/logs\//)
  assert.match(api, /method: 'PUT'/)
  assert.match(api, /encodeURIComponent\(name\)/)
  for (const code of ['lifecycle_unavailable', 'audit_unavailable', 'backup_unavailable']) {
    assert.match(api, new RegExp(`${code}: '[^']*[\\u4e00-\\u9fff]`))
  }
})

test('logs page uses URL-backed tabs and keeps the admin gate', () => {
  const page = read('src/views/logs/index.vue')
  assert.match(page, /const isAdmin = computed\(\(\) => session\.user\?\.role === 'admin'\)/)
  assert.match(page, /key: 'archive'/)
  assert.match(page, /key: 'audit'/)
  assert.match(page, /route\.query\.tab/)
  assert.match(page, /router\.replace\(\{ query \}\)/)
  assert.match(page, /<LifecyclePanel \/>/)
  assert.match(page, /<AuditPanel \/>/)
})

test('lifecycle panel edits the policy and can run once', () => {
  const panel = read('src/views/logs/components/LifecyclePanel.vue')
  assert.match(panel, /getLogLifecycle\(\)/)
  assert.match(panel, /updateLogLifecycle\(policyFromForm\(\)\)/)
  assert.match(panel, /runLogLifecycle\(\)/)
  assert.match(panel, /keep_files/)
  assert.match(panel, /max_age_days/)
  assert.match(panel, /scheduleOptions/)
  assert.match(panel, /日志根目录/)
})

test('audit panel filters server-side and shows the hash chain', () => {
  const panel = read('src/views/logs/components/AuditPanel.vue')
  assert.match(panel, /queryAudit\(\{/)
  assert.match(panel, /from: fromISO\(\)/)
  assert.match(panel, /page: nextPage/)
  assert.match(panel, /prev_hash/)
  assert.match(panel, /selected\.hash/)
  assert.match(panel, /retention_days/)
  assert.match(panel, /class="range-wrap"/)
})

test('lifecycle switches do not stretch across the policy grid', () => {
  const panel = read('src/views/logs/components/LifecyclePanel.vue')
  assert.match(panel, /class="switch-wrap"><UiSwitch v-model="form\.enabled"/)
  assert.match(panel, /class="switch-wrap"><UiSwitch v-model="form\.compress"/)
  assert.match(panel, /\.switch-wrap \{\s*display: flex;/)
})

test('settings maintenance tab triggers backups and shows restore guidance', () => {
  const card = read('src/views/settings/components/MaintenanceCard.vue')
  assert.match(card, /getPanelBackups\(\)/)
  assert.match(card, /runPanelBackup\(\)/)
  assert.match(card, /panelBackupDownloadUrl\(backup\.name\)/)
  assert.match(card, /saopanel restore --from/)
  assert.match(card, /--recover/)

  const page = read('src/views/settings/index.vue')
  assert.match(page, /title: '维护'/)
  assert.match(page, /<MaintenanceCard \/>/)
})

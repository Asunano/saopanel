// Regression guard for the settings-page device sessions and recovery-code
// rotation. The API module and both cards must stay wired; the current device
// must never offer a "kick" action.

import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import test from 'node:test'
import { fileURLToPath } from 'node:url'

const root = join(dirname(fileURLToPath(import.meta.url)), '..')
const read = (path) => readFileSync(join(root, path), 'utf8')

test('settings page mounts the active sessions card behind the 2FA gate', () => {
  const settings = read('src/views/settings/index.vue')
  assert.match(settings, /import ActiveSessionsCard from '\.\/components\/ActiveSessionsCard\.vue'/)
  assert.match(settings, /<ActiveSessionsCard v-if="!session\.twoFactorSetupRequired" \/>/)
})

test('session card lists, revokes and disables the current row', () => {
  const card = read('src/views/settings/components/ActiveSessionsCard.vue')
  assert.match(card, /listAuthSessions\(\)/)
  assert.match(card, /revokeAuthSession\(s\.id\)/)
  assert.match(card, /:disabled="s\.current"/)
  assert.match(card, /确认踢下线/)
})

test('recovery dialog and two-factor card share the rotation endpoint', () => {
  const card = read('src/views/settings/components/TwoFactorCard.vue')
  assert.match(card, /import RecoveryCodesDialog from '\.\/RecoveryCodesDialog\.vue'/)
  assert.match(card, /重新生成恢复码/)
  const dialog = read('src/views/settings/components/RecoveryCodesDialog.vue')
  assert.match(dialog, /regenerateRecoveryCodes\(form\.value\.password, form\.value\.code\)/)
  assert.match(dialog, /恢复码只显示这一次/)
})

test('session API encodes the opaque id', () => {
  const api = read('src/api/sessions.ts')
  assert.match(api, /encodeURIComponent\(id\)/)
  assert.match(api, /method: 'DELETE'/)
  assert.doesNotMatch(api, /token_hash/)
})

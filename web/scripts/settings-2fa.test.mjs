// Per-account two-factor contract. The card must describe and operate on the
// signed-in account, and the API must never accept a target user id from the
// browser: the server resolves the session user instead.

import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import test from 'node:test'
import { fileURLToPath } from 'node:url'

const root = join(dirname(fileURLToPath(import.meta.url)), '..')
const read = (path) => readFileSync(join(root, path), 'utf8')

test('two-factor card names the signed-in account and per-account scope', () => {
  const card = read('src/views/settings/components/TwoFactorCard.vue')
  assert.match(card, /session\.user\?\.username/)
  assert.match(card, /当前账号/)
  assert.match(card, /每个账号/)
  assert.match(card, /按账号独立保存/)
  assert.match(card, /不会继承或覆盖其他账号的密钥/)
})

test('two-factor API calls never send a target user id', () => {
  const api = read('src/api/twoFactor.ts')
  for (const path of [
    '/api/auth/2fa/status',
    '/api/auth/2fa/setup',
    '/api/auth/2fa/enable',
    '/api/auth/2fa/disable',
    '/api/auth/2fa/recovery-codes',
  ]) {
    assert.match(api, new RegExp(path.replaceAll('/', '\\/')))
  }
  assert.doesNotMatch(api, /user_id/)
  assert.doesNotMatch(api, /userId/)
})

test('settings keeps account security available outside the admin tabs', () => {
  const tabs = read('src/views/settings/useSettingsTabs.ts')
  const index = read('src/views/settings/index.vue')
  assert.match(tabs, /item\.key === 'account'/)
  assert.match(tabs, /twoFactorSetupRequired/)
  assert.match(tabs, /fallbackTab/)
  assert.match(tabs, /isAdmin\.value \? 'panel' : 'account'/)
  assert.match(index, /session\.user\?\.role !== 'admin'/)
})

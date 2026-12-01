// Contract guard for the signed update-channel settings tab.

import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import test from 'node:test'
import { fileURLToPath } from 'node:url'

const root = join(dirname(fileURLToPath(import.meta.url)), '..')
const projectRoot = join(root, '..')
const read = (path) => readFileSync(join(root, path), 'utf8')
const readProject = (path) => readFileSync(join(projectRoot, path), 'utf8')

test('update API uses the admin settings endpoints', () => {
  const api = read('src/api/settings.ts')
  for (const text of [
    'getUpdateSettings',
    'saveUpdateSettings',
    'checkUpdate',
    '/api/settings/update',
    '/api/settings/update/check',
    'upgrade_command',
    'pubkey_set',
    'downgrade_blocked',
  ]) {
    assert.match(api, new RegExp(text))
  }
})

test('settings page has an admin-only update category', () => {
  const index = read('src/views/settings/index.vue')
  const tabs = read('src/views/settings/useSettingsTabs.ts')
  assert.match(index, /UpdateCard/)
  assert.match(index, /#tab-update/)
  assert.match(index, /title: '更新'/)
  assert.match(tabs, /return items\.filter\(\(item\) => item\.key === 'account'\)/)
})

test('update card shows versions, channel, command and readable errors', () => {
  const card = read('src/views/settings/components/UpdateCard.vue')
  for (const text of [
    '当前版本',
    '目标版本',
    '最近检查',
    'stable',
    'beta',
    '立即检查',
    '自动检查',
    '发布公钥',
    '发布清单地址',
    '升级命令已复制',
    '已阻止降级',
    '缺少发布公钥',
  ]) {
    assert.match(card, new RegExp(text))
  }
  assert.match(card, /upgrade_command/)
  assert.match(card, /versions\.json\.sig/)
})

test('update UI never installs or navigates by itself', () => {
  const card = read('src/views/settings/components/UpdateCard.vue')
  assert.doesNotMatch(card, /window\.open/)
  assert.doesNotMatch(card, /location\.(href|assign|replace)/)
  assert.doesNotMatch(card, /fetch\(/)
  assert.doesNotMatch(card, /systemctl/)
  assert.doesNotMatch(card, /install\.sh --upgrade \$/)
})

test('update layout stays inside tokens and mobile width', () => {
  const card = read('src/views/settings/components/UpdateCard.vue')
  // The component moved its rules to UpdateCard.css to stay inside the
  // 400-line budget; assert the same contract over both files.
  const style = read('src/views/settings/components/UpdateCard.css')
  const surface = card + '\n' + style
  assert.match(surface, /minmax\(min\(240px, 100%\), 1fr\)/)
  assert.match(surface, /overflow-wrap: anywhere/)
  assert.doesNotMatch(surface, /!important/)
  assert.doesNotMatch(surface, /\.arco-/)
  assert.doesNotMatch(card, /style="/)
})

test('backend exposes the update endpoints with admin and strict JSON', () => {
  const http = readProject('internal/modules/settings/update_http.go')
  const module = readProject('internal/modules/settings/module.go')
  assert.match(module, /GET \/update/)
  assert.match(module, /PUT \/update/)
  assert.match(module, /POST \/update\/check/)
  assert.match(http, /adminOnly/)
  assert.match(http, /decodeStrict/)
  assert.match(http, /settings\.update\.updated/)
  assert.match(module, /handleUpdateCheck/)
})

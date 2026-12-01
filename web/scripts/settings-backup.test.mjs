// Contract guard for the cloud backup settings tab. The API must never echo a
// secret, and the UI must keep "blank means keep" explicit rather than filling
// password inputs with a mask that could be saved back.

import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import test from 'node:test'
import { fileURLToPath } from 'node:url'

const root = join(dirname(fileURLToPath(import.meta.url)), '..')
const projectRoot = join(root, '..')
const read = (path) => readFileSync(join(root, path), 'utf8')
const readProject = (path) => readFileSync(join(projectRoot, path), 'utf8')

test('remote backup API uses the admin settings endpoints', () => {
  const api = read('src/api/settings.ts')
  for (const text of [
    'getRemoteBackup',
    'saveRemoteBackup',
    'testRemoteBackup',
    'listRemoteObjects',
    '/api/settings/backup/remote',
    '/backup/remote/test',
    '/backup/remote/objects',
    'access_key_set',
    'secret_key_set',
    'password_set',
    'rc_url_host',
    'username_set',
    'restart_required',
  ]) {
    assert.match(api, new RegExp(text))
  }
})

test('settings page exposes an admin-only cloud backup category', () => {
  const index = read('src/views/settings/index.vue')
  const tabs = read('src/views/settings/useSettingsTabs.ts')
  assert.match(index, /CloudBackupCard/)
  assert.match(index, /#tab-backup/)
  assert.match(index, /title: '云备份'/)
  assert.match(tabs, /return items\.filter\(\(item\) => item\.key === 'account'\)/)
})

test('cloud backup form covers providers, secret retention and objects', () => {
  const card = read('src/views/settings/components/CloudBackupCard.vue')
  const helpers = read('src/views/settings/components/cloudBackupHelpers.ts')
  for (const text of [
    '本地目录',
    'S3 / MinIO / R2 / OSS',
    'WebDAV',
    'rclone（rcd API）',
    's3:backup-bucket/panel',
    'Basic Auth 密码',
    '自动上传',
    'Access Key',
    'Secret Key',
    '已配置，留空保留',
    '掩码值不会被写回',
    '测试已保存配置',
    '保存配置（需重启）',
    '远端对象',
    '刷新列表',
    'objects.truncated',
  ]) {
    assert.match(card + helpers, new RegExp(text))
  }
  assert.match(card, /UiInputPassword/)
  assert.match(card, /objectPrefixOptions/)
  assert.doesNotMatch(card, /from '@arco-design\/web-vue'/)
  assert.doesNotMatch(card, /style="/)
})

test('cloud backup styles stay inside tokens and mobile width', () => {
  const css = read('src/views/settings/components/CloudBackupCard.css')
  assert.match(css, /minmax\(min\(260px, 100%\), 1fr\)/)
  assert.match(css, /overflow-wrap: anywhere/)
  assert.match(css, /@media \(max-width: 520px\)/)
  assert.doesNotMatch(css, /!important/)
  assert.doesNotMatch(css, /\.arco-/)
})

test('backend mounts strict admin-only remote backup endpoints', () => {
  const module = readProject('internal/modules/settings/module.go')
  const http = readProject('internal/modules/settings/backup_http.go')
  const httpUtil = readProject('internal/modules/settings/backup_http_util.go')
  assert.match(module, /GET \/backup\/remote/)
  assert.match(module, /PUT \/backup\/remote/)
  assert.match(module, /POST \/backup\/remote\/test/)
  assert.match(module, /GET \/backup\/remote\/objects/)
  assert.match(http, /adminOnly/)
  assert.match(http, /decodeStrict/)
  assert.match(http, /settings\.backup_remote\.updated/)
  assert.match(http + httpUtil, /masked values cannot be written back/)
  assert.match(http + httpUtil, /site\/.*database\/.*test\//)
  assert.match(http, /ErrNotConfigured|errRemoteDisabled/)
})

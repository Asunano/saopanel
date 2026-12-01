// Contract guard for the multi-user / API-key settings tab. These assertions
// are intentionally about the source surface: the backend tests own role
// enforcement, and this file owns "the UI cannot silently skip the warning".

import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import test from 'node:test'
import { fileURLToPath } from 'node:url'

const root = join(dirname(fileURLToPath(import.meta.url)), '..')
const projectRoot = join(root, '..')
const read = (path) => readFileSync(join(root, path), 'utf8')
const readProject = (path) => readFileSync(join(projectRoot, path), 'utf8')

test('settings exposes the admin-only users and keys category', () => {
  const index = read('src/views/settings/index.vue')
  const tabs = read('src/views/settings/useSettingsTabs.ts')
  assert.match(index, /UsersAndKeysCard/)
  assert.match(index, /#tab-users/)
  assert.match(index, /title: '用户与密钥'/)
  assert.match(tabs, /return items\.filter\(\(item\) => item\.key === 'account'\)/)
})

test('user API client uses the auth users contract', () => {
  const api = read('src/api/users.ts')
  assert.match(api, /\/api\/auth\/users/)
  assert.match(api, /method: 'PATCH'/)
  assert.match(api, /method: 'DELETE'/)
  assert.match(api, /\/password/)
  assert.match(api, /\/api\/auth\/api-keys/)
  assert.match(api, /UserRole = 'admin' \| 'operator' \| 'viewer'/)
})

test('user list protects the last administrator in the UI', () => {
  const card = read('src/views/settings/components/UsersCard.vue')
  assert.match(card, /至少保留一个启用的管理员/)
  assert.match(card, /不能禁用最后一个管理员/)
  assert.match(card, /isLastAdmin/)
  assert.match(card, /重置密码/)
  assert.match(card, /record\.self/)
  assert.doesNotMatch(card, /from '@arco-design\/web-vue'/)
})

test('api key screen shows plaintext once and warns about destructive scope', () => {
  const card = read('src/views/settings/components/APIKeysCard.vue')
  assert.match(card, /Bearer pk_/)
  assert.match(card, /只显示一次/)
  assert.match(card, /危险操作/)
  assert.match(card, /record\.prefix/)
  assert.match(card, /navigator\.clipboard/)
  assert.doesNotMatch(card, /localStorage|sessionStorage/)
  assert.doesNotMatch(card, /from '@arco-design\/web-vue'/)
})

test('backend enforces role helpers and scoped API keys', () => {
  const users = readProject('internal/auth/users.go')
  const apikey = readProject('internal/auth/apikey.go')
  const invoke = readProject('internal/core/invoke/invoke.go')
  const router = readProject('internal/api/router.go')
  assert.match(users, /otherActiveAdmins/)
  assert.match(users, /ErrLastAdmin/)
  assert.match(users, /ValidatePassword/)
  assert.match(apikey, /hashToken\(token\)/)
  assert.match(apikey, /AuthenticateAPIKey/)
  assert.match(invoke, /auth\.CanTool\(req\.Role, module, t\.Risk\)/)
  assert.match(invoke, /AllowsDestructive/)
  assert.match(router, /\/auth\/users/)
  assert.match(router, /\/auth\/api-keys/)
})

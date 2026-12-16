// Password-management UI contract. The backend tests own policy and session
// revocation; this file owns the surfaces that must not silently disappear:
// self change, admin re-auth, one-time tokens, forced change, and the forgot
// password fallback on the SPA login page.

import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import test from 'node:test'
import { fileURLToPath } from 'node:url'

const root = join(dirname(fileURLToPath(import.meta.url)), '..')
const read = (path) => readFileSync(join(root, path), 'utf8')

test('self password client uses the current/new contract', () => {
  const api = read('src/api/password.ts')
  assert.match(api, /'\/api\/auth\/password'/)
  assert.match(api, /'\/api\/auth\/password\/reset'/)
  assert.match(api, /current_password/)
  assert.match(api, /new_password/)
  assert.match(api, /resetPasswordWithToken/)
})

test('account security offers a current/new/confirm change form', () => {
  const card = read('src/views/settings/components/ChangePasswordCard.vue')
  const form = read('src/views/settings/components/ChangePasswordForm.vue')
  assert.match(card, /修改密码/)
  assert.match(card, /其他设备/)
  assert.match(form, /current_password/)
  assert.match(form, /new_password/)
  assert.match(form, /form\.confirm/)
  assert.match(form, /确认新密码/)
  assert.match(form, /sessions_revoked/)
  assert.match(form, /当前设备保持登录/)
  assert.match(form, /两步验证/)
  assert.match(form, /passwordPolicyError/)
})

test('settings account tab mounts the change-password card', () => {
  const index = read('src/views/settings/index.vue')
  assert.match(index, /import ChangePasswordCard from '\.\/components\/ChangePasswordCard\.vue'/)
  assert.match(index, /<ChangePasswordCard \/>/)
  assert.match(index, /#tab-account/)
})

test('admin reset re-authenticates the acting admin and explains old password', () => {
  const dialog = read('src/views/settings/components/UserPasswordResetDialog.vue')
  const api = read('src/api/users.ts')
  assert.match(dialog, /current_password/)
  assert.match(dialog, /force_change/)
  assert.match(dialog, /旧密码/)
  assert.match(dialog, /无法查看或找回/)
  assert.match(dialog, /全部登录会话会下线/)
  assert.match(dialog, /管理员身份/)
  assert.match(dialog, /两步验证/)
  assert.match(dialog, /resetUserPassword/)
  assert.match(api, /password-reset-token/)
  assert.match(api, /force_change\?: boolean/)
  assert.match(api, /sessions_revoked: number/)
})

test('reset token is issued with admin re-auth and shown once with copy', () => {
  const dialog = read('src/views/settings/components/UserResetTokenDialog.vue')
  const card = read('src/views/settings/components/UsersCard.vue')
  assert.match(dialog, /issuePasswordResetToken/)
  assert.match(dialog, /currentPassword/)
  assert.match(dialog, /navigator\.clipboard/)
  assert.match(dialog, /expires_at/)
  assert.match(dialog, /expires_in/)
  assert.match(dialog, /只显示这一次/)
  assert.match(dialog, /关闭窗口后无法再次查看/)
  assert.match(dialog, /复制重置码/)
  assert.doesNotMatch(dialog, /localStorage|sessionStorage/)
  // The list only knows the target and the dialog visibility; it never holds a
  // token value or a token column.
  assert.doesNotMatch(card, /issuedToken|record\.token|tokenValue/)
})

test('users table exposes reset, token and must-change badge', () => {
  const card = read('src/views/settings/components/UsersCard.vue')
  const model = read('src/views/settings/components/usersModel.ts')
  assert.match(card, /需改密/)
  assert.match(card, /must_change_password/)
  assert.match(card, /生成一次性重置码/)
  assert.match(card, /record\.self \? '修改我的密码' : '重置密码'/)
  assert.match(card, /UserPasswordResetDialog/)
  assert.match(card, /UserResetTokenDialog/)
  assert.match(card, /SelfPasswordDialog/)
  assert.match(model, /生成一次性重置码/)
  assert.match(model, /user\.self \? '修改我的密码' : '重置密码'/)
})

test('SPA login has the forgot stage using the public reset endpoint', () => {
  const login = read('src/views/LoginView.vue')
  assert.match(login, /忘记密码？/)
  assert.match(login, /重置密码/)
  assert.match(login, /重置令牌/)
  assert.match(login, /输入管理员提供的重置令牌/)
  assert.match(login, /请填写用户名、重置令牌和新密码/)
  assert.match(login, /用户名、令牌不正确或令牌已失效/)
  assert.match(login, /resetPasswordWithToken/)
  assert.match(login, /密码已重置，请使用新密码登录/)
  assert.match(login, /两次输入的新密码不一致/)
  assert.match(login, /invalid_reset_token/)
  assert.match(login, /ensureCsrfToken/)
})

test('auth error codes are localized for the new password flows', () => {
  const errors = read('src/errors.ts')
  for (const code of [
    'invalid_current_password',
    'invalid_reset_token',
    'password_policy',
    'password_unchanged',
    'password_change_required',
    'session_required',
    'two_factor_setup_required',
    'admin_required',
    'user_not_found',
  ]) {
    assert.match(errors, new RegExp(code))
  }
  assert.match(errors, /当前密码不正确/)
  assert.match(errors, /用户名、令牌不正确或令牌已失效/)
  assert.match(errors, /新密码不能与当前密码相同/)
  assert.match(errors, /请先修改密码/)
})

test('forced password change gates the router and login completion', () => {
  const router = read('src/router.ts')
  const state = read('src/state.ts')
  const login = read('src/views/LoginView.vue')
  const view = read('src/views/ChangePasswordView.vue')
  assert.match(router, /path: '\/change-password'/)
  assert.match(router, /mustChangePassword/)
  assert.match(router, /name: 'change-password'/)
  assert.match(state, /mustChangePassword/)
  assert.match(state, /must_change_password/)
  assert.match(login, /mustChangePassword/)
  assert.match(login, /name: 'change-password'/)
  assert.match(view, /ChangePasswordForm/)
  assert.match(view, /loadSession\(true\)/)
  assert.match(view, /loadModules\(true\)/)
})

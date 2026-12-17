// SSH target form validation and the manager's error/empty separation. The
// port and credential rules are pure helpers so both boundaries and the UiForm
// wiring are pinned here.
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import test from 'node:test'
import { fileURLToPath } from 'node:url'
import { sshCredentialIssue, sshPortIssue } from '../src/views/terminal/sshForm.ts'

const root = join(dirname(fileURLToPath(import.meta.url)), '..')
const read = (path) => readFileSync(join(root, path), 'utf8')

test('SSH port validation accepts only integers from 1 to 65535', () => {
  assert.equal(sshPortIssue(22), '')
  assert.equal(sshPortIssue('22'), '')
  assert.equal(sshPortIssue(' 65535 '), '')
  assert.equal(sshPortIssue(1), '')
  assert.match(sshPortIssue(''), /请输入端口/)
  assert.match(sshPortIssue('0'), /1 到 65535/)
  assert.match(sshPortIssue('65536'), /1 到 65535/)
  assert.match(sshPortIssue('22.5'), /1 到 65535/)
  assert.match(sshPortIssue('ssh'), /1 到 65535/)
})

test('SSH credential validation requires a credential on create or auth switch but allows keep-existing on edit', () => {
  const emptyPassword = { authType: 'password', password: '', privateKey: '' }
  const filledPassword = { authType: 'password', password: 'secret', privateKey: '' }
  const emptyKey = { authType: 'key', password: '', privateKey: '' }
  const badKey = { authType: 'key', password: '', privateKey: 'not a key' }
  const goodKey = {
    authType: 'key',
    password: '',
    privateKey: '-----BEGIN OPENSSH PRIVATE KEY-----\nabc\n-----END OPENSSH PRIVATE KEY-----',
  }
  const encryptedKey = {
    authType: 'key',
    password: '',
    privateKey: '-----BEGIN ENCRYPTED PRIVATE KEY-----\nabc',
  }
  assert.match(sshCredentialIssue(emptyPassword), /请输入 SSH 密码/)
  assert.equal(sshCredentialIssue(filledPassword), '')
  assert.equal(sshCredentialIssue(emptyPassword, true), '')
  assert.equal(sshCredentialIssue(emptyKey, true), '')
  assert.match(sshCredentialIssue(emptyKey), /请粘贴未加密的 OpenSSH 私钥/)
  assert.match(sshCredentialIssue(badKey), /BEGIN \.\.\. PRIVATE KEY/)
  assert.match(sshCredentialIssue(encryptedKey), /BEGIN \.\.\. PRIVATE KEY/)
  assert.equal(sshCredentialIssue(goodKey), '')
})

test('SSH target form wires UiForm rules for required fields, port and credentials', () => {
  const form = read('src/views/terminal/components/SshTargetFormDialog.vue')
  assert.match(form, /<UiForm ref="formRef" :model="form" :rules="rules" layout="vertical" @submit="save">/)
  for (const field of [
    'name', 'host', 'port', 'user', 'authType', 'password', 'privateKey', 'proxyJump', 'knownHosts',
  ]) {
    assert.match(form, new RegExp(`field="${field}"`))
  }
  assert.match(form, /sshPortIssue\(form\.port\)/)
  assert.match(form, /sshCredentialIssue\(form, keepsExistingSecret\.value\)/)
  assert.match(form, /if \(await formRef\.value\?\.validate\(\)\) return/)
  assert.match(form, /formRef\.value\?\.clearValidate\(\)/)
  assert.match(form, /:busy="saving"/)
  assert.doesNotMatch(form, /Number\(form\.port\) \|\| 22/)
})

test('SSH target manager separates load errors from empty and names row actions', () => {
  const manager = read('src/views/terminal/components/SshTargetManager.vue')
  assert.match(manager, /v-if="error && targets\.length"/)
  assert.match(manager, /v-else-if="error"[\s\S]*?kind="error"[\s\S]*?读取 SSH 目标失败/)
  assert.match(manager, /const probeError = ref\(''\)/)
  assert.match(manager, /:busy="probing"/)
  assert.match(manager, /:aria-label="`\$\{record\.host_fingerprint \? '重新探测' : '探测并确认'\} SSH 目标 \$\{record\.name\}`"/)
  assert.match(manager, /:aria-label="`编辑 SSH 目标 \$\{record\.name\}`"/)
  assert.match(manager, /:aria-label="`删除 SSH 目标 \$\{record\.name\}`"/)
  assert.match(manager, /UiAlert v-if="probeError"/)
})

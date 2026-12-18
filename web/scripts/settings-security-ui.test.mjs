// Contract guard for B1: settings/security forms validate beside the field,
// controls have their own accessible names, dangerous/busy overlays cannot be
// dismissed mid-flight, the SSH preview belongs to its exact parameters, and
// firewall disabled reasons are visible rather than title-only.

import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import test from 'node:test'
import { fileURLToPath } from 'node:url'
import ts from 'typescript'

const root = join(dirname(fileURLToPath(import.meta.url)), '..')
const read = (path) => readFileSync(join(root, path), 'utf8')

async function loadTs(path) {
  const source = read(path)
  const { outputText } = ts.transpileModule(source, {
    compilerOptions: { module: ts.ModuleKind.ESNext, target: ts.ScriptTarget.ES2020 },
  })
  assert.doesNotMatch(outputText, /^\s*import\s/m, `${path} must stay runtime-import free`)
  return import(`data:text/javascript;base64,${Buffer.from(outputText).toString('base64')}`)
}

function check(callback) {
  let error
  callback((value) => {
    error = value
  })
  return error
}

test('settings forms bind UiForm field/rules and validate before submitting', () => {
  const forms = [
    'src/views/settings/components/APIKeysCard.vue',
    'src/views/settings/components/UsersCard.vue',
    'src/views/settings/components/ChangePasswordForm.vue',
    'src/views/settings/components/UserPasswordResetDialog.vue',
    'src/views/settings/components/RecoveryCodesDialog.vue',
    'src/views/settings/components/UserResetTokenDialog.vue',
    'src/views/settings/components/TwoFactorDisableDialog.vue',
    'src/views/settings/components/TwoFactorCard.vue',
  ]
  for (const path of forms) {
    const source = read(path)
    assert.match(source, /<UiForm\b[^>]*:rules="(rules|createRules|setupRules)"/, `${path} must pass rules to UiForm`)
    assert.match(source, /<UiFormItem\b[^>]*field="/, `${path} must bind a field on UiFormItem`)
    assert.match(source, /\.validate\(\)/, `${path} must call form validate()`)
    if (path !== 'src/views/settings/components/TwoFactorCard.vue') {
      assert.doesNotMatch(source, /role="group"/, `${path} must not rely on an outer group label`)
    }
  }
  const apiKeys = read('src/views/settings/components/APIKeysCard.vue')
  assert.match(apiKeys, /createFormRef\.value\?\.validate\(\)/)
  assert.match(apiKeys, /<UiFormItem field="name" label="名称" required>/)
  assert.match(apiKeys, /<UiFormItem field="role" label="角色" required>/)
  assert.match(apiKeys, /apiKeyCreateRules\(/)
  const users = read('src/views/settings/components/UsersCard.vue')
  assert.match(users, /createFormRef\.value\?\.validate\(\)/)
  assert.match(users, /<UiFormItem field="username" label="用户名" required>/)
  assert.match(users, /<UiFormItem field="password" label="初始密码" required>/)
  assert.match(users, /userCreateRules\(/)
  const rules = read('src/views/settings/components/usersFormRules.ts')
  assert.match(rules, /usernameError/)
  assert.match(rules, /passwordPolicyError/)
  assert.match(rules, /密钥名称最多 64 个字符/)
})

test('settings cards give switches and selects their own accessible names', () => {
  const expectations = [
    ['src/views/settings/components/AccessSourcesCard.vue', /<UiSelect[^>]*aria-label="日志级别"/, /<UiSwitch[^>]*aria-label="公网要求两步验证"/],
    ['src/views/settings/components/PanelHttpsCard.vue', /aria-label="启用 HTTPS"/, /aria-label="无证书时使用自签名"/],
    ['src/views/settings/components/CloudBackupCard.vue', /<UiSelect[^>]*aria-label="Provider"/, /aria-label="Path-style 寻址"/],
    ['src/views/settings/components/MemoryProfileCard.vue', /<UiSelect[^>]*aria-label="内存档位"/, /UiAlert/],
    ['src/views/settings/components/UpdateCard.vue', /<UiSelect[^>]*aria-label="更新通道"/, /aria-label="自动检查"/],
    ['src/views/settings/components/MirrorSourceCard.vue', /<UiSelect[^>]*aria-label="镜像源档位"/, /UiAlert/],
  ]
  for (const [path, select, control] of expectations) {
    const source = read(path)
    assert.match(source, select, `${path} select needs a name`)
    assert.match(source, control, `${path} control needs a name`)
    assert.doesNotMatch(source, /<div role="group" aria-label=/, `${path} must not wrap controls in a group-only name`)
  }
  const apiKeys = read('src/views/settings/components/APIKeysCard.vue')
  assert.match(apiKeys, /<UiSwitch[^>]*aria-label="允许该密钥执行危险操作"/)
  assert.match(apiKeys, /<UiSelect[^>]*aria-label="角色"/)
  const users = read('src/views/settings/components/UsersCard.vue')
  assert.match(users, /<UiSelect[^>]*aria-label="角色"/)
  const backup = read('src/views/settings/components/CloudBackupCard.vue')
  assert.match(backup, /aria-label="启用远端副本"/)
  assert.match(backup, /aria-label="自动上传"/)
})

test('dangerous and busy dialogs use the shared busy guard and protect one-time secrets', () => {
  const busyDialogs = [
    'src/views/settings/components/APIKeysCard.vue',
    'src/views/settings/components/UsersCard.vue',
    'src/views/settings/components/UserPasswordResetDialog.vue',
    'src/views/settings/components/RecoveryCodesDialog.vue',
    'src/views/settings/components/UserResetTokenDialog.vue',
    'src/views/settings/components/TwoFactorDisableDialog.vue',
    'src/views/settings/components/ChangePasswordCard.vue',
    'src/views/settings/components/SelfPasswordDialog.vue',
    'src/views/settings/components/UpdateDialog.vue',
  ]
  for (const path of busyDialogs) {
    const source = read(path)
    assert.match(source, /:busy="/, `${path} must bind the modal busy guard`)
  }
  for (const path of [
    'src/views/settings/components/APIKeysCard.vue',
    'src/views/settings/components/RecoveryCodesDialog.vue',
    'src/views/settings/components/UserResetTokenDialog.vue',
  ]) {
    const source = read(path)
    assert.match(source, /:mask-closable="false"/, `${path} masks a one-time secret`)
    assert.match(source, /:esc-to-close="false"/, `${path} protects Escape on a one-time secret`)
  }
  assert.match(read('src/views/settings/components/ChangePasswordForm.vue'), /emit\('busy', true\)/)
  assert.match(read('src/views/settings/components/ChangePasswordForm.vue'), /emit\('busy', false\)/)
  assert.match(read('src/views/settings/components/ChangePasswordCard.vue'), /@busy="busying = \$event"/)
  assert.match(read('src/views/settings/components/SelfPasswordDialog.vue'), /@busy="busying = \$event"/)
})

test('dangerous cards show disabled reasons inline instead of only in title', () => {
  const maintenance = read('src/views/settings/components/MaintenanceCard.vue')
  assert.match(maintenance, /自动备份未启用，不能立即创建备份/)
  assert.match(maintenance, /role="status"|class="hint"/)
  const backup = read('src/views/settings/components/CloudBackupCard.vue')
  assert.match(backup, /启用远端副本并保存后可测试连接/)
  assert.match(backup, /:title="view\?\.enabled \? '' : '启用远端副本并保存后可测试连接'"/)
})

test('settings save outcomes use toast while standing warnings stay inline', () => {
  const card = read('src/views/settings/components/MirrorSourceCard.vue')
  assert.match(card, /toast\.success\(/)
  assert.doesNotMatch(card, /color="neutral"/)
  assert.doesNotMatch(card, /role="group"/)
  assert.match(card, /color="gray"/)
  assert.doesNotMatch(card, /saved\.value/)
  assert.doesNotMatch(card, /<UiAlert v-if="saved"/)
  assert.match(card, /:error="error"/)
  const memory = read('src/views/settings/components/MemoryProfileCard.vue')
  assert.match(memory, /toast\.success\('内存档位已保存，重启面板后生效/)
  assert.doesNotMatch(memory, /saved\.value/)
  assert.match(memory, /<UiAlert type="warning" title="保存后需重启面板">/)
  const backup = read('src/views/settings/components/useCloudBackup.ts')
  assert.match(backup, /toast\.success\('云备份配置已保存，重启面板后生效'\)/)
  assert.match(backup, /toast\.success\(`连接测试成功：/)
  assert.match(backup, /toast\.error\(remoteBackupError\(e\)\)/)
  const access = read('src/views/settings/components/useAccessNetwork.ts')
  assert.doesNotMatch(access, /toast\./)
})

test('SSH hardening drops stale previews, sends the previewed snapshot and locks until re-preview', async () => {
  const card = read('src/views/security/components/SecuritySSHHarden.vue')
  assert.match(card, /watch\(\s*\(\) => \[form\.port, form\.disable_root, form\.disable_password, form\.admin_user\]/)
  assert.match(card, /invalidatePreview\(\)/)
  assert.match(card, /plan\.value = null\s*\n\s*previewed\.value = null/)
  assert.match(card, /if \(!sameHardenInput\(input\(\), snapshot\)\)/)
  assert.match(card, /hardenSSH\(\{ \.\.\.previewed\.value, confirm: form\.confirm\.trim\(\) \}, false\)/)
  assert.match(card, /applied\.value = true\s*\n\s*previewed\.value = null/)
  assert.match(card, /hardenApplyReady\(plan\.value, previewed\.value, input\(\), form\.confirm, busy\.value, applied\.value\)/)
  assert.match(card, /<UiForm\b[^>]*:rules="rules"/)
  assert.match(card, /<UiFormItem[^>]*field="port"/)
  assert.match(card, /<UiFormItem[^>]*field="admin_user"/)
  assert.match(card, /<UiFormItem[^>]*field="confirm"/)
  assert.match(card, /<UiModal[^>]*:busy="busy"/)
  assert.match(card, /<template #footer>/)
  assert.match(card, /@keyup\.enter="confirmEnter"/)
  assert.doesNotMatch(card, /:footer="false"/)
  assert.doesNotMatch(card, /:mask-closable=/)
  assert.match(card, /aria-label="禁用 root 直接登录（PermitRootLogin no）"/)

  const flow = await loadTs('src/views/security/sshHardenFlow.ts')
  const previewed = { port: 2222, disable_root: true, disable_password: true, admin_user: 'deploy' }
  assert.equal(flow.sameHardenInput(previewed, { ...previewed, admin_user: ' deploy ' }), true)
  assert.equal(flow.sameHardenInput(previewed, { ...previewed, port: 2223 }), false)
  assert.equal(flow.sameHardenInput(null, previewed), false)
  const plan = { hostname: 'prod.example', changed: true }
  assert.equal(flow.hardenApplyReady(plan, previewed, previewed, 'PROD.EXAMPLE', false, false), true)
  assert.equal(flow.hardenApplyReady(plan, previewed, previewed, 'wrong', false, false), false)
  assert.equal(flow.hardenApplyReady(plan, previewed, { ...previewed, port: 2223 }, 'prod.example', false, false), false)
  assert.equal(flow.hardenApplyReady(plan, previewed, previewed, 'prod.example', true, false), false)
  assert.equal(flow.hardenApplyReady(plan, previewed, previewed, 'prod.example', false, true), false)
  assert.equal(flow.hardenApplyReady({ ...plan, changed: false }, previewed, previewed, 'prod.example', false, false), false)

  const form = { port: 0, disable_root: true, disable_password: false, admin_user: '', confirm: 'bad' }
  const rules = flow.hardenRules(form, () => 'prod.example')
  assert.match(check((cb) => rules.port[0].validator(0, cb)), /1–65535/)
  assert.match(check((cb) => rules.admin_user[0].validator('', cb)), /管理用户/)
  form.admin_user = 'root'
  assert.match(check((cb) => rules.admin_user[0].validator('root', cb)), /不能是 root/)
  form.admin_user = 'deploy'
  assert.equal(check((cb) => rules.admin_user[0].validator('deploy', cb)), undefined)
  assert.match(check((cb) => rules.confirm[0].validator('bad', cb)), /prod\.example/)
  form.confirm = 'Prod.Example'
  assert.equal(check((cb) => rules.confirm[0].validator(form.confirm, cb)), undefined)
})

test('firewall forms use the same UiForm validation and modal guard pattern', () => {
  for (const path of [
    'src/views/security/components/FirewallRuleDialog.vue',
    'src/views/security/components/FirewallForwardDialog.vue',
  ]) {
    const source = read(path)
    assert.match(source, /<UiForm\b[^>]*:rules="rules"/, `${path} needs UiForm rules`)
    assert.match(source, /<UiFormItem\b[^>]*field="/, `${path} needs field-bound items`)
    assert.match(source, /\.validate\(\)/, `${path} must validate before submit`)
    assert.match(source, /<UiModal[^>]*:busy="busy"/, `${path} must lock close paths while busy`)
    assert.match(source, /<template #footer>/, `${path} actions must live in #footer`)
    assert.doesNotMatch(source, /:footer="false"/, `${path} must not hide the footer`)
    assert.doesNotMatch(source, /:mask-closable=/, `${path} must use busy, not ad-hoc mask props`)
  }
  const forward = read('src/views/security/components/FirewallForwardDialog.vue')
  assert.doesNotMatch(forward, /<label[^>]*>\s*<UiCheckbox/)
  const rule = read('src/views/security/components/FirewallRuleDialog.vue')
  assert.match(rule, /ruleFormRules\(draft\)/)
  assert.match(forward, /forwardFormRules\(draft\)/)

  for (const path of [
    'src/views/security/components/FirewallExportDialog.vue',
    'src/views/security/components/FirewallImportDialog.vue',
    'src/views/security/components/FirewallScanPanel.vue',
    'src/views/security/components/FirewallSyncPanel.vue',
  ]) {
    const source = read(path)
    assert.match(source, /<UiModal[^>]*:busy=/, `${path} needs busy close protection`)
    assert.match(source, /<template #footer>/, `${path} needs a footer action row`)
    assert.doesNotMatch(source, /:footer="false"/, `${path} must not hide the footer`)
    assert.doesNotMatch(source, /:mask-closable=/, `${path} must use busy instead of mask props`)
  }
  const backendDialog = read('src/views/security/components/FirewallBackendDialog.vue')
  assert.match(backendDialog, /:busy="busy"/)
  assert.match(backendDialog, /@busy="switchBusy = \$event"/)
  assert.match(backendDialog, /@busy="takeoverBusy = \$event"/)
  assert.match(backendDialog, /<UiModal[\s\S]*:busy="busy"/)
  assert.match(read('src/views/security/components/FirewallBackendSwitchTab.vue'), /emit\('busy', true\)/)
  assert.match(read('src/views/security/components/FirewallTakeoverPanel.vue'), /emit\('busy', previewing \|\| applying\)/)

  const exportDialog = read('src/views/security/components/FirewallExportDialog.vue')
  assert.doesNotMatch(exportDialog, /<label[^>]*>\s*<UiCheckbox/)
})

test('firewall disabled reasons are visible, not title-only', () => {
  const toolbar = read('src/views/security/components/FirewallToolbar.vue')
  for (const reason of ['addReason', 'importReason', 'exportReason', 'scanReason', 'syncReason']) {
    assert.match(toolbar, new RegExp(`<span v-if="[^"]*${reason}[^"]*" class="hint" role="status">\\{\\{ ${reason} \\}\\}</span>`))
  }
  assert.match(read('src/views/security/components/FirewallManagedRules.vue'), /v-if="!canWrite && writeReason" class="hint warn" role="status"/)
  const forwards = read('src/views/security/components/FirewallManagedForwards.vue')
  assert.match(forwards, /v-if="!canAdd && addReason" class="hint" role="status"/)
  assert.match(forwards, /v-if="!record\.canDelete" class="cell-sub warn">无法从后端注释解析出 16 hex 规则 ID/)
  assert.match(read('src/views/security/components/FirewallPersistencePanel.vue'), /v-if="!canPersist && reason" class="hint" role="status"/)
  assert.match(read('src/views/security/components/FirewallBackendSwitchTab.vue'), /v-if="!view\.canSwitch && view\.reason" class="hint" role="status"/)
  assert.match(read('src/views/security/components/FirewallTakeoverPanel.vue'), /v-if="blocked" class="hint" role="status"/)
  assert.match(read('src/views/security/components/FirewallStatusBar.vue'), /v-if="!canSwitch && switchReason" class="hint" role="status"/)
  assert.match(read('src/views/security/components/FirewallImportDialog.vue'), /v-if="blocked" class="hint" role="status"/)
})

test('validation rules mirror the pure firewall model', async () => {
  const model = await loadTs('src/views/security/firewall-write.ts')
  const draft = {
    backend: 'iptables', family: 'ipv4', direction: 'in', action: 'allow',
    protocol: 'tcp', ports: '80', sources: '', note: '',
  }
  const rules = model.ruleFormRules(draft)
  assert.equal(check((cb) => rules.ports[0].validator('80', cb)), undefined)
  assert.match(check((cb) => rules.ports[0].validator('70000', cb)), /不合法/)
  assert.match(check((cb) => rules.sources[0].validator('any', cb)), /any/)
  draft.family = 'ipv4'
  assert.match(check((cb) => rules.sources[0].validator('2001:db8::/32', cb)), /不匹配/)
  assert.match(check((cb) => rules.note[0].validator('saopanel: abc', cb)), /saopanel:/)
  draft.protocol = 'icmp'
  assert.match(check((cb) => rules.ports[0].validator('80', cb)), /不接受端口/)

  const forward = {
    backend: 'nftables', family: 'ipv4', protocol: 'tcp', public_port: '8080',
    destination_ip: '10.0.0.5', destination_port: '80', forward_rule: true, note: '',
  }
  const forwardRules = model.forwardFormRules(forward)
  assert.equal(check((cb) => forwardRules.destination_ip[0].validator('10.0.0.5', cb)), undefined)
  assert.match(check((cb) => forwardRules.destination_ip[0].validator('2001:db8::1', cb)), /地址族/)
  assert.match(check((cb) => forwardRules.destination_ip[0].validator('10.0.0.0/8', cb)), /CIDR/)
  assert.match(check((cb) => forwardRules.public_port[0].validator('70000', cb)), /1–65535/)
  assert.match(check((cb) => forwardRules.destination_port[0].validator('0', cb)), /1–65535/)
})

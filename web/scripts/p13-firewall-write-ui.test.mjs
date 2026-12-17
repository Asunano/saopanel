// Source contracts and pure-model tests for the P13-2 firewall write UI.
//
// The backend contract is fixed: one marker per POST, DELETE takes the group id
// in the path and the same id in ?confirm=, capability gating is a separate
// read endpoint, and a persist response with saved=false is a failure. These
// tests keep the page from fabricating any of those facts.

import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import test from 'node:test'
import { fileURLToPath } from 'node:url'
import ts from 'typescript'

const root = join(dirname(fileURLToPath(import.meta.url)), '..')
const read = (path) => readFileSync(join(root, path), 'utf8')

test('the API client uses the P13-2 paths, bodies and typed confirm query', () => {
  const api = read('src/api/security.ts')
  assert.match(api, /getFirewallCapabilities\(\): Promise<FirewallCapabilities>/)
  assert.match(api, /'\/api\/v1\/firewall\/capabilities'/)
  assert.match(api, /addFirewallRule\(\n\s*input: FirewallRuleWriteInput,/)
  assert.match(api, /'\/api\/v1\/firewall\/rules',\n\s*\{ method: 'POST', body: JSON\.stringify\(input\) \}/)
  assert.match(api, /deleteFirewallRule\(\n\s*id: string,\n\s*confirm: string,/)
  assert.match(api, /\?confirm=\$\{encodeURIComponent\(confirm\)\}/)
  assert.match(api, /'\/api\/v1\/firewall\/forwards'/)
  assert.match(api, /deleteFirewallForward\(\n\s*id: string,\n\s*confirm: string,/)
  assert.match(api, /'\/api\/v1\/firewall\/persist'/)
  assert.match(api, /body: JSON\.stringify\(\{ backend \}\)/)
  // The browser never mints or sends an approval token; the BFF does.
  assert.doesNotMatch(api, /X-Approval-Token/)
})

test('the page mounts the write components and not the old ufw form', () => {
  const index = read('src/views/security/index.vue')
  const page = read('src/views/security/components/SecurityFirewall.vue')
  assert.doesNotMatch(index, /<SecurityFirewallRules/)
  for (const component of [
    'FirewallManagedRules',
    'FirewallManagedForwards',
    'FirewallRuleDialog',
    'FirewallForwardDialog',
    'UiTypedConfirm',
  ]) {
    assert.ok(page.includes(`<${component}`) || page.includes(component), `${component} is not mounted`)
  }
  assert.match(page, /useFirewallWrites/)
  assert.match(page, /canAddRule/)
  assert.match(page, /capError/)
})

test('the toolbar is mounted and delegates to the P13-3/P13-4 operations layer', () => {
  const page = read('src/views/security/components/SecurityFirewall.vue')
  const ops = read('src/views/security/components/FirewallOperations.vue')
  const toolbar = read('src/views/security/components/FirewallToolbar.vue')
  assert.match(page, /<FirewallOperations/)
  assert.match(ops, /<FirewallToolbar/)
  for (const label of ['导入', '导出', '端口扫描', '同步规则']) {
    assert.match(toolbar, new RegExp(`>\\s*${label}\\s*<`), `toolbar button ${label} is missing`)
  }
  assert.match(toolbar, /:disabled="!!importReason"/)
  assert.match(toolbar, /:disabled="!!exportReason"/)
  assert.match(toolbar, /:disabled="!!scanReason"/)
  assert.match(toolbar, /:disabled="!!syncReason"/)
  assert.match(ops, /useFirewallOps/)
  assert.match(ops, /:can-switch="switchView\.canSwitch"/)
  assert.match(page, /:cap-error="capError"/)
})

test('the add dialog has every required field, expansion preview and cap', () => {
  const dialog = read('src/views/security/components/FirewallRuleDialog.vue')
  for (const field of ['协议', '端口', '来源', '策略', '方向', '地址族', '备注']) {
    assert.ok(dialog.includes(`label="${field}"`), `dialog field ${field} is missing`)
  }
  assert.match(dialog, /<UiForm[^>]*:rules="rules"/)
  assert.match(dialog, /validate\(\)/)
  assert.match(dialog, /UiFormItem[^>]*field="ports"/)
  assert.match(dialog, /previewRuleDraft\(draft/)
  assert.match(dialog, /expansionRows\(draft, preview\.value/)
  assert.match(dialog, /maxExpansion/)
  assert.match(dialog, /preview\.count/)
  assert.match(dialog, /preview\.warnings/)
  assert.match(dialog, /NOTE_MAX/)
  assert.match(dialog, /draft\.ports = ''/)
  assert.match(read('src/views/security/firewall-write.ts'), /UFW 后端不支持出站规则/)
})

test('delete and replace require the group id, not only an approval', () => {
  const page = read('src/views/security/components/SecurityFirewall.vue')
  const dialog = read('src/views/security/components/FirewallRuleDialog.vue')
  assert.match(page, /<UiTypedConfirm/)
  assert.match(page, /:expected="deleteTarget\?\.id \|\| ''"/)
  assert.match(page, /@confirm="confirmDeleteRule"/)
  assert.match(page, /:expected="deleteForwardTarget\?\.id \|\| ''"/)
  assert.match(dialog, /deleteFirewallRule\(props\.editing\.id, typed\.value\.trim\(\)\)/)
  assert.match(dialog, /旧规则已删除，新规则未写入/)
  assert.match(dialog, /oldDeleted/)
})

test('persistence and Docker/outbound/deny warnings are never softened', () => {
  const writes = read('src/views/security/useFirewallWrites.ts')
  const dialog = read('src/views/security/components/FirewallRuleDialog.vue')
  const model = read('src/views/security/firewall-write.ts')
  assert.match(writes, /result\.persist\.saved/)
  assert.match(writes, /规则已生效，但未持久化/)
  assert.match(writes, /deleteNotice\(result\)/)
  assert.match(writes, /notes\.push\(`未持久化/)
  assert.match(model, /规则可能无法限制 Docker 流量/)
  assert.match(model, /出站规则可能切断面板、SSH、DNS/)
  assert.match(model, /拒绝规则会阻断匹配流量/)
  // Success is reported only after the API call returns.
  assert.ok(
    dialog.indexOf('await addFirewallRule') < dialog.indexOf('toast.success'),
    'success toast must follow the write call',
  )
})

async function loadModel() {
  const source = read('src/views/security/firewall-write.ts')
  const { outputText } = ts.transpileModule(source, {
    compilerOptions: { module: ts.ModuleKind.ESNext, target: ts.ScriptTarget.ES2020 },
  })
  assert.doesNotMatch(outputText, /^\s*import\s/m, 'firewall-write must stay runtime-import free')
  return import(`data:text/javascript;base64,${Buffer.from(outputText).toString('base64')}`)
}

const draft = (over = {}) => ({
  backend: 'iptables',
  family: 'ipv4',
  direction: 'in',
  action: 'allow',
  protocol: 'tcp',
  ports: '80',
  sources: '',
  note: '',
  ...over,
})

test('port parsing accepts lists and ranges but rejects bad tokens', async () => {
  const model = await loadModel()
  assert.deepEqual(model.parsePorts('80,443,8000-8010').items, ['80', '443', '8000-8010'])
  assert.deepEqual(model.parsePorts('80, 80').items, ['80'])
  assert.match(model.parsePorts('80,70000').error, /不合法/)
  assert.match(model.parsePorts('90-80').error, /不合法/)
  assert.match(model.parsePorts('').error, /至少需要一个端口/)
  assert.equal(model.previewRuleDraft(draft({ protocol: 'icmp', ports: '' })).valid, true)
  assert.equal(model.previewRuleDraft(draft({ protocol: 'icmp', ports: '80' })).valid, false)
})

test('expansion is ports x sources x families and respects the cap', async () => {
  const model = await loadModel()
  const base = draft({
    family: 'both',
    ports: '80,443',
    sources: '10.0.0.0/8\n192.168.0.0/16',
  })
  const preview = model.previewRuleDraft(base)
  assert.equal(preview.valid, true)
  // Two IPv4 sources cannot expand an IPv6 rule: explicit sources are
  // filtered per family, exactly like the backend.
  assert.equal(preview.count, 4)
  assert.equal(preview.families.length, 2)
  assert.equal(model.expansionRows(base, preview).length, 4)
  const mixed = model.previewRuleDraft(
    draft({ family: 'both', ports: '80', sources: '10.0.0.0/8\n2001:db8::/32' }),
  )
  assert.equal(mixed.count, 2)
  const over = model.previewRuleDraft(base, { maxExpansion: 3 })
  assert.equal(over.valid, false)
  assert.match(over.error, /超过后端上限 3/)
})

test('sources are family-checked and UFW outbound is blocked before the API', async () => {
  const model = await loadModel()
  assert.equal(model.previewRuleDraft(draft({ family: 'ipv4', sources: '2001:db8::/32' })).valid, false)
  assert.equal(model.previewRuleDraft(draft({ family: 'ipv6', sources: '10.0.0.0/8' })).valid, false)
  assert.equal(model.previewRuleDraft(draft({ family: 'ipv6', sources: '2001:db8::/32' })).valid, true)
  assert.equal(model.previewRuleDraft(draft({ backend: 'ip6tables', family: 'both' })).valid, false)
  assert.match(model.previewRuleDraft(draft({ backend: 'ip6tables', family: 'both' })).error, /只接受 family=ipv6/)
  const ufwOut = model.previewRuleDraft(draft({ backend: 'ufw', direction: 'out' }))
  assert.equal(ufwOut.valid, false)
  assert.match(ufwOut.error, /UFW 后端不支持出站规则/)
})

test('outbound, deny and Docker overlaps all produce visible warnings', async () => {
  const model = await loadModel()
  const out = model.previewRuleDraft(draft({ direction: 'out' }))
  assert.ok(out.warnings.some((warning) => warning.includes('出站规则')))
  const deny = model.previewRuleDraft(draft({ action: 'deny' }))
  assert.ok(deny.warnings.some((warning) => warning.includes('拒绝规则')))
  const docker = model.previewRuleDraft(draft({ ports: '8080' }), {
    dockerPorts: [
      {
        container: 'web',
        host_port: '8080',
        container_port: '80',
        protocol: 'tcp',
        published: true,
        conflict: false,
      },
    ],
  })
  assert.ok(docker.warnings.some((warning) => warning.includes('Docker 容器 web')))
})

test('marker parsing, note stripping and managed groups are deterministic', async () => {
  const model = await loadModel()
  assert.equal(model.markerHex('saopanel:0123456789abcdef web'), '0123456789abcdef')
  assert.equal(model.markerHex('0123456789abcdef'), '0123456789abcdef')
  assert.equal(model.markerHex('saopanel:not-hex'), '')
  assert.equal(model.noteFromComment('saopanel:0123456789abcdef web', '0123456789abcdef'), 'web')

  const rule = (over = {}) => ({
    ref: '1',
    backend: 'iptables',
    family: 'ipv4',
    table: 'filter',
    chain: 'INPUT',
    direction: 'in',
    action: 'allow',
    protocol: 'tcp',
    managed: true,
    marker: '0123456789abcdef',
    comment: 'saopanel:0123456789abcdef web',
    ...over,
  })
  const groups = model.managedRuleGroups([
    rule({ ref: '1', ports: '80', family: 'ipv4' }),
    rule({ ref: '2', ports: '443', family: 'ipv6', backend: 'ip6tables', comment: 'saopanel:0123456789abcdef web' }),
    rule({ ref: '3', managed: false, ports: '22' }),
  ])
  assert.equal(groups.length, 1)
  assert.equal(groups[0].id, '0123456789abcdef')
  assert.equal(groups[0].count, 2)
  assert.deepEqual(groups[0].ports, ['80', '443'])
  assert.equal(groups[0].note, 'web')

  const forwards = model.managedForwards([
    {
      ref: 'f1',
      backend: 'iptables',
      family: 'ipv4',
      table: 'nat',
      chain: 'PREROUTING',
      protocol: 'tcp',
      public_port: '8080',
      destination_ip: '10.0.0.5',
      destination_port: '80',
      comment: 'saopanel:fedcba9876543210 web',
      managed: true,
    },
    {
      ref: 'f2',
      backend: 'iptables',
      family: 'ipv4',
      table: 'nat',
      chain: 'PREROUTING',
      protocol: 'tcp',
      managed: true,
      comment: 'external',
    },
  ])
  assert.equal(forwards[0].id, 'fedcba9876543210')
  assert.equal(forwards[0].canDelete, true)
  assert.equal(forwards[1].canDelete, false)
})

test('note validation matches the backend sanitizer', async () => {
  const model = await loadModel()
  assert.equal(model.noteError('web'), '')
  assert.equal(model.noteError('a'.repeat(200)), '')
  assert.match(model.noteError('a'.repeat(201)), /最多 200 个字符/)
  assert.match(model.noteError('中'.repeat(67)), /最多 200 字节/)
  assert.match(model.noteError('saopanel:0123456789abcdef'), /saopanel:/)
  assert.match(model.noteError('a"b'), /引号/)
  assert.match(model.noteError('a\\b'), /反斜杠/)
  assert.equal(model.previewRuleDraft(draft({ note: 'saopanel:x' })).valid, false)
})

test('forward validation refuses UFW and family mismatches', async () => {
  const model = await loadModel()
  const base = {
    backend: 'iptables',
    family: 'ipv4',
    protocol: 'tcp',
    public_port: '8080',
    destination_ip: '10.0.0.5',
    destination_port: '80',
    forward_rule: true,
    note: '',
  }
  assert.equal(model.previewForwardDraft(base).valid, true)
  assert.equal(model.previewForwardDraft({ ...base, backend: 'ufw' }).valid, false)
  assert.match(model.previewForwardDraft({ ...base, backend: 'ufw' }).error, /UFW 不支持 DNAT/)
  assert.equal(model.previewForwardDraft({ ...base, family: 'ipv6' }).valid, false)
  assert.equal(model.previewForwardDraft({ ...base, backend: 'ip6tables' }).valid, false)
  assert.match(model.previewForwardDraft({ ...base, backend: 'ip6tables' }).error, /只接受 IPv6/)
  assert.equal(model.previewForwardDraft({ ...base, destination_ip: '10.0.0.0/24' }).valid, false)
  assert.match(model.previewForwardDraft({ ...base, destination_ip: '10.0.0.0/24' }).error, /CIDR/)
  const noForward = model.previewForwardDraft({ ...base, forward_rule: false })
  assert.ok(noForward.warnings.some((warning) => warning.includes('FORWARD 接受规则')))
})

function goFields(source, structName) {
  const block = source.match(new RegExp(`type ${structName} struct \\{([\\s\\S]*?)\\n\\}`))
  assert.ok(block, `internal/firewallrules/types.go: missing struct ${structName}`)
  const fields = new Map()
  for (const line of block[1].split('\n')) {
    const tag = line.match(/json:"([^"]+)"/)
    if (!tag) continue
    const parts = tag[1].split(',')
    fields.set(parts[0], { optional: parts.includes('omitempty') })
  }
  return fields
}

function tsFields(source, interfaceName) {
  const block = source.match(new RegExp(`export interface ${interfaceName} \\{([\\s\\S]*?)\\n\\}`))
  assert.ok(block, `src/api/security.ts: missing interface ${interfaceName}`)
  const fields = new Map()
  for (const line of block[1].split('\n')) {
    const match = line.match(/^\s*([a-z_][a-z0-9_]*)(\?)?:/)
    if (match) fields.set(match[1], { optional: Boolean(match[2]) })
  }
  return fields
}

test('the write DTO mirrors internal/firewallrules/types.go field by field', () => {
  const go = read('../internal/firewallrules/types.go')
  const ts = read('src/api/security.ts')
  const requests = [
    ['AddRuleRequest', 'FirewallRuleWriteInput'],
    ['AddForwardRequest', 'FirewallForwardWriteInput'],
  ]
  for (const [structName, interfaceName] of requests) {
    assert.deepEqual(
      [...tsFields(ts, interfaceName).keys()].sort(),
      [...goFields(go, structName).keys()].sort(),
      `${interfaceName} fields must match ${structName}`,
    )
  }
  const responses = [
    ['RuleTarget', 'FirewallExpandedRule'],
    ['PersistResult', 'FirewallPersistOutcome'],
    ['AddRuleResult', 'FirewallRuleWriteResult'],
    ['DeleteResult', 'FirewallRuleDeleteResult'],
    ['AddForwardResult', 'FirewallForwardWriteResult'],
    ['PersistResponse', 'FirewallPersistResult'],
  ]
  for (const [structName, interfaceName] of responses) {
    const goMap = goFields(go, structName)
    const tsMap = tsFields(ts, interfaceName)
    assert.deepEqual([...tsMap.keys()].sort(), [...goMap.keys()].sort())
    for (const [key, field] of goMap) {
      assert.equal(tsMap.get(key).optional, field.optional, `${interfaceName}.${key} optionality`)
    }
  }
  const capabilities = read('src/api/security.ts').match(
    /export interface FirewallCapabilities \{([\s\S]*?)\n\}/,
  )[1]
  for (const key of ['schema_version', 'writes', 'backends', 'families', 'directions', 'actions', 'protocols', 'max_expansion']) {
    assert.ok(capabilities.includes(`${key}:`), `FirewallCapabilities.${key} is missing`)
  }
})

// P13 firewalld/nftables backend UI contracts.
//
// The page must derive every backend option from GET /v1/firewall/capabilities,
// encode only the limitations the P13 slice really has (UFW: no outbound, no
// DNAT; firewalld: no DNAT; nftables: DNAT yes), and never present a management
// backend switch as a system takeover. The pure-model tests execute
// firewall-write.ts / firewall-ops.ts directly so a template string cannot
// satisfy them.

import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import test from 'node:test'
import { fileURLToPath } from 'node:url'
import ts from 'typescript'

const root = join(dirname(fileURLToPath(import.meta.url)), '..')
const read = (path) => readFileSync(join(root, path), 'utf8')

test('the API types and dialogs name firewalld and nftables as real targets', () => {
  const api = read('src/api/security.ts')
  assert.match(api, /'firewalld'[\s\S]*'nftables'[\s\S]*\| string/)
  assert.match(api, /backend: 'iptables' \| 'ip6tables' \| 'nftables' \| string/)
  assert.match(api, /management_modes\?: string\[\]/)
  assert.match(api, /\[feature: string\]: boolean \| undefined/)

  const dialog = read('src/views/security/components/FirewallRuleDialog.vue')
  assert.match(dialog, /ruleBackendSelectOptions\(props\.capabilities\)/)
  assert.match(dialog, /familySelectOptions\(props\.capabilities, draft\.backend\)/)
  assert.match(dialog, /directionSelectOptions\(props\.capabilities, draft\.backend\)/)
  assert.match(dialog, /actionSelectOptions\(props\.capabilities\)/)
  assert.match(dialog, /protocolSelectOptions\(props\.capabilities\)/)
  assert.match(dialog, /addFirewallRule\(ruleRequest\(draft\)\)/)
  assert.match(dialog, /backendView\.warnings/)

  const forward = read('src/views/security/components/FirewallForwardDialog.vue')
  assert.match(forward, /forwardBackendOptions\(props\.capabilities\)/)
  assert.match(forward, /addFirewallForward\(forwardRequest\(draft\)\)/)
  assert.match(forward, /firewalld 与 UFW 不支持 DNAT/)

  // P13 system takeover landed, so the dialog now hosts two separate tabs:
  // the management switch (managementModeNote / host_changed) and the takeover.
  const backendDialog = read('src/views/security/components/FirewallBackendDialog.vue')
  const switchTab = read('src/views/security/components/FirewallBackendSwitchTab.vue')
  assert.match(backendDialog, /title: '管理后端切换'/)
  assert.match(backendDialog, /title: '系统接管'/)
  assert.match(switchTab, /managementModeNote\(mode\.value\)/)
  assert.match(switchTab, /仅切换管理目标；不接管系统防火墙/)
  assert.match(switchTab, /host_changed=false/)
  assert.match(read('src/views/security/firewall-ops.ts'), /'firewalld'[\s\S]*'nftables'/)
})

test('the UI source carries no host firewall command and no takeover claim', () => {
  const files = [
    'src/views/security/firewall-write.ts',
    'src/views/security/firewall-ops.ts',
    'src/views/security/useFirewallWrites.ts',
    'src/views/security/components/FirewallRuleDialog.vue',
    'src/views/security/components/FirewallForwardDialog.vue',
    'src/views/security/components/FirewallBackendDialog.vue',
    'src/views/security/components/SecurityFirewall.vue',
  ]
  const all = files.map(read).join('\n')
  for (const forbidden of [
    'firewall-cmd --add',
    'firewall-cmd --reload',
    'firewall-cmd --permanent',
    'nft add',
    'nft flush',
    'nft delete',
    'iptables -A',
    'iptables -F',
    'iptables -P',
    'ip6tables -A',
    'iptables-restore',
    'ufw reset',
    'ufw reload',
    'ufw default',
  ]) {
    assert.ok(!all.includes(forbidden), `forbidden host write leaked into the UI: ${forbidden}`)
  }
  // The switch dialog may only describe the stored selection.
  assert.doesNotMatch(
    read('src/views/security/components/FirewallBackendDialog.vue'),
    /接管成功|host_changed=true/,
  )
})

async function loadModels() {
  const load = async (path) => {
    const source = read(path)
    const { outputText } = ts.transpileModule(source, {
      compilerOptions: { module: ts.ModuleKind.ESNext, target: ts.ScriptTarget.ES2020 },
    })
    assert.doesNotMatch(outputText, /^\s*import\s/m, `${path} must stay runtime-import free`)
    return import(`data:text/javascript;base64,${Buffer.from(outputText).toString('base64')}`)
  }
  return { model: await load('src/views/security/firewall-write.ts'), ops: await load('src/views/security/firewall-ops.ts') }
}

const capabilities = (over = {}) => ({
  schema_version: 1,
  reads: {
    inventory: true,
    capabilities: true,
    'persist.status': true,
    export: true,
    scan: true,
    sync: true,
    'import.preview': true,
  },
  writes: {
    rules: true,
    forwards: true,
    persist: true,
    enable: true,
    disable: true,
    ping: true,
    import: true,
    'backend.switch': true,
  },
  backends: ['ufw', 'iptables', 'ip6tables', 'firewalld', 'nftables'],
  families: ['ipv4', 'ipv6', 'both'],
  directions: ['in', 'out'],
  actions: ['allow', 'deny'],
  protocols: ['tcp', 'udp', 'icmp', 'all'],
  management_modes: ['auto', 'ufw', 'iptables', 'ip6tables', 'firewalld', 'nftables'],
  configured_mode: 'auto',
  confirms: {
    enable: 'ENABLE FIREWALL',
    disable: 'DISABLE FIREWALL',
    import: 'IMPORT FIREWALL RULES',
  },
  max_expansion: 128,
  import_groups: 256,
  ...over,
})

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

test('per-backend limitations come from the capability probe and the P13 semantics', async () => {
  const { model } = await loadModels()
  const caps = capabilities()

  const ufw = model.backendCapability(caps, 'ufw')
  assert.equal(ufw.advertised, true)
  assert.equal(ufw.outbound, false)
  assert.equal(ufw.forward, false)
  assert.match(ufw.forwardReason, /UFW 不支持 DNAT/)
  assert.ok(ufw.warnings.some((warning) => warning.includes('不支持出站')))

  const firewalld = model.backendCapability(caps, 'firewalld')
  assert.equal(firewalld.outbound, true)
  assert.equal(firewalld.forward, false)
  assert.match(firewalld.forwardReason, /firewalld 不支持 DNAT/)
  assert.ok(firewalld.warnings.some((warning) => warning.includes('专用 policy')))
  assert.ok(firewalld.warnings.some((warning) => warning.includes('DNAT')))

  const nftables = model.backendCapability(caps, 'nftables')
  assert.equal(nftables.outbound, true)
  assert.equal(nftables.forward, true)
  assert.equal(nftables.forwardReason, '')
  assert.ok(nftables.warnings.some((warning) => warning.includes('inet saopanel')))
  assert.ok(nftables.warnings.some((warning) => warning.includes('/etc/nftables.d/')))

  // A backend the probe does not advertise is never offered.
  const narrow = capabilities({ backends: ['ufw', 'iptables'] })
  assert.deepEqual(
    model.ruleBackendOptions(narrow).map((capability) => capability.backend),
    ['ufw', 'iptables'],
  )
  assert.deepEqual(
    model.forwardBackendOptions(narrow).map((capability) => capability.backend),
    ['iptables'],
  )
  assert.match(
    model.backendCapability(narrow, 'nftables').ruleReason,
    /没有声明 nftables/,
  )

  // An open feature key wins over the documented semantics.
  const extended = capabilities({
    writes: { rules: true, forwards: true, persist: true, 'forwards.firewalld': true },
  })
  const allowed = model.backendCapability(extended, 'firewalld')
  assert.equal(allowed.forward, true)
  assert.equal(allowed.forwardReason, '')
  assert.ok(
    model.forwardBackendOptions(extended).some((capability) => capability.backend === 'firewalld'),
  )
  const rulesClosed = capabilities({
    writes: { rules: true, forwards: true, persist: true, 'rules.nftables': false },
  })
  assert.equal(model.backendCapability(rulesClosed, 'nftables').rules, false)
  assert.ok(
    !model.ruleBackendOptions(rulesClosed).some(
      (capability) => capability.backend === 'nftables',
    ),
  )
  const blocked = capabilities({
    writes: { rules: true, forwards: true, persist: true, 'forwards.nftables': false },
  })
  assert.equal(model.backendCapability(blocked, 'nftables').forward, false)
  assert.ok(
    !model.forwardBackendOptions(blocked).some((capability) => capability.backend === 'nftables'),
  )
})

test('capability gating blocks invalid combinations before any request', async () => {
  const { model } = await loadModels()

  assert.match(
    model.previewRuleDraft(draft({ backend: 'nftables' }), {
      capabilities: capabilities({ backends: ['ufw', 'iptables'] }),
    }).error,
    /没有声明 nftables/,
  )
  assert.match(
    model.previewRuleDraft(draft({ direction: 'out' }), {
      capabilities: capabilities({ directions: ['in'] }),
    }).error,
    /没有声明方向 out/,
  )
  assert.match(
    model.previewRuleDraft(draft({ family: 'both' }), {
      capabilities: capabilities({ families: ['ipv4'] }),
    }).error,
    /没有声明地址族 both/,
  )
  assert.match(
    model.previewRuleDraft(draft({ protocol: 'icmp', ports: '' }), {
      capabilities: capabilities({ protocols: ['tcp', 'udp'] }),
    }).error,
    /没有声明协议 icmp/,
  )
  assert.match(
    model.previewRuleDraft(draft({ action: 'deny' }), {
      capabilities: capabilities({ actions: ['allow'] }),
    }).error,
    /没有声明策略 deny/,
  )
  assert.match(
    model.previewRuleDraft(draft(), {
      capabilities: capabilities({ writes: { rules: false, forwards: true, persist: true } }),
    }).error,
    /规则写入/,
  )
  // UFW outbound stays blocked even when the probe still names it.
  assert.match(
    model.previewRuleDraft(draft({ backend: 'ufw', direction: 'out' }), {
      capabilities: capabilities(),
    }).error,
    /UFW 后端不支持出站规则/,
  )
})

test('firewalld and nftables rule payloads keep multiple ports, sources and families', async () => {
  const { model } = await loadModels()
  const caps = capabilities()

  const firewalldDraft = draft({
    backend: 'firewalld',
    family: 'both',
    direction: 'out',
    action: 'deny',
    ports: '80,443,8000-8010',
    sources: '10.0.0.0/8, 2001:db8::/32',
    note: '  edge  ',
  })
  const preview = model.previewRuleDraft(firewalldDraft, { capabilities: caps })
  assert.equal(preview.valid, true)
  assert.equal(preview.count, 6)
  assert.deepEqual(model.ruleRequest(firewalldDraft), {
    backend: 'firewalld',
    family: 'both',
    direction: 'out',
    action: 'deny',
    protocol: 'tcp',
    ports: '80,443,8000-8010',
    sources: ['10.0.0.0/8', '2001:db8::/32'],
    note: 'edge',
  })

  const nftDraft = draft({
    backend: 'nftables',
    family: 'both',
    ports: '8080,8443',
    sources: '192.168.0.0/16\n2001:db8:1::/48',
  })
  const nftPreview = model.previewRuleDraft(nftDraft, { capabilities: caps })
  assert.equal(nftPreview.valid, true)
  assert.equal(nftPreview.count, 4)
  assert.equal(nftPreview.families.length, 2)
  assert.deepEqual(model.ruleRequest(nftDraft), {
    backend: 'nftables',
    family: 'both',
    direction: 'in',
    action: 'allow',
    protocol: 'tcp',
    ports: '8080,8443',
    sources: ['192.168.0.0/16', '2001:db8:1::/48'],
    note: '',
  })

  // ICMP clears ports for both native backends.
  assert.equal(
    model.ruleRequest(draft({ backend: 'nftables', protocol: 'icmp', ports: '80' })).ports,
    '',
  )

  const rows = model.expansionRows(nftDraft, nftPreview)
  assert.equal(rows.length, 4)
  assert.ok(rows.some((row) => row.includes('ipv6')))
})

test('DNAT supports nftables and rejects firewalld and UFW', async () => {
  const { model } = await loadModels()
  const base = {
    backend: 'nftables',
    family: 'ipv4',
    protocol: 'tcp',
    public_port: '8080',
    destination_ip: '10.0.0.5',
    destination_port: '80',
    forward_rule: true,
    note: '',
  }
  const preview = model.previewForwardDraft(base, { capabilities: capabilities() })
  assert.equal(preview.valid, true)
  assert.ok(preview.warnings.some((warning) => warning.includes('inet saopanel')))
  assert.ok(preview.warnings.some((warning) => warning.includes('5.2')))
  assert.deepEqual(model.forwardRequest(base), {
    backend: 'nftables',
    family: 'ipv4',
    protocol: 'tcp',
    public_port: 8080,
    destination_ip: '10.0.0.5',
    destination_port: 80,
    forward_rule: true,
    note: '',
  })
  assert.equal(model.previewForwardDraft({ ...base, family: 'ipv6' }).valid, false)

  const nft6 = { ...base, family: 'ipv6', destination_ip: '2001:db8::10' }
  assert.equal(model.previewForwardDraft(nft6, { capabilities: capabilities() }).valid, true)

  assert.deepEqual(model.forwardFamilies('iptables'), ['ipv4'])
  assert.deepEqual(model.forwardFamilies('ip6tables'), ['ipv6'])
  assert.deepEqual(model.forwardFamilies('nftables'), ['ipv4', 'ipv6'])
  assert.deepEqual(model.forwardFamilies('firewalld'), [])
  assert.deepEqual(model.forwardFamilies('ufw'), [])

  for (const backend of ['firewalld', 'ufw']) {
    const blocked = model.previewForwardDraft({ ...base, backend }, { capabilities: capabilities() })
    assert.equal(blocked.valid, false)
    assert.match(blocked.error, new RegExp(`${backend} 不支持 DNAT`, 'i'))
  }

  // The probe still gates: no nftables in backends, or forwards disabled.
  assert.match(
    model.previewForwardDraft(base, {
      capabilities: capabilities({ backends: ['iptables'] }),
    }).error,
    /没有声明 nftables/,
  )
  assert.match(
    model.previewForwardDraft(base, {
      capabilities: capabilities({ writes: { rules: true, forwards: false, persist: true } }),
    }).error,
    /DNAT/,
  )
  // firewalld never appears in the forwarded list by default.
  assert.ok(
    !model.forwardBackendOptions(capabilities()).some(
      (capability) => capability.backend === 'firewalld',
    ),
  )
})

test('management-backend options include firewalld and nftables without a takeover', async () => {
  const { ops } = await loadModels()
  const inventory = {
    schema_version: 1,
    generated_at: '2026-12-13T09:00:00Z',
    available: true,
    mode: 'auto',
    configured_mode: 'auto',
    conflict: false,
    conflicts: [],
    backends: [],
    defaults: [],
    rules: [],
    forwards: [],
    docker_ports: [],
    warnings: [],
  }
  const view = ops.firewallSwitchView(capabilities(), '', inventory)
  assert.equal(view.canSwitch, true)
  assert.deepEqual(view.modes, [
    'auto',
    'ufw',
    'iptables',
    'ip6tables',
    'firewalld',
    'nftables',
  ])
  assert.match(view.note, /仅切换管理目标/)
  assert.match(view.note, /不会停用或启用/)
  assert.match(view.note, /系统接管切换不在本阶段/)
  assert.equal(ops.managementModeLabel('firewalld'), 'firewalld')
  assert.equal(ops.managementModeLabel('nftables'), 'nftables')
  assert.match(ops.managementModeNote('firewalld'), /不会启动或 reload firewalld/)
  assert.match(ops.managementModeNote('nftables'), /不会加载 nft 规则集/)
  assert.equal(ops.managementModeNote('iptables'), '')

  // Unknown modes the probe might add later are not offered.
  const narrow = capabilities({ management_modes: ['auto', 'ufw', 'pf'] })
  assert.deepEqual(ops.firewallSwitchView(narrow, '', inventory).modes, ['auto', 'ufw'])

  const kept = ops.switchOutcome({ mode: 'nftables', host_changed: false, warnings: [] })
  assert.equal(kept.tone, 'success')
  assert.match(kept.text, /主机防火墙未变更/)
  const claimed = ops.switchOutcome({ mode: 'firewalld', host_changed: true, warnings: [] })
  assert.equal(claimed.tone, 'warning')
  assert.match(claimed.text, /人工核对/)
})

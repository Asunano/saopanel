// P13-3/P13-4 firewall operations UI contracts.
//
// The backend routes are fixed, the Go DTOs are the wire truth, and an
// unavailable capability must disable a control with a reason. The pure model
// tests execute firewall-ops.ts directly so they cannot be satisfied by a
// string that merely looks right in a template.

import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import test from 'node:test'
import { fileURLToPath } from 'node:url'
import ts from 'typescript'

const root = join(dirname(fileURLToPath(import.meta.url)), '..')
const read = (path) => readFileSync(join(root, path), 'utf8')

test('the API client uses every P13-3/P13-4 path, body and read method', () => {
  const api = read('src/api/security.ts')
  assert.match(api, /export async function enableFirewall\(\n\s*input: FirewallToggleInput,/)
  assert.match(api, /'\/api\/v1\/firewall\/enable',\n\s*\{ method: 'POST', body: JSON\.stringify\(input\) \}/)
  assert.match(api, /export async function disableFirewall\(\n\s*input: FirewallToggleInput,/)
  assert.match(api, /'\/api\/v1\/firewall\/disable'/)
  assert.match(api, /export async function setFirewallPing\(input: FirewallPingInput\): Promise<FirewallPingResult>/)
  assert.match(api, /'\/api\/v1\/firewall\/ping'/)
  assert.match(api, /export async function getFirewallPersistStatus\(\): Promise<FirewallPersistStatusResponse>/)
  assert.match(api, /v1<FirewallPersistStatusResponse>\('\/api\/v1\/firewall\/persist'\)/)
  assert.match(api, /scanFirewallPorts\(\): Promise<FirewallPortScan>/)
  assert.match(api, /'\/api\/v1\/firewall\/scan', \{ method: 'POST' \}/)
  assert.match(api, /syncFirewall\(\): Promise<FirewallSyncReport>/)
  assert.match(api, /'\/api\/v1\/firewall\/sync', \{ method: 'POST' \}/)
  assert.match(api, /getFirewallExport\(includeAll = false\): Promise<FirewallExportDoc>/)
  assert.match(api, /const query = includeAll \? 'true' : 'false'/)
  assert.match(api, /`\/api\/v1\/firewall\/export\?include_all=\$\{query\}`/)
  assert.match(api, /previewFirewallImport\(\n\s*input: FirewallImportRequest,/)
  assert.match(api, /'\/api\/v1\/firewall\/import\/preview'/)
  assert.match(api, /importFirewallRules\(\n\s*input: FirewallImportRequest,/)
  assert.match(api, /'\/api\/v1\/firewall\/import',\n\s*\{ method: 'POST', body: JSON\.stringify\(input\) \}/)
  assert.match(api, /switchFirewallBackend\(mode: string\): Promise<FirewallBackendSwitchResult>/)
  assert.match(api, /'\/api\/v1\/firewall\/backend\/switch'/)
  assert.match(api, /body: JSON\.stringify\(\{ mode \}\)/)
  assert.doesNotMatch(api, /X-Approval-Token/)
})

function goFields(source, structName) {
  const block = source.match(new RegExp(`type ${structName} struct \\{([\\s\\S]*?)\\n\\}`))
  assert.ok(block, `Go DTO is missing struct ${structName}`)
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

test('the P13-3/P13-4 TypeScript DTO mirrors the Go structs field by field', () => {
  const go =
    read('../internal/firewallrules/ops_types.go') +
    read('../internal/firewallinventory/types.go') +
    read('../internal/firewallinventory/export.go') +
    read('../internal/firewallinventory/scan.go') +
    read('../internal/firewallinventory/sync.go')
  const ts = read('src/api/security.ts')
  const pairs = [
    ['ToggleRequest', 'FirewallToggleInput'],
    ['Rollback', 'FirewallRollback'],
    ['ToggleResult', 'FirewallToggleResult'],
    ['PingRequest', 'FirewallPingInput'],
    ['PingFamily', 'FirewallPingFamily'],
    ['SysctlPersist', 'FirewallSysctlPersist'],
    ['PingResult', 'FirewallPingResult'],
    ['BackendSwitchResult', 'FirewallBackendSwitchResult'],
    ['PersistStatusResponse', 'FirewallPersistStatusResponse'],
    ['PersistStatus', 'FirewallPersistStatusRecord'],
    ['PersistBackend', 'FirewallPersistBackend'],
    ['ExportDoc', 'FirewallExportDoc'],
    ['ExportRule', 'FirewallExportRule'],
    ['ExportForward', 'FirewallExportForward'],
    ['ExportSettings', 'FirewallExportSettings'],
    ['ImportRule', 'FirewallImportRule'],
    ['ImportForward', 'FirewallImportForward'],
    ['ImportSettings', 'FirewallImportSettings'],
    ['ImportRequest', 'FirewallImportRequest'],
    ['ImportGroupPreview', 'FirewallImportGroupPreview'],
    ['ImportSkip', 'FirewallImportSkip'],
    ['ImportSummary', 'FirewallImportSummary'],
    ['ImportPreviewResult', 'FirewallImportPreviewResult'],
    ['ImportResult', 'FirewallImportResult'],
    ['PortScan', 'FirewallPortScan'],
    ['PortListener', 'FirewallPortListener'],
    ['PortRuleMatch', 'FirewallPortRuleMatch'],
    ['SyncReport', 'FirewallSyncReport'],
    ['ManagedMarker', 'FirewallSyncManagedMarker'],
    ['SyncIssue', 'FirewallSyncIssue'],
  ]
  for (const [structName, interfaceName] of pairs) {
    const goMap = goFields(go, structName)
    const tsMap = tsFields(ts, interfaceName)
    assert.ok(goMap.size > 0, `${structName} must have at least one json field`)
    assert.deepEqual([...tsMap.keys()].sort(), [...goMap.keys()].sort(), `${interfaceName} fields`)
    for (const [key, field] of goMap) {
      assert.equal(
        tsMap.get(key).optional,
        field.optional,
        `${interfaceName}.${key} optionality must match omitempty`,
      )
    }
  }
})

test('the page mounts the operations layer and keeps P13-1/P13-2 mounted', () => {
  const index = read('src/views/security/index.vue')
  const page = read('src/views/security/components/SecurityFirewall.vue')
  const ops = read('src/views/security/components/FirewallOperations.vue')
  assert.match(index, /<SecurityFirewall \/>/)
  assert.doesNotMatch(index, /<SecurityFirewallRules/)
  assert.match(page, /<FirewallOperations/)
  for (const name of [
    'FirewallStatusBar',
    'FirewallToolbar',
    'FirewallPersistencePanel',
    'FirewallToggleDialog',
    'FirewallBackendDialog',
    'FirewallScanPanel',
    'FirewallSyncPanel',
    'FirewallExportDialog',
    'FirewallImportDialog',
  ]) {
    assert.ok(ops.includes(`<${name}`), `${name} is not mounted by the operations layer`)
  }
  for (const name of ['FirewallManagedRules', 'FirewallManagedForwards', 'FirewallRuleDialog']) {
    assert.ok(page.includes(`<${name}`), `${name} must stay mounted`)
  }
  assert.match(page, /<FirewallBackendCards :backends="inventory\.backends" \/>/)
  assert.match(page, /<FirewallDefaults :defaults="inventory\.defaults" \/>/)
  assert.match(page, /<FirewallRulesTable :rules="inventory\.rules" \/>/)
  assert.match(page, /<FirewallForwards :forwards="inventory\.forwards" \/>/)
  assert.match(page, /<FirewallDockerPorts :ports="inventory\.docker_ports" \/>/)
})

test('the switch, ping, persistence, scan, export, import and sync controls are real', () => {
  const status = read('src/views/security/components/FirewallStatusBar.vue')
  const toggle = read('src/views/security/components/FirewallToggleDialog.vue')
  const persist = read('src/views/security/components/FirewallPersistencePanel.vue')
  const backend = read('src/views/security/components/FirewallBackendDialog.vue')
  const switchTab = read('src/views/security/components/FirewallBackendSwitchTab.vue')
  const scan = read('src/views/security/components/FirewallScanPanel.vue')
  const exportDialog = read('src/views/security/components/FirewallExportDialog.vue')
  const importDialog = read('src/views/security/components/FirewallImportDialog.vue')
  const importPreview = read('src/views/security/components/FirewallImportPreview.vue')
  const sync = read('src/views/security/components/FirewallSyncPanel.vue')

  assert.match(status, /启用防火墙/)
  assert.match(status, /停用防火墙/)
  assert.match(status, /aria-label="允许 ping"/)
  assert.match(status, /@change="onPing"/)
  assert.match(status, /切换管理后端/)
  assert.match(toggle, /:expected="state\.expected"/)
  assert.match(toggle, /SSH 与面板端口 guard/)
  assert.match(toggle, /guard_ports=\[面板端口, 22\]/)

  assert.match(persist, /立即保存/)
  assert.match(persist, /last_save/)
  assert.match(persist, /persistBackendView/)
  assert.match(persist, /saved=false/)
  assert.match(persist, /刷新状态/)

  // P13: the dialog hosts two separate operations behind one entry.
  assert.match(backend, /title: '管理后端切换'/)
  assert.match(backend, /title: '系统接管'/)
  assert.match(backend, /<FirewallTakeoverPanel/)
  assert.match(switchTab, /switchFirewallBackend/)
  assert.match(switchTab, /不接管系统防火墙/)
  assert.match(switchTab, /host_changed=false/)
  assert.match(switchTab, /不会执行任何启用\/停用/)
  assert.match(read('src/views/security/firewall-ops.ts'), /系统接管切换不在本阶段/)

  assert.match(scan, /ss -lntup/)
  assert.match(scan, /listenerFamilyLabel/)
  assert.match(scan, /listenerRuleText/)
  assert.match(scan, /Docker 发布端口可能绕过 INPUT 规则/)
  assert.match(scan, /IPv6/)

  assert.match(exportDialog, /getFirewallExport/)
  assert.match(exportDialog, /new Blob/)
  assert.match(exportDialog, /exportFileName/)
  assert.match(exportDialog, /includeAll/)
  assert.match(exportDialog, /DNAT/) 
  assert.match(importDialog, /type="file"/)
  assert.match(importDialog, /previewFirewallImport/)
  assert.match(importDialog, /importFirewallRules/)
  assert.match(importDialog, /importPayload\(doc\.value, confirm, false, adoptUnmanaged\.value\)/)
  assert.match(importDialog, /adopt_unmanaged/)
  assert.match(importDialog, /FirewallImportPreview/)
  assert.match(importPreview, /skipped/)
  assert.match(importPreview, /可接管/)
  assert.match(importPreview, /DNAT 端口转发/)
  assert.match(importDialog, /IMPORT_MAX_BYTES/)
  assert.match(read('src/views/security/useFirewallOps.ts'), /syncFirewall\(\)/)
  assert.match(sync, /只读对账/)
  assert.match(sync, /syncIssueLabel/)
})

test('missing capabilities disable rather than invent a success', () => {
  const ops = read('src/views/security/useFirewallOps.ts')
  const model = read('src/views/security/firewall-ops.ts')
  assert.match(ops, /gatedReason\(/)
  assert.match(ops, /readCapability\(capacities\.value, 'scan'\)/)
  assert.match(ops, /readCapability\(capacities\.value, 'sync'\)/)
  assert.match(ops, /readCapability\(capacities\.value, 'export'\)/)
  assert.match(ops, /readCapability\(capacities\.value, 'persist\.status'\)/)
  assert.match(ops, /capacities\.value\.writes\.import/)
  assert.match(ops, /capacities\.value\.confirms\?\.import/)
  assert.match(ops, /if \(toggleState\.value\.reason\) return/)
  assert.match(model, /后端能力没有公布 typed confirm 短语/)
  assert.match(model, /主机没有安装 UFW/)
  assert.match(model, /iptables\/ip6tables 的启用会返回 422/)
  assert.match(model, /导出快照没有可读的 IPv4 ICMP 设置/)
})

test('the UI never writes firewalld/nftables, flushes, or fabricates system takeover', () => {
  const files = [
    'src/views/security/firewall-ops.ts',
    'src/views/security/useFirewallOps.ts',
    'src/views/security/components/FirewallOperations.vue',
    'src/views/security/components/FirewallStatusBar.vue',
    'src/views/security/components/FirewallToggleDialog.vue',
    'src/views/security/components/FirewallPersistencePanel.vue',
    'src/views/security/components/FirewallBackendDialog.vue',
    'src/views/security/components/FirewallBackendSwitchTab.vue',
    'src/views/security/components/FirewallTakeoverPanel.vue',
    'src/views/security/components/FirewallTakeoverPreviewView.vue',
    'src/views/security/components/FirewallTakeoverResultView.vue',
    'src/views/security/components/FirewallImportPreview.vue',
    'src/views/security/firewall-takeover.ts',
    'src/views/security/components/FirewallScanPanel.vue',
    'src/views/security/components/FirewallExportDialog.vue',
    'src/views/security/components/FirewallImportDialog.vue',
    'src/views/security/components/FirewallSyncPanel.vue',
  ]
  const all = files.map(read).join('\n')
  for (const forbidden of [
    'firewall-cmd --add',
    'nft add',
    'nft flush',
    'iptables -A',
    'iptables -F',
    'iptables -P',
    'iptables-restore',
    'ufw reset',
    'ufw reload',
    'ufw default',
    'sysctl --system',
  ]) {
    assert.ok(!all.includes(forbidden), `forbidden host write leaked into the UI: ${forbidden}`)
  }
})

async function loadModel() {
  const source = read('src/views/security/firewall-ops.ts')
  const { outputText } = ts.transpileModule(source, {
    compilerOptions: { module: ts.ModuleKind.ESNext, target: ts.ScriptTarget.ES2020 },
  })
  assert.doesNotMatch(outputText, /^\s*import\s/m, 'firewall-ops must stay runtime-import free')
  return import(`data:text/javascript;base64,${Buffer.from(outputText).toString('base64')}`)
}

const ufwBackend = (over = {}) => ({
  name: 'ufw',
  family: 'ipv4',
  installed: true,
  service_active: false,
  service_enabled: false,
  persistence: 'native',
  runtime_rules: false,
  active: false,
  rule_count: 0,
  ...over,
})
const inventory = (over = {}) => ({
  schema_version: 1,
  generated_at: '2026-12-13T09:00:00Z',
  available: true,
  mode: 'auto',
  configured_mode: 'auto',
  conflict: false,
  conflicts: [],
  backends: [ufwBackend()],
  defaults: [],
  rules: [],
  forwards: [],
  docker_ports: [],
  warnings: [],
  ...over,
})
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
  backends: ['ufw', 'iptables', 'ip6tables'],
  families: ['ipv4', 'ipv6', 'both'],
  directions: ['in', 'out'],
  actions: ['allow', 'deny'],
  protocols: ['tcp', 'udp', 'icmp', 'all'],
  management_modes: ['auto', 'ufw', 'iptables', 'ip6tables'],
  configured_mode: 'auto',
  confirms: {
    enable: 'ENABLE FIREWALL',
    disable: 'DISABLE FIREWALL',
    import: 'IMPORT FIREWALL RULES',
  },
  max_expansion: 128,
  max_import_groups: 256,
  max_import_rules: 1024,
  ...over,
})

test('the UFW switch picks enable or disable from the inventory and capability', async () => {
  const model = await loadModel()
  const off = model.firewallToggleState(inventory(), capabilities(), '')
  assert.equal(off.action, 'enable')
  assert.equal(off.expected, 'ENABLE FIREWALL')
  assert.equal(off.reason, '')
  assert.match(off.guardWarning, /SSH/)
  assert.match(off.guardWarning, /guard_ports/)

  const on = model.firewallToggleState(
    inventory({ backends: [ufwBackend({ active: true })] }),
    capabilities(),
    '',
  )
  assert.equal(on.action, 'disable')
  assert.equal(on.expected, 'DISABLE FIREWALL')

  assert.match(
    model.firewallToggleState(inventory({ backends: [] }), capabilities(), '').reason,
    /没有 UFW 后端/,
  )
  assert.match(
    model.firewallToggleState(inventory(), capabilities({ writes: { rules: true, forwards: true, persist: true } }), '').reason,
    /enable 写操作/,
  )
  assert.match(
    model.firewallToggleState(inventory(), capabilities({ confirms: {} }), '').reason,
    /typed confirm/,
  )
  assert.match(
    model.firewallToggleState(inventory({ available: false }), capabilities(), '').reason,
    /清单探测不可用/,
  )
  assert.match(model.firewallToggleState(inventory(), capabilities(), '能力 404').reason, /能力 404/)
  const other = model.firewallToggleState(
    inventory({ configured_mode: 'iptables' }),
    capabilities(),
    '',
  )
  assert.match(other.guardWarning, /只操作 UFW/)
  assert.match(other.guardWarning, /后端冲突/)
})

test('toggle outcomes never soften a failed enable, disable or unpersisted state', async () => {
  const model = await loadModel()
  const failed = model.toggleOutcome({
    action: 'enable',
    enabled: false,
    changed: false,
    warnings: ['w'],
    rollback: { attempted: true, ok: true, detail: '已停用' },
    snapshot_path: '/state/x.txt',
    guard_ports: [22, 8443],
  })
  assert.equal(failed.tone, 'danger')
  assert.equal(failed.text, '启用未生效')
  assert.ok(failed.notes.some((note) => note.includes('/state/x.txt')))
  assert.ok(failed.notes.some((note) => note.includes('已回滚')))
  const same = model.toggleOutcome({
    action: 'disable',
    enabled: false,
    changed: false,
    warnings: [],
    rollback: { attempted: false, ok: false },
    guard_ports: [],
  })
  assert.equal(same.tone, 'neutral')
  assert.match(same.text, /未变化/)
})

test('ping is gated on a readable export snapshot and reports persistence honestly', async () => {
  const model = await loadModel()
  assert.equal(model.firewallPingView(capabilities(), '', true, false).canToggle, true)
  assert.match(model.firewallPingView(capabilities(), '', true, false).label, /已允许/)
  assert.match(model.firewallPingView(capabilities(), '', null, null).reason, /不能猜测/)
  assert.match(
    model.firewallPingView(capabilities({ writes: { rules: true, forwards: true, persist: true } }), '', true, true).reason,
    /ping 写操作/,
  )
  const result = model.pingOutcome({
    enabled: false,
    ipv4: { path: 'p4', before: '0', after: '1', changed: true },
    ipv6: { path: 'p6', before: '0', after: '1', changed: true },
    persist: { attempted: true, saved: false, detail: '只读文件系统' },
    warnings: ['IPv6 已回滚'],
  })
  assert.equal(result.tone, 'danger')
  assert.ok(result.notes.some((note) => note.includes('未持久化')))
  assert.ok(result.notes.some((note) => note.includes('IPv6 已回滚')))
  assert.match(result.text, /IPv4 0→1/)
})

test('persistence views keep saved=false a danger and surface the last save', async () => {
  const model = await loadModel()
  const empty = model.persistRecordView(undefined)
  assert.equal(empty.tone, 'neutral')
  assert.match(empty.text, /尚无/)
  const failed = model.persistRecordView({
    backend: 'iptables',
    attempted: true,
    saved: false,
    tool: 'iptables-save',
    path: '/etc/iptables/rules.v4',
    at: '2026-12-13T09:00:00Z',
  })
  assert.equal(failed.tone, 'danger')
  assert.match(failed.text, /未持久化/)
  assert.ok(failed.notes.some((note) => note.includes('重启后可能丢失')))
  assert.equal(
    model.persistBackendView({ backend: 'iptables', installed: false, available: false }).tone,
    'neutral',
  )
  assert.equal(
    model.persistBackendView({ backend: 'iptables', installed: true, available: true, tool: 'iptables-save' }).tone,
    'success',
  )
})

test('management-backend switching is management-only and says so', async () => {
  const model = await loadModel()
  const view = model.firewallSwitchView(capabilities(), '', inventory({ configured_mode: 'ufw' }))
  assert.equal(view.canSwitch, true)
  assert.equal(view.configured, 'ufw')
  assert.deepEqual(view.modes, ['auto', 'ufw', 'iptables', 'ip6tables'])
  assert.match(view.note, /不会停用或启用/)
  assert.match(view.note, /系统接管切换不在本阶段/)
  assert.match(
    model.firewallSwitchView(capabilities({ writes: { rules: true, forwards: true, persist: true } }), '', inventory()).reason,
    /backend\.switch|管理后端切换/,
  )
  const result = model.switchOutcome({ mode: 'iptables', host_changed: false, warnings: ['w'] })
  assert.equal(result.tone, 'success')
  assert.match(result.text, /主机防火墙未变更/)
  assert.match(model.switchOutcome({ mode: 'iptables', host_changed: true, warnings: [] }).text, /人工核对/)
})

test('export file name and summary come from the downloaded document', async () => {
  const model = await loadModel()
  const doc = exportDoc()
  assert.equal(model.exportFileName(doc, new Date('2026-01-01T00:00:00Z')), 'saopanel-firewall-20261213-090000.json')
  const summary = model.exportSummary(doc)
  assert.equal(summary.rules, 2)
  assert.equal(summary.managed, 1)
  assert.equal(summary.unmanaged, 1)
  assert.equal(summary.forwards, 1)
  assert.match(summary.ping, /IPv4 允许/)
})

function exportDoc(over = {}) {
  return {
    format: 'saopanel-firewall/v1',
    schema_version: 1,
    backend: 'iptables',
    configured_mode: 'auto',
    exported_at: '2026-12-13T09:00:00Z',
    include_all: false,
    rules: [
      {
        marker: 'saopanel:0123456789abcdef',
        managed: true,
        backend: 'iptables',
        family: 'ipv4',
        table: 'filter',
        chain: 'INPUT',
        direction: 'in',
        action: 'allow',
        protocol: 'tcp',
        ports: '80',
        source: '0.0.0.0/0',
        comment: 'saopanel:0123456789abcdef web',
        note: 'web',
        ref: 'iptables:filter:INPUT:1',
      },
      {
        marker: '',
        managed: false,
        backend: 'iptables',
        family: 'ipv4',
        direction: 'in',
        action: 'allow',
        protocol: 'tcp',
        ports: '22',
        source: '10.0.0.0/8',
        ref: 'iptables:filter:INPUT:2',
      },
    ],
    forwards: [
      {
        marker: 'saopanel:fedcba9876543210',
        managed: true,
        backend: 'iptables',
        family: 'ipv4',
        protocol: 'tcp',
        public_port: '8080',
        destination_ip: '10.0.0.5',
        destination_port: '80',
      },
    ],
    settings: { ping: true, ping_ipv6: false },
    warnings: ['w'],
    ...over,
  }
}

test('import parsing is closed and the payload drops fields the strict decoder rejects', async () => {
  const model = await loadModel()
  const text = JSON.stringify(exportDoc())
  const parsed = model.parseImportDocument(text)
  assert.equal(parsed.error, '')
  assert.equal(parsed.doc.rules.length, 2)

  assert.match(model.parseImportDocument('').error, /为空/)
  assert.match(model.parseImportDocument('not json').error, /合法 JSON/)
  assert.match(model.parseImportDocument('[]').error, /JSON 对象/)
  assert.match(model.parseImportDocument('{"format":"x","rules":[]}').error, /saopanel-firewall\/v1/)
  assert.match(model.parseImportDocument('{"format":"saopanel-firewall/v1"}').error, /rules 数组/)
  assert.match(
    model.parseImportDocument(JSON.stringify(exportDoc()), { maxRules: 1 }).error,
    /超过单次 1 条上限/,
  )
  assert.match(
    model.parseImportDocument(JSON.stringify(exportDoc()), { maxGroups: 0 }).error,
    /超过单次 0 组上限/,
  )
  assert.match(
    model.parseImportDocument(JSON.stringify(exportDoc()), { maxBytes: 10 }).error,
    /导入上限/,
  )

  const payload = model.importPayload(parsed.doc, 'IMPORT FIREWALL RULES')
  assert.equal('schema_version' in payload, false)
  assert.equal('warnings' in payload, false)
  assert.equal(payload.confirm, 'IMPORT FIREWALL RULES')
  assert.equal(payload.rules.length, 2)
  assert.equal(payload.rules[1].managed, false)
  assert.equal(payload.forwards.length, 1)
  assert.deepEqual(payload.settings, { ping: true, ping_ipv6: false })

  const withUnmanaged = model.importPayload(parsed.doc, '', true)
  assert.equal(withUnmanaged.include_unmanaged, true)
  assert.equal('confirm' in withUnmanaged, false)
  const withAll = model.importPayload(exportDoc({ include_all: true }), 'X')
  assert.equal(withAll.include_all, true)
})

test('import preview/apply copy keeps invalid, skipped and unpersisted outcomes visible', async () => {
  const model = await loadModel()
  const preview = {
    valid: false,
    summary: { groups: 2, create: 0, skip_exists: 0, unmanaged: 1, unsupported: 1, invalid: 1 },
    warnings: ['文档包含无法转换的行'],
  }
  assert.match(model.importPreviewBlocked(preview), /无法转换/)
  assert.equal(
    model.importPreviewBlocked({
      valid: false,
      summary: { groups: 0, create: 0, skip_exists: 0, unmanaged: 0, unsupported: 0, invalid: 0 },
      warnings: [],
    }),
    '预览没有可导入的受管规则',
  )
  const failed = model.importApplyOutcome({
    summary: {
      groups: 1,
      create: 1,
      skip_exists: 0,
      unmanaged: 0,
      unsupported: 0,
      invalid: 0,
      created: 1,
      skipped: 0,
      failed: 0,
    },
    persist: { attempted: true, saved: false, detail: '保存失败' },
    warnings: ['导入规则已生效但未持久化'],
  })
  assert.equal(failed.tone, 'danger')
  assert.ok(failed.notes.some((note) => note.includes('未持久化')))
  const nothing = model.importApplyOutcome({
    summary: {
      groups: 0,
      create: 0,
      skip_exists: 0,
      unmanaged: 0,
      unsupported: 0,
      invalid: 0,
      created: 0,
      skipped: 2,
      failed: 0,
    },
    persist: { attempted: false, saved: false },
    warnings: [],
  })
  assert.equal(nothing.tone, 'neutral')
  assert.match(nothing.text, /没有新建规则/)
  assert.equal(model.importOutcomeTone('invalid'), 'danger')
  assert.equal(model.importOutcomeTone('create'), 'success')
  assert.match(model.importGroupLabel({ protocol: 'tcp', ports: '80', direction: 'in', action: 'allow', sources: [] }), /所有来源/)
})

test('port scan and sync summaries derive from the response only', async () => {
  const model = await loadModel()
  const scan = {
    schema_version: 1,
    generated_at: '2026-12-13T09:00:00Z',
    available: true,
    tool: 'ss',
    listeners: [
      { protocol: 'tcp', family: 'ipv4', address: '*', port: 80, rules: [] },
      {
        protocol: 'tcp',
        family: 'ipv6',
        address: '::',
        port: 443,
        docker: true,
        rules: [{ ref: 'iptables:filter:INPUT:1', backend: 'iptables', chain: 'INPUT', direction: 'in', action: 'allow' }],
      },
      { protocol: 'udp', family: 'both', address: '*', port: 53, rules: [] },
    ],
    warnings: [],
  }
  const summary = model.scanSummary(scan)
  assert.deepEqual(summary, {
    total: 3,
    ipv4: 1,
    ipv6: 1,
    both: 1,
    tcp: 2,
    udp: 1,
    docker: 1,
    matched: 1,
  })
  assert.equal(model.listenerEndpoint(scan.listeners[0]), '*:80')
  assert.equal(model.listenerEndpoint(scan.listeners[1]), '[::]:443')
  assert.match(model.listenerRuleText(scan.listeners[1].rules[0]), /iptables\/INPUT/)
  assert.equal(model.scanToolText(scan), 'ss -lntup')

  const report = {
    schema_version: 1,
    generated_at: '2026-12-13T09:00:00Z',
    configured_mode: 'auto',
    markers: [
      { marker: 'saopanel:0123456789abcdef', backends: ['iptables'], count: 2, rule_refs: ['r1', 'r2'] },
    ],
    issues: [
      { code: 'malformed_marker', ref: 'r9', detail: 'bad' },
      { code: 'marker_multi_backend', marker: 'saopanel:aaaabbbbccccdddd', detail: 'multi' },
    ],
    warnings: [],
  }
  assert.deepEqual(model.syncSummary(report), {
    markers: 1,
    rules: 2,
    issues: 2,
    malformed: 1,
    multiBackend: 1,
  })
  assert.match(model.syncIssueLabel('malformed_marker'), /只读/)
  assert.match(model.syncIssueLabel('marker_multi_backend'), /多个逻辑后端/)
})

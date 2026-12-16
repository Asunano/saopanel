// P13 final UI contract: system takeover, rule metadata/status, and the
// adoption/DNAT import path.
//
// Two kinds of test live here. Source tests pin the API routes, the exact
// payload projection and the copy that must stay separated (management switch
// vs. system takeover). Pure-model tests execute firewall-takeover.ts,
// firewall-format.ts and firewall-ops.ts directly, so a string that merely
// looks right in a template cannot satisfy them.

import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import test from 'node:test'
import { fileURLToPath } from 'node:url'
import ts from 'typescript'

const root = join(dirname(fileURLToPath(import.meta.url)), '..')
const read = (path) => readFileSync(join(root, path), 'utf8')

function goFields(source, structName) {
  const block = source.match(new RegExp(`type ${structName} struct \\{([\\s\\S]*?)\\n\\}`))
  assert.ok(block, `missing Go struct ${structName}`)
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

async function loadModule(path) {
  const source = read(path)
  const { outputText } = ts.transpileModule(source, {
    compilerOptions: { module: ts.ModuleKind.ESNext, target: ts.ScriptTarget.ES2020 },
  })
  assert.doesNotMatch(outputText, /^\s*import\s/m, `${path} must stay runtime-import free`)
  return import(`data:text/javascript;base64,${Buffer.from(outputText).toString('base64')}`)
}

const loadTakeover = () => loadModule('src/views/security/firewall-takeover.ts')
const loadFormat = () => loadModule('src/views/security/firewall-format.ts')
const loadOps = () => loadModule('src/views/security/firewall-ops.ts')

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
    'takeover.preview': true,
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
    takeover: true,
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
    takeover: 'TAKE OVER <target>',
  },
  takeover_targets: ['ufw', 'iptables', 'ip6tables', 'firewalld', 'nftables'],
  max_expansion: 128,
  max_import_groups: 256,
  max_import_rules: 1024,
  ...over,
})

const summary = (over = {}) => ({
  groups: 2,
  migrate: 1,
  skip_exists: 1,
  unsupported: 1,
  invalid: 0,
  rules: 3,
  unmanaged: 2,
  forwards_unsupported: 1,
  ...over,
})

function previewFixture(over = {}) {
  return {
    schema_version: 1,
    generated_at: '2026-12-13T09:00:00Z',
    target: 'iptables',
    supported: true,
    valid: true,
    current: {
      mode: 'ufw',
      selected_backend: 'ufw',
      suggested_backend: 'ufw',
      configured_mode: 'auto',
      conflict: false,
      active_backends: ['ufw'],
      conflicts: [],
    },
    source_backends: ['ufw'],
    target_backend: 'iptables',
    target_active: false,
    conflicts: [],
    snapshots: [
      { backend: 'ufw', kind: 'status', bytes: 512, ok: true },
      { backend: 'iptables', kind: 'rules-v4', bytes: 512, ok: true },
    ],
    snapshot_total_bytes: 1024,
    groups: [
      {
        marker: 'saopanel:0123456789abcdef',
        source: 'ufw',
        backend: 'iptables',
        family: 'ipv4',
        direction: 'in',
        action: 'allow',
        protocol: 'tcp',
        ports: '80',
        sources: [],
        count: 2,
        unmanaged: false,
        outcome: 'migrate',
      },
      {
        marker: 'saopanel:fedcba9876543210',
        source: 'ufw',
        backend: 'iptables',
        family: 'ipv6',
        direction: 'in',
        action: 'allow',
        protocol: 'tcp',
        ports: '443',
        sources: [],
        count: 1,
        unmanaged: true,
        outcome: 'unsupported',
        reason: 'Docker 链规则不迁移',
      },
    ],
    forwards: [
      {
        marker: 'saopanel:0011223344556677',
        backend: 'ufw',
        family: 'ipv4',
        public_port: '8080',
        managed: true,
        reason: 'DNAT 转发本版本不迁移',
      },
    ],
    summary: summary(),
    guard: {
      ports: [22, 8443],
      ok: true,
      missing: [],
      source: 'ufw show added',
    },
    persistence: 'save',
    blockers: [],
    warnings: ['预览不写文件'],
    ...over,
  }
}

test('the takeover and adoption DTOs mirror the Go structs field by field', () => {
  const go = read('../internal/firewallrules/takeover_types.go') + read('../internal/firewallrules/ops_types.go')
  const tsSource = read('src/api/security.ts')
  const pairs = [
    ['TakeoverRequest', 'FirewallTakeoverRequest'],
    ['TakeoverCurrent', 'FirewallTakeoverCurrent'],
    ['TakeoverSnapshot', 'FirewallTakeoverSnapshot'],
    ['TakeoverGroup', 'FirewallTakeoverGroup'],
    ['TakeoverForward', 'FirewallTakeoverForward'],
    ['TakeoverSummary', 'FirewallTakeoverSummary'],
    ['TakeoverGuard', 'FirewallTakeoverGuard'],
    ['TakeoverPreviewResult', 'FirewallTakeoverPreview'],
    ['TakeoverStep', 'FirewallTakeoverStep'],
    ['TakeoverRollback', 'FirewallTakeoverRollback'],
    ['TakeoverResult', 'FirewallTakeoverResult'],
    ['AdoptPreview', 'FirewallImportAdoption'],
    ['ImportGroupPreview', 'FirewallImportGroupPreview'],
  ]
  for (const [structName, interfaceName] of pairs) {
    const goMap = goFields(go, structName)
    const tsMap = tsFields(tsSource, interfaceName)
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
  const inventory = read('../internal/firewallinventory/types.go')
  const tsRule = tsFields(tsSource, 'FirewallInventoryRule')
  for (const [key, field] of goFields(inventory, 'Rule')) {
    if (!key.startsWith('created_at') && !key.startsWith('updated_at') && !key.startsWith('status')) {
      continue
    }
    assert.ok(tsRule.has(key), `FirewallInventoryRule.${key} is missing`)
    assert.equal(tsRule.get(key).optional, field.optional, `FirewallInventoryRule.${key}`)
  }
})

test('the API client posts preview and takeover at the BFF paths', () => {
  const api = read('src/api/security.ts')
  assert.match(api, /previewFirewallTakeover\(\n\s*input: FirewallTakeoverRequest,/)
  assert.match(api, /v1<FirewallTakeoverPreview>\(\n\s*'\/api\/v1\/firewall\/takeover\/preview',/)
  assert.match(api, /takeOverFirewall\(\n\s*input: FirewallTakeoverRequest,/)
  assert.match(api, /v1<FirewallTakeoverResult>\(\n\s*'\/api\/v1\/firewall\/takeover',/)
  assert.match(api, /takeover_targets\?: string\[\]/)
  assert.match(api, /'takeover\.preview'\?: boolean/)
  assert.match(api, /takeover\?: boolean/)
  assert.match(api, /takeover\?: string/)
  assert.match(api, /adopt_unmanaged\?: boolean/)
  assert.match(api, /adoptions\?: FirewallImportAdoption\[\]/)
  assert.doesNotMatch(api, /X-Approval-Token/)
})

test('the takeover payloads are the closed body the agent expects', async () => {
  const model = await loadTakeover()
  const caps = capabilities()

  assert.deepEqual(model.takeoverTargets(caps), [
    'ufw',
    'iptables',
    'ip6tables',
    'firewalld',
    'nftables',
  ])
  assert.deepEqual(model.takeoverTargets(capabilities({ takeover_targets: undefined })), [])
  // A published target outside the closed five is never offered.
  assert.deepEqual(model.takeoverTargets(capabilities({ takeover_targets: ['ufw', 'pf'] })), ['ufw'])

  const preview = model.takeoverPreviewPayload('iptables', false)
  assert.deepEqual(preview, { target: 'iptables' })
  assert.equal('confirm' in preview, false, 'preview must not carry a confirm phrase')
  assert.equal('guard_ports' in preview, false, 'guard_ports is BFF-injected, never guessed')
  assert.deepEqual(model.takeoverPreviewPayload('iptables', true), {
    target: 'iptables',
    include_all: true,
  })
  // An unknown target is normalized away, never forwarded as-is.
  assert.deepEqual(model.takeoverPreviewPayload('pf', false), { target: '' })

  assert.deepEqual(model.takeoverApplyPayload(caps, 'iptables', false), {
    target: 'iptables',
    confirm: 'TAKE OVER iptables',
  })
  assert.deepEqual(model.takeoverApplyPayload(caps, 'IP6TABLES', true), {
    target: 'ip6tables',
    confirm: 'TAKE OVER ip6tables',
    include_all: true,
  })
  assert.equal(
    'confirm' in model.takeoverApplyPayload(capabilities({ confirms: {} }), 'ufw', false),
    false,
    'a build without the confirm template must not submit an invented phrase',
  )
})

test('the typed confirm is exact, target-specific and gated by capabilities', async () => {
  const model = await loadTakeover()
  assert.equal(model.takeoverExpectedPhrase(capabilities(), 'iptables'), 'TAKE OVER iptables')
  assert.equal(model.takeoverExpectedPhrase(capabilities(), ''), '')
  assert.equal(model.takeoverExpectedPhrase(capabilities({ confirms: {} }), 'ufw'), '')
  assert.equal(
    model.takeoverExpectedPhrase(capabilities({ confirms: { takeover: 'TAKE OVER ufw' } }), 'ufw'),
    'TAKE OVER ufw',
    'an exact-phrase build is accepted for its own target only',
  )
  assert.equal(
    model.takeoverExpectedPhrase(capabilities({ confirms: { takeover: 'TAKE OVER ufw' } }), 'nftables'),
    '',
  )

  assert.equal(model.takeoverConfirmMatches('TAKE OVER iptables', ' TAKE OVER iptables '), true)
  assert.equal(model.takeoverConfirmMatches('TAKE OVER iptables', 'take over iptables'), false)
  assert.equal(model.takeoverConfirmMatches('TAKE OVER iptables', 'TAKE OVER ufw'), false)
  assert.equal(model.takeoverConfirmMatches('', ''), false)

  const noTarget = model.firewallTakeoverView(capabilities(), '', '')
  assert.equal(noTarget.canPreview, false)
  assert.match(noTarget.previewReason, /先选择接管目标/)
  assert.match(noTarget.destructive, /快照涉及的后端/)

  const ready = model.firewallTakeoverView(capabilities(), '', 'iptables')
  assert.equal(ready.canPreview, true)
  assert.equal(ready.applyReason, '')
  assert.equal(ready.expected, 'TAKE OVER iptables')
  assert.match(ready.limit, /没有守护进程/)

  assert.match(
    model.firewallTakeoverView(
      capabilities({ reads: { 'takeover.preview': false } }),
      '',
      'iptables',
    ).previewReason,
    /takeover\.preview/,
  )
  assert.match(
    model.firewallTakeoverView(capabilities({ writes: { takeover: false } }), '', 'iptables')
      .applyReason,
    /takeover 写操作/,
  )
  assert.match(
    model.firewallTakeoverView(capabilities({ confirms: {} }), '', 'iptables').applyReason,
    /typed confirm 模板/,
  )
  assert.match(
    model.firewallTakeoverView(capabilities({ takeover_targets: undefined }), '', 'iptables')
      .previewReason,
    /takeover_targets/,
  )
  assert.match(model.firewallTakeoverView(capabilities(), '能力 404', 'iptables').previewReason, /能力 404/)
})

test('the preview view reports conflicts, snapshots, guard and unsupported rows', async () => {
  const model = await loadTakeover()
  const empty = model.takeoverPreviewView(null)
  assert.equal(empty.text, '尚未预览')
  assert.equal(empty.canApply, false)

  const view = model.takeoverPreviewView(previewFixture())
  assert.equal(view.tone, 'success')
  assert.equal(view.text, '预览通过')
  assert.equal(view.canApply, true)
  assert.match(view.current, /当前生效 UFW/)
  assert.match(view.current, /活跃后端 UFW/)
  assert.match(view.snapshotTotal, /2 份快照（2 可读）/)
  assert.match(view.snapshotTotal, /1\.0 KiB/)
  assert.match(view.guard, /保留端口 22, 8443 已满足/)
  assert.match(view.guard, /ufw show added/)
  assert.deepEqual(
    view.chips.map((chip) => chip.value),
    [1, 1, 1, 0, 2, 1],
  )
  assert.equal(view.markerGroups, 2)
  assert.equal(view.migrateRules, 3)
  assert.equal(view.unsupportedGroups.length, 1)
  assert.equal(view.forwards.length, 1)

  const blocked = model.takeoverPreviewView(
    previewFixture({ supported: false, valid: false, blockers: ['target_required'] }),
  )
  assert.equal(blocked.tone, 'danger')
  assert.equal(blocked.text, '目标后端不支持接管')
  assert.deepEqual(blocked.blockers, ['需要显式选择接管目标'])
  assert.equal(blocked.canApply, false)

  const guardFailed = model.takeoverPreviewView(
    previewFixture({
      valid: false,
      blockers: ['guard_failed', 'target_unavailable: 主机没有安装 iptables'],
      guard: { ports: [22], ok: false, missing: [22], source: 'iptables-save' },
    }),
  )
  assert.equal(guardFailed.text, '预览未通过，应用会被拒绝')
  assert.match(guardFailed.guard, /缺少放行端口 22/)
  assert.deepEqual(guardFailed.blockers, [
    'SSH/面板 guard 未通过，应用会在写主机前被拒绝',
    '目标后端不可用：主机没有安装 iptables',
  ])

  // A valid preview with nothing to migrate is a warning, not a failure.
  const nothing = model.takeoverPreviewView(
    previewFixture({ summary: summary({ migrate: 0 }), groups: [] }),
  )
  assert.equal(nothing.tone, 'warning')
  assert.match(nothing.text, /没有需要迁移的标记组/)
})

test('apply stays blocked until the exact phrase and a valid preview agree', async () => {
  const model = await loadTakeover()
  const view = model.firewallTakeoverView(capabilities(), '', 'iptables')
  const preview = model.takeoverPreviewView(previewFixture())
  const none = model.takeoverPreviewView(null)

  assert.match(model.takeoverApplyBlocked(view, none, ''), /请先生成预览/)
  assert.match(model.takeoverApplyBlocked(view, preview, ''), /确认短语必须是 TAKE OVER iptables/)
  assert.match(model.takeoverApplyBlocked(view, preview, 'take over iptables'), /确认短语必须是/)
  assert.equal(model.takeoverApplyBlocked(view, preview, 'TAKE OVER iptables'), '')

  const failed = model.takeoverPreviewView(
    previewFixture({ valid: false, blockers: ['guard_failed'] }),
  )
  assert.match(
    model.takeoverApplyBlocked(view, failed, 'TAKE OVER iptables'),
    /预览未通过或目标不支持接管/,
  )
})

test('the apply outcome never softens a partial rollback or unpersisted target', async () => {
  const model = await loadTakeover()
  const ok = model.takeoverOutcome({
    schema_version: 1,
    target: 'iptables',
    previous_mode: 'ufw',
    mode: 'iptables',
    changed: true,
    current: previewFixture().current,
    snapshots: [],
    snapshot_total_bytes: 2048,
    summary: summary(),
    created: ['saopanel:0123456789abcdef', 'saopanel:fedcba9876543210'],
    skipped: 0,
    persist: { attempted: true, saved: true },
    steps: [],
    rollback: { attempted: false, ok: false, partial: false, steps: [] },
    warnings: ['接管完成但 UFW 已停用'],
  })
  assert.equal(ok.tone, 'success')
  assert.match(ok.text, /已切换到 iptables/)
  assert.ok(ok.notes.some((note) => note.includes('新建标记组 2 个')))
  assert.ok(ok.notes.some((note) => note.includes('快照 2.0 KiB')))
  assert.ok(ok.notes.some((note) => note.includes('ufw → iptables')))
  assert.ok(ok.notes.some((note) => note.includes('接管完成但 UFW 已停用')))
  assert.equal('host_changed' in ok, false)

  const unchanged = model.takeoverOutcome({
    ...{
      schema_version: 1,
      target: 'ufw',
      previous_mode: 'ufw',
      mode: 'ufw',
      changed: false,
      current: previewFixture().current,
      snapshots: [],
      snapshot_total_bytes: 0,
      summary: summary(),
      created: [],
      skipped: 0,
      persist: { attempted: true, saved: true },
      steps: [],
      rollback: { attempted: false, ok: false, partial: false, steps: [] },
      warnings: [],
    },
  })
  assert.equal(unchanged.tone, 'neutral')
  assert.match(unchanged.text, /未改变主机状态/)

  const rolledBack = model.takeoverOutcome({
    schema_version: 1,
    target: 'iptables',
    previous_mode: 'ufw',
    mode: 'ufw',
    changed: false,
    current: previewFixture().current,
    snapshots: [],
    snapshot_total_bytes: 0,
    summary: summary(),
    created: [],
    skipped: 0,
    persist: { attempted: false, saved: false },
    steps: [],
    rollback: {
      attempted: true,
      ok: false,
      partial: true,
      steps: [],
      detail: 'UFW 预配置规则无法按编号删除',
    },
    warnings: ['firewall_takeover_failed'],
  })
  assert.equal(rolledBack.tone, 'danger')
  assert.match(rolledBack.text, /失败并回滚/)
  assert.ok(rolledBack.notes.some((note) => note.includes('回滚不完整')))
  assert.ok(rolledBack.notes.some((note) => note.includes('UFW 预配置规则')))

  const unpersisted = model.takeoverOutcome({
    schema_version: 1,
    target: 'nftables',
    previous_mode: 'auto',
    mode: 'nftables',
    changed: true,
    current: previewFixture().current,
    snapshots: [],
    snapshot_total_bytes: 0,
    summary: summary(),
    created: ['saopanel:0123456789abcdef'],
    skipped: 0,
    persist: { attempted: true, saved: false, detail: 'nftables.conf 未 include' },
    steps: [],
    rollback: { attempted: false, ok: false, partial: false, steps: [] },
    warnings: [],
  })
  assert.equal(unpersisted.tone, 'danger')
  assert.ok(unpersisted.notes.some((note) => note.includes('未持久化')))
})

test('rule status and time come only from the inventory metadata', async () => {
  const fmt = await loadFormat()
  assert.deepEqual(fmt.ruleStatusView('normal'), {
    key: 'normal',
    text: '正常',
    tone: 'success',
    hint: '有同协议/地址族的本地监听',
  })
  assert.equal(fmt.ruleStatusView('unused').tone, 'warning')
  assert.equal(fmt.ruleStatusView('docker').text, 'Docker')
  assert.equal(fmt.ruleStatusView('unknown').tone, 'neutral')
  assert.equal(fmt.ruleStatusView(''), null)
  assert.equal(fmt.ruleStatusView(undefined), null)
  const foreign = fmt.ruleStatusView('SOMETHING')
  assert.equal(foreign.text, 'SOMETHING')
  assert.equal(foreign.tone, 'neutral')

  assert.deepEqual(fmt.ruleTimeRows({}), [])
  const only = fmt.ruleTimeRows({ created_at: '2026-12-13T08:00:00Z' })
  assert.equal(only.length, 1)
  assert.equal(only[0].label, '创建')
  assert.match(only[0].value, /2026/)
  const both = fmt.ruleTimeRows({
    created_at: '2026-12-13T08:00:00Z',
    updated_at: '2026-12-13T09:00:00Z',
  })
  assert.deepEqual(
    both.map((row) => row.key),
    ['created', 'updated'],
  )
  assert.equal(fmt.ruleTimeText({}), '')
  assert.match(fmt.ruleTimeText({ updated_at: '2026-12-13T09:00:00Z' }), /更新/)
  assert.equal(fmt.ruleStatusAtText({}), '')
  assert.match(fmt.ruleStatusAtText({ status_at: '2026-12-13T09:00:00Z' }), /观测于/)

  const rule = (over = {}) => ({
    ref: 'r1',
    backend: 'iptables',
    family: 'ipv4',
    table: 'filter',
    chain: 'INPUT',
    direction: 'in',
    action: 'allow',
    protocol: 'tcp',
    managed: true,
    ...over,
  })
  const grouping = fmt.groupRulesByMarker([
    rule({ ref: '2', marker: 'saopanel:bbbbbbbbbbbbbbbb' }),
    rule({ ref: '1', marker: 'saopanel:aaaaaaaaaaaaaaaa' }),
    rule({ ref: '3', marker: 'saopanel:aaaaaaaaaaaaaaaa' }),
    rule({ ref: '4', marker: '', managed: false }),
  ])
  assert.deepEqual(
    grouping.rows.map((row) => row.ref),
    ['1', '3', '2', '4'],
  )
  assert.deepEqual(
    grouping.rows.map((row) => row.groupPosition),
    [0, 1, 0, 0],
  )
  assert.deepEqual(
    grouping.rows.map((row) => row.groupSize),
    [2, 2, 1, 0],
  )
  assert.equal(grouping.groups, 2)
  assert.equal(grouping.managed, 3)
  assert.equal(grouping.rows[3].groupKey, '')
})

test('the import payload carries adopt_unmanaged, DNAT forwards and metadata', async () => {
  const ops = await loadOps()
  const doc = {
    format: 'saopanel-firewall/v1',
    backend: 'iptables',
    configured_mode: 'auto',
    exported_at: '2026-12-13T09:00:00Z',
    include_all: true,
    rules: [
      {
        marker: 'saopanel:0123456789abcdef',
        managed: true,
        backend: 'iptables',
        family: 'ipv4',
        direction: 'in',
        action: 'allow',
        protocol: 'tcp',
        ports: '80',
        note: 'web',
        created_at: '2026-12-13T08:00:00Z',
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
        forward_rule: true,
        group_id: 'fedcba9876543210',
        created_at: '2026-12-13T08:30:00Z',
      },
    ],
    settings: { ping: true },
  }

  const plain = ops.importPayload(doc)
  assert.equal('adopt_unmanaged' in plain, false)
  assert.equal('confirm' in plain, false)
  assert.equal(plain.include_all, true)
  assert.equal(plain.forwards.length, 1)
  assert.equal(plain.forwards[0].forward_rule, true)
  assert.equal(plain.rules[0].created_at, '2026-12-13T08:00:00Z')

  const adopt = ops.importPayload(doc, 'IMPORT FIREWALL RULES', false, true)
  assert.equal(adopt.adopt_unmanaged, true)
  assert.equal(adopt.confirm, 'IMPORT FIREWALL RULES')
  assert.equal('include_unmanaged' in adopt, false)

  const readOnly = ops.importPayload(doc, '', true, false)
  assert.equal(readOnly.include_unmanaged, true)
  assert.equal('adopt_unmanaged' in readOnly, false)
})

test('import preview lists adoptable rows, forward groups and metadata', async () => {
  const ops = await loadOps()
  const preview = {
    valid: true,
    groups: [
      {
        marker: 'saopanel:0123456789abcdef',
        backend: 'iptables',
        family: 'ipv4',
        direction: 'in',
        action: 'allow',
        protocol: 'tcp',
        ports: '80',
        sources: [],
        note: 'web',
        created_at: '2026-12-13T08:00:00Z',
        count: 1,
        outcome: 'create',
      },
      {
        marker: 'saopanel:fedcba9876543210',
        backend: 'iptables',
        family: 'ipv4',
        direction: 'forward',
        action: 'dnat',
        protocol: 'tcp',
        ports: '8080',
        sources: [],
        kind: 'forward',
        destination_ip: '10.0.0.5',
        destination_port: '80',
        outcome: 'create',
        count: 1,
      },
    ],
    adoptions: [
      {
        ref: 'iptables:filter:INPUT:2',
        backend: 'iptables',
        family: 'ipv4',
        direction: 'in',
        action: 'allow',
        protocol: 'tcp',
        ports: '22',
        source: '10.0.0.0/8',
        adoptable: true,
      },
    ],
    skipped: [
      {
        marker: '',
        backend: 'ufw',
        ref: 'ufw:in:3',
        reason: '不能接管：ufw 的未管理规则不在本包边界内',
      },
    ],
    summary: {
      groups: 2,
      create: 2,
      skip_exists: 0,
      unmanaged: 1,
      unsupported: 0,
      invalid: 0,
      adopt: 1,
      forwards: 1,
      forwards_out: 1,
      companion: 1,
    },
    warnings: [],
  }

  const ruleGroups = ops.importRuleGroups(preview)
  const forwardGroups = ops.importForwardGroups(preview)
  assert.equal(ruleGroups.length, 1)
  assert.equal(forwardGroups.length, 1)
  assert.equal(ops.importForwardLabel(forwardGroups[0]), 'tcp/8080 → 10.0.0.5:80')
  assert.deepEqual(ops.importGroupMeta(ruleGroups[0])[0], '备注 web')
  assert.match(ops.importGroupMeta(ruleGroups[0])[1], /^创建 /)
  assert.deepEqual(ops.importGroupMeta({ ...ruleGroups[0], note: undefined, created_at: undefined }), [])

  const adoptions = ops.importAdoptionRows(preview)
  assert.equal(adoptions.length, 1)
  assert.equal(adoptions[0].adoptable, true)
  assert.match(adoptions[0].text, /iptables\/in · tcp\/22 · allow/)

  const chips = ops.importCountChips(preview.summary)
  assert.ok(chips.some((chip) => chip.label === '可接管' && chip.value === 1))
  assert.ok(chips.some((chip) => chip.label === 'DNAT 转发' && chip.value === 1))
  const noAdopt = ops.importCountChips({ ...preview.summary, adopt: 0 })
  assert.equal(noAdopt.some((chip) => chip.key === 'adopt'), false)

  assert.equal(ops.importPreviewBlocked(preview), '')
  assert.match(
    ops.importPreviewBlocked({ valid: false, summary: preview.summary, warnings: ['w'] }),
    /w/,
  )
})

test('the import apply outcome counts adopted rules and DNAT forwards', async () => {
  const ops = await loadOps()
  const adoptedOnly = ops.importApplyOutcome({
    summary: {
      groups: 1,
      create: 0,
      skip_exists: 0,
      unmanaged: 1,
      unsupported: 0,
      invalid: 0,
      created: 0,
      skipped: 0,
      failed: 0,
      adopted: 2,
      forwards: 1,
    },
    persist: { attempted: true, saved: true },
    warnings: [],
  })
  assert.equal(adoptedOnly.tone, 'success')
  assert.match(adoptedOnly.text, /接管 2 条/)
  assert.match(adoptedOnly.text, /转发 1 条/)
  assert.ok(adoptedOnly.notes.some((note) => note.includes('已接管 2 条未管理规则')))

  const unpersisted = ops.importApplyOutcome({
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
    warnings: [],
  })
  assert.equal(unpersisted.tone, 'danger')
  assert.ok(unpersisted.notes.some((note) => note.includes('未持久化')))
})

test('the rule table groups by marker and shows status and time columns', () => {
  const table = read('src/views/security/components/FirewallRulesTable.vue')
  const page = read('src/views/security/components/SecurityFirewall.vue')
  assert.ok(table.includes("title: '标记组'"))
  assert.ok(table.includes("title: '状态'"))
  assert.ok(table.includes("title: '时间'"))
  assert.match(table, /groupRulesByMarker\(filtered\.value\)/)
  assert.match(table, /ruleStatusView\(row\.status\)/)
  assert.match(table, /ruleTimeRows\(row\)/)
  assert.match(table, /record\.statusView/)
  assert.match(table, /record\.timeRows\.length === 0/)
  assert.match(table, /record\.groupLabel/)
  assert.doesNotMatch(table, /record\.created_at \|\|/)
  assert.match(page, /<FirewallRulesTable :rules="inventory\.rules" \/>/)
})

test('the backend dialog separates the switch from the system takeover', () => {
  const dialog = read('src/views/security/components/FirewallBackendDialog.vue')
  const switchTab = read('src/views/security/components/FirewallBackendSwitchTab.vue')
  const panel = read('src/views/security/components/FirewallTakeoverPanel.vue')
  const status = read('src/views/security/components/FirewallStatusBar.vue')

  assert.match(dialog, /title: '管理后端切换'/)
  assert.match(dialog, /title: '系统接管'/)
  assert.match(dialog, /<FirewallBackendSwitchTab/)
  assert.match(dialog, /<FirewallTakeoverPanel/)
  assert.match(dialog, /:capabilities="capabilities"/)
  assert.match(dialog, /@applied="applied"/)
  assert.match(switchTab, /switchFirewallBackend/)
  assert.match(status, /管理后端只改面板写目标；系统接管在弹窗另一页签/)

  assert.match(panel, /takeoverPreviewPayload/)
  assert.match(panel, /takeoverApplyPayload/)
  assert.match(panel, /takeoverApplyBlocked/)
  assert.match(panel, /view\.expected/)
  assert.match(panel, /系统接管会改写主机防火墙/)
  assert.match(panel, /include_all/)
  assert.match(panel, /FirewallTakeoverPreviewView/)
  assert.match(panel, /FirewallTakeoverResultView/)
  // Opening the tab must not run a preview or an apply.
  assert.doesNotMatch(panel, /onMounted/)
  assert.doesNotMatch(panel, /immediate: true/)
  assert.doesNotMatch(panel, /host_changed/)
})

test('a takeover apply refreshes the inventory through the operations layer', () => {
  const ops = read('src/views/security/useFirewallOps.ts')
  const operations = read('src/views/security/components/FirewallOperations.vue')
  assert.match(ops, /function takeoverApplied\(result: FirewallTakeoverResult\)/)
  assert.match(ops, /setNotice\(takeoverOutcome\(result\)/)
  assert.match(ops, /void reload\(\)/)
  assert.match(operations, /@applied="takeoverApplied"/)
  assert.match(read('src/views/security/firewall-takeover.ts'), /takeoverOutcome/)
})

test('the import dialog offers adoption and DNAT preview without an approval token', () => {
  const dialog = read('src/views/security/components/FirewallImportDialog.vue')
  const preview = read('src/views/security/components/FirewallImportPreview.vue')
  assert.match(dialog, /adoptUnmanaged/)
  assert.match(dialog, /adopt_unmanaged/)
  assert.match(dialog, /importPayload\(doc\.value, confirm, false, adoptUnmanaged\.value\)/)
  assert.match(dialog, /previewFirewallImport/)
  assert.match(dialog, /importFirewallRules/)
  assert.match(dialog, /expected\.value/)
  assert.match(preview, /importForwardGroups/)
  assert.match(preview, /importAdoptionRows/)
  assert.match(preview, /importGroupMeta/)
  assert.match(preview, /可接管为面板规则/)
  assert.match(preview, /DNAT 端口转发/)
  assert.doesNotMatch(dialog, /X-Approval-Token/)
})

test('no fake host state: takeover copy never claims a fabricate-able field', async () => {
  const files = [
    'src/views/security/firewall-takeover.ts',
    'src/views/security/components/FirewallTakeoverPanel.vue',
    'src/views/security/components/FirewallTakeoverPreviewView.vue',
    'src/views/security/components/FirewallTakeoverResultView.vue',
  ]
  const all = files.map(read).join('\n')
  for (const forbidden of [
    'host_changed',
    'firewall-cmd --add',
    'nft flush',
    'nft add',
    'iptables -F',
    'iptables -P',
    'iptables-restore',
    'ufw reset',
    'ufw reload',
    'X-Approval-Token',
  ]) {
    assert.ok(!all.includes(forbidden), `takeover UI must not contain ${forbidden}`)
  }
  // A status or time is only rendered from a reported value.
  const model = await loadTakeover()
  const previewModel = model.takeoverPreviewView(previewFixture({ snapshot_total_bytes: 0 }))
  assert.match(previewModel.snapshotTotal, /0 B/)
  const fmt = await loadFormat()
  assert.equal(fmt.ruleTimeText({}), '')
  assert.equal(fmt.ruleStatusView(undefined), null)
})

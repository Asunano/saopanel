// Source-level contracts for the P13-1 read-only firewall inventory page.
//
// The backend DTO is fixed, so the first test compares every json tag in
// internal/firewallinventory/types.go with the TypeScript interface field of
// the same name, including omitempty -> `?`. The rest keeps the page from
// falling back to the ufw-only status card, from growing a write button, or
// from dropping one of the five backend cards when ufw is absent.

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
  assert.ok(block, `internal/firewallinventory/types.go: missing struct ${structName}`)
  const fields = new Map()
  for (const line of block[1].split('\n')) {
    const tag = line.match(/json:"([^"]+)"/)
    if (!tag) continue
    const parts = tag[1].split(',')
    const name = parts[0]
    fields.set(name, { optional: parts.includes('omitempty') })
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

test('the inventory TypeScript DTO mirrors the Go DTO field by field', () => {
  const go = read('../internal/firewallinventory/types.go')
  const ts = read('src/api/security.ts')
  const pairs = [
    ['Inventory', 'FirewallInventory'],
    ['Backend', 'FirewallInventoryBackend'],
    ['Default', 'FirewallInventoryDefault'],
    ['Rule', 'FirewallInventoryRule'],
    ['Forward', 'FirewallInventoryForward'],
    ['DockerPort', 'FirewallInventoryDockerPort'],
    ['Conflict', 'FirewallInventoryConflict'],
  ]
  for (const [structName, interfaceName] of pairs) {
    const goKeys = [...goFields(go, structName).keys()].sort()
    const tsKeys = [...tsFields(ts, interfaceName).keys()].sort()
    assert.ok(goKeys.length > 0, `${structName} must have at least one json field`)
    assert.deepEqual(tsKeys, goKeys, `${interfaceName} fields must match ${structName}`)
    const goMap = goFields(go, structName)
    const tsMap = tsFields(ts, interfaceName)
    for (const [key, field] of goMap) {
      assert.equal(
        tsMap.get(key).optional,
        field.optional,
        `${interfaceName}.${key} optionality must match the omitempty tag`,
      )
    }
  }
})

test('getFirewallInventory GETs the BFF inventory surface as a v1 read', () => {
  const api = read('src/api/security.ts')
  assert.match(
    api,
    /export async function getFirewallInventory\(\): Promise<FirewallInventory>\s*\{\s*return v1<FirewallInventory>\('\/api\/v1\/firewall\/inventory'\)/,
  )
  // The legacy ufw status route must not be reused for the inventory.
  const fn = api.slice(api.indexOf('export async function getFirewallInventory'))
  assert.doesNotMatch(fn.slice(0, 240), /\/api\/security\/firewall\/status/)
  // The old baseline and managed-rule reads stay for their own surfaces.
  assert.match(api, /getFirewallStatus\(\): Promise<FirewallStatus>/)
  assert.match(api, /getFirewallRules\(\): Promise<FirewallResult>/)
})

test('the firewall sub-tab mounts the inventory page and keeps SSH/baseline', () => {
  const index = read('src/views/security/index.vue')
  assert.match(index, /import SecurityFirewall from '\.\/components\/SecurityFirewall\.vue'/)
  assert.match(index, /<template v-if="sub === 'firewall'">\s*<SecurityFirewall \/>/)
  // The ufw-only write card is no longer mounted; P13-2 owns rule CRUD.
  assert.doesNotMatch(index, /<SecurityFirewallRules/)
  // The security baseline and the SSH management tabs are untouched.
  assert.match(index, /getSecurityBaseline/)
  assert.match(index, /<SecuritySSH\s+v-else-if="sub === 'ssh'"/)
  assert.match(index, /<SecurityBaselineChecks/)
})

test('the page renders inventory sections, not the legacy ufw warning', () => {
  const page = read('src/views/security/components/SecurityFirewall.vue')
  assert.match(page, /getFirewallInventory/)
  assert.match(page, /onMounted\(load\)/)
  assert.match(page, /backendLabel\(inv\.selected_backend\)/)
  assert.match(page, /inv\.conflict/)
  assert.match(page, /inv\.mode === 'none'/)
  assert.match(page, /inv\.available/)
  assert.match(page, /inventory\.rules/)
  assert.match(page, /inventory\.forwards/)
  assert.match(page, /inventory\.docker_ports/)
  assert.match(page, /inventory\.conflicts/)
  assert.match(page, /inventory\.warnings/)
  assert.match(page, /<FirewallBackendCards/)
  assert.match(page, /<FirewallDefaults/)
  assert.match(page, /<FirewallBackendCards :backends="inventory\.backends" \/>/)
  assert.match(page, /<FirewallRulesTable :rules="inventory\.rules" \/>/)
  assert.match(page, /<FirewallForwards :forwards="inventory\.forwards" \/>/)
  assert.match(page, /<FirewallDockerPorts :ports="inventory\.docker_ports" \/>/)
  // P13-2 keeps the same inventory but makes writes capability-gated.
  assert.match(page, /:write-status="writeStatus"/)
  assert.match(page, /useFirewallWrites/)
  // No baseline prop and no ufw-only copy: the page must not blank out when
  // the host has no ufw.
  assert.doesNotMatch(page, /defineProps<\{ firewall:/)
  assert.doesNotMatch(page, /firewall\.protection/)
  assert.doesNotMatch(page, /getFirewallStatus/)
  assert.doesNotMatch(page, /ufw ≥/)
  // Read-only page: no write client is imported or called.
  assert.doesNotMatch(
    page,
    /planFirewallRule|scheduleFirewallRule|undoFirewallChange|getFirewallRules|hardenSSH/,
  )
})

test('all five backend cards are always available and show the required facts', () => {
  const format = read('src/views/security/firewall-format.ts')
  const cards = read('src/views/security/components/FirewallBackendCards.vue')
  assert.match(
    format,
    /BACKEND_ORDER = \['ufw', 'iptables', 'ip6tables', 'firewalld', 'nftables'\]/,
  )
  for (const field of [
    'backend.installed',
    'backend.active',
    'backend.service_enabled',
    'backend.service_active',
    'persistenceLabel(backend.persistence)',
    'backend.version',
    'backendDetail(backend)',
  ]) {
    assert.ok(cards.includes(field), `backend card misses ${field}`)
  }
  assert.match(format, /rules-file/)
  assert.match(format, /binary_missing/)
})

test('the default-policy strip covers iptables, UFW, firewalld and nft rows', () => {
  const defaults = read('src/views/security/components/FirewallDefaults.vue')
  const format = read('src/views/security/firewall-format.ts')
  assert.match(defaults, /row\.policy/)
  assert.match(defaults, /defaultTitle\(row\)/)
  assert.match(defaults, /defaultSource\(row\)/)
  assert.match(format, /case 'incoming'/)
  assert.match(format, /case 'outgoing'/)
  assert.match(format, /case 'routed'/)
  assert.match(format, /zone/)
  assert.match(format, /row\.chain \|\| row\.table/)
})

test('the rule table has every column and the four required filters', () => {
  const table = read('src/views/security/components/FirewallRulesTable.vue')
  const format = read('src/views/security/firewall-format.ts')
  for (const title of ['协议', '端口', '动作', '方向', '来源', '目标', '后端 / 链', '备注', '管理']) {
    assert.ok(table.includes(`title: '${title}'`), `rule column ${title} is missing`)
  }
  for (const filter of [
    'v-model="backend"',
    'v-model="family"',
    'v-model="managed"',
    'v-model="docker"',
  ]) {
    assert.ok(table.includes(filter), `rule filter ${filter} is missing`)
  }
  assert.match(table, /filterRules\(props\.rules/)
  assert.match(format, /rule\.managed/)
  assert.match(format, /rule\.docker/)
  assert.match(table, /ruleNote\(record\)/)
  assert.match(table, /record\.raw/)
  assert.match(format, /rule\.marker/)
  // P13 metadata landed on the DTO, so the table shows a status column and a
  // time column that only renders timestamps the rule actually carries.
  assert.ok(table.includes("title: '状态'"), 'status column is missing')
  assert.ok(table.includes("title: '时间'"), 'time column is missing')
  assert.match(table, /ruleStatusView\(row\.status\)/)
  assert.match(table, /ruleTimeRows\(row\)/)
  assert.match(table, /groupRulesByMarker\(filtered\.value\)/)
  assert.match(format, /export function ruleStatusView/)
  assert.match(format, /export function ruleTimeRows/)
  assert.match(format, /export function groupRulesByMarker/)
})

test('forwards are read-only and Docker ports carry the INPUT warning', () => {
  const forwards = read('src/views/security/components/FirewallForwards.vue')
  const docker = read('src/views/security/components/FirewallDockerPorts.vue')
  const format = read('src/views/security/firewall-format.ts')
  assert.match(forwards, /title="端口转发（只读）"/)
  assert.match(forwards, /forwardTarget\(record\)/)
  assert.match(forwards, /record\.managed/)
  assert.match(docker, /title="Docker 发布端口可能不受 INPUT 规则限制"/)
  assert.match(docker, /record\.conflict/)
  assert.match(docker, /dockerDetail\(record\)/)
  assert.match(docker, /record\.published/)
  assert.match(format, /forward\.destination_port/)
  assert.match(format, /port\.warnings/)
  assert.match(format, /port\.rule_refs/)

  const page = read('src/views/security/components/SecurityFirewall.vue')
  const rules = read('src/views/security/components/FirewallRulesTable.vue')
  const all = [page, rules, forwards, docker].join('\n')
  assert.doesNotMatch(
    all,
    /ufw enable|ufw disable|iptables -A|iptables -F|nft flush|firewall-cmd --add|--permanent/,
  )
})

test('backend cards, defaults and tables collapse on a phone', () => {
  const cards = read('src/views/security/components/FirewallBackendCards.vue')
  const defaults = read('src/views/security/components/FirewallDefaults.vue')
  const table = read('src/views/security/components/FirewallRulesTable.vue')
  assert.match(cards, /repeat\(auto-fit, minmax\(min\(240px, 100%\), 1fr\)\)/)
  assert.match(defaults, /repeat\(auto-fit, minmax\(min\(150px, 100%\), 1fr\)\)/)
  assert.match(table, /useNarrow\(\)/)
  assert.match(table, /narrowColumns/)
  assert.match(table, /minWidth: narrow\.value \? 620 : 1540/)
})


async function loadFormat() {
  const source = read('src/views/security/firewall-format.ts')
  const { outputText } = ts.transpileModule(source, {
    compilerOptions: { module: ts.ModuleKind.ESNext, target: ts.ScriptTarget.ES2020 },
  })
  assert.doesNotMatch(outputText, /^\s*import\s/m, 'firewall-format must stay runtime-import free')
  return import(`data:text/javascript;base64,${Buffer.from(outputText).toString('base64')}`)
}

const rule = (over = {}) => ({
  ref: 'r',
  backend: 'iptables',
  family: 'ipv4',
  table: 'filter',
  chain: 'INPUT',
  direction: 'in',
  action: 'allow',
  protocol: 'tcp',
  managed: false,
  ...over,
})

test('rule filters combine backend, family, managed and Docker', async () => {
  const format = await loadFormat()
  const rules = [
    rule({ ref: 'a', backend: 'ufw', family: 'ipv4', managed: true, docker: true }),
    rule({ ref: 'b', backend: 'iptables', family: 'ipv4' }),
    rule({ ref: 'c', backend: 'iptables', family: 'ipv6', docker: true }),
    rule({ ref: 'd', backend: 'nftables', family: 'ip', managed: true }),
  ]
  const ids = (filters) =>
    format.filterRules(rules, { backend: '', family: '', managed: '', docker: '', ...filters })
      .map((item) => item.ref)

  assert.deepEqual(ids({}), ['a', 'b', 'c', 'd'])
  assert.deepEqual(ids({ backend: 'iptables' }), ['b', 'c'])
  assert.deepEqual(ids({ family: 'ipv4' }), ['a', 'b'])
  assert.deepEqual(ids({ managed: 'managed' }), ['a', 'd'])
  assert.deepEqual(ids({ managed: 'external' }), ['b', 'c'])
  assert.deepEqual(ids({ docker: 'docker' }), ['a', 'c'])
  assert.deepEqual(ids({ docker: 'other' }), ['b', 'd'])
  assert.deepEqual(ids({ backend: 'iptables', docker: 'other' }), ['b'])
})

test('inventory copy maps a real backend vocabulary without inventing states', async () => {
  const format = await loadFormat()
  assert.equal(format.backendLabel('ufw'), 'UFW')
  assert.equal(format.familyLabel('ip6'), 'IPv6')
  assert.equal(format.familyLabel('inet'), '双栈')
  assert.equal(format.persistenceLabel('rules-file'), '规则文件')
  assert.equal(format.actionLabel('allow'), '允许')
  assert.equal(format.actionLabel('jump:DOCKER'), '跳转 DOCKER')
  assert.equal(format.actionTone('deny'), 'danger')
  assert.equal(format.directionLabel('forward'), '转发')
  assert.equal(format.policyTone('DROP'), 'danger')
  assert.equal(
    format.backendDetail({ installed: false, active: false, rule_count: 0, reason: 'binary_missing' }),
    '未安装对应命令',
  )
  assert.equal(
    format.backendDetail({ installed: true, active: true, rule_count: 0 }),
    '已生效，没有读到规则',
  )
  assert.equal(
    format.dockerHost({ published: true, host_ip: '0.0.0.0', host_port: '8080' }),
    '0.0.0.0:8080',
  )
  assert.equal(
    format.forwardTarget({ destination_ip: '10.0.0.2', destination_port: '8080' }),
    '10.0.0.2:8080',
  )
  assert.notEqual(format.timestamp('2026-12-13T06:00:00Z'), '—')
})

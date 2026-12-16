// Dashboard CPU first paint: the collector primes /proc/stat, so the first
// snapshot carries a value; the page starts the inventory GET next to the node
// list and never blanks a CPU it has already shown. These are structural
// guards; the collector's sampling behaviour is pinned by Go tests.

import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import test from 'node:test'
import { fileURLToPath } from 'node:url'

const root = join(dirname(fileURLToPath(import.meta.url)), '..')
const read = (path) => readFileSync(join(root, path), 'utf8')
const readRepo = (path) => readFileSync(join(root, '..', path), 'utf8')

test('dashboard starts the inventory GET in the same tick as the node list', () => {
  const view = read('src/views/dashboard/DashboardView.vue')
  assert.match(view, /const startNodeID = nodeState\.nodeId \|\| primary\.value\?\.id \|\| ''/)
  assert.match(
    view,
    /const inventoryStarted = startNodeID \? loadInventory\(startNodeID\) : Promise\.resolve\(\)/,
  )
  assert.match(view, /Promise\.allSettled\(\[api\.nodes\(\), api\.health\(\)\]\)/)
  assert.match(view, /await inventoryStarted/)
  // The old path waited for /nodes and only then called inventory.
  assert.doesNotMatch(view, /await loadInventory\(primary\.value\?\.id \?\? ''\)/)
})

test('a last valid CPU survives a warming-up refresh', () => {
  const view = read('src/views/dashboard/DashboardView.vue')
  assert.match(view, /const lastCPU = ref</)
  assert.match(view, /function rememberCPU\(/)
  assert.match(view, /cpu\.warming_up \|\| typeof cpu\.usage_pct !== 'number'/)
  assert.match(view, /const fallbackCPU = computed/)
  assert.match(view, /lastCPU\.value && lastCPU\.value\.nodeId === primary\.value\?\.id/)
  assert.match(view, /:fallback-cpu="fallbackCPU"/)
  // A node switch must not carry the previous node's number across.
  assert.match(view, /lastCPU\.value = null/)
})

test('cards use inventory CPU, keep estimated values and only show — without data', () => {
  const cards = read('src/views/dashboard/DashboardResourceCards.vue')
  assert.match(cards, /function cpuUsage\(/)
  assert.match(cards, /if \(cpu\.warming_up \|\| typeof cpu\.usage_pct !== 'number'\) return undefined/)
  assert.match(cards, /const usage = cpuUsage\(host\.cpu\)/)
  assert.match(cards, /value: usage === undefined \? '—' : pct\(usage\)/)
  // Estimated is a real previous measurement: it keeps its number, with a hint.
  assert.match(cards, /function estimatedHint\(/)
  assert.match(cards, /最近有效取样/)
  // Fallback replaces a missing CPU, never an available inventory one.
  assert.match(cards, /function withFallbackCPU\(/)
  assert.match(cards, /if \(card\.key !== 'cpu' \|\| card\.value !== '—'\) return card/)
  // The old "slow data" placeholder must not come back.
  assert.doesNotMatch(cards, /数据获取太慢/)
  assert.doesNotMatch(cards, /等待取样/)
  assert.doesNotMatch(read('src/views/dashboard/DashboardView.vue'), /等待取样/)
})

test('the web and agent contracts expose warming_up and estimated', () => {
  const api = read('src/api.ts')
  const inventoryCpu = api.slice(api.indexOf('export interface AgentInventoryCPU'))
  assert.match(inventoryCpu.slice(0, 500), /warming_up\?: boolean/)
  assert.match(inventoryCpu.slice(0, 500), /estimated\?: boolean/)
  const cpu = api.slice(api.indexOf('export interface CPU'))
  assert.match(cpu.slice(0, 500), /warming_up\?: boolean/)
  assert.match(cpu.slice(0, 500), /estimated\?: boolean/)

  const protocol = readRepo('pkg/protocol/protocol.go')
  assert.match(protocol, /Estimated bool `json:"estimated,omitempty"`/)
  const agentapi = readRepo('pkg/agentapi/inventory.go')
  assert.match(agentapi, /WarmingUp bool\s+`json:"warming_up,omitempty"`/)
  assert.match(agentapi, /Estimated bool\s+`json:"estimated,omitempty"`/)
})

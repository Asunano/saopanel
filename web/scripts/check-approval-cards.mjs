#!/usr/bin/env node
// Pure approval-card binding: duplicate call ids must never update the first
// card by accident, and a failed approval must be able to return to proposed.
import { dirname, join } from 'node:path'
import { fileURLToPath } from 'node:url'
import { createServer } from 'vite'

const ROOT = join(dirname(fileURLToPath(import.meta.url)), '..')
const server = await createServer({
  root: ROOT,
  logLevel: 'silent',
  server: { middlewareMode: true },
  appType: 'custom',
})
try {
  const mod = await server.ssrLoadModule('/src/composables/approval.ts')
  const items = [
    { id: 1, role: 'tool', cardId: 'card_1', callId: 'call_1', name: 'file.write', status: 'proposed' },
    { id: 2, role: 'tool', cardId: 'card_2', callId: 'call_1', name: 'file.write', status: 'proposed' },
  ]
  const checks = [
    ['card id picks second', mod.findToolCard(items, 'card_2', 'call_1')?.id === 2],
    ['duplicate call id is ambiguous', mod.findToolCard(items, '', 'call_1') === undefined],
    ['approval card picks second', mod.findApprovalCard(items, 'call_1', 'file.write', 'card_2')?.id === 2],
    ['never silently picks first', mod.findApprovalCard(items, 'call_1', 'file.write', '')?.id === 2],
  ]
  mod.markApprovalCard(items, 2, 'deny')
  checks.push(['deny marks one card', items[0].status === 'proposed' && items[1].status === 'denied'])
  mod.markApprovalCard(items, 2, 'reset')
  checks.push(['failure restores proposed', items[1].status === 'proposed'])
  let failed = 0
  for (const [name, ok] of checks) {
    if (!ok) {
      failed += 1
      console.error(`FAIL ${name}`)
    }
  }
  console.log(`approval-cards: ${checks.length - failed}/${checks.length} checks passed`)
  if (failed > 0) process.exitCode = 1
} finally {
  await server.close()
}

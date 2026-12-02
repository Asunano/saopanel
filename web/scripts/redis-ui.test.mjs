// Redis keeps one full-height two-column workspace. The right pane is allowed
// to fill its own card, but the page must never be replaced by a stack of
// content-height cards.
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import test from 'node:test'
import { fileURLToPath } from 'node:url'

const root = join(dirname(fileURLToPath(import.meta.url)), '..')
const read = (path) => readFileSync(join(root, path), 'utf8')

test('redis page keeps a full-height workspace wrapper', () => {
  const page = read('src/views/redis/index.vue')
  const workspace = read('src/views/redis/components/RedisKeyWorkspace.vue')

  assert.match(page, /<PageShell fill class="redis-page">/)
  assert.match(page, /<div class="redis-workspace">/)
  assert.match(page, /<RedisKeyWorkspace/)
  assert.match(page, /\.redis-workspace \{[\s\S]*?display: flex;[\s\S]*?min-height: 0;/)
  // The child owns its fill rules, so the page never pierces into .workspace.
  assert.doesNotMatch(page, /:deep\(/)
  assert.match(workspace, /\.workspace \{[\s\S]*?flex: 1 1 auto;[\s\S]*?min-height: 0;/)
  assert.match(page, /@media \(max-width: 720px\)/)
})

test('status strip cannot shrink and hide its second row', () => {
  const status = read('src/views/redis/components/RedisStatusCard.vue')

  assert.match(status, /\.status-strip \{[\s\S]*?flex: 0 0 auto;/)
})

test('keyspace and detail pane share the workspace', () => {
  const workspace = read('src/views/redis/components/RedisKeyWorkspace.vue')

  assert.match(
    workspace,
    /grid-template-columns: minmax\(0, 1fr\) 420px;/,
  )
  assert.match(workspace, /\.keyspace,[\s\S]*?\.detail-pane \{/)
  assert.match(workspace, /\.list-scroll \{[\s\S]*?overflow: auto;/)
  assert.match(workspace, /\.pager \{[\s\S]*?flex: 0 0 auto;/)
  assert.match(workspace, /@media \(max-width: 1199px\)/)
})

test('embedded backups fill the right pane instead of floating', () => {
  const backups = read('src/views/redis/components/RedisBackups.vue')

  assert.match(backups, /\.backups-embedded \{[\s\S]*?flex: 1 1 auto;[\s\S]*?min-height: 0;/)
  assert.match(backups, /\.backups-embedded \.table-scroll \{[\s\S]*?flex: 1 1 auto;[\s\S]*?min-height: 0;/)
})

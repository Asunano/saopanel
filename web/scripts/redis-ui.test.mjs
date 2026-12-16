// P9-2: the Redis page is an overall status plus a read-only key browser. These
// checks pin the layout, the read-only contract and the overview fields the
// design doc (§3.2) names, so a later change cannot quietly bring back a write.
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

test('status strip shows program state, connection and keyspace', () => {
  const status = read('src/views/redis/components/RedisStatusCard.vue')

  assert.match(status, /\.status-strip \{[\s\S]*?flex: 0 0 auto;/)
  // §3.2: version, port/socket, memory, clients and per-db keyspace.
  assert.match(status, /status\.version/)
  assert.match(status, /status\.port/)
  assert.match(status, /status\.socket/)
  assert.match(status, /status\.connected_clients/)
  assert.match(status, /status\.used_memory/)
  assert.match(status, /v-for="db in keyspace"/)
  assert.match(status, /db\.expires/)
  assert.match(status, /命中率/)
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

test('key scan is a prefix filter, not a free glob', () => {
  const workspace = read('src/views/redis/components/RedisKeyWorkspace.vue')

  assert.match(workspace, /const prefix = ref\(''\)/)
  assert.match(workspace, /function escapeGlob\(value: string\): string/)
  assert.match(workspace, /escapeGlob\(prefix\.value\)}\*/)
  assert.match(workspace, /placeholder="key 前缀/)
})

test('redis api exports reads only', () => {
  const api = read('src/api/redis.ts')

  for (const fn of ['getRedisStatus', 'scanRedisKeys', 'getRedisKey']) {
    assert.match(api, new RegExp(`export async function ${fn}\\(`))
  }
  // No write call may exist on the client: no delete, no backup, no command.
  for (const fn of ['deleteRedisKey', 'createRedisBackup', 'listRedisBackups', 'redisBackupDownloadURL']) {
    assert.doesNotMatch(api, new RegExp(fn))
  }
  assert.doesNotMatch(api, /method:\s*'(DELETE|POST|PUT|PATCH)'/)
  assert.doesNotMatch(api, /\/backups/)
})

test('key detail is read-only and offers copy key/value', () => {
  const pane = read('src/views/redis/components/RedisKeyPane.vue')
  const detail = read('src/views/redis/components/RedisKeyDetail.vue')
  const workspace = read('src/views/redis/components/RedisKeyWorkspace.vue')

  // No delete/backup surface survives anywhere on the page.
  for (const file of [pane, detail, workspace]) {
    assert.doesNotMatch(file, /删除这个 key|deleteRedisKey|RedisBackups|创建一致性备份/)
  }
  assert.match(pane, /复制 key 名/)
  assert.match(pane, /copyText\(props\.keyName\)/)
  assert.match(detail, /复制值/)
  assert.match(detail, /只读/)
  // Every documented type has a read-only renderer.
  for (const type of ['string', 'hash', 'list', 'set', 'zset']) {
    assert.match(detail, new RegExp(`value\\.type === '${type}'`))
  }
  assert.doesNotMatch(workspace, /UiPageTabs/)
})

test('memory bar is Arco progress with a named bar', () => {
  const status = read('src/views/redis/components/RedisStatusCard.vue')
  // Arco's progress takes a 0–1 ratio; UiProgress puts the caller's label on
  // the element that carries role="progressbar".
  assert.match(status, /<UiProgress[\s\S]*:percent="memoryRatio"[\s\S]*aria-label="内存使用"/)
  assert.match(status, /status\.used_memory \/ memoryLimit\.value/)
  assert.doesNotMatch(status, /<progress/)
})

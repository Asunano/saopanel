// Redis lives in the database page as the third engine: a status strip plus a
// full management workspace (DB tabs, prefix SCAN, detail pane, write dialogs).
// These checks pin the current component paths, layout and contracts so the
// surface cannot regress to a stale route or a hand-built control.
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import test from 'node:test'
import { fileURLToPath } from 'node:url'

const root = join(dirname(fileURLToPath(import.meta.url)), '..')
const read = (path) => readFileSync(join(root, path), 'utf8')
const redis = (name) => read(`src/views/database/components/redis/${name}`)

test('redis workspace keeps a full-height workspace wrapper', () => {
  const page = read('src/views/database/index.vue')
  const workspace = read('src/views/database/components/RedisWorkspace.vue')
  const keys = redis('RedisKeyWorkspace.vue')

  assert.match(page, /<RedisWorkspace[\s\S]*?v-show="selectedEngine === 'redis'"/)
  assert.match(workspace, /<div class="redis-workspace-view">/)
  assert.match(workspace, /\.redis-workspace-view \{[\s\S]*?display: flex;[\s\S]*?min-height: 0;/)
  assert.doesNotMatch(workspace, /:deep\(/)
  assert.match(keys, /\.keyspace \{[\s\S]*?flex: 1 1 auto;[\s\S]*?min-height: 0;/)
  assert.match(workspace, /@media \(max-width: 720px\)/)
})

test('status strip shows program state, connection and keyspace', () => {
  const status = redis('RedisStatusCard.vue')

  assert.match(status, /\.status-strip \{[\s\S]*?flex: 0 0 auto;/)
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
  const workspace = redis('RedisKeyWorkspace.vue')

  assert.match(workspace, /<RedisKeyTable/)
  assert.match(workspace, /<RedisDBTabs/)
  assert.match(workspace, /\.keyspace-card \{[\s\S]*?flex: 1 1 auto;[\s\S]*?min-height: 0;/)
  assert.match(workspace, /\.pager \{[\s\S]*?flex: 0 0 auto;/)
  assert.match(workspace, /<UiModal[\s\S]*?<RedisKeyPane/)
  assert.match(workspace, /@media \(max-width: 720px\)/)

  // DB tabs are the shared UiPageTabs (UiTabs/UiTabPane): roles, roving focus
  // and Arco's overflow scrolling are not hand-written here any more.
  const tabs = redis('RedisDBTabs.vue')
  assert.match(tabs, /import \{ UiPageTabs \} from '\.\.\/\.\.\/\.\.\/\.\.\/components\/ui'/)
  assert.match(tabs, /<UiPageTabs/)
  assert.match(tabs, /:items="items"/)
  assert.match(tabs, /:active-key="activeKey"/)
  assert.match(tabs, /:panels="false"/)
  assert.match(tabs, /@update:active-key="select"/)
  assert.match(tabs, /const index = Number\(key\)/)
  assert.match(tabs, /emit\('update:modelValue', index\)/)
  assert.match(tabs, /\.db-tabs \{\s*width: 100%;\s*min-width: 0;/)
  assert.doesNotMatch(tabs, /role="tablist"|role="tab"|class="db-tab"/)
  // The 390px mobile override used to freeze the flex basis at min-content,
  // letting the tab strip drag the whole workspace to its intrinsic width.
  assert.match(workspace, /\.keyspace \{[\s\S]*?width: 100%;[\s\S]*?min-width: 0;/)
  assert.doesNotMatch(workspace, /@media \(max-width: 720px\) \{[\s\S]*?\.keyspace \{\s*flex: 0 0 auto;/)
})

test('key scan is a prefix filter, not a free glob', () => {
  const workspace = redis('RedisKeyWorkspace.vue')
  const keyspace = redis('useRedisKeyspace.ts')
  const format = redis('redisFormat.ts')

  assert.match(keyspace, /const prefix = ref\(''\)/)
  assert.match(format, /export function escapeGlob\(value: string\): string/)
  assert.match(keyspace, /escapeGlob\(prefix\.value\)}\*/)
  assert.match(workspace, /placeholder="请输入键名称"/)
  assert.match(workspace, /aria-label="键名称搜索"/)
})

test('redis api exposes the v1 read and write routes with frozen confirms', () => {
  const api = read('src/api/redis.ts')

  for (const fn of [
    'getRedisStatus', 'scanRedisKeys', 'getRedisKey',
    'createRedisKey', 'updateRedisKey', 'deleteRedisKeys', 'expireRedisKeys', 'flushRedisDB',
    'listRedisBackups', 'createRedisBackup', 'deleteRedisBackup', 'redisBackupDownloadURL',
    'listRedisConnections', 'createRedisConnection', 'deleteRedisConnection',
  ]) {
    assert.match(api, new RegExp(`export (?:async )?function ${fn}\\(`))
  }
  assert.match(api, /confirm: 'DELETE'/)
  assert.match(api, /confirm: 'FLUSHDB'/)
  assert.match(api, /confirm: name/)
  assert.match(api, /confirm: id/)
})

test('key detail is read-only and offers copy key/value', () => {
  const pane = redis('RedisKeyPane.vue')
  const detail = redis('RedisKeyDetail.vue')

  for (const file of [pane, detail]) {
    assert.doesNotMatch(file, /删除这个 key|创建一致性备份/)
  }
  assert.match(pane, /复制 key 名/)
  assert.match(pane, /copyText\(props\.keyName\)/)
  assert.match(detail, /复制值/)
  assert.match(detail, /只读/)
  for (const type of ['string', 'hash', 'list', 'set', 'zset']) {
    assert.match(detail, new RegExp(`value\\.type === '${type}'`))
  }
})

test('redis confirm dialogs are typed or carry the busy close guard', () => {
  const flush = redis('RedisFlushDialog.vue')
  const remove = redis('RedisDeleteDialog.vue')
  assert.match(flush, /<UiTypedConfirm[\s\S]*?expected="FLUSHDB"[\s\S]*?:busy="busy"/)
  assert.match(remove, /<UiTypedConfirm[\s\S]*?expected="DELETE"[\s\S]*?:busy="busy"/)
  assert.doesNotMatch(remove, /:mask-closable/)
  assert.match(remove, /<UiModal[\s\S]*?:busy="busy"/)
})

test('memory bar is Arco progress with a named bar', () => {
  const status = redis('RedisStatusCard.vue')
  assert.match(status, /<UiProgress[\s\S]*:percent="memoryRatio"[\s\S]*aria-label="内存使用"/)
  assert.match(status, /status\.used_memory \/ memoryLimit\.value/)
  assert.doesNotMatch(status, /<progress/)
})

test('redis status is loading/ok/error and write controls wait for ok', () => {
  const workspace = read('src/views/database/components/RedisWorkspace.vue')
  assert.match(workspace, /type RedisState = 'loading' \| 'ok' \| 'error'/)
  assert.match(workspace, /const statusState = computed<RedisState>/)
  assert.match(workspace, /if \(statusLoading\.value\) return 'loading'/)
  assert.match(workspace, /if \(statusError\.value\) return 'error'/)
  assert.match(workspace, /return status\.value \? 'ok' : 'loading'/)
  assert.match(workspace, /const serviceReady = computed\(\(\) => statusState\.value === 'ok'\)/)
  assert.match(workspace, /状态: 检查中…/)
  assert.match(workspace, /状态: 正常/)
  assert.match(workspace, /状态: 异常/)
  assert.match(workspace, /:disabled="!serviceReady"[\s\S]*?@click="openCreateKey"[\s\S]*?添加Key/)
  assert.match(workspace, /:disabled="!serviceReady" @click="flushOpen = true"/)
  assert.match(workspace, /:service-ready="serviceReady"/)
  assert.match(workspace, /!status && statusState === 'error'[\s\S]*?kind="error"/)

  const keyspace = read('src/views/database/components/redis/RedisKeyWorkspace.vue')
  assert.match(keyspace, /serviceReady\?: boolean/)
  assert.match(keyspace, /props\.serviceReady && bulkKeyNames\.value\.length > 0/)
  assert.match(keyspace, /:can-write="serviceReady"/)
  assert.match(keyspace, /:disabled="!serviceReady"/)
  assert.match(keyspace, /if \(!props\.serviceReady\) return/)

  const table = read('src/views/database/components/redis/RedisKeyTable.vue')
  assert.match(table, /canWrite\?: boolean/)
  assert.match(table, /kind: 'error' as const/)
  assert.match(table, /reason: props\.scanError/)
  assert.match(table, /:disabled="!canWrite"/)
  assert.match(table, /:aria-label="`编辑 key \$\{record\.key\}`"/)

  const backups = read('src/views/database/components/redis/RedisBackupsDialog.vue')
  assert.match(backups, /serviceReady\?: boolean/)
  assert.match(backups, /const error = ref\(''\)/)
  assert.match(backups, /v-if="error"[\s\S]*?kind="error"/)
  assert.match(backups, /:disabled="!serviceReady \|\| !!deleting"/)
})

test('redis key, remote and bulk forms use UiForm rules and field errors', () => {
  const keyDialog = redis('RedisKeyDialog.vue')
  assert.match(keyDialog, /<UiForm[^>]*ref="formRef"[^>]*:model="formModel"[^>]*:rules="rules"/)
  for (const field of ['key', 'type', 'ttlCustom', 'valueText']) {
    assert.match(keyDialog, new RegExp(`<UiFormItem[\\s\\S]*?field="${field}"`))
  }
  assert.match(keyDialog, /parseTtl\(ttlOption\.value, ttlCustom\.value\)\.issue/)
  assert.match(keyDialog, /parseKeyValue\(type\.value, valueText\.value\)\.issue/)
  assert.match(keyDialog, /if \(await formRef\.value\?\.validate\(\)\) return/)
  assert.match(keyDialog, /formRef\.value\?\.clearValidate\(\)/)

  const remote = redis('RedisRemoteDialog.vue')
  assert.match(remote, /<UiForm ref="formRef"[^>]*:model="formModel"[^>]*:rules="rules"/)
  for (const field of ['connId', 'connName', 'connHost', 'connPort', 'connPassword']) {
    assert.match(remote, new RegExp(`<UiFormItem[\\s\\S]*?field="${field}"`))
  }
  assert.match(remote, /idIssue\.value \|\| undefined/)
  assert.match(remote, /portIssue\.value \|\| undefined/)
  assert.match(remote, /if \(await formRef\.value\?\.validate\(\)\) return/)
  assert.match(remote, /formRef\.value\?\.clearValidate\(\)/)
  assert.match(remote, /const loadError = ref\(''\)/)
  assert.match(remote, /role="alert"/)

  const bulk = redis('RedisBulkExpireDialog.vue')
  assert.match(bulk, /<UiForm ref="formRef"[^>]*:model="formModel"[^>]*:rules="rules"/)
  assert.match(bulk, /<UiFormItem[\s\S]*?field="ttlCustom"/)
  assert.match(bulk, /ttl\.value\.issue \|\| undefined/)
  assert.match(bulk, /if \(await formRef\.value\?\.validate\(\)\) return/)
  assert.match(bulk, /formRef\.value\?\.clearValidate\(\)/)
})

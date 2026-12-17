// Contract checks for the dense database work surface. They keep the page from
// drifting back to a server rail plus nested cards while the backend contracts
// stay unchanged.
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import test from 'node:test'
import { fileURLToPath } from 'node:url'
import ts from 'typescript'

const root = join(dirname(fileURLToPath(import.meta.url)), '..')
const read = (path) => readFileSync(join(root, path), 'utf8')

test('database page is a single-instance engine workspace at full height', () => {
  const page = read('src/views/database/index.vue')

  assert.match(page, /<PageShell fill class="database-page">/)
  // The page itself owns the height chain; the workspace and cards own their scroll.
  assert.match(
    page,
    /\.database-page \{[\s\S]*?height: 100%;[\s\S]*?min-height: 0;[\s\S]*?overflow: hidden;/,
  )
  assert.match(
    page,
    /\.workspace \{[\s\S]*?flex: 1 1 auto;[\s\S]*?min-height: 0;/,
  )
  assert.doesNotMatch(page, /:deep\(\.ui-page-tabs|:deep\(\.ui-tab-panel/)
  assert.doesNotMatch(page, /UiPageTabs/)

  // Option 1: one horizontal engine menu, then the selected engine's own program
  // card or install guide. There is no server rail and no second instance picker.
  assert.match(page, /<EngineMenu[\s\S]*?:selected="selectedEngine"[\s\S]*?:statuses="engineStatus"/)
  assert.match(
    page,
    /<ProgramCards[\s\S]*?ref="programRef"[\s\S]*?:program="activeProgram"[\s\S]*?@changed="onProgramChanged"/,
  )
  assert.match(page, /@goto-appstore="router\.push\('\/appstore'\)"/)
  assert.match(page, /programRef\?\.openAdmin\(\)/)

  // The managed program's linked server is the only embedded server row, and
  // the embedded surface never offers adoption from inside the workspace.
  assert.match(
    page,
    /<DatabaseServers[\s\S]*?ref="serversRef"[\s\S]*?embedded[\s\S]*?:filter-ids="\[activeProgram\.server_id\]"[\s\S]*?:show-adopt="false"/,
  )
  assert.doesNotMatch(page, /<details|<summary/)
  assert.doesNotMatch(page, /programServerIds/)
  assert.doesNotMatch(page, /advanceRef|advancedRef/)

  // Redis is the colocated engine in the same workspace; external connections
  // stay in the modal/install-guide flow instead of a primary adopt card.
  assert.match(page, /<RedisWorkspace[\s\S]*?v-show="selectedEngine === 'redis'"[\s\S]*?:active="selectedEngine === 'redis'"/)
  assert.match(page, /<ExternalConnectionsModal[\s\S]*?v-model:visible="externalOpen"/)
  assert.match(page, /<ServerAdoptDialog v-model:visible="adoptOpen"/)
  assert.match(page, /连接外部数据库/)
})

test('server selection is a compact picker and one toolbar, not a rail', () => {
  const panel = read('src/views/database/components/DatabaseServers.vue')
  const css = read('src/views/database/components/DatabaseServers.css')

  assert.match(panel, /<Toolbar v-if="!embedded" aria-label="数据库服务器工具栏">/)
  assert.doesNotMatch(panel, /server-list|server-item/)
  assert.match(panel, /class="instance-field"/)
  assert.match(panel, /class="select-wrap"/)

  // The category strip is the shared UiPageTabs, not a hand-written tablist:
  // the page owns the four keys and mounts one panel at a time, so a backup
  // poll inside a hidden category cannot keep running in the background.
  assert.match(
    panel,
    /<UiPageTabs[\s\S]*?v-model:active-key="tab"[\s\S]*?:items="detailTabs"[\s\S]*?:panels="false"/,
  )
  assert.match(
    panel,
    /const detailTabs = \[[\s\S]*?key: 'databases'[\s\S]*?key: 'users'[\s\S]*?key: 'backups'[\s\S]*?key: 'connection'/,
  )
  assert.match(panel, /<div class="tab-body">/)
  assert.match(panel, /<ServerDatabasePanel v-if="tab === 'databases'"/)
  assert.match(panel, /<ServerUsersPanel v-else-if="tab === 'users'"/)
  assert.match(panel, /<ServerBackupsPanel v-else-if="tab === 'backups'"/)
  assert.match(panel, /<ServerConnectionPanel v-else/)
  // Hand-written tab skin, roving focus and ARIA are gone with it.
  assert.doesNotMatch(panel, /class="sub-tab"|role="tablist"|onTabKeydown/)

  assert.match(css, /\.select-wrap > \*/)
  assert.match(css, /\.tab-body > \*/)
  assert.doesNotMatch(css, /\.sub-tab/)
})

test('database, account and backup panels own the remaining height', () => {
  const databases = read('src/views/database/components/ServerDatabasePanel.vue')
  const accounts = read('src/views/database/components/ServerUsersPanel.vue')
  const backups = read('src/views/database/components/ServerBackupList.vue')

  for (const source of [databases, accounts, backups]) {
    assert.match(source, /min-height: 0/)
    assert.match(source, /overflow: auto/)
  }
  assert.match(databases, /mobileColumns/)
  assert.match(databases, /scrollX/)
  assert.match(accounts, /mobileColumns/)
  assert.match(accounts, /<UiTable/)
  assert.match(accounts, /v-if="compact && record.host"/)
  assert.match(accounts, /align-items: flex-start/)
})

test('the four registry reads use the v1 database surface', () => {
  const api = read('src/api/database.ts')

  // The list, the single server, the server's schemas and a schema's backups
  // are the only database endpoints the agent serves read-only today.
  assert.match(api, /callV1<V1List<V1DatabaseServer>>\('\/api\/v1\/database\/servers'\)/)
  assert.match(
    api,
    /callV1<V1DatabaseServer>\(\s*`\/api\/v1\/database\/servers\/\$\{encodeURIComponent\(id\)\}`/,
  )
  assert.match(
    api,
    /\/api\/v1\/database\/servers\/\$\{encodeURIComponent\(id\)\}\/databases/,
  )
  assert.match(
    api,
    /\/api\/v1\/database\/databases\/\$\{encodeURIComponent\(databaseId\)\}\/backups/,
  )
  // P9-2 sends detail work to phpMyAdmin: the SQL-facing catalogue helpers
  // (a schema tree, a row preview, an ad-hoc query) must not come back.
  assert.doesNotMatch(api, /export (?:async )?function (?:databaseSchema|previewTable|queryDatabase)\b/)

  // The envelope is unwrapped and a 200 carrying ok:false stays an error; the
  // ETag of a single read comes back on the mapped row.
  assert.match(api, /body\.ok !== true/)
  assert.match(api, /body\?\.error\?\.code \?\? 'internal'/)
  assert.match(api, /response\.headers\.get\('ETag'\)/)

  // v1 names engines after the product; the page and the legacy routes still
  // speak mysql/postgres.
  assert.match(api, /if \(engine === 'mariadb'\) return 'mysql'/)
  assert.match(api, /if \(engine === 'postgresql'\) return 'postgres'/)
  assert.match(api, /auth_mode: server\.has_secret \? 'secret' : 'socket'/)
})

test('the six registry writes use the v1 database surface with preconditions', () => {
  const api = read('src/api/database.ts')

  // Adoption, unregister and the schema/backup mutations are v1; the old
  // panel write routes are no longer called for these six.
  assert.match(
    api,
    /export async function adoptDatabaseServer[\s\S]*?callV1Write<V1DatabaseServer>\(\s*'\/api\/v1\/database\/servers',\s*'POST'/,
  )
  assert.match(api, /if \(engine === 'mysql'\) return 'mariadb'/)
  assert.match(api, /if \(engine === 'postgres'\) return 'postgresql'/)
  assert.match(api, /name: input\.id/)
  assert.doesNotMatch(api, /fetch\('\/api\/database\/servers'/)

  // A server delete is conditional and repeats the id: the row's ETag is
  // reused when the caller has it, otherwise read once first.
  assert.match(
    api,
    /export async function unregisterDatabaseServer[\s\S]*?serverPrecondition\(id, server\)[\s\S]*?headers: \{ 'If-Match': etag \}/,
  )
  assert.match(
    api,
    /\/api\/v1\/database\/servers\/\$\{encodeURIComponent\(id\)\}\?\$\{query\.toString\(\)\}/,
  )
  assert.match(api, /return version > 0 \? `"db:\$\{server\.id\}:\$\{version\}"` : ''/)
  assert.match(api, /const etag = serverETag\(await getDatabaseServer\(id\)\)/)

  // A schema create is a name-only POST; a schema delete resolves the v1 id
  // from the legacy name and sends the parent server's If-Match.
  assert.match(
    api,
    /export async function createServerDatabase[\s\S]*?callV1Write<V1Database>\(\s*`\/api\/v1\/database\/servers\/\$\{encodeURIComponent\(id\)\}\/databases`,\s*'POST'/,
  )
  assert.match(
    api,
    /export async function deleteServerDatabase[\s\S]*?findServerDatabase\(id, name\)[\s\S]*?new URLSearchParams\(\{ confirm: databaseId \}\)[\s\S]*?headers: \{ 'If-Match': etag \}/,
  )
  assert.match(api, /再次输入|目录里没有名为/)

  // Backup create and delete resolve their schema/backup ids; the backup
  // delete's confirm is its own id and carries no If-Match.
  assert.match(
    api,
    /export async function createServerDatabaseBackup[\s\S]*?callV1Write<V1DatabaseBackup>\(\s*`\/api\/v1\/database\/databases\/\$\{encodeURIComponent\(databaseId\)\}\/backups`,\s*'POST'/,
  )
  assert.match(
    api,
    /export async function deleteServerDatabaseBackup[\s\S]*?findServerDatabaseBackup\(databaseId, backup\)[\s\S]*?new URLSearchParams\(\{ confirm: backupId \}\)[\s\S]*?\/api\/v1\/database\/backups\/\$\{encodeURIComponent\(backupId\)\}\?\$\{query\.toString\(\)\}/,
  )
  assert.match(api, /response\.status === 204/)
  assert.match(api, /body\.ok !== true/)
})

test('restore and download use the v1 backup byte routes', () => {
  const api = read('src/api/database.ts')

  // The restore is a v1 202 carrying one job id; the page's legacy `job` field
  // reports it queued. Both the path and confirm address the backup id.
  assert.match(
    api,
    /export async function restoreServerDatabaseBackup[\s\S]*?callV1Write<\{ job_id: string \}>\(\s*`\/api\/v1\/database\/backups\/\$\{encodeURIComponent\(backupId\)\}\/restore`,\s*'POST'/,
  )
  assert.match(api, /\{ confirm: backupId \}/)
  assert.match(api, /return \{ job: \{ id: data\.job_id, status: 'queued' \} \}/)
  assert.match(api, /findServerDatabaseBackup\(databaseId, backup\)/)

  // The archive is addressed by id; the old name-shaped URL is gone.
  assert.match(api, /export function serverDatabaseBackupDownloadURL\(backupId: string\): string/)
  assert.match(
    api,
    /return `\/api\/v1\/database\/backups\/\$\{encodeURIComponent\(backupId\)\}\/download`/,
  )
  assert.doesNotMatch(
    api,
    /\/api\/database\/servers\/\$\{encodeURIComponent\(id\)\}\/databases\/\$\{encodeURIComponent\(database\)\}\/backups\//,
  )
})

test('users, grants and password use the v1 account routes', () => {
  const api = read('src/api/database.ts')

  // Accounts are engine objects, not registry rows; every call is v1 and the
  // BFF proxies it to the server's stored admin session.
  assert.match(
    api,
    /export async function listServerUsers[\s\S]*?callV1<V1List<V1DatabaseUser>>\(\s*`\/api\/v1\/database\/servers\/\$\{encodeURIComponent\(id\)\}\/users\$\{suffix\}`/,
  )
  assert.match(
    api,
    /export async function createServerUser[\s\S]*?callV1Write<V1DatabaseUser>\(\s*`\/api\/v1\/database\/servers\/\$\{encodeURIComponent\(id\)\}\/users`,\s*'POST'/,
  )
  assert.match(
    api,
    /export async function deleteServerUser[\s\S]*?`\/api\/v1\/database\/servers\/\$\{encodeURIComponent\(id\)\}\/users\/\$\{encodeURIComponent\(user\)\}\?\$\{query\.toString\(\)\}`/,
  )
  assert.match(
    api,
    /export async function listServerUserGrants[\s\S]*?callV1<V1List<string>>\([\s\S]*?\/users\/\$\{encodeURIComponent\(user\)\}\/grants\$\{suffix\}/,
  )
  assert.match(
    api,
    /export async function grantServerUser[\s\S]*?callV1Write<unknown>\(\s*`\/api\/v1\/database\/servers\/\$\{encodeURIComponent\(id\)\}\/users\/\$\{encodeURIComponent\(user\)\}\/grants`,\s*'POST'/,
  )
  // A revoke is a v1 DELETE whose confirm repeats "user@database".
  assert.match(
    api,
    /export async function revokeServerUser[\s\S]*?const confirm = typed\.includes\('@'\) \? typed : `\$\{user\}@\$\{input\.database\}`[\s\S]*?'DELETE'/,
  )
  assert.match(
    api,
    /export async function setServerUserPassword[\s\S]*?callV1Write<unknown>\(\s*`\/api\/v1\/database\/servers\/\$\{encodeURIComponent\(id\)\}\/users\/\$\{encodeURIComponent\(user\)\}\/password`,\s*'PUT'/,
  )

  // The old panel route is no longer used by any call.
  assert.doesNotMatch(api, /\/api\/database\/servers\/\$\{encodeURIComponent\(id\)\}\/users/)
})

test('the retired panel database helpers are gone', () => {
  const api = read('src/api/database.ts')

  // P7 removed the panel database module: no call may target its old routes.
  assert.doesNotMatch(api, /\/api\/database\//)
  assert.doesNotMatch(
    api,
    /export (?:async )?function (?:registerDatabase|unregisterDatabase|listDatabases|listDatabaseTrash|restoreDatabase|purgeDatabase|previewTable|queryDatabase|setQueryEnabled|databaseManagement|enableDatabaseManagement|enableManagementAuto|disableDatabaseManagement|listDatabaseBackups|createDatabaseBackup|approveDatabaseRestore|restoreDatabaseBackup|approveDatabaseClone|cloneDatabaseBackup|approveDatabaseImport|importDatabaseFile|listDatabaseUsers|approveDatabaseUserCreate|createDatabaseUser|dropDatabaseUser|approveDatabaseUserDrop|listDatabaseGrants|approveDatabasePassword|changeDatabasePassword|approveDatabaseGrant|applyDatabaseGrant|listDatabaseCatalog|approveCatalogCreate|createCatalog|approveCatalogDrop|dropCatalog|databaseHint|testConnection|composeRemoteDSN|remoteDSNHost)\b/,
  )
  assert.doesNotMatch(
    api,
    /export interface (?:DatabaseSource|DatabaseList|DatabaseResult|RegisterDatabaseInput|DatabaseManagement|DatabaseBackup|DatabaseBackups|DatabaseTrash|DatabaseTrashEntry|DatabaseUsers|NewDatabaseUser|NewDatabaseUserApproval|DatabaseAccount|DatabaseGrants|DatabaseCatalog|DatabaseCatalogEntry|DatabaseGrantInput|ProbeInput|ProbeResult|RemoteDSNParts)\b/,
  )

  // P9-2 M-4 keeps only the new v1 transfer helpers: a schema/instance export
  // and an id-addressed backup delete. They must address the v1 surface, never
  // the retired panel SQL-editor routes above.
  assert.match(api, /export async function exportServerDatabase/)
  assert.match(api, /export async function exportServerInstance/)
  assert.match(api, /export async function importServerDatabase/)
  assert.match(api, /export async function deleteDatabaseBackup/)
  assert.doesNotMatch(api, /\/api\/database\/servers\/\$\{encodeURIComponent\(id\)\}\/export/)
})

test('the database views hand v1 ids and validators to the writes', () => {
  const backups = read('src/views/database/components/ServerBackupList.vue')
  const databases = read('src/views/database/components/ServerDatabasePanel.vue')
  const unregister = read('src/views/database/components/ServerUnregisterDialog.vue')

  assert.match(
    backups,
    /createServerDatabaseBackup\(\s*props\.server\.id,\s*props\.database\.name,\s*'',\s*props\.database,/,
  )
  assert.match(backups, /deleteServerDatabaseBackup\([\s\S]*?props\.database,\s*b,/)
  // The byte half passes the catalogue row so restore and download can address
  // the backup by its v1 id instead of its name.
  assert.match(backups, /restoreServerDatabaseBackup\([\s\S]*?props\.database,\s*b,/)
  assert.match(backups, /serverDatabaseBackupDownloadURL\(b\.id\)/)
  assert.match(databases, /deleteServerDatabase\([\s\S]*?props\.server,\s*db,/)
  assert.match(unregister, /unregisterDatabaseServer\(server\.id, server\.id, server\)/)
  assert.doesNotMatch(unregister, /result\.warnings/)
})

// The source checks above pin the routes; these runtime checks pin the names
// that the legacy call sites still pass. The module is transpiled in memory so
// the test can stub fetch and observe the exact wire request.
const originalFetch = globalThis.fetch

function jsonResponse(data, { status = 200, etag = '' } = {}) {
  return {
    ok: status >= 200 && status < 300,
    status,
    statusText: '',
    headers: { get: (name) => (name.toLowerCase() === 'etag' ? etag : null) },
    json: async () => ({ ok: true, data }),
  }
}

function errorResponse(status, code, message) {
  return {
    ok: false,
    status,
    statusText: message,
    headers: { get: () => null },
    json: async () => ({ error: { code, message } }),
  }
}

function emptyResponse(status = 204) {
  return {
    ok: true,
    status,
    statusText: '',
    headers: { get: () => null },
    json: async () => {
      throw new Error('204 has no body')
    },
  }
}

function serverData(overrides = {}) {
  return {
    id: 'srv',
    engine: 'mariadb',
    name: 'srv',
    listen: '',
    management_mode: 'adopted',
    version: '',
    resource_version: 3,
    has_secret: false,
    created_at: '2026-01-01T00:00:00Z',
    updated_at: '2026-01-01T00:00:00Z',
    ...overrides,
  }
}

async function loadDatabaseApi() {
  const errors = read('src/errors.ts')
  const api = read('src/api/database.ts').replace(/^import .* from '\.\.\/errors'\s*$/m, '')
  const { outputText } = ts.transpileModule(`${errors}\n${api}`, {
    compilerOptions: { module: ts.ModuleKind.ESNext, target: ts.ScriptTarget.ES2020 },
  })
  const url = `data:text/javascript;base64,${Buffer.from(outputText).toString('base64')}`
  return import(url)
}

test('adoptDatabaseServer maps the engine and keeps the response ETag', async () => {
  const api = await loadDatabaseApi()
  let call = null
  globalThis.fetch = async (url, init = {}) => {
    call = { url, init }
    return jsonResponse(serverData({ id: 'pg', engine: 'postgresql' }), {
      status: 201,
      etag: '"db:pg:1"',
    })
  }
  try {
    const server = await api.adoptDatabaseServer({
      id: 'pg',
      engine: 'postgres',
      dsn: 'postgres://u:p@db:5432/app',
      management_mode: 'adopted',
      confirm: 'pg',
    })
    assert.equal(call.url, '/api/v1/database/servers')
    assert.equal(call.init.method, 'POST')
    assert.equal(JSON.parse(call.init.body).engine, 'postgresql')
    assert.equal(server.engine, 'postgres')
    assert.equal(server.etag, '"db:pg:1"')
  } finally {
    globalThis.fetch = originalFetch
  }
})

test('deleteServerDatabase resolves the name and sends the parent validator', async () => {
  const api = await loadDatabaseApi()
  const calls = []
  globalThis.fetch = async (url, init = {}) => {
    calls.push({ url, init })
    if (calls.length === 1) {
      return jsonResponse({
        items: [
          {
            id: 'srv:app',
            server_id: 'srv',
            name: 'app',
            charset: 'utf8mb4',
            purpose: '',
            resource_version: 1,
            etag: '"dbserver:srv:app:1"',
          },
        ],
      })
    }
    if (calls.length === 2) return jsonResponse(serverData())
    return emptyResponse()
  }
  try {
    await api.deleteServerDatabase('srv', 'app', 'app')
    assert.equal(calls[0].url, '/api/v1/database/servers/srv/databases')
    assert.equal(calls[1].url, '/api/v1/database/servers/srv')
    assert.equal(calls[2].url, '/api/v1/database/databases/srv%3Aapp?confirm=srv%3Aapp')
    assert.equal(calls[2].init.method, 'DELETE')
    assert.equal(calls[2].init.headers['If-Match'], '"db:srv:3"')
  } finally {
    globalThis.fetch = originalFetch
  }
})

test('deleteServerDatabase reports a name that is not in the v1 catalogue', async () => {
  const api = await loadDatabaseApi()
  let calls = 0
  globalThis.fetch = async () => {
    calls += 1
    return jsonResponse({ items: [] })
  }
  try {
    await assert.rejects(
      api.deleteServerDatabase('srv', 'ghost', 'ghost'),
      (error) => error.code === 'database_not_found',
    )
    assert.equal(calls, 1)
  } finally {
    globalThis.fetch = originalFetch
  }
})

test('backup create and delete use the resolved schema and backup ids', async () => {
  const api = await loadDatabaseApi()
  const calls = []
  globalThis.fetch = async (url, init = {}) => {
    calls.push({ url, init })
    if (calls.length === 1) {
      return jsonResponse({
        id: 'bk_9',
        database_id: 'srv:app',
        name: 'nightly',
        path: '/backups/bk_9.sql.gz',
        size_bytes: 0,
        sha256: '',
        state: 'queued',
        created_at: '2026-01-01T00:00:00Z',
      }, { status: 201 })
    }
    if (calls.length === 2) {
      return jsonResponse({
        items: [
          {
            id: 'srv:app',
            server_id: 'srv',
            name: 'app',
            charset: '',
            purpose: '',
            resource_version: 1,
            etag: '"dbserver:srv:app:1"',
          },
        ],
      })
    }
    if (calls.length === 3) {
      return jsonResponse({
        items: [
          {
            id: 'bk_9',
            database_id: 'srv:app',
            name: 'nightly',
            path: '/backups/bk_9.sql.gz',
            size_bytes: 0,
            sha256: '',
            state: 'queued',
            created_at: '2026-01-01T00:00:00Z',
          },
        ],
      })
    }
    return emptyResponse()
  }
  try {
    const created = await api.createServerDatabaseBackup(
      'srv',
      'app',
      'nightly',
      { id: 'srv:app', name: 'app' },
    )
    assert.equal(calls[0].url, '/api/v1/database/databases/srv%3Aapp/backups')
    assert.deepEqual(JSON.parse(calls[0].init.body), { name: 'nightly' })
    assert.equal(created.backup.backup_name, 'nightly')

    await api.deleteServerDatabaseBackup('srv', 'app', 'nightly', 'nightly')
    assert.equal(calls[1].url, '/api/v1/database/servers/srv/databases')
    assert.equal(calls[2].url, '/api/v1/database/databases/srv%3Aapp/backups')
    assert.equal(calls[3].url, '/api/v1/database/backups/bk_9?confirm=bk_9')
    assert.equal(calls[3].init.method, 'DELETE')
    assert.equal(calls[3].init.headers?.['If-Match'], undefined)
  } finally {
    globalThis.fetch = originalFetch
  }
})

test('restore sends the backup id as confirm and maps the 202 job', async () => {
  const api = await loadDatabaseApi()
  const calls = []
  globalThis.fetch = async (url, init = {}) => {
    calls.push({ url, init })
    return jsonResponse({ job_id: 'job_42' }, { status: 202 })
  }
  try {
    // With both rows at hand no catalogue read is needed.
    const { job } = await api.restoreServerDatabaseBackup(
      'srv',
      'app',
      'nightly',
      'app',
      { id: 'srv:app', name: 'app' },
      { id: 'bk_9', backup_name: 'nightly' },
    )
    assert.equal(calls.length, 1)
    assert.equal(calls[0].url, '/api/v1/database/backups/bk_9/restore')
    assert.equal(calls[0].init.method, 'POST')
    assert.deepEqual(JSON.parse(calls[0].init.body), { confirm: 'bk_9' })
    assert.deepEqual(job, { id: 'job_42', status: 'queued' })
  } finally {
    globalThis.fetch = originalFetch
  }
})

test('restore resolves the legacy names through the v1 catalogue', async () => {
  const api = await loadDatabaseApi()
  const calls = []
  const catalogue = {
    id: 'srv:app',
    server_id: 'srv',
    name: 'app',
    charset: '',
    purpose: '',
    resource_version: 1,
    etag: '',
  }
  const archive = {
    id: 'bk_9',
    database_id: 'srv:app',
    name: 'nightly',
    path: '/backups/bk_9.sql.gz',
    size_bytes: 0,
    sha256: '',
    state: 'ready',
    created_at: '2026-01-01T00:00:00Z',
  }
  globalThis.fetch = async (url, init = {}) => {
    calls.push({ url, init })
    if (calls.length === 1) return jsonResponse({ items: [catalogue] })
    if (calls.length === 2) return jsonResponse({ items: [archive] })
    return jsonResponse({ job_id: 'job_7' }, { status: 202 })
  }
  try {
    const { job } = await api.restoreServerDatabaseBackup('srv', 'app', 'nightly', 'app')
    assert.equal(calls[0].url, '/api/v1/database/servers/srv/databases')
    assert.equal(calls[1].url, '/api/v1/database/databases/srv%3Aapp/backups')
    assert.equal(calls[2].url, '/api/v1/database/backups/bk_9/restore')
    assert.deepEqual(JSON.parse(calls[2].init.body), { confirm: 'bk_9' })
    assert.equal(job.id, 'job_7')
  } finally {
    globalThis.fetch = originalFetch
  }
})

test('the download URL addresses the backup id on v1', async () => {
  const api = await loadDatabaseApi()
  assert.equal(
    api.serverDatabaseBackupDownloadURL('bk_9'),
    '/api/v1/database/backups/bk_9/download',
  )
  assert.equal(
    api.serverDatabaseBackupDownloadURL('bk/9'),
    '/api/v1/database/backups/bk%2F9/download',
  )
})

test('v1 error envelopes keep the agent code', async () => {
  const api = await loadDatabaseApi()
  globalThis.fetch = async () => errorResponse(412, 'version_conflict', 'stale version')
  try {
    await assert.rejects(
      api.unregisterDatabaseServer('srv', 'srv', { id: 'srv', etag: '"db:srv:1"' }),
      (error) => error.code === 'version_conflict',
    )
  } finally {
    globalThis.fetch = originalFetch
  }
})

test('listServerUsers unwraps the v1 account list and maps host/role', async () => {
  const api = await loadDatabaseApi()
  const calls = []
  globalThis.fetch = async (url, init = {}) => {
    calls.push({ url, init })
    return jsonResponse({
      items: [
        { user: 'app', host: '%', role: '' },
        { user: 'pg_admin', role: 'superuser' },
        { user: 'pg_nologin', role: 'role' },
      ],
    })
  }
  try {
    const { users } = await api.listServerUsers('srv')
    assert.equal(calls[0].url, '/api/v1/database/servers/srv/users')
    assert.equal(users[0].name, 'app')
    assert.equal(users[0].host, '%')
    assert.equal(users[0].super, false)
    assert.equal(users[0].can_login, undefined)
    assert.equal(users[1].host, undefined)
    assert.equal(users[1].super, true)
    assert.equal(users[1].can_login, true)
    assert.equal(users[2].super, false)
    assert.equal(users[2].can_login, false)

    await api.listServerUsers('srv', 'app')
    assert.equal(calls[1].url, '/api/v1/database/servers/srv/users?database=app')
  } finally {
    globalThis.fetch = originalFetch
  }
})

test('createServerUser posts the v1 body and maps the 201 account', async () => {
  const api = await loadDatabaseApi()
  let call = null
  globalThis.fetch = async (url, init = {}) => {
    call = { url, init }
    return jsonResponse({ user: 'app', host: '%', role: 'login' }, { status: 201 })
  }
  try {
    const account = await api.createServerUser('srv', {
      user: 'app',
      host: '%',
      password: 'secret123',
    })
    assert.equal(call.url, '/api/v1/database/servers/srv/users')
    assert.equal(call.init.method, 'POST')
    assert.deepEqual(JSON.parse(call.init.body), {
      user: 'app',
      host: '%',
      password: 'secret123',
    })
    assert.equal(account.name, 'app')
    assert.equal(account.host, '%')
    assert.equal(account.can_login, true)
  } finally {
    globalThis.fetch = originalFetch
  }
})

test('deleteServerUser accepts the v1 204 and sends host plus confirm', async () => {
  const api = await loadDatabaseApi()
  let call = null
  globalThis.fetch = async (url, init = {}) => {
    call = { url, init }
    return emptyResponse()
  }
  try {
    await api.deleteServerUser('srv', 'app', '%', 'app')
    assert.equal(call.url, '/api/v1/database/servers/srv/users/app?host=%25&confirm=app')
    assert.equal(call.init.method, 'DELETE')
  } finally {
    globalThis.fetch = originalFetch
  }
})

test('listServerUserGrants maps the v1 string items onto raw grants', async () => {
  const api = await loadDatabaseApi()
  let call = null
  const grants = [
    'GRANT SELECT ON `app`.* TO `app`@`%`',
    'GRANT INSERT, UPDATE ON `app`.* TO `app`@`%`',
  ]
  globalThis.fetch = async (url, init = {}) => {
    call = { url, init }
    return jsonResponse({ items: grants })
  }
  try {
    const result = await api.listServerUserGrants('srv', 'app', '%', 'app')
    assert.equal(
      call.url,
      '/api/v1/database/servers/srv/users/app/grants?host=%25&database=app',
    )
    assert.equal(result.user.name, 'app')
    assert.equal(result.user.host, '%')
    assert.deepEqual(result.grants, grants.map((raw) => ({ scope: '', raw })))
  } finally {
    globalThis.fetch = originalFetch
  }
})

test('grant, revoke and password send the v1 methods and bodies', async () => {
  const api = await loadDatabaseApi()
  const calls = []
  globalThis.fetch = async (url, init = {}) => {
    calls.push({ url, init })
    return emptyResponse()
  }
  try {
    await api.grantServerUser('srv', 'app', {
      host: '%',
      database: 'app',
      privileges: ['SELECT', 'INSERT'],
    })
    assert.equal(calls[0].url, '/api/v1/database/servers/srv/users/app/grants')
    assert.equal(calls[0].init.method, 'POST')
    assert.deepEqual(JSON.parse(calls[0].init.body), {
      user: 'app',
      host: '%',
      database: 'app',
      privileges: ['SELECT', 'INSERT'],
    })

    // The operator typed the bare account name; v1's revoke confirm repeats
    // "user@database".
    await api.revokeServerUser('srv', 'app', {
      host: '%',
      database: 'app',
      privileges: ['SELECT'],
      confirm: 'app',
    })
    assert.equal(calls[1].url, '/api/v1/database/servers/srv/users/app/grants')
    assert.equal(calls[1].init.method, 'DELETE')
    assert.deepEqual(JSON.parse(calls[1].init.body), {
      user: 'app',
      host: '%',
      database: 'app',
      privileges: ['SELECT'],
      confirm: 'app@app',
    })

    await api.setServerUserPassword('srv', 'app', '%', 'newsecret1', 'app')
    assert.equal(calls[2].url, '/api/v1/database/servers/srv/users/app/password')
    assert.equal(calls[2].init.method, 'PUT')
    assert.deepEqual(JSON.parse(calls[2].init.body), {
      host: '%',
      password: 'newsecret1',
      confirm: 'app',
    })
  } finally {
    globalThis.fetch = originalFetch
  }
})

// --- C1 safety regressions -------------------------------------------------

test('database panels separate load errors from genuine empty states', () => {
  const servers = read('src/views/database/components/DatabaseServers.vue')
  assert.match(servers, /v-else-if="error && !visibleServers\.length"/)
  assert.match(servers, /v-if="error && visibleServers\.length"/)
  assert.doesNotMatch(servers, /v-else-if="error"\s/)

  for (const [file, rows] of [
    ['ServerDatabasePanel.vue', 'databases'],
    ['ServerUsersPanel.vue', 'users'],
  ]) {
    const source = read(`src/views/database/components/${file}`)
    assert.match(source, new RegExp(`v-if="error && ${rows}\\.length"`))
    assert.match(source, /<EmptyState\s+v-if="error"\s+kind="error"/)
    assert.match(source, /let loadToken = 0/)
    assert.match(source, /if \(token !== loadToken\) return/)
  }

  for (const [file, rows] of [
    ['ServerBackupsPanel.vue', 'databases'],
    ['ServerBackupList.vue', 'backups'],
  ]) {
    const source = read(`src/views/database/components/${file}`)
    assert.match(source, new RegExp(`v-if="error && ${rows}\\.length"`))
    assert.match(source, /kind="error"/)
  }
  const instances = read('src/views/database/components/ServerInstanceBackups.vue')
  assert.match(instances, /v-if="error && backups\.length"/)
  assert.match(instances, /kind="error"/)
  assert.match(instances, /if \(token !== loadToken\) return/)
})

test('database import blocks accidental close while uploading and aborts the transfer', () => {
  const panel = read('src/views/database/components/DatabaseTransferPanel.vue')
  assert.match(panel, /:busy="importing"/)
  assert.match(panel, /let uploadController: AbortController \| null = null/)
  assert.match(panel, /const controller = new AbortController\(\)/)
  assert.match(panel, /controller\.signal,/)
  assert.match(panel, /function abortUpload\(\)/)
  assert.match(panel, /uploadController\?\.abort\(\)/)
  assert.match(panel, /@cancel="closeImport"/)
  assert.match(panel, /function closeImport\(\) \{\s*if \(importing\.value\) return/)
  assert.match(panel, /disposed = true/)
  assert.match(panel, /const target = props\.database/)
  assert.match(panel, /importServerDatabase\(target\.id, uploaded\.path, confirmName\)/)
  assert.match(panel, /:busy="scheduling"/)
  assert.match(panel, /function closeSchedule\(\) \{\s*if \(scheduling\.value\) return/)

  const job = read('src/views/database/components/databaseImportJob.ts')
  assert.match(job, /onBeforeUnmount\(stop\)/)
  assert.match(job, /window\.clearInterval\(timer\)/)
  assert.match(job, /export function useDatabaseImportJob/)
})

test('instance backup delete asks for the visible backup name but sends the real id', () => {
  const panel = read('src/views/database/components/ServerInstanceBackups.vue')
  assert.match(panel, /const deleteExpected = computed\(\(\) =>[\s\S]*?backup_name/)
  assert.match(panel, /<UiTypedConfirm[\s\S]*?:expected="deleteExpected"/)
  assert.match(panel, /deleteDatabaseBackup\(b\.id, b\.id\)/)
  assert.doesNotMatch(panel, /deleteConfirm/)
  assert.doesNotMatch(panel, /输入备份 ID/)
  const list = read('src/views/database/components/ServerBackupList.vue')
  assert.match(list, /const deleteExpected = computed\(\(\) => deleteTarget\.value\?\.backup_name \?\? ''\)/)
  assert.match(list, /<UiTypedConfirm[\s\S]*?:expected="deleteExpected"/)
  assert.match(
    list,
    /deleteServerDatabaseBackup\([\s\S]*?b\.backup_name,\s*b\.backup_name,\s*props\.database,\s*b,/,
  )
})

test('database typed confirmations use UiTypedConfirm and busy close guards', () => {
  for (const file of [
    'ServerUnregisterDialog.vue',
    'ProgramUninstallDialog.vue',
    'ServerBackupList.vue',
    'ServerInstanceBackups.vue',
    'ServerDatabasePanel.vue',
    'ServerUsersPanel.vue',
  ]) {
    const source = read(`src/views/database/components/${file}`)
    assert.match(source, /UiTypedConfirm/)
    assert.doesNotMatch(source, /:mask-closable|:esc-to-close|:on-before-cancel/)
  }
  const unregister = read('src/views/database/components/ServerUnregisterDialog.vue')
  assert.match(unregister, /:expected="expected"/)
  assert.match(unregister, /:busy="busy"/)
  assert.match(unregister, /unregisterDatabaseServer\(server\.id, server\.id, server\)/)

  const uninstall = read('src/views/database/components/ProgramUninstallDialog.vue')
  assert.match(uninstall, /:expected="program\.id"/)
  assert.match(uninstall, /:busy="busy"/)
  assert.match(uninstall, /<UiSwitch v-model="keepData"/)

  for (const [file, busy] of [
    ['ServerAdoptDialog.vue', 'busy'],
    ['ProgramAdminConnectionDialog.vue', 'busy'],
    ['ServerRootPasswordDialog.vue', 'busy'],
    ['ServerUserPasswordDialog.vue', 'busy'],
    ['ServerUserCreateDialog.vue', 'busy'],
    ['ServerUserGrantDialog.vue', '!!busy'],
    ['DatabaseTransferPanel.vue', 'importing'],
    ['redis/RedisDeleteDialog.vue', 'busy'],
    ['redis/RedisBackupsDialog.vue', 'creating || !!deleting'],
    ['redis/RedisRemoteDialog.vue', 'submitting || !!deleting'],
    ['redis/RedisKeyDialog.vue', 'submitting'],
    ['redis/RedisBulkExpireDialog.vue', 'busy'],
  ]) {
    const source = read(`src/views/database/components/${file}`)
    assert.match(source, new RegExp(`:busy="${busy.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')}"`))
    assert.doesNotMatch(source, /:mask-closable/)
  }
})

// The site list is intentionally one flat work surface: a header, one KPI line,
// the category strip, one toolbar and one table. These guards keep a later
// iteration from re-adding the big stats card, the nginx banner, or a second
// toolbar — and pin the cells that answer in days and counts instead of tags.

import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import test from 'node:test'
import { fileURLToPath } from 'node:url'
import ts from 'typescript'

const root = join(dirname(fileURLToPath(import.meta.url)), '..')
const read = (path) => readFileSync(join(root, path), 'utf8')

// format.ts holds the list's arithmetic and only imports types, so the real
// module runs here with no bundler and no fake clock-free assertions.
async function loadFormat() {
  const source = read('src/views/site/format.ts')
  const { outputText } = ts.transpileModule(source, {
    compilerOptions: { module: ts.ModuleKind.ESNext, target: ts.ScriptTarget.ES2020 },
  })
  assert.doesNotMatch(outputText, /^\s*import\s/m)
  const url = `data:text/javascript;base64,${Buffer.from(outputText).toString('base64')}`
  return import(url)
}

test('site page is header + KPI row + runtime tabs + one toolbar + one table', () => {
  const index = read('src/views/site/index.vue')
  const panel = read('src/views/site/components/SiteListPanel.vue')

  // The deleted strips stay deleted: the counts are one compact line inside
  // #before, above the categories, not a card and not a banner.
  assert.doesNotMatch(index, /SiteStatsStrip|NginxStatusStrip/)
  assert.match(panel, /description="管理站点、证书与备份"/)
  assert.match(panel, /<template #before>[\s\S]*?class="site-kpi"[\s\S]*?<UiPageTabs/)
  for (const label of ['站点总数', 'HTTPS', '30 天内到期', 'nginx']) {
    assert.match(panel, new RegExp(label), `KPI row must answer ${label}`)
  }
  // nginx readiness lives in the KPI line; a second chip in the page header
  // would be the same answer twice.
  assert.doesNotMatch(panel, /<template #extra>/)
  // The strip filters the table below it; it must not reach into the wrapper to
  // hide panels it does not use.
  assert.match(panel, /:panels="false"/)
  assert.doesNotMatch(panel, /:deep\(\.ui-page-tabs|:deep\(\.ui-tab-panel/)
  assert.match(panel, /<template #toolbar-start>[\s\S]*?新建站点[\s\S]*?回收站/)
  assert.doesNotMatch(panel, /<Toolbar/)
})

test('site row states runtime, nginx and HTTPS as separate tags', () => {
  const panel = read('src/views/site/components/SiteListPanel.vue')
  const state = panel.slice(panel.indexOf('<template #state='), panel.indexOf('<template #root='))

  assert.match(state, /<UiTag size="small" color="gray">\{\{ runtimeLabel\(record\.runtime\) \}\}<\/UiTag>/)
  assert.match(state, /nginxStateLabel\(record\.nginx_state\)/)
  assert.match(state, /record\.tls \? 'HTTPS' : 'HTTP'/)
})

test('cert and backup cells answer in days and counts', () => {
  const panel = read('src/views/site/components/SiteListPanel.vue')
  const cell = (name) => {
    const match = panel.match(
      new RegExp(`<template #${name}="\\{ record \\}">[\\s\\S]*?</template>`),
    )
    assert.ok(match, `#${name} cell must exist`)
    return match[0]
  }

  // The text is the answer; a tone alone would leave the operator counting
  // nothing. Both cells carry the title that explains a dash.
  for (const [name, fn] of [['cert', 'siteCertCell'], ['backup', 'siteBackupCell']]) {
    const body = cell(name)
    assert.match(body, new RegExp(`\\{\\{ ${fn}\\(extras\\[record\\.id\\]\\)\\.text \\}\\}`))
    assert.match(body, new RegExp(`:title="${fn}\\(extras\\[record\\.id\\]\\)\\.title"`))
  }
})

test('list arithmetic: days, counts and an unknown aggregate', async () => {
  const format = await loadFormat()
  const now = Math.floor(Date.now() / 1000)
  const day = 86_400

  // A missing aggregate is a dash with a reason, never a zero.
  const unknown = format.siteCertCell(undefined)
  assert.equal(unknown.text, '—')
  assert.equal(unknown.tone, 'neutral')
  assert.match(unknown.title, /没有返回/)

  assert.equal(format.siteCertCell({ backup_count: 0 }).text, '无证书')
  assert.deepEqual(
    (({ text, tone }) => ({ text, tone }))(
      format.siteCertCell({ backup_count: 0, cert_not_after: now + 3 * day }),
    ),
    { text: '剩余 3 天', tone: 'danger' },
  )
  assert.equal(
    format.siteCertCell({ backup_count: 0, cert_not_after: now + 20 * day }).tone,
    'warning',
  )
  assert.equal(
    format.siteCertCell({ backup_count: 0, cert_not_after: now + 90 * day }).text,
    '剩余 90 天',
  )
  assert.equal(
    format.siteCertCell({ backup_count: 0, cert_not_after: now - 2 * day }).text,
    '已过期 2 天',
  )

  assert.equal(format.siteBackupCell(undefined).text, '—')
  assert.equal(format.siteBackupCell({ backup_count: 0 }).text, '无备份')
  assert.equal(format.siteBackupCell({ backup_count: 3 }).text, '3 份')

  const unknownKpi = format.siteKpi([{ id: 'a', tls: true }], {}, { ok: true })
  assert.equal(unknownKpi.total, 1)
  assert.equal(unknownKpi.https, 1)
  assert.equal(unknownKpi.expiring, null, 'no aggregate is not "zero expiring"')
  assert.equal(unknownKpi.nginxReady, true)

  // A partial aggregate is not a total: one row without extras keeps the
  // expiring count a dash instead of reporting an undercount.
  assert.equal(
    format.siteKpi(
      [{ id: 'a', tls: true }, { id: 'b', tls: false }],
      { a: { backup_count: 1, cert_not_after: now + 5 * day } },
      { ok: true },
    ).expiring,
    null,
  )

  const kpi = format.siteKpi(
    [{ id: 'a', tls: true }, { id: 'b', tls: false }],
    {
      a: { backup_count: 1, cert_not_after: now + 5 * day },
      b: { backup_count: 0, cert_not_after: now + 120 * day },
    },
    { ok: false },
  )
  assert.equal(kpi.total, 2)
  assert.equal(kpi.https, 1)
  assert.equal(kpi.expiring, 1)
  assert.equal(kpi.nginxReady, false)
})

test('site table keeps probe in the overflow action, not its own column', () => {
  const panel = read('src/views/site/components/SiteListPanel.vue')

  assert.doesNotMatch(panel, /title: '探针'/)
  assert.match(panel, /key: 'probe'/)
  assert.match(panel, /key: 'settings', label: '设置'/)
  assert.match(panel, /<RowActions/)
})

test('site settings open in a dialog without unmounting the list', () => {
  const index = read('src/views/site/index.vue')
  const modal = read('src/views/site/components/SiteSettingsModal.vue')

  assert.match(index, /<SiteListPanel/)
  assert.match(index, /<SiteSettingsModal/)
  assert.doesNotMatch(index, /<SiteDetail/)
  assert.match(index, /query: \{ \.\.\.route\.query, id: site\.id, tab: 'overview' \}/)
  assert.match(index, /delete query\.id/)
  assert.match(index, /delete query\.tab/)

  assert.match(modal, /<UiModal/)
  assert.match(modal, /:width="1100"/)
  assert.match(modal, /height: '85vh'/)
  assert.match(modal, /class="settings-nav"/)
  assert.match(modal, /:active-key="active"/)
  assert.match(modal, /deleteSite\(/)
  assert.match(modal, /@click="emit\('probe', site\)"/)
})

test('site settings use one content header and a dense section rail', () => {
  const modal = read('src/views/site/components/SiteSettingsModal.vue')

  assert.doesNotMatch(modal, /settings-toolbar/)
  assert.doesNotMatch(modal, /settings-nav-caption/)
  assert.match(modal, /title: '基础信息'/)
  assert.match(modal, /class="settings-content-actions"/)
  assert.match(modal, /revealActiveNav/)
})

test('site category is a light tag under the site name', () => {
  const panel = read('src/views/site/components/SiteListPanel.vue')

  assert.match(panel, /<UiTag v-if="record\.category" size="small" color="gray">/)
})

// One function's source, from its declaration to the next export. The API file
// is the contract under test here, not the markup: certificates, backups,
// restore and clone all moved to the agent's v1 routes, so the panel's own
// /api/site backup routes must stay gone.
function functionBody(source, name) {
  const start = source.indexOf(`export async function ${name}`)
  assert.ok(start >= 0, `api/site.ts has no ${name}`)
  const end = source.indexOf('\nexport ', start + 1)
  return source.slice(start, end < 0 ? source.length : end)
}

test('site certificates, backups, restore and clone all call v1', () => {
  const api = read('src/api/site.ts')
  const v1 = /\/api\/v1\/sites\//

  for (const name of [
    'getSiteCertificate',
    'issueSiteCertificate',
    'saveSiteCertificateSettings',
    'deleteSiteCertificate',
    'listSiteBackups',
    'createSiteBackup',
    'deleteSiteBackup',
    'restoreSiteBackup',
    'cloneSiteBackup',
  ]) {
    assert.match(functionBody(api, name), v1, `${name} must call /api/v1/sites`)
  }
  // A renewal is the same v1 POST, so it names no path of its own.
  assert.match(functionBody(api, 'renewSiteCertificate'), /issueSiteCertificate\(/)

  // Restore and clone name the parent site and the backup in the path; v1
  // carries no panel backup route at all any more.
  for (const [name, action] of [
    ['restoreSiteBackup', 'restore'],
    ['cloneSiteBackup', 'clone'],
  ]) {
    const body = functionBody(api, name)
    // The literal path segment, not a regex: this asserts the parent site and
    // backup id are both encoded into the URL the browser sends.
    const path = '/backups/${encodeURIComponent(backupID)}/' + action
    assert.ok(body.includes(path), `${name} must POST .../backups/{backup_id}/${action}`)
  }
  assert.doesNotMatch(api, /\/api\/site\/backups\//)

  // Restore's body repeats the backup id in confirm; clone's body is the new
  // site's identity. Neither sends a site id as the confirmation.
  assert.match(functionBody(api, 'restoreSiteBackup'), /JSON\.stringify\(\{ confirm \}\)/)
  assert.match(functionBody(api, 'cloneSiteBackup'), /JSON\.stringify\(input\)/)
})

test('backup tab names the parent site on restore and clone', () => {
  const tab = read('src/views/site/components/BackupTab.vue')

  assert.match(tab, /restoreSiteBackup\(\s*props\.site\.id,\s*restoreTarget\.value\.id,/)
  assert.match(tab, /cloneSiteBackup\(props\.site\.id, cloneTarget\.value\.id, \{/)
  // v1 checks confirm against the backup id in the route, so the operator is
  // asked for that id rather than the site's.
  assert.match(tab, /restoreConfirm\.value\.trim\(\) !== restoreTarget\.value\.id/)
  assert.doesNotMatch(tab, /restoreSiteBackup\(restoreTarget\.value\.id,/)
  assert.doesNotMatch(tab, /cloneSiteBackup\(cloneTarget\.value\.id,/)
})

// P4d-6: the site's database bindings moved to the agent's v1 routes. The old
// panel route is gone, and the binding is the link row only (site, database,
// server, purpose, created_at), so the tab confirms an unbind with the id v1
// checks rather than a schema name the link never carries.
test('site database bindings call v1 and keep no legacy route', () => {
  const api = read('src/api/site.ts')

  for (const name of ['listSiteDatabases', 'bindSiteDatabase', 'unbindSiteDatabase']) {
    assert.match(functionBody(api, name), /\/api\/v1\/sites\//, `${name} must call /api/v1/sites`)
  }
  // The path only ever appeared inside a template literal, so the guard reads
  // it as a request target; the file's comment naming the retired route is not
  // a call.
  assert.doesNotMatch(api, /[`'"]\/api\/site\/sites\//)

  // The list unwraps {items} and maps each link row.
  assert.match(functionBody(api, 'listSiteDatabases'), /\.map\(mapSiteDatabase\)/)
  // The bind body is the v1 shape: database_id, server_id and the optional
  // purpose, sent verbatim because the input type already is that body.
  assert.match(functionBody(api, 'bindSiteDatabase'), /JSON\.stringify\(input\)/)

  // The unbind is the bodyless 204: confirm repeats the database id in the
  // query and the path names the same id.
  const unbind = functionBody(api, 'unbindSiteDatabase')
  assert.match(unbind, /databases\/\$\{encodeURIComponent\(databaseID\)\}/)
  assert.match(unbind, /confirm=\$\{encodeURIComponent\(confirm\)\}/)
  assert.match(unbind, /method: 'DELETE'/)
})

test('site database tab confirms an unbind with the database id', () => {
  const tab = read('src/views/site/components/SiteDatabasesTab.vue')

  assert.match(tab, /unbindSiteDatabase\(props\.site\.id, row\.database_id, /)
  assert.match(tab, /unbindConfirm\.value\.trim\(\) !== row\.database_id/)
  assert.match(tab, /unbindConfirm\.trim\(\) !== unbindTarget\.database_id/)
  // A v1 link row has no schema name, charset or engine; the tab must render
  // the ids it was given instead of pretending to know the catalogue facts.
  assert.doesNotMatch(tab, /database_name|server_listen|management_mode|charset/)
})

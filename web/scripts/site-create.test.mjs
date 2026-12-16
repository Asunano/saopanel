// Source and behavior checks for the single-page site form. The form logic is
// kept free of runtime imports so the real module can be exercised here.

import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import test from 'node:test'
import { fileURLToPath } from 'node:url'
import ts from 'typescript'

const root = join(dirname(fileURLToPath(import.meta.url)), '..')
const read = (path) => readFileSync(join(root, path), 'utf8')

async function loadSiteForm() {
  const source = read('src/views/site/components/siteForm.ts')
  const { outputText } = ts.transpileModule(source, {
    compilerOptions: { module: ts.ModuleKind.ESNext, target: ts.ScriptTarget.ES2020 },
  })
  assert.doesNotMatch(outputText, /^\s*import\s/m)
  const url = `data:text/javascript;base64,${Buffer.from(outputText).toString('base64')}`
  return import(url)
}

test('the create/edit dialog is one page with a runtime row', () => {
  const wizard = read('src/views/site/components/CreateWizard.vue')
  const fields = read('src/views/site/components/SiteFormFields.vue')

  assert.doesNotMatch(wizard, /\bsteps?\b|上一步|下一步|确认步骤/)
  assert.match(wizard, /:width="880"/)
  // The site type is a normal form row, not a modal tab strip: the reference
  // dialog has no top tabs. It is still one control and one source of truth.
  assert.doesNotMatch(wizard, /<UiPageTabs/)
  assert.doesNotMatch(wizard, /aria-label="站点类型"/)
  assert.doesNotMatch(wizard, /setRuntime/)
  assert.match(fields, /<UiSelect[\s\S]*?:model-value="model\.runtime"/)
  assert.match(fields, /@update:model-value="\(v\) => chooseRuntime\(String\(v\)\)"/)
  assert.match(fields, /RUNTIME_TABS/)
  assert.match(wizard, /modalStyle/)
  assert.match(wizard, /title-align="center"/)
  // The three titles are the form module's, so a test can read them without a
  // DOM: the strip names the template, the keys stay the API's runtime values.
  const form = read('src/views/site/components/siteForm.ts')
  for (const label of ['静态站点', 'PHP 站点', '反向代理']) {
    assert.match(form, new RegExp(label))
  }
  // The optional database branch is a slot in the field order, not a second form.
  assert.match(wizard, /<template #database>[\s\S]*?<SiteDatabaseFields/)
  assert.match(wizard, /<template #footer>/)
  assert.match(wizard, /saveSite\(payloadFromForm\(form\.value, props\.site\)\)/)
  assert.match(wizard, /previewSite\(payloadFromForm\(form\.value, props\.site\)\)/)
  assert.match(wizard, /emit\('saved', res\.site\)/)
  assert.match(wizard, /if \(closeAfter\) close\(\)/)
  // The preview stays, but as the footer's quiet text button: it is not the
  // primary path any more.
  assert.match(wizard, /type="text"[\s\S]*?预览配置/)
  assert.match(wizard, /PreviewDialog/)

  // The type is asked once: no old card group, only the select row.
  assert.doesNotMatch(fields, /runtime-group/)
  assert.match(fields, /运行环境/)
  for (const label of [
    '域名',
    '备注',
    '运行环境',
    '根目录',
    '证书',
    'PHP 版本',
    '上游地址',
    '高级设置',
    '站点标识',
    '分类',
    '模板版本',
  ]) {
    assert.match(fields, new RegExp(label), `the form must ask ${label}`)
  }
  // Label left, control right, one rail width.
  assert.match(fields, /grid-template-columns:\s*var\(--size-120\)/)
  assert.match(fields, /默认路径/)
  // The advanced block is Arco's collapse: its open state is the wrapper's
  // active-key list, and UiCollapseItem gives the header the Enter/Space a
  // <summary> answered.
  assert.match(fields, /<UiCollapse v-model:active-key="advancedKeys" :bordered="false">/)
  assert.match(fields, /<UiCollapseItem value="advanced">/)
  assert.doesNotMatch(fields, /<details|<summary/)
  assert.match(fields, /:disabled="isEdit"/)
  assert.match(fields, /@media \(max-width: 640px\)/)
  assert.doesNotMatch(fields, /FTP|一键部署|伪静态|数据库名/)
})

test('site form fields follow the reference order', () => {
  const fields = read('src/views/site/components/SiteFormFields.vue')
  const order = [
    '域名',
    '备注',
    '运行环境',
    '根目录',
    '证书',
    '<slot name="database"',
    "model.runtime === 'php'",
    "model.runtime === 'proxy'",
    '高级设置',
  ]
  let cursor = -1
  for (const marker of order) {
    const at = fields.indexOf(marker, cursor + 1)
    assert.ok(at > cursor, `${marker} must come after the previous field`)
    cursor = at
  }
})

test('site categories default, echo on edit, and travel in the payload', async () => {
  const form = await loadSiteForm()
  assert.equal(form.DEFAULT_SITE_CATEGORY, '默认分类')
  assert.equal(form.newSiteForm().category, '默认分类')
  assert.equal(
    form.formFromSite({ id: 'blog', name: 'Blog', domains: [], root: '/www/blog' }).category,
    '默认分类',
  )
  assert.equal(
    form.formFromSite({
      id: 'shop',
      name: 'Shop',
      category: '客户站点',
      domains: [],
      root: '/www/shop',
    }).category,
    '客户站点',
  )
  const payload = form.payloadFromForm({
    ...form.newSiteForm(),
    id: 'shop',
    domainsText: 'shop.example.com',
    category: '  业务站点  ',
  })
  assert.equal(payload.category, '业务站点')
  assert.equal(
    form.payloadFromForm({ ...form.newSiteForm(), id: 'plain', domainsText: 'plain.example.com' })
      .category,
    '默认分类',
  )
})

test('database names are safe for MySQL and PostgreSQL', async () => {
  const form = await loadSiteForm()
  assert.equal(form.databaseNameForSite('review'), 'site_review')
  assert.equal(form.databaseNameForSite('my-site'), 'site_my_site')
  assert.equal(form.databaseNameForSite(''), 'site_site')
  const long = form.databaseNameForSite('a'.repeat(32))
  assert.ok(long.length <= 63)
  assert.match(long, /^[A-Za-z_][A-Za-z0-9_]*$/)
  assert.match(form.databaseNameProblem(''), /不能为空/)
  assert.match(form.databaseNameProblem('9bad'), /字母/)
  assert.match(form.databaseNameProblem('bad-name'), /字母/)
  assert.equal(form.databaseNameProblem('site_blog'), '')
  assert.equal(form.databaseNameProblem('a'.repeat(64)), '')
  assert.match(form.databaseNameProblem('a'.repeat(64), 63), /63/)
})

test('optional database creation follows the real server API and never hides failures', () => {
  const wizard = read('src/views/site/components/CreateWizard.vue')
  const database = read('src/views/site/components/SiteDatabaseFields.vue')
  const outcome = read('src/views/site/components/SiteDatabaseOutcome.vue')
  const fields = read('src/views/site/components/SiteFormFields.vue')
  const apis = read('src/api/database.ts')

  assert.match(wizard, /v-if="!isEdit"/)
  assert.match(wizard, /SiteDatabaseOutcome/)
  assert.match(wizard, /:disabled="previewing \|\| databaseBlocked"/)
  assert.match(wizard, /重试绑定/)
  assert.match(wizard, /重试建库/)
  assert.match(wizard, /await saveSite/)
  assert.match(wizard, /await databaseFlow\.value\.createFor\(res\.site\)/)
  assert.doesNotMatch(wizard, /createServerDatabase|bindSiteDatabase/)

  assert.match(database, /const enabled = ref\(false\)/)
  assert.match(database, /management_mode !== 'readonly'/)
  assert.match(database, /auth_mode === 'socket' \|\| server\.has_admin_secret/)
  assert.match(database, /没有可写数据库服务器/)
  assert.match(database, /v-else-if="writableServers\.length"/)
  assert.match(database, /await createServerDatabase/)
  assert.match(database, /await bindSiteDatabase/)
  assert.match(database, /无法创建数据库/)
  assert.match(database, /已创建，绑定失败/)
  assert.match(database, /createServerDatabase\(usedServerId\.value, usedName\.value, usedName\.value\)/)
  assert.match(database, /database_id: database\.value\.id/)
  assert.match(database, /purpose: usedPurpose\.value/)
  assert.match(
    apis,
    /export async function createServerDatabase[\s\S]*?callV1Write<V1Database>\(\s*`\/api\/v1\/database\/servers\/\$\{encodeURIComponent\(id\)\}\/databases`,\s*'POST'/,
  )
  assert.match(outcome, /站点已创建但数据库失败/)
  assert.match(fields, /model\.category/)
  assert.match(fields, /默认分类/)
})

test('site id is derived from the first domain and stays unique', async () => {
  const form = await loadSiteForm()
  assert.equal(form.slugifySiteId('WWW.Example.com'), 'www-example-com')
  assert.equal(form.slugifySiteId('博客'), 'site')
  assert.equal(
    form.nextSiteId('www.example.com', new Set(['www-example-com'])),
    'www-example-com-2',
  )
  assert.equal(
    form.nextSiteId(
      'www.example.com',
      new Set(['www-example-com', 'www-example-com-2']),
    ),
    'www-example-com-3',
  )
  const long = 'a'.repeat(40)
  const candidate = form.nextSiteId(long, new Set([form.slugifySiteId(long)]))
  assert.equal(candidate.length, 32)
  assert.match(candidate, /-2$/)
})

test('domains are parsed consistently with the payload', async () => {
  const form = await loadSiteForm()
  assert.deepEqual(
    form.parseDomains('Example.com,\nwww.example.com. example.com'),
    ['example.com', 'www.example.com'],
  )
  assert.deepEqual(form.parseDomains('  '), [])
})

test('validation targets the visible fields and conditional runtime inputs', async () => {
  const form = await loadSiteForm()
  const base = {
    id: 'blog',
    name: '',
    domainsText: 'example.com',
    runtime: 'static',
    root: '',
    phpVersion: '8.3',
    upstream: '',
    templateVersion: '2',
  }
  assert.deepEqual(form.validateSiteForm(base, { webRoot: '/www' }), {})
  assert.match(
    form.validateSiteForm({ ...base, runtime: 'php', phpVersion: '83' }, { webRoot: '/www' })
      .phpVersion,
    /8\.3/,
  )
  assert.match(
    form.validateSiteForm(
      { ...base, runtime: 'proxy', upstream: 'http://127.0.0.1:9000' },
      { webRoot: '/www' },
    ).upstream,
    /host:port/,
  )
  assert.match(
    form.validateSiteForm({ ...base, root: '/etc/blog' }, { webRoot: '/www' }).root,
    /必须位于 \/www 下/,
  )
  assert.match(
    form.validateSiteForm({ ...base, domainsText: '' }, { webRoot: '/www' }).domains,
    /至少填写一个域名/,
  )
})

test('edit payload preserves identity and clears unrelated runtime fields', async () => {
  const form = await loadSiteForm()
  const existing = {
    id: 'blog',
    name: 'Old',
    domains: ['old.example.com'],
    root: '/www/blog',
    runtime: 'proxy',
    upstream: '127.0.0.1:9000',
    php_version: '8.2',
    template: 'proxy',
    template_version: 1,
    listen: 80,
    created_at: '2026-01-01T00:00:00Z',
  }
  const payload = form.payloadFromForm(
    {
      id: 'shop',
      name: ' Shop ',
      category: '业务站点',
      domainsText: 'shop.example.com',
      runtime: 'static',
      root: '',
      phpVersion: '8.3',
      upstream: '',
      templateVersion: '2',
    },
    existing,
  )
  assert.equal(payload.created_at, existing.created_at)
  assert.equal(payload.id, 'shop')
  assert.equal(payload.name, 'Shop')
  assert.equal(payload.category, '业务站点')
  assert.deepEqual(payload.domains, ['shop.example.com'])
  assert.equal(payload.template, 'static')
  assert.equal(payload.php_version, '')
  assert.equal(payload.upstream, '')
  assert.equal(payload.listen, 80)
})

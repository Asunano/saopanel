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

test('the create/edit dialog is a single-page form with a fixed footer', () => {
  const wizard = read('src/views/site/components/CreateWizard.vue')
  const fields = read('src/views/site/components/SiteFormFields.vue')
  assert.doesNotMatch(wizard, /\bsteps?\b|上一步|下一步|确认步骤/)
  assert.match(wizard, /:width="720"/)
  assert.match(wizard, /<template #footer>/)
  assert.match(wizard, /SiteFormFields/)
  assert.match(wizard, /PreviewDialog/)
  assert.match(wizard, /预览配置/)
  assert.match(wizard, /saveSite\(payloadFromForm\(form\.value, props\.site\)\)/)
  assert.match(wizard, /previewSite\(payloadFromForm\(form\.value, props\.site\)\)/)
  assert.match(wizard, /if \(isEdit\.value\) emit\('saved'/)
  assert.match(wizard, /else emit\('created'/)
  // close() refuses while saving, so a successful submit must clear the flag
  // before closing or the dialog stays open after the site is created.
  assert.match(wizard, /saving\.value = false\s+close\(\)/)
  for (const label of ['域名', '运行环境', '根目录', 'PHP 版本', '上游地址', '高级设置', '站点标识', '显示名称', '模板版本']) {
    assert.match(fields, new RegExp(label))
  }
  assert.match(fields, /<details[^>]*:open="advanced"/)
  assert.match(fields, /:disabled="isEdit"/)
  assert.match(fields, /@media \(max-width: 640px\)/)
  assert.doesNotMatch(fields, /FTP|一键部署|伪静态|数据库名/)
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
  assert.deepEqual(payload.domains, ['shop.example.com'])
  assert.equal(payload.template, 'static')
  assert.equal(payload.php_version, '')
  assert.equal(payload.upstream, '')
  assert.equal(payload.listen, 80)
})

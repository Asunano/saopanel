// P3 site.source: the dashboard's site count is part of the agent surface.
// It must read /api/v1/sites through the v1 client, not the retired
// /api/site module, and it must keep the row -> count mapping of the list page.

import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import test from 'node:test'
import { fileURLToPath } from 'node:url'

const root = join(dirname(fileURLToPath(import.meta.url)), '..')
const read = (path) => readFileSync(join(root, path), 'utf8')

test('the v1 list client still owns the /api/v1/sites path', () => {
  const api = read('src/api/site.ts')
  assert.match(
    api,
    /export async function listSites\(\): Promise<SiteList> \{[\s\S]*?callV1<V1SiteList>\('\/api\/v1\/sites'/,
  )
})

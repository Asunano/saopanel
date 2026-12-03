#!/usr/bin/env node
// The browser form and provider.Save share one table. Vite loads the real TS
// module, so this tests the code the dialog runs, not a copied regex.
import { readFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import { fileURLToPath } from 'node:url'
import { createServer } from 'vite'

const ROOT = join(dirname(fileURLToPath(import.meta.url)), '..')
const CASES = join(ROOT, '..', 'internal', 'ai', 'endpoint', 'testdata', 'baseurl_cases.json')

const server = await createServer({
  root: ROOT,
  logLevel: 'silent',
  server: { middlewareMode: true },
  appType: 'custom',
})
try {
  const mod = await server.ssrLoadModule('/src/views/ai/components/baseUrl.ts')
  const cases = JSON.parse(readFileSync(CASES, 'utf8'))
  let failed = 0
  for (const tc of cases) {
    const got = mod.baseUrlOk(tc.input)
    if (got !== tc.valid) {
      failed += 1
      console.error(`FAIL ${tc.name}: baseUrlOk(${JSON.stringify(tc.input)}) = ${got}, want ${tc.valid}`)
    }
  }
  console.log(`base-url: ${cases.length - failed}/${cases.length} shared cases passed`)
  if (failed > 0) process.exitCode = 1
} finally {
  await server.close()
}

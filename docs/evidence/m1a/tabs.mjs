// tabs opens N panel tabs, gives each one a real EventSource on the metrics
// stream, holds for HOLD_MS and then prints what every stream saw.
//
// It is the client half of the M1-A back-pressure acceptance: run it, throttle
// the link with `tc qdisc add dev <veth> root netem rate 80kbit` (=10KB/s)
// while it holds, and watch the panel's RSS stay flat.
//
//	PANEL_URL=http://10.0.0.1:8112/ TABS=10 HOLD_MS=45000 node tabs.mjs
//
// Needs playwright (npm i -g playwright). Not part of the build.
import { chromium } from 'playwright'

const URL = process.env.PANEL_URL || 'http://127.0.0.1:8111/'
const N = Number(process.env.TABS || 10)
const HOLD = Number(process.env.HOLD_MS || 45000)

const browser = await chromium.launch({ args: ['--no-sandbox', '--disable-dev-shm-usage'] })
const pages = []
for (let i = 0; i < N; i++) {
  const ctx = await browser.newContext()
  const p = await ctx.newPage()
  await p.goto(URL, { waitUntil: 'domcontentloaded', timeout: 60000 })
  pages.push(p)
}
for (const p of pages) {
  await p.evaluate(() => {
    window.__es = new EventSource('/api/stream/metrics')
    window.__n = 0
    window.__es.addEventListener('metrics', () => { window.__n++ })
    window.__es.onmessage = () => { window.__n++ }
    window.__err = 0
    window.__es.onerror = () => { window.__err++ }
  })
}
console.log('tabs ready:', N)
await new Promise(r => setTimeout(r, HOLD))
const stats = []
for (const p of pages) {
  stats.push(await p.evaluate(() => ({ ready: window.__es.readyState, frames: window.__n, errs: window.__err })))
}
console.log('tabs:', N,
  'readyStates:', JSON.stringify(stats.map(s => s.ready)),
  'frames:', JSON.stringify(stats.map(s => s.frames)),
  'errors:', JSON.stringify(stats.map(s => s.errs)))
await browser.close()

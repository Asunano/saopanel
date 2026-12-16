// Rule 9 of lint-web: an attribute on a Ui*/a-* tag must be a prop that
// component declares. These cases are the bugs the rule exists for — each one
// is a prop name that looks right, is silently dropped at runtime, and used to
// be found only by reading Arco's source by hand.
import assert from 'node:assert/strict'
import { join } from 'node:path'
import test from 'node:test'
import { dirname } from 'node:path'
import { fileURLToPath } from 'node:url'
import { buildResolver, checkTemplateProps } from './lib/arco-props.mjs'

const ROOT = join(dirname(fileURLToPath(import.meta.url)), '..')
const allowed = buildResolver({
  arcoDir: join(ROOT, 'node_modules', '@arco-design/web-vue/es'),
  uiDir: join(ROOT, 'src/components/ui'),
})
const lineOf = (text, index) => text.slice(0, index).split('\n').length
const check = (template) => checkTemplateProps(template, allowed, lineOf)

test('a mistyped prop is reported with the attribute that was written', () => {
  const hits = check(`<template>\n  <UiButton typ="primary">ok</UiButton>\n</template>`)
  assert.equal(hits.length, 1)
  assert.equal(hits[0].prop, 'typ')
  assert.equal(hits[0].line, 2)
})

test('the attributes Arco never declared are caught: min/max belong in input-attrs', () => {
  const bad = check(`<UiInput v-model="x" min="1" max="30" />`)
  assert.deepEqual(bad.map((h) => h.prop).sort(), ['max', 'min'])
  const good = check(`<UiInput v-model="x" :input-attrs="{ min: 1, max: 30 }" />`)
  assert.deepEqual(good, [])
})

test('the names that were wrong in the audit are rejected', () => {
  // Input's error state is `error`, not `status`; modal's footer button asks for
  // `ok-loading`, not `confirm-loading`.
  assert.deepEqual(check(`<UiInput status="error" />`).map((h) => h.prop), ['status'])
  assert.deepEqual(check(`<UiModal :confirm-loading="true" />`).map((h) => h.prop), ['confirm-loading'])
  // Arco's progress takes `percent`, not the `percentage` other libraries use.
  assert.deepEqual(check(`<UiProgress :percentage="50" />`).map((h) => h.prop), ['percentage'])
  // Popconfirm inherits Arco's trigger props, so `disabled` IS a prop there —
  // the audit's finding was that it does not disable the button, which is a
  // behaviour question this rule does not answer.
  assert.deepEqual(check(`<UiPopconfirm disabled />`), [])
})

test('pass-through attributes stay legal', () => {
  const clean = check(
    `<UiButton id="a" role="tab" title="t" aria-label="x" aria-pressed="true" class="c" :data-x="1" tabindex="-1" />`,
  )
  assert.deepEqual(clean, [])
})

test('a wrapped component keeps the props of the component it wraps', () => {
  // UiCard forwards to a-card and adds three of its own.
  assert.deepEqual(check(`<UiCard bordered :hoverable="true" flush fill />`), [])
  // UiCollapseItem owns `value` and inherits the item props.
  assert.deepEqual(check(`<UiCollapseItem value="a" header="h" />`), [])
})

test('values are not attributes, however many arrows they contain', () => {
  const multi = `<UiDescriptions :data="[
    { label: '窗口', value: rows.map((r) => \`\${r.n} 行\`).join(' · ') },
  ]" :column="1" />`
  assert.deepEqual(check(multi), [])
})

test('an unreadable component is skipped, not guessed at', () => {
  // v-bind="object" can carry anything; a component the resolver does not know
  // has no prop list to compare against.
  assert.deepEqual(check(`<UiAlert v-bind="attrs" />`), [])
  assert.deepEqual(check(`<UiNotAComponent anything="1" />`), [])
  assert.deepEqual(check(`<div min="1" />`), [])
})

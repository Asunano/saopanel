// Contract of the shared input / form / list foundation: native control
// attributes reach the real control, controlled selection follows the parent,
// page-size changes emit one event, and the basic wrappers stay thin.

import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import test from 'node:test'
import { fileURLToPath } from 'node:url'
import ts from 'typescript'

const root = join(dirname(fileURLToPath(import.meta.url)), '..')
const read = (path) => readFileSync(join(root, path), 'utf8')

async function loadControlAttrs() {
  const source = read('src/components/ui/controlAttrs.ts')
  const { outputText } = ts.transpileModule(source, {
    compilerOptions: { module: ts.ModuleKind.ESNext, target: ts.ScriptTarget.ES2020 },
  })
  return import(`data:text/javascript;base64,${Buffer.from(outputText).toString('base64')}`)
}

test('native input/textarea attributes move to the control and caller objects merge in both spellings', async () => {
  const { splitControlAttrs } = await loadControlAttrs()
  const input = splitControlAttrs(
    {
      id: 'login-user',
      'aria-describedby': 'login-hint',
      autocomplete: 'username',
      name: 'username',
      inputmode: 'text',
      spellcheck: false,
      required: true,
      min: 0,
      max: 5,
      step: 1,
      pattern: '[a-z]+',
      autofocus: true,
      'input-attrs': { min: 1, max: 10, placeholder: 'merged' },
      class: 'field',
      onInput: () => {},
    },
    ['inputAttrs', 'input-attrs'],
  )

  assert.deepEqual(input.wrapper, { class: 'field', onInput: input.wrapper.onInput })
  assert.equal(input.control.id, 'login-user')
  assert.equal(input.control['aria-describedby'], 'login-hint')
  assert.equal(input.control.autocomplete, 'username')
  assert.equal(input.control.name, 'username')
  assert.equal(input.control.inputmode, 'text')
  assert.equal(input.control.spellcheck, false)
  assert.equal(input.control.required, true)
  // An explicit wrapper attribute overrides the same key in input-attrs.
  assert.equal(input.control.min, 0)
  assert.equal(input.control.max, 5)
  assert.equal(input.control.step, 1)
  assert.equal(input.control.pattern, '[a-z]+')
  assert.equal(input.control.autofocus, true)
  // Values only present in the caller's object are kept.
  assert.equal(input.control.placeholder, 'merged')

  const textarea = splitControlAttrs(
    {
      name: 'body',
      spellcheck: true,
      required: true,
      'textarea-attrs': { rows: 4, minlength: 2 },
      class: 'editor',
    },
    ['textareaAttrs', 'textarea-attrs'],
  )
  assert.deepEqual(textarea.wrapper, { class: 'editor' })
  assert.equal(textarea.control.name, 'body')
  assert.equal(textarea.control.spellcheck, true)
  assert.equal(textarea.control.required, true)
  assert.equal(textarea.control.rows, 4)
  assert.equal(textarea.control.minlength, 2)
})

test('the three input wrappers all route attrs through the shared splitter', () => {
  const input = read('src/components/ui/UiInput.vue')
  const password = read('src/components/ui/UiInputPassword.vue')
  const textarea = read('src/components/ui/UiTextarea.vue')
  for (const [source, keys] of [
    [input, "['inputAttrs', 'input-attrs']"],
    [password, "['inputAttrs', 'input-attrs']"],
    [textarea, "['textareaAttrs', 'textarea-attrs']"],
  ]) {
    assert.match(source, /import \{ splitControlAttrs \} from '\.\/controlAttrs'/)
    assert.ok(source.includes(keys), `missing ${keys}`)
    assert.match(source, /:input-attrs=|:textarea-attrs=|'input-attrs':/)
  }
})

test('ListPage controls table selection with the rowSelection.selectedRowKeys field', () => {
  const list = read('src/components/ui/ListPage.vue')
  assert.match(list, /selectedRowKeys: props\.selectedKeys/)
  // The misspelled rowSelection.selectedKeys was ignored by Arco and left
  // cleared selections checked.
  assert.doesNotMatch(list, /selectedKeys: props\.selectedKeys/)
})

test('TableFooter emits page-size-change without a second page-change', () => {
  const footer = read('src/components/ui/TableFooter.vue')
  const body = footer.match(/function changeSize\(event: Event\) \{[\s\S]*?\n\}/)?.[0] ?? ''
  assert.match(body, /emit\('page-size-change', size\)/)
  assert.doesNotMatch(body, /emit\('page-change'/)
  // Normal paging still emits page-change.
  assert.match(footer, /emit\('page-change', next\)/)
})

test('UiCard reads a kebab-case body-style override as well as bodyStyle', () => {
  const card = read('src/components/ui/UiCard.vue')
  assert.match(card, /attrs\.bodyStyle \?\? attrs\['body-style'\]/)
  assert.match(card, /:body-style="bodyStyle"/)
})

test('UiSteps marks the active step also when Arco owns the current state', () => {
  const steps = read('src/components/ui/UiSteps.vue')
  assert.match(steps, /classList\.contains\('arco-steps-item-active'\)/)
  assert.match(steps, /setAttribute\('aria-current', 'step'\)/)
  assert.match(steps, /'role', 'list'/)
  assert.match(steps, /'role', 'listitem'/)
  // No longer depends on a caller-supplied current prop to mark a step.
  assert.doesNotMatch(steps, /props\.current !== undefined/)
})

test('UiCollapseItem ignores Enter/Space originating in header child controls', () => {
  const item = read('src/components/ui/UiCollapseItem.vue')
  assert.match(item, /const INTERACTIVE = /)
  assert.match(item, /button, input, select, textarea/)
  assert.match(item, /const child = target\.closest\(INTERACTIVE\)/)
  assert.match(item, /if \(child && child !== header\) return/)
  assert.match(item, /event\.key !== 'Enter' && event\.key !== ' '/)
  assert.match(item, /header\.click\(\)/)
})

test('UiForm exposes validation and UiFormItem keeps its label link', () => {
  const form = read('src/components/ui/UiForm.vue')
  const item = read('src/components/ui/UiFormItem.vue')
  const link = read('src/composables/useFormItemLabel.ts')

  // Rules, model, submit and slots still reach Arco unchanged.
  assert.match(form, /<a-form ref="form" v-bind="\$attrs">/)
  assert.match(form, /v-for="\(_, slotName\) in \$slots"/)
  for (const method of ['validate', 'validateField', 'resetFields', 'clearValidate', 'setFields', 'scrollToField']) {
    assert.match(form, new RegExp(`${method}:`), `UiForm must expose ${method}`)
  }
  assert.match(form, /defineExpose\(/)

  assert.match(item, /useFormItemLabel\(item\)/)
  assert.match(item, /<a-form-item ref="item" v-bind="\$attrs">/)
  assert.match(link, /control instanceof HTMLButtonElement/)
  assert.match(link, /const selectRoot = control\.closest/)
  assert.match(link, /kind: 'for'/)
  assert.match(link, /kind: 'labelledby'/)
})

test('UiRadio and UiRadioGroup are thin wrappers exported from the shared entry', () => {
  const index = read('src/components/ui/index.ts')
  const radio = read('src/components/ui/UiRadio.vue')
  const group = read('src/components/ui/UiRadioGroup.vue')

  assert.match(index, /export \{ default as UiRadio \} from '\.\/UiRadio\.vue'/)
  assert.match(index, /export \{ default as UiRadioGroup \} from '\.\/UiRadioGroup\.vue'/)

  for (const [source, tag, component] of [
    [radio, /<a-radio v-bind="\$attrs">/, 'a-radio'],
    [group, /<a-radio-group v-bind="\$attrs">/, 'a-radio-group'],
  ]) {
    assert.match(source, /defineOptions\(\{ inheritAttrs: false \}\)/)
    assert.match(source, tag, component)
    assert.match(source, /v-for="\(_, slotName\) in \$slots"/)
    assert.doesNotMatch(source, /<style/)
  }
})

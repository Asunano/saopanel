<script setup lang="ts">
// TabPane forwards to Arco's <a-tab-pane> and adds the one thing the wrapper
// layer needs from it: a key UiTabs can read back from the DOM. Arco builds the
// strip and the panes as two separate lists and puts the key on neither
// element, so the pane marks both itself (the attribute falls through to
// Arco's content item) and the title it renders in the tab. That is what lets
// UiTabs wire id / aria-controls / aria-labelledby by key instead of by
// position.
//
// `key` is a reserved vnode prop: it never reaches props or $attrs, so the pane
// reads the key off its own vnode and hands it down, because Arco's TabPane
// matches a tab to its pane with exactly that value.
import { getCurrentInstance } from 'vue'

const props = defineProps<{
  title?: string
  disabled?: boolean
  closable?: boolean
  destroyOnHide?: boolean
}>()

const instance = getCurrentInstance()
const paneKey = String(instance?.vnode.key ?? '')

// A pane without a key would make every tab point at the same id, and Arco
// would treat them as one; say so instead of failing silently.
if (!paneKey) {
  console.warn('[UiTabPane] 缺少 key：Arco 用 key 把页签和面板配对，所有页签都会指向同一个面板。')
}
</script>

<template>
  <a-tab-pane
    v-bind="{ ...$attrs, 'data-ui-tab-key': paneKey }"
    :key="paneKey"
    :title="title"
    :disabled="disabled"
    :closable="closable"
    :destroy-on-hide="destroyOnHide"
  >
    <!-- The title slot is always provided, so the marker exists even when the
         title is plain text: Arco renders a title slot in place of the `title`
         prop, and this span carries the key UiTabs matches the tab by. -->
    <template #title>
      <span v-bind="{ 'data-ui-tab-key': paneKey } as Record<string, unknown>"><slot name="title">{{ title }}</slot></span>
    </template>
    <slot />
  </a-tab-pane>
</template>

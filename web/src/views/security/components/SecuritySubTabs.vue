<script setup lang="ts">
// Secondary categories inside one security group. The strip only filters the
// panel under it, so it is UiPageTabs with its panels switched off: the same
// component, roving focus and look the page-level categories use. This file
// therefore owns no tab skin of its own.
import { UiPageTabs, type StatusTone } from '../../../components/ui'

export interface SubTab {
  key: string
  title: string
  badge?: string | number
  tone?: StatusTone
  hint?: string
  disabled?: boolean
}

withDefaults(defineProps<{ items: SubTab[]; activeKey: string; ariaLabel?: string }>(), {
  ariaLabel: '二级分类',
})
const emit = defineEmits<{ (e: 'update:activeKey', key: string): void }>()
</script>

<template>
  <UiPageTabs
    class="security-sub-tabs"
    :items="items"
    :active-key="activeKey"
    :aria-label="ariaLabel"
    :panels="false"
    sticky
    @update:active-key="emit('update:activeKey', $event)"
  />
</template>

<style scoped>
/* The strip travels inside the scrolling panel rather than under the page
   header, so it sticks to that panel's own top edge; UiPageTabs declares the
   sticky rule, the page only keeps it from forcing the panel wider. */
.security-sub-tabs {
  min-width: 0;
}
</style>

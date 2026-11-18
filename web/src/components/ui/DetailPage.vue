<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import PageHeader from './PageHeader.vue'
import PageShell from './PageShell.vue'
import UiCard from './UiCard.vue'
import UiDescriptions from './UiDescriptions.vue'
import UiError from './UiError.vue'
import UiTabs from './UiTabs.vue'

// detail = header + a fact block + tabs holding the long form of those facts.
// Tabs come from the page as {key,title} pairs; each one is filled through the
// slot named tab-<key>, so a page declares its tabs once and cannot restyle
// the strip that switches between them.
export interface DetailTab {
  key: string
  title: string
}

const props = withDefaults(
  defineProps<{
    title: string
    description?: string
    error?: string
    items?: { label: string; value: string }[]
    column?: number | Record<string, number>
    tabs?: DetailTab[]
  }>(),
  { items: () => [], column: () => ({ xs: 1, sm: 1, md: 2, lg: 2, xl: 3, xxl: 3 }), tabs: () => [] },
)

const active = ref(props.tabs[0]?.key ?? '')
watch(
  () => props.tabs,
  (tabs) => {
    if (!tabs.some((t) => t.key === active.value)) active.value = tabs[0]?.key ?? ''
  },
)

const hasTabs = computed(() => props.tabs.length > 0)
</script>

<template>
  <PageShell>
    <PageHeader :title="title" :description="description">
      <template v-if="$slots.extra" #extra>
        <slot name="extra" />
      </template>
    </PageHeader>

    <UiError v-if="error">{{ error }}</UiError>

    <UiCard v-if="items.length > 0" :bordered="false">
      <UiDescriptions :data="items" :column="column" />
    </UiCard>

    <UiCard :bordered="false">
      <!-- a-tab-pane is used directly, not wrapped: Arco's Tabs finds its panes
           by component name, and a wrapper would hide that name. This file is
           inside components/ui, the one place allowed to name Arco. -->
      <UiTabs v-if="hasTabs" v-model:active-key="active">
        <a-tab-pane v-for="tab in tabs" :key="tab.key" :title="tab.title">
          <slot :name="`tab-${tab.key}`" />
        </a-tab-pane>
      </UiTabs>
      <slot v-else />
    </UiCard>
  </PageShell>
</template>

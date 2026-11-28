<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import PageHeader from './PageHeader.vue'
import PageShell from './PageShell.vue'
import UiCard from './UiCard.vue'
import UiDescriptions from './UiDescriptions.vue'
import UiError from './UiError.vue'
import UiMenu from './UiMenu.vue'
import UiMenuItem from './UiMenuItem.vue'

// detail = header + a fact block + sections holding the long form of those facts.
// Sections come from the page as {key,title} pairs; each one is filled through the
// slot named tab-<key>, so a page declares its sections once and cannot restyle
// the nav that switches between them.
//
// The nav is a vertical list, not a tab strip: a database or a site has eight to
// fifteen sections, and a horizontal strip either wraps into a second row or
// scrolls sideways. Side nav also matches what operators know from other panels.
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
    /** Optional controlled section, so a page can move the reader to one. */
    activeKey?: string
  }>(),
  { items: () => [], column: () => ({ xs: 1, sm: 1, md: 2, lg: 2, xl: 3, xxl: 3 }), tabs: () => [] },
)

const emit = defineEmits<{ (e: 'update:activeKey', key: string): void }>()

const active = ref(props.activeKey ?? props.tabs[0]?.key ?? '')
watch(
  () => props.tabs,
  (tabs) => {
    if (!tabs.some((t) => t.key === active.value)) active.value = tabs[0]?.key ?? ''
  },
)
// A page that owns the section (it has a button saying "go to users") drives it
// through activeKey; a page that does not ignores the event and keeps the old
// uncontrolled behaviour.
watch(
  () => props.activeKey,
  (key) => {
    if (key && key !== active.value && props.tabs.some((t) => t.key === key)) active.value = key
  },
)
watch(active, (key) => emit('update:activeKey', key))

const hasTabs = computed(() => props.tabs.length > 0)

function selectSection(key: string) {
  active.value = String(key)
}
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
      <div v-if="hasTabs" class="detail-split">
        <nav class="detail-nav">
          <UiMenu :selected-keys="[active]" @menu-item-click="selectSection">
            <UiMenuItem v-for="tab in tabs" :key="tab.key">{{ tab.title }}</UiMenuItem>
          </UiMenu>
        </nav>
        <div class="detail-body">
          <slot :name="`tab-${active}`" />
        </div>
      </div>
      <slot v-else />
    </UiCard>
  </PageShell>
</template>

<style scoped>
.detail-split {
  display: flex;
  gap: var(--sp-16);
  align-items: flex-start;
}

.detail-nav {
  flex: none;
  width: 168px;
  border-right: 1px solid var(--color-border-2);
  padding-right: var(--sp-8);
}

.detail-body {
  flex: 1;
  min-width: 0;
}

@media (max-width: 768px) {
  .detail-split {
    flex-direction: column;
  }

  .detail-nav {
    width: 100%;
    border-right: none;
    border-bottom: 1px solid var(--color-border-2);
    padding: 0 0 var(--sp-8);
  }
}
</style>

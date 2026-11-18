<script setup lang="ts">
import { computed, useSlots } from 'vue'
import PageHeader from './PageHeader.vue'
import PageShell from './PageShell.vue'
import UiCard from './UiCard.vue'
import UiError from './UiError.vue'
import UiPagination from './UiPagination.vue'
import UiTable from './UiTable.vue'

// list = header + optional toolbar + table + pager. The page supplies rows,
// columns and the toolbar's contents; it does not supply the frame, so a list
// with no toolbar and a list with six filters still share one rhythm.
withDefaults(
  defineProps<{
    title: string
    description?: string
    error?: string
    columns?: unknown[]
    data?: unknown[]
    loading?: boolean
    rowKey?: string
    total?: number
    page?: number
    pageSize?: number
  }>(),
  { columns: () => [], data: () => [], loading: false, rowKey: 'id', total: 0, page: 1, pageSize: 20 },
)

const emit = defineEmits<{ (e: 'page-change', page: number): void }>()

// Every slot except the two the frame owns is a table slot (cell, empty, or a
// column's slotName). Forwarding them by name is what lets a page customise a
// cell without touching the table's props.
const slots = useSlots()
const tableSlots = computed(() => {
  const out: Record<string, unknown> = {}
  for (const [name, slot] of Object.entries(slots)) {
    if (name !== 'extra' && name !== 'toolbar') out[name] = slot
  }
  return out
})
</script>

<template>
  <PageShell>
    <PageHeader :title="title" :description="description">
      <template v-if="$slots.extra" #extra>
        <slot name="extra" />
      </template>
    </PageHeader>

    <UiError v-if="error">{{ error }}</UiError>

    <UiCard :bordered="false">
      <div v-if="$slots.toolbar" class="list-toolbar">
        <slot name="toolbar" />
      </div>

      <UiTable
        :columns="columns"
        :data="data"
        :loading="loading"
        :row-key="rowKey"
        :pagination="false"
        :bordered="false"
        stripe
      >
        <template v-for="(_, slotName) in tableSlots" :key="slotName" #[slotName]="slotProps">
          <slot :name="slotName" v-bind="slotProps ?? {}" />
        </template>
      </UiTable>

      <div v-if="total > pageSize" class="list-pager">
        <UiPagination
          :total="total"
          :current="page"
          :page-size="pageSize"
          @change="emit('page-change', $event)"
        />
      </div>
    </UiCard>
  </PageShell>
</template>

<style scoped>
.list-toolbar {
  display: flex;
  align-items: center;
  gap: var(--sp-8);
  margin-bottom: var(--sp-16);
}

.list-pager {
  display: flex;
  justify-content: flex-end;
  margin-top: var(--sp-16);
}
</style>

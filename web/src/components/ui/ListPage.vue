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
const props = withDefaults(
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
    scrollX?: number
    selectable?: boolean
    selectedKeys?: (string | number)[]
  }>(),
  {
    columns: () => [],
    data: () => [],
    loading: false,
    rowKey: 'id',
    total: 0,
    page: 1,
    pageSize: 20,
    scrollX: 960,
    selectable: false,
  },
)

const emit = defineEmits<{
  (e: 'page-change', page: number): void
  (e: 'update:selectedKeys', keys: (string | number)[]): void
  (e: 'select', keys: (string | number)[], rowKey: string | number, row: unknown): void
  (e: 'select-all', checked: boolean): void
}>()

// Selection is opt-in and owned by the page: only the page knows what a bulk
// action means, so it holds the keys and this frame renders them. Passing an
// undefined selectedKeys leaves the table uncontrolled, which keeps the
// checkboxes working for a selectable list that never binds the model.
const rowSelection = computed(() =>
  props.selectable
    ? { type: 'checkbox' as const, showCheckedAll: true, selectedKeys: props.selectedKeys }
    : undefined,
)

function onSelectedKeys(keys: (string | number)[]) {
  emit('update:selectedKeys', keys)
}

function onSelect(keys: (string | number)[], rowKey: string | number, row: unknown) {
  emit('select', keys, rowKey, row)
}

function onSelectAll(checked: boolean) {
  emit('select-all', checked)
}

// Every slot except the two the frame owns is a table slot (cell, empty, or a
// column's slotName). Forwarding them by name is what lets a page customise a
// cell without touching the table's props.
const slots = useSlots()
const tableSlots = computed(() => {
  const out: Record<string, unknown> = {}
  for (const [name, slot] of Object.entries(slots)) {
    if (name !== 'extra' && name !== 'toolbar' && name !== 'before') out[name] = slot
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

    <slot v-if="$slots.before" name="before" />

    <UiCard :bordered="false">
      <div v-if="$slots.toolbar" class="list-toolbar">
        <slot name="toolbar" />
      </div>

      <div class="list-table-scroll">
        <UiTable
          :columns="columns"
          :data="data"
          :loading="loading"
          :row-key="rowKey"
          :pagination="false"
          :scroll="{ x: '100%', minWidth: scrollX }"
          :bordered="false"
          stripe
          :row-selection="rowSelection"
          @update:selected-keys="onSelectedKeys"
          @select="onSelect"
          @select-all="onSelectAll"
        >
          <template v-for="(_, slotName) in tableSlots" :key="slotName" #[slotName]="slotProps">
            <slot :name="slotName" v-bind="slotProps ?? {}" />
          </template>
        </UiTable>
      </div>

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
  flex-wrap: wrap;
  margin-bottom: var(--sp-16);
}

.list-table-scroll {
  overflow-x: auto;
  overscroll-behavior-x: contain;
}

.list-pager {
  display: flex;
  justify-content: flex-end;
  margin-top: var(--sp-16);
}
</style>

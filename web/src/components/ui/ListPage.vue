<script setup lang="ts">
import {
  computed,
  nextTick,
  onBeforeUnmount,
  onMounted,
  ref,
  useSlots,
  watch,
} from 'vue'
import EmptyState from './EmptyState.vue'
import PageHeader from './PageHeader.vue'
import PageShell from './PageShell.vue'
import TableFooter from './TableFooter.vue'
import Toolbar from './Toolbar.vue'
import UiCard from './UiCard.vue'
import UiError from './UiError.vue'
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
    compactHeader?: boolean
    descriptionCollapsible?: boolean
    pageSizes?: number[]
    displayedOnly?: boolean
    fill?: boolean
    emptyTitle?: string
    emptyReason?: string
    emptyNext?: string
    emptyCta?: string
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
    compactHeader: true,
    descriptionCollapsible: false,
    pageSizes: () => [10, 20, 50],
    displayedOnly: false,
    fill: true,
    emptyTitle: '',
    emptyReason: '',
    emptyNext: '',
    emptyCta: '',
  },
)

const emit = defineEmits<{
  (e: 'page-change', page: number): void
  (e: 'update:pageSize', size: number): void
  (e: 'page-size-change', size: number): void
  (e: 'update:selectedKeys', keys: (string | number)[]): void
  (e: 'select', keys: (string | number)[], rowKey: string | number, row: unknown): void
  (e: 'select-all', checked: boolean): void
  (e: 'empty-action'): void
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

function onPageSize(size: number) {
  emit('update:pageSize', size)
  emit('page-size-change', size)
}

const visibleTotal = computed(() => (props.total > 0 ? props.total : props.data.length))
const isEmpty = computed(() => !props.loading && props.data.length === 0)
const tableScroll = ref<HTMLElement | null>(null)
const canScrollX = ref(false)
const scrollAtStart = ref(true)
const scrollAtEnd = ref(false)
let resizeObserver: ResizeObserver | null = null
let xScroller: HTMLElement | null = null
let xDistance = 0

function updateScrollEnd() {
  scrollAtStart.value = !xScroller || xScroller.scrollLeft <= 1
  scrollAtEnd.value = !xScroller || xScroller.scrollLeft >= xDistance - 1
}

// Arco wraps the table in its own horizontal scroller, so the frame cannot
// read overflow from its direct child. Scan for the widest scrollable
// descendant without naming a library class, then keep the reference so a
// scroll event only reads one element.
function measureOverflow() {
  const el = tableScroll.value
  if (!el) {
    canScrollX.value = false
    scrollAtStart.value = true
    scrollAtEnd.value = false
    xScroller = null
    xDistance = 0
    return
  }
  let best = 0
  let target: HTMLElement | null = null
  for (const node of el.querySelectorAll<HTMLElement>('*')) {
    const distance = node.scrollWidth - node.clientWidth
    if (distance > best) {
      best = distance
      target = node
    }
  }
  xScroller = best > 16 ? target : null
  xDistance = best
  // A few pixels of rounding at 1366 must not look like a hidden column.
  canScrollX.value = best > 16
  updateScrollEnd()
}

onMounted(() => {
  measureOverflow()
  if (typeof ResizeObserver === 'undefined') return
  resizeObserver = new ResizeObserver(measureOverflow)
  if (tableScroll.value) resizeObserver.observe(tableScroll.value)
})

onBeforeUnmount(() => {
  resizeObserver?.disconnect()
  resizeObserver = null
})

watch(
  () => [props.data.length, props.pageSize, props.scrollX],
  async () => {
    await nextTick()
    measureOverflow()
  },
)

// Every slot except the frame-owned ones is a table slot (cell, empty, or a
// column's slotName). Forwarding them by name is what lets a page customise a
// cell without touching the table's props.
const slots = useSlots()
const tableSlots = computed(() => {
  const out: Record<string, unknown> = {}
  const frameSlots = new Set([
    'extra',
    'toolbar',
    'toolbar-start',
    'toolbar-context',
    'toolbar-end',
    'selection-footer',
    'before',
    'empty',
  ])
  for (const [name, slot] of Object.entries(slots)) {
    if (!frameSlots.has(name)) out[name] = slot
  }
  return out
})
</script>

<template>
  <PageShell :fill="fill">
    <PageHeader
      :title="title"
      :description="description"
      :compact="compactHeader"
      :description-collapsible="descriptionCollapsible"
    >
      <template v-if="$slots.extra" #extra>
        <slot name="extra" />
      </template>
    </PageHeader>

    <!-- Rows on screen keep the banner; a first read that failed answers inside the card. -->
    <UiError v-if="error && data.length">{{ error }}</UiError>

    <slot v-if="$slots.before" name="before" />

    <UiCard class="list-surface" :bordered="false" flush fill>
      <div class="list-body">
        <div
          v-if="$slots['toolbar-start'] || $slots['toolbar-context'] || $slots['toolbar-end']"
          class="list-toolbar-frame"
        >
          <Toolbar>
            <template v-if="$slots['toolbar-start']" #start>
              <slot name="toolbar-start" />
            </template>
            <template v-if="$slots['toolbar-context']" #context>
              <slot name="toolbar-context" />
            </template>
            <template v-if="$slots['toolbar-end']" #end>
              <slot name="toolbar-end" />
            </template>
          </Toolbar>
        </div>
        <div v-else-if="$slots.toolbar" class="list-toolbar">
          <slot name="toolbar" />
        </div>

        <div v-if="isEmpty" class="list-empty">
          <EmptyState
            v-if="error"
            kind="error"
            title="列表读取失败"
            :reason="error"
            next="确认面板日志没有 5xx、节点在线后再试一次。"
          />
          <slot v-else name="empty">
            <EmptyState
              :title="emptyTitle"
              :reason="emptyReason"
              :next="emptyNext"
              :cta="emptyCta"
              @action="emit('empty-action')"
            />
          </slot>
        </div>
        <div
          v-else
          class="list-table-shell"
          :class="{
            'has-more': canScrollX && !scrollAtEnd,
            'has-more-left': canScrollX && !scrollAtStart,
          }"
          @scroll.capture="updateScrollEnd"
        >
          <div
            ref="tableScroll"
            class="list-table-scroll"
            role="region"
            tabindex="0"
            :aria-label="canScrollX ? '数据表格，可左右滚动查看全部列' : '数据表格'"
          >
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
        </div>

        <div v-if="$slots['selection-footer']" class="list-selection-footer">
          <slot name="selection-footer" />
        </div>

        <div class="list-pager">
          <TableFooter
            :total="visibleTotal"
            :shown="data.length"
            :page="page"
            :page-size="pageSize"
            :page-sizes="pageSizes"
            :selection-count="selectedKeys?.length ?? 0"
            :displayed-only="displayedOnly"
            :overflow-hint="canScrollX ? '左右滑动查看全部列' : ''"
            @page-change="emit('page-change', $event)"
            @page-size-change="onPageSize"
          />
        </div>
      </div>
    </UiCard>
  </PageShell>
</template>

<style scoped>
.list-surface {
  display: flex;
  flex: 1 1 auto;
  flex-direction: column;
  height: 100%;
  min-height: 0;
  overflow: hidden;
}

.list-body {
  display: flex;
  flex: 1 1 auto;
  flex-direction: column;
  height: 100%;
  min-height: 0;
  overflow: hidden;
  padding: var(--sp-16);
}

.list-toolbar,
.list-toolbar-frame {
  flex: 0 0 auto;
  margin-bottom: var(--sp-12);
}

.list-toolbar {
  display: flex;
  align-items: center;
  gap: var(--sp-8);
  flex-wrap: wrap;
}

.list-table-shell {
  position: relative;
  display: flex;
  flex: 1 1 auto;
  flex-direction: column;
  min-width: 0;
  min-height: 0;
}

.list-table-scroll {
  flex: 1 1 auto;
  min-height: 0;
  overflow-x: auto;
  overflow-y: auto;
  overscroll-behavior: contain;
}

.list-table-shell.has-more .list-table-scroll { -webkit-mask-image: linear-gradient(to left, #000 calc(100% - var(--sp-32)), transparent); mask-image: linear-gradient(to left, #000 calc(100% - var(--sp-32)), transparent); }
.list-table-shell.has-more-left .list-table-scroll { -webkit-mask-image: linear-gradient(to right, transparent, #000 var(--sp-32)); mask-image: linear-gradient(to right, transparent, #000 var(--sp-32)); }
.list-table-shell.has-more.has-more-left .list-table-scroll { -webkit-mask-image: linear-gradient(to right, transparent, #000 var(--sp-32), #000 calc(100% - var(--sp-32)), transparent); mask-image: linear-gradient(to right, transparent, #000 var(--sp-32), #000 calc(100% - var(--sp-32)), transparent); }

.list-empty {
  display: flex;
  flex: 1 1 auto;
  min-height: 0;
  flex-direction: column;
  justify-content: center;
}

.list-selection-footer {
  display: flex;
  flex: 0 0 auto;
  align-items: center;
  gap: var(--sp-8);
  flex-wrap: wrap;
  padding-top: var(--sp-12);
  border-top: 1px solid var(--color-border-2);
}

.list-pager {
  flex: 0 0 auto;
  margin-top: var(--sp-12);
}
</style>

<script setup lang="ts">
// The one footer for a tabular list: selection summary, always-visible total,
// page size, previous/next and jump. `displayedOnly` is for cursor APIs with no
// total; it replaces the page controls with "已显示 N 条" and leaves the list in
// charge of loading more.
import { computed, ref, watch } from 'vue'

const props = withDefaults(
  defineProps<{
    total?: number
    shown?: number
    page?: number
    pageSize?: number
    pageSizes?: number[]
    selectionCount?: number
    selectionLabel?: string
    displayedOnly?: boolean
    disabled?: boolean
    overflowHint?: string
  }>(),
  {
    total: 0,
    shown: 0,
    page: 1,
    pageSize: 20,
    pageSizes: () => [10, 20, 50],
    selectionCount: 0,
    selectionLabel: '项',
    displayedOnly: false,
    disabled: false,
    overflowHint: '',
  },
)

const emit = defineEmits<{
  (e: 'page-change', page: number): void
  (e: 'page-size-change', size: number): void
}>()

const pages = computed(() =>
  props.displayedOnly ? 1 : Math.max(1, Math.ceil(Math.max(0, props.total) / props.pageSize)),
)
const current = computed(() => Math.min(Math.max(1, props.page), pages.value))
// A single page still needs the total, but previous/next/jump would be dead
// controls. Keep the page-size choice and hide only the paging block.
const showPager = computed(() => !props.displayedOnly && pages.value > 1)
const jump = ref('')

watch(
  () => [current.value, pages.value],
  () => {
    jump.value = ''
  },
)

function go(page: number) {
  if (props.disabled) return
  const next = Math.min(Math.max(1, page), pages.value)
  if (next !== current.value) emit('page-change', next)
}

function changeSize(event: Event) {
  const size = Number((event.target as HTMLSelectElement).value)
  if (!Number.isFinite(size) || size === props.pageSize) return
  // Changing the page size is its own event: consumers reset the page in
  // their handler, so emitting page-change as well would fire it twice.
  emit('page-size-change', size)
}

function jumpToPage() {
  if (jump.value.trim() === '') return
  const target = Number(jump.value)
  jump.value = ''
  if (Number.isInteger(target)) go(target)
}
</script>

<template>
  <footer class="ui-table-footer">
    <div class="ui-table-footer-summary">
      <span v-if="selectionCount > 0" class="ui-table-selection" role="status">
        已选 {{ selectionCount }} {{ selectionLabel }}
      </span>
      <span class="ui-table-total" aria-live="polite">
        {{ displayedOnly ? `已显示 ${shown} 条` : `共 ${total} 条` }}
      </span>
      <span v-if="overflowHint" class="ui-table-overflow-hint">{{ overflowHint }}</span>
      <slot name="summary" />
    </div>

    <nav v-if="!displayedOnly" class="ui-table-pager" aria-label="列表分页">
      <label class="ui-table-field">
        <span>每页</span>
        <select :value="pageSize" :disabled="disabled" @change="changeSize">
          <option v-for="size in pageSizes" :key="size" :value="size">{{ size }}</option>
        </select>
        <span>条</span>
      </label>
      <template v-if="showPager">
        <span class="ui-table-page-count">{{ current }} / {{ pages }}</span>
        <button
          type="button"
          class="ui-table-step"
          :disabled="disabled || current <= 1"
          aria-label="上一页"
          @click="go(current - 1)"
        >
          ‹
        </button>
        <button
          type="button"
          class="ui-table-step"
          :disabled="disabled || current >= pages"
          aria-label="下一页"
          @click="go(current + 1)"
        >
          ›
        </button>
        <label class="ui-table-field">
          <span>跳至</span>
          <input
            v-model="jump"
            class="ui-table-jump"
            type="number"
            inputmode="numeric"
            min="1"
            :max="pages"
            :disabled="disabled"
            aria-label="跳转页码"
            @keydown.enter.prevent="jumpToPage"
          />
          <span>页</span>
        </label>
      </template>
    </nav>
  </footer>
</template>

<style scoped>
.ui-table-footer {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: var(--sp-8) var(--sp-16);
  padding-top: var(--sp-12);
  border-top: 1px solid var(--color-border-2);
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.ui-table-footer-summary,
.ui-table-pager,
.ui-table-field {
  display: flex;
  align-items: center;
  gap: var(--sp-8);
}

.ui-table-footer-summary {
  flex-wrap: wrap;
}

.ui-table-selection {
  color: var(--color-text-1);
  font-weight: 500;
}

.ui-table-overflow-hint {
  color: rgb(var(--primary-6));
}

.ui-table-pager {
  flex-wrap: wrap;
  justify-content: flex-end;
}

.ui-table-field select,
.ui-table-jump {
  height: var(--control-height-sm);
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-small);
  background: var(--color-bg-2);
  color: var(--color-text-1);
  font: inherit;
}

.ui-table-field select {
  padding: 0 var(--sp-4);
}

.ui-table-jump {
  width: var(--sp-32);
  padding: 0 var(--sp-4);
  text-align: center;
}

.ui-table-page-count {
  min-width: var(--sp-32);
  text-align: center;
}

.ui-table-step {
  display: inline-grid;
  width: var(--control-height-sm);
  height: var(--control-height-sm);
  place-items: center;
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-small);
  background: var(--color-bg-2);
  color: var(--color-text-1);
  font: inherit;
  font-size: var(--fs-section);
  line-height: 1;
  cursor: pointer;
}

.ui-table-step:hover:not(:disabled) {
  border-color: rgb(var(--primary-6));
  color: rgb(var(--primary-6));
}

.ui-table-step:disabled {
  cursor: not-allowed;
  opacity: 0.45;
}

@media (max-width: 720px) {
  .ui-table-footer,
  .ui-table-pager {
    justify-content: flex-start;
  }

  .ui-table-pager {
    gap: var(--sp-4);
  }
}
</style>

<script setup lang="ts">
// The phone toolbar cannot hold four rows of buttons. The secondary file
// actions collapse into this menu; the primary row stays visible.
import { UiButton } from '../../../components/ui'

withDefaults(
  defineProps<{
    selectedCount: number
    busy: boolean
    view: 'list' | 'grid'
  }>(),
  { selectedCount: 0, busy: false, view: 'list' },
)

const emit = defineEmits<{
  (e: 'compress'): void
  (e: 'trash'): void
  (e: 'view', view: 'list' | 'grid'): void
}>()

// A <details> menu does not close itself when a button inside it fires.
function close(event: Event) {
  const target = event.currentTarget as HTMLElement | null
  target?.closest('details')?.removeAttribute('open')
}

function compress(event: Event) {
  close(event)
  emit('compress')
}

function trash(event: Event) {
  close(event)
  emit('trash')
}

function view(event: Event, next: 'list' | 'grid') {
  close(event)
  emit('view', next)
}
</script>

<template>
  <details class="more">
    <summary class="more-trigger">更多</summary>
    <div class="more-pop">
      <UiButton :disabled="!selectedCount || busy" long @click="compress($event)">
        压缩所选<span v-if="selectedCount">（{{ selectedCount }}）</span>
      </UiButton>
      <UiButton long @click="trash($event)">回收站</UiButton>
      <div class="more-view" role="group" aria-label="文件视图">
        <UiButton
          size="small"
          :type="view === 'list' ? 'primary' : 'secondary'"
          @click="view($event, 'list')"
        >
          列表
        </UiButton>
        <UiButton
          size="small"
          :type="view === 'grid' ? 'primary' : 'secondary'"
          @click="view($event, 'grid')"
        >
          卡片
        </UiButton>
      </div>
    </div>
  </details>
</template>

<style scoped>
.more {
  display: none;
  position: relative;
}

.more-trigger {
  display: inline-flex;
  min-height: var(--control-height-sm);
  align-items: center;
  padding: 0 var(--sp-8);
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-small);
  background: var(--color-bg-2);
  color: var(--color-text-2);
  cursor: pointer;
  font-size: var(--fs-hint);
  list-style: none;
  white-space: nowrap;
}

.more-trigger::-webkit-details-marker {
  display: none;
}

.more-pop {
  position: absolute;
  top: calc(100% + var(--sp-8));
  right: 0;
  z-index: var(--z-popover);
  display: flex;
  width: var(--size-200);
  flex-direction: column;
  gap: var(--sp-8);
  padding: var(--sp-8);
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-medium);
  background: var(--color-bg-popup);
  box-shadow: var(--shadow-menu);
}

.more-view {
  display: flex;
  gap: var(--sp-4);
}

.more-view > * {
  flex: 1;
}

@media (max-width: 900px) {
  .more {
    display: block;
  }
}
</style>

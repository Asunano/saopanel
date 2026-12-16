<script setup lang="ts">
// One collapsible 说明 row. It replaces the always-on info alert a tab used to
// render above its table: the same words, but a single line until the operator
// asks for them, so the table keeps the viewport it was given.
//
// The disclosure is Arco's collapse. A native details element owned the open
// state, the keyboard (Tab to its summary, Enter or Space to toggle) and the
// expanded state it reported to assistive tech. UiCollapseItem adds the two
// keys Arco's header lacks and ties the header to its region, so the row
// behaves the same while its surface is Arco's.
import { UiCollapse, UiCollapseItem } from '../../../components/ui'

defineProps<{ title: string }>()
</script>

<template>
  <UiCollapse class="note">
    <UiCollapseItem value="note">
      <template #header>
        <span class="note-label">说明</span>
        <span class="note-sep" aria-hidden="true">·</span>
        <span class="note-title">{{ title }}</span>
      </template>
      <div class="note-body">
        <slot />
      </div>
    </UiCollapseItem>
  </UiCollapse>
</template>

<style scoped>
/* Layout only: the box, the header and the open/closed surface are Arco's. */
.note {
  min-width: 0;
  max-width: 100%;
}

.note-label {
  font-weight: 500;
}

.note-sep {
  margin: 0 var(--sp-4);
}

.note-body {
  display: flex;
  min-width: 0;
  flex-direction: column;
  gap: var(--sp-8);
}

/* Slot content belongs to the calling tab, so it is reached with :slotted. */
.note-body :slotted(p) {
  margin: 0;
  overflow-wrap: anywhere;
}

.note-body :slotted(code) {
  font-family: var(--font-mono);
  font-size: var(--fs-hint);
  overflow-wrap: anywhere;
}
</style>

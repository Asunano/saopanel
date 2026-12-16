<script setup lang="ts">
// Label / control / hint / status. The hint column is for context that would
// otherwise become a second paragraph under every input; below 900px it moves
// under the control instead of squeezing it.
import UiTag from './UiTag.vue'
import { statusColor, type StatusTone } from './tone'

withDefaults(
  defineProps<{
    label: string
    hint?: string
    status?: string
    statusTone?: StatusTone
    controlId?: string
    required?: boolean
    compact?: boolean
  }>(),
  { hint: '', status: '', statusTone: 'neutral', controlId: '', required: false, compact: false },
)
</script>

<template>
  <div class="ui-settings-row" :class="{ 'is-compact': compact }" role="group" :aria-label="label">
    <div class="ui-settings-label">
      <label v-if="controlId" :for="controlId">{{ label }}</label>
      <span v-else>{{ label }}</span>
      <span v-if="required" class="ui-settings-required" aria-hidden="true">*</span>
    </div>
    <div class="ui-settings-control">
      <slot name="control" />
      <slot />
    </div>
    <div class="ui-settings-meta">
      <UiTag v-if="status" size="small" :color="statusColor(statusTone)">{{ status }}</UiTag>
      <slot name="status" />
      <p v-if="hint" class="ui-settings-hint">{{ hint }}</p>
      <slot name="hint" />
    </div>
  </div>
</template>

<style scoped>
.ui-settings-row {
  display: grid;
  grid-template-columns: minmax(120px, 160px) minmax(0, 1fr) minmax(140px, 220px);
  align-items: start;
  gap: var(--sp-8) var(--sp-16);
  padding: var(--sp-12) 0;
  border-bottom: 1px solid var(--color-border-1);
}

.ui-settings-row:last-child {
  border-bottom: 0;
}

/*
 * A dialog is narrower than a page, so the third column would take the space
 * the control needs: `compact` is the same two-column shape the ≤1440px rule
 * below applies, available at any width.
 */
.ui-settings-row.is-compact {
  grid-template-columns: minmax(120px, 160px) minmax(0, 1fr);
}

.ui-settings-row.is-compact .ui-settings-meta {
  grid-column: 2;
}

.ui-settings-label {
  display: flex;
  align-items: center;
  gap: var(--sp-4);
  min-height: var(--control-height-sm);
  color: var(--color-text-1);
  font-size: var(--fs-body);
  font-weight: 500;
}

.ui-settings-required {
  color: rgb(var(--danger-6));
}

.ui-settings-control {
  display: flex;
  min-width: 0;
  max-width: var(--size-480);
  flex-direction: column;
  gap: var(--sp-8);
}

.ui-settings-meta {
  display: flex;
  min-width: 0;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-4) var(--sp-8);
  color: var(--color-text-3);
  font-size: var(--fs-hint);
  line-height: 1.5;
}

.ui-settings-hint {
  margin: 0;
}

/*
 * A settings card can be half the page width on a 1366 laptop. At that size
 * the hint column steals the space the value needs and long paths wrap into
 * one or two characters per line. Move the hint under the control while
 * keeping the label column aligned with the rest of the card.
 */
@media (max-width: 1440px) {
  .ui-settings-row {
    grid-template-columns: minmax(120px, 160px) minmax(0, 1fr);
  }

  .ui-settings-meta {
    grid-column: 2;
  }
}

@media (max-width: 900px) {
  .ui-settings-row {
    grid-template-columns: minmax(0, 1fr);
    gap: var(--sp-8);
  }

  .ui-settings-label {
    min-height: 0;
  }

  .ui-settings-control {
    max-width: none;
  }

  .ui-settings-meta {
    grid-column: 1;
  }
}
</style>

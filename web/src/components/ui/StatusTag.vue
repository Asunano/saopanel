<script setup lang="ts">
// One status vocabulary for every page. Colour is always paired with text and
// the tone is a closed union, so a caller cannot smuggle a raw hex colour in.
import { computed } from 'vue'
import { isStatusTone, type StatusTone } from './tone'

const props = withDefaults(
  defineProps<{
    tone: StatusTone
    text: string
    dot?: boolean
  }>(),
  { dot: false },
)

const tone = computed(() => (isStatusTone(props.tone) ? props.tone : 'neutral'))
</script>

<template>
  <span class="ui-status-tag" :class="`is-${tone}`">
    <span v-if="dot" class="ui-status-dot" aria-hidden="true" />
    <slot>{{ text }}</slot>
  </span>
</template>

<style scoped>
.ui-status-tag {
  --status-fg: var(--color-text-2);
  --status-bg: var(--color-fill-2);
  --status-border: var(--color-border-2);
  display: inline-flex;
  min-height: var(--tag-height);
  align-items: center;
  gap: var(--sp-4);
  padding: 0 var(--sp-8);
  border: 1px solid var(--status-border);
  border-radius: var(--border-radius-round);
  background: var(--status-bg);
  color: var(--status-fg);
  font-size: var(--fs-hint);
  font-weight: 500;
  line-height: 1.5;
  white-space: nowrap;
}

.ui-status-tag.is-success {
  --status-fg: rgb(var(--success-6));
  --status-bg: rgba(var(--success-6), 0.12);
  --status-border: rgba(var(--success-6), 0.24);
}

.ui-status-tag.is-warning {
  --status-fg: rgb(var(--warning-6));
  --status-bg: rgba(var(--warning-6), 0.14);
  --status-border: rgba(var(--warning-6), 0.26);
}

.ui-status-tag.is-danger {
  --status-fg: rgb(var(--danger-6));
  --status-bg: rgba(var(--danger-6), 0.12);
  --status-border: rgba(var(--danger-6), 0.24);
}

.ui-status-tag.is-info {
  --status-fg: rgb(var(--primary-6));
  --status-bg: rgba(var(--primary-6), 0.1);
  --status-border: rgba(var(--primary-6), 0.22);
}

.ui-status-dot {
  width: var(--sp-4);
  height: var(--sp-4);
  flex: 0 0 var(--sp-4);
  border-radius: var(--border-radius-round);
  background: currentColor;
}
</style>

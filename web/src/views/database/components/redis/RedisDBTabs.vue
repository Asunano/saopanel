<script setup lang="ts">
// Horizontal DB strip modelled on the Redis management page: DB0..DB15 are
// always listed, extra non-empty DBs reported by INFO are appended. Native
// buttons keep every tab reachable with Tab and activated with Enter/Space.
const props = defineProps<{
  tabs: { index: number; keys: number }[]
  modelValue: number
}>()

const emit = defineEmits<{ (e: 'update:modelValue', index: number): void }>()

function select(index: number) {
  if (index === props.modelValue) return
  emit('update:modelValue', index)
}
</script>

<template>
  <div class="db-tabs" role="tablist" aria-label="Redis 数据库">
    <button
      v-for="db in tabs"
      :key="db.index"
      type="button"
      role="tab"
      class="db-tab"
      :class="{ 'is-active': db.index === modelValue }"
      :aria-selected="db.index === modelValue"
      @click="select(db.index)"
    >
      {{ `DB${db.index} [${db.keys}]` }}
    </button>
  </div>
</template>

<style scoped>
.db-tabs {
  display: flex;
  width: 100%;
  min-width: 0;
  max-width: 100%;
  gap: var(--sp-4);
  padding: var(--sp-4) 0;
  overflow-x: auto;
  border-bottom: 1px solid var(--color-border-2);
  white-space: nowrap;
  overscroll-behavior-x: contain;
}

.db-tab {
  flex: 0 0 auto;
  padding: var(--sp-8) var(--sp-12);
  border: 0;
  border-bottom: 2px solid transparent;
  background: transparent;
  color: var(--color-text-3);
  font: inherit;
  font-size: var(--fs-body);
  line-height: 1.4;
  cursor: pointer;
}

.db-tab:hover {
  color: var(--color-text-1);
}

.db-tab.is-active {
  border-bottom-color: rgb(var(--primary-6));
  color: rgb(var(--primary-6));
  font-weight: 600;
}

.db-tab:focus-visible {
  border-radius: var(--border-radius-small);
  outline: 2px solid rgb(var(--primary-6));
  outline-offset: -2px;
}
</style>

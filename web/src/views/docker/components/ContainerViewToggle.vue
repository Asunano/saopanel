<script setup lang="ts">
defineProps<{ modelValue: 'table' | 'cards' }>()
const emit = defineEmits<{ (e: 'update:modelValue', value: 'table' | 'cards'): void }>()
</script>

<template>
  <div class="view-toggle" role="group" aria-label="容器视图">
    <button
      type="button"
      :class="{ active: modelValue === 'table' }"
      :aria-pressed="modelValue === 'table'"
      @click="emit('update:modelValue', 'table')"
    >
      表格
    </button>
    <button
      type="button"
      :class="{ active: modelValue === 'cards' }"
      :aria-pressed="modelValue === 'cards'"
      @click="emit('update:modelValue', 'cards')"
    >
      卡片
    </button>
  </div>
</template>

<style scoped>
.view-toggle {
  display: inline-flex;
  overflow: hidden;
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-small);
  background: var(--color-bg-2);
}

.view-toggle button {
  min-height: var(--control-height-sm);
  padding: 0 var(--sp-8);
  border: 0;
  background: transparent;
  color: var(--color-text-2);
  cursor: pointer;
  font: inherit;
  font-size: var(--fs-hint);
}

.view-toggle button + button {
  border-left: 1px solid var(--color-border-2);
}

.view-toggle button.active {
  background: rgba(var(--primary-6), 0.1);
  color: rgb(var(--primary-6));
  font-weight: 500;
}

@media (max-width: 720px) {
  .view-toggle {
    flex: 1 1 auto;
  }

  .view-toggle button {
    flex: 1;
  }
}
</style>

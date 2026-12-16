<script setup lang="ts">
// The table/card switch is a pair of Arco buttons; the component owns only the
// two-value contract, not a private segmented-control skin.
import { UiButton } from '../../../components/ui'

defineProps<{ modelValue: 'table' | 'cards' }>()
const emit = defineEmits<{ (e: 'update:modelValue', value: 'table' | 'cards'): void }>()
</script>

<template>
  <div class="view-toggle" role="group" aria-label="容器视图">
    <UiButton
      size="small"
      :type="modelValue === 'table' ? 'primary' : 'secondary'"
      :aria-pressed="modelValue === 'table'"
      @click="emit('update:modelValue', 'table')"
    >
      表格
    </UiButton>
    <UiButton
      size="small"
      :type="modelValue === 'cards' ? 'primary' : 'secondary'"
      :aria-pressed="modelValue === 'cards'"
      @click="emit('update:modelValue', 'cards')"
    >
      卡片
    </UiButton>
  </div>
</template>

<style scoped>
.view-toggle {
  display: inline-flex;
  gap: var(--sp-4);
}

@media (max-width: 720px) {
  .view-toggle {
    flex: 1 1 auto;
  }

  .view-toggle > * {
    flex: 1;
  }
}
</style>

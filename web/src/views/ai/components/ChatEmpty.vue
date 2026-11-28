<script setup lang="ts">
// The empty transcript when a model exists: three concrete starting points.
// Clicking one only fills the composer — sending stays a human action.

import { UiButton } from '../../../components/ui'

const examples = [
  '读一下 /var/log/saopanel/panel.log 最近 20 行',
  '这台机器的负载怎么样？有没有异常服务？',
  '把 /var/www/demo/index.html 改成 hello',
]

const emit = defineEmits<{ (e: 'pick', text: string): void }>()
</script>

<template>
  <div class="empty">
    <p class="lead">还没有对话。可以这样开始：</p>
    <UiButton
      v-for="example in examples"
      :key="example"
      class="example"
      long
      @click="emit('pick', example)"
    >
      {{ example }}
    </UiButton>
  </div>
</template>

<style scoped>
.empty {
  display: flex;
  flex-direction: column;
  gap: var(--sp-8);
  align-items: flex-start;
}

.lead {
  margin: 0;
  font-size: var(--fs-body);
  color: var(--color-text-3);
}

.example {
  max-width: 520px;
}
</style>

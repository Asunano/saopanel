<script setup lang="ts">
import { UiButton } from '../../../components/ui'
import { shortcutPrompts } from '../shortcuts'

const emit = defineEmits<{ (e: 'pick', text: string): void }>()
</script>

<template>
  <div class="empty">
    <p class="title">有什么我能帮你的吗？</p>
    <p class="lead">
      可以让我巡检服务器、查日志或定位异常；写操作会先请你确认。
    </p>
    <div class="prompts">
      <UiButton
        v-for="prompt in shortcutPrompts"
        :key="prompt.label"
        class="prompt"
        long
        @click="emit('pick', prompt.prompt)"
      >
        {{ prompt.label }}
      </UiButton>
    </div>
  </div>
</template>

<style scoped>
.empty {
  display: flex;
  width: 100%;
  max-width: 680px;
  margin: auto;
  flex-direction: column;
  align-items: center;
  gap: var(--sp-8);
  padding: var(--sp-16) 0;
  text-align: center;
}

.title {
  margin: 0;
  color: var(--color-text-1);
  font-size: var(--fs-page);
  font-weight: 600;
}

.lead {
  max-width: 52ch;
  margin: 0;
  color: var(--color-text-3);
  font-size: var(--fs-body);
  line-height: 1.5;
}

.prompts {
  display: flex;
  width: 100%;
  flex-wrap: wrap;
  justify-content: center;
  gap: var(--sp-8);
  margin-top: var(--sp-8);
}

.prompt {
  flex: 1 1 180px;
  max-width: 280px;
}

@media (max-width: 520px) {
  .prompt {
    flex-basis: 100%;
    max-width: none;
  }
}
</style>

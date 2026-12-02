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
    <div class="prompts" role="group" aria-label="快捷提示">
      <UiButton
        v-for="prompt in shortcutPrompts"
        :key="prompt.label"
        class="prompt"
        long
        @click="emit('pick', prompt.prompt)"
      >
        <span class="prompt-label">{{ prompt.label }}</span>
        <span class="prompt-arrow" aria-hidden="true">↗</span>
      </UiButton>
    </div>
  </div>
</template>

<style scoped>
.empty {
  display: flex;
  width: 100%;
  max-width: 720px;
  margin: auto;
  flex-direction: column;
  align-items: center;
  gap: var(--sp-12);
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
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  width: 100%;
  max-width: 620px;
  gap: var(--sp-8);
  margin-top: var(--sp-4);
}

.prompt {
  min-height: var(--control-height);
  justify-content: flex-start;
  padding-inline: var(--sp-12);
  text-align: left;
}

.prompt-label {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.prompt-arrow {
  margin-left: auto;
  color: var(--color-text-3);
}

@media (max-width: 520px) {
  .prompts {
    grid-template-columns: minmax(0, 1fr);
  }

  .prompt {
    width: 100%;
  }
}
</style>

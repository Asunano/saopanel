<script setup lang="ts">
// P10 T10: the template gallery. A template only prefills the editor; saving
// still goes through the agent's validateComposeFile, so this is never an
// "install app" path.
import { UiButton, UiModal, UiTag } from '../../../components/ui'
import { COMPOSE_TEMPLATES } from '../composeTemplates'

defineProps<{ visible: boolean }>()
const emit = defineEmits<{
  (e: 'update:visible', value: boolean): void
  (e: 'select', id: string): void
}>()

function choose(id: string) {
  emit('select', id)
  emit('update:visible', false)
}
</script>

<template>
  <UiModal
    :visible="visible"
    title="编排模板"
    :width="720"
    @cancel="emit('update:visible', false)"
  >
    <p class="hint">
      模板是随面板发布的示例片段，不是“一键安装应用”。选择后只预填编辑器，保存仍受同一
      compose 校验约束。
    </p>
    <div class="templates">
      <button
        v-for="item in COMPOSE_TEMPLATES"
        :key="item.id"
        type="button"
        class="template"
        @click="choose(item.id)"
      >
        <span class="template-head">
          <strong>{{ item.name }}</strong>
          <UiTag size="small" color="gray">示例片段</UiTag>
        </span>
        <span class="hint">{{ item.description }}</span>
      </button>
    </div>
    <template #footer>
      <div class="actions">
        <UiButton @click="emit('update:visible', false)">关闭</UiButton>
      </div>
    </template>
  </UiModal>
</template>

<style scoped>
.templates {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(var(--size-260), 1fr));
  gap: var(--sp-8);
  margin-top: var(--sp-12);
}

.template {
  display: flex;
  min-width: 0;
  flex-direction: column;
  gap: var(--sp-4);
  padding: var(--sp-12);
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-medium);
  background: var(--color-bg-1);
  color: var(--color-text-1);
  cursor: pointer;
  font: inherit;
  text-align: left;
}

.template:hover,
.template:focus-visible {
  border-color: rgba(var(--primary-6), 0.4);
}

.template-head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: var(--sp-4);
}

.actions {
  display: flex;
  justify-content: flex-end;
  margin-top: var(--sp-16);
}

.hint {
  margin: 0;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}
</style>

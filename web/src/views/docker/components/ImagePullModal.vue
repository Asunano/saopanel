<script setup lang="ts">
import { ref, watch } from 'vue'
import {
  UiAlert,
  UiButton,
  UiInput,
  UiModal,
} from '../../../components/ui'

defineProps<{ busy: boolean; error: string }>()
const visible = defineModel<boolean>('visible', { required: true })
const emit = defineEmits<{ (e: 'submit', reference: string): void }>()
const reference = ref('')

watch(visible, (open) => {
  if (open) reference.value = ''
})

function submit() {
  const value = reference.value.trim()
  if (!value) return
  emit('submit', value)
}
</script>

<template>
  <UiModal
    :visible="visible"
    title="拉取镜像"
    :width="600"
    :footer="false"
    :mask-closable="!busy"
    @cancel="!busy && (visible = false)"
  >
    <UiAlert type="info" title="从镜像仓库拉取">
      参照 Docker 的 repository:tag 或 repository@sha256 语法。拉取可能需要两分钟；
      这是宿主机级操作，不受容器白名单限制。
    </UiAlert>

    <UiAlert v-if="error" type="error" title="拉取失败">
      {{ error }}
    </UiAlert>

    <label class="field">
      <span>镜像引用</span>
      <UiInput
        v-model="reference"
        placeholder="例如 nginx:1.27 或 registry.example.com/team/app:1.0"
        autocomplete="off"
        :disabled="busy"
        @keyup.enter="submit"
      />
    </label>

    <div class="actions">
      <UiButton :disabled="busy" @click="visible = false">取消</UiButton>
      <UiButton
        type="primary"
        :loading="busy"
        :disabled="!reference.trim()"
        @click="submit"
      >
        开始拉取
      </UiButton>
    </div>
  </UiModal>
</template>

<style scoped>
.field {
  display: flex;
  flex-direction: column;
  gap: var(--sp-8);
  margin-top: var(--sp-16);
}

.field span {
  color: var(--color-text-2);
  font-size: var(--fs-hint);
}

.actions {
  display: flex;
  justify-content: flex-end;
  gap: var(--sp-8);
  margin-top: var(--sp-24);
}
</style>

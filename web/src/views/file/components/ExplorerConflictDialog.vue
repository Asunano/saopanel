<script setup lang="ts">
// One conflict answer for the whole paste, exactly like Explorer's "apply to
// all" checkbox. The backend receives the answer with the batch and resolves
// each name the same way.
import { UiAlert, UiButton, UiModal } from '../../../components/ui'

const props = defineProps<{ names: string[]; busy?: boolean }>()
const visible = defineModel<boolean>('visible', { required: true })
const emit = defineEmits<{ (e: 'choose', value: 'overwrite' | 'skip' | 'rename' | 'cancel'): void }>()

function choose(value: 'overwrite' | 'skip' | 'rename' | 'cancel') {
  if (props.busy) return
  emit('choose', value)
  if (value === 'cancel') visible.value = false
}
</script>

<template>
  <UiModal :visible="visible" title="目标已存在" :width="560" :footer="false" :busy="busy" @cancel="choose('cancel')">
    <UiAlert type="warning" title="粘贴会与已有项目重名">
      已存在 {{ names.length }} 项。选择对全部冲突项生效的处理方式。
    </UiAlert>
    <ul class="names">
      <li v-for="name in names.slice(0, 12)" :key="name" class="mono">{{ name }}</li>
      <li v-if="names.length > 12" class="hint">还有 {{ names.length - 12 }} 项…</li>
    </ul>
    <div class="actions">
      <UiButton :disabled="busy" :loading="busy" @click="choose('cancel')">取消</UiButton>
      <UiButton :disabled="busy" :loading="busy" @click="choose('skip')">跳过</UiButton>
      <UiButton :disabled="busy" :loading="busy" @click="choose('rename')">保留两者</UiButton>
      <UiButton type="primary" :disabled="busy" :loading="busy" @click="choose('overwrite')">覆盖</UiButton>
    </div>
  </UiModal>
</template>

<style scoped>
.names { margin: var(--sp-12) 0; padding-left: var(--sp-24); max-height: var(--size-200); overflow: auto; }
.actions { display: flex; justify-content: flex-end; gap: var(--sp-8); margin-top: var(--sp-16); flex-wrap: wrap; }
</style>

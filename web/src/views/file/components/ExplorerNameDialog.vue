<script setup lang="ts">
// The one name prompt of the Explorer: new folder, new empty file and rename.
// A name is one component; the backend re-validates, so this is convenience.
import { computed, ref, watch } from 'vue'
import { UiAlert, UiButton, UiInput, UiModal } from '../../../components/ui'

const props = defineProps<{
  title: string
  label: string
  initial?: string
  hint?: string
  busy?: boolean
}>()
const visible = defineModel<boolean>('visible', { required: true })
const emit = defineEmits<{ (e: 'submit', value: string): void }>()
const value = ref('')
const error = ref('')
const invalid = computed(() => {
  const text = value.value.trim()
  return !text || text === '.' || text === '..' || text.includes('/') || text.includes('\u0000')
})

watch(visible, (open) => {
  if (!open) return
  value.value = props.initial ?? ''
  error.value = ''
})

function submit() {
  if (props.busy) return
  const text = value.value.trim()
  if (invalid.value) {
    error.value = '名称不能为空，不能包含 /，也不能是 . 或 ..'
    return
  }
  error.value = ''
  emit('submit', text)
}
</script>

<template>
  <UiModal :visible="visible" :title="title" :width="480" :footer="false" :busy="busy" @cancel="visible = false">
    <div class="field">
      <label class="label" for="explorer-name">{{ label }}</label>
      <UiInput id="explorer-name" v-model="value" :placeholder="initial" autocomplete="off" @press-enter="submit" />
      <span v-if="hint" class="hint">{{ hint }}</span>
    </div>
    <UiAlert v-if="error" type="error">{{ error }}</UiAlert>
    <div class="actions">
      <UiButton :disabled="busy" @click="visible = false">取消</UiButton>
      <UiButton type="primary" :loading="busy" :disabled="busy" @click="submit">确定</UiButton>
    </div>
  </UiModal>
</template>

<style scoped>
.field { display: flex; flex-direction: column; gap: var(--sp-4); margin: var(--sp-12) 0; }
.label { color: var(--color-text-2); }
.actions { display: flex; justify-content: flex-end; gap: var(--sp-8); margin-top: var(--sp-16); }
</style>

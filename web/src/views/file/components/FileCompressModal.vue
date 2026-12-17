<script setup lang="ts">
// Compress the current selection. The format is explicit; the destination is
// an absolute path under a writable root, checked by policy on the server.
import { computed, ref, watch } from 'vue'
import { UiAlert, UiButton, UiInput, UiModal, UiSelect } from '../../../components/ui'

const props = defineProps<{ currentDir: string; count: number; busy: boolean }>()
const visible = defineModel<boolean>('visible', { required: true })
const emit = defineEmits<{ (e: 'submit', value: { dest: string; format: string }): void }>()

const dest = ref('')
const format = ref('zip')
const error = ref('')

const formats = [
  { label: 'ZIP (.zip)', value: 'zip' },
  { label: 'tar.gz (.tar.gz)', value: 'tar.gz' },
]

const defaultName = computed(() => {
  const stamp = new Date().toISOString().slice(0, 19).replace(/:/g, '').replace('T', '-')
  const dir = props.currentDir === '/' ? '' : props.currentDir.replace(/\/$/, '')
  return `${dir}/archive-${stamp}.zip`
})

watch(visible, (open) => {
  if (!open) return
  dest.value = defaultName.value
  format.value = 'zip'
  error.value = ''
})

function switchFormat(value: unknown) {
  if (typeof value !== 'string') return
  format.value = value
  if (/\.(zip|tar\.gz|tgz)$/i.test(dest.value)) {
    dest.value = dest.value.replace(/\.(zip|tar\.gz|tgz)$/i, value === 'zip' ? '.zip' : '.tar.gz')
  }
}

function submit() {
  if (props.busy) return
  const target = dest.value.trim()
  if (!target.startsWith('/')) {
    error.value = '目标必须是绝对路径（以 / 开头）'
    return
  }
  if (!props.count) {
    error.value = '请先勾选要压缩的文件或目录'
    return
  }
  error.value = ''
  emit('submit', { dest: target, format: format.value })
}
</script>

<template>
  <UiModal :visible="visible" title="压缩所选" :width="620" :footer="false" :busy="busy" @cancel="visible = false">
    <UiAlert type="info" title="压缩在面板的临时目录完成，再原子替换目标文件">
      已选择 {{ count }} 项。符号链接会被跳过并计入结果。
    </UiAlert>
    <div class="field" role="group" aria-labelledby="file-compress-format-label">
      <span id="file-compress-format-label" class="label">格式</span>
      <UiSelect
        class="select"
        :model-value="format"
        :options="formats"
        @change="switchFormat"
      />
    </div>
    <div class="field">
      <label class="label" for="file-compress-dest">目标归档（绝对路径）</label>
      <UiInput id="file-compress-dest" v-model="dest" autocomplete="off" />
    </div>
    <UiAlert v-if="error" type="error">{{ error }}</UiAlert>
    <div class="actions">
      <UiButton :disabled="busy" @click="visible = false">取消</UiButton>
      <UiButton type="primary" :loading="busy" :disabled="busy" @click="submit">开始压缩</UiButton>
    </div>
  </UiModal>
</template>

<style scoped>
.field {
  display: flex;
  flex-direction: column;
  gap: var(--sp-4);
  margin: var(--sp-12) 0;
}

.label {
  color: var(--color-text-2);
  font-size: var(--fs-body);
}

.select {
  width: 100%;
}

.actions {
  display: flex;
  justify-content: flex-end;
  gap: var(--sp-8);
  margin-top: var(--sp-16);
}
</style>

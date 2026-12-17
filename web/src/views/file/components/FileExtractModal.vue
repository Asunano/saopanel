<script setup lang="ts">
// Extract one archive. The default target strips the archive extension so
// "site.zip" becomes "site"; an existing target is refused by the server.
import { ref, watch } from 'vue'
import type { FileEntry } from '../../../api/file'
import { UiAlert, UiButton, UiInput, UiModal } from '../../../components/ui'

const props = defineProps<{ entry: FileEntry | null; currentDir: string; busy: boolean }>()
const visible = defineModel<boolean>('visible', { required: true })
const emit = defineEmits<{ (e: 'submit', dest: string): void }>()

const dest = ref('')
const error = ref('')

function stem(name: string): string {
  return name.replace(/\.(tar\.gz|tgz|zip)$/i, '')
}

watch(visible, (open) => {
  if (!open) return
  const dir = props.currentDir === '/' ? '' : props.currentDir.replace(/\/$/, '')
  dest.value = props.entry ? `${dir}/${stem(props.entry.name)}` : ''
  error.value = ''
})

function submit() {
  if (props.busy) return
  const target = dest.value.trim()
  if (!target.startsWith('/')) {
    error.value = '目标目录必须是绝对路径（以 / 开头）'
    return
  }
  error.value = ''
  emit('submit', target)
}
</script>

<template>
  <UiModal
    :visible="visible"
    :title="entry ? `解压 · ${entry.name}` : '解压'"
    :width="620"
    :footer="false"
    :busy="busy"
    @cancel="visible = false"
  >
    <p v-if="entry" class="mono source">{{ entry.path }}</p>
    <UiAlert type="info" title="安全限制">
      拒绝绝对路径、..、符号链接与超大条目；解压先写入临时目录，再整体移入目标。
    </UiAlert>
    <div class="field">
      <label class="label" for="file-extract-dest">目标目录（绝对路径）</label>
      <UiInput id="file-extract-dest" v-model="dest" autocomplete="off" />
    </div>
    <UiAlert v-if="error" type="error">{{ error }}</UiAlert>
    <div class="actions">
      <UiButton :disabled="busy" @click="visible = false">取消</UiButton>
      <UiButton type="primary" :loading="busy" :disabled="busy" @click="submit">开始解压</UiButton>
    </div>
  </UiModal>
</template>

<style scoped>
.source {
  margin: 0 0 var(--sp-8);
  color: var(--color-text-3);
  font-size: var(--fs-hint);
  word-break: break-all;
}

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

.mono {
  font-family: var(--font-mono);
  font-size: var(--fs-hint);
}

.actions {
  display: flex;
  justify-content: flex-end;
  gap: var(--sp-8);
  margin-top: var(--sp-16);
}
</style>

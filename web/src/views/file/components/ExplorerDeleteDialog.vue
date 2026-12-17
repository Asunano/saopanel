<script setup lang="ts">
// Delete confirmation. Trash is the default; permanent delete is the one
// irreversible action and repeats DELETE to the agent.
import { computed, ref, watch } from 'vue'
import type { FileEntry } from '../../../api/file'
import { UiAlert, UiButton, UiInput, UiModal } from '../../../components/ui'

const props = defineProps<{ entries: FileEntry[]; busy?: boolean }>()
const visible = defineModel<boolean>('visible', { required: true })
const emit = defineEmits<{ (e: 'confirm', value: { permanent: boolean }): void }>()
const permanent = ref(false)
const typed = ref('')
const names = computed(() => props.entries.map((entry) => entry.name))
const sensitive = computed(() => props.entries.filter((entry) => entry.sensitive).length)
const canSubmit = computed(() => !permanent.value || typed.value.trim() === 'DELETE')

watch(visible, (open) => {
  if (open) {
    permanent.value = false
    typed.value = ''
  }
})

function submit() {
  if (!canSubmit.value || props.busy) return
  emit('confirm', { permanent: permanent.value })
}
</script>

<template>
  <UiModal :visible="visible" title="删除" :width="560" :footer="false" :busy="busy" @cancel="visible = false">
    <UiAlert type="warning" title="确认删除这些项目">
      共 {{ entries.length }} 项。默认移入回收站，可恢复；永久删除不可恢复。
    </UiAlert>
    <ul class="names">
      <li v-for="entry in entries.slice(0, 10)" :key="entry.path" class="mono">
        {{ entry.name }}<span v-if="entry.sensitive" class="sensitive">（敏感）</span>
      </li>
      <li v-if="entries.length > 10" class="hint">还有 {{ entries.length - 10 }} 项…</li>
    </ul>
    <UiAlert v-if="sensitive" type="warning" title="包含敏感文件">
      其中 {{ sensitive }} 项带敏感标记（密钥、密码或面板 secret）。删除仍然允许。
    </UiAlert>
    <label class="perm">
      <input v-model="permanent" type="checkbox" />
      <span>永久删除（不进入回收站）</span>
    </label>
    <div v-if="permanent" class="field">
      <label class="label" for="delete-confirm">输入 DELETE 确认</label>
      <UiInput id="delete-confirm" v-model="typed" placeholder="DELETE" autocomplete="off" />
    </div>
    <div class="actions">
      <UiButton :disabled="busy" @click="visible = false">取消</UiButton>
      <UiButton type="primary" status="danger" :loading="busy" :disabled="!canSubmit" @click="submit">
        删除
      </UiButton>
    </div>
  </UiModal>
</template>

<style scoped>
.names { margin: var(--sp-12) 0; padding-left: var(--sp-24); max-height: 160px; overflow: auto; }
.sensitive { color: rgb(var(--danger-6)); }
.perm { display: flex; align-items: center; gap: var(--sp-8); margin: var(--sp-12) 0; }
.field { display: flex; flex-direction: column; gap: var(--sp-4); margin: var(--sp-12) 0; }
.label { color: var(--color-text-2); }
.actions { display: flex; justify-content: flex-end; gap: var(--sp-8); margin-top: var(--sp-16); }
</style>

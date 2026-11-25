<script setup lang="ts">
import { computed, ref } from 'vue'
import { UiAlert, UiButton, UiInput, UiModal, toast } from '../../../components/ui'
import {
  approveDatabaseImport,
  DatabaseError,
  importDatabaseFile,
  type DatabaseSource,
} from '../../../api/database'

const props = defineProps<{ source: DatabaseSource }>()
const emit = defineEmits<{ (e: 'done'): void }>()

const visible = ref(false)
const file = ref<File | null>(null)
const confirm = ref('')
const input = ref<HTMLInputElement | null>(null)
const busy = ref(false)
const error = ref('')

const target = computed(() => props.source.database || '')
const canImport = computed(
  () => Boolean(file.value) && Boolean(target.value) && confirm.value.trim() === target.value,
)

function open() {
  if (!target.value) {
    toast.error('注册信息里没有目标数据库名')
    return
  }
  file.value = null
  confirm.value = ''
  error.value = ''
  visible.value = true
}

function onFile(event: Event) {
  file.value = (event.target as HTMLInputElement).files?.[0] ?? null
}

function close() {
  visible.value = false
  if (input.value) input.value.value = ''
  file.value = null
  confirm.value = ''
}

async function submit() {
  const f = file.value
  const db = target.value
  if (!f || !db || !canImport.value) return
  busy.value = true
  error.value = ''
  try {
    const nonce = await approveDatabaseImport(props.source.id, f.name, db)
    await importDatabaseFile(props.source.id, f, nonce)
    toast.success('导入任务已提交，失败时会尝试恢复导入前的数据')
    close()
    emit('done')
  } catch (e) {
    error.value = e instanceof DatabaseError ? `${e.code}: ${e.message}` : String(e)
  } finally {
    busy.value = false
  }
}

defineExpose({ open })
</script>

<template>
  <UiModal :visible="visible" title="导入 SQL 文件" :width="560" :footer="false" @cancel="close">
    <UiAlert type="warning">
      导入会覆盖目标数据库中的同名对象。服务端先做安全 dump，失败时尝试还原；导入文件在任务结束后删除。
    </UiAlert>
    <UiAlert v-if="error" type="error">{{ error }}</UiAlert>
    <p class="target">目标数据库：{{ target || '—' }}</p>
    <input ref="input" class="file" type="file" accept=".sql" @change="onFile" />
    <p class="hint">先选择 .sql 文件，再逐字输入目标数据库名确认。</p>
    <UiInput v-model="confirm" :placeholder="target" autocomplete="off" />
    <div class="actions">
      <UiButton @click="close">取消</UiButton>
      <UiButton type="primary" :loading="busy" :disabled="!canImport" @click="submit">
        审批并导入
      </UiButton>
    </div>
  </UiModal>
</template>

<style scoped>
.actions {
  display: flex;
  justify-content: flex-end;
  gap: var(--sp-8);
  margin-top: var(--sp-16);
}

.target {
  font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
  overflow-wrap: anywhere;
}

.file {
  display: block;
  margin: var(--sp-8) 0;
  color: var(--color-text-2);
}

.hint {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}
</style>

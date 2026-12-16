<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import {
  UiAlert,
  UiButton,
  UiInput,
  UiModal,
  reportError,
  toast,
} from '../../../components/ui'
import {
  unregisterDatabaseServer,
  type DatabaseServer,
} from '../../../api/database'

const props = defineProps<{ server: DatabaseServer | null }>()
const visible = defineModel<boolean>('visible', { required: true })
const emit = defineEmits<{ (e: 'unregistered'): void }>()

const confirm = ref('')
const busy = ref(false)
const ready = computed(
  () => !!props.server && !busy.value && confirm.value.trim() === props.server.id,
)

watch(visible, (open) => {
  if (open) confirm.value = ''
})

function close() {
  if (!busy.value) visible.value = false
}

async function submit() {
  const server = props.server
  if (!server || confirm.value.trim() !== server.id) return
  busy.value = true
  try {
    // v1's DELETE is versioned and answers 204; the selected row already holds
    // the validator, so the write does not need a fresh read.
    await unregisterDatabaseServer(server.id, server.id, server)
    toast.success(`已断开外部数据库连接 ${server.id}`)
    visible.value = false
    emit('unregistered')
  } catch (e) {
    reportError(e)
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <UiModal
    :visible="visible"
    title="断开外部数据库连接"
    :width="560"
    :footer="false"
    @cancel="close"
  >
    <UiAlert type="warning">
      不会停止或删除数据库服务、真实数据库或备份文件；只移除面板登记、数据库目录和备份记录；若仍有站点绑定会被拒绝。
    </UiAlert>

    <div class="field">
      <label>输入服务器 ID 确认</label>
      <UiInput v-model="confirm" :placeholder="server?.id ?? '服务器 ID'" autocomplete="off" />
      <span class="hint">
        当前服务器：<span class="mono">{{ server?.id }}</span>。
        备份文件会保留在 state/backups/databases/{{ server?.id }}。
      </span>
    </div>

    <div class="actions">
      <UiButton :disabled="busy" @click="close">取消</UiButton>
      <UiButton
        status="danger"
        :loading="busy"
        :disabled="!ready"
        @click="submit"
      >
        确认断开
      </UiButton>
    </div>
  </UiModal>
</template>

<style scoped>
.field {
  display: flex;
  flex-direction: column;
  gap: var(--sp-4);
  margin-top: var(--sp-12);
}

.field label {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.mono {
  font-family: var(--font-mono);
  overflow-wrap: anywhere;
}

.actions {
  display: flex;
  justify-content: flex-end;
  gap: var(--sp-8);
  margin-top: var(--sp-16);
}
</style>

<script setup lang="ts">
// Disconnecting an external server is a typed confirmation: the operator
// repeats the server id through the shared UiTypedConfirm, which owns the
// busy close guard and footer actions.
import { computed, ref } from 'vue'
import {
  UiTypedConfirm,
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

const busy = ref(false)
const expected = computed(() => props.server?.id ?? '')

function close() {
  if (!busy.value) visible.value = false
}

async function submit() {
  const server = props.server
  if (!server || busy.value) return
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
  <UiTypedConfirm
    v-model:visible="visible"
    title="断开外部数据库连接"
    :expected="expected"
    description="不会停止或删除数据库服务、真实数据库或备份文件；只移除面板登记、数据库目录和备份记录；若仍有站点绑定会被拒绝。"
    confirm-label="确认断开"
    danger
    :busy="busy"
    @confirm="submit"
    @cancel="close"
  >
    <p v-if="server" class="hint">
      当前服务器：<span class="mono">{{ server.id }}</span>。
      备份文件会保留在 state/backups/databases/{{ server.id }}。
    </p>
  </UiTypedConfirm>
</template>

<style scoped>
.hint {
  margin: var(--sp-12) 0 0;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.mono {
  font-family: var(--font-mono);
  overflow-wrap: anywhere;
}
</style>

<script setup lang="ts">
// Connection facts and copy helpers. The password itself is not part of this
// panel: it lives behind the account row's reveal button (P9-2 §3.1.3), so a
// copied connection line names the host, port, database and user but never the
// credential.
import { computed, ref } from 'vue'
import { UiAlert, UiButton, UiDescriptions, UiInput, toast } from '../../../components/ui'
import type { DatabaseServer } from '../../../api/database'

const props = defineProps<{ server: DatabaseServer }>()

const database = ref('')
const username = ref('')

const modeLabel: Record<string, string> = {
  managed: '面板托管',
  adopted: '宿主接管',
  readonly: '只读',
}

const socket = computed(() => (props.server.listen?.startsWith('/') ? props.server.listen : ''))
const address = computed(() => {
  const listen = props.server.listen ?? ''
  if (!listen || listen.startsWith('/')) return ''
  return listen
})
const host = computed(() => address.value.replace(/:\d+$/, ''))
const port = computed(() => address.value.match(/:(\d+)$/)?.[1] ?? '')

const facts = computed(() => [
  { label: '服务器 ID', value: props.server.id },
  { label: '名称', value: props.server.name || '—' },
  { label: '引擎', value: props.server.engine },
  { label: '引擎版本', value: props.server.version || '未报告' },
  { label: '监听地址', value: props.server.listen || '未报告' },
  { label: 'Unix socket', value: socket.value || '—' },
  {
    label: '认证方式',
    value: props.server.engine === 'sqlite'
      ? '本地文件'
      : props.server.has_admin_secret ? '管理凭据' : '本机 socket',
  },
  { label: '管理方式', value: modeLabel[props.server.management_mode] ?? props.server.management_mode },
  {
    label: '资源版本',
    value: props.server.resource_version ? `v${props.server.resource_version}` : '—',
  },
])

const connection = computed(() => {
  const db = database.value.trim()
  const user = username.value.trim()
  if (props.server.engine === 'postgres') {
    const parts = ['psql']
    if (host.value) parts.push('-h', host.value)
    if (port.value) parts.push('-p', port.value)
    parts.push('-U', user || 'postgres')
    if (db) parts.push('-d', db)
    return parts.join(' ')
  }
  const parts = ['mysql']
  if (host.value) parts.push('-h', host.value)
  if (port.value) parts.push('-P', port.value)
  if (socket.value) parts.push('-S', socket.value)
  parts.push('-u', user || 'app', '-p')
  if (db) parts.push(db)
  return parts.join(' ')
})

async function copy(text: string, label: string) {
  if (!text) return
  try {
    await navigator.clipboard.writeText(text)
    toast.success(`${label}已复制`)
  } catch {
    toast.error('浏览器不允许写剪贴板')
  }
}
</script>

<template>
  <div class="connection">
    <UiAlert type="info" title="密码单独显示">
      连接信息不含密码；密码在「账号」列表中点击显示。管理凭据只保存在服务端。
    </UiAlert>
    <UiDescriptions :data="facts" :column="1" />
    <div class="actions">
      <UiButton size="small" :disabled="!address" @click="copy(address, '监听地址')">
        复制 host:port
      </UiButton>
      <UiButton size="small" :disabled="!socket" @click="copy(socket, 'socket 路径')">
        复制 socket
      </UiButton>
      <span class="hint">
        应用应使用自己的业务账号连接；面板账号只用于建库、授权和备份。
      </span>
    </div>

    <div class="builder">
      <label>
        <span class="hint">数据库名</span>
        <UiInput v-model="database" placeholder="app" autocomplete="off" />
      </label>
      <label>
        <span class="hint">用户名</span>
        <UiInput v-model="username" placeholder="app_user" autocomplete="off" />
      </label>
      <UiButton size="small" @click="copy(connection, '连接串')">复制连接串</UiButton>
    </div>
    <pre class="mono command">{{ connection }}</pre>
  </div>
</template>

<style scoped>
.connection {
  display: flex;
  height: 100%;
  min-width: 0;
  min-height: 0;
  flex-direction: column;
  gap: var(--sp-12);
  overflow: auto;
}

.actions,
.builder {
  display: flex;
  flex-wrap: wrap;
  align-items: flex-end;
  gap: var(--sp-8);
}

.builder label {
  display: flex;
  min-width: var(--size-180);
  flex: 0 1 var(--size-240);
  flex-direction: column;
  gap: var(--sp-4);
}

.command {
  margin: 0;
  padding: var(--sp-8) var(--sp-12);
  border: 1px solid var(--color-border-1);
  border-radius: var(--border-radius-medium);
  background: var(--color-fill-1);
  overflow-wrap: anywhere;
  white-space: pre-wrap;
}

.mono {
  font-family: var(--font-mono);
  font-size: var(--fs-hint);
}
</style>

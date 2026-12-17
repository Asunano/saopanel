<script setup lang="ts">
// P9-2 §3.1.1: the safe "initialize admin connection" action of one installed
// database program. It exists for the installs the agent could not link on its
// own: a package whose superuser has a password the agent cannot read. The
// operator supplies the account the engine already has, the agent proves it by
// logging in, and only then is the DSN stored (0600, agent-local). Nothing is
// faked: a refused login stores nothing and this dialog keeps the input.
import { computed, ref, watch } from 'vue'
import {
  UiAlert,
  UiButton,
  UiInput,
  UiInputPassword,
  UiModal,
  reportError,
  toast,
} from '../../../components/ui'
import {
  initializeDatabaseProgramAdminConnection,
  type DatabaseProgram,
} from '../../../api/database'

const props = defineProps<{ visible: boolean; program: DatabaseProgram }>()
const emit = defineEmits<{
  (e: 'update:visible', value: boolean): void
  (e: 'initialized'): void
}>()

const user = ref('')
const password = ref('')
const socket = ref('')
const host = ref('')
const port = ref('')
const confirm = ref('')
const busy = ref(false)

const defaultUser = computed(() => (props.program.engine === 'postgresql' ? 'postgres' : 'root'))
const valid = computed(
  () =>
    user.value.trim().length > 0 &&
    password.value.length > 0 &&
    confirm.value.trim() === props.program.id &&
    (socket.value.trim().length > 0 || (host.value.trim().length > 0 && portValid())),
)

function portValid(): boolean {
  const value = port.value.trim()
  if (!value) return true
  const parsed = Number(value)
  return Number.isInteger(parsed) && parsed >= 1 && parsed <= 65535
}

function reset() {
  user.value = defaultUser.value
  password.value = ''
  confirm.value = ''
  const listen = props.program.listen || ''
  if (listen.startsWith('/')) {
    socket.value = listen
    host.value = '127.0.0.1'
    port.value = props.program.ports.length ? String(props.program.ports[0]) : ''
    return
  }
  socket.value = props.program.socket || ''
  const split = listen.lastIndexOf(':')
  host.value = split > 0 ? listen.slice(0, split) : listen || '127.0.0.1'
  port.value = split > 0 ? listen.slice(split + 1) : props.program.ports.length ? String(props.program.ports[0]) : ''
}

async function submit() {
  if (!valid.value || busy.value) return
  busy.value = true
  try {
    await initializeDatabaseProgramAdminConnection(props.program.id, {
      user: user.value.trim(),
      password: password.value,
      socket: socket.value.trim() || undefined,
      host: socket.value.trim() ? undefined : host.value.trim() || undefined,
      port: socket.value.trim() ? undefined : port.value.trim() ? Number(port.value) : undefined,
      confirm: confirm.value.trim(),
    })
    toast.success(`${props.program.name} 的管理连接已就绪`)
    emit('initialized')
    close()
  } catch (e) {
    reportError(e)
  } finally {
    busy.value = false
  }
}

function close() {
  if (busy.value) return
  emit('update:visible', false)
}

// immediate: the card mounts this dialog only when it opens (v-if), so the
// first visible=true arrives before the watcher would otherwise fire.
watch(
  () => props.visible,
  (visible) => {
    if (visible) reset()
  },
  { immediate: true },
)
</script>

<template>
  <UiModal
    :visible="visible"
    :title="`初始化 ${program.name} 管理连接`"
    :width="600"
    :footer="false"
    :busy="busy"
    @cancel="close"
  >
    <UiAlert type="info">
      agent 用这组账号直接登录数据库验证；验证通过后 DSN 以 0600 保存在节点上，面板与接口都不会再返回密码。
    </UiAlert>
    <div class="field">
      <label>管理账号</label>
      <UiInput v-model="user" :placeholder="defaultUser" autocomplete="off" />
    </div>
    <div class="field">
      <label>密码</label>
      <UiInputPassword v-model="password" autocomplete="current-password" />
    </div>
    <div class="field">
      <label>Unix socket（优先，留空则用 TCP）</label>
      <UiInput v-model="socket" placeholder="/run/saopanel/mariadb/mysqld.sock" autocomplete="off" />
    </div>
    <div class="row">
      <div class="field grow">
        <label>主机</label>
        <UiInput v-model="host" placeholder="127.0.0.1" autocomplete="off" />
      </div>
      <div class="field narrow">
        <label>端口</label>
        <UiInput v-model="port" placeholder="3306" autocomplete="off" />
      </div>
    </div>
    <div class="field">
      <label>输入程序 ID <code>{{ program.id }}</code> 确认</label>
      <UiInput v-model="confirm" :placeholder="program.id" autocomplete="off" />
    </div>
    <UiAlert type="warning">
      这将写入或替换该服务器的管理凭据。若已有可用连接，请先确认新账号有管理库/账号/授权的权限。
    </UiAlert>
    <div class="actions">
      <UiButton :disabled="busy" @click="close">取消</UiButton>
      <UiButton type="primary" :loading="busy" :disabled="!valid" @click="submit">
        验证并保存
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
  color: var(--color-text-2);
  font-size: var(--fs-hint);
}

.row {
  display: flex;
  flex-wrap: wrap;
  gap: var(--sp-12);
}

.grow {
  flex: 1 1 var(--size-200);
}

.narrow {
  flex: 0 0 var(--size-120);
}

.actions {
  display: flex;
  flex-wrap: wrap;
  justify-content: flex-end;
  gap: var(--sp-8);
  margin-top: var(--sp-16);
}
</style>

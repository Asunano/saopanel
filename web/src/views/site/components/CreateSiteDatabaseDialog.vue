<script setup lang="ts">
// Create a database on a manageable server and bind it in one step. The
// database name is typed twice; the panel never asks for or stores a business
// account password.
import { computed, ref, watch } from 'vue'
import {
  UiAlert,
  UiButton,
  UiForm,
  UiFormItem,
  UiInput,
  UiModal,
  UiSelect,
  reportError,
  toast,
} from '../../../components/ui'
import {
  createServerDatabase,
  listDatabaseServers,
  type DatabaseServer,
  type ManagedDatabase,
} from '../../../api/database'
import { bindSiteDatabase } from '../../../api/site'

const props = defineProps<{ visible: boolean; siteId: string }>()
const emit = defineEmits<{
  (e: 'update:visible', value: boolean): void
  (e: 'created'): void
}>()

const servers = ref<DatabaseServer[]>([])
const serverID = ref('')
const name = ref('')
const confirm = ref('')
const purpose = ref('')
const loading = ref(false)
const busy = ref(false)
const created = ref<ManagedDatabase | null>(null)
const bindError = ref('')

const engineLabel: Record<string, string> = {
  mysql: 'MariaDB / MySQL',
  postgres: 'PostgreSQL',
}
const usable = computed(() =>
  servers.value.filter((server) =>
    server.management_mode !== 'readonly' &&
    (server.auth_mode === 'socket' || server.has_admin_secret),
  ),
)
const serverOptions = computed(() =>
  usable.value.map((server) => ({
    label: `${engineLabel[server.engine] ?? server.engine} · ${server.id}`,
    value: server.id,
  })),
)
const charset = computed(() =>
  servers.value.find((server) => server.id === serverID.value)?.engine === 'postgres'
    ? 'UTF8'
    : 'utf8mb4',
)
const valid = computed(
  () => !!serverID.value && !!name.value.trim() && name.value.trim() === confirm.value.trim(),
)
const formModel = computed(() => ({
  serverID: serverID.value,
  name: name.value,
  confirm: confirm.value,
  purpose: purpose.value,
}))

async function loadServers() {
  loading.value = true
  try {
    servers.value = (await listDatabaseServers()).servers
    if (!serverID.value && usable.value.length) serverID.value = usable.value[0].id
  } catch (e) {
    reportError(e)
  } finally {
    loading.value = false
  }
}

async function open() {
  serverID.value = ''
  name.value = ''
  confirm.value = ''
  purpose.value = ''
  created.value = null
  bindError.value = ''
  servers.value = []
  await loadServers()
}

async function bindCreated(db: ManagedDatabase) {
  await bindSiteDatabase(props.siteId, {
    server_id: serverID.value,
    database_id: db.id,
    purpose: purpose.value.trim(),
  })
}

async function save() {
  if (!valid.value) return
  busy.value = true
  try {
    const db = await createServerDatabase(serverID.value, name.value.trim(), confirm.value.trim())
    try {
      await bindCreated(db)
      toast.success(`已创建并绑定数据库 ${db.name}`)
      emit('created')
      emit('update:visible', false)
    } catch (e) {
      created.value = db
      bindError.value = `数据库 ${db.name} 已创建，但绑定失败：${String(e)}`
    }
  } catch (e) {
    reportError(e)
  } finally {
    busy.value = false
  }
}

async function retryBind() {
  if (!created.value) return
  busy.value = true
  try {
    await bindCreated(created.value)
    toast.success(`已绑定数据库 ${created.value.name}`)
    emit('created')
    emit('update:visible', false)
  } catch (e) {
    bindError.value = `仍然无法绑定：${String(e)}`
  } finally {
    busy.value = false
  }
}

function close() {
  if (busy.value) return
  emit('update:visible', false)
}

watch(
  () => props.visible,
  (visible) => {
    if (visible) void open()
  },
)
</script>

<template>
  <UiModal
    :visible="visible"
    title="创建数据库并绑定"
    :width="580"
    :footer="false"
    :busy="busy"
    @cancel="close"
  >
    <div v-if="created" class="form">
      <UiAlert type="warning" role="alert">{{ bindError }}</UiAlert>
      <p class="hint">
        数据库已存在，可重试绑定；也可以在「绑定已有数据库」里以后再关联。关闭不会删除数据库。
      </p>
    </div>
    <div v-else class="form">
      <UiAlert v-if="loading" role="status">正在读取数据库服务器…</UiAlert>
      <UiAlert v-else-if="!usable.length" type="info">
        没有可写的数据库服务器。请先在数据库页安装或纳管服务器，并确认管理凭据可用。
      </UiAlert>
      <UiForm v-else :model="formModel" layout="vertical" class="form">
        <UiFormItem label="数据库服务器" field="serverID">
          <UiSelect v-model="serverID" :options="serverOptions" aria-label="数据库服务器" />
        </UiFormItem>
        <UiFormItem label="数据库名" field="name">
          <UiInput v-model="name" placeholder="例如：site_blog" autocomplete="off" aria-label="数据库名" />
        </UiFormItem>
        <UiFormItem
          label="再次输入数据库名"
          field="confirm"
          :extra="`字符集 ${charset}；创建与绑定会直接执行，不需要 AI 审批。`"
        >
          <UiInput v-model="confirm" placeholder="再次输入数据库名" autocomplete="off" aria-label="再次输入数据库名" />
        </UiFormItem>
        <UiFormItem label="用途（可选）" field="purpose">
          <UiInput v-model="purpose" placeholder="例如：主站" :max-length="200" aria-label="用途（可选）" />
        </UiFormItem>
        <UiAlert type="info">
          只创建空数据库并建立站点关联；账号与授权仍需在数据库页单独管理。
        </UiAlert>
      </UiForm>
    </div>
    <div class="actions">
      <template v-if="created">
        <UiButton @click="close">关闭</UiButton>
        <UiButton type="primary" :loading="busy" @click="retryBind">重试绑定</UiButton>
      </template>
      <template v-else>
        <UiButton :disabled="busy" @click="close">取消</UiButton>
        <UiButton type="primary" :loading="busy" :disabled="!valid" @click="save">
          创建并绑定
        </UiButton>
      </template>
    </div>
  </UiModal>
</template>

<style scoped>
.form,
.field {
  display: flex;
  flex-direction: column;
  gap: var(--sp-8);
}

.field {
  gap: var(--sp-4);
}

.field label {
  color: var(--color-text-2);
  font-size: var(--fs-hint);
}

.actions {
  display: flex;
  justify-content: flex-end;
  gap: var(--sp-8);
  margin-top: var(--sp-16);
}

</style>

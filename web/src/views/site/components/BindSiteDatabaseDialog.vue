<script setup lang="ts">
// Bind an existing catalog database. The site owns the relationship, not the
// database: this dialog never creates, drops or changes a server account.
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
  listDatabaseServers,
  listServerDatabases,
  type DatabaseServer,
  type ManagedDatabase,
} from '../../../api/database'
import { bindSiteDatabase } from '../../../api/site'

const props = defineProps<{ visible: boolean; siteId: string }>()
const emit = defineEmits<{
  (e: 'update:visible', value: boolean): void
  (e: 'bound'): void
}>()

const servers = ref<DatabaseServer[]>([])
const databases = ref<ManagedDatabase[]>([])
const serverID = ref('')
const databaseID = ref('')
const purpose = ref('')
const loading = ref(false)
const loadingDatabases = ref(false)
const warning = ref('')
const busy = ref(false)

const engineLabel: Record<string, string> = {
  mysql: 'MariaDB / MySQL',
  postgres: 'PostgreSQL',
}

function isReadonly(server: DatabaseServer): boolean {
  return server.management_mode === 'readonly'
}

const readonlyCount = computed(() => servers.value.filter(isReadonly).length)
const writableCount = computed(() => servers.value.length - readonlyCount.value)
const selectedServer = computed(() =>
  servers.value.find((server) => server.id === serverID.value),
)
const selectedReadonly = computed(() => !!selectedServer.value && isReadonly(selectedServer.value))

const serverOptions = computed(() =>
  servers.value.map((server) => ({
    label: `${engineLabel[server.engine] ?? server.engine} · ${server.id}${
      isReadonly(server) ? '（只读，不可绑定）' : ''
    }`,
    value: server.id,
    disabled: isReadonly(server),
  })),
)
const databaseOptions = computed(() =>
  databases.value.map((db) => ({
    label: `${db.name}${db.charset ? ` (${db.charset})` : ''}`,
    value: db.id,
  })),
)
const valid = computed(
  () =>
    !!serverID.value &&
    !!databaseID.value &&
    !loadingDatabases.value &&
    !selectedReadonly.value,
)
const formModel = computed(() => ({
  serverID: serverID.value,
  databaseID: databaseID.value,
  purpose: purpose.value,
}))

async function loadServers() {
  loading.value = true
  warning.value = ''
  try {
    servers.value = (await listDatabaseServers()).servers
    if (!selectedServer.value || isReadonly(selectedServer.value)) {
      serverID.value = servers.value.find((server) => !isReadonly(server))?.id ?? ''
    }
    if (serverID.value) await loadDatabases()
  } catch (e) {
    warning.value = '读取数据库服务器失败，请先确认数据库页可访问。'
    reportError(e)
  } finally {
    loading.value = false
  }
}

async function loadDatabases() {
  if (!serverID.value || selectedReadonly.value) {
    databases.value = []
    databaseID.value = ''
    return
  }
  loadingDatabases.value = true
  databaseID.value = ''
  warning.value = ''
  try {
    const res = await listServerDatabases(serverID.value)
    databases.value = res.databases
    if (res.stale) warning.value = `服务器当前不可达，显示上次目录：${res.warning ?? ''}`
    if (!databases.value.some((db) => db.id === databaseID.value)) {
      databaseID.value = databases.value[0]?.id ?? ''
    }
  } catch (e) {
    databases.value = []
    databaseID.value = ''
    warning.value = '读取数据库目录失败，请刷新服务器或检查管理凭据。'
    reportError(e)
  } finally {
    loadingDatabases.value = false
  }
}

async function open() {
  serverID.value = ''
  databaseID.value = ''
  purpose.value = ''
  servers.value = []
  databases.value = []
  warning.value = ''
  await loadServers()
}

async function save() {
  if (!valid.value) return
  busy.value = true
  try {
    await bindSiteDatabase(props.siteId, {
      server_id: serverID.value,
      database_id: databaseID.value,
      purpose: purpose.value.trim(),
    })
    toast.success('数据库已绑定到站点')
    emit('bound')
    emit('update:visible', false)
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
    title="绑定已有数据库"
    :width="580"
    :footer="false"
    :busy="busy"
    @cancel="close"
  >
    <div class="form">
      <UiAlert v-if="loading" role="status">正在读取数据库服务器…</UiAlert>
      <UiAlert v-else-if="!servers.length" :type="warning ? 'warning' : 'info'">
        {{
          warning ||
          '还没有可用的数据库服务器。请先在数据库页安装或纳管服务器并同步库目录。'
        }}
      </UiAlert>
      <UiForm v-else :model="formModel" layout="vertical" class="form">
        <UiAlert v-if="!writableCount" type="warning">
          当前 {{ servers.length }} 个数据库服务器均为只读，不能绑定数据库；
          请先在数据库页纳管可写服务器。
        </UiAlert>
        <UiAlert v-else-if="readonlyCount" type="info">
          下拉框中有 {{ readonlyCount }} 个只读服务器已禁用，只读服务器不能绑定。
        </UiAlert>
        <UiFormItem label="数据库服务器" field="serverID">
          <UiSelect
            v-model="serverID"
            :options="serverOptions"
            placeholder="选择可写服务器"
            aria-label="数据库服务器"
            @change="loadDatabases"
          />
        </UiFormItem>
        <template v-if="writableCount">
          <UiFormItem
            label="数据库"
            field="databaseID"
            :extra="loadingDatabases ? '正在同步目录…' : `共 ${databases.length} 个数据库`"
          >
            <UiSelect
              v-model="databaseID"
              :options="databaseOptions"
              :loading="loadingDatabases"
              placeholder="选择已有数据库"
              aria-label="数据库"
            />
          </UiFormItem>
          <UiFormItem label="用途（可选）" field="purpose">
            <UiInput
              v-model="purpose"
              placeholder="例如：主站 / 缓存 / 日志"
              :max-length="200"
              aria-label="用途（可选）"
            />
          </UiFormItem>
          <UiAlert v-if="warning" type="warning" role="alert">{{ warning }}</UiAlert>
          <UiAlert type="info">
            绑定只建立站点与数据库的关联，不会创建、删除或修改数据库；也不会读取或回显业务账号密码。
          </UiAlert>
        </template>
      </UiForm>
    </div>
    <div class="actions">
      <UiButton :disabled="busy" @click="close">取消</UiButton>
      <UiButton type="primary" :loading="busy" :disabled="!valid" @click="save">
        绑定数据库
      </UiButton>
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

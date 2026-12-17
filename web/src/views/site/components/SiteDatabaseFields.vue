<script setup lang="ts">
// Optional database creation during site creation. The section uses the real
// database-server capability check: read-only servers and servers without a
// usable admin credential cannot be selected.
import { computed, ref, watch } from 'vue'
import { UiAlert, UiButton, UiCard, UiForm, UiFormItem, UiInput, UiSelect, UiSpin, UiSwitch, UiTag } from '../../../components/ui'
import { createServerDatabase, listDatabaseServers } from '../../../api/database'
import type { DatabaseServer, ManagedDatabase } from '../../../api/database'
import { bindSiteDatabase, type Site } from '../../../api/site'
import { databaseNameForSite, databaseNameProblem } from './siteForm'

const props = defineProps<{
  visible: boolean
  siteId: string
}>()

type RetryKind = 'create' | 'bind' | ''
type Failure = { site: Site; database: ManagedDatabase | null; error: string; retryKind: RetryKind }

const emit = defineEmits<{
  (e: 'blocked-change', value: boolean): void
  (e: 'failure', value: Failure): void
  (e: 'clear'): void
}>()

const enabled = ref(false)
const servers = ref<DatabaseServer[]>([])
const loading = ref(false)
const loadError = ref('')
const serverId = ref('')
const name = ref('')
const purpose = ref('')
const attempted = ref(false)
const activeSite = ref<Site | null>(null)
const database = ref<ManagedDatabase | null>(null)
const retryKind = ref<RetryKind>('')
const usedServerId = ref('')
const usedName = ref('')
const usedPurpose = ref('')
let nameTouched = false

const engineLabel: Record<string, string> = { mysql: 'MariaDB / MySQL', postgres: 'PostgreSQL' }

const writableServers = computed(() =>
  servers.value.filter(
    (server) =>
      server.management_mode !== 'readonly' &&
      (server.auth_mode === 'socket' || server.has_admin_secret),
  ),
)
const serverOptions = computed(() =>
  writableServers.value.map((server) => ({
    label: `${engineLabel[server.engine] ?? server.engine} · ${server.id}`,
    value: server.id,
  })),
)
const nameLimit = computed(
  () => writableServers.value.find((server) => server.id === serverId.value)?.engine === 'postgres'
    ? 63
    : 64,
)
const nameError = computed(() =>
  enabled.value && attempted.value ? databaseNameProblem(name.value, nameLimit.value) : '',
)
const databaseModel = computed(() => ({
  serverId: serverId.value,
  name: name.value,
  purpose: purpose.value,
}))
const blocked = computed(() => enabled.value && (loading.value || !writableServers.value.length))

watch(blocked, (value) => emit('blocked-change', value), { immediate: true })
watch(() => props.visible, (visible) => { if (visible) reset() }, { immediate: true })
watch(() => props.siteId, () => { if (enabled.value) syncName() })

function syncName() {
  if (nameTouched && name.value) return
  name.value = databaseNameForSite(props.siteId)
}

function reset() {
  enabled.value = false
  serverId.value = ''
  purpose.value = ''
  attempted.value = false
  activeSite.value = null
  database.value = null
  retryKind.value = ''
  nameTouched = false
  name.value = databaseNameForSite(props.siteId)
  void load()
}

async function load() {
  loading.value = true
  loadError.value = ''
  try {
    servers.value = (await listDatabaseServers()).servers
    if (!writableServers.value.some((server) => server.id === serverId.value)) {
      serverId.value = writableServers.value[0]?.id ?? ''
    }
  } catch (error) {
    servers.value = []
    serverId.value = ''
    loadError.value = String(error)
  } finally {
    loading.value = false
  }
}

function chooseEnabled(value: boolean) {
  enabled.value = value
  if (value) syncName()
}

function chooseName(value: string) {
  name.value = value
  nameTouched = true
}

function validate(): boolean {
  if (!enabled.value) return true
  attempted.value = true
  const hasServer = writableServers.value.some((server) => server.id === serverId.value)
  return hasServer && !databaseNameProblem(name.value, nameLimit.value)
}

function fail(error: string) {
  retryKind.value = database.value ? 'bind' : 'create'
  if (activeSite.value) {
    emit('failure', { site: activeSite.value, database: database.value, error, retryKind: retryKind.value })
  }
}

async function bindCreated() {
  if (!activeSite.value || !database.value) return
  try {
    await bindSiteDatabase(activeSite.value.id, {
      server_id: usedServerId.value,
      database_id: database.value.id,
      purpose: usedPurpose.value,
    })
    retryKind.value = ''
  } catch (error) {
    fail(`数据库 ${database.value.name} 已创建，绑定失败：${String(error)}`)
  }
}

async function createFor(site: Site) {
  if (!enabled.value) return
  activeSite.value = site
  database.value = null
  retryKind.value = ''
  usedServerId.value = serverId.value
  usedName.value = name.value.trim()
  usedPurpose.value = purpose.value.trim()
  emit('clear')
  try {
    database.value = await createServerDatabase(usedServerId.value, usedName.value, usedName.value)
  } catch (error) {
    fail(`无法创建数据库 ${usedName.value}：${String(error)}`)
    return
  }
  await bindCreated()
}

async function retry() {
  if (!activeSite.value) return
  emit('clear')
  retryKind.value = ''
  if (database.value && usedServerId.value) {
    await bindCreated()
    return
  }
  database.value = null
  await createFor(activeSite.value)
}

defineExpose({ validate, createFor, retry, shouldCreate: () => enabled.value })
</script>

<template>
  <UiCard role="group" aria-label="同时创建数据库">
    <template #title>
      <span class="section-title">
        同时创建数据库
        <UiTag size="small" color="gray">可选</UiTag>
      </span>
    </template>
    <template #extra>
      <UiSwitch
        :model-value="enabled"
        aria-label="同时创建数据库"
        @update:model-value="(v) => chooseEnabled(Boolean(v))"
      />
    </template>
    <p class="section-desc">站点保存后创建空数据库并自动绑定；不会创建业务账号或授权。</p>

    <div v-if="enabled" class="section-body">
      <UiAlert v-if="loadError" type="error">
        读取数据库服务器失败：{{ loadError }}
      </UiAlert>
      <!-- The sentence names what is being read, so it stays as the tip of Arco's spin. -->
      <UiSpin v-else-if="loading" tip="正在读取可写数据库服务器…" />

      <UiForm v-else-if="writableServers.length" :model="databaseModel" layout="vertical" class="fields">
        <div class="field-grid">
          <UiFormItem label="数据库服务器" field="serverId">
            <UiSelect v-model="serverId" :options="serverOptions" aria-label="数据库服务器" />
          </UiFormItem>
          <UiFormItem label="数据库名" field="name" :validate-status="nameError ? 'error' : undefined">
            <UiInput
              :model-value="name"
              :error="!!nameError"
              :aria-invalid="!!nameError"
              placeholder="site_blog"
              autocomplete="off"
              :max-length="64"
              aria-label="数据库名"
              @update:model-value="chooseName"
            />
            <span v-if="nameError" class="field-error">{{ nameError }}</span>
            <span v-else class="hint">默认由站点标识生成，只使用安全字符。</span>
          </UiFormItem>
        </div>

        <UiFormItem label="用途（可选）" field="purpose">
          <UiInput v-model="purpose" placeholder="例如：主站" :max-length="200" aria-label="用途（可选）" />
        </UiFormItem>

        <p class="hint">数据库创建后自动绑定到站点；账号与权限仍需在数据库页管理。</p>
      </UiForm>

      <div v-else class="no-server">
        <UiAlert type="warning">
          没有可写数据库服务器。请先在数据库页安装或纳管服务器，并确认管理凭据可用。
        </UiAlert>
        <div>
          <UiButton size="small" @click="load">重新读取服务器</UiButton>
        </div>
      </div>

      <div v-if="loadError" class="retry">
        <UiButton size="small" @click="load">重新读取服务器</UiButton>
      </div>
    </div>
  </UiCard>
</template>

<style scoped>
/* The section surface is Arco's card: header, extra slot and body padding are
   the library's. Only the title row, the description and the field grid are
   laid out here. */
.hint,
.section-desc {
  margin: 0;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.section-desc {
  margin-bottom: var(--sp-12);
}

.section-title {
  display: flex;
  align-items: center;
  gap: var(--sp-8);
  color: var(--color-text-2);
  font-size: var(--fs-body);
  font-weight: 600;
}

.section-body,
.fields {
  display: flex;
  flex-direction: column;
  gap: var(--sp-12);
}

.field-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: var(--sp-12);
}

.field {
  display: flex;
  min-width: 0;
  flex-direction: column;
  gap: var(--sp-4);
}

.field-label {
  color: var(--color-text-2);
  font-size: var(--fs-hint);
}

.field-error {
  color: rgb(var(--danger-6));
  font-size: var(--fs-hint);
}

.no-server,
.retry {
  display: flex;
  align-items: center;
  gap: var(--sp-8);
}

.no-server {
  align-items: flex-start;
  flex-direction: column;
}

@media (max-width: 640px) {
  .field-grid {
    grid-template-columns: minmax(0, 1fr);
  }
}
</style>

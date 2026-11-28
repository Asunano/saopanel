<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import {
  DetailPage,
  UiButton,
  UiPopconfirm,
  UiSwitch,
  reportError,
  toast,
} from '../../../components/ui'
import {
  DatabaseError,
  setQueryEnabled,
  unregisterDatabase,
  type DatabaseSource,
} from '../../../api/database'
import { listApps } from '../../../api/appstore'
import ServiceDialog from '../../service/ServiceDialog.vue'
import SchemaPanel from './SchemaPanel.vue'
import PreviewPanel from './PreviewPanel.vue'
import QueryPanel from './QueryPanel.vue'
import ManagementTab from './ManagementTab.vue'
import BackupTab from './BackupTab.vue'
import UsersTab from './UsersTab.vue'

const props = defineProps<{ source: DatabaseSource }>()
const emit = defineEmits<{
  (e: 'back'): void
  (e: 'updated', source: DatabaseSource): void
  (e: 'unregistered', id: string): void
}>()

const current = ref<DatabaseSource>({ ...props.source })
// The section is owned here, not inside DetailPage: a button in the catalog
// panel ("go grant this database") has to move the reader to another section.
const activeKey = ref('schema')
const focusDatabase = ref('')
const busy = ref('')
const error = ref('')
const serviceOpen = ref(false)
const serviceApps = ref<string[]>([])

// Which store app serves which engine. The id is the documented package name;
// the capability is the stable contract, so an app that provides mysql under
// another id still wins. SQLite is a file the panel opens itself: no service.
const engineApps: Record<string, { capability: string; id: string }> = {
  mysql: { capability: 'mysql', id: 'mariadb' },
  postgres: { capability: 'postgres', id: 'postgresql' },
}
const serviceEngine = computed(() => engineApps[current.value.engine] ?? null)

/** Resolve the app id before opening, so the dialog can say 未安装 honestly. */
async function openService() {
  const known = serviceEngine.value
  if (!known) return
  busy.value = 'service'
  try {
    const apps = await listApps()
    const match = apps.find((app) => app.capabilities.includes(known.capability))
    serviceApps.value = [match?.id ?? known.id]
    serviceOpen.value = true
  } catch (e) {
    reportError(e)
  } finally {
    busy.value = ''
  }
}

const tabs = [
  { key: 'schema', title: 'Schema' },
  { key: 'preview', title: '预览' },
  { key: 'query', title: '查询' },
  { key: 'management', title: '管理' },
  { key: 'users', title: '用户与库' },
  { key: 'backups', title: '备份' },
]

const facts = computed(() => [
  { label: '标识', value: current.value.id },
  { label: '引擎', value: current.value.engine },
  {
    label: current.value.engine === 'sqlite' ? 'SQLite 文件' : '脱敏 DSN',
    value:
      current.value.engine === 'sqlite'
        ? current.value.sqlite_path || '—'
        : current.value.dsn_redacted || '—',
  },
  { label: '只读', value: current.value.read_only ? '是（driver/session 层）' : '否' },
  { label: '查询开关', value: current.value.query_enabled ? '已开启' : '已关闭' },
  { label: '最近成功', value: current.value.last_ok_at || '—' },
  { label: '最近错误', value: current.value.last_error_code || '—' },
])

watch(
  () => props.source,
  (src) => {
    current.value = { ...src }
    focusDatabase.value = ''
  },
)

async function toggleQuery(value: string | number | boolean) {
  const enabled = value === true || value === 1
  busy.value = 'query'
  error.value = ''
  try {
    current.value = await setQueryEnabled(current.value.id, enabled)
    toast.success(enabled ? '查询已开启' : '查询已关闭')
    emit('updated', current.value)
  } catch (e) {
    error.value = e instanceof DatabaseError ? `${e.code}: ${e.message}` : String(e)
  } finally {
    busy.value = ''
  }
}

function onManagementUpdated(src: DatabaseSource) {
  current.value = { ...src }
  emit('updated', current.value)
}

/** A database was just created: finish the job where accounts are made. */
function onGrant(database: string) {
  focusDatabase.value = database
  activeKey.value = 'users'
}

async function unregister() {
  busy.value = 'delete'
  try {
    await unregisterDatabase(current.value.id)
    toast.success(`已移入回收站 ${current.value.id}，30 天内可恢复`)
    emit('unregistered', current.value.id)
  } catch (e) {
    reportError(e)
  } finally {
    busy.value = ''
  }
}
</script>

<template>
  <DetailPage
    :title="current.display_name || current.id"
    :description="`${current.engine} · 只读纳管`"
    :items="facts"
    :tabs="tabs"
    :column="2"
    :error="error"
    v-model:active-key="activeKey"
  >
    <template #extra>
      <UiButton @click="emit('back')">返回</UiButton>
      <UiButton v-if="serviceEngine" :loading="busy === 'service'" @click="openService">服务</UiButton>
      <span class="switch">
        查询
        <UiSwitch
          :model-value="current.query_enabled"
          :loading="busy === 'query'"
          @change="toggleQuery"
        />
      </span>
      <UiPopconfirm
        content="移入回收站后 30 天内可恢复；目标数据库不受影响。确认移入？"
        @ok="unregister"
      >
        <UiButton status="danger" :loading="busy === 'delete'">移入回收站</UiButton>
      </UiPopconfirm>
    </template>

    <template #tab-schema>
      <SchemaPanel :source-id="current.id" />
    </template>
    <template #tab-preview>
      <PreviewPanel :source-id="current.id" :enabled="current.query_enabled" />
    </template>
    <template #tab-query>
      <QueryPanel :source-id="current.id" :enabled="current.query_enabled" />
    </template>
    <template #tab-management>
      <ManagementTab :source="current" @updated="onManagementUpdated" @grant="onGrant" />
    </template>
    <template #tab-users>
      <UsersTab :source="current" :focus-database="focusDatabase" />
    </template>
    <template #tab-backups>
      <BackupTab :source="current" />
    </template>
  </DetailPage>

  <ServiceDialog
    :visible="serviceOpen"
    :apps="serviceApps"
    :title="`${current.engine} 服务`"
    @close="serviceOpen = false"
  />
</template>

<style scoped>
.switch {
  display: inline-flex;
  align-items: center;
  gap: var(--sp-8);
}
</style>

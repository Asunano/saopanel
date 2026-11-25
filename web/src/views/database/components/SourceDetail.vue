<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import {
  DetailPage,
  UiButton,
  UiPopconfirm,
  UiSwitch,
  toast,
} from '../../../components/ui'
import {
  DatabaseError,
  setQueryEnabled,
  unregisterDatabase,
  type DatabaseSource,
} from '../../../api/database'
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
const busy = ref('')
const error = ref('')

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

async function unregister() {
  busy.value = 'delete'
  error.value = ''
  try {
    await unregisterDatabase(current.value.id)
    toast.success(`已注销 ${current.value.id}`)
    emit('unregistered', current.value.id)
  } catch (e) {
    error.value = e instanceof DatabaseError ? `${e.code}: ${e.message}` : String(e)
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
  >
    <template #extra>
      <UiButton @click="emit('back')">返回</UiButton>
      <span class="switch">
        查询
        <UiSwitch
          :model-value="current.query_enabled"
          :loading="busy === 'query'"
          @change="toggleQuery"
        />
      </span>
      <UiPopconfirm
        content="只删除面板注册行，不删除、不修改目标数据库。确认注销？"
        @ok="unregister"
      >
        <UiButton status="danger" :loading="busy === 'delete'">注销</UiButton>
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
      <ManagementTab :source="current" @updated="onManagementUpdated" />
    </template>
    <template #tab-users>
      <UsersTab :source="current" />
    </template>
    <template #tab-backups>
      <BackupTab :source="current" />
    </template>
  </DetailPage>
</template>

<style scoped>
.switch {
  display: inline-flex;
  align-items: center;
  gap: var(--sp-8);
}
</style>

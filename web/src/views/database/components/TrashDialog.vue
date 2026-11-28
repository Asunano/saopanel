<script setup lang="ts">
// The recycle bin. A database record and its DSN secret are kept for 30 days,
// so a mistaken unregister is one click away from being undone. Permanent
// deletion is the only action that touches the secret, and it asks twice.
import { ref, watch } from 'vue'
import {
  UiButton,
  UiEmpty,
  UiModal,
  UiPopconfirm,
  UiTable,
  UiTag,
  reportError,
  toast,
} from '../../../components/ui'
import {
  listDatabaseTrash,
  purgeDatabase,
  restoreDatabase,
  type DatabaseTrashEntry,
} from '../../../api/database'

const props = defineProps<{ visible: boolean }>()
const emit = defineEmits<{
  (e: 'update:visible', visible: boolean): void
  (e: 'changed'): void
}>()

const entries = ref<DatabaseTrashEntry[]>([])
const loading = ref(false)
const busy = ref('')

const engineLabel: Record<string, string> = {
  mysql: 'MySQL',
  postgres: 'PostgreSQL',
  sqlite: 'SQLite',
}

const columns = [
  { title: '数据库', dataIndex: 'id', slotName: 'name' },
  { title: '引擎', dataIndex: 'engine', slotName: 'engine' },
  { title: '删除时间', dataIndex: 'deleted_at', slotName: 'deleted' },
  { title: '剩余', dataIndex: 'purge_at', slotName: 'remaining' },
  { title: '操作', slotName: 'actions' },
]

function formatDate(value?: string): string {
  if (!value) return '—'
  const date = new Date(value)
  return Number.isNaN(date.getTime()) ? value : date.toLocaleString('zh-CN', { hour12: false })
}

function remainingDays(entry: DatabaseTrashEntry): number {
  const left = new Date(entry.purge_at).getTime() - Date.now()
  // Clamp to the retention window: a browser clock a little behind the server
  // would otherwise render a fresh entry as "31 days".
  return Math.max(0, Math.min(30, Math.ceil(left / 86_400_000)))
}

async function load() {
  loading.value = true
  try {
    const res = await listDatabaseTrash()
    entries.value = res.items
  } catch (e) {
    reportError(e)
  } finally {
    loading.value = false
  }
}

async function restore(entry: DatabaseTrashEntry) {
  busy.value = entry.id
  try {
    const src = await restoreDatabase(entry.id)
    toast.success(`已恢复 ${src.id}`)
    emit('changed')
    await load()
  } catch (e) {
    reportError(e)
  } finally {
    busy.value = ''
  }
}

async function purge(entry: DatabaseTrashEntry) {
  busy.value = entry.id
  try {
    await purgeDatabase(entry.id, entry.id)
    toast.success(`已永久删除 ${entry.id}`)
    emit('changed')
    await load()
  } catch (e) {
    reportError(e)
  } finally {
    busy.value = ''
  }
}

function close() {
  emit('update:visible', false)
}

watch(
  () => props.visible,
  (open) => {
    if (open) load()
  },
  { immediate: true },
)
</script>

<template>
  <UiModal
    :visible="visible"
    title="数据库回收站"
    :width="860"
    :footer="false"
    @cancel="close"
  >
    <div class="trash">
      <p class="hint">
        移入回收站的记录保留 30 天。恢复只恢复面板记录，目标数据库不受影响；
        永久删除会同时删掉本地 DSN secret，且不能撤销。
      </p>
      <UiTable
        :columns="columns"
        :data="entries"
        :loading="loading"
        row-key="id"
        :pagination="false"
        :bordered="false"
        stripe
      >
        <template #empty>
          <UiEmpty description="回收站是空的" />
        </template>
        <template #name="{ record }">
          <strong>{{ record.display_name || record.id }}</strong>
          <div class="hint">{{ record.id }}</div>
        </template>
        <template #engine="{ record }">
          <UiTag size="small">{{ engineLabel[record.engine] ?? record.engine }}</UiTag>
        </template>
        <template #deleted="{ record }">{{ formatDate(record.deleted_at) }}</template>
        <template #remaining="{ record }">
          <UiTag v-if="remainingDays(record) > 0" size="small" color="orange">
            剩余 {{ remainingDays(record) }} 天
          </UiTag>
          <UiTag v-else size="small" color="red">已过期</UiTag>
        </template>
        <template #actions="{ record }">
          <div class="actions">
            <UiButton
              size="small"
              :loading="busy === record.id"
              :disabled="remainingDays(record) <= 0"
              @click="restore(record)"
            >
              恢复
            </UiButton>
            <UiPopconfirm
              content="永久删除会删掉面板记录和本地 DSN secret，不能恢复。继续？"
              @ok="purge(record)"
            >
              <UiButton size="small" status="danger" :loading="busy === record.id">
                永久删除
              </UiButton>
            </UiPopconfirm>
          </div>
        </template>
      </UiTable>
    </div>
  </UiModal>
</template>

<style scoped>
.trash {
  display: flex;
  flex-direction: column;
  gap: var(--sp-12);
}

.actions {
  display: flex;
  gap: var(--sp-4);
}

.hint {
  margin: 0;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}
</style>

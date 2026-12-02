<script setup lang="ts">
// A server has many databases; backups are still per database. This tab picks
// the database and then reuses the same backup surface as the databases tab,
// so restore/delete keep their one confirmation path.
import { computed, ref, watch } from 'vue'
import {
  EmptyState,
  Toolbar,
  UiAlert,
  UiButton,
  UiSelect,
  reportError,
} from '../../../components/ui'
import {
  listServerDatabases,
  type DatabaseServer,
  type ManagedDatabase,
} from '../../../api/database'
import ServerBackupList from './ServerBackupList.vue'

const props = defineProps<{ server: DatabaseServer }>()

const databases = ref<ManagedDatabase[]>([])
const selectedId = ref('')
const loading = ref(true)
const error = ref('')

const selected = computed(
  () => databases.value.find((database) => database.id === selectedId.value) ?? null,
)
const options = computed(() =>
  databases.value.map((database) => ({
    label: `${database.name} · ${size(database.size_bytes)}`,
    value: database.id,
  })),
)

async function load() {
  loading.value = true
  try {
    const res = await listServerDatabases(props.server.id)
    databases.value = res.databases
    if (!databases.value.some((database) => database.id === selectedId.value)) {
      selectedId.value = databases.value[0]?.id ?? ''
    }
    error.value = ''
  } catch (e) {
    error.value = '读取数据库列表失败，无法选择备份目标。'
    reportError(e)
  } finally {
    loading.value = false
  }
}

function size(bytes: number): string {
  if (!bytes) return '0 B'
  if (bytes < 1024) return `${bytes} B`
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KiB`
  if (bytes < 1024 * 1024 * 1024) return `${(bytes / 1024 / 1024).toFixed(1)} MiB`
  return `${(bytes / 1024 / 1024 / 1024).toFixed(2)} GiB`
}

watch(() => props.server.id, load, { immediate: true })
</script>

<template>
  <div class="panel">
    <Toolbar aria-label="服务器备份工具栏">
      <template #start>
        <div class="selector">
          <UiSelect
            v-model="selectedId"
            :options="options"
            :loading="loading"
            placeholder="选择数据库"
          />
        </div>
        <UiButton :loading="loading" @click="load">刷新数据库</UiButton>
      </template>
      <template #end>
        <span class="hint">共 {{ databases.length }} 个数据库</span>
      </template>
    </Toolbar>

    <UiAlert v-if="error" type="warning">
      {{ error }}
      <template #action>
        <UiButton size="small" @click="load">重试</UiButton>
      </template>
    </UiAlert>

    <div v-if="loading && !databases.length" class="hint">正在读取数据库列表…</div>
    <EmptyState
      v-else-if="!databases.length"
      kind="empty"
      title="还没有可备份的数据库"
      reason="当前服务器目录里没有业务数据库。"
      next="先在「数据库」分类创建数据库，再回到这里备份或恢复。"
    />
    <template v-else-if="selected">
      <div class="chosen">
        <strong class="mono">{{ selected.name }}</strong>
        <span class="hint">{{ selected.charset || '默认字符集' }} · {{ size(selected.size_bytes) }}</span>
      </div>
      <ServerBackupList
        :key="selected.id"
        :server="server"
        :database="selected"
        :closable="false"
      />
    </template>
  </div>
</template>

<style scoped>
.panel {
  display: flex;
  flex: 1 1 auto;
  height: 100%;
  min-width: 0;
  min-height: 0;
  flex-direction: column;
  gap: var(--sp-12);
}

.selector {
  flex: 0 1 var(--size-320);
  width: var(--size-320);
  max-width: 100%;
}

.chosen {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
  padding: var(--sp-8) var(--sp-12);
  border: 1px solid var(--color-border-1);
  border-radius: var(--border-radius-medium);
  background: var(--color-fill-1);
}

.mono {
  font-family: var(--font-mono);
  overflow-wrap: anywhere;
}

.hint {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}
</style>

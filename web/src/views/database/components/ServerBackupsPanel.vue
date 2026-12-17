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
  UiSpin,
  reportError,
} from '../../../components/ui'
import {
  listServerDatabases,
  type DatabaseServer,
  type ManagedDatabase,
} from '../../../api/database'
import ServerBackupList from './ServerBackupList.vue'
import ServerInstanceBackups from './ServerInstanceBackups.vue'

const props = defineProps<{ server: DatabaseServer }>()

const databases = ref<ManagedDatabase[]>([])
const selectedId = ref('')
const loading = ref(true)
const error = ref('')
let loadToken = 0

const selected = computed(
  () => databases.value.find((database) => database.id === selectedId.value) ?? null,
)
const options = computed(() =>
  databases.value.map((database) => ({
    // v1's schema row has no size; omit the suffix rather than show "0 B".
    label: database.size_bytes
      ? `${database.name} · ${size(database.size_bytes)}`
      : database.name,
    value: database.id,
  })),
)

async function load() {
  const token = ++loadToken
  loading.value = true
  error.value = ''
  try {
    const res = await listServerDatabases(props.server.id)
    if (token !== loadToken) return
    databases.value = res.databases
    if (!databases.value.some((database) => database.id === selectedId.value)) {
      selectedId.value = databases.value[0]?.id ?? ''
    }
  } catch (e) {
    if (token !== loadToken) return
    error.value = '读取数据库列表失败，无法选择备份目标。'
    reportError(e)
  } finally {
    if (token === loadToken) loading.value = false
  }
}

function size(bytes: number): string {
  // The v1 schema row does not publish a size; "—" is more honest than "0 B".
  if (!bytes) return '—'
  if (bytes < 1024) return `${bytes} B`
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KiB`
  if (bytes < 1024 * 1024 * 1024) return `${(bytes / 1024 / 1024).toFixed(1)} MiB`
  return `${(bytes / 1024 / 1024 / 1024).toFixed(2)} GiB`
}

watch(
  () => props.server.id,
  (id, previous) => {
    if (id !== previous) {
      databases.value = []
      selectedId.value = ''
      error.value = ''
    }
    void load()
  },
  { immediate: true },
)
</script>

<template>
  <div class="panel">
    <Toolbar aria-label="服务器备份工具栏">
      <template #start>
        <div class="selector" role="group" aria-label="数据库选择">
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

    <UiAlert v-if="error && databases.length" type="warning">
      {{ error }}
      <template #action>
        <UiButton size="small" @click="load">重试</UiButton>
      </template>
    </UiAlert>

    <!-- The sentence names what is being read, so it stays as the tip of Arco's spin. -->
    <UiSpin v-if="loading && !databases.length" tip="正在读取数据库列表…" />
    <EmptyState
      v-else-if="error && !databases.length"
      kind="error"
      title="读取数据库列表失败"
      :reason="error"
      next="确认节点在线、当前账号是管理员，然后重试。"
    >
      <template #actions>
        <UiButton type="primary" :loading="loading" @click="load">重试</UiButton>
      </template>
    </EmptyState>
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
        <span class="hint">
          {{ selected.charset || '默认字符集' }} ·
          {{ selected.size_bytes ? size(selected.size_bytes) : '大小未报告' }}
        </span>
      </div>
      <ServerBackupList
        :key="selected.id"
        :server="server"
        :database="selected"
        :closable="false"
      />
    </template>
    <ServerInstanceBackups :server="server" />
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
}

.mono {
  font-family: var(--font-mono);
  overflow-wrap: anywhere;
}

</style>

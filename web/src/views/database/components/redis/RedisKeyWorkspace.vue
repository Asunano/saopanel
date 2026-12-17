<script setup lang="ts">
// Redis keyspace work surface: DB tabs, prefix SCAN, bulk actions, row
// edit/delete dialogs and the read-only key detail modal. Writes always pass
// the selected connection and DB; failures stay as toasts.
import { computed, ref, watch } from 'vue'
import type { RedisStatus } from '../../../../api/redis'
import {
  UiAlert,
  UiButton,
  UiCard,
  UiIcon,
  UiInput,
  UiModal,
  UiPagination,
  UiSelect,
} from '../../../../components/ui'
import RedisBulkExpireDialog from './RedisBulkExpireDialog.vue'
import RedisDBTabs from './RedisDBTabs.vue'
import RedisDeleteDialog from './RedisDeleteDialog.vue'
import RedisKeyDialog from './RedisKeyDialog.vue'
import RedisKeyPane from './RedisKeyPane.vue'
import RedisKeyTable from './RedisKeyTable.vue'
import { useRedisKeyspace } from './useRedisKeyspace'

const props = withDefaults(
  defineProps<{
    status: RedisStatus | null
    active?: boolean
    conn?: string
    /** The service status is only usable for writes once it is confirmed ok. */
    serviceReady?: boolean
  }>(),
  { active: true, conn: '', serviceReady: true },
)
const emit = defineEmits<{ (e: 'changed'): void; (e: 'db', db: number): void }>()

const {
  selectedDB,
  prefix,
  keys,
  skipped,
  currentCursor,
  nextCursor,
  history,
  scanLoading,
  scanError,
  page,
  pageSize,
  dbTabs,
  dbCount,
  filtered,
  rows,
  selectedKeys,
  search,
  showAllKeys,
  reload,
  refreshFromStart,
  selectDB,
  next,
  previous,
  onPageChange,
  onPageSizeChange,
  emptyAction,
  openKey,
  closeDetail,
  selectedKey,
  detail,
  detailLoading,
  detailError,
  detailOpen,
} = useRedisKeyspace(
  () => props.status,
  () => props.active,
  () => props.conn,
)

const keyDialogOpen = ref(false)
const keyDialogMode = ref<'create' | 'edit'>('create')
const editingKey = ref('')
const deleteOpen = ref(false)
const deleteKeys = ref<string[]>([])
const deleteBulk = ref(false)
const expireOpen = ref(false)
const bulkAction = ref('')
const bulkOptions = [
  { label: '批量删除', value: 'delete' },
  { label: '批量设置有效期', value: 'expire' },
]
const bulkKeyNames = computed(() => selectedKeys.value.map(String))
const bulkReady = computed(
  () => props.serviceReady && bulkKeyNames.value.length > 0 && !!bulkAction.value,
)

watch(selectedDB, (db) => emit('db', db), { immediate: true })

function openCreate() {
  if (!props.serviceReady) return
  keyDialogMode.value = 'create'
  editingKey.value = ''
  keyDialogOpen.value = true
}

function openEdit(key: string) {
  if (!props.serviceReady) return
  keyDialogMode.value = 'edit'
  editingKey.value = key
  keyDialogOpen.value = true
}

function openDelete(key: string) {
  if (!props.serviceReady) return
  deleteKeys.value = [key]
  deleteBulk.value = false
  deleteOpen.value = true
}

function onBulk() {
  if (!props.serviceReady || !bulkReady.value) return
  if (bulkAction.value === 'delete') {
    deleteKeys.value = [...bulkKeyNames.value]
    deleteBulk.value = true
    deleteOpen.value = true
    return
  }
  expireOpen.value = true
}

function onMutated() {
  selectedKeys.value = []
  emit('changed')
  void reload(true)
}

defineExpose({ reload, refreshFromStart, openCreate })
</script>

<template>
  <div class="keyspace">
    <RedisDBTabs :tabs="dbTabs" :model-value="selectedDB" @update:model-value="selectDB" />

    <div class="search-row">
      <div class="search-field">
        <UiInput
          v-model="prefix"
          placeholder="请输入键名称"
          aria-label="键名称搜索"
          autocomplete="off"
          allow-clear
          @keyup.enter="search"
          @clear="showAllKeys"
        />
      </div>
      <UiButton type="primary" :loading="scanLoading" @click="search">
        <template #icon><UiIcon name="search" :size="14" /></template>
        搜索
      </UiButton>
      <UiButton :loading="scanLoading" @click="reload(true)">
        <template #icon><UiIcon name="refresh" :size="14" /></template>
        刷新
      </UiButton>
    </div>

    <UiAlert v-if="!serviceReady" type="warning">
      Redis 状态未确认或不可用，写操作已禁用。
    </UiAlert>
    <UiAlert v-if="scanError && keys.length" type="warning" title="刷新 keyspace 失败">
      {{ scanError }}
    </UiAlert>
    <UiCard class="keyspace-card" fill>
      <RedisKeyTable
        v-model:selected-keys="selectedKeys"
        :rows="rows"
        :loading="scanLoading"
        :scan-error="scanError"
        :filtered="filtered"
        :can-write="serviceReady"
        @open="openKey"
        @edit="openEdit"
        @delete="openDelete"
        @empty-action="emptyAction"
      />

      <footer class="pager">
        <div class="footer-start">
          <div class="bulk-bar">
            <UiSelect
              v-model="bulkAction"
              :options="bulkOptions"
              placeholder="请选择批量操作"
              class="bulk-select"
              aria-label="批量操作"
              :disabled="!serviceReady"
            />
            <UiButton size="small" :disabled="!bulkReady" @click="onBulk">执行</UiButton>
            <span v-if="selectedKeys.length" class="hint">
              已选 {{ selectedKeys.length }} 个 key
            </span>
          </div>
          <div class="pager-info">
            <span class="hint">共 {{ dbCount }} 个 key</span>
            <span class="hint">游标 {{ currentCursor }}</span>
            <span v-if="skipped" class="hint">跳过 {{ skipped }} 个 key</span>
            <UiButton
              size="small"
              :disabled="!history.length || scanLoading"
              @click="previous"
            >
              上一批
            </UiButton>
            <UiButton
              size="small"
              :disabled="nextCursor === '0' || scanLoading"
              @click="next"
            >
              下一批
            </UiButton>
          </div>
        </div>
        <UiPagination
          :total="keys.length"
          :current="page"
          :page-size="pageSize"
          :page-size-options="[10, 20, 50, 100]"
          :auto-adjust="false"
          show-page-size
          show-jumper
          size="small"
          @change="onPageChange"
          @page-size-change="onPageSizeChange"
        />
      </footer>
    </UiCard>

    <UiModal
      :visible="detailOpen"
      :title="selectedKey ? `Key 详情 · ${selectedKey}` : 'Key 详情'"
      :width="900"
      :footer="false"
      @cancel="closeDetail"
    >
      <RedisKeyPane
        :key-name="selectedKey"
        :value="detail"
        :loading="detailLoading"
        :error="detailError"
      />
    </UiModal>

    <RedisKeyDialog
      v-model:visible="keyDialogOpen"
      :mode="keyDialogMode"
      :key-name="editingKey"
      :db="selectedDB"
      :conn="conn"
      @saved="onMutated"
    />
    <RedisDeleteDialog
      v-model:visible="deleteOpen"
      :keys="deleteKeys"
      :bulk="deleteBulk"
      :db="selectedDB"
      :conn="conn"
      @deleted="onMutated"
    />
    <RedisBulkExpireDialog
      v-model:visible="expireOpen"
      :keys="bulkKeyNames"
      :db="selectedDB"
      :conn="conn"
      @updated="onMutated"
    />
  </div>
</template>

<style scoped>
.keyspace {
  display: flex;
  flex: 1 1 auto;
  width: 100%;
  min-width: 0;
  min-height: 0;
  flex-direction: column;
  gap: var(--sp-8);
}

.search-row {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: flex-end;
  gap: var(--sp-8);
  min-width: 0;
}

.search-field {
  flex: 0 1 var(--size-280);
  width: var(--size-280);
  max-width: 100%;
  min-width: 0;
}

.keyspace-card {
  display: flex;
  flex: 1 1 auto;
  width: 100%;
  min-width: 0;
  max-width: 100%;
  min-height: 0;
  flex-direction: column;
}

.pager {
  display: flex;
  flex: 0 0 auto;
  flex-wrap: wrap;
  align-items: flex-end;
  justify-content: space-between;
  gap: var(--sp-8) var(--sp-12);
  margin-top: var(--sp-12);
}

.footer-start,
.pager-info,
.bulk-bar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
  min-width: 0;
}

.footer-start {
  flex-direction: column;
  align-items: flex-start;
  gap: var(--sp-8);
}

.bulk-select {
  width: var(--size-180);
  max-width: 100%;
}

@media (max-width: 720px) {
  .keyspace {
    flex: 1 1 auto;
  }

  .search-field {
    flex: 1 1 100%;
    width: 100%;
  }

  .keyspace-card {
    flex: 0 0 auto;
  }

  .bulk-select {
    flex: 1 1 var(--size-140);
  }
}
</style>

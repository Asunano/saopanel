<script setup lang="ts">
// Redis backup list. Creating a backup can take a while (no client timeout),
// downloads open the byte route directly in a new tab, and every failure is a
// toast so the modal never grows a persistent red block.
import { ref, watch } from 'vue'
import {
  createRedisBackup,
  deleteRedisBackup,
  listRedisBackups,
  redisBackupDownloadURL,
  type RedisBackup,
} from '../../../../api/redis'
import { describeApiError } from '../../../../errors'
import {
  EmptyState,
  UiButton,
  UiModal,
  UiPopconfirm,
  UiSkeleton,
  UiTable,
  toast,
} from '../../../../components/ui'
import { formatBytes, formatTime, shortSha } from './redisFormat'

const props = withDefaults(
  defineProps<{ visible: boolean; conn: string; serviceReady?: boolean }>(),
  { serviceReady: true },
)
const emit = defineEmits<{ (e: 'update:visible', value: boolean): void }>()

const backups = ref<RedisBackup[]>([])
const loading = ref(false)
const creating = ref(false)
const deleting = ref('')
const error = ref('')
let token = 0

const columns = [
  { title: '文件名', dataIndex: 'name', slotName: 'name', width: 220 },
  { title: '大小', dataIndex: 'size', slotName: 'size', width: 110 },
  { title: '创建时间', dataIndex: 'created_at', slotName: 'created', width: 170 },
  { title: 'SHA-256', dataIndex: 'sha256', slotName: 'sha', width: 180 },
  { title: '操作', dataIndex: 'actions', slotName: 'actions', width: 140, fixed: 'right' as const },
]
const scroll = { x: '100%', minWidth: 820 }

async function load() {
  const current = ++token
  loading.value = true
  error.value = ''
  try {
    const result = await listRedisBackups(props.conn)
    if (current !== token) return
    backups.value = result.backups ?? []
  } catch (e) {
    if (current !== token) return
    error.value = describeApiError(e)
    toast.error(`读取备份列表失败：${error.value}`)
  } finally {
    if (current === token) loading.value = false
  }
}

watch(
  () => props.visible,
  (open, was) => {
    if (!open) {
      token += 1
      return
    }
    if (!was) backups.value = []
    void load()
  },
  { immediate: true },
)

watch(
  () => props.conn,
  () => {
    if (!props.visible) return
    backups.value = []
    void load()
  },
)

function close() {
  if (creating.value || deleting.value) return
  emit('update:visible', false)
}

async function create() {
  if (creating.value || !props.serviceReady) return
  creating.value = true
  try {
    const result = await createRedisBackup(props.conn)
    const name = result?.backup?.name
    toast.success(name ? `备份已创建：${name}` : '备份已创建')
    await load()
  } catch (e) {
    toast.error(`创建备份失败：${describeApiError(e)}`)
  } finally {
    creating.value = false
  }
}

function download(name: string) {
  window.open(redisBackupDownloadURL(name, props.conn), '_blank', 'noopener,noreferrer')
}

async function remove(name: string) {
  if (deleting.value || !props.serviceReady) return
  deleting.value = name
  try {
    await deleteRedisBackup(name, props.conn)
    toast.success('备份已删除')
    await load()
  } catch (e) {
    toast.error(`删除备份失败：${describeApiError(e)}`)
  } finally {
    deleting.value = ''
  }
}
</script>

<template>
  <UiModal
    :visible="visible"
    title="Redis 备份"
    :width="820"
    :footer="false"
    :busy="creating || !!deleting"
    @cancel="close"
  >
    <div class="dialog-body">
      <UiAlert v-if="!serviceReady" type="warning">
        Redis 状态未知或不可用，创建与删除备份已禁用。
      </UiAlert>
      <div class="toolbar">
        <span class="hint">共 {{ backups.length }} 份备份</span>
        <div class="toolbar-actions">
          <UiButton
            type="primary"
            size="small"
            :loading="creating"
            :disabled="!serviceReady || !!deleting"
            @click="create"
          >
            创建备份
          </UiButton>
          <UiButton
            size="small"
            :loading="loading"
            :disabled="creating || !!deleting"
            @click="load"
          >
            刷新
          </UiButton>
        </div>
      </div>

      <UiSkeleton v-if="loading && !backups.length" :animation="true" :rows="5" />
      <UiTable
        v-else
        :columns="columns"
        :data="backups"
        :loading="loading"
        :pagination="false"
        :scroll="scroll"
        row-key="name"
        stripe
      >
        <template #name="{ record }">
          <span class="mono cell-ellipsis" :title="record.name">{{ record.name }}</span>
        </template>
        <template #size="{ record }">
          <span class="tabular-nums">{{ formatBytes(record.size) }}</span>
        </template>
        <template #created="{ record }">{{ formatTime(record.created_at) }}</template>
        <template #sha="{ record }">
          <span class="mono cell-ellipsis" :title="record.sha256 || '—'">
            {{ shortSha(record.sha256) }}
          </span>
        </template>
        <template #actions="{ record }">
          <div class="row-actions">
            <UiButton size="small" @click="download(record.name)">下载</UiButton>
            <UiPopconfirm :content="`删除备份 ${record.name}？`" @ok="remove(record.name)">
              <UiButton
                size="small"
                status="danger"
                :disabled="!serviceReady"
                :loading="deleting === record.name"
              >
                删除
              </UiButton>
            </UiPopconfirm>
          </div>
        </template>
        <template #empty>
          <EmptyState
            v-if="error"
            kind="error"
            title="读取备份列表失败"
            :reason="error"
            next="确认当前连接可访问后重试。"
          >
            <template #actions>
              <UiButton type="primary" :loading="loading" @click="load">重试</UiButton>
            </template>
          </EmptyState>
          <EmptyState
            v-else
            kind="empty"
            title="还没有备份"
            reason="还没有创建 Redis 备份。"
            next="点击“创建备份”保存当前数据。"
          />
        </template>
      </UiTable>

      <div class="actions">
        <UiButton :disabled="creating || !!deleting" @click="close">关闭</UiButton>
      </div>
    </div>
  </UiModal>
</template>

<style scoped>
.dialog-body {
  display: flex;
  min-width: 0;
  flex-direction: column;
  gap: var(--sp-12);
}

.toolbar,
.toolbar-actions,
.row-actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
  min-width: 0;
}

.toolbar {
  justify-content: space-between;
}

.row-actions {
  gap: var(--sp-4);
}

.cell-ellipsis {
  display: block;
  max-width: 100%;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.hint {
  margin: 0;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.actions {
  display: flex;
  justify-content: flex-end;
  gap: var(--sp-8);
}
</style>

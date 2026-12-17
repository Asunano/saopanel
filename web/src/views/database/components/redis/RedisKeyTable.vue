<script setup lang="ts">
// Full-width keyspace table. Row selection is scoped to the visible page; the
// key name opens the read-only detail modal, and edit/delete sit in the fixed
// action column. Arco's scroll prop owns horizontal overflow on narrow screens.
import { computed } from 'vue'
import { EmptyState, UiButton, UiSpin, UiTable } from '../../../../components/ui'

export interface RedisKeyRow {
  key: string
  loading: boolean
  preview: string
  type: string
  length: string
  ttl: string
}

const props = withDefaults(
  defineProps<{
    rows: RedisKeyRow[]
    loading: boolean
    scanError: string
    filtered: boolean
    selectedKeys: (string | number)[]
    /** Writes are offered only while the service state is confirmed ok. */
    canWrite?: boolean
  }>(),
  { canWrite: true },
)

const emit = defineEmits<{
  (e: 'update:selectedKeys', keys: (string | number)[]): void
  (e: 'open', key: string): void
  (e: 'edit', key: string): void
  (e: 'delete', key: string): void
  (e: 'empty-action'): void
}>()

const selected = computed({
  get: () => props.selectedKeys,
  set: (keys: (string | number)[]) => emit('update:selectedKeys', keys),
})

const rowSelection = {
  type: 'checkbox' as const,
  showCheckedAll: true,
  onlyCurrent: true,
}

const columns = [
  { title: '键', dataIndex: 'key', slotName: 'key', width: 240 },
  { title: '值', dataIndex: 'preview', slotName: 'preview', width: 280 },
  { title: '数据类型', dataIndex: 'type', slotName: 'type', width: 110 },
  { title: '数据长度', dataIndex: 'length', slotName: 'length', width: 100 },
  { title: '有效期', dataIndex: 'ttl', slotName: 'ttl', width: 110 },
  { title: '操作', dataIndex: 'actions', slotName: 'actions', width: 120, fixed: 'right' as const },
]

const scroll = { x: '100%', minWidth: 960 }

const empty = computed(() => {
  if (props.scanError && !props.rows.length) {
    return {
      kind: 'error' as const,
      title: '读取 keyspace 失败',
      reason: props.scanError,
      next: '确认 Redis 可用后重试。',
      cta: '重试',
    }
  }
  if (props.filtered) {
    return {
      kind: 'filtered' as const,
      title: '没有匹配前缀的 key',
      reason: '当前前缀下没有 key。',
      next: '调整前缀或查看全部 key。',
      cta: '查看全部 key',
    }
  }
  return {
    kind: 'empty' as const,
    title: 'keyspace 为空',
    reason: '当前 DB 中还没有任何 key。',
    next: '写入数据或添加 Key 后重新扫描。',
    cta: '重新扫描',
  }
})
</script>

<template>
  <div class="table-scroll">
    <!-- Arco's table owns striping, loading mask and horizontal scroll; the
         card above is the only frame. -->
    <UiTable
      v-if="rows.length"
      v-model:selected-keys="selected"
      :columns="columns"
      :data="rows"
      :loading="loading"
      :pagination="false"
      :scroll="scroll"
      :row-selection="rowSelection"
      row-key="key"
      stripe
    >
      <template #key="{ record }">
        <button
          type="button"
          class="key-link mono key-name"
          :title="record.key"
          :aria-label="`查看 key ${record.key} 详情`"
          @click="emit('open', String(record.key))"
        >
          {{ record.key }}
        </button>
      </template>
      <template #preview="{ record }">
        <span v-if="record.loading" class="hint">加载中…</span>
        <span v-else class="preview" :title="record.preview">{{ record.preview }}</span>
      </template>
      <template #type="{ record }">
        <span class="cell">{{ record.type }}</span>
      </template>
      <template #length="{ record }">
        <span class="cell tabular-nums">{{ record.length }}</span>
      </template>
      <template #ttl="{ record }">
        <span class="cell">{{ record.ttl }}</span>
      </template>
      <template #actions="{ record }">
        <div class="row-actions">
          <UiButton
            type="text"
            size="small"
            class="edit-link"
            :disabled="!canWrite"
            :aria-label="`编辑 key ${record.key}`"
            @click.stop="emit('edit', String(record.key))"
          >
            编辑
          </UiButton>
          <UiButton
            type="text"
            size="small"
            status="danger"
            :disabled="!canWrite"
            :aria-label="`删除 key ${record.key}`"
            @click.stop="emit('delete', String(record.key))"
          >
            删除
          </UiButton>
        </div>
      </template>
    </UiTable>

    <EmptyState
      v-else-if="!loading"
      :kind="empty.kind"
      :title="empty.title"
      :reason="empty.reason"
      :next="empty.next"
      :cta="empty.cta"
      @action="emit('empty-action')"
    />

    <!-- The sentence names what is being read, so it stays as the tip of Arco's spin. -->
    <UiSpin v-else tip="正在扫描 keyspace…" />
  </div>
</template>

<style scoped>
.table-scroll {
  display: flex;
  flex: 1 1 auto;
  min-width: 0;
  min-height: 0;
  flex-direction: column;
  overflow: auto;
  overscroll-behavior-x: contain;
}

.key-name,
.preview {
  display: block;
  max-width: 100%;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.key-link {
  max-width: 100%;
  padding: 0;
  border: 0;
  background: transparent;
  color: rgb(var(--primary-6));
  font-size: inherit;
  text-align: left;
  cursor: pointer;
}

.key-link:hover {
  text-decoration: underline;
}

.key-link:focus-visible {
  border-radius: var(--border-radius-small);
  outline: 2px solid rgb(var(--primary-6));
  outline-offset: 2px;
}

.preview {
  color: var(--color-text-2);
}

.cell {
  display: inline-block;
  max-width: 100%;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.row-actions {
  display: inline-flex;
  align-items: center;
  gap: var(--sp-4);
}

.edit-link {
  color: rgb(var(--primary-6));
}
</style>

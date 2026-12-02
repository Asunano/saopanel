<script setup lang="ts">
// The always-visible detail pane. It owns the delete confirmation so both the
// wide pane and the narrow drawer use the same typed-name rule.
import { computed, ref, watch } from 'vue'
import { deleteRedisKey, type RedisValue } from '../../../api/redis'
import {
  EmptyState,
  UiAlert,
  UiButton,
  UiInput,
  reportError,
  toast,
} from '../../../components/ui'
import RedisKeyDetail from './RedisKeyDetail.vue'

const props = defineProps<{
  keyName: string
  value: RedisValue | null
  loading: boolean
  error: string
}>()

const emit = defineEmits<{ (e: 'deleted', key: string): void }>()

const deleteArmed = ref(false)
const deleteConfirm = ref('')
const deleting = ref(false)
const deleteError = ref('')
const deleteReady = computed(
  () => Boolean(props.keyName) && deleteConfirm.value === props.keyName && !deleting.value,
)

function reset() {
  deleteArmed.value = false
  deleteConfirm.value = ''
  deleteError.value = ''
}

watch(() => props.keyName, reset)

async function confirmDelete() {
  if (!deleteReady.value) return
  deleting.value = true
  deleteError.value = ''
  try {
    const result = await deleteRedisKey(props.keyName, deleteConfirm.value)
    toast[result.deleted ? 'success' : 'warning'](
      result.deleted ? `已删除 key ${props.keyName}` : '该 key 已不存在',
    )
    emit('deleted', props.keyName)
    reset()
  } catch (e) {
    deleteError.value = e instanceof Error ? e.message : String(e)
    reportError(e, '删除 Redis key 失败')
  } finally {
    deleting.value = false
  }
}
</script>

<template>
  <div class="pane">
    <EmptyState
      v-if="!keyName"
      kind="empty"
      title="选择一个 key"
      reason="左侧扫描结果中的 key 会在这里显示类型、TTL、内存与内容。"
      next="SCAN 只读取 key 名，不会自动读取每个 key 的值。"
    />

    <template v-else>
      <header class="pane-head">
        <span class="hint">Key 详情</span>
        <code class="mono">{{ keyName }}</code>
      </header>

      <RedisKeyDetail :value="value" :loading="loading" :error="error" />

      <div v-if="!loading && !error" class="danger">
        <UiButton v-if="!deleteArmed" status="danger" @click="deleteArmed = true">
          删除这个 key
        </UiButton>
        <template v-else>
          <UiAlert type="warning" title="不可撤销">
            只执行一次 DEL；不会 FLUSHDB/FLUSHALL，也不会修改 CONFIG。请输入完整 key 名确认。
          </UiAlert>
          <code class="mono key-name">{{ keyName }}</code>
          <UiInput v-model="deleteConfirm" :placeholder="keyName" autocomplete="off" />
          <p v-if="deleteError" class="error">{{ deleteError }}</p>
          <div class="actions">
            <UiButton @click="reset">取消</UiButton>
            <UiButton
              type="primary"
              status="danger"
              :loading="deleting"
              :disabled="!deleteReady"
              @click="confirmDelete"
            >
              删除 key
            </UiButton>
          </div>
        </template>
      </div>
    </template>
  </div>
</template>

<style scoped>
.pane {
  display: flex;
  min-width: 0;
  flex-direction: column;
  gap: var(--sp-12);
}

.pane-head {
  display: flex;
  flex-direction: column;
  gap: var(--sp-4);
  padding-bottom: var(--sp-8);
  border-bottom: 1px solid var(--color-border-2);
}

.danger {
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  gap: var(--sp-8);
  margin-top: var(--sp-8);
  padding-top: var(--sp-12);
  border-top: 1px solid var(--color-border-1);
}

.actions {
  display: flex;
  justify-content: flex-end;
  gap: var(--sp-8);
}

.mono,
.key-name {
  font-family: var(--font-family-code);
  overflow-wrap: anywhere;
}

.hint,
.error {
  margin: 0;
  font-size: var(--fs-hint);
}

.hint {
  color: var(--color-text-3);
}

.error {
  color: rgb(var(--danger-6));
}
</style>

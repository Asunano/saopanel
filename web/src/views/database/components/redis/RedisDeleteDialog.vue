<script setup lang="ts">
// Delete confirmation for one key or the checked batch. A single key deletes
// directly after confirmation; a batch requires typing DELETE, matching the
// agent's confirm phrase. Failures go to toast rather than a red block.
import { computed, ref } from 'vue'
import { deleteRedisKeys } from '../../../../api/redis'
import { describeApiError } from '../../../../errors'
import { UiButton, UiModal, UiTypedConfirm, toast } from '../../../../components/ui'

const props = defineProps<{
  visible: boolean
  keys: string[]
  bulk: boolean
  db: number
  conn: string
}>()
const emit = defineEmits<{
  (e: 'update:visible', value: boolean): void
  (e: 'deleted'): void
}>()

const busy = ref(false)
const single = computed(() => props.keys[0] ?? '')
const description = computed(() =>
  props.bulk
    ? `将删除选中的 ${props.keys.length} 个 key，操作不可恢复。`
    : `将删除 key「${single.value}」，操作不可恢复。`,
)
const previewKeys = computed(() => props.keys.slice(0, 6))

function close() {
  if (!busy.value) emit('update:visible', false)
}

async function submit() {
  if (!props.keys.length || busy.value) return
  busy.value = true
  try {
    const res = await deleteRedisKeys(props.keys, props.db, props.conn)
    const deleted = res?.deleted ?? props.keys.length
    const missing = res?.missing ?? 0
    toast.success(
      missing > 0 ? `已删除 ${deleted} 个 key，${missing} 个不存在` : `已删除 ${deleted} 个 key`,
    )
    emit('deleted')
    emit('update:visible', false)
  } catch (e) {
    toast.error(`删除 key 失败：${describeApiError(e)}`)
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <UiTypedConfirm
    :visible="visible && bulk"
    title="批量删除 Key"
    expected="DELETE"
    :description="description"
    confirm-label="删除"
    danger
    :busy="busy"
    @confirm="submit"
    @cancel="close"
  >
    <div class="key-list">
      <code v-for="key in previewKeys" :key="key" class="mono key-name">{{ key }}</code>
      <span v-if="keys.length > previewKeys.length" class="hint">
        … 共 {{ keys.length }} 个 key
      </span>
    </div>
  </UiTypedConfirm>

  <UiModal
    :visible="visible && !bulk"
    title="删除 Key"
    :width="520"
    :footer="false"
    :mask-closable="!busy"
    @cancel="close"
  >
    <div class="body">
      <p class="hint">删除后不可恢复，确认删除以下 key？</p>
      <code class="mono key-name">{{ single }}</code>
      <div class="actions">
        <UiButton :disabled="busy" @click="close">取消</UiButton>
        <UiButton
          type="primary"
          status="danger"
          :loading="busy"
          :disabled="busy || !keys.length"
          @click="submit"
        >
          删除
        </UiButton>
      </div>
    </div>
  </UiModal>
</template>

<style scoped>
.body,
.key-list {
  display: flex;
  min-width: 0;
  flex-direction: column;
  gap: var(--sp-8);
}

.key-list {
  max-height: var(--size-180);
  margin-top: var(--sp-8);
  overflow: auto;
}

.key-name {
  overflow-wrap: anywhere;
  font-family: var(--font-mono);
  font-size: var(--fs-hint);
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
  margin-top: var(--sp-16);
}
</style>

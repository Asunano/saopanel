<script setup lang="ts">
// FLUSHDB confirmation. The target connection and DB are named before the
// operator types the phrase the agent requires; failures stay as toasts.
import { computed, ref } from 'vue'
import { flushRedisDB } from '../../../../api/redis'
import { describeApiError } from '../../../../errors'
import { UiTypedConfirm, toast } from '../../../../components/ui'

const props = defineProps<{
  visible: boolean
  db: number
  conn: string
  connLabel: string
}>()
const emit = defineEmits<{
  (e: 'update:visible', value: boolean): void
  (e: 'flushed'): void
}>()

const busy = ref(false)
const description = computed(
  () =>
    `将清空「${props.connLabel}」的 DB${props.db} 中全部 key，操作不可恢复。` +
    ' 如需保留数据，请先创建备份。',
)

function close() {
  if (!busy.value) emit('update:visible', false)
}

async function submit() {
  if (busy.value) return
  busy.value = true
  try {
    await flushRedisDB(props.db, props.conn)
    toast.success(`已清空 DB${props.db}`)
    emit('flushed')
    emit('update:visible', false)
  } catch (e) {
    toast.error(`清空数据库失败：${describeApiError(e)}`)
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <UiTypedConfirm
    :visible="visible"
    title="清空数据库"
    expected="FLUSHDB"
    :description="description"
    confirm-label="清空"
    danger
    :busy="busy"
    @confirm="submit"
    @cancel="close"
  />
</template>

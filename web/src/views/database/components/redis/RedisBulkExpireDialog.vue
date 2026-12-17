<script setup lang="ts">
// Batch TTL editor for the checked keys: 0/PERSIST or a positive number of
// seconds. The backend applies it to every selected key and reports missing.
import { computed, nextTick, ref, watch } from 'vue'
import { expireRedisKeys } from '../../../../api/redis'
import { describeApiError } from '../../../../errors'
import {
  UiButton,
  UiForm,
  UiFormItem,
  UiInput,
  UiModal,
  UiSelect,
  toast,
} from '../../../../components/ui'
import { parseTtl, REDIS_TTL_OPTIONS } from './redisKeyForm'

const props = defineProps<{
  visible: boolean
  keys: string[]
  db: number
  conn: string
}>()
const emit = defineEmits<{
  (e: 'update:visible', value: boolean): void
  (e: 'updated'): void
}>()

const ttlOption = ref('forever')
const ttlCustom = ref('')
const busy = ref(false)
const formRef = ref<InstanceType<typeof UiForm> | null>(null)
const ttl = computed(() => parseTtl(ttlOption.value, ttlCustom.value))
const previewKeys = computed(() => props.keys.slice(0, 4))
const formModel = computed(() => ({ ttlOption: ttlOption.value, ttlCustom: ttlCustom.value }))
const rules = computed(() => ({
  ttlCustom: [
    {
      validator: (_value: unknown, cb: (error?: string) => void) =>
        cb(ttl.value.issue || undefined),
    },
  ],
}))

watch(
  () => props.visible,
  (open) => {
    if (!open) return
    ttlOption.value = 'forever'
    ttlCustom.value = ''
    void nextTick(() => formRef.value?.clearValidate())
  },
)

function close() {
  if (!busy.value) emit('update:visible', false)
}

async function submit() {
  if (busy.value || !props.keys.length) return
  if (await formRef.value?.validate()) return
  busy.value = true
  try {
    const res = await expireRedisKeys(props.keys, ttl.value.value, props.db, props.conn)
    const updated = res?.updated ?? props.keys.length
    const missing = res?.missing ?? 0
    toast.success(
      missing > 0
        ? `已更新 ${updated} 个 key 的有效期，${missing} 个不存在`
        : `已更新 ${updated} 个 key 的有效期`,
    )
    emit('updated')
    emit('update:visible', false)
  } catch (e) {
    toast.error(`设置有效期失败：${describeApiError(e)}`)
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <UiModal
    :visible="visible"
    title="批量设置有效期"
    :width="560"
    :footer="false"
    :busy="busy"
    @cancel="close"
  >
    <UiForm ref="formRef" :model="formModel" :rules="rules" layout="vertical" class="form" @submit="submit">
      <p class="hint">将为选中的 {{ keys.length }} 个 key 设置有效期。</p>
      <div class="key-list">
        <code v-for="key in previewKeys" :key="key" class="mono key-name">{{ key }}</code>
        <span v-if="keys.length > previewKeys.length" class="hint">
          … 共 {{ keys.length }} 个 key
        </span>
      </div>
      <UiFormItem
        field="ttlCustom"
        label="有效期"
        extra="永久为 0；自定义秒数范围 1 到 315360000。"
      >
        <div class="ttl-row">
          <UiSelect
            v-model="ttlOption"
            :options="REDIS_TTL_OPTIONS"
            :disabled="busy"
            aria-label="有效期"
          />
          <UiInput
            v-if="ttlOption === 'custom'"
            v-model="ttlCustom"
            placeholder="秒数 1-315360000"
            autocomplete="off"
            :disabled="busy"
            :input-attrs="{ inputmode: 'numeric' }"
            aria-label="自定义有效期秒数"
          />
        </div>
      </UiFormItem>
      <div class="actions">
        <UiButton :disabled="busy" @click="close">取消</UiButton>
        <UiButton
          type="primary"
          html-type="submit"
          :loading="busy"
          :disabled="busy || !keys.length"
        >
          保存
        </UiButton>
      </div>
    </UiForm>
  </UiModal>
</template>

<style scoped>
.form,
.field {
  display: flex;
  min-width: 0;
  flex-direction: column;
  gap: var(--sp-8);
}

.field {
  gap: var(--sp-4);
  color: var(--color-text-2);
  font-size: var(--fs-body);
}

.ttl-row {
  display: flex;
  flex-wrap: wrap;
  gap: var(--sp-8);
  min-width: 0;
}

.ttl-row > * {
  flex: 1 1 var(--size-160);
  min-width: 0;
}

.key-list {
  display: flex;
  max-height: var(--size-120);
  min-width: 0;
  flex-direction: column;
  gap: var(--sp-4);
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
  margin-top: var(--sp-8);
}
</style>

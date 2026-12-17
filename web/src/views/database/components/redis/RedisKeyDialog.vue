<script setup lang="ts">
// Add/edit dialog for one Redis key. Create picks one of the five editable
// types; edit loads the current value first and refuses to save truncated
// values or Stream (the read surface cannot round-trip them safely).
import { computed, nextTick, ref, watch } from 'vue'
import {
  createRedisKey,
  getRedisKey,
  updateRedisKey,
  type RedisKeyInput,
  type RedisKeyType,
} from '../../../../api/redis'
import { describeApiError } from '../../../../errors'
import {
  UiAlert,
  UiButton,
  UiForm,
  UiFormItem,
  UiInput,
  UiModal,
  UiSelect,
  UiSpin,
  UiTextarea,
  toast,
} from '../../../../components/ui'
import {
  keyNameIssue,
  keyTypeLabel,
  parseKeyValue,
  parseTtl,
  REDIS_KEY_TYPES,
  REDIS_KEY_TYPE_OPTIONS,
  REDIS_TTL_OPTIONS,
  ttlFromValue,
  VALUE_HINT,
  VALUE_PLACEHOLDER,
  valueText as valueToText,
} from './redisKeyForm'

const props = defineProps<{
  visible: boolean
  mode: 'create' | 'edit'
  keyName?: string
  db: number
  conn: string
}>()
const emit = defineEmits<{
  (e: 'update:visible', value: boolean): void
  (e: 'saved', editing: boolean): void
}>()

const editing = computed(() => props.mode === 'edit')
const key = ref('')
const type = ref<RedisKeyType>('string')
const shownType = ref('string')
const valueText = ref('')
const ttlOption = ref('forever')
const ttlCustom = ref('')
const loading = ref(false)
const submitting = ref(false)
const loadError = ref('')
const blocked = ref(false)
const formRef = ref<InstanceType<typeof UiForm> | null>(null)
let loadToken = 0

const ttl = computed(() => parseTtl(ttlOption.value, ttlCustom.value))
const parsed = computed(() => parseKeyValue(type.value, valueText.value))
const canSubmit = computed(
  () => !submitting.value && !loading.value && !loadError.value && !blocked.value,
)
const formModel = computed(() => ({
  key: key.value,
  type: type.value,
  ttlOption: ttlOption.value,
  ttlCustom: ttlCustom.value,
  valueText: valueText.value,
}))
const rules = computed(() => ({
  key: [
    { required: true, message: '请输入键名' },
    {
      validator: (_value: unknown, cb: (error?: string) => void) =>
        cb(keyNameIssue(key.value) || undefined),
    },
  ],
  ttlCustom: [
    {
      validator: (_value: unknown, cb: (error?: string) => void) =>
        cb(parseTtl(ttlOption.value, ttlCustom.value).issue || undefined),
    },
  ],
  valueText: [
    {
      validator: (_value: unknown, cb: (error?: string) => void) =>
        cb(blocked.value ? undefined : parseKeyValue(type.value, valueText.value).issue || undefined),
    },
  ],
}))
const typeLabelText = computed(() =>
  keyTypeLabel(editing.value ? shownType.value : type.value),
)

function reset() {
  key.value = editing.value ? props.keyName ?? '' : ''
  type.value = 'string'
  shownType.value = 'string'
  valueText.value = ''
  ttlOption.value = 'forever'
  ttlCustom.value = ''
  loading.value = false
  submitting.value = false
  loadError.value = ''
  blocked.value = false
  void nextTick(() => formRef.value?.clearValidate())
}

function close() {
  if (submitting.value) return
  emit('update:visible', false)
}

async function loadValue() {
  const name = props.keyName ?? ''
  if (!name) return
  const current = ++loadToken
  loading.value = true
  loadError.value = ''
  try {
    const value = await getRedisKey(name, props.db, props.conn)
    if (current !== loadToken) return
    key.value = value.key || name
    shownType.value = value.type
    type.value = REDIS_KEY_TYPES.includes(value.type as RedisKeyType)
      ? (value.type as RedisKeyType)
      : 'string'
    blocked.value = value.truncated === true || value.type === 'stream'
    valueText.value = valueToText(value)
    const ttlState = ttlFromValue(value.ttl)
    ttlOption.value = ttlState.option
    ttlCustom.value = ttlState.custom
    void nextTick(() => formRef.value?.clearValidate())
  } catch (e) {
    if (current !== loadToken) return
    const message = describeApiError(e)
    loadError.value = message
    toast.error(`读取 key 失败：${message}`)
  } finally {
    if (current === loadToken) loading.value = false
  }
}

watch(
  () => [props.visible, props.mode, props.keyName] as const,
  ([open]) => {
    if (!open) {
      loadToken += 1
      return
    }
    reset()
    if (editing.value && props.keyName) void loadValue()
  },
  { immediate: true },
)

async function submit() {
  if (!canSubmit.value) return
  if (await formRef.value?.validate()) return
  const input: RedisKeyInput = {
    key: key.value,
    type: type.value,
    ttl_seconds: ttl.value.value,
    ...parsed.value.data,
  }
  submitting.value = true
  try {
    if (editing.value) await updateRedisKey(input, props.db, props.conn)
    else await createRedisKey(input, props.db, props.conn)
    toast.success(editing.value ? 'Key 已更新' : 'Key 已创建')
    emit('saved', editing.value)
    emit('update:visible', false)
  } catch (e) {
    toast.error(`${editing.value ? '更新' : '添加'} Key 失败：${describeApiError(e)}`)
  } finally {
    submitting.value = false
  }
}
</script>

<template>
  <UiModal
    :visible="visible"
    :title="editing ? `编辑 Key${keyName ? ` · ${keyName}` : ''}` : '添加 Key'"
    :width="660"
    :footer="false"
    :busy="submitting"
    @cancel="close"
  >
    <div class="dialog-body">
      <UiSpin v-if="loading" tip="正在读取 key 内容…" />
      <div v-else-if="loadError" class="failed" role="alert">
        <strong>读取失败</strong>
        <p class="hint">{{ loadError }}</p>
        <p class="hint">无法安全编辑该 key，请关闭后重试。</p>
      </div>
      <UiForm v-else ref="formRef" :model="formModel" :rules="rules" layout="vertical" class="form" @submit="submit">
        <UiFormItem
          field="key"
          label="键名"
          extra="不能包含控制字符，最多 1024 字节。"
        >
          <UiInput
            v-model="key"
            :disabled="editing || submitting"
            placeholder="例如 user:1"
            autocomplete="off"
            aria-label="键名"
          />
        </UiFormItem>

        <UiFormItem field="type" label="类型">
          <UiSelect
            v-if="!editing"
            v-model="type"
            :options="REDIS_KEY_TYPE_OPTIONS"
            :disabled="submitting"
            aria-label="数据类型"
          />
          <UiInput v-else :model-value="typeLabelText" disabled aria-label="数据类型" />
        </UiFormItem>

        <UiFormItem
          field="ttlCustom"
          label="有效期"
          extra="永久为 0；自定义秒数范围 1 到 315360000。"
        >
          <div class="ttl-row">
            <UiSelect
              v-model="ttlOption"
              :options="REDIS_TTL_OPTIONS"
              :disabled="submitting"
              aria-label="有效期"
            />
            <UiInput
              v-if="ttlOption === 'custom'"
              v-model="ttlCustom"
              placeholder="秒数 1-315360000"
              autocomplete="off"
              :disabled="submitting"
              :input-attrs="{ inputmode: 'numeric' }"
              aria-label="自定义有效期秒数"
            />
          </div>
        </UiFormItem>

        <UiFormItem
          field="valueText"
          :label="`值（${typeLabelText}）`"
          :extra="VALUE_HINT[type]"
        >
          <UiTextarea
            v-model="valueText"
            :auto-size="{ minRows: 6, maxRows: 14 }"
            :placeholder="VALUE_PLACEHOLDER[type]"
            :disabled="submitting || blocked"
            aria-label="键值"
          />
        </UiFormItem>

        <UiAlert v-if="blocked" type="warning" title="无法安全编辑">
          内容超出读取上限，无法安全编辑，请使用 redis-cli
        </UiAlert>

        <div class="actions">
          <UiButton :disabled="submitting" @click="close">取消</UiButton>
          <UiButton
            type="primary"
            html-type="submit"
            :loading="submitting"
            :disabled="!canSubmit"
          >
            保存
          </UiButton>
        </div>
      </UiForm>
    </div>
  </UiModal>
</template>

<style scoped>
.dialog-body,
.form {
  display: flex;
  min-width: 0;
  flex-direction: column;
  gap: var(--sp-12);
}

.field {
  display: flex;
  min-width: 0;
  flex-direction: column;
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

.failed {
  display: flex;
  flex-direction: column;
  gap: var(--sp-4);
  padding: var(--sp-16) 0;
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

<script setup lang="ts">
import { nextTick, ref, watch } from 'vue'
import { ApiError } from '../../../api'
import { disableTwoFactor } from '../../../api/twoFactor'
import {
  UiAlert,
  UiButton,
  UiForm,
  UiFormItem,
  UiInput,
  UiInputPassword,
  UiModal,
  toast,
} from '../../../components/ui'

const props = defineProps<{ visible: boolean }>()
const emit = defineEmits<{
  (e: 'update:visible', value: boolean): void
  (e: 'disabled'): void
}>()

const form = ref({ password: '', code: '', typed: '' })
const formRef = ref<InstanceType<typeof UiForm> | null>(null)
const busy = ref(false)
const error = ref('')
const rules = {
  password: [{ required: true, message: '请输入当前密码' }],
  code: [{ required: true, message: '请输入验证码或恢复码' }],
  typed: [
    { required: true, message: '请输入确认词“关闭两步验证”' },
    {
      validator: (_value: unknown, callback: (error?: string) => void) => {
        if (form.value.typed.trim() && form.value.typed.trim() !== '关闭两步验证') {
          return callback('请输入确认词“关闭两步验证”')
        }
        callback(undefined)
      },
    },
  ],
}

watch(
  () => props.visible,
  (visible) => {
    if (!visible) return
    form.value = { password: '', code: '', typed: '' }
    error.value = ''
    busy.value = false
    void nextTick(() => formRef.value?.clearValidate())
  },
)

async function submit() {
  if (busy.value) return
  if (await formRef.value?.validate()) return
  busy.value = true
  error.value = ''
  try {
    await disableTwoFactor(form.value.password, form.value.code)
    toast.success('两步验证已关闭')
    emit('disabled')
    emit('update:visible', false)
  } catch (e) {
    if (e instanceof ApiError && e.status === 422) error.value = '密码或验证码不正确'
    else if (e instanceof ApiError && e.status === 429) error.value = '尝试过于频繁，请稍后再试'
    else error.value = e instanceof Error ? e.message : '关闭失败'
  } finally {
    busy.value = false
  }
}

function close() {
  if (!busy.value) emit('update:visible', false)
}
</script>

<template>
  <UiModal
    :visible="visible"
    title="关闭两步验证"
    :width="460"
    :mask-closable="false"
    :busy="busy"
    @cancel="close"
  >
    <p class="hint">关闭需要验证密码，以及当前验证器验证码或一枚未使用的恢复码。</p>
    <UiAlert v-if="error" type="error">{{ error }}</UiAlert>
    <UiForm ref="formRef" :model="form" :rules="rules" layout="vertical" @submit.prevent>
      <UiFormItem field="password" label="当前密码" required>
        <UiInputPassword v-model="form.password" autocomplete="current-password" />
      </UiFormItem>
      <UiFormItem field="code" label="验证码或恢复码" required>
        <UiInput v-model="form.code" autocomplete="one-time-code" placeholder="6 位验证码或恢复码" />
      </UiFormItem>
      <UiFormItem field="typed" label="输入确认词" required>
        <UiInput v-model="form.typed" placeholder="关闭两步验证" autocomplete="off" />
      </UiFormItem>
    </UiForm>
    <template #footer>
      <div class="actions">
        <UiButton :disabled="busy" @click="close">取消</UiButton>
        <UiButton type="primary" :loading="busy" @click="submit">关闭两步验证</UiButton>
      </div>
    </template>
  </UiModal>
</template>

<style scoped>
.actions {
  display: flex;
  justify-content: flex-end;
  gap: var(--sp-8);
}
</style>

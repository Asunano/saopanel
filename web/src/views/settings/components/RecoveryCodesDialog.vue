<script setup lang="ts">
// Regenerating recovery codes is a two-factor action: password plus a live
// TOTP or unused recovery code. The new plaintext exists only in this dialog
// and is cleared as soon as it closes.

import { nextTick, ref, watch } from 'vue'
import { ApiError } from '../../../api'
import { regenerateRecoveryCodes } from '../../../api/twoFactor'
import {
  UiAlert,
  UiButton,
  UiForm,
  UiFormItem,
  UiInput,
  UiInputPassword,
  UiModal,
  UiTag,
  toast,
} from '../../../components/ui'

const props = defineProps<{ visible: boolean }>()
const emit = defineEmits<{
  (e: 'update:visible', value: boolean): void
  (e: 'regenerated'): void
}>()

const form = ref({ password: '', code: '' })
const formRef = ref<InstanceType<typeof UiForm> | null>(null)
const busy = ref(false)
const error = ref('')
const codes = ref<string[]>([])
const rules = {
  password: [{ required: true, message: '请输入当前密码' }],
  code: [{ required: true, message: '请输入验证码或恢复码' }],
}

watch(
  () => props.visible,
  (visible) => {
    if (visible) {
      form.value = { password: '', code: '' }
      error.value = ''
      busy.value = false
      codes.value = []
      void nextTick(() => formRef.value?.clearValidate())
    }
  },
)

async function submit() {
  if (busy.value) return
  if (await formRef.value?.validate()) return
  busy.value = true
  error.value = ''
  try {
    const res = await regenerateRecoveryCodes(form.value.password, form.value.code)
    codes.value = res.recovery_codes
    form.value = { password: '', code: '' }
    toast.success('恢复码已重新生成')
    emit('regenerated')
  } catch (e) {
    error.value = messageOf(e)
  } finally {
    busy.value = false
  }
}

async function copyAll() {
  try {
    await navigator.clipboard.writeText(codes.value.join('\n'))
    toast.success('恢复码已复制')
  } catch {
    toast.error('复制失败，请手动选择文本')
  }
}

function close() {
  if (busy.value) return
  emit('update:visible', false)
}

function messageOf(e: unknown): string {
  if (e instanceof ApiError && e.status === 422) return '密码或验证码不正确'
  if (e instanceof ApiError && e.status === 409) return '两步验证尚未启用'
  if (e instanceof ApiError && e.status === 429) return '尝试过于频繁，请稍后再试'
  return e instanceof Error ? e.message : '重新生成失败'
}
</script>

<template>
  <UiModal
    :visible="visible"
    title="重新生成恢复码"
    :width="520"
    :mask-closable="false"
    :esc-to-close="false"
    :closable="!codes.length"
    :busy="busy"
    @cancel="close"
  >
    <template v-if="!codes.length">
      <p class="hint">
        需要验证密码，以及当前验证器验证码或一枚未使用的恢复码。
        生成后，现有恢复码会全部失效。
      </p>
      <UiAlert v-if="error" type="error">{{ error }}</UiAlert>
      <UiForm ref="formRef" :model="form" :rules="rules" layout="vertical" @submit.prevent>
        <UiFormItem field="password" label="当前密码" required>
          <UiInputPassword v-model="form.password" autocomplete="current-password" />
        </UiFormItem>
        <UiFormItem field="code" label="验证码或恢复码" required>
          <UiInput
            v-model="form.code"
            autocomplete="one-time-code"
            placeholder="6 位验证码或一枚恢复码"
          />
        </UiFormItem>
      </UiForm>
    </template>

    <template v-else>
      <UiAlert type="warning" title="恢复码只显示这一次">
        <p class="hint">旧恢复码已全部失效。请立即保存到离线位置，关闭后无法再次查看。</p>
        <div class="codes">
          <UiTag v-for="code in codes" :key="code" class="code-chip">{{ code }}</UiTag>
        </div>
      </UiAlert>
    </template>
    <template #footer>
      <div class="actions">
        <template v-if="!codes.length">
          <UiButton :disabled="busy" @click="close">取消</UiButton>
          <UiButton type="primary" :loading="busy" @click="submit">生成新恢复码</UiButton>
        </template>
        <template v-else>
          <UiButton @click="copyAll">复制全部</UiButton>
          <UiButton type="primary" @click="close">我已保存</UiButton>
        </template>
      </div>
    </template>
  </UiModal>
</template>

<style scoped>
.codes {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(140px, 1fr));
  gap: var(--sp-8);
  margin-top: var(--sp-8);
}

.code-chip {
  font-family: var(--font-mono);
}

.actions {
  display: flex;
  justify-content: flex-end;
  gap: var(--sp-8);
}
</style>

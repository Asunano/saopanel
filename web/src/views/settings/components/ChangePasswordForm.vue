<script setup lang="ts">
// The signed-in account's own password form. Used by the account-settings card
// and by the forced-change page, so both paths share one validation and one
// success message. The server keeps the current session and revokes the rest.
import { computed, reactive, ref } from 'vue'
import { ApiError } from '../../../api'
import {
  changeOwnPassword,
  type ChangeOwnPasswordResult,
} from '../../../api/password'
import {
  PASSWORD_POLICY_HINT,
  passwordPolicyError,
} from '../../../passwordPolicy'
import {
  UiAlert,
  UiButton,
  UiForm,
  UiFormItem,
  UiInputPassword,
  toast,
} from '../../../components/ui'

const props = withDefaults(
  defineProps<{
    username?: string
    forced?: boolean
  }>(),
  { username: '', forced: false },
)

const emit = defineEmits<{
  (e: 'changed', result: ChangeOwnPasswordResult): void
  (e: 'done'): void
  (e: 'cancel'): void
  (e: 'busy', value: boolean): void
}>()

const form = reactive({ current_password: '', new_password: '', confirm: '' })
const formRef = ref<InstanceType<typeof UiForm> | null>(null)
const busy = ref(false)
const error = ref('')
const success = ref<ChangeOwnPasswordResult | null>(null)
const rules = computed(() => ({
  current_password: [{ required: true, message: '请输入当前密码' }],
  new_password: [
    { required: true, message: '请输入新密码' },
    {
      validator: (_value: unknown, callback: (error?: string) => void) => {
        const next = form.new_password
        if (!next) return callback(undefined)
        if (next === form.current_password) return callback('新密码不能与当前密码相同')
        callback(passwordPolicyError(next, props.username) || undefined)
      },
    },
  ],
  confirm: [
    { required: true, message: '请再次输入新密码' },
    {
      validator: (_value: unknown, callback: (error?: string) => void) => {
        if (form.confirm && form.confirm !== form.new_password) return callback('两次输入的新密码不一致')
        callback(undefined)
      },
    },
  ],
}))

const successText = computed(() => {
  const result = success.value
  if (!result) return ''
  if (result.sessions_revoked > 0) {
    return `密码已修改。其他 ${result.sessions_revoked} 个设备上的登录已全部退出，当前设备保持登录。`
  }
  return '密码已修改。当前设备保持登录。'
})

async function submit() {
  if (busy.value || success.value) return
  if (await formRef.value?.validate()) return
  error.value = ''
  const current = form.current_password
  const next = form.new_password
  busy.value = true
  emit('busy', true)
  try {
    const result = await changeOwnPassword(current, next)
    success.value = result
    toast.success(successText.value)
    form.current_password = ''
    form.new_password = ''
    form.confirm = ''
    emit('changed', result)
  } catch (e) {
    error.value = messageOf(e)
  } finally {
    busy.value = false
    emit('busy', false)
  }
}

function messageOf(e: unknown): string {
  if (e instanceof ApiError) {
    if (e.code === 'invalid_current_password') return '当前密码不正确'
    if (e.code === 'invalid_args') return '请填写当前密码和新密码'
    if (e.code === 'password_policy') return `新密码不符合要求：${PASSWORD_POLICY_HINT}`
    if (e.code === 'password_unchanged') return '新密码不能与当前密码相同'
    if (e.code === 'password_change_required') return '请先修改密码后再继续'
    if (e.code === 'two_factor_setup_required') {
      return '当前会话受限，请先在“账户安全”中完成两步验证设置'
    }
    if (e.code === 'csrf_invalid') return '页面安全令牌已失效，请刷新后重试'
    if (e.status === 429) return '尝试过于频繁，请稍后再试'
  }
  return e instanceof Error ? e.message : '修改密码失败'
}
</script>

<template>
  <div class="change-password">
    <p v-if="success" class="hint" role="status">
      {{ successText }}
      <template v-if="forced">请使用新密码继续；其他设备需要重新登录。</template>
    </p>

    <template v-else>
      <p class="hint">
        敏感操作：需要当前密码再次确认。即使已启用两步验证，这里也不再要求验证码。
      </p>
      <UiAlert v-if="error" type="error">{{ error }}</UiAlert>
      <UiForm ref="formRef" :model="form" :rules="rules" layout="vertical" @submit="submit">
        <UiFormItem field="current_password" label="当前密码" required>
          <UiInputPassword
            v-model="form.current_password"
            autocomplete="current-password"
            placeholder="输入当前登录密码"
          />
        </UiFormItem>
        <UiFormItem field="new_password" label="新密码" required>
          <UiInputPassword
            v-model="form.new_password"
            autocomplete="new-password"
            :placeholder="PASSWORD_POLICY_HINT"
          />
        </UiFormItem>
        <UiFormItem field="confirm" label="确认新密码" required>
          <UiInputPassword
            v-model="form.confirm"
            autocomplete="new-password"
            placeholder="再次输入新密码"
          />
        </UiFormItem>
      </UiForm>
    </template>

    <div class="actions">
      <UiButton v-if="!forced && !success" :disabled="busy" @click="emit('cancel')">
        取消
      </UiButton>
      <UiButton v-if="!success" type="primary" :loading="busy" @click="submit">
        {{ forced ? '修改并继续' : '修改密码' }}
      </UiButton>
      <UiButton v-else type="primary" @click="emit('done')">完成</UiButton>
    </div>
  </div>
</template>

<style scoped>
.change-password {
  display: flex;
  flex-direction: column;
  gap: var(--sp-12);
}

.hint {
  margin: 0;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
  line-height: 1.6;
}

.actions {
  display: flex;
  justify-content: flex-end;
  gap: var(--sp-8);
}
</style>

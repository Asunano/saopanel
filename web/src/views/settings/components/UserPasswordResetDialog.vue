<script setup lang="ts">
// Administrator reset. The target user's old password is unknowable by design:
// the server has only a hash. The acting administrator re-authenticates with
// their own password, and every target session is revoked by the server.
import { computed, nextTick, reactive, ref, watch } from 'vue'
import { ApiError } from '../../../api'
import {
  resetUserPassword,
  type AdminPasswordResetResult,
  type AdminUser,
} from '../../../api/users'
import { PASSWORD_POLICY_HINT, passwordPolicyError } from '../../../passwordPolicy'
import {
  UiAlert,
  UiButton,
  UiForm,
  UiFormItem,
  UiInputPassword,
  UiModal,
  UiSwitch,
  toast,
} from '../../../components/ui'

const props = defineProps<{
  visible: boolean
  user: AdminUser | null
}>()

const emit = defineEmits<{
  (e: 'update:visible', value: boolean): void
  (e: 'done'): void
}>()

const form = reactive({
  current_password: '',
  password: '',
  confirm: '',
  force_change: true,
})
const formRef = ref<InstanceType<typeof UiForm> | null>(null)
const busy = ref(false)
const error = ref('')
const success = ref<AdminPasswordResetResult | null>(null)

const targetName = computed(() => props.user?.username ?? '')
const rules = computed(() => ({
  current_password: [{ required: true, message: '请输入你的当前密码以确认管理员身份' }],
  password: [
    { required: true, message: '请输入目标用户的新密码' },
    {
      validator: (_value: unknown, callback: (error?: string) => void) => {
        const value = form.password
        if (!value) return callback(undefined)
        callback(passwordPolicyError(value, targetName.value) || undefined)
      },
    },
  ],
  confirm: [
    { required: true, message: '请再次输入目标用户的新密码' },
    {
      validator: (_value: unknown, callback: (error?: string) => void) => {
        if (form.confirm && form.confirm !== form.password) return callback('两次输入的新密码不一致')
        callback(undefined)
      },
    },
  ],
}))
const successText = computed(() => {
  const result = success.value
  if (!result) return ''
  const revoked =
    result.sessions_revoked > 0
      ? `已撤销 ${result.sessions_revoked} 个目标用户会话。`
      : '目标用户当前没有其他活跃会话。'
  const forced = result.force_change
    ? '用户下次登录后必须先修改密码。'
    : '新密码已立即生效，未强制用户改密。'
  return `旧密码已失效，${revoked}${forced}`
})

watch(
  () => [props.visible, props.user?.id] as const,
  ([visible]) => {
    if (!visible) return
    form.current_password = ''
    form.password = ''
    form.confirm = ''
    form.force_change = true
    busy.value = false
    error.value = ''
    success.value = null
    void nextTick(() => formRef.value?.clearValidate())
  },
)

async function submit() {
  const target = props.user
  if (!target || busy.value || success.value) return
  if (await formRef.value?.validate()) return
  error.value = ''
  busy.value = true
  try {
    const result = await resetUserPassword(target.id, {
      current_password: form.current_password,
      password: form.password,
      force_change: form.force_change,
    })
    success.value = result
    toast.success(
      result.sessions_revoked > 0
        ? `密码已重置，已撤销 ${result.sessions_revoked} 个登录会话`
        : '密码已重置',
    )
    form.current_password = ''
    form.password = ''
    form.confirm = ''
    emit('done')
  } catch (e) {
    error.value = messageOf(e)
  } finally {
    busy.value = false
  }
}

function close() {
  if (busy.value) return
  emit('update:visible', false)
}

function messageOf(e: unknown): string {
  if (e instanceof ApiError) {
    if (e.code === 'invalid_current_password') {
      return '你的当前密码不正确，无法确认管理员身份'
    }
    if (e.code === 'invalid_args') return '请填写你的当前密码和目标用户的新密码'
    if (e.code === 'password_policy') return `新密码不符合要求：${PASSWORD_POLICY_HINT}`
    if (e.code === 'user_not_found') return '该用户不存在或已被删除'
    if (e.code === 'admin_required') return '当前账号没有管理员权限'
    if (e.code === 'session_required') return '该操作需要登录会话，API 密钥不能执行'
    if (e.code === 'two_factor_setup_required') {
      return '当前会话受限，请先完成两步验证设置'
    }
    if (e.code === 'password_change_required') return '请先修改自己的密码后再继续'
    if (e.code === 'csrf_invalid') return '页面安全令牌已失效，请刷新后重试'
    if (e.status === 429) return '尝试过于频繁，请稍后再试'
  }
  return e instanceof Error ? e.message : '重置密码失败'
}
</script>

<template>
  <UiModal
    :visible="visible"
    :title="`重置密码：${targetName}`"
    :width="520"
    :mask-closable="false"
    :busy="busy"
    @cancel="close"
  >
    <p v-if="success" class="hint" role="status">{{ successText }}</p>

    <template v-else>
      <p class="hint">
        管理员无法查看或找回 {{ targetName || '目标用户' }} 的旧密码：服务器只保存密码哈希。
        保存后旧密码立即失效，该用户的全部登录会话会下线。
      </p>
      <p class="hint">
        需要输入你自己的当前密码确认管理员身份；不会要求目标用户的旧密码，也不需要验证码。
      </p>
      <UiAlert v-if="error" type="error">{{ error }}</UiAlert>
      <UiForm ref="formRef" :model="form" :rules="rules" layout="vertical" @submit="submit">
        <UiFormItem field="current_password" label="你的当前密码" required>
          <UiInputPassword
            v-model="form.current_password"
            autocomplete="current-password"
            placeholder="管理员再次确认"
          />
        </UiFormItem>
        <UiFormItem field="password" label="目标用户的新密码" required>
          <UiInputPassword
            v-model="form.password"
            autocomplete="new-password"
            :placeholder="PASSWORD_POLICY_HINT"
          />
        </UiFormItem>
        <UiFormItem field="confirm" label="确认新密码" required>
          <UiInputPassword
            v-model="form.confirm"
            autocomplete="new-password"
            placeholder="再次输入目标用户的新密码"
          />
        </UiFormItem>
        <div class="switch-row">
          <UiSwitch v-model="form.force_change" aria-label="要求用户下次登录后立即修改密码" />
          <div class="switch-copy">
            <strong>要求用户下次登录后立即修改密码</strong>
            <p class="hint">默认开启；关闭后新密码立即生效，用户不会被强制改密。</p>
          </div>
        </div>
      </UiForm>
    </template>

    <template #footer>
      <div class="modal-actions">
        <UiButton :disabled="busy" @click="close">{{ success ? '完成' : '取消' }}</UiButton>
        <UiButton v-if="!success" type="primary" :loading="busy" @click="submit">
          重置密码
        </UiButton>
      </div>
    </template>
  </UiModal>
</template>

<style scoped>
.hint {
  margin: 0 0 var(--sp-12);
  color: var(--color-text-3);
  font-size: var(--fs-hint);
  line-height: 1.6;
}

.switch-row {
  display: flex;
  align-items: flex-start;
  gap: var(--sp-8);
  padding: var(--sp-8) 0;
}

.switch-copy {
  display: flex;
  min-width: 0;
  flex-direction: column;
  gap: var(--sp-4);
}

.switch-copy .hint {
  margin: 0;
}

.modal-actions {
  display: flex;
  justify-content: flex-end;
  gap: var(--sp-8);
}
</style>

<script setup lang="ts">
// One-time reset token. The token exists only in this dialog: the list never
// carries it, there is no re-read endpoint, and closing the dialog drops it.
import { computed, nextTick, ref, watch } from 'vue'
import { ApiError } from '../../../api'
import {
  issuePasswordResetToken,
  type AdminUser,
  type PasswordResetTokenResult,
} from '../../../api/users'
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

const props = defineProps<{
  visible: boolean
  user: AdminUser | null
}>()

const emit = defineEmits<{
  (e: 'update:visible', value: boolean): void
}>()

const currentPassword = ref('')
const formRef = ref<InstanceType<typeof UiForm> | null>(null)
const busy = ref(false)
const error = ref('')
const issued = ref<PasswordResetTokenResult | null>(null)
const rules = {
  currentPassword: [
    {
      validator: (_value: unknown, callback: (error?: string) => void) =>
        callback(currentPassword.value.trim() ? undefined : '请输入你的当前密码以确认管理员身份'),
    },
  ],
}

const targetName = computed(() => props.user?.username ?? '')
const expiryText = computed(() => {
  if (!issued.value?.expires_at) return '未知'
  return new Date(issued.value.expires_at * 1000).toLocaleString('zh-CN', {
    hour12: false,
  })
})
const windowText = computed(() => {
  const seconds = issued.value?.expires_in ?? 0
  if (seconds <= 0) return ''
  return seconds >= 60 ? `${Math.round(seconds / 60)} 分钟` : `${seconds} 秒`
})

watch(
  () => [props.visible, props.user?.id] as const,
  ([visible]) => {
    if (!visible) return
    currentPassword.value = ''
    busy.value = false
    error.value = ''
    issued.value = null
    void nextTick(() => formRef.value?.clearValidate())
  },
)

async function submit() {
  const target = props.user
  if (!target || busy.value || issued.value) return
  if (await formRef.value?.validate()) return
  error.value = ''
  busy.value = true
  try {
    issued.value = await issuePasswordResetToken(target.id, currentPassword.value)
    currentPassword.value = ''
  } catch (e) {
    error.value = messageOf(e)
  } finally {
    busy.value = false
  }
}

async function copyToken() {
  const token = issued.value?.token
  if (!token) return
  try {
    await navigator.clipboard.writeText(token)
    toast.success('重置码已复制，请立即交给用户')
  } catch {
    toast.error('浏览器不允许访问剪贴板，请手动选择文本复制')
  }
}

function close() {
  if (busy.value) return
  // The token is intentionally dropped here: there is no way to show it again.
  issued.value = null
  emit('update:visible', false)
}

function messageOf(e: unknown): string {
  if (e instanceof ApiError) {
    if (e.code === 'invalid_current_password') {
      return '你的当前密码不正确，无法确认管理员身份'
    }
    if (e.code === 'invalid_args') return '请输入你的当前密码'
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
  return e instanceof Error ? e.message : '生成重置码失败'
}
</script>

<template>
  <UiModal
    :visible="visible"
    :title="`生成一次性重置码：${targetName}`"
    :width="560"
    :mask-closable="false"
    :esc-to-close="false"
    :closable="!issued"
    :busy="busy"
    @cancel="close"
  >
    <template v-if="!issued">
      <p class="hint">
        重置码用于用户在登录入口选择“忘记密码？”后自行设置新密码。
        生成后只显示这一次，关闭窗口后无法再次查看；该用户旧的重置码会立即失效。
        用户完成重置后，该账号的所有登录会话会下线。
      </p>
      <p class="hint">
        需要输入你自己的当前密码确认管理员身份；不会要求目标用户的旧密码，也不需要验证码。
      </p>
      <UiAlert v-if="error" type="error">{{ error }}</UiAlert>
      <UiForm ref="formRef" :model="{ currentPassword }" :rules="rules" layout="vertical" @submit="submit">
        <UiFormItem field="currentPassword" label="你的当前密码" required>
          <UiInputPassword
            v-model="currentPassword"
            autocomplete="current-password"
            placeholder="管理员再次确认"
          />
        </UiFormItem>
      </UiForm>
    </template>

    <template v-else>
      <UiAlert type="warning" title="一次性重置码只显示这一次">
        关闭此窗口后无法再次查看。请立即复制并交给用户；重新生成会让旧令牌失效。
      </UiAlert>
      <UiInput :model-value="issued.token" readonly class="token-input" aria-label="一次性重置码" />
      <p class="hint">
        有效期至 {{ expiryText }}<template v-if="windowText">（{{ windowText }}内有效）</template>。
        用户需在登录入口使用“忘记密码？”输入用户名、该重置码和新密码。
      </p>
      <p class="hint">列表不会显示重置码；此窗口关闭后只能重新生成。</p>
    </template>

    <template #footer>
      <div class="modal-actions">
        <template v-if="!issued">
          <UiButton :disabled="busy" @click="close">取消</UiButton>
          <UiButton type="primary" :loading="busy" @click="submit">生成重置码</UiButton>
        </template>
        <template v-else>
          <UiButton @click="copyToken">复制重置码</UiButton>
          <UiButton type="primary" @click="close">我已保存</UiButton>
        </template>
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

.token-input {
  margin: var(--sp-12) 0;
  font-family: var(--font-mono);
}

.modal-actions {
  display: flex;
  justify-content: flex-end;
  gap: var(--sp-8);
}
</style>

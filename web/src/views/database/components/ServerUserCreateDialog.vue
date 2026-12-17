<script setup lang="ts">
// Account creation for one server-first database. Unlike the legacy source
// dialog there is no approval nonce: a signed-in administrator is the gate. The
// password is stored encrypted after the agent accepts the account, so the
// account row can reveal it again (P9-2 §3.1.3).
import { computed, ref, watch } from 'vue'
import {
  UiAlert,
  UiButton,
  UiInput,
  UiInputPassword,
  UiModal,
  reportError,
  toast,
} from '../../../components/ui'
import {
  createServerUser,
  type DatabaseServer,
} from '../../../api/database'
import { randomPassword } from './password'
import MaskedSecret from './MaskedSecret.vue'

const props = defineProps<{ visible: boolean; server: DatabaseServer }>()
const emit = defineEmits<{
  (e: 'update:visible', value: boolean): void
  (e: 'created'): void
}>()

const MYSQL_USER = /^[A-Za-z0-9._-]{1,32}$/
const MYSQL_HOST = /^[A-Za-z0-9._%:-]{1,255}$/
const PG_ROLE = /^[A-Za-z_][A-Za-z0-9_]{0,62}$/

const user = ref('')
const host = ref('%')
const password = ref('')
const busy = ref(false)
const created = ref<{ user: string; host: string; password: string } | null>(null)

const isPg = computed(() => props.server.engine === 'postgres')
const valid = computed(() => {
  const name = user.value.trim()
  const accountHost = isPg.value ? '' : host.value.trim()
  const userOk = isPg.value ? PG_ROLE.test(name) : MYSQL_USER.test(name)
  const hostOk = isPg.value || MYSQL_HOST.test(accountHost)
  return userOk && hostOk && password.value.length >= 8 && password.value.length <= 256
})

function reset() {
  user.value = ''
  host.value = isPg.value ? '' : '%'
  password.value = randomPassword()
  created.value = null
}

async function submit() {
  if (!valid.value || busy.value) return
  busy.value = true
  const secret = password.value
  try {
    const account = await createServerUser(props.server.id, {
      user: user.value.trim(),
      host: isPg.value ? '' : host.value.trim(),
      password: secret,
    })
    created.value = {
      user: account.name,
      host: account.host ?? '',
      password: secret,
    }
    toast.success(`已创建账号 ${account.name}${account.host ? `@${account.host}` : ''}`)
    emit('created')
  } catch (e) {
    reportError(e)
  } finally {
    busy.value = false
  }
}

function close() {
  if (busy.value) return
  emit('update:visible', false)
  created.value = null
}

watch(
  () => props.visible,
  (visible) => {
    if (visible) reset()
  },
)
</script>

<template>
  <UiModal :visible="visible" title="创建账号" :width="560" :footer="false" :busy="busy" @cancel="close">
    <template v-if="created">
      <UiAlert type="success">
        账号 {{ created.user }}<span v-if="created.host">@{{ created.host }}</span>
        已创建。密码已加密保存在面板，之后可在账号列表反复点击显示。
      </UiAlert>
      <MaskedSecret :value="created.password" />
      <p class="hint">下一步去「授权」为该账号选择数据库和权限。</p>
    </template>

    <template v-else>
      <div class="field">
        <label>用户名</label>
        <UiInput v-model="user" placeholder="app_user" autocomplete="off" />
        <span class="hint">
          {{ isPg
            ? '角色名只能含字母、数字、下划线，且不能以数字开头。'
            : '账号名只能含字母、数字与 . _ -，最长 32 位。' }}
        </span>
      </div>
      <div v-if="!isPg" class="field">
        <label>主机</label>
        <UiInput v-model="host" placeholder="%" autocomplete="off" />
        <span class="hint">
          <code>%</code> = 任意来源；<code>localhost</code> = 本机 socket 与 127.0.0.1。
        </span>
      </div>
      <p v-else class="hint">PostgreSQL 按角色名识别，没有 MySQL 那种 host 白名单。</p>
      <div class="field">
        <label>密码</label>
        <div class="row">
          <UiInputPassword v-model="password" autocomplete="new-password" />
          <UiButton size="small" @click="password = randomPassword()">随机生成</UiButton>
        </div>
        <span class="hint">8..256 字节；创建成功后密码加密保存在面板，可反复显示。</span>
      </div>
      <UiAlert type="info">
        创建会直接提交给数据库服务器，不经过 AI 审批。账号创建后不会自动授权。
      </UiAlert>
    </template>

    <div class="actions">
      <template v-if="created">
        <UiButton type="primary" @click="close">完成</UiButton>
      </template>
      <template v-else>
        <UiButton :disabled="busy" @click="close">取消</UiButton>
        <UiButton type="primary" :loading="busy" :disabled="!valid" @click="submit">
          创建账号
        </UiButton>
      </template>
    </div>
  </UiModal>
</template>

<style scoped>
.field {
  display: flex;
  flex-direction: column;
  gap: var(--sp-4);
  margin-top: var(--sp-12);
}

.field label {
  color: var(--color-text-2);
  font-size: var(--fs-hint);
}

.row,
.actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
}

.actions {
  justify-content: flex-end;
  margin-top: var(--sp-16);
}

</style>

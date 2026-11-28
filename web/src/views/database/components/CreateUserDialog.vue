<script setup lang="ts">
// Creating an account is a three-part job: the account, a password nobody has
// to invent, and the grants that make it useful. They are one dialog because an
// account that cannot reach its database is a half-finished task the operator
// would otherwise have to remember to finish on another card.
import { computed, ref, watch } from 'vue'
import {
  UiAlert,
  UiButton,
  UiInput,
  UiInputPassword,
  UiModal,
  UiSelect,
  UiSwitch,
  toast,
  reportError,
} from '../../../components/ui'
import {
  applyDatabaseGrant,
  approveDatabaseGrant,
  approveDatabaseUserCreate,
  createDatabaseUser,
  listDatabaseCatalog,
  type DatabaseAccount,
  type DatabaseSource,
} from '../../../api/database'
import { randomPassword } from './password'

const props = defineProps<{
  visible: boolean
  source: DatabaseSource
  /** A database the page just created: preselect it for the grant step. */
  focusDatabase?: string
}>()
const emit = defineEmits<{
  (e: 'update:visible', value: boolean): void
  (e: 'created', account: DatabaseAccount): void
}>()

// The server's allowlists, mirrored: "全部" cannot be sent as ALL PRIVILEGES
// because the allowlist has no such entry, so it is expanded per engine.
const MYSQL_ALL = [
  'SELECT', 'INSERT', 'UPDATE', 'DELETE', 'CREATE', 'DROP', 'ALTER', 'INDEX',
  'REFERENCES', 'CREATE TEMPORARY TABLES', 'LOCK TABLES', 'EXECUTE', 'CREATE VIEW',
  'SHOW VIEW', 'CREATE ROUTINE', 'ALTER ROUTINE', 'EVENT', 'TRIGGER',
]
const PG_ALL = ['SELECT', 'INSERT', 'UPDATE', 'DELETE', 'TRUNCATE', 'REFERENCES', 'TRIGGER']
const PRESETS = [
  { key: 'read', label: '只读', privileges: ['SELECT'] },
  { key: 'write', label: '读写', privileges: ['SELECT', 'INSERT', 'UPDATE', 'DELETE'] },
  { key: 'all', label: '全部', privileges: [] },
]
const MYSQL_USER = /^[A-Za-z0-9._-]{1,32}$/
const MYSQL_HOST = /^[A-Za-z0-9._%:-]{1,255}$/
const PG_ROLE = /^[A-Za-z_][A-Za-z0-9_]{0,62}$/

const user = ref('')
const host = ref('%')
const password = ref('')
const preset = ref('write')
const grantEnabled = ref(true)
const databases = ref<string[]>([])
const targets = ref<string[]>([])
const loadingCatalog = ref(false)
const busy = ref(false)
const created = ref<{ account: DatabaseAccount; password: string; failed: string[] } | null>(null)

const isPg = computed(() => props.source.engine === 'postgres')
const userValid = computed(() => (isPg.value ? PG_ROLE : MYSQL_USER).test(user.value.trim()))
const hostValid = computed(() => isPg.value || MYSQL_HOST.test(host.value.trim()))
const passwordValid = computed(() => password.value.length >= 8 && password.value.length <= 256)
const privileges = computed(() => {
  if (!grantEnabled.value) return []
  if (preset.value === 'all') return isPg.value ? PG_ALL : MYSQL_ALL
  return PRESETS.find((p) => p.key === preset.value)?.privileges ?? []
})
// PostgreSQL grants live inside the connected database, so the only target a
// session can offer is this database's public schema; MySQL can reach any.
const scopes = computed(() => {
  if (!grantEnabled.value) return []
  if (isPg.value) return props.source.database ? ['public.*'] : []
  return targets.value.map((db) => `${db}.*`)
})
const canSubmit = computed(
  () => userValid.value && hostValid.value && passwordValid.value && !busy.value,
)
const dbOptions = computed(() => databases.value.map((name) => ({ label: name, value: name })))

function reset() {
  user.value = ''
  host.value = isPg.value ? '' : '%'
  password.value = ''
  preset.value = 'write'
  grantEnabled.value = true
  databases.value = []
  targets.value = []
  created.value = null
}

async function loadCatalog() {
  if (isPg.value) return
  loadingCatalog.value = true
  try {
    const list = await listDatabaseCatalog(props.source.id)
    databases.value = list.databases.map((d) => d.name)
    const preferred = props.focusDatabase || props.source.database || ''
    targets.value = databases.value.includes(preferred) ? [preferred] : []
  } catch (e) {
    // No list is not a dead end: the account is still worth creating, and the
    // grants can be added from the account row afterwards.
    reportError(e, '读取数据库列表失败，可先建账号，稍后再授权')
  } finally {
    loadingCatalog.value = false
  }
}

/** The grants in the order the contract wants: approval first, then apply. */
async function applyGrants(account: DatabaseAccount): Promise<string[]> {
  const failed: string[] = []
  for (const scope of scopes.value) {
    const input = {
      user: account.user,
      host: account.host,
      scope,
      privileges: privileges.value,
      confirm: account.user,
    }
    try {
      const nonce = await approveDatabaseGrant(props.source.id, input, false)
      await applyDatabaseGrant(props.source.id, input, nonce, false)
    } catch (e) {
      failed.push(scope)
      reportError(e, `授权 ${scope} 失败`)
    }
  }
  return failed
}

async function submit() {
  if (!canSubmit.value) return
  busy.value = true
  const name = user.value.trim()
  const accountHost = isPg.value ? '' : host.value.trim()
  try {
    const nonce = await approveDatabaseUserCreate(props.source.id, {
      user: name,
      host: accountHost,
      password: password.value,
      confirm: name,
    })
    const account = await createDatabaseUser(
      props.source.id,
      { user: name, host: accountHost, password: password.value },
      nonce,
    )
    const failed = await applyGrants(account)
    created.value = { account, password: password.value, failed }
    const granted = scopes.value.length - failed.length
    toast.success(
      `已创建 ${account.user}${account.host ? `@${account.host}` : ''}${granted > 0 ? `，已授权 ${granted} 个库` : ''}`,
    )
    emit('created', account)
  } catch (e) {
    reportError(e)
  } finally {
    busy.value = false
  }
}

async function copyPassword() {
  const value = created.value?.password
  if (!value) return
  try {
    await navigator.clipboard.writeText(value)
    toast.success('密码已复制')
  } catch {
    toast.error('浏览器不允许写剪贴板，请手动选中复制')
  }
}

function close() {
  if (busy.value) return
  emit('update:visible', false)
}

watch(
  () => props.visible,
  (visible) => {
    if (!visible) return
    reset()
    loadCatalog()
  },
)
</script>

<template>
  <UiModal :visible="visible" title="创建账号" :width="560" :footer="false" @cancel="close">
    <template v-if="created">
      <UiAlert type="success">
        账号 {{ created.account.user }}<span v-if="created.account.host">@{{ created.account.host }}</span>
        已创建。密码只在这一次显示，关掉对话框就取不回来了。
      </UiAlert>
      <div class="secret">
        <code>{{ created.password }}</code>
        <UiButton size="small" @click="copyPassword">复制</UiButton>
      </div>
      <p v-if="created.failed.length" class="hint warn">
        这些库授权失败：{{ created.failed.join('、') }}。账号本身可用，可稍后在列表里单独授权。
      </p>
      <p v-else-if="!scopes.length" class="hint">没有授权：这个账号现在连不上任何库。</p>
      <div class="actions">
        <UiButton type="primary" @click="close">完成</UiButton>
      </div>
    </template>

    <template v-else>
      <div class="field">
        <label>用户名</label>
        <UiInput v-model="user" placeholder="app_reader" autocomplete="off" />
        <span v-if="!userValid" class="hint warn">
          {{ isPg ? '角色名只能含字母、数字、下划线，且不能以数字开头。' : '账号名只能含字母、数字与 . _ -，最长 32 位。' }}
        </span>
      </div>

      <div v-if="!isPg" class="field">
        <label>主机</label>
        <UiInput v-model="host" placeholder="%" autocomplete="off" />
        <span class="hint">
          <code>%</code> = 任意来源（应用在别的机器上时用它）；
          <code>localhost</code> = 只允许本机 socket 与 127.0.0.1；
          <code>127.0.0.1</code> = 只允许本机 TCP。
        </span>
      </div>
      <p v-else class="hint">PostgreSQL 按角色名识别，没有 MySQL 那种 host 白名单。</p>

      <div class="field">
        <label>密码</label>
        <div class="row">
          <UiInputPassword v-model="password" autocomplete="new-password" />
          <UiButton size="small" @click="password = randomPassword()">随机生成</UiButton>
        </div>
        <span class="hint" :class="{ warn: password.length > 0 && !passwordValid }">
          8..256 字节；「随机生成」给 20 位，含大小写、数字和符号。
        </span>
      </div>

      <div class="field">
        <label class="row">
          同时授权
          <UiSwitch v-model="grantEnabled" size="small" />
        </label>
      </div>

      <template v-if="grantEnabled">
        <div v-if="!isPg" class="field">
          <label>授权的库</label>
          <UiSelect
            v-model="targets"
            multiple
            :options="dbOptions"
            :loading="loadingCatalog"
            placeholder="选择数据库（可多选）"
          />
          <span class="hint">每选一个库，就对这个库执行一次授权（审批 + 执行）。</span>
        </div>
        <div v-else class="field">
          <label>授权范围</label>
          <span class="hint">
            PostgreSQL 的授权只在本连接库里生效，因此这里授的是 {{ source.database || '当前库' }} 的
            <code>public.*</code>。
          </span>
        </div>

        <div class="field">
          <label>权限预设</label>
          <div class="row">
            <UiButton
              v-for="p in PRESETS"
              :key="p.key"
              size="small"
              :type="preset === p.key ? 'primary' : 'secondary'"
              @click="preset = p.key"
            >{{ p.label }}</UiButton>
          </div>
          <span class="hint">{{ privileges.join(', ') }}</span>
        </div>
      </template>

      <div class="actions">
        <UiButton :disabled="busy" @click="close">取消</UiButton>
        <UiButton type="primary" :loading="busy" :disabled="!canSubmit" @click="submit">
          审批并创建
        </UiButton>
      </div>
    </template>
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
.actions,
.secret {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
}

.actions {
  justify-content: flex-end;
  margin-top: var(--sp-16);
}

.secret {
  margin-top: var(--sp-12);
  padding: var(--sp-8) var(--sp-12);
  border: 1px solid var(--color-border-1);
  border-radius: var(--sp-4);
}

.secret code {
  flex: 1;
  min-width: 0;
  overflow-wrap: anywhere;
  font-size: var(--fs-body);
}

.hint {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.warn {
  color: var(--color-danger-6);
}
</style>

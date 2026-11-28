<script setup lang="ts">
// Registering a read-only database: the structured form is the default, because
// a dsn is a string with three kinds of punctuation and everyone gets one wrong.
// The fields compose the same string the advanced box accepts.
import { computed, reactive, ref, watch } from 'vue'
import {
  UiAlert,
  UiButton,
  UiForm,
  UiFormItem,
  UiInput,
  UiInputPassword,
  UiModal,
  UiSelect,
  UiSwitch,
  reportError,
  toast,
} from '../../../components/ui'
import {
  composeRemoteDSN,
  databaseHint,
  registerDatabase,
  testConnection,
  type DatabaseSource,
  type ProbeResult,
} from '../../../api/database'

const props = defineProps<{
  visible: boolean
  sqliteEnabled: boolean
  allowDirs: string[]
}>()
const emit = defineEmits<{
  (e: 'update:visible', value: boolean): void
  (e: 'created', source: DatabaseSource): void
}>()

const idPattern = /^[a-z0-9][a-z0-9_-]{0,63}$/
const form = reactive({
  id: '',
  display_name: '',
  engine: props.sqliteEnabled ? 'sqlite' : 'mysql',
  sqlite_path: '',
  host: '127.0.0.1',
  port: '3306',
  database: '',
  user: '',
  password: '',
  dsn: '',
})
const advanced = ref(false)
const busy = ref(false)
const probe = ref<ProbeResult | null>(null)
const probing = ref(false)

const engineOptions = computed(() => [
  {
    label: props.sqliteEnabled ? 'SQLite' : 'SQLite（未启用）',
    value: 'sqlite',
    disabled: !props.sqliteEnabled,
  },
  { label: 'MySQL / MariaDB', value: 'mysql' },
  { label: 'PostgreSQL', value: 'postgres' },
])
const dirs = computed(() => props.allowDirs.join('、') || '（未配置）')
const isSQLite = computed(() => form.engine === 'sqlite')
const isPostgres = computed(() => form.engine === 'postgres')
const dsnExample = computed(() =>
  isPostgres.value
    ? 'postgres://user:password@127.0.0.1:5432/dbname'
    : 'mysql://user:password@127.0.0.1:3306/dbname',
)
const idValid = computed(() => idPattern.test(form.id.trim()))
const portValid = computed(() => {
  const port = form.port.trim()
  if (!port) return true
  return /^\d{1,5}$/.test(port) && Number(port) > 0 && Number(port) <= 65535
})

// The port follows the engine until the operator overrides it.
watch(
  () => form.engine,
  (engine, previous) => {
    if (engine === previous) return
    if (engine === 'postgres' && form.port === '3306') form.port = '5432'
    if (engine === 'mysql' && form.port === '5432') form.port = '3306'
  },
)
watch(
  () => props.visible,
  (visible) => {
    if (!visible) {
      resetForm()
      return
    }
    if (form.engine === 'sqlite' && !props.sqliteEnabled) form.engine = 'mysql'
  },
)
// A status from a previous value is worse than no status.
watch(
  () => [form.engine, form.host, form.port, form.database, form.user, form.password, form.dsn, advanced.value],
  () => {
    probe.value = null
  },
)

/** The dsn the server will receive: the advanced box wins when it has content. */
const dsn = computed(() => {
  if (advanced.value && form.dsn.trim()) return form.dsn.trim()
  return composeRemoteDSN({ engine: form.engine, host: form.host, port: form.port, user: form.user, password: form.password, database: form.database })
})

const canSubmit = computed(() => {
  if (!idValid.value) return false
  if (isSQLite.value) return props.sqliteEnabled && Boolean(form.sqlite_path.trim())
  if (advanced.value && form.dsn.trim()) return true
  return Boolean(form.host.trim() && form.database.trim() && form.user.trim() && portValid.value)
})

const passwordClasses = [/[A-Z]/, /[a-z]/, /[0-9]/, /[^A-Za-z0-9]/]

/** A password the operator does not have to invent: 20 chars, all classes. */
function randomPassword() {
  const alphabet = 'ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz23456789!@#$%^&*-_=+'
  const limit = 256 - (256 % alphabet.length)
  const bytes = new Uint8Array(20)
  let password = ''
  // Guarantee one character from each class: a generated password that fails
  // the target server's policy is worse than no button.
  while (password.length < 20 || passwordClasses.some((re) => !re.test(password))) {
    password = ''
    crypto.getRandomValues(bytes)
    for (const byte of bytes) {
      if (byte < limit && password.length < 20) password += alphabet[byte % alphabet.length]
    }
  }
  form.password = password
}

function resetForm() {
  Object.assign(form, {
    id: '', display_name: '', engine: props.sqliteEnabled ? 'sqlite' : 'mysql', sqlite_path: '',
    host: '127.0.0.1', port: '3306', database: '', user: '', password: '', dsn: '',
  })
  advanced.value = false
  probe.value = null
}

async function runProbe() {
  if (isSQLite.value || probing.value || busy.value) return
  if (!advanced.value && !portValid.value) return toast.error('端口需为 1-65535')
  const value = dsn.value
  if (!value) {
    toast.error(advanced.value ? '先填写 DSN' : '先填写主机与库名')
    return
  }
  probing.value = true
  probe.value = null
  try {
    const result = await testConnection({ engine: form.engine, dsn: value })
    // The fields may have changed, or the dialog may have closed, while the
    // request was in flight; an answer about a different dsn is not an answer.
    if (props.visible && dsn.value === value) probe.value = result
  } catch (e) {
    if (props.visible) reportError(e)
  } finally {
    probing.value = false
  }
}

async function submit() {
  if (!canSubmit.value || busy.value || probing.value) return
  busy.value = true
  try {
    const src = await registerDatabase({
      id: form.id.trim(),
      engine: form.engine,
      display_name: form.display_name.trim() || form.id.trim(),
      ...(isSQLite.value
        ? { sqlite_path: form.sqlite_path.trim() }
        : { dsn: dsn.value }),
    })
    toast.success(`已注册 ${src.id}`)
    emit('created', src)
    emit('update:visible', false)
  } catch (e) {
    // A known failure gets the sentence the operator can act on; unknown
    // errors keep reportError's code: message convention.
    const code = (e as { code?: string } | null)?.code
    const hint = databaseHint(code)
    if (hint) toast.error(`${code}: ${hint}`)
    else reportError(e)
  } finally {
    busy.value = false
  }
}

function close() {
  if (busy.value) return
  emit('update:visible', false)
}
</script>

<template>
  <UiModal
    :visible="visible"
    title="注册只读数据库"
    :width="600"
    :closable="!busy"
    :mask-closable="!busy"
    @cancel="close"
  >
    <UiAlert v-if="isSQLite && !sqliteEnabled" type="warning">
      SQLite 注册未启用。先在配置里设置
      <code>database.sqlite_allow_dirs</code>，再重启面板；MySQL/Postgres 不受此开关影响。
    </UiAlert>
    <UiAlert v-else-if="isSQLite" type="info">
      只读纳管：SQLite 以 <code>mode=ro</code> 打开；不会写入目标数据库。允许目录：{{ dirs }}
    </UiAlert>
    <UiAlert v-else type="info">
      DSN 只在本次请求中出现，服务端写入 0600 secret 文件；API、日志和审计不会回传密码。
      连接使用只读账号、只读 session/transaction 和 statement timeout。
      高级 DSN 需按标准 URL 转义特殊字符；上面的结构化表单会自动处理。
    </UiAlert>

    <UiForm :model="form" layout="vertical" @submit-success="submit">
      <UiFormItem
        label="数据库名"
        required
        :validate-status="idValid || !form.id.trim() ? undefined : 'error'"
        :help="idValid || !form.id.trim() ? '' : '只允许 a-z 0-9 _ -，以字母或数字开头'"
      >
        <UiInput
          v-model="form.id"
          placeholder="例如 app-db；只允许 a-z 0-9 _ -"
          @keyup.enter="submit"
        />
      </UiFormItem>
      <UiFormItem label="显示名">
        <UiInput v-model="form.display_name" placeholder="App DB" @keyup.enter="submit" />
      </UiFormItem>
      <UiFormItem label="引擎">
        <UiSelect v-model="form.engine" :options="engineOptions" />
      </UiFormItem>

      <UiFormItem v-if="isSQLite" label="SQLite 文件" required>
        <UiInput v-model="form.sqlite_path" placeholder="/srv/app/data.db" :disabled="!sqliteEnabled" />
      </UiFormItem>

      <template v-else>
        <div class="row">
          <UiFormItem label="主机" required>
            <UiInput v-model="form.host" placeholder="127.0.0.1 或 ::1" @keyup.enter="submit" />
          </UiFormItem>
          <UiFormItem
            label="端口"
            :validate-status="portValid ? undefined : 'error'"
            :help="portValid ? '' : '端口需为 1-65535'"
          >
            <UiInput
              v-model="form.port"
              :placeholder="isPostgres ? '5432' : '3306'"
              @keyup.enter="submit"
            />
          </UiFormItem>
          <UiFormItem label="库名" required>
            <UiInput v-model="form.database" placeholder="app" @keyup.enter="submit" />
          </UiFormItem>
        </div>
        <div class="row">
          <UiFormItem label="用户名" required>
            <UiInput
              v-model="form.user"
              placeholder="只读账号"
              autocomplete="off"
              @keyup.enter="submit"
            />
          </UiFormItem>
          <UiFormItem label="密码">
            <div class="password">
              <UiInputPassword
                v-model="form.password"
                autocomplete="new-password"
                @keyup.enter="submit"
              />
              <UiButton size="small" title="生成 20 位随机密码（含符号），请先保存" @click="randomPassword">
                随机
              </UiButton>
            </div>
          </UiFormItem>
        </div>

        <UiFormItem label="高级">
          <UiSwitch v-model="advanced" size="small" />
          <span class="hint">
            {{ advanced ? '只提交下面的 DSN；留空会退回上面的字段' : `直接填 DSN（${dsnExample}）` }}
          </span>
        </UiFormItem>
        <UiFormItem v-if="advanced" label="只读 DSN">
          <UiInput
            v-model="form.dsn"
            :placeholder="dsnExample"
            autocomplete="off"
            @keyup.enter="submit"
          />
        </UiFormItem>

        <div class="probe">
          <UiButton size="small" :loading="probing" :disabled="busy" @click="runProbe">测试连接</UiButton>
          <span v-if="probe" class="status" :class="probe.ok ? 'ok' : 'bad'">
            {{
              probe.ok
                ? `连接正常${probe.version ? `（${probe.version}）` : ''}`
                : `${probe.code}: ${databaseHint(probe.code) || probe.message}`
            }}
          </span>
          <span v-else class="hint">注册前可以先测一次；测不通不会保存任何东西。</span>
        </div>
      </template>
    </UiForm>

    <template #footer>
      <UiButton :disabled="busy" @click="close">取消</UiButton>
      <UiButton
        type="primary"
        :loading="busy"
        :disabled="!canSubmit || busy || probing"
        @click="submit"
      >
        注册
      </UiButton>
    </template>
  </UiModal>
</template>

<style scoped>
.row {
  display: flex;
  gap: var(--sp-8);
}

.row > * {
  flex: 1;
}

.password {
  display: flex;
  gap: var(--sp-4);
  align-items: center;
}

.password > *:first-child {
  flex: 1;
}

.hint {
  margin-left: var(--sp-4);
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.probe {
  display: flex;
  flex-wrap: wrap;
  gap: var(--sp-8);
  align-items: center;
  padding: var(--sp-4) 0;
}

.status {
  flex: 1;
  min-width: 0;
}

.status.ok {
  color: var(--color-success-6);
}

.status.bad {
  color: var(--color-danger-6);
}
</style>

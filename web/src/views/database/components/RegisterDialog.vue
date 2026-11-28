<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import {
  UiAlert,
  UiButton,
  UiForm,
  UiFormItem,
  UiInput,
  UiModal,
  UiSelect,
  reportError, toast,
} from '../../../components/ui'
import {
  DatabaseError,
  registerDatabase,
  type DatabaseSource,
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

const form = ref({
  id: '',
  display_name: '',
  engine: props.sqliteEnabled ? 'sqlite' : 'mysql',
  sqlite_path: '',
  dsn: '',
})
const busy = ref(false)

const engineOptions = computed(() => [
  {
    label: props.sqliteEnabled ? 'SQLite' : 'SQLite（未启用）',
    value: 'sqlite',
    disabled: !props.sqliteEnabled,
  },
  { label: 'MySQL', value: 'mysql' },
  { label: 'PostgreSQL', value: 'postgres' },
])
const dirs = computed(() => props.allowDirs.join('、') || '（未配置）')
const isSQLite = computed(() => form.value.engine === 'sqlite')
const dsnPlaceholder = computed(() =>
  form.value.engine === 'postgres'
    ? 'postgres://user:password@127.0.0.1:5432/dbname'
    : 'mysql://user:password@127.0.0.1:3306/dbname',
)

/**
 * checkDSN rejects the two things that are not a dsn at all: a bare word (a
 * password pasted into the wrong field) and a string without a database name.
 * The server still decides; this only saves the round trip and says what is
 * missing in the field where it is missing.
 */
function checkDSN(): boolean {
  const raw = form.value.dsn.trim()
  if (!raw || isSQLite.value) return true
  const problem = !raw.includes('@')
    ? '这不是 DSN：缺少 @ 后的主机地址'
    : !raw.slice(raw.indexOf('@')).includes('/')
      ? '这不是 DSN：@ 之后缺少 /库名'
      : ''
  if (problem) toast.error(`${problem}。例如 ${dsnPlaceholder.value}`)
  return !problem
}
const canSubmit = computed(() => {
  if (!form.value.id.trim()) return false
  if (isSQLite.value) return props.sqliteEnabled && Boolean(form.value.sqlite_path.trim())
  return Boolean(form.value.dsn.trim())
})

watch(
  () => props.visible,
  (visible) => {
    if (visible && form.value.engine === 'sqlite' && !props.sqliteEnabled) {
      form.value.engine = 'mysql'
    }
  },
)

async function submit() {
  if (!canSubmit.value) return
  if (!checkDSN()) return
  busy.value = true
  try {
    const src = await registerDatabase({
      id: form.value.id.trim(),
      engine: form.value.engine,
      display_name: form.value.display_name.trim(),
      ...(isSQLite.value
        ? { sqlite_path: form.value.sqlite_path.trim() }
        : { dsn: form.value.dsn.trim() }),
    })
    toast.success(`已注册 ${src.id}`)
    emit('created', src)
    emit('update:visible', false)
  } catch (e) {
    reportError(e)
  } finally {
    busy.value = false
  }
}

function close() {
  emit('update:visible', false)
}
</script>

<template>
  <UiModal
    :visible="visible"
    title="注册只读数据库"
    :width="560"
    :footer="false"
    @cancel="close"
  >
    <UiAlert v-if="isSQLite && !sqliteEnabled" type="warning">
      SQLite 注册未启用。先在配置里设置
      <code>database.sqlite_allow_dirs</code>，再重启面板；MySQL/Postgres 不受此开关影响。
    </UiAlert>
    <UiAlert v-else-if="isSQLite" type="info">
      只读纳管：SQLite 以 <code>mode=ro</code> 打开；不会写入目标数据库。
      允许目录：{{ dirs }}
    </UiAlert>
    <UiAlert v-else type="info">
      DSN 只在本次注册请求中出现，服务端写入 0600 secret 文件；API、日志和审计不会回传密码。
      连接会用只读账号、只读 session/transaction 和 statement timeout。<br />
      MySQL 支持 <code>mysql://用户:密码@主机:3306/库名</code>，PostgreSQL 支持
      <code>postgres://用户:密码@主机:5432/库名</code>。
    </UiAlert>

    <UiForm :model="form" layout="vertical" @submit-success="submit">
      <UiFormItem label="ID" required>
        <UiInput
          v-model="form.id"
          placeholder="例如 app-db；只允许 a-z 0-9 _ -"
        />
      </UiFormItem>
      <UiFormItem label="显示名">
        <UiInput v-model="form.display_name" placeholder="App DB" />
      </UiFormItem>
      <UiFormItem label="引擎">
        <UiSelect v-model="form.engine" :options="engineOptions" />
      </UiFormItem>
      <UiFormItem v-if="isSQLite" label="SQLite 文件" required>
        <UiInput
          v-model="form.sqlite_path"
          placeholder="/srv/app/data.db"
          :disabled="!sqliteEnabled"
        />
      </UiFormItem>
      <UiFormItem v-else label="只读 DSN" required>
        <UiInput
          v-model="form.dsn"
          :placeholder="dsnPlaceholder"
          autocomplete="off"
          @blur="checkDSN"
        />
      </UiFormItem>
      <div class="actions">
        <UiButton @click="close">取消</UiButton>
        <UiButton
          type="primary"
          :loading="busy"
          :disabled="!canSubmit"
          @click="submit"
        >
          注册
        </UiButton>
      </div>
    </UiForm>
  </UiModal>
</template>

<style scoped>
.actions {
  display: flex;
  justify-content: flex-end;
  gap: var(--sp-8);
}

code {
  font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
}
</style>

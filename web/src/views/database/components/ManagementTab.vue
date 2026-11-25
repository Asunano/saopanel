<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import {
  UiAlert,
  UiButton,
  UiCard,
  UiInput,
  UiInputPassword,
  UiTag,
  toast,
} from '../../../components/ui'
import {
  DatabaseError,
  databaseManagement,
  disableDatabaseManagement,
  enableDatabaseManagement,
  type DatabaseManagement,
  type DatabaseSource,
} from '../../../api/database'

const props = defineProps<{ source: DatabaseSource }>()
const emit = defineEmits<{ (e: 'updated', source: DatabaseSource): void }>()

const info = ref<DatabaseManagement | null>(null)
const adminDsn = ref('')
const confirm = ref('')
const loading = ref(true)
const busy = ref('')
const error = ref('')

const current = computed(() => info.value?.source ?? props.source)
const required = computed(() => info.value?.admin_credential_required ?? current.value.engine !== 'sqlite')
const canEnable = computed(
  () => confirm.value.trim() === current.value.id && (!required.value || Boolean(adminDsn.value.trim())),
)

async function load() {
  loading.value = true
  error.value = ''
  try {
    info.value = await databaseManagement(current.value.id)
  } catch (e) {
    error.value = e instanceof DatabaseError ? `${e.code}: ${e.message}` : String(e)
  } finally {
    loading.value = false
  }
}

async function enable() {
  if (!canEnable.value) return
  busy.value = 'enable'
  error.value = ''
  try {
    const src = await enableDatabaseManagement(current.value.id, adminDsn.value.trim(), confirm.value.trim())
    info.value = { ...(info.value ?? { supported: true }), source: src, admin_credential_required: required.value }
    adminDsn.value = ''
    toast.success('数据库管理已开启')
    emit('updated', src)
  } catch (e) {
    error.value = e instanceof DatabaseError ? `${e.code}: ${e.message}` : String(e)
  } finally {
    busy.value = ''
  }
}

async function disable() {
  busy.value = 'disable'
  error.value = ''
  try {
    const src = await disableDatabaseManagement(current.value.id)
    info.value = { ...(info.value ?? { supported: true }), source: src, admin_credential_required: required.value }
    toast.success('数据库管理已关闭')
    emit('updated', src)
  } catch (e) {
    error.value = e instanceof DatabaseError ? `${e.code}: ${e.message}` : String(e)
  } finally {
    busy.value = ''
  }
}

onMounted(load)
</script>

<template>
  <div class="management">
    <UiAlert v-if="error" type="error">{{ error }}</UiAlert>
    <UiAlert type="info">
      管理门只允许管理员显式开启；管理凭据是独立的 0600 secret，不会出现在 API、日志或审计中。
      用户、授权和建库/删库在“用户与库”tab；备份、恢复和导入在“备份”tab。
    </UiAlert>

    <UiCard :bordered="false" title="管理状态">
      <div class="row">
        <UiTag :color="current.management_enabled ? 'green' : 'gray'">
          {{ current.management_enabled ? '已开启' : '未开启' }}
        </UiTag>
        <UiTag v-if="required" :color="current.has_admin_secret ? 'green' : 'gray'">
          {{ current.has_admin_secret ? '管理凭据已保存' : '无管理凭据' }}
        </UiTag>
        <span v-if="current.management_enabled && current.managed_at && !current.managed_at.startsWith('0001-')" class="hint">
          开启于 {{ current.managed_at }}
        </span>
      </div>

      <div v-if="current.management_enabled" class="actions">
        <UiButton status="danger" :loading="busy === 'disable'" @click="disable">
          关闭管理
        </UiButton>
      </div>

      <template v-else>
        <UiAlert v-if="required" type="warning">
          管理 DSN 只在本表单提交一次；服务端写入 0600 secret。请使用具备所需数据库权限的管理账号。
        </UiAlert>
        <div v-if="required" class="field">
          <label>管理 DSN</label>
          <UiInputPassword
            v-model="adminDsn"
            placeholder="账号:密码@tcp(127.0.0.1:3306)/app 或 postgres://..."
            autocomplete="off"
          />
        </div>
        <div class="field">
          <label>确认数据库 ID</label>
          <UiInput v-model="confirm" :placeholder="current.id" autocomplete="off" />
        </div>
        <div class="actions">
          <UiButton
            type="primary"
            :disabled="!canEnable"
            :loading="busy === 'enable'"
            @click="enable"
          >
            开启管理
          </UiButton>
        </div>
      </template>
    </UiCard>
  </div>
</template>

<style scoped>
.management {
  display: flex;
  flex-direction: column;
  gap: var(--sp-12);
}

.row,
.actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
}

.actions {
  margin-top: var(--sp-12);
}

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

.hint {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}
</style>

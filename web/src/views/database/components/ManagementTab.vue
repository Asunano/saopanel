<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import {
  UiAlert,
  UiButton,
  UiCard,
  UiInput,
  UiInputPassword,
  UiSwitch,
  UiTag,
  reportError,
  toast,
} from '../../../components/ui'
import { listApps } from '../../../api/appstore'
import {
  databaseManagement,
  disableDatabaseManagement,
  enableDatabaseManagement,
  enableManagementAuto,
  remoteDSNHost,
  type DatabaseManagement,
  type DatabaseSource,
} from '../../../api/database'
import CatalogPanel from './CatalogPanel.vue'

const props = defineProps<{ source: DatabaseSource }>()
const emit = defineEmits<{
  (e: 'updated', source: DatabaseSource): void
  (e: 'grant', database: string): void
}>()

// A dsn that points at this machine is the one case where the panel can find
// the admin account itself: the engine's unix socket or its loopback account.
const LOOPBACK = new Set(['127.0.0.1', '::1', 'localhost'])
const ENGINE_TITLE: Record<string, string> = {
  mysql: 'MariaDB / MySQL',
  postgres: 'PostgreSQL',
}

const info = ref<DatabaseManagement | null>(null)
const adminDsn = ref('')
const confirm = ref('')
const loading = ref(true)
const busy = ref('')
const advanced = ref(false)
const localApp = ref('')
const checked = ref(false)

const current = computed(() => info.value?.source ?? props.source)
const supported = computed(() => current.value.engine !== 'sqlite')
const required = computed(() => info.value?.admin_credential_required ?? supported.value)
const onThisHost = computed(() => {
  const host = remoteDSNHost(current.value.dsn_redacted).toLowerCase()
  return supported.value && LOOPBACK.has(host)
})
// The manual form is the fallback, not the default: it is shown when the
// server is remote (there is nothing local to pick) or when asked for.
const showManual = computed(() => !onThisHost.value || advanced.value)
const canEnable = computed(
  () => confirm.value.trim() === current.value.id && (!required.value || Boolean(adminDsn.value.trim())),
)
const engineTitle = computed(() => ENGINE_TITLE[current.value.engine] ?? current.value.engine)

async function load() {
  loading.value = true
  try {
    info.value = await databaseManagement(current.value.id)
  } catch (e) {
    reportError(e)
  } finally {
    loading.value = false
  }
}

/** What the auto path will find, so the button is not a blind click. */
async function loadLocalApp() {
  // The list is only needed to describe the one-click path.
  if (!supported.value || current.value.management_enabled) return
  try {
    const caps = current.value.engine === 'postgres' ? ['postgres', 'postgresql'] : ['mysql', 'mariadb']
    const apps = await listApps()
    const app = apps.find(
      (a) => a.state !== 'not_installed' && a.capabilities.some((c) => caps.includes(c)),
    )
    localApp.value = app ? `${app.name} ${app.installed_version ?? app.version}`.trim() : ''
  } catch {
    localApp.value = ''
  } finally {
    checked.value = true
  }
}

function applied(src: DatabaseSource, credential: boolean) {
  info.value = { source: src, supported: supported.value, admin_credential_required: credential }
  emit('updated', src)
}

async function enableAuto() {
  busy.value = 'auto'
  try {
    const src = await enableManagementAuto(current.value.id, current.value.id)
    applied(src, false)
    toast.success(`已用本机的 ${engineTitle.value} 开启管理`)
  } catch (e) {
    reportError(e)
  } finally {
    busy.value = ''
  }
}

async function enable() {
  if (!canEnable.value) return
  busy.value = 'enable'
  try {
    const src = await enableDatabaseManagement(current.value.id, adminDsn.value.trim(), confirm.value.trim())
    applied(src, required.value)
    adminDsn.value = ''
    toast.success('数据库管理已开启')
  } catch (e) {
    reportError(e)
  } finally {
    busy.value = ''
  }
}

async function disable() {
  busy.value = 'disable'
  try {
    const src = await disableDatabaseManagement(current.value.id)
    applied(src, required.value)
    // The one-click hint is only rendered now; fill it if it was skipped.
    if (!checked.value) loadLocalApp()
    toast.success('数据库管理已关闭')
  } catch (e) {
    reportError(e)
  } finally {
    busy.value = ''
  }
}

onMounted(() => {
  load()
  loadLocalApp()
})
</script>

<template>
  <div class="management">
    <UiAlert type="info">
      管理是显式开关：管理凭据存成独立的 0600 secret，不会出现在 API、日志或审计里。
      开启后能建库、删库、建账号、改密、授权、删账号，每次写入都要审批一次。
    </UiAlert>

    <UiCard :bordered="false" title="管理状态">
      <div class="row">
        <UiTag :color="current.management_enabled ? 'green' : 'gray'">
          {{ current.management_enabled ? '已开启' : '未开启' }}
        </UiTag>
        <UiTag v-if="required" :color="current.has_admin_secret ? 'green' : 'gray'">
          {{ current.has_admin_secret ? '管理凭据已保存' : '无管理凭据' }}
        </UiTag>
        <span
          v-if="current.management_enabled && current.managed_at && !current.managed_at.startsWith('0001-')"
          class="hint"
        >
          开启于 {{ current.managed_at }}
        </span>
      </div>

      <div v-if="current.management_enabled" class="actions">
        <UiButton status="danger" :loading="busy === 'disable'" @click="disable">关闭管理</UiButton>
      </div>

      <template v-else>
        <div v-if="onThisHost" class="auto">
          <UiButton type="primary" :loading="busy === 'auto'" :disabled="loading" @click="enableAuto">
            使用本机已安装的 {{ engineTitle }}
          </UiButton>
          <span class="hint">
            {{
              localApp
                ? `检测到 ${localApp}，用它自带的 socket / 127.0.0.1 账号开启管理，不需要填 DSN。`
                : checked
                  ? '本机应用里没检测到它，按钮仍会尝试连接本机数据库；连不上就展开高级手动填。'
                  : '正在检查本机安装…'
            }}
          </span>
        </div>

        <div v-if="onThisHost" class="row advanced">
          <span class="hint">高级：手动填写管理 DSN</span>
          <UiSwitch v-model="advanced" size="small" />
        </div>

        <template v-if="showManual">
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
            <UiButton type="primary" :disabled="!canEnable" :loading="busy === 'enable'" @click="enable">
              开启管理
            </UiButton>
            <span v-if="!required" class="hint">SQLite 不用管理凭据，开启后可直接建库、删库。</span>
          </div>
        </template>
      </template>
    </UiCard>

    <CatalogPanel :source="current" @grant="(database: string) => emit('grant', database)" />
  </div>
</template>

<style scoped>
.management {
  display: flex;
  flex-direction: column;
  gap: var(--sp-12);
}

.row,
.actions,
.auto {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
}

.auto,
.advanced {
  margin-top: var(--sp-12);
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

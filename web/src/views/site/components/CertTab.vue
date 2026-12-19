<script setup lang="ts">
// Certificate status and settings for one site. The read has three honest
// states: loading, a failed read (unknown, with retry), and the certificate row
// itself (absent when the site never had one). While the state is unknown the
// issue/renew/settings actions stay disabled instead of inviting a click that
// cannot be justified from what the operator can see.
import { computed, onMounted, ref, watch } from 'vue'
import {
  SettingsRow,
  UiAlert,
  UiButton,
  UiDescriptions,
  UiInput,
  UiSwitch,
  UiTag,
  reportError,
  toast,
} from '../../../components/ui'
import {
  getSiteCertificate,
  issueSiteCertificate,
  renewSiteCertificate,
  saveSiteCertificateSettings,
  SiteError,
  type Site,
  type SiteCertificate,
} from '../../../api/site'
import { formatDate } from '../format'

const props = defineProps<{ site: Site }>()
const emit = defineEmits<{ (e: 'changed'): void }>()

// The agent's certificate route takes the ACME account contact per issuance and
// never stores it in a site column, so the tab asks once and remembers the last
// address in this browser. An empty one is refused by the agent before any ACME
// call, which is why the buttons check it first.
const EMAIL_KEY = 'saopanel.site.acme_email'

const cert = ref<SiteCertificate | null>(null)
const loading = ref(true)
const error = ref('')
const busy = ref('')
const acmeEmail = ref(window.localStorage.getItem(EMAIL_KEY) ?? '')
const forceHTTPS = ref(false)
const hsts = ref(false)

const statusText: Record<string, string> = {
  absent: '未签发',
  pending: '签发中',
  valid: '有效',
  expired: '已过期',
  error: '失败',
}

function errorText(e: unknown): string {
  return e instanceof SiteError ? `${e.code}: ${e.message}` : e instanceof Error ? e.message : String(e)
}

const unknown = computed(() => loading.value || !!error.value || !cert.value)
const statusKey = computed(() => {
  if (loading.value) return 'loading'
  if (error.value) return 'unknown'
  return cert.value?.status ?? 'absent'
})
const statusLabel = computed(() => {
  if (statusKey.value === 'loading') return '读取中'
  if (statusKey.value === 'unknown') return '未知'
  return statusText[statusKey.value] ?? cert.value?.status ?? '未签发'
})
const statusColor = computed(() => {
  switch (statusKey.value) {
    case 'valid':
      return 'green'
    case 'expired':
      return 'orange'
    case 'error':
      return 'red'
    case 'pending':
      return 'arcoblue'
    default:
      return 'gray'
  }
})

const facts = computed(() => [
  { label: '域名 / IP', value: cert.value?.domains.join(' ') || props.site.domains.join(' ') || '—' },
  { label: '状态', value: statusLabel.value },
  { label: '生效', value: formatDate(cert.value?.not_before) },
  { label: '到期', value: formatDate(cert.value?.not_after) },
  {
    label: '剩余',
    value: cert.value?.not_after ? `${cert.value.renew_in_days} 天` : '—',
  },
  { label: '序列号', value: cert.value?.serial || '—' },
  { label: 'SHA-256', value: cert.value?.fingerprint_sha256 || '—' },
  { label: '最近续期', value: formatDate(cert.value?.renewed_at) },
])

async function load() {
  loading.value = true
  error.value = ''
  try {
    cert.value = await getSiteCertificate(props.site.id)
    forceHTTPS.value = !!props.site.force_https
    hsts.value = !!props.site.hsts
  } catch (e) {
    cert.value = null
    error.value = errorText(e)
  } finally {
    loading.value = false
  }
}

// acmeContact is the address an issue or renewal sends. A missing one is worth
// its own sentence: the agent's refusal (acme_email_required) is accurate but
// arrives after a click that could not have worked.
function acmeContact(): string {
  const email = acmeEmail.value.trim()
  if (email) window.localStorage.setItem(EMAIL_KEY, email)
  else toast.warning('先填写 ACME 邮箱：签发和续期都要用它注册账户')
  return email
}

async function issue() {
  if (unknown.value) return
  const email = acmeContact()
  if (!email) return
  busy.value = 'issue'
  try {
    cert.value = await issueSiteCertificate(props.site.id, email)
    toast.success('证书已签发，HTTPS 配置已应用')
    emit('changed')
  } catch (e) {
    reportError(e)
    await load()
  } finally {
    busy.value = ''
  }
}

async function renew() {
  if (unknown.value) return
  const email = acmeContact()
  if (!email) return
  busy.value = 'renew'
  try {
    cert.value = await renewSiteCertificate(props.site.id, email)
    toast.success('证书已续期，配置版本未改变')
    emit('changed')
  } catch (e) {
    reportError(e)
    await load()
  } finally {
    busy.value = ''
  }
}

async function saveSettings() {
  if (unknown.value) return
  busy.value = 'settings'
  try {
    // The answer is the updated site, not a certificate: the two flags are
    // site columns and the certificate row does not move. The version bump is
    // why the parent re-reads the site after this.
    await saveSiteCertificateSettings(
      props.site.id,
      forceHTTPS.value,
      hsts.value,
      props.site.etag,
    )
    toast.success('证书设置已保存')
    emit('changed')
  } catch (e) {
    reportError(e)
  } finally {
    busy.value = ''
  }
}

watch(() => props.site.id, load)
onMounted(load)
</script>

<template>
  <div class="cert">
    <UiAlert v-if="!site.tls" type="info">
      当前站点只有 HTTP block。先签发证书并通过 nginx -t，面板才会渲染 TLS block；
      强制 HTTPS 和 HSTS 需要证书就绪。
    </UiAlert>
    <UiAlert v-if="error" type="error" title="读取证书状态失败" role="alert">
      {{ error }}
      <template #action>
        <UiButton size="small" :loading="loading" @click="load">重试</UiButton>
      </template>
    </UiAlert>
    <UiAlert v-else-if="loading" type="info" role="status">正在读取证书状态…</UiAlert>
    <UiAlert v-if="cert?.last_error" type="error">
      最近一次失败：{{ cert.last_error }}。旧证书如果存在会继续服务。
    </UiAlert>

    <div class="head">
      <div class="row">
        <UiTag :color="statusColor" size="small">{{ statusLabel }}</UiTag>
        <span class="hint">私钥不经过 API，也不会写进日志。</span>
      </div>
      <div class="row">
        <UiButton
          v-if="!cert || cert.status === 'absent' || cert.status === 'error'"
          type="primary"
          size="small"
          :loading="busy === 'issue'"
          :disabled="!!busy || unknown"
          @click="issue"
        >
          签发证书
        </UiButton>
        <UiButton
          v-else
          size="small"
          :loading="busy === 'renew'"
          :disabled="!!busy || unknown"
          @click="renew"
        >
          续期证书
        </UiButton>
        <UiButton size="small" :loading="loading" @click="load">刷新</UiButton>
      </div>
    </div>

    <UiDescriptions :data="facts" :column="1" />

    <div class="settings">
      <SettingsRow
        label="ACME 邮箱"
        control-id="site-cert-acme-email"
        hint="签发和续期都用它注册或复用 ACME 账户；agent 不保存这个地址。"
      >
        <template #control>
          <UiInput
            id="site-cert-acme-email"
            v-model="acmeEmail"
            class="acme-input"
            placeholder="ops@example.com"
            aria-label="ACME 邮箱"
          />
        </template>
      </SettingsRow>
      <SettingsRow label="强制 HTTPS" hint="HTTP block 除 ACME challenge 外全部 301 到 HTTPS。">
        <template #control>
          <UiSwitch
            v-model="forceHTTPS"
            :disabled="!site.tls || !!busy || unknown"
            aria-label="强制 HTTPS"
          />
        </template>
      </SettingsRow>
      <SettingsRow label="HSTS" hint="默认关闭；开启后只写入 TLS block。">
        <template #control>
          <UiSwitch v-model="hsts" :disabled="!site.tls || !!busy || unknown" aria-label="HSTS" />
        </template>
      </SettingsRow>
      <div class="row">
        <UiButton
          size="small"
          type="primary"
          :loading="busy === 'settings'"
          :disabled="!site.tls || !!busy || unknown"
          @click="saveSettings"
        >
          保存设置
        </UiButton>
        <span class="hint">设置变更会生成新配置版本；续期不会。</span>
        <p class="hint">
          IP 证书使用 ACME shortlived（有效期约 6 天 / 160 小时），节点会在到期前自动续期；域名证书按 30 天窗口自动续期。
        </p>
      </div>
    </div>
  </div>
</template>

<style scoped>
.cert {
  display: flex;
  flex-direction: column;
  gap: var(--sp-16);
}

.head,
.settings {
  display: flex;
  flex-direction: column;
  gap: var(--sp-12);
}

/* The three settings rows are SettingsRow's: label, control and hint in the
   shared grid, with the shared divider. Only the input's width is local. */
.row {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: var(--sp-8);
}

.acme-input {
  width: var(--size-280);
}

.hint {
  color: var(--color-text-3);
}

</style>

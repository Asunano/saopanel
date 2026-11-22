<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { UiAlert, UiButton, UiDescriptions, UiSwitch, UiTag, toast } from '../../../components/ui'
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

const cert = ref<SiteCertificate | null>(null)
const loading = ref(false)
const busy = ref('')
const error = ref('')
const forceHTTPS = ref(false)
const hsts = ref(false)

const statusText: Record<string, string> = {
  absent: '未签发',
  pending: '签发中',
  valid: '有效',
  expired: '已过期',
  error: '失败',
}

const statusColor = computed(() => {
  switch (cert.value?.status) {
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
  { label: '域名', value: cert.value?.domains.join(' ') || props.site.domains.join(' ') || '—' },
  { label: '状态', value: statusText[cert.value?.status ?? 'absent'] ?? cert.value?.status ?? '未签发' },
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
    error.value = e instanceof SiteError ? `${e.code}: ${e.message}` : String(e)
  } finally {
    loading.value = false
  }
}

async function issue() {
  busy.value = 'issue'
  error.value = ''
  try {
    cert.value = await issueSiteCertificate(props.site.id)
    toast.success('证书已签发，HTTPS 配置已应用')
    emit('changed')
  } catch (e) {
    error.value = e instanceof SiteError ? `${e.code}: ${e.message}` : String(e)
    await load()
  } finally {
    busy.value = ''
  }
}

async function renew() {
  busy.value = 'renew'
  error.value = ''
  try {
    cert.value = await renewSiteCertificate(props.site.id)
    toast.success('证书已续期，配置版本未改变')
    emit('changed')
  } catch (e) {
    error.value = e instanceof SiteError ? `${e.code}: ${e.message}` : String(e)
    await load()
  } finally {
    busy.value = ''
  }
}

async function saveSettings() {
  busy.value = 'settings'
  error.value = ''
  try {
    cert.value = await saveSiteCertificateSettings(props.site.id, forceHTTPS.value, hsts.value)
    toast.success('证书设置已保存')
    emit('changed')
  } catch (e) {
    error.value = e instanceof SiteError ? `${e.code}: ${e.message}` : String(e)
  } finally {
    busy.value = ''
  }
}

watch(() => props.site.id, load)
onMounted(load)
</script>

<template>
  <div class="cert">
    <p v-if="error" class="error">{{ error }}</p>
    <UiAlert v-if="!site.tls" type="info">
      当前站点只有 HTTP block。先签发证书并通过 nginx -t，面板才会渲染 TLS block；
      强制 HTTPS 和 HSTS 需要证书就绪。
    </UiAlert>
    <UiAlert v-if="cert?.last_error" type="error">
      最近一次失败：{{ cert.last_error }}。旧证书如果存在会继续服务。
    </UiAlert>

    <div class="head">
      <div class="row">
        <UiTag :color="statusColor" size="small">
          {{ statusText[cert?.status ?? 'absent'] ?? cert?.status ?? '未签发' }}
        </UiTag>
        <span class="hint">私钥不经过 API，也不会写进日志。</span>
      </div>
      <div class="row">
        <UiButton
          v-if="!cert || cert.status === 'absent' || cert.status === 'error'"
          type="primary"
          size="small"
          :loading="busy === 'issue'"
          :disabled="!!busy"
          @click="issue"
        >
          签发证书
        </UiButton>
        <UiButton
          v-else
          size="small"
          :loading="busy === 'renew'"
          :disabled="!!busy"
          @click="renew"
        >
          续期证书
        </UiButton>
        <UiButton size="small" :loading="loading" @click="load">刷新</UiButton>
      </div>
    </div>

    <UiDescriptions :data="facts" :column="1" />

    <div class="settings">
      <div class="switch">
        <div>
          <strong>强制 HTTPS</strong>
          <p class="hint">HTTP block 除 ACME challenge 外全部 301 到 HTTPS。</p>
        </div>
        <UiSwitch v-model="forceHTTPS" :disabled="!site.tls || !!busy" />
      </div>
      <div class="switch">
        <div>
          <strong>HSTS</strong>
          <p class="hint">默认关闭；开启后只写入 TLS block。</p>
        </div>
        <UiSwitch v-model="hsts" :disabled="!site.tls || !!busy" />
      </div>
      <div class="row">
        <UiButton
          size="small"
          type="primary"
          :loading="busy === 'settings'"
          :disabled="!site.tls || !!busy"
          @click="saveSettings"
        >
          保存设置
        </UiButton>
        <span class="hint">设置变更会生成新配置版本；续期不会。</span>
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

.row,
.switch {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: var(--sp-8);
}

.switch {
  padding: var(--sp-8) 0;
  border-bottom: 1px solid var(--color-border-2);
}

.hint,
.error {
  margin: 0;
  font-size: var(--fs-hint);
}

.hint {
  color: var(--color-text-3);
}

.error {
  color: rgb(var(--danger-6));
}
</style>

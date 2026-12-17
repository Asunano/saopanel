<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import { ApiError } from '../../../api'
import {
  checkUpdate,
  getUpdateSettings,
  saveUpdateSettings,
  type UpdateStatus,
} from '../../../api/settings'
import {
  SettingsRow,
  SettingsSection,
  UiAlert,
  UiButton,
  UiInput,
  UiSelect,
  UiSkeleton,
  UiSwitch,
  UiTag,
  UiTextarea,
  statusColor,
  toast,
} from '../../../components/ui'
import { useSettingsDirtyFlag } from '../useSettingsDirty'

const channelOptions = [
  { label: 'stable（稳定）', value: 'stable' },
  { label: 'beta（预发布）', value: 'beta' },
]

const form = reactive({ enabled: true, auto_install: false, channel: 'stable', url: '', pubkey: '' })
const status = ref<UpdateStatus | null>(null)
const baseline = ref('')
const loading = ref(true)
const saving = ref(false)
const checking = ref(false)
const error = ref('')
const assets = computed(() =>
  Object.entries(status.value?.assets ?? {}).map(([arch, asset]) => ({ arch, ...asset })),
)
const command = computed(() => status.value?.upgrade_command || '')
const checkedText = computed(() => status.value?.checked_at || '尚未检查')
const dirty = computed(() => baseline.value !== '' && JSON.stringify(form) !== baseline.value)
const statusError = computed(() => readableStatus(status.value?.error || ''))

useSettingsDirtyFlag('settings-update', '更新通道', 'update', () => dirty.value)

function readableStatus(raw: string): string {
  if (!raw) return ''
  if (raw.includes('signature')) return '发布清单签名校验失败：公钥不匹配或文件被修改'
  if (raw.includes('channel') && raw.includes('does not match')) return '发布源通道与当前设置不一致'
  if (raw.includes('no package for this architecture')) return '发布源没有当前架构的安装包'
  if (raw.includes('downgrade')) return '发布源版本低于当前安装，已阻止降级'
  if (raw.includes('status 404')) return '发布源返回 404，请检查清单地址'
  if (raw.includes('status ')) return `发布源返回异常状态：${raw}`
  if (
    raw.includes('no such host') ||
    raw.includes('connection') ||
    raw.includes('timeout') ||
    raw.includes('context canceled') ||
    raw.includes('deadline')
  ) {
    return '无法连接发布源，请检查 DNS、代理或网络'
  }
  return raw
}

function messageOf(e: unknown): string {
  if (e instanceof ApiError && e.status === 403) return '只有管理员可以管理更新通道'
  if (e instanceof ApiError && e.status === 429) return '检查过于频繁，请稍后再试'
  if (e instanceof ApiError && e.status === 409) {
    switch (e.code) {
      case 'update_url_empty':
        return '未配置更新源地址，请填写更新源地址'
      case 'update_pubkey_missing':
        return '未配置发布公钥，请填写发布公钥'
      case 'update_disabled':
        return '自动检查已关闭（可打开「自动检查」并保存）'
      case 'update_in_progress':
        return '已有更新检查正在进行，请稍后再试'
      default:
        return e.message
    }
  }
  return e instanceof Error ? e.message : '请求失败'
}

function apply(view: UpdateStatus) {
  status.value = view
  form.enabled = view.enabled
  form.auto_install = view.auto_install
  form.channel = view.channel || 'stable'
  form.url = view.url
  form.pubkey = view.pubkey
  baseline.value = JSON.stringify(form)
}

async function load() {
  loading.value = true
  error.value = ''
  try {
    apply(await getUpdateSettings())
  } catch (e) {
    error.value = messageOf(e)
  } finally {
    loading.value = false
  }
}

function discard() {
  if (!status.value) return
  apply(status.value)
  error.value = ''
}

async function save() {
  if (saving.value) return
  saving.value = true
  error.value = ''
  try {
    apply(
      await saveUpdateSettings({
        enabled: form.enabled,
        auto_install: form.auto_install,
        channel: form.channel,
        url: form.url.trim(),
        pubkey: form.pubkey.trim(),
      }),
    )
    toast.success('更新设置已保存')
  } catch (e) {
    // One click, one message: the section bar is the load state, not an action
    // log. The toast explains the failure without leaving a stale red bar.
    toast.error(messageOf(e))
  } finally {
    saving.value = false
  }
}

async function check() {
  if (checking.value) return
  checking.value = true
  error.value = ''
  try {
    status.value = await checkUpdate()
    if (status.value?.available) toast.success(`发现新版本 ${status.value.latest}`)
    else if (status.value?.error) toast.error('检查完成，但发布源返回错误')
    else toast.success('已是最新版本')
  } catch (e) {
    toast.error(messageOf(e))
  } finally {
    checking.value = false
  }
}

async function copyCommand() {
  if (!command.value) return
  try {
    await navigator.clipboard.writeText(command.value)
    toast.success('升级命令已复制')
  } catch {
    toast.error('浏览器拒绝写入剪贴板，请手动选择命令')
  }
}

onMounted(load)
</script>

<template>
  <SettingsSection
    title="更新通道"
    description="检查签名发布清单；可点击立即更新，或复制命令到服务器执行。自动安装需手动开启。"
    :dirty="dirty"
    :saving="saving"
    :error="error"
    save-label="保存设置"
    @save="save"
    @discard="discard"
  >
    <template #header>
      <UiTag size="small" :color="statusColor(status?.available ? 'success' : 'neutral')">
        {{ `当前 ${status?.current || '未知'} · ${status?.arch || '—'}` }}
      </UiTag>
      <UiButton :disabled="saving" :loading="checking" @click="check">立即检查</UiButton>
    </template>

    <UiSkeleton v-if="loading" :animation="true" />

    <template v-else>
      <div class="summary-grid">
        <div class="summary"><span class="label">当前版本</span><span class="value mono">{{ status?.current || '—' }}</span></div>
        <div class="summary"><span class="label">目标版本</span><span class="value mono">{{ status?.latest || '未发现' }}</span></div>
        <div class="summary"><span class="label">最近检查</span><span class="value">{{ checkedText }}</span></div>
        <div class="summary"><span class="label">通道</span><span class="value">{{ status?.channel || 'stable' }}</span></div>
      </div>

      <UiAlert v-if="status?.available" type="success" title="有可用更新">
        <div class="release-line">
          <span class="mono">{{ status.latest }}</span>
          <span v-if="status.released_at" class="muted">发布于 {{ status.released_at }}</span>
        </div>
        <p v-if="status.notes" class="notes">{{ status.notes }}</p>
        <div class="command">
          <code>{{ command }}</code>
          <UiButton size="small" @click="copyCommand">复制命令</UiButton>
        </div>
        <p class="hint">
          安装器会先验证 <code>versions.json.sig</code> 与包 SHA256；失败会保留旧二进制。
        </p>
      </UiAlert>
      <UiAlert v-else-if="status?.downgrade_blocked" type="warning" title="已阻止降级">
        发布源中的版本低于当前安装。跨大版本回退会破坏数据库 schema，面板不会提示安装。
      </UiAlert>
      <UiAlert v-else-if="status?.error" type="error" title="最近一次检查失败">
        {{ statusError }}。上次成功结果与版本信息仍保留在下方。
      </UiAlert>
      <UiAlert v-else-if="status && !status.enabled" type="info" title="自动检查已关闭">
        仍可点击“立即检查”手动查询一次；不会后台发起请求。
      </UiAlert>
      <UiAlert v-else-if="status && !status.url" type="warning" title="未配置发布源">
        更新地址为空时不会发起任何请求。填写以 <code>/versions.json</code> 结尾的 HTTPS 地址后保存。
      </UiAlert>
      <UiAlert v-else-if="status && !status.pubkey_set" type="warning" title="缺少发布公钥">
        没有固定公钥时拒绝检查，避免接受未签名或被替换的发布清单。
      </UiAlert>

      <div v-if="assets.length" class="assets">
        <h3 class="subtitle">发布包</h3>
        <div v-for="asset in assets" :key="asset.arch" class="asset-row">
          <span class="asset-arch">{{ asset.arch }}</span>
          <span class="mono asset-sha">{{ asset.sha256 }}</span>
          <a v-if="asset.url" class="asset-link" :href="asset.url" target="_blank" rel="noopener">下载</a>
        </div>
      </div>

      <SettingsRow label="自动检查" hint="每日最多一次；关闭后不会在后台请求发布源。">
        <template #control><UiSwitch v-model="form.enabled" class="setting-switch" /></template>
      </SettingsRow>
      <SettingsRow
        label="自动安装更新"
        hint="后台检查到新版本后自动执行签名安装；面板会重启。建议只在维护窗口开启。"
      >
        <template #control><UiSwitch v-model="form.auto_install" class="setting-switch" /></template>
      </SettingsRow>
      <SettingsRow
        label="更新通道"
        hint="beta 可能包含未完成的迁移，生产默认 stable。"
      >
        <template #control>
          <div role="group" aria-label="更新通道">
            <UiSelect v-model="form.channel" :options="channelOptions" />
          </div>
        </template>
      </SettingsRow>
      <SettingsRow
        label="发布清单地址"
        hint="支持 {channel} 占位符，必须以 /versions.json 结尾；留空表示不检查。"
        control-id="settings-update-url"
      >
        <template #control>
          <UiInput id="settings-update-url" v-model="form.url" placeholder="https://github.com/Asunano/saopanel/releases/latest/download/versions.json" />
        </template>
      </SettingsRow>
      <SettingsRow
        label="发布公钥"
        hint="Ed25519 公钥：base64 原始 32 字节、SPKI DER base64 或 PEM。留空则检查失败。"
        control-id="settings-update-pubkey"
      >
        <template #control>
          <UiTextarea
            id="settings-update-pubkey"
            v-model="form.pubkey"
            :auto-size="{ minRows: 3, maxRows: 8 }"
            placeholder="base64 Ed25519 public key"
          />
        </template>
      </SettingsRow>
    </template>
  </SettingsSection>
</template>

<style scoped src="./UpdateCard.css"></style>

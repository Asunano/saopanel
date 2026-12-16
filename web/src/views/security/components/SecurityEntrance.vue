<script setup lang="ts">
// Read-only view. The entrance gate is panel-wide configuration and is edited
// in Settings → 访问与网络, next to the source whitelist it belongs with. This
// sub-tab keeps the state visible where the rest of the access controls live and
// sends the operator to the one writer, the same way the whitelist and session
// sub-tabs do.
import { computed, onMounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import { api, type EntranceInfo } from '../../../api'
import {
  UiAlert,
  UiButton,
  UiCard,
  UiSkeleton,
  UiTag,
  reportError,
  statusColor,
} from '../../../components/ui'

const router = useRouter()
const info = ref<EntranceInfo | null>(null)
const loading = ref(true)
const error = ref('')

const TTL: Record<string, string> = {
  '1h': '1 小时',
  '1d': '24 小时（默认）',
  '7d': '7 天',
  '30d': '30 天',
}
const ttlLabel = computed(() => TTL[info.value?.gate_ttl ?? ''] ?? info.value?.gate_ttl ?? '—')

async function load() {
  loading.value = true
  try {
    info.value = await api.entrance()
    error.value = ''
  } catch (e) {
    info.value = null
    error.value = reportError(e, '读取入口设置失败')
  } finally {
    loading.value = false
  }
}

function openSettings() {
  void router.push({ path: '/settings', query: { tab: 'access' } })
}

onMounted(load)
</script>

<template>
  <UiCard title="入口门禁">
    <template #extra>
      <UiTag size="small" :color="statusColor(info?.enabled ? 'success' : 'warning')">
        {{ info?.enabled ? '已开启' : '已关闭' }}
      </UiTag>
    </template>

    <UiAlert v-if="error" type="error" title="读取失败">
      {{ error }}
      <template #action>
        <UiButton size="small" @click="load">重新读取</UiButton>
      </template>
    </UiAlert>

    <UiSkeleton v-else-if="loading" :animation="true" />

    <div v-else-if="info" class="entrance-body">
      <div class="fact-row">
        <span class="fact-label">入口路径</span>
        <span class="mono break">/{{ info.path || '—' }}</span>
      </div>
      <div class="fact-row">
        <span class="fact-label">门禁有效期</span>
        <span>{{ ttlLabel }}</span>
      </div>
      <div class="fact-row">
        <span class="fact-label">路径代数</span>
        <span class="mono">{{ info.path_epoch }}</span>
      </div>

      <UiAlert v-if="!info.enabled" type="warning" title="门禁已关闭：/ 直接可用">
        适合内网或已有反向代理的场景；公网直连不建议长期关闭。
      </UiAlert>

      <UiAlert type="info" title="本页只读">
        启停、有效期与“生成新入口”都在“设置 → 访问与网络 → 入口门禁”里保存，避免两处各写一份配置。
        <template #action>
          <UiButton type="primary" size="small" @click="openSettings">前往设置</UiButton>
        </template>
      </UiAlert>
    </div>
  </UiCard>
</template>

<style scoped>
.entrance-body {
  display: flex;
  flex-direction: column;
  gap: var(--sp-16);
  min-width: 0;
}

.fact-row {
  display: flex;
  flex-wrap: wrap;
  align-items: baseline;
  justify-content: space-between;
  gap: var(--sp-8);
  padding-bottom: var(--sp-8);
  border-bottom: 1px solid var(--color-border-2);
}

.fact-label {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.break {
  overflow-wrap: anywhere;
}
</style>

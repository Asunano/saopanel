<script setup lang="ts">
import type { SSHAudit } from '../../../api/security'
import {
  UiAlert,
  UiCard,
  UiDescriptions,
  UiEmpty,
  UiTag,
  statusColor,
  type StatusTone,
} from '../../../components/ui'
import SecuritySSHHarden from './SecuritySSHHarden.vue'

const props = withDefaults(
  defineProps<{ ssh: SSHAudit; audit?: boolean; hardening?: boolean }>(),
  { audit: true, hardening: true },
)
const emit = defineEmits<{ (e: 'applied'): void }>()

const tone: Record<string, StatusTone> = {
  pass: 'success',
  info: 'info',
  warning: 'warning',
  fail: 'danger',
}

const label: Record<string, string> = {
  pass: '通过',
  info: '提示',
  warning: '警告',
  fail: '失败',
}

function settingsRows() {
  const s = props.ssh.settings
  return [
    { label: 'Port', value: s.ports.join(', ') || '—' },
    { label: 'PermitRootLogin', value: s.permit_root_login || '—' },
    { label: 'PasswordAuthentication', value: s.password_authentication || '—' },
    { label: 'PubkeyAuthentication', value: s.pubkey_authentication || '—' },
    { label: 'AllowUsers', value: s.allow_users.join(' ') || '（未设置）' },
    { label: 'Match 块', value: String(s.match_blocks) },
  ]
}
</script>

<template>
  <div class="ssh-stack">
    <UiCard v-if="audit" title="SSH 配置审计">
      <UiAlert v-if="!ssh.available" type="warning" title="SSH 配置不可用">
        {{ ssh.reason }}
      </UiAlert>
      <template v-else>
        <UiDescriptions
          :data="settingsRows()"
          :column="{ xs: 1, sm: 2, md: 2, lg: 3, xl: 3, xxl: 3 }"
        />
        <div class="files">
          <span class="hint">生效文件：</span>
          <span v-for="file in ssh.files" :key="file" class="mono hint">{{ file }}</span>
        </div>
        <UiEmpty v-if="ssh.checks.length === 0" description="没有可显示的检查项" />
        <div v-else class="check-list">
          <article v-for="check in ssh.checks" :key="check.key" class="check">
            <div class="check-head">
              <UiTag size="small" :color="statusColor(tone[check.status] ?? 'neutral')">
                {{ label[check.status] ?? check.status }}
              </UiTag>
              <strong class="mono">{{ check.key }}</strong>
              <span class="mono">{{ check.value }}</span>
            </div>
            <p>{{ check.message }}</p>
            <div class="hint">期望：{{ check.expected }} · 来源：{{ check.source }}</div>
          </article>
        </div>
      </template>
    </UiCard>
    <SecuritySSHHarden v-if="hardening" :ssh="ssh" @applied="emit('applied')" />
  </div>
</template>

<style scoped>
.ssh-stack {
  display: flex;
  flex: 1 1 auto;
  flex-direction: column;
  gap: var(--sp-16);
  min-height: 100%;
  min-width: 0;
}

.ssh-stack > :last-child {
  flex: 1 1 auto;
}

.files {
  display: flex;
  flex-wrap: wrap;
  gap: var(--sp-8);
  margin: var(--sp-12) 0;
}

.check-list {
  display: flex;
  flex-direction: column;
  gap: var(--sp-8);
}

.check {
  padding-bottom: var(--sp-12);
  border-bottom: 1px solid var(--color-border-2);
}

.check:last-child {
  padding-bottom: 0;
  border-bottom: 0;
}

.check-head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
}

.check p {
  margin: var(--sp-8) 0;
}

</style>

<script setup lang="ts">
// Panel self-backup: trigger, inspect and download. Restore is a deliberate
// stop-the-panel operation; the card shows the exact command instead of
// pretending a one-click restore is safe while the database is open.
import { computed, onMounted, ref } from 'vue'
import {
  getPanelBackups,
  panelBackupDownloadUrl,
  runPanelBackup,
  type PanelBackup,
  type PanelBackupStatus,
} from '../../../api/logs'
import {
  SettingsRow,
  SettingsSection,
  UiAlert,
  UiButton,
  UiSkeleton,
  UiTag,
  statusColor,
  toast,
} from '../../../components/ui'
import { formatBytes } from '../../logs/format'

const status = ref<PanelBackupStatus | null>(null)
const loading = ref(true)
const running = ref(false)
const error = ref('')

const nextRun = computed(() => {
  const value = status.value?.next_run
  if (!value || value.startsWith('0001-')) return '—'
  return new Date(value).toLocaleString('zh-CN', { hour12: false })
})

function formatTime(value?: string): string {
  if (!value) return '—'
  return new Date(value).toLocaleString('zh-CN', { hour12: false })
}

function shortHash(value?: string): string {
  return value ? `${value.slice(0, 12)}…` : '—'
}

async function load() {
  loading.value = true
  try {
    status.value = await getPanelBackups()
    error.value = ''
  } catch (e) {
    error.value = e instanceof Error ? e.message : String(e)
  } finally {
    loading.value = false
  }
}

async function runNow() {
  running.value = true
  try {
    const backup = await runPanelBackup()
    toast.success(`已生成 ${backup.name}`)
    await load()
  } catch (e) {
    toast.error(e instanceof Error ? e.message : String(e))
  } finally {
    running.value = false
  }
}

function restoreCommand(backup: PanelBackup): string {
  return `# 宿主机：先停服务；容器：先 docker stop saopanel\nsudo systemctl stop saopanel\nsudo saopanel restore --from ${backup.path} --yes\nsudo systemctl start saopanel`
}

onMounted(load)
</script>

<template>
  <UiAlert v-if="error" type="error" title="面板备份不可用">
    {{ error }}
    <template #action><UiButton size="small" @click="load">重试</UiButton></template>
  </UiAlert>

  <UiSkeleton v-else-if="loading && !status" :animation="true" />

  <template v-else-if="status">
    <div class="maintenance-stack">
      <SettingsSection
        title="面板自备份"
        description="SQLite 自备份；每份带 SHA256 与 manifest。"
        :show-footer="false"
      >
        <template #header>
          <div class="run-head">
            <UiButton
              type="primary"
              :loading="running"
              :disabled="!status.enabled"
              :title="status.enabled ? '' : '自动备份未启用，不能立即创建备份'"
              @click="runNow"
            >
              立即备份
            </UiButton>
            <span v-if="!status.enabled" class="hint">自动备份未启用，不能立即创建备份</span>
          </div>
        </template>
        <SettingsRow label="自动备份">
          <template #status>
            <UiTag size="small" :color="statusColor(status.enabled ? 'success' : 'neutral')">
              {{ status.enabled ? '已启用' : '已停用' }}
            </UiTag>
          </template>
          <span>默认保留 {{ status.keep }} 份，每日 {{ status.at }} 运行。</span>
        </SettingsRow>
        <SettingsRow label="下次运行"><span>{{ nextRun }}</span></SettingsRow>
        <SettingsRow label="上次运行"><span>{{ formatTime(status.last_run) }}</span></SettingsRow>
        <SettingsRow label="目录"><code class="mono">{{ status.dir }}</code></SettingsRow>
        <UiAlert v-if="status.last_error" type="warning" title="上次备份失败">
          {{ status.last_error }}
        </UiAlert>
      </SettingsSection>

      <SettingsSection title="备份列表" :show-footer="false">
        <p v-if="!status.backups.length" class="hint">还没有备份。点击“立即备份”生成第一份。</p>
        <div v-else class="backups">
          <div v-for="backup in status.backups" :key="backup.name" class="backup">
            <div class="backup-main">
              <strong class="mono">{{ backup.name }}</strong>
              <span class="hint">
                {{ formatTime(backup.created_at) }} · {{ formatBytes(backup.size) }}
                · schema {{ backup.schema || '未知' }}
              </span>
            </div>
            <div class="backup-side">
              <UiTag size="small" color="green">{{ backup.integrity || '未校验' }}</UiTag>
              <span class="hint mono">{{ shortHash(backup.sha256) }}</span>
              <a class="download" :href="panelBackupDownloadUrl(backup.name)">下载</a>
            </div>
          </div>
        </div>
      </SettingsSection>

      <!-- The danger boundary is the section's own header tone, not a border
           drawn from this page's stylesheet. -->
      <SettingsSection
        title="恢复（危险）"
        description="恢复会替换当前数据库；面板不会在运行中执行这一步。"
        :show-footer="false"
        header-tone="danger"
      >
        <UiAlert type="warning" title="恢复前先停服务">
          确认源文件 sha256、完整性检查和 schema 兼容后才会写入，并把当前库移到
          <code>.pre-restore-*</code> 作为回滚点。
        </UiAlert>
        <pre class="command">{{ status.backups[0] ? restoreCommand(status.backups[0]) : 'sudo saopanel restore --recover --yes' }}</pre>
        <p class="hint">
          <code>--recover</code> 不带 <code>--from</code> 时会选择最新一份通过校验的备份；它不会静默创建空库。
        </p>
      </SettingsSection>
    </div>
  </template>
</template>

<style scoped>
.run-head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
}

.maintenance-stack {
  display: flex;
  flex-direction: column;
  gap: var(--sp-16);
}

.hint {
  margin: var(--sp-4) 0 0;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
  line-height: 1.5;
}

.backups {
  display: flex;
  flex-direction: column;
  gap: var(--sp-8);
}

.backup {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: var(--sp-8) var(--sp-16);
  padding: var(--sp-8) 0;
  border-bottom: 1px solid var(--color-border-1);
}

.backup:last-child {
  border-bottom: 0;
}

.backup-main,
.backup-side {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
}

.backup-main {
  flex-direction: column;
  align-items: flex-start;
}

.download {
  color: rgb(var(--primary-6));
  font-size: var(--fs-hint);
}

.mono {
  font-family: var(--font-mono);
  word-break: break-all;
}

.command {
  margin: 0;
  padding: var(--sp-12);
  overflow: auto;
  border-radius: var(--border-radius-medium);
  background: var(--color-fill-1);
  font-size: var(--fs-hint);
  white-space: pre-wrap;
}
</style>

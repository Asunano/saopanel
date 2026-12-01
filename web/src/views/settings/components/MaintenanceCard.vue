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
import { UiAlert, UiButton, UiSkeleton, UiTag, toast } from '../../../components/ui'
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
    const res = await runPanelBackup()
    toast.success(`已生成 ${res.backup.name}`)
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
    <section class="card">
      <div class="card-head">
        <div>
          <h2 class="section-title">面板自备份</h2>
          <p class="hint">
            对 SQLite 执行 VACUUM INTO；每份带 sha256 与 manifest，默认保留 {{ status.keep }} 份。
          </p>
        </div>
        <UiButton type="primary" :loading="running" :disabled="!status.enabled" @click="runNow">
          立即备份
        </UiButton>
      </div>

      <div class="facts">
        <div class="fact"><span class="fact-label">自动备份</span><span class="fact-value">{{ status.enabled ? '已启用' : '已停用' }}</span></div>
        <div class="fact"><span class="fact-label">每日时间</span><span class="fact-value">{{ status.at }}</span></div>
        <div class="fact"><span class="fact-label">下次运行</span><span class="fact-value">{{ nextRun }}</span></div>
        <div class="fact"><span class="fact-label">上次运行</span><span class="fact-value">{{ formatTime(status.last_run) }}</span></div>
      </div>

      <UiAlert v-if="status.last_error" type="warning" title="上次备份失败">
        {{ status.last_error }}
      </UiAlert>
      <p class="hint mono">目录：{{ status.dir }}</p>
    </section>

    <section class="card">
      <h2 class="section-title">备份列表</h2>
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
    </section>

    <section class="card">
      <h2 class="section-title">恢复</h2>
      <p class="hint">
        恢复会替换当前数据库。面板运行中会拒绝执行；确认源文件 sha256、完整性检查和 schema 兼容后才会写入，
        并把当前库移到 <code>.pre-restore-*</code> 作为回滚点。
      </p>
      <pre class="command">{{ status.backups[0] ? restoreCommand(status.backups[0]) : 'sudo saopanel restore --recover --yes' }}</pre>
      <p class="hint">
        <code>--recover</code> 不带 <code>--from</code> 时会选择最新一份通过校验的备份；它不会静默创建空库。
      </p>
    </section>
  </template>
</template>

<style scoped>
.card {
  display: flex;
  flex-direction: column;
  gap: var(--sp-12);
  padding: var(--sp-16);
  border: 1px solid var(--color-border-2);
  border-radius: 8px;
  background: var(--color-bg-2);
}

.card-head {
  display: flex;
  flex-wrap: wrap;
  align-items: flex-start;
  justify-content: space-between;
  gap: var(--sp-8);
}

.section-title {
  margin: 0;
  font-size: var(--fs-section);
  font-weight: 600;
}

.hint {
  margin: var(--sp-4) 0 0;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
  line-height: 1.5;
}

.facts {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(min(160px, 100%), 1fr));
  gap: var(--sp-8);
}

.fact {
  display: flex;
  flex-direction: column;
  gap: var(--sp-4);
  padding: var(--sp-12);
  border-radius: 6px;
  background: var(--color-fill-1);
}

.fact-label {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.fact-value {
  font-weight: 600;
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
  padding: var(--sp-8) var(--sp-12);
  border-radius: 6px;
  background: var(--color-fill-1);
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
  font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
  word-break: break-all;
}

.command {
  margin: 0;
  padding: var(--sp-12);
  overflow: auto;
  border-radius: 6px;
  background: var(--color-fill-1);
  font-size: var(--fs-hint);
  white-space: pre-wrap;
}
</style>

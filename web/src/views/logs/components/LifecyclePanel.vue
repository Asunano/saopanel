<script setup lang="ts">
// Rotation policy and its last run. The backend rotates in-process, so a
// container without systemd still has a working lifecycle; the generated
// logrotate file is only the host fallback.
import { onMounted, reactive, ref } from 'vue'
import {
  getLogLifecycle,
  runLogLifecycle,
  updateLogLifecycle,
  type LogLifecyclePolicy,
  type LogLifecycleReport,
  type LogLifecycleStatus,
} from '../../../api/logs'
import {
  UiAlert,
  UiButton,
  UiInput,
  UiSelect,
  UiSkeleton,
  UiSwitch,
  UiTextarea,
  UiTypedConfirm,
  toast,
} from '../../../components/ui'
import { formatBytes } from '../format'

const status = ref<LogLifecycleStatus | null>(null)
const loading = ref(true)
const saving = ref(false)
const running = ref(false)
const runConfirm = ref(false)
const error = ref('')
const report = ref<LogLifecycleReport | null>(null)
const form = reactive({
  enabled: true,
  dirs: '',
  max_size_mb: '10',
  max_age_days: '7',
  keep_files: '3',
  compress: true,
  schedule: 'daily' as 'daily' | 'hourly',
})

const scheduleOptions = [
  { label: '每日 03:20', value: 'daily' },
  { label: '每小时', value: 'hourly' },
]

function formatTime(value?: string): string {
  if (!value || value.startsWith('0001-')) return '—'
  const at = new Date(value)
  if (Number.isNaN(at.getTime())) return value
  return at.toLocaleString('zh-CN', { hour12: false })
}

function fill(next: LogLifecycleStatus) {
  status.value = next
  const p = next.policy
  form.enabled = p.enabled
  form.dirs = p.dirs.join('\n')
  form.max_size_mb = String(p.max_size_mb)
  form.max_age_days = String(p.max_age_days)
  form.keep_files = String(p.keep_files)
  form.compress = p.compress
  form.schedule = p.schedule
}

async function load() {
  loading.value = true
  try {
    fill(await getLogLifecycle())
    error.value = ''
  } catch (e) {
    error.value = e instanceof Error ? e.message : String(e)
  } finally {
    loading.value = false
  }
}

function policyFromForm(): LogLifecyclePolicy {
  return {
    enabled: form.enabled,
    dirs: form.dirs.split('\n').map((line) => line.trim()).filter(Boolean),
    max_size_mb: Number(form.max_size_mb),
    max_age_days: Number(form.max_age_days),
    keep_files: Number(form.keep_files),
    compress: form.compress,
    schedule: form.schedule,
  }
}

async function save() {
  saving.value = true
  try {
    fill(await updateLogLifecycle(policyFromForm()))
    toast.success('切割策略已保存，下一轮调度生效')
  } catch (e) {
    toast.error(e instanceof Error ? e.message : String(e))
  } finally {
    saving.value = false
  }
}

async function runNow() {
  running.value = true
  try {
    report.value = await runLogLifecycle()
    await load()
    runConfirm.value = false
    toast.success(`已轮转 ${report.value.rotated} 个文件`)
  } catch (e) {
    toast.error(e instanceof Error ? e.message : String(e))
  } finally {
    running.value = false
  }
}

onMounted(load)
</script>

<template>
  <UiAlert v-if="error" type="error" title="切割策略读取失败">
    {{ error }}
    <template #action><UiButton size="small" @click="load">重试</UiButton></template>
  </UiAlert>

  <UiSkeleton v-if="loading && !status" :animation="true" />

  <template v-else-if="status">
    <section class="card">
      <div class="card-head">
        <div>
          <h2 class="card-title">运行状态</h2>
          <p class="hint">
            面板内进程轮转，不依赖 systemd；采用 copytruncate 保留 nginx/php-fpm 的写入句柄。
            安装脚本另写 /etc/logrotate.d/saopanel 作为宿主机兜底。
          </p>
        </div>
        <UiButton :loading="running" @click="runConfirm = true">立即执行</UiButton>
      </div>

      <div class="facts">
        <div class="fact">
          <span class="fact-label">自动切割</span>
          <span class="fact-value">{{ status.policy.enabled ? '已启用' : '已停用' }}</span>
        </div>
        <div class="fact">
          <span class="fact-label">调度</span>
          <span class="fact-value">{{ status.policy.schedule === 'hourly' ? '每小时' : '每日 03:20' }}</span>
        </div>
        <div class="fact">
          <span class="fact-label">上次运行</span>
          <span class="fact-value">{{ formatTime(status.last_run) }}</span>
        </div>
        <div class="fact">
          <span class="fact-label">下次运行</span>
          <span class="fact-value">{{ formatTime(status.next_run) }}</span>
        </div>
        <div class="fact">
          <span class="fact-label">保留</span>
          <span class="fact-value">{{ status.policy.keep_files }} 份 / {{ status.policy.max_age_days }} 天</span>
        </div>
        <div class="fact">
          <span class="fact-label">压缩</span>
          <span class="fact-value">{{ status.policy.compress ? 'gzip' : '不压缩' }}</span>
        </div>
      </div>

      <UiAlert v-if="status.last_error" type="warning" title="上次运行有错误">
        {{ status.last_error }}
      </UiAlert>
    </section>

    <section class="card">
      <h2 class="card-title">策略</h2>
      <div class="form-grid">
        <label class="field">
          <span>启用自动切割</span>
          <div class="switch-wrap"><UiSwitch v-model="form.enabled" /></div>
        </label>
        <label class="field">
          <span>调度</span>
          <UiSelect v-model="form.schedule" :options="scheduleOptions" />
        </label>
        <label class="field">
          <span>单文件阈值（MB）</span>
          <UiInput v-model="form.max_size_mb" type="number" inputmode="numeric" />
        </label>
        <label class="field">
          <span>保留天数</span>
          <UiInput v-model="form.max_age_days" type="number" inputmode="numeric" />
        </label>
        <label class="field">
          <span>保留份数</span>
          <UiInput v-model="form.keep_files" type="number" inputmode="numeric" />
        </label>
        <label class="field">
          <span>gzip 压缩</span>
          <div class="switch-wrap"><UiSwitch v-model="form.compress" /></div>
        </label>
      </div>
      <label class="field">
        <span>目录（每行一个，必须位于面板日志根目录下）</span>
        <UiTextarea v-model="form.dirs" :auto-size="{ minRows: 3, maxRows: 8 }" />
      </label>
      <div class="actions">
        <UiButton type="primary" :loading="saving" @click="save">保存策略</UiButton>
        <span class="hint">保存会写回 panel.yaml；轮转在进程内热生效，不需要重启。</span>
      </div>
    </section>

    <section class="card">
      <h2 class="card-title">目录</h2>
      <div class="dir-list">
        <div v-for="dir in status.dirs" :key="dir.dir" class="dir-row">
          <code class="mono">{{ dir.dir }}</code>
          <span class="hint">
            {{ dir.exists ? `${dir.files} 个文件 · ${formatBytes(dir.bytes)} · ${dir.archives} 个归档` : '目录不存在' }}
          </span>
        </div>
      </div>
    </section>

    <section v-if="report || status.last_report" class="card">
      <h2 class="card-title">上次结果</h2>
      <div class="facts">
        <div class="fact"><span class="fact-label">轮转</span><span class="fact-value">{{ (report || status.last_report)?.rotated ?? 0 }}</span></div>
        <div class="fact"><span class="fact-label">压缩</span><span class="fact-value">{{ (report || status.last_report)?.compressed ?? 0 }}</span></div>
        <div class="fact"><span class="fact-label">删除归档</span><span class="fact-value">{{ (report || status.last_report)?.deleted ?? 0 }}</span></div>
        <div class="fact"><span class="fact-label">错误</span><span class="fact-value">{{ (report || status.last_report)?.errors ?? 0 }}</span></div>
      </div>
      <ul v-if="report?.dirs.some((d) => d.rotated?.length)" class="report-list">
        <li v-for="dir in report?.dirs ?? []" :key="dir.dir">
          <span class="mono">{{ dir.dir }}</span>
          <span v-if="dir.rotated?.length">{{ dir.rotated.length }} 个文件被轮转</span>
          <span v-if="dir.errors?.length" class="error-text">{{ dir.errors.join('；') }}</span>
        </li>
      </ul>
    </section>
  </template>

  <UiTypedConfirm
    v-model:visible="runConfirm"
    title="立即执行日志轮转"
    expected="立即执行"
    description="立即运行会轮转、压缩并按照保留策略删除旧归档；未到条件的文件不受影响。"
    confirm-label="执行轮转"
    :busy="running"
    danger
    @confirm="runNow"
  />
</template>

<style scoped>
.card {
  display: flex;
  flex-direction: column;
  gap: var(--sp-12);
  padding: var(--sp-16);
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-large);
  background: var(--color-bg-2);
}

.card-head {
  display: flex;
  flex-wrap: wrap;
  align-items: flex-start;
  justify-content: space-between;
  gap: var(--sp-8);
}

.card-title {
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
  border-radius: var(--border-radius-medium);
  background: var(--color-fill-1);
}

.fact-label {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.fact-value {
  font-weight: 600;
}

.form-grid {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(min(200px, 100%), 1fr));
  gap: var(--sp-12);
}

.field {
  display: flex;
  flex-direction: column;
  gap: var(--sp-4);
  font-size: var(--fs-body);
}

.switch-wrap {
  display: flex;
  align-items: center;
  min-height: var(--sp-32);
}

.actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
}

.dir-list {
  display: flex;
  flex-direction: column;
  gap: var(--sp-8);
}

.dir-row {
  display: flex;
  flex-wrap: wrap;
  align-items: baseline;
  justify-content: space-between;
  gap: var(--sp-4) var(--sp-12);
  padding: var(--sp-8) var(--sp-12);
  border-radius: var(--border-radius-medium);
  background: var(--color-fill-1);
}

.mono {
  font-family: var(--font-mono);
  word-break: break-all;
}

.report-list {
  margin: 0;
  padding-left: var(--sp-16);
  color: var(--color-text-2);
  font-size: var(--fs-hint);
}

.error-text {
  color: rgb(var(--danger-6));
}
</style>

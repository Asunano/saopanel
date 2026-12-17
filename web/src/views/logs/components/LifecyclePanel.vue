<script setup lang="ts">
// Rotation policy and its last run. The backend rotates in-process, so a
// container without systemd still has a working lifecycle; the generated
// logrotate file is only the host fallback.
import { computed, onMounted, reactive, ref } from 'vue'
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
  UiCard,
  UiDescriptions,
  UiForm,
  UiFormItem,
  UiInput,
  UiSelect,
  UiSkeleton,
  UiSwitch,
  UiTextarea,
  UiTypedConfirm,
  toast,
} from '../../../components/ui'
import { formatBytes } from '../format'
import { integerRangeError, lifecycleDirs, lifecycleDirsError } from '../lifecycleForm'

const status = ref<LogLifecycleStatus | null>(null)
const loading = ref(true)
const saving = ref(false)
const running = ref(false)
const runConfirm = ref(false)
const error = ref('')
const report = ref<LogLifecycleReport | null>(null)
const formRef = ref<InstanceType<typeof UiForm> | null>(null)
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

const rules = {
  max_size_mb: [
    {
      validator: (value: unknown, callback: (error?: string) => void) =>
        callback(integerRangeError(value, 1, 1024, '单文件阈值（MB）') || undefined),
    },
  ],
  max_age_days: [
    {
      validator: (value: unknown, callback: (error?: string) => void) =>
        callback(integerRangeError(value, 1, 3650, '保留天数') || undefined),
    },
  ],
  keep_files: [
    {
      validator: (value: unknown, callback: (error?: string) => void) =>
        callback(integerRangeError(value, 1, 100, '保留份数') || undefined),
    },
  ],
  schedule: [{ required: true, message: '请选择调度' }],
  dirs: [
    {
      validator: (value: unknown, callback: (error?: string) => void) =>
        callback(lifecycleDirsError(value) || undefined),
    },
  ],
}

// The status / last-run blocks are Arco's descriptions, not a grid of
// hand-drawn chips: same fields, the library's own label column.
const descColumns = { xs: 1, sm: 2, md: 2, lg: 2, xl: 2, xxl: 2 }

const statusFacts = computed(() => {
  const state = status.value
  if (!state) return []
  const policy = state.policy
  return [
    { label: '自动切割', value: policy.enabled ? '已启用' : '已停用' },
    { label: '调度', value: policy.schedule === 'hourly' ? '每小时' : '每日 03:20' },
    { label: '上次运行', value: formatTime(state.last_run) },
    { label: '下次运行', value: formatTime(state.next_run) },
    { label: '保留', value: `${policy.keep_files} 份 / ${policy.max_age_days} 天` },
    { label: '压缩', value: policy.compress ? 'gzip' : '不压缩' },
  ]
})

const reportFacts = computed(() => {
  const last = report.value ?? status.value?.last_report ?? null
  return [
    { label: '轮转', value: String(last?.rotated ?? 0) },
    { label: '压缩', value: String(last?.compressed ?? 0) },
    { label: '删除归档', value: String(last?.deleted ?? 0) },
    { label: '错误', value: String(last?.errors ?? 0) },
  ]
})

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
  formRef.value?.clearValidate()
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
    dirs: [...new Set(lifecycleDirs(form.dirs))],
    max_size_mb: Number(form.max_size_mb),
    max_age_days: Number(form.max_age_days),
    keep_files: Number(form.keep_files),
    compress: form.compress,
    schedule: form.schedule,
  }
}

async function save() {
  if (await formRef.value?.validate()) return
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
    <UiCard class="lifecycle-card" title="运行状态">
      <template #extra>
        <UiButton :loading="running" @click="runConfirm = true">立即执行</UiButton>
      </template>
      <div class="stack">
        <p class="hint note">
          面板内进程轮转，不依赖 systemd；采用 copytruncate 保留 nginx/php-fpm 的写入句柄。
          安装脚本另写 /etc/logrotate.d/saopanel 作为宿主机兜底。
        </p>
        <UiDescriptions :data="statusFacts" :column="descColumns" />
        <UiAlert v-if="status.last_error" type="warning" title="上次运行有错误">
          {{ status.last_error }}
        </UiAlert>
      </div>
    </UiCard>

    <UiCard class="lifecycle-card" title="策略">
      <UiForm ref="formRef" :model="form" :rules="rules" layout="vertical" @submit.prevent>
        <div class="stack">
          <div class="form-grid">
            <UiFormItem field="enabled" label="启用自动切割">
              <div class="switch-wrap"><UiSwitch v-model="form.enabled" aria-label="启用自动切割" /></div>
            </UiFormItem>
            <UiFormItem field="schedule" label="调度" required>
              <UiSelect v-model="form.schedule" :options="scheduleOptions" aria-label="调度" />
            </UiFormItem>
            <UiFormItem field="max_size_mb" label="单文件阈值（MB）" required>
              <UiInput v-model="form.max_size_mb" type="number" :input-attrs="{ inputmode: 'numeric' }" />
            </UiFormItem>
            <UiFormItem field="max_age_days" label="保留天数" required>
              <UiInput v-model="form.max_age_days" type="number" :input-attrs="{ inputmode: 'numeric' }" />
            </UiFormItem>
            <UiFormItem field="keep_files" label="保留份数" required>
              <UiInput v-model="form.keep_files" type="number" :input-attrs="{ inputmode: 'numeric' }" />
            </UiFormItem>
            <UiFormItem field="compress" label="gzip 压缩">
              <div class="switch-wrap"><UiSwitch v-model="form.compress" aria-label="gzip 压缩" /></div>
            </UiFormItem>
          </div>
          <UiFormItem field="dirs" label="目录（每行一个，必须位于面板日志根目录下）">
            <UiTextarea v-model="form.dirs" :auto-size="{ minRows: 3, maxRows: 8 }" />
          </UiFormItem>
          <div class="actions">
            <UiButton type="primary" :loading="saving" @click="save">保存策略</UiButton>
            <span class="hint">保存会写回 panel.yaml；轮转在进程内热生效，不需要重启。</span>
          </div>
        </div>
      </UiForm>
    </UiCard>

    <UiCard class="lifecycle-card" title="目录">
      <div class="dir-list">
        <div v-for="dir in status.dirs" :key="dir.dir" class="dir-row">
          <code class="mono dir-path">{{ dir.dir }}</code>
          <span class="hint">
            {{ dir.exists ? `${dir.files} 个文件 · ${formatBytes(dir.bytes)} · ${dir.archives} 个归档` : '目录不存在' }}
          </span>
        </div>
      </div>
    </UiCard>

    <UiCard v-if="report || status.last_report" class="lifecycle-card" title="上次结果">
      <div class="stack">
        <UiDescriptions :data="reportFacts" :column="descColumns" />
        <ul v-if="report?.dirs.some((d) => d.rotated?.length)" class="report-list">
          <li v-for="dir in report?.dirs ?? []" :key="dir.dir">
            <span class="mono">{{ dir.dir }}</span>
            <span v-if="dir.rotated?.length">{{ dir.rotated.length }} 个文件被轮转</span>
            <span v-if="dir.errors?.length" class="error-text">{{ dir.errors.join('；') }}</span>
          </li>
        </ul>
      </div>
    </UiCard>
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
/* The cards, their headers and the fact columns are Arco's; only the form
   labels, the directory rows and the report list are this page's own. */
.lifecycle-card {
  flex: 0 0 auto;
}

.note {
  margin: 0;
  line-height: 1.5;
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
  padding: var(--sp-8) 0;
  border-bottom: 1px solid var(--color-border-2);
}

.dir-row:last-child {
  border-bottom: 0;
}

.dir-path {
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

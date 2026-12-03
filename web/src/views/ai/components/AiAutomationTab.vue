<script setup lang="ts">
// The daily inspection is intentionally boring: one schedule, one report, no
// automatic repair. The operator can run it now without waiting for 08:00.
import { computed, onMounted, ref } from 'vue'
import { describeApiError } from '../../../errors'
import {
  UiAlert, UiButton, UiCard, UiForm, UiFormItem, UiInput, UiSelect,
  UiSkeleton, UiSwitch, UiTag, reportError, toast,
} from '../../../components/ui'
import {
  getAutomation, runAutomation, saveAutomation,
  type AutomationConfig, type AutomationRun,
} from '../../../api/aiAdmin'

const config = ref<AutomationConfig | null>(null)
const channelsText = ref('')
const loading = ref(true)
const saving = ref(false)
const running = ref(false)
const error = ref('')
const result = ref<AutomationRun | null>(null)

const hours = Array.from({ length: 24 }, (_, hour) => ({
  label: `${String(hour).padStart(2, '0')}:00`,
  value: hour,
}))
const minutes = [0, 15, 30, 45].map((minute) => ({
  label: String(minute).padStart(2, '0'),
  value: minute,
}))
const healthText: Record<string, string> = {
  ok: '正常', attention: '需关注', risk: '存在风险',
}

const lastRun = computed(() => {
  const at = config.value?.last_run_at ?? 0
  return at ? new Date(at).toLocaleString('zh-CN', { hour12: false }) : '尚未运行'
})

async function load() {
  loading.value = true
  try {
    config.value = await getAutomation()
    channelsText.value = config.value.channel_ids.join(', ')
    error.value = ''
  } catch (e) {
    error.value = describeApiError(e, '读取巡检配置失败')
  } finally {
    loading.value = false
  }
}

async function save() {
  if (!config.value || saving.value) return
  saving.value = true
  try {
    config.value = await saveAutomation({
      ...config.value,
      channel_ids: channelsText.value.split(',').map((id) => id.trim()).filter(Boolean),
    })
    channelsText.value = config.value.channel_ids.join(', ')
    toast.success('巡检配置已保存')
  } catch (e) {
    toast.error(reportError(e, '保存巡检配置失败'))
  } finally {
    saving.value = false
  }
}

async function run() {
  if (running.value) return
  running.value = true
  result.value = null
  try {
    result.value = await runAutomation()
    await load()
    toast.success(result.value.delivery.failed ? '报告已生成，部分通知失败' : '巡检完成')
  } catch (e) {
    toast.error(reportError(e, '巡检执行失败'))
  } finally {
    running.value = false
  }
}

onMounted(load)
</script>

<template>
  <div class="automation-head">
    <div>
      <h2 class="section-title">自动化</h2>
      <p class="hint">每日只读巡检，生成任务看板报告；可推送到监控模块已有的 webhook 渠道。</p>
    </div>
    <UiButton :loading="running" type="primary" @click="run">立即巡检</UiButton>
  </div>

  <UiAlert v-if="error" type="error" title="巡检配置读取失败">
    {{ error }}
    <template #action><UiButton size="small" @click="load">重试</UiButton></template>
  </UiAlert>
  <UiAlert type="warning" title="只报告，不自动修复">
    巡检只读采集健康、节点、站点、数据库、安全基线与备份状态；任何修复仍需你逐次审批。
  </UiAlert>
  <UiSkeleton v-if="loading && !config" :animation="true" />

  <div v-else-if="config" class="automation-grid">
    <UiCard :bordered="false" title="巡检计划">
      <UiForm layout="vertical">
        <UiFormItem label="启用每日巡检">
          <div class="switch-row">
            <UiSwitch v-model="config.enabled" />
            <span class="hint">关闭后只保留手动“立即巡检”</span>
          </div>
        </UiFormItem>
        <div class="time-grid">
          <UiFormItem label="小时">
            <UiSelect v-model="config.hour" :options="hours" />
          </UiFormItem>
          <UiFormItem label="分钟">
            <UiSelect v-model="config.minute" :options="minutes" />
          </UiFormItem>
        </div>
        <UiFormItem label="通知渠道 ID（逗号分隔，留空=全部已启用 webhook）">
          <UiInput v-model="channelsText" placeholder="例如 channel-1, channel-2" allow-clear />
        </UiFormItem>
      </UiForm>
      <div class="save-row">
        <span class="hint">上次运行：{{ lastRun }}</span>
        <UiButton type="primary" :loading="saving" @click="save">保存配置</UiButton>
      </div>
    </UiCard>

    <UiCard :bordered="false" title="最近一次报告">
      <div v-if="result" class="report">
        <div class="report-head">
          <UiTag :color="result.report.health === 'risk' ? 'red' : result.report.health === 'attention' ? 'orange' : 'green'">
            {{ healthText[result.report.health] ?? result.report.health }}
          </UiTag>
          <span class="hint">报告已存入任务看板 {{ result.doc_id }}</span>
        </div>
        <div class="mini-grid">
          <div><span class="mini-label">节点在线</span><strong>{{ result.report.nodes.online }}</strong></div>
          <div><span class="mini-label">站点</span><strong>{{ result.report.sites }}</strong></div>
          <div><span class="mini-label">数据库</span><strong>{{ result.report.databases }}</strong></div>
          <div><span class="mini-label">24h 备份</span><strong>{{ result.report.backups.last_24h }}</strong></div>
        </div>
        <div class="delivery">
          <span class="hint">
            通知：{{ result.delivery.delivered }}/{{ result.delivery.configured }} 成功
            <template v-if="result.delivery.failed"> · {{ result.delivery.failed }} 失败</template>
          </span>
          <span v-for="msg in result.delivery.errors ?? []" :key="msg" class="error-text">{{ msg }}</span>
        </div>
        <ul v-if="result.report.findings.length" class="findings">
          <li v-for="finding in result.report.findings" :key="finding">{{ finding }}</li>
        </ul>
        <p v-else class="hint">本次没有发现需要处理的项。</p>
      </div>
      <div v-else class="idle">
        <p class="hint">手动运行后，报告会显示在这里；每天 {{ String(config.hour).padStart(2, '0') }}:{{ String(config.minute).padStart(2, '0') }} 也会自动生成。</p>
        <p class="hint">上次报告：{{ lastRun }}</p>
      </div>
    </UiCard>
  </div>
</template>

<style scoped>
.automation-head {
  display: flex;
  flex-wrap: wrap;
  align-items: flex-start;
  justify-content: space-between;
  gap: var(--sp-12);
}

.section-title {
  margin: 0 0 var(--sp-4);
  font-size: var(--fs-section);
  font-weight: 600;
}

.hint {
  margin: 0;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.automation-grid {
  display: grid;
  grid-template-columns: minmax(0, 1fr) minmax(0, 1fr);
  gap: var(--sp-16);
  align-items: start;
}

.switch-row {
  display: flex;
  align-items: center;
  gap: var(--sp-8);
}

.time-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: var(--sp-12);
}

.save-row {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: var(--sp-8);
}

.report {
  display: flex;
  flex-direction: column;
  gap: var(--sp-12);
}

.report-head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
}

.mini-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: var(--sp-8);
}

.mini-grid > div {
  display: flex;
  flex-direction: column;
  gap: var(--sp-4);
  padding: var(--sp-8);
  border-radius: var(--border-radius-small);
  background: var(--color-fill-1);
}

.mini-label {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.delivery {
  display: flex;
  flex-direction: column;
  gap: var(--sp-4);
}

.error-text {
  color: rgb(var(--danger-6));
  font-size: var(--fs-hint);
}

.findings {
  margin: 0;
  padding-left: var(--sp-16);
  color: var(--color-text-2);
  font-size: var(--fs-hint);
  line-height: 1.7;
}

.idle {
  display: flex;
  flex-direction: column;
  gap: var(--sp-8);
}

@media (max-width: 900px) {
  .automation-grid {
    grid-template-columns: 1fr;
  }
}
</style>

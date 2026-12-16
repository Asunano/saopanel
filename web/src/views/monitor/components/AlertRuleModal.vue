<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import type { NodeView } from '../../../api'
import type {
  AlertRule,
  AlertRuleInput,
  Metric,
  NotificationChannel,
  Operator,
  Severity,
} from '../../../api/monitor'
import {
  UiAlert,
  UiButton,
  UiForm,
  UiFormItem,
  UiInput,
  UiModal,
  UiSelect,
  UiSwitch,
} from '../../../components/ui'

const props = defineProps<{
  rule?: AlertRule | null
  nodes: NodeView[]
  channels: NotificationChannel[]
  busy?: boolean
  error?: string
}>()
const visible = defineModel<boolean>('visible', { required: true })
const emit = defineEmits<{ (e: 'submit', input: AlertRuleInput): void }>()

const name = ref('')
const nodeID = ref('')
const metric = ref<Metric>('cpu')
const operator = ref<Operator>('gt')
const threshold = ref('80')
const duration = ref('60')
const severity = ref<Severity>('warning')
const channelIDs = ref<string[]>([])
const enabled = ref(true)
const localError = ref('')

// a-form requires a model. The fields are bound one by one, so the model is the object holding the
// same refs: no form item declares a `field`, so Arco never reads a value from it (it would only
// look one up by path), and the v-model bindings keep writing to the refs they always wrote to.
const form = reactive({ name, nodeID, metric, operator, threshold, duration, severity, channelIDs, enabled })

const metricOptions = [
  { label: 'CPU 使用率 (%)', value: 'cpu' },
  { label: '内存使用率 (%)', value: 'mem' },
  { label: '根盘使用率 (%)', value: 'disk' },
  { label: '1 分钟负载', value: 'load1' },
  { label: '5 分钟负载', value: 'load5' },
  { label: '15 分钟负载', value: 'load15' },
]
const operatorOptions = [
  { label: '大于 (>)', value: 'gt' },
  { label: '大于等于 (>=)', value: 'gte' },
  { label: '小于 (<)', value: 'lt' },
  { label: '小于等于 (<=)', value: 'lte' },
]
const severityOptions = [
  { label: '提示', value: 'info' },
  { label: '警告', value: 'warning' },
  { label: '严重', value: 'critical' },
]
const nodeOptions = computed(() => [
  { label: '全部在线节点', value: '' },
  ...props.nodes.map((node) => ({ label: node.name, value: node.id })),
])
const channelOptions = computed(() =>
  props.channels.map((channel) => ({
    label: channel.enabled ? channel.name : `${channel.name}（停用）`,
    value: channel.id,
  })),
)

watch([visible, () => props.rule], ([open]) => {
  if (!open) return
  localError.value = ''
  const rule = props.rule
  name.value = rule?.name ?? ''
  nodeID.value = rule?.node_id ?? ''
  metric.value = rule?.metric ?? 'cpu'
  operator.value = rule?.operator ?? 'gt'
  threshold.value = String(rule?.threshold ?? 80)
  duration.value = String(rule?.duration_sec ?? 60)
  severity.value = rule?.severity ?? 'warning'
  channelIDs.value = [...(rule?.channel_ids ?? [])]
  enabled.value = rule?.enabled ?? true
})

function submit() {
  const thresholdValue = Number(threshold.value)
  const durationValue = Number(duration.value)
  if (!name.value.trim()) {
    localError.value = '请填写规则名称'
    return
  }
  if (!Number.isFinite(thresholdValue)) {
    localError.value = '阈值必须是数字'
    return
  }
  if (!Number.isInteger(durationValue) || durationValue < 0 || durationValue > 86400) {
    localError.value = '持续时间必须是 0..86400 的整数秒'
    return
  }
  emit('submit', {
    name: name.value.trim(),
    node_id: nodeID.value || undefined,
    metric: metric.value,
    operator: operator.value,
    threshold: thresholdValue,
    duration_sec: durationValue,
    severity: severity.value,
    channel_ids: channelIDs.value,
    enabled: enabled.value,
  })
}
</script>

<template>
  <UiModal
    :visible="visible"
    :title="rule ? '编辑告警规则' : '新建告警规则'"
    :width="620"
    :footer="false"
    :mask-closable="!busy"
    @cancel="!busy && (visible = false)"
  >
    <UiAlert v-if="error || localError" type="error" title="规则无法保存">
      {{ error || localError }}
    </UiAlert>
    <UiAlert type="info">
      条件必须持续满足 duration_sec 才触发一次事件；恢复后自动标记 resolved。
    </UiAlert>
    <UiForm :model="form" layout="vertical">
      <UiFormItem label="规则名称" required>
        <UiInput v-model="name" placeholder="例如：CPU 持续高负载" :max-length="80" />
      </UiFormItem>
      <UiFormItem label="适用节点">
        <UiSelect v-model="nodeID" :options="nodeOptions" />
      </UiFormItem>
      <div class="grid">
        <UiFormItem label="指标" required>
          <UiSelect v-model="metric" :options="metricOptions" />
        </UiFormItem>
        <UiFormItem label="条件" required>
          <UiSelect v-model="operator" :options="operatorOptions" />
        </UiFormItem>
        <UiFormItem label="阈值" required>
          <UiInput v-model="threshold" type="number" />
        </UiFormItem>
        <UiFormItem label="持续秒数">
          <UiInput v-model="duration" type="number" />
        </UiFormItem>
      </div>
      <div class="grid">
        <UiFormItem label="级别">
          <UiSelect v-model="severity" :options="severityOptions" />
        </UiFormItem>
        <UiFormItem label="通知渠道">
          <UiSelect
            v-model="channelIDs"
            :options="channelOptions"
            multiple
            placeholder="可选，默认只写站内事件"
          />
        </UiFormItem>
      </div>
      <UiFormItem label="启用">
        <UiSwitch v-model="enabled" />
      </UiFormItem>
    </UiForm>
    <div class="actions">
      <UiButton :disabled="busy" @click="visible = false">取消</UiButton>
      <UiButton type="primary" :loading="busy" @click="submit">保存规则</UiButton>
    </div>
  </UiModal>
</template>

<style scoped>
.grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 0 var(--sp-16);
}

.actions {
  display: flex;
  justify-content: flex-end;
  gap: var(--sp-8);
  margin-top: var(--sp-16);
}

@media (max-width: 720px) {
  .grid {
    grid-template-columns: 1fr;
  }
}
</style>

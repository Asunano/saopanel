<script setup lang="ts">
// The firewall write surface: fixed allow/deny shape, panel preview, typed
// hostname confirmation, then a delayed change rendered by the child.
import { computed, onMounted, ref } from 'vue'
import {
  getFirewallRules,
  planFirewallRule,
  scheduleFirewallRule,
  type FirewallChange,
  type FirewallPlan,
  type FirewallResult,
  type FirewallRuleInput,
} from '../../../api/security'
import {
  UiAlert,
  UiButton,
  UiCard,
  UiDescriptions,
  UiEmpty,
  UiInput,
  UiSelect,
  UiTag,
  reportError,
  toast,
} from '../../../components/ui'
import SecurityFirewallChange from './SecurityFirewallChange.vue'

const actionOptions = [
  { label: '允许 (allow)', value: 'allow' },
  { label: '拒绝 (deny)', value: 'deny' },
]
const protoOptions = [
  { label: 'TCP', value: 'tcp' },
  { label: 'UDP', value: 'udp' },
]

const rules = ref<FirewallResult | null>(null)
const loading = ref(false)
const busy = ref(false)
const error = ref('')
const action = ref('allow')
const proto = ref('tcp')
const port = ref(443)
const source = ref('any')
const plan = ref<FirewallPlan | null>(null)
const change = ref<FirewallChange | null>(null)
const confirm = ref('')

const confirmMatches = computed(
  () => !!plan.value && confirm.value.trim().toLowerCase() === plan.value.hostname.toLowerCase(),
)
const canSchedule = computed(
  () => !!plan.value?.plan_token && confirmMatches.value && !busy.value,
)
const planRows = computed(() => {
  const p = plan.value
  if (!p) return []
  return [
    { label: '主机', value: p.hostname },
    { label: '规则', value: `${p.rule.action} ${p.rule.proto}/${p.rule.port}` },
    { label: '来源', value: p.rule.source },
    { label: '自检端口', value: p.guard_ports.join(', ') || '—' },
  ]
})

async function loadRules() {
  loading.value = true
  try {
    rules.value = await getFirewallRules()
    error.value = ''
  } catch (e) {
    error.value = reportError(e, '读取防火墙规则失败')
  } finally {
    loading.value = false
  }
}

function input(): FirewallRuleInput {
  return {
    action: action.value,
    proto: proto.value,
    port: Number(port.value),
    source: source.value.trim(),
  }
}

function validateForm() {
  const value = Number(port.value)
  if (!Number.isInteger(value) || value < 1 || value > 65535) {
    error.value = '端口必须在 1..65535'
    return false
  }
  if (!source.value.trim()) {
    error.value = 'source 不能为空；可填 any、IPv4、IPv6 或 CIDR'
    return false
  }
  return true
}

async function preview() {
  if (!validateForm() || busy.value) return
  busy.value = true
  error.value = ''
  plan.value = null
  change.value = null
  confirm.value = ''
  try {
    const res = await planFirewallRule(input())
    plan.value = res.plan ?? null
    if (!plan.value?.plan_token) error.value = 'agent 预演结果缺少 plan token'
  } catch (e) {
    error.value = reportError(e, '防火墙规则预演失败')
  } finally {
    busy.value = false
  }
}

async function schedule() {
  if (!canSchedule.value || !plan.value?.plan_token) return
  busy.value = true
  error.value = ''
  try {
    const res = await scheduleFirewallRule({
      ...input(),
      plan_token: plan.value.plan_token,
      confirm: confirm.value.trim(),
    })
    change.value = res.change ?? null
    plan.value = null
    confirm.value = ''
    toast.success('规则已调度，60 秒内可撤销')
  } catch (e) {
    error.value = reportError(e, '调度防火墙规则失败')
  } finally {
    busy.value = false
  }
}

function setChange(value: FirewallChange) {
  change.value = value
}

onMounted(loadRules)
</script>

<template>
  <UiCard title="面板管理的 ufw 规则">
    <div class="head">
      <p class="hint">
        仅管理注释为 saopanel:&lt;16 hex&gt; 的规则；不会 flush、disable 或删除无标记规则。
        需要 ufw ≥ 0.35。
      </p>
      <UiButton :loading="loading" @click="loadRules">刷新规则</UiButton>
    </div>
    <UiAlert v-if="error" type="error">{{ error }}</UiAlert>
    <UiAlert v-if="rules && !rules.available" type="warning" title="ufw 当前不可写">
      {{ rules.reason_code || 'firewall_unavailable' }} · {{ rules.reason }}
    </UiAlert>
    <UiAlert v-else-if="rules" type="success">
      {{ rules.hostname }} · {{ rules.backend }} · {{ rules.rules.length }} 条受管规则
    </UiAlert>
    <UiAlert v-for="warning in rules?.warnings || []" :key="warning" type="warning">
      {{ warning }}
    </UiAlert>
    <UiEmpty
      v-if="rules && rules.available && rules.rules.length === 0"
      description="暂无 saopanel 标记规则"
    />
    <div v-else class="rule-list">
      <article v-for="rule in rules?.rules || []" :key="`${rule.number}-${rule.id}`" class="rule">
        <div class="rule-head">
          <UiTag size="small"># {{ rule.number }}</UiTag>
          <strong class="mono">saopanel:{{ rule.id }}</strong>
        </div>
        <span>{{ rule.action }} {{ rule.proto }}/{{ rule.port }} · 来源 {{ rule.source }}</span>
      </article>
    </div>

    <div class="form">
      <div class="grid">
        <label class="field">
          <span>动作</span>
          <UiSelect v-model="action" :options="actionOptions" aria-label="动作" />
        </label>
        <label class="field">
          <span>协议</span>
          <UiSelect v-model="proto" :options="protoOptions" aria-label="协议" />
        </label>
        <label class="field">
          <span>端口</span>
          <UiInput v-model.number="port" type="number" :input-attrs="{ min: 1, max: 65535 }" />
        </label>
        <label class="field">
          <span>来源</span>
          <UiInput v-model="source" placeholder="any / 192.0.2.10 / 10.0.0.0/8 / 2001:db8::/32" />
        </label>
      </div>
      <div class="actions">
        <UiButton :loading="busy" @click="preview">预演计划</UiButton>
      </div>
    </div>

    <template v-if="plan">
      <UiDescriptions :data="planRows" :column="{ xs: 1, sm: 2, md: 2, lg: 3, xl: 3, xxl: 3 }" />
      <ol class="steps">
        <li v-for="step in plan.steps" :key="step">{{ step }}</li>
      </ol>
      <UiAlert v-for="warning in plan.warnings || []" :key="warning" type="warning">
        {{ warning }}
      </UiAlert>
      <label class="field">
        <span>输入主机名确认：<span class="mono">{{ plan.hostname }}</span></span>
        <UiInput v-model="confirm" :placeholder="plan.hostname" autocomplete="off" />
      </label>
      <div class="actions">
        <UiButton
          type="primary"
          status="danger"
          :loading="busy"
          :disabled="!canSchedule"
          @click="schedule"
        >
          调度（60 秒后生效）
        </UiButton>
      </div>
    </template>

    <SecurityFirewallChange
      v-if="change"
      :change="change"
      @changed="setChange"
      @reload="loadRules"
    />
  </UiCard>
</template>

<style scoped>
.form,
.field,
.rule-list,
.steps {
  display: flex;
  flex-direction: column;
  gap: var(--sp-8);
}

.head,
.actions,
.rule-head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
}

.head {
  justify-content: space-between;
}

.grid {
  display: grid;
  grid-template-columns: 1fr;
  gap: var(--sp-12);
}

.field span {
  color: var(--color-text-2);
  font-size: var(--fs-hint);
}

.rule {
  padding-bottom: var(--sp-8);
  border-bottom: 1px solid var(--color-border-2);
}

.rule:last-child {
  padding-bottom: 0;
  border-bottom: 0;
}

.steps {
  margin: 0;
  padding-left: var(--sp-16);
}

.actions {
  justify-content: flex-end;
}

.hint {
  margin: 0;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

@media (min-width: 720px) {
  .grid {
    grid-template-columns: repeat(4, 1fr);
  }
}
</style>

<script setup lang="ts">
// Host runtime detection is read-only. Adoption is a three-stage flow:
// detect → preview (dry-run) → apply/rollback with a hostname confirmation.
import { computed, onMounted, ref, watch } from 'vue'
import {
  applyNginxTakeover,
  describeTakeoverError,
  getTakeoverRuntimes,
  previewNginxTakeover,
  type NginxAdoptResult,
  type RuntimeDetectResult,
  type RuntimeStatus,
} from '../../../api/takeover'
import {
  EmptyState,
  StatusTag,
  UiAlert,
  UiButton,
  UiCard,
  UiSkeleton,
  toast,
  type StatusTone,
} from '../../../components/ui'
import TakeoverApplyStep from '../../takeover/components/TakeoverApplyStep.vue'
import TakeoverPlanStep from '../../takeover/components/TakeoverPlanStep.vue'
import TakeoverRail from '../../takeover/components/TakeoverRail.vue'
import TakeoverStepper from '../../takeover/components/TakeoverStepper.vue'

const props = defineProps<{ admin: boolean }>()

const runtimeOrder = ['nginx', 'php-fpm', 'mariadb', 'postgresql', 'redis'] as const
const runtimeLabels: Record<string, string> = {
  nginx: 'Nginx',
  'php-fpm': 'PHP-FPM',
  mariadb: 'MariaDB',
  postgresql: 'PostgreSQL',
  redis: 'Redis',
}

const data = ref<RuntimeDetectResult | null>(null)
const loading = ref(false)
const error = ref('')
const probedAt = ref('')
const plan = ref<NginxAdoptResult | null>(null)
const previewing = ref(false)
const previewError = ref('')
const applying = ref(false)
const applyError = ref('')
const confirm = ref('')

const cards = computed(() =>
  runtimeOrder.map((name) => ({
    name,
    label: runtimeLabels[name],
    runtime: data.value?.runtimes.find((item) => item.name === name) ?? null,
  })),
)
const nginx = computed(
  () => data.value?.runtimes.find((item) => item.name === 'nginx') ?? null,
)
const nginxManaged = computed(() => !!nginx.value?.managed_by_panel)
const nginxAvailable = computed(() => !!nginx.value?.available)
const availableCount = computed(
  () => data.value?.runtimes.filter((runtime) => runtime.available).length ?? 0,
)
const canAdopt = computed(
  () => props.admin && nginxAvailable.value && !nginxManaged.value && !loading.value,
)
const step = computed(() => {
  if (plan.value?.applied || plan.value?.rolled_back || plan.value?.state === 'failed') return 3
  if (plan.value) return 2
  if (data.value) return 1
  return 0
})
const stateText = computed(() => {
  const current = plan.value
  if (current) {
    if (current.applied) return '已接管'
    if (current.rolled_back) return '已自动回滚'
    if (current.state === 'failed') return '应用失败'
    if (current.state === 'pending') return '待应用'
    if (current.state === 'unavailable') return '不可用'
    return current.state || '计划已生成'
  }
  if (loading.value) return '探测中'
  if (nginxManaged.value) return '面板已管理'
  if (nginxAvailable.value) return '待接管'
  if (data.value) return '未检测到 Nginx'
  return '待探测'
})
const stateTone = computed<StatusTone>(() => {
  const current = plan.value
  if (current) {
    if (current.applied) return 'success'
    if (current.rolled_back) return 'warning'
    if (current.state === 'failed') return 'danger'
    if (current.state === 'pending') return 'warning'
    return 'neutral'
  }
  if (loading.value) return 'info'
  if (nginxManaged.value) return 'success'
  if (nginxAvailable.value) return 'info'
  return 'neutral'
})
const canApply = computed(
  () =>
    !!plan.value &&
    plan.value.changed &&
    !!plan.value.plan_token &&
    !plan.value.applied &&
    !plan.value.rolled_back &&
    !applying.value &&
    confirm.value.trim().toLowerCase() === plan.value.hostname.toLowerCase(),
)

function runtimeTone(runtime: RuntimeStatus | null): StatusTone {
  return runtime?.available ? 'success' : 'neutral'
}

function unitTone(state?: string): StatusTone {
  if (state === 'active') return 'success'
  if (state === 'failed') return 'danger'
  return 'neutral'
}

function unitSummary(runtime: RuntimeStatus): string {
  const units = runtime.units ?? []
  if (units.length === 0) return '未发现 systemd unit'
  return units
    .map((unit) => `${unit.name}: ${unit.active_state || unit.load_state || 'unknown'}`)
    .join(' · ')
}

async function load(resetPlan = false) {
  if (!props.admin || loading.value || applying.value) return
  if (resetPlan) {
    plan.value = null
    confirm.value = ''
    previewError.value = ''
    applyError.value = ''
  }
  loading.value = true
  error.value = ''
  try {
    data.value = await getTakeoverRuntimes()
    probedAt.value = new Date().toLocaleTimeString('zh-CN', { hour12: false })
  } catch (e) {
    error.value = describeTakeoverError(e)
  } finally {
    loading.value = false
  }
}

async function preview() {
  if (!canAdopt.value || previewing.value) return
  previewing.value = true
  previewError.value = ''
  applyError.value = ''
  try {
    plan.value = await previewNginxTakeover()
    confirm.value = ''
  } catch (e) {
    plan.value = null
    confirm.value = ''
    previewError.value = describeTakeoverError(e)
  } finally {
    previewing.value = false
  }
}

async function apply() {
  if (!canApply.value || !plan.value?.plan_token || applying.value) return
  applying.value = true
  applyError.value = ''
  try {
    plan.value = await applyNginxTakeover(plan.value.plan_token, confirm.value.trim())
    confirm.value = ''
    toast.success('Nginx 接管已应用')
    void load(false)
  } catch (e) {
    applyError.value = describeTakeoverError(e)
    if (plan.value) plan.value = { ...plan.value, plan_token: '' }
  } finally {
    applying.value = false
  }
}

onMounted(() => {
  if (props.admin) void load()
})

watch(
  () => props.admin,
  (admin) => {
    if (admin && !data.value && !loading.value) void load()
  },
)
</script>

<template>
  <UiAlert v-if="!admin" type="info" title="仅管理员可查看和操作">
    当前账号没有管理员权限。宿主运行时探测与 Nginx 接管都会读取或修改宿主状态，因此只对管理员开放；
    页面其他系统信息不受影响。
  </UiAlert>

  <template v-else>
    <div class="takeover-bar">
      <div class="takeover-summary">
        <StatusTag :tone="stateTone" :text="stateText" dot />
        <span class="hint">
          探测于 {{ probedAt || '—' }} · 发现 {{ availableCount }} 个可用组件
        </span>
      </div>
      <UiButton :loading="loading" :disabled="applying" @click="load(true)">重新探测</UiButton>
    </div>

    <TakeoverStepper :active="step" />

    <div class="takeover-grid">
      <div class="takeover-main">
        <UiCard :bordered="false">
          <div class="section-head">
            <div>
              <h2 class="section-title">1 检测宿主运行时</h2>
              <p class="hint">
                通过节点 root agent 固定工具只读探测 systemd、版本与配置路径；不接受任意命令、
                路径或二进制参数。
              </p>
            </div>
          </div>

          <UiAlert v-if="error && data" type="error" title="宿主运行时刷新失败">
            {{ error }}
            <template #action>
              <UiButton size="small" @click="load(true)">重试</UiButton>
            </template>
          </UiAlert>

          <UiSkeleton v-if="loading && !data" :animation="true" />
          <EmptyState
            v-else-if="error && !data"
            kind="error"
            title="宿主运行时探测失败"
            :reason="error"
            next="确认节点 agent 在线后重试；已有探测结果不会被清空。"
            cta="重新探测"
            @action="load(true)"
          />
          <EmptyState
            v-else-if="!data"
            kind="empty"
            title="尚未探测宿主运行时"
            reason="检测阶段会读取 systemd、Nginx/PHP/MariaDB/PostgreSQL/Redis 版本与配置路径。"
            next="点击“重新探测”开始；探测只读，不会修改宿主。"
            cta="开始探测"
            @action="load(true)"
          />
          <template v-else>
            <div class="systemd-row">
              <StatusTag
                :tone="data.systemd ? 'success' : 'warning'"
                :text="data.systemd ? 'systemd 可用' : 'systemd 不可用'"
                dot
              />
              <span v-if="data.systemd_code" class="mono hint">{{ data.systemd_code }}</span>
              <span class="hint">
                {{
                  data.systemd
                    ? 'unit 状态来自宿主 systemd。'
                    : '没有 systemd 时仍可检查二进制与配置路径，但不能读取 unit 状态。'
                }}
              </span>
            </div>

            <div class="runtime-grid">
              <article v-for="card in cards" :key="card.name" class="runtime-card">
                <div class="runtime-head">
                  <strong>{{ card.label }}</strong>
                  <StatusTag
                    :tone="runtimeTone(card.runtime)"
                    :text="card.runtime?.available ? '可用' : '不可用'"
                  />
                  <StatusTag
                    v-if="card.runtime"
                    :tone="card.runtime.managed_by_panel ? 'info' : 'warning'"
                    :text="card.runtime.managed_by_panel ? '面板已管理' : '面板未接管'"
                  />
                </div>

                <p v-if="!card.runtime" class="hint">本次探测未返回此运行时。</p>
                <template v-else>
                  <div class="fact">
                    <span class="fact-label">版本</span>
                    <span class="fact-value">
                      {{ card.runtime.version || '—' }}
                      <span v-if="card.runtime.version_code" class="mono hint">
                        {{ card.runtime.version_code }}
                      </span>
                    </span>
                  </div>
                  <div v-if="card.runtime.binary" class="fact">
                    <span class="fact-label">二进制</span>
                    <code class="fact-value path">{{ card.runtime.binary }}</code>
                  </div>
                  <div class="fact">
                    <span class="fact-label">systemd</span>
                    <span class="fact-value">{{ unitSummary(card.runtime) }}</span>
                  </div>
                  <div v-if="card.runtime.units?.length" class="unit-list">
                    <div v-for="unit in card.runtime.units" :key="unit.name" class="unit-row">
                      <span class="mono">{{ unit.name }}</span>
                      <StatusTag
                        :tone="unitTone(unit.active_state)"
                        :text="unit.active_state || unit.load_state || 'unknown'"
                      />
                      <span v-if="unit.fragment_path" class="path hint">{{ unit.fragment_path }}</span>
                    </div>
                  </div>
                  <div class="config-list">
                    <span class="fact-label">配置路径</span>
                    <div
                      v-for="item in card.runtime.config_paths || []"
                      :key="item.path"
                      class="config-row"
                    >
                      <code class="path">{{ item.path }}</code>
                      <StatusTag
                        :tone="item.exists ? 'success' : 'danger'"
                        :text="item.exists ? '存在' : '缺失'"
                      />
                    </div>
                    <span v-if="!card.runtime.config_paths?.length" class="hint">
                      未返回配置路径。
                    </span>
                  </div>
                </template>
              </article>
            </div>

            <UiAlert v-if="nginxManaged" type="success">
              面板已管理，无需接管。重新探测可确认当前状态。
            </UiAlert>
            <UiAlert v-else-if="!nginxAvailable" type="info" title="未检测到可用的 Nginx">
              安装或启动 Nginx 后点击“重新探测”，再进入预演。预演步骤会显示完整空态。
            </UiAlert>
            <UiAlert v-else type="warning" title="Nginx 尚未由面板管理">
              在“预演”步骤生成只读计划；只有输入主机名并拿到有效 plan token 后才会写入。
            </UiAlert>
          </template>
        </UiCard>

        <TakeoverPlanStep
          :plan="plan"
          :previewing="previewing"
          :error="previewError"
          :can-preview="canAdopt"
          :probed="!!data"
          :nginx-available="nginxAvailable"
          :nginx-managed="nginxManaged"
          :state-text="stateText"
          :state-tone="stateTone"
          @preview="preview"
        />

        <TakeoverApplyStep
          v-model:confirm="confirm"
          :plan="plan"
          :busy="applying"
          :error="applyError"
          :can-apply="canApply"
          @apply="apply"
        />
      </div>

      <TakeoverRail
        :data="data"
        :plan="plan"
        :state-text="stateText"
        :state-tone="stateTone"
        :probed-at="probedAt"
        :available-count="availableCount"
        :nginx-available="nginxAvailable"
        :nginx-managed="nginxManaged"
        :step="step"
      />
    </div>
  </template>
</template>

<style scoped src="./HostTakeover.css"></style>

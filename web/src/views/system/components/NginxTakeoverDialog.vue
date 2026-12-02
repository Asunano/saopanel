<script setup lang="ts">
// Nginx adoption is a two-step operation: agent dry-run first, then apply with
// the returned plan token and the hostname as the typed confirmation.
import { computed, ref, watch } from 'vue'
import {
  applyNginxTakeover,
  describeTakeoverError,
  previewNginxTakeover,
  type NginxAdoptResult,
} from '../../../api/takeover'
import {
  UiAlert,
  UiButton,
  UiDescriptions,
  UiInput,
  UiModal,
  UiTag,
  toast,
} from '../../../components/ui'

const props = defineProps<{ visible: boolean }>()
const emit = defineEmits<{
  (e: 'update:visible', value: boolean): void
  (e: 'applied'): void
}>()

const result = ref<NginxAdoptResult | null>(null)
const busy = ref(false)
const error = ref('')
const confirm = ref('')

const confirmMatches = computed(
  () =>
    !!result.value &&
    confirm.value.trim().toLowerCase() === result.value.hostname.toLowerCase(),
)
const canApply = computed(
  () =>
    !!result.value &&
    result.value.changed &&
    !!result.value.plan_token &&
    confirmMatches.value &&
    !result.value.rolled_back &&
    !busy.value,
)
const stateText = computed(() => {
  const state = result.value?.state
  if (state === 'adopted') return '已接管'
  if (state === 'pending') return '待应用'
  if (state === 'unavailable') return '不可用'
  if (state === 'failed') return '失败'
  return state || '未知'
})
const stateColour = computed(() => {
  const state = result.value?.state
  if (state === 'adopted') return 'green'
  if (state === 'pending') return 'orange'
  if (state === 'failed' || state === 'unavailable') return 'red'
  return 'gray'
})
const planRows = computed(() => {
  const p = result.value
  if (!p) return []
  return [
    { label: '主机', value: p.hostname || '—' },
    { label: '状态', value: stateText.value },
    {
      label: 'Nginx',
      value: [p.nginx_bin, p.nginx_version].filter(Boolean).join(' · ') || '—',
    },
    { label: '主配置', value: p.conf_path || '—' },
    { label: 'Include', value: p.include_path || '—' },
    {
      label: '软链',
      value: p.symlink_path
        ? `${p.symlink_path} → ${p.symlink_target || '—'}`
        : p.symlink_ok
          ? '已就绪'
          : '未配置',
    },
    { label: '宿主 include', value: p.host_include ? '已存在' : '未发现' },
    { label: '面板管理', value: p.managed_by_panel ? '是' : '否' },
    { label: '计划变更', value: p.changed ? 'changed: true' : 'changed: false' },
    { label: '备份目标', value: p.backup_target || '—' },
    { label: '配置校验', value: p.body_ok ? '正常' : '待处理' },
  ]
})

function reset() {
  result.value = null
  confirm.value = ''
  error.value = ''
}

function close() {
  if (!busy.value) emit('update:visible', false)
}

async function preview() {
  if (busy.value) return
  busy.value = true
  error.value = ''
  result.value = null
  confirm.value = ''
  try {
    result.value = await previewNginxTakeover()
  } catch (e) {
    error.value = describeTakeoverError(e)
  } finally {
    busy.value = false
  }
}

async function apply() {
  if (!canApply.value || !result.value?.plan_token) return
  busy.value = true
  error.value = ''
  try {
    result.value = await applyNginxTakeover(
      result.value.plan_token,
      confirm.value.trim(),
    )
    confirm.value = ''
    toast.success('Nginx 接管已应用')
    emit('applied')
  } catch (e) {
    error.value = describeTakeoverError(e)
  } finally {
    busy.value = false
  }
}

function boolText(value: boolean): string {
  return value ? 'true' : 'false'
}

watch(
  () => props.visible,
  (visible) => {
    if (visible) void preview()
    else reset()
  },
)
</script>

<template>
  <UiModal :visible="visible" title="接管 Nginx" :width="820" :footer="false" @cancel="close">
    <div class="form">
      <div class="dialog-head">
        <p class="hint">
          当前步骤是 agent 预演：只读取配置并生成计划，不会写入宿主文件。应用需要输入页面显示的主机名。
        </p>
        <UiTag v-if="result" :color="stateColour" size="small">{{ stateText }}</UiTag>
      </div>

      <UiAlert v-if="error" type="error" title="Nginx 接管失败">
        {{ error }}
      </UiAlert>
      <div v-if="busy && !result" class="hint">正在向 agent 请求 Nginx 接管预演…</div>

      <template v-if="result">
        <UiDescriptions
          :data="planRows"
          :column="{ xs: 1, sm: 1, md: 2, lg: 2, xl: 2, xxl: 2 }"
        />

        <UiAlert
          v-for="(warning, index) in result.warnings || []"
          :key="`${index}-${warning}`"
          type="warning"
        >
          {{ warning }}
        </UiAlert>

        <div v-if="result.steps?.length" class="block">
          <strong>执行步骤</strong>
          <ol class="steps">
            <li v-for="step in result.steps" :key="step">{{ step }}</li>
          </ol>
        </div>

        <div v-if="result.diff" class="block">
          <div class="block-head">
            <strong>配置差异</strong>
            <span class="hint">预演 diff 仅供核对，应用前不会写入。</span>
          </div>
          <pre class="scroll-pre mono">{{ result.diff }}</pre>
        </div>
        <UiAlert v-else-if="result.changed" type="warning">
          agent 报告需要变更，但没有返回 diff；请结合主配置与步骤核对后再决定是否应用。
        </UiAlert>

        <div v-if="result.applied" class="block">
          <UiAlert type="success" title="接管已应用">
            applied: {{ boolText(result.applied) }} · reloaded: {{ boolText(result.reloaded) }} ·
            rolled_back: {{ boolText(result.rolled_back) }}
          </UiAlert>
          <div v-if="result.test_output" class="block">
            <strong>nginx -t 输出</strong>
            <pre class="scroll-pre mono">{{ result.test_output }}</pre>
          </div>
          <div v-if="result.reload_output" class="block">
            <strong>reload 输出</strong>
            <pre class="scroll-pre mono">{{ result.reload_output }}</pre>
          </div>
        </div>
        <UiAlert v-else-if="result.rolled_back" type="warning" title="配置已回滚">
          applied: {{ boolText(result.applied) }} · reloaded: {{ boolText(result.reloaded) }} ·
          rolled_back: {{ boolText(result.rolled_back) }}。请检查下面的输出并确认宿主配置完好。
        </UiAlert>
        <UiAlert v-else-if="!result.changed" type="info">
          预演没有发现需要变更的配置，无需应用。
        </UiAlert>

        <div v-if="result.changed && !result.applied && !result.rolled_back" class="field">
          <label>
            输入主机名确认：<span class="mono">{{ result.hostname }}</span>
          </label>
          <UiInput v-model="confirm" :placeholder="result.hostname" autocomplete="off" />
          <span class="hint">只有完全一致且预演返回 plan token 时，“应用接管”按钮才会启用。</span>
        </div>
        <UiAlert
          v-if="result.changed && !result.plan_token && !result.applied && !result.rolled_back"
          type="warning"
        >
          预演结果缺少 plan token，当前不能应用；请重新预演。
        </UiAlert>
      </template>
    </div>

    <div class="actions">
      <UiButton :disabled="busy" @click="close">关闭</UiButton>
      <UiButton :loading="busy" @click="preview">重新预演</UiButton>
      <UiButton
        v-if="result?.changed && !result.applied && !result.rolled_back"
        type="primary"
        status="danger"
        :loading="busy"
        :disabled="!canApply"
        @click="apply"
      >
        应用接管
      </UiButton>
    </div>
  </UiModal>
</template>

<style scoped>
.form,
.block,
.field,
.steps {
  display: flex;
  flex-direction: column;
  gap: var(--sp-8);
}

.form {
  min-width: 0;
}

.dialog-head,
.block-head,
.actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
}

.dialog-head,
.block-head {
  justify-content: space-between;
}

.dialog-head .hint,
.block-head .hint {
  margin: 0;
}

.steps {
  margin: 0;
  padding-left: var(--sp-16);
}

.field {
  gap: var(--sp-4);
}

.field label {
  color: var(--color-text-2);
  font-size: var(--fs-hint);
}

.scroll-pre {
  box-sizing: border-box;
  width: 100%;
  max-width: 100%;
  max-height: var(--size-260);
  margin: 0;
  padding: var(--sp-12);
  overflow: auto;
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-large);
  background: var(--color-fill-1);
  font-size: var(--fs-hint);
  white-space: pre;
}

.actions {
  justify-content: flex-end;
  margin-top: var(--sp-16);
}

.mono {
  font-family: var(--font-mono);
}

.hint {
  margin: 0;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}
</style>

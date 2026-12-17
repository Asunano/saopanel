<script setup lang="ts">
// The system-takeover tab. It is separate from the management-backend switch
// on purpose: this one changes the host. The operator must pick one of the
// capability's targets, preview the plan (a read-shaped POST), then type the
// exact "TAKE OVER <target>" phrase before the destructive apply. Nothing runs
// on open, and the result is painted from the response only.
import { computed, ref, watch } from 'vue'
import {
  previewFirewallTakeover,
  takeOverFirewall,
  type FirewallCapabilities,
  type FirewallTakeoverPreview,
  type FirewallTakeoverResult,
} from '../../../api/security'
import {
  UiAlert,
  UiButton,
  UiCheckbox,
  UiInput,
  UiSelect,
  UiSkeleton,
} from '../../../components/ui'
import { describeApiError } from '../../../errors'
import {
  firewallTakeoverView,
  takeoverApplyBlocked,
  takeoverApplyPayload,
  takeoverLabel,
  takeoverOutcome,
  takeoverPreviewPayload,
  takeoverPreviewView,
} from '../firewall-takeover'
import FirewallTakeoverPreviewView from './FirewallTakeoverPreviewView.vue'
import FirewallTakeoverResultView from './FirewallTakeoverResultView.vue'

const props = defineProps<{
  capabilities: FirewallCapabilities | null
  capError: string
}>()
const emit = defineEmits<{
  (e: 'applied', result: FirewallTakeoverResult): void
  (e: 'busy', value: boolean): void
}>()

const target = ref('')
const includeAll = ref(false)
const typed = ref('')
const previewBusy = ref(false)
const applyBusy = ref(false)
const previewError = ref('')
const applyError = ref('')
const preview = ref<FirewallTakeoverPreview | null>(null)
const result = ref<FirewallTakeoverResult | null>(null)

watch([previewBusy, applyBusy], ([previewing, applying]) => emit('busy', previewing || applying))

const view = computed(() => firewallTakeoverView(props.capabilities, props.capError, target.value))
const options = computed(() => view.value.options)
const previewModel = computed(() => takeoverPreviewView(preview.value))
const blocked = computed(() => takeoverApplyBlocked(view.value, previewModel.value, typed.value))
const outcome = computed(() => (result.value ? takeoverOutcome(result.value) : null))
const canPreview = computed(() => view.value.canPreview && !previewBusy.value && !applyBusy.value)

watch([target, includeAll], () => {
  // A plan for one target is not a plan for another; never leave a stale
  // preview that the apply button could act on.
  preview.value = null
  previewError.value = ''
  applyError.value = ''
  typed.value = ''
})

// The probe is re-read after every write, so a capability change can also
// invalidate the target list a preview was built from.
watch(
  () => props.capabilities,
  () => {
    if (!preview.value) return
    preview.value = null
    typed.value = ''
  },
)

function reasonFor(value: string): string {
  return view.value.options.find((option) => option.value === value)?.note ?? ''
}

async function runPreview() {
  if (!canPreview.value) return
  previewBusy.value = true
  previewError.value = ''
  preview.value = null
  try {
    preview.value = await previewFirewallTakeover(
      takeoverPreviewPayload(target.value, includeAll.value),
    )
  } catch (e) {
    previewError.value = describeApiError(e, '系统接管预览失败；没有写入主机')
  } finally {
    previewBusy.value = false
  }
}

async function apply() {
  if (!view.value.target || applyBusy.value || previewBusy.value) return
  if (blocked.value) {
    applyError.value = blocked.value
    return
  }
  applyBusy.value = true
  applyError.value = ''
  try {
    const body = takeoverApplyPayload(props.capabilities, target.value, includeAll.value)
    const applied = await takeOverFirewall(body)
    result.value = applied
    // The plan just executed; a second apply must start from a fresh preview
    // of the host as it is now.
    preview.value = null
    typed.value = ''
    emit('applied', applied)
  } catch (e) {
    applyError.value = describeApiError(e, '系统接管失败')
  } finally {
    applyBusy.value = false
  }
}
</script>

<template>
  <div class="stack">
    <UiAlert type="warning" title="系统接管会改写主机防火墙">
      {{ view.destructive }}
    </UiAlert>
    <UiAlert v-if="view.previewReason" type="warning" title="系统接管不可用">
      {{ view.previewReason }}
    </UiAlert>
    <UiAlert v-if="previewError" type="error" title="预览未完成">{{ previewError }}</UiAlert>

    <label class="field">
      <span>接管目标（必须显式选择，不会自动推断）</span>
      <UiSelect
        v-model="target"
        :options="options"
        :disabled="previewBusy || applyBusy"
        placeholder="选择目标后端"
        aria-label="接管目标（必须显式选择，不会自动推断）"
      />
      <small v-if="reasonFor(target)" class="hint">{{ reasonFor(target) }}</small>
      <small v-else-if="options.length === 0" class="hint">
        后端能力没有 takeover_targets；接管目标不会被猜测。
      </small>
    </label>

    <UiCheckbox v-model="includeAll" :disabled="previewBusy || applyBusy">
      include_all：同时复制活跃源后端上的未标记规则（只复制，不删除、不改写源规则）
    </UiCheckbox>

    <div class="inline">
      <UiButton :loading="previewBusy" :disabled="!canPreview" @click="runPreview">
        生成预览（只读，不改主机）
      </UiButton>
      <span class="hint">{{ view.guardNote }}</span>
    </div>

    <UiSkeleton v-if="previewBusy" :animation="true" />
    <FirewallTakeoverPreviewView
      v-if="preview && !previewBusy"
      :preview="preview"
      :model="previewModel"
    />

    <label class="field">
      <span>
        输入 <code class="mono">{{ view.expected || '（能力未公布确认短语）' }}</code> 确认接管
        <template v-if="view.target">（目标 {{ takeoverLabel(view.target) }}）</template>
      </span>
      <UiInput
        v-model="typed"
        :placeholder="view.expected"
        autocomplete="off"
        :disabled="applyBusy || previewBusy || !preview"
        @keyup.enter="apply"
      />
    </label>

    <UiAlert v-if="applyError" type="error" title="接管未完成">{{ applyError }}</UiAlert>

    <div class="actions">
      <UiButton
        type="primary"
        status="danger"
        :loading="applyBusy"
        :disabled="!!blocked || applyBusy"
        :title="blocked"
        @click="apply"
      >
        执行系统接管
      </UiButton>
      <span v-if="blocked" class="hint" role="status">{{ blocked }}</span>
    </div>

    <FirewallTakeoverResultView v-if="result && outcome" :result="result" :outcome="outcome" />
  </div>
</template>

<style scoped>
.stack {
  display: flex;
  flex-direction: column;
  gap: var(--sp-12);
}

.field {
  display: flex;
  min-width: 0;
  flex-direction: column;
  gap: var(--sp-4);
}

.field > span {
  color: var(--color-text-2);
  font-size: var(--fs-hint);
}

.inline {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
}

.actions {
  display: flex;
  justify-content: flex-end;
}

.hint {
  margin: 0;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

code {
  font-family: var(--font-mono);
}
</style>

<script setup lang="ts">
// Add or replace one panel-managed rule group. The backend has no PUT: a
// replacement deletes the old marker group and adds a new one. That is not
// atomic, so the dialog says so and asks for the typed group id before it
// starts; a failed add never claims the old rule still exists.
import { computed, reactive, ref, watch } from 'vue'
import {
  addFirewallRule,
  deleteFirewallRule,
  type FirewallCapabilities,
  type FirewallInventory,
} from '../../../api/security'
import { UiAlert, UiButton, UiForm, UiFormItem, UiInput, UiModal, UiSelect, UiTextarea, reportError, toast } from '../../../components/ui'
import { describeApiError } from '../../../errors'
import {
  MAX_EXPANSION,
  NOTE_MAX,
  actionOptionsFor,
  backendCapability,
  directionOptionsFor,
  expansionRows,
  familyOptionsFor,
  previewRuleDraft,
  protocolOptionsFor,
  actionSelectOptions,
  directionSelectOptions,
  familySelectOptions,
  protocolSelectOptions,
  ruleBackendSelectOptions,
  ruleFormRules,
  ruleRequest,
  type FirewallRuleDraft,
  type ManagedRuleGroup,
} from '../firewall-write'

const props = defineProps<{
  visible: boolean
  inventory: FirewallInventory
  capabilities: FirewallCapabilities
  backend: string
  editing: ManagedRuleGroup | null
}>()
const emit = defineEmits<{
  (e: 'update:visible', value: boolean): void
  (e: 'saved'): void
  (e: 'changed'): void
}>()

// Options come from the capability probe, not a fixed list: a backend the
// probe does not advertise is not offered, and family/direction/action/protocol
// choices shrink to what the probe and that backend can express.
const draft = reactive<FirewallRuleDraft>({
  backend: 'iptables',
  family: 'ipv4',
  direction: 'in',
  action: 'allow',
  protocol: 'tcp',
  ports: '',
  sources: '',
  note: '',
})

const backendOptions = computed(() => ruleBackendSelectOptions(props.capabilities))
const protocolOptions = computed(() => protocolSelectOptions(props.capabilities))
const actionOptions = computed(() => actionSelectOptions(props.capabilities))
const directionOptions = computed(() =>
  directionSelectOptions(props.capabilities, draft.backend),
)
const familyOptions = computed(() => familySelectOptions(props.capabilities, draft.backend))
const backendView = computed(() => backendCapability(props.capabilities, draft.backend))

const formRef = ref<InstanceType<typeof UiForm> | null>(null)
const rules = ruleFormRules(draft)
const busy = ref(false)
const error = ref('')
const typed = ref('')
const oldDeleted = ref(false)

const isEdit = computed(() => Boolean(props.editing))
const title = computed(() => (isEdit.value ? '修改端口规则' : '添加端口规则'))
const expected = computed(() => props.editing?.id ?? '')
const maxExpansion = computed(() => props.capabilities.max_expansion || MAX_EXPANSION)
const preview = computed(() =>
  previewRuleDraft(draft, {
    maxExpansion: maxExpansion.value,
    dockerPorts: props.inventory.docker_ports,
    capabilities: props.capabilities,
  }),
)
const rows = computed(() => expansionRows(draft, preview.value, 16))
const canSubmit = computed(
  () =>
    backendOptions.value.length > 0 &&
    !busy.value &&
    (!isEdit.value || oldDeleted.value || typed.value.trim() === expected.value),
)

function reset() {
  const group = props.editing
  const available = backendOptions.value
  const wanted = group?.backend.split(' / ')[0] || props.backend
  draft.backend =
    available.find((option) => option.value === wanted)?.value ?? available[0]?.value ?? ''
  const families = familyOptionsFor(props.capabilities, draft.backend)
  const wantedFamily =
    group && group.families.includes('ipv4') && group.families.includes('ipv6')
      ? 'both'
      : group?.families[0] || 'ipv4'
  draft.family = families.includes(wantedFamily) ? wantedFamily : families[0] ?? 'ipv4'
  const directions = directionOptionsFor(props.capabilities, draft.backend)
  const wantedDirection = group && group.direction !== 'mixed' ? group.direction : 'in'
  draft.direction = directions.includes(wantedDirection) ? wantedDirection : directions[0] ?? 'in'
  const actions = actionOptionsFor(props.capabilities)
  const wantedAction = group && group.action !== 'mixed' ? group.action : 'allow'
  draft.action = actions.includes(wantedAction) ? wantedAction : actions[0] ?? 'allow'
  const protocols = protocolOptionsFor(props.capabilities)
  const wantedProtocol = group && group.protocol !== 'mixed' ? group.protocol : 'tcp'
  draft.protocol = protocols.includes(wantedProtocol) ? wantedProtocol : protocols[0] ?? 'tcp'
  draft.ports = group?.ports.join(',') ?? ''
  draft.sources = group?.sources.join(', ') ?? ''
  draft.note = group?.note ?? ''
  busy.value = false
  error.value = ''
  typed.value = ''
  oldDeleted.value = false
  void formRef.value?.clearValidate()
}

watch(
  () => draft.backend,
  () => {
    const families = familyOptions.value.map((option) => option.value)
    if (!families.includes(draft.family)) draft.family = families[0] ?? 'ipv4'
    const directions = directionOptions.value.map((option) => option.value)
    if (!directions.includes(draft.direction)) draft.direction = directions[0] ?? 'in'
  },
)

watch(
  () => draft.protocol,
  (protocol) => {
    if (protocol === 'icmp' || protocol === 'all') draft.ports = ''
  },
)

watch(
  () => props.visible,
  (visible) => {
    if (visible) reset()
  },
)

function close() {
  if (busy.value) return
  emit('update:visible', false)
}

async function submit() {
  if (busy.value) return
  if (await formRef.value?.validate()) return
  if (!canSubmit.value || !preview.value.valid) return
  busy.value = true
  error.value = ''
  try {
    if (props.editing && !oldDeleted.value) {
      await deleteFirewallRule(props.editing.id, typed.value.trim())
      oldDeleted.value = true
      emit('changed')
    }
    const result = await addFirewallRule(ruleRequest(draft))
    if (!result.persist.saved) {
      toast.warning(`规则已生效，但未持久化：${result.persist.detail || '保存失败'}`)
    } else {
      toast.success(`已写入 ${result.count} 条规则（${result.marker}）`)
    }
    emit('saved')
    emit('update:visible', false)
  } catch (e) {
    error.value = describeApiError(
      e,
      oldDeleted.value && !isEdit.value
        ? '写入新规则失败'
        : isEdit.value && oldDeleted.value
          ? '旧规则已删除，新规则未写入'
          : '规则写入失败',
    )
    reportError(e)
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <UiModal :visible="visible" :title="title" :width="720" :busy="busy" @cancel="close">
    <UiAlert v-if="isEdit" type="warning" title="修改 = 删除旧规则组 + 新增">
      后端没有 PUT；替换不是原子操作。旧规则删除后若新增失败，旧规则不会自动恢复。
      输入规则 ID <code class="mono">{{ expected }}</code> 后才允许开始。
    </UiAlert>
    <UiAlert v-if="error" type="error" title="操作失败">{{ error }}</UiAlert>
    <UiAlert type="info">
      规则写入所选管理后端：firewalld 写专用 policy，nftables 写专用 inet saopanel 表；
      切换系统生效后端属于 P13-4，不在此对话框发生。
    </UiAlert>
    <UiAlert v-if="backendOptions.length === 0" type="warning">
      当前后端能力没有可写的规则后端；添加按钮保持禁用，不会把请求发给未声明的后端。
    </UiAlert>
    <UiAlert v-else-if="backendView.ruleReason" type="warning" title="该后端不可写">
      {{ backendView.ruleReason }}
    </UiAlert>
    <UiAlert
      v-for="notice in backendView.warnings"
      :key="notice"
      type="warning"
      :title="`${backendView.label} 能力边界`"
    >
      {{ notice }}
    </UiAlert>

    <UiForm ref="formRef" :model="draft" :rules="rules" layout="vertical" @submit.prevent>
      <div class="grid">
        <UiFormItem field="backend" label="后端" required>
          <UiSelect v-model="draft.backend" :options="backendOptions" aria-label="后端" />
        </UiFormItem>
        <UiFormItem field="protocol" label="协议" required>
          <UiSelect v-model="draft.protocol" :options="protocolOptions" aria-label="协议" />
        </UiFormItem>
        <UiFormItem
          field="ports"
          label="端口"
          :required="draft.protocol !== 'icmp' && draft.protocol !== 'all'"
        >
          <UiInput
            v-model="draft.ports"
            :disabled="draft.protocol === 'icmp' || draft.protocol === 'all'"
            placeholder="80,443,8000-8010"
            autocomplete="off"
          />
          <small class="hint">TCP/UDP 必填；范围按一个端口项计。</small>
        </UiFormItem>
        <UiFormItem field="action" label="策略" required>
          <UiSelect v-model="draft.action" :options="actionOptions" aria-label="策略" />
        </UiFormItem>
        <UiFormItem field="direction" label="方向" required>
          <UiSelect v-model="draft.direction" :options="directionOptions" aria-label="方向" />
        </UiFormItem>
        <UiFormItem field="family" label="地址族" required>
          <UiSelect v-model="draft.family" :options="familyOptions" aria-label="地址族" />
        </UiFormItem>
        <UiFormItem field="sources" label="来源" class="span-2">
          <UiTextarea v-model="draft.sources" :auto-size="{ minRows: 2, maxRows: 4 }" placeholder="留空 = 所有 IP；可填 10.0.0.0/8，2001:db8::/32，逗号或换行分隔" />
          <small class="hint">多来源会展开为规则组；IPv4/IPv6 必须与地址族匹配。</small>
        </UiFormItem>
        <UiFormItem field="note" label="备注" class="span-2">
          <UiInput v-model="draft.note" :max-length="NOTE_MAX" show-word-limit placeholder="例如 web / ssh" />
          <small class="hint">最多 200 字符 / 200 UTF-8 字节；不能包含引号、反斜杠、控制字符或 saopanel: 前缀。</small>
        </UiFormItem>
      </div>
    </UiForm>

    <UiAlert v-for="warning in preview.warnings" :key="warning" type="warning">{{ warning }}</UiAlert>
    <UiAlert v-if="preview.error" type="error" title="无法写入">{{ preview.error }}</UiAlert>

    <section v-if="preview.valid" class="preview">
      <header class="preview-head">
        <strong>展开预览</strong>
        <span class="hint">{{ preview.count }} / {{ preview.maxExpansion }} 条</span>
      </header>
      <ul class="preview-list mono">
        <li v-for="row in rows" :key="row">{{ row }}</li>
      </ul>
      <p v-if="preview.count > rows.length" class="hint">
        还有 {{ preview.count - rows.length }} 条未逐条列出。
      </p>
      <p class="hint">标记 <code>saopanel:&lt;16 hex&gt;</code> 只用于面板归属；备注同时写入后端注释。</p>
    </section>

    <label v-if="isEdit && !oldDeleted" class="field confirm">
      <span>输入规则 ID <code class="mono">{{ expected }}</code> 确认替换</span>
      <UiInput v-model="typed" :placeholder="expected" autocomplete="off" :disabled="busy" />
    </label>

    <template #footer>
      <div class="actions">
        <UiButton :disabled="busy" @click="close">取消</UiButton>
        <UiButton type="primary" :status="isEdit ? 'danger' : 'normal'" :loading="busy" :disabled="!canSubmit" @click="submit">
          {{ isEdit ? '确认替换' : '添加规则' }}
        </UiButton>
      </div>
    </template>
  </UiModal>
</template>

<style scoped>
.grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: var(--sp-12);
  margin-top: var(--sp-12);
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

.span-2 {
  grid-column: span 2;
}

.confirm {
  margin-top: var(--sp-16);
}

.preview {
  margin-top: var(--sp-16);
  padding: var(--sp-12);
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-medium);
}

.preview-head {
  display: flex;
  flex-wrap: wrap;
  align-items: baseline;
  justify-content: space-between;
  gap: var(--sp-8);
}

.preview-list {
  max-height: 180px;
  margin: var(--sp-8) 0;
  padding-left: var(--sp-16);
  overflow: auto;
  color: var(--color-text-2);
  font-size: var(--fs-hint);
}

.hint {
  margin: 0;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.mono {
  font-family: var(--font-mono);
}

.actions {
  display: flex;
  justify-content: flex-end;
  gap: var(--sp-8);
  margin-top: var(--sp-24);
}

@media (max-width: 720px) {
  .grid {
    grid-template-columns: 1fr;
  }

  .span-2 {
    grid-column: span 1;
  }
}
</style>

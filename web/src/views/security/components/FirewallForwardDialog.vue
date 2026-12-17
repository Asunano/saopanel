<script setup lang="ts">
// Add one DNAT/port-forward group for iptables, ip6tables or nftables. UFW and
// firewalld are deliberately absent: the backend rejects them, so the dialog
// never offers them. The backend response reports the current ip_forward value;
// the panel displays it and never changes it.
import { computed, reactive, ref, watch } from 'vue'
import { addFirewallForward, type FirewallCapabilities } from '../../../api/security'
import { UiAlert, UiButton, UiCheckbox, UiForm, UiFormItem, UiInput, UiModal, UiSelect, reportError, toast } from '../../../components/ui'
import { describeApiError } from '../../../errors'
import {
  NOTE_MAX,
  backendCapability,
  familyOptionLabel,
  forwardBackendOptions,
  forwardFamilies,
  forwardFormRules,
  forwardRequest,
  previewForwardDraft,
  protocolOptionLabel,
  type FirewallForwardDraft,
} from '../firewall-write'

const props = defineProps<{
  visible: boolean
  capabilities: FirewallCapabilities
}>()
const emit = defineEmits<{
  (e: 'update:visible', value: boolean): void
  (e: 'saved'): void
}>()

const draft = reactive<FirewallForwardDraft>({
  backend: 'iptables',
  family: 'ipv4',
  protocol: 'tcp',
  public_port: '',
  destination_ip: '',
  destination_port: '',
  forward_rule: true,
  note: '',
})
const backendOptions = computed(() =>
  forwardBackendOptions(props.capabilities).map((capability) => ({
    label: capability.label,
    value: capability.backend,
  })),
)
const protocolOptions = computed(() =>
  ['tcp', 'udp']
    .filter((value) => props.capabilities.protocols.includes(value))
    .map((value) => ({ label: protocolOptionLabel(value), value })),
)
const familyOptions = computed(() =>
  forwardFamilies(draft.backend, props.capabilities).map((value) => ({
    label: familyOptionLabel(value),
    value,
  })),
)
const backendView = computed(() => backendCapability(props.capabilities, draft.backend))
const formRef = ref<InstanceType<typeof UiForm> | null>(null)
const rules = forwardFormRules(draft)
const busy = ref(false)
const error = ref('')
const preview = computed(() =>
  previewForwardDraft(draft, {
    maxExpansion: props.capabilities.max_expansion,
    capabilities: props.capabilities,
  }),
)

function reset() {
  draft.backend = backendOptions.value[0]?.value ?? ''
  draft.family = forwardFamilies(draft.backend, props.capabilities)[0] ?? 'ipv4'
  draft.protocol = props.capabilities.protocols.includes('tcp') ? 'tcp' : 'udp'
  draft.public_port = ''
  draft.destination_ip = ''
  draft.destination_port = ''
  draft.forward_rule = true
  draft.note = ''
  busy.value = false
  error.value = ''
  void formRef.value?.clearValidate()
}

watch(
  () => draft.backend,
  () => {
    const families = familyOptions.value.map((option) => option.value)
    if (!families.includes(draft.family)) draft.family = families[0] ?? 'ipv4'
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
  if (!preview.value.valid) return
  busy.value = true
  error.value = ''
  try {
    const result = await addFirewallForward(forwardRequest(draft))
    const warnings: string[] = []
    if (!result.ip_forward) {
      warnings.push('ip_forward=0，DNAT 已写入但转发不会生效')
    }
    if (!result.persist.saved) {
      warnings.push(`未持久化：${result.persist.detail || '保存失败'}`)
    }
    if (warnings.length) {
      toast.warning(warnings.join('；'))
    } else {
      toast.success(`已写入 ${result.count} 条转发规则（${result.marker}）`)
    }
    emit('saved')
    emit('update:visible', false)
  } catch (e) {
    error.value = describeApiError(e, '写入端口转发失败')
    reportError(e)
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <UiModal :visible="visible" title="添加端口转发" :width="640" :busy="busy" @cancel="close">
    <UiAlert type="warning" title="DNAT 只管理面板标记规则">
      不会修改默认 FORWARD 策略，也不会修改 Docker 的 NAT 链；ip_forward 只读取、不自动开启。
    </UiAlert>
    <UiAlert type="info" title="可用的 DNAT 后端">
      iptables（IPv4）、ip6tables（IPv6）、nftables（IPv4/IPv6）；firewalld 与 UFW 不支持 DNAT，
      服务端会返回 firewall_backend_unsupported。
    </UiAlert>
    <UiAlert v-if="error" type="error" title="操作失败">{{ error }}</UiAlert>
    <UiAlert v-if="backendOptions.length === 0" type="warning">
      当前后端能力没有 iptables / ip6tables / nftables，无法添加端口转发。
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
        <UiFormItem field="family" label="地址族" required>
          <UiSelect v-model="draft.family" :options="familyOptions" aria-label="地址族" />
        </UiFormItem>
        <UiFormItem field="protocol" label="协议" required>
          <UiSelect v-model="draft.protocol" :options="protocolOptions" aria-label="协议" />
        </UiFormItem>
        <UiFormItem field="public_port" label="公网端口" required>
          <UiInput v-model="draft.public_port" type="number" :input-attrs="{ min: 1, max: 65535 }" placeholder="8080" />
        </UiFormItem>
        <UiFormItem field="destination_ip" label="目标 IP" required>
          <UiInput v-model="draft.destination_ip" :placeholder="draft.family === 'ipv6' ? '2001:db8::10' : '10.0.0.5'" autocomplete="off" />
        </UiFormItem>
        <UiFormItem field="destination_port" label="目标端口" required>
          <UiInput v-model="draft.destination_port" type="number" :input-attrs="{ min: 1, max: 65535 }" placeholder="80" />
        </UiFormItem>
        <UiFormItem field="note" label="备注" class="span-2">
          <UiInput v-model="draft.note" :max-length="NOTE_MAX" show-word-limit placeholder="例如 web" />
          <small class="hint">最多 200 字符 / 200 UTF-8 字节；不能包含引号、反斜杠、控制字符或 saopanel: 前缀。</small>
        </UiFormItem>
        <div class="checkbox span-2">
          <UiCheckbox v-model="draft.forward_rule">同时添加 FORWARD 接受规则（同 marker）</UiCheckbox>
        </div>
      </div>
    </UiForm>

    <UiAlert v-for="warning in preview.warnings" :key="warning" type="warning">{{ warning }}</UiAlert>
    <UiAlert v-if="preview.error" type="error" title="无法写入">{{ preview.error }}</UiAlert>

    <template #footer>
      <div class="actions">
        <UiButton :disabled="busy" @click="close">取消</UiButton>
        <UiButton type="primary" :loading="busy" :disabled="busy || backendOptions.length === 0" @click="submit">添加转发</UiButton>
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

.checkbox {
  display: flex;
  align-items: center;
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

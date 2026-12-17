<script setup lang="ts">
// Import is a two-step operation: parse the downloaded JSON locally, ask the
// agent for a read-only preview, then submit the same document with the
// capability's typed confirm. DNAT forward groups are now real writes on
// iptables/ip6tables/nftables, and adopt_unmanaged turns an exported unmanaged
// iptables row into a panel rule. Both are opt-in; the preview lists exactly
// what the agent will and will not do.
import { computed, ref, watch } from 'vue'
import {
  importFirewallRules,
  previewFirewallImport,
  type FirewallCapabilities,
  type FirewallImportPreviewResult,
  type FirewallImportResult,
} from '../../../api/security'
import { UiAlert, UiButton, UiCheckbox, UiInput, UiModal, UiSkeleton } from '../../../components/ui'
import { describeApiError } from '../../../errors'
import {
  IMPORT_MAX_BYTES,
  confirmPhrase,
  type FirewallImportDoc,
  importPayload,
  importPreviewBlocked,
  parseImportDocument,
} from '../firewall-ops'
import FirewallImportPreview from './FirewallImportPreview.vue'

const props = defineProps<{
  visible: boolean
  capabilities: FirewallCapabilities | null
  reason: string
}>()
const emit = defineEmits<{
  (e: 'update:visible', value: boolean): void
  (e: 'imported', result: FirewallImportResult): void
}>()

const fileInput = ref<HTMLInputElement | null>(null)
const fileName = ref('')
const doc = ref<FirewallImportDoc | null>(null)
const preview = ref<FirewallImportPreviewResult | null>(null)
const adoptUnmanaged = ref(false)
const typed = ref('')
const previewBusy = ref(false)
const applyBusy = ref(false)
const error = ref('')

const expected = computed(() => confirmPhrase(props.capabilities, 'import'))
const limits = computed(() => ({
  maxGroups: props.capabilities?.max_import_groups,
  maxRules: props.capabilities?.max_import_rules,
}))
const blocked = computed(() => {
  if (props.reason) return props.reason
  if (!doc.value) return '请选择导出的 JSON 文件'
  if (!preview.value) return '请先读取预览'
  return importPreviewBlocked(preview.value)
})
const canApply = computed(
  () =>
    !!preview.value?.valid &&
    !!expected.value &&
    typed.value.trim() === expected.value &&
    !applyBusy.value &&
    !previewBusy.value &&
    !blocked.value,
)
const meta = computed(() => {
  if (!doc.value) return ''
  return `${fileName.value} · ${doc.value.rules.length} 条规则 / ${
    doc.value.forwards?.length ?? 0
  } 条转发${doc.value.include_all ? ' · include_all' : ''}${
    adoptUnmanaged.value ? ' · adopt_unmanaged' : ''
  }`
})

watch(
  () => props.visible,
  (visible) => {
    if (!visible) return
    fileName.value = ''
    doc.value = null
    preview.value = null
    adoptUnmanaged.value = false
    typed.value = ''
    error.value = ''
    previewBusy.value = false
    applyBusy.value = false
  },
)

// adopt_unmanaged changes what the agent would do, so the old preview is no
// longer a preview of this request.
watch(adoptUnmanaged, () => {
  preview.value = null
  typed.value = ''
  error.value = ''
})

function close() {
  if (!previewBusy.value && !applyBusy.value) emit('update:visible', false)
}

async function pickFile(event: Event) {
  const input = event.target as HTMLInputElement
  const file = input.files?.[0]
  if (!file) return
  fileName.value = file.name
  doc.value = null
  preview.value = null
  typed.value = ''
  error.value = ''
  if (file.size > IMPORT_MAX_BYTES) {
    error.value = `文件 ${Math.round(file.size / 1024)} KiB 超过 ${IMPORT_MAX_BYTES / 1024} KiB 上限`
    return
  }
  const parsed = parseImportDocument(await file.text(), limits.value)
  if (!parsed.doc) {
    error.value = parsed.error
    return
  }
  doc.value = parsed.doc
  await runPreview()
}

function payload(confirm = '') {
  if (!doc.value) return null
  return importPayload(doc.value, confirm, false, adoptUnmanaged.value)
}

async function runPreview() {
  const body = payload()
  if (!body || !expected.value) return
  previewBusy.value = true
  error.value = ''
  preview.value = null
  try {
    preview.value = await previewFirewallImport(body)
  } catch (e) {
    error.value = describeApiError(e, '导入预览失败；没有写入主机')
  } finally {
    previewBusy.value = false
  }
}

async function apply() {
  const body = payload(expected.value)
  if (!canApply.value || !body) return
  applyBusy.value = true
  error.value = ''
  try {
    const result = await importFirewallRules(body)
    emit('imported', result)
  } catch (e) {
    error.value = describeApiError(e, '导入防火墙规则失败')
  } finally {
    applyBusy.value = false
  }
}
</script>

<template>
  <UiModal
    :visible="visible"
    title="导入防火墙规则"
    :width="960"
    :busy="previewBusy || applyBusy"
    @cancel="close"
  >
    <div class="stack">
      <UiAlert type="info" title="saopanel-firewall/v1 · 标记规则 + DNAT 转发 + 可选接管">
        先预览，再输入 <code>{{ expected || '（能力未公布确认短语）' }}</code> 应用。面板标记规则按原
        marker 导入；DNAT 转发在 iptables / ip6tables / nftables 上真正写入；勾选 adopt_unmanaged
        时，preview 中列出的可接管未管理规则会变成面板规则（仅 iptables/ip6tables filter
        INPUT/OUTPUT）。其余行只读跳过，不会被静默丢弃。
      </UiAlert>
      <UiAlert v-if="reason" type="warning" title="导入不可用">{{ reason }}</UiAlert>
      <UiAlert v-if="error" type="error" title="导入未完成">{{ error }}</UiAlert>

      <label class="field">
        <span>选择导出的 JSON 文件</span>
        <input
          ref="fileInput"
          type="file"
          accept=".json,application/json"
          :disabled="previewBusy || applyBusy"
          @change="pickFile"
        />
        <small class="hint">
          客户端只做闭合格式与大小检查（≤512 KiB）；逐行校验、冲突和后端支持由服务端 preview 决定。
          <template v-if="meta"> {{ meta }}</template>
        </small>
      </label>

      <UiCheckbox v-model="adoptUnmanaged" :disabled="previewBusy || applyBusy">
        adopt_unmanaged：把可接管的未管理规则接管为面板规则（导出需要 include_all=true）
      </UiCheckbox>

      <UiSkeleton v-if="previewBusy" :animation="true" />
      <FirewallImportPreview
        v-if="preview && !previewBusy"
        :preview="preview"
        :blocked="blocked"
      />

      <label v-if="preview" class="field">
        <span>输入 <code class="mono">{{ expected }}</code> 确认</span>
        <UiInput
          v-model="typed"
          :placeholder="expected"
          autocomplete="off"
          :disabled="applyBusy"
        />
      </label>

      <p v-if="blocked" class="hint" role="status">{{ blocked }}</p>
    </div>
    <template #footer>
      <div class="actions">
        <UiButton :disabled="previewBusy || applyBusy" @click="close">取消</UiButton>
        <UiButton
          :disabled="!doc || previewBusy || applyBusy"
          :loading="previewBusy"
          @click="runPreview"
        >
          重新预览
        </UiButton>
        <UiButton
          type="primary"
          status="danger"
          :loading="applyBusy"
          :disabled="!canApply"
          :title="blocked || (expected ? '' : '后端没有公布导入确认短语')"
          @click="apply"
        >
          导入规则
        </UiButton>
      </div>
    </template>
  </UiModal>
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

.actions {
  display: flex;
  flex-wrap: wrap;
  justify-content: flex-end;
  gap: var(--sp-8);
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

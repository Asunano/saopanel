<script setup lang="ts">
// Export downloads the backend's own document. The page never builds a rule
// list from memory: the JSON comes from GET /export, and a failed request means
// no file and no success toast.
import { computed, ref, watch } from 'vue'
import { getFirewallExport, type FirewallExportDoc } from '../../../api/security'
import {
  UiAlert,
  UiButton,
  UiCheckbox,
  UiModal,
  UiTag,
  toast,
} from '../../../components/ui'
import { describeApiError } from '../../../errors'
import { exportFileName, exportSummary } from '../firewall-ops'

const props = defineProps<{
  visible: boolean
}>()
const emit = defineEmits<{
  (e: 'update:visible', value: boolean): void
}>()

const includeAll = ref(false)
const loading = ref(false)
const error = ref('')
const doc = ref<FirewallExportDoc | null>(null)
const downloaded = ref(false)
const summary = computed(() => (doc.value ? exportSummary(doc.value) : null))
const warnings = computed(() => doc.value?.warnings ?? [])

watch(includeAll, () => {
  doc.value = null
  downloaded.value = false
})

watch(
  () => props.visible,
  (visible) => {
    if (!visible) return
    includeAll.value = false
    loading.value = false
    error.value = ''
    doc.value = null
    downloaded.value = false
  },
)

function close() {
  if (!loading.value) emit('update:visible', false)
}

function saveFile(value: FirewallExportDoc): void {
  const blob = new Blob([JSON.stringify(value, null, 2)], { type: 'application/json' })
  const url = URL.createObjectURL(blob)
  const anchor = document.createElement('a')
  anchor.href = url
  anchor.download = exportFileName(value)
  anchor.click()
  setTimeout(() => URL.revokeObjectURL(url), 0)
}

async function download() {
  if (loading.value) return
  loading.value = true
  error.value = ''
  downloaded.value = false
  try {
    const result = await getFirewallExport(includeAll.value)
    doc.value = result
    saveFile(result)
    downloaded.value = true
    toast.success(`已导出 ${result.rules.length} 条规则、${result.forwards.length} 条转发`)
  } catch (e) {
    doc.value = null
    error.value = describeApiError(e, '导出防火墙规则失败')
  } finally {
    loading.value = false
  }
}
</script>

<template>
  <UiModal
    :visible="visible"
    title="导出防火墙规则"
    :width="620"
    :busy="loading"
    @cancel="close"
  >
    <div class="stack">
      <UiAlert type="info" title="saopanel-firewall/v1">
        导出由后端重新读取主机后生成，不包含密钥、环境变量、argv 或任意文件路径。
        默认只导出带 <code>saopanel:&lt;16 hex&gt;</code> 标记的面板规则。
      </UiAlert>
      <UiAlert v-if="error" type="error" title="导出失败">{{ error }}</UiAlert>

      <div class="check">
        <UiCheckbox v-model="includeAll" :disabled="loading">
          同时导出未管理规则（只读，导入时仍会跳过）
        </UiCheckbox>
      </div>
      <p class="hint">
        转发（DNAT）会导出，但本版本不支持导入；导入预览会列为 unsupported，不会静默丢弃。
      </p>

      <div v-if="summary" class="summary">
        <UiTag size="small" color="green">{{ `规则 ${summary.rules}` }}</UiTag>
        <UiTag size="small" color="arcoblue">{{ `受管 ${summary.managed}` }}</UiTag>
        <UiTag size="small" color="gray">{{ `未管理 ${summary.unmanaged}` }}</UiTag>
        <UiTag size="small" color="gray">{{ `转发 ${summary.forwards}` }}</UiTag>
        <UiTag size="small" color="gray">{{ summary.ping }}</UiTag>
        <span class="hint mono">{{ exportFileName(doc) }}</span>
      </div>
      <UiAlert
        v-if="downloaded"
        type="success"
        title="文件已交给浏览器下载"
      >
        文件名与内容都来自本次响应；如果浏览器拦截下载，请允许本站下载后重试。
      </UiAlert>
      <UiAlert v-for="(warning, index) in warnings" :key="`${index}-${warning}`" type="warning">
        {{ warning }}
      </UiAlert>

    </div>
    <template #footer>
      <div class="actions">
        <UiButton :disabled="loading" @click="close">关闭</UiButton>
        <UiButton type="primary" :loading="loading" @click="download">
          {{ downloaded ? '再次下载' : '下载 JSON' }}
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

.check {
  display: flex;
  align-items: center;
}

.summary,
.actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-4) var(--sp-8);
}

.actions {
  justify-content: flex-end;
}

.hint {
  margin: 0;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.mono {
  font-family: var(--font-mono);
}

code {
  font-family: var(--font-mono);
}
</style>

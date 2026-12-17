<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { UiAlert, UiButton, UiFormItem, UiPopconfirm, UiSelect, reportError, toast } from '../../../components/ui'
import {
  getSiteVersion,
  listSiteVersions,
  restoreSiteVersion,
  SiteError,
  type Site,
  type SiteVersionMeta,
} from '../../../api/site'
import { currentMeta, diffLines, formatDate, statusText, type DiffLine } from '../format'
import PreviewDialog from './PreviewDialog.vue'

const props = defineProps<{ site: Site }>()
const emit = defineEmits<{ (e: 'restored', site: Site): void }>()

const versions = ref<SiteVersionMeta[]>([])
const currentConf = ref('')
const selectedConf = ref('')
const selectedVersion = ref(0)
const diff = ref<DiffLine[]>([])
const loading = ref(true)
const restoring = ref(false)
const previewOpen = ref(false)
const previewTitle = ref('')
const previewConf = ref('')
const previewSha = ref('')

const current = computed(() => currentMeta(versions.value, props.site.version))
const selected = computed(() => versions.value.find((v) => v.version === selectedVersion.value))
const choices = computed(() =>
  versions.value
    .filter((v) => v.version !== props.site.version)
    .map((v) => ({ label: `v${v.version} · ${statusText[v.status]}`, value: v.version })),
)

async function load() {
  loading.value = true
  try {
    const list = await listSiteVersions(props.site.id)
    versions.value = list.versions
    const currentVersion = await getSiteVersion(props.site.id, props.site.version)
    currentConf.value = currentVersion.conf
    const next = list.versions.find((v) => v.version !== props.site.version)
    selectedVersion.value = next?.version ?? 0
    await loadSelected()
  } catch (e) {
    reportError(e)
  } finally {
    loading.value = false
  }
}

async function loadSelected() {
  if (!selectedVersion.value) {
    selectedConf.value = ''
    diff.value = []
    return
  }
  const version = await getSiteVersion(props.site.id, selectedVersion.value)
  selectedConf.value = version.conf
  diff.value = diffLines(version.conf, currentConf.value)
}

async function choose(value: unknown) {
  selectedVersion.value = Number(value)
  try {
    await loadSelected()
  } catch (e) {
    reportError(e)
  }
}

function showCurrent() {
  previewTitle.value = `当前配置 v${props.site.version}`
  previewConf.value = currentConf.value
  previewSha.value = current.value?.sha256 ?? ''
  previewOpen.value = true
}

function showSelected() {
  previewTitle.value = `版本 v${selectedVersion.value}`
  previewConf.value = selectedConf.value
  previewSha.value = selected.value?.sha256 ?? ''
  previewOpen.value = true
}

async function restore() {
  restoring.value = true
  try {
    const res = await restoreSiteVersion(props.site.id, selectedVersion.value)
    toast.success(`已恢复到 v${selectedVersion.value}，新版本 v${res.site.version}`)
    emit('restored', res.site)
    await load()
  } catch (e) {
    reportError(e)
  } finally {
    restoring.value = false
  }
}

onMounted(load)
watch(() => props.site.version, load)
</script>

<template>
  <div class="config">
    <UiAlert type="warning">
      仅恢复配置字节，不恢复站点行字段。域名、root、runtime 等保持当前值。
    </UiAlert>
    <div class="facts">
      <span>当前版本 <strong>v{{ site.version }}</strong></span>
      <span>sha256 <code>{{ current?.sha256 || '—' }}</code></span>
      <span>提交于 {{ formatDate(current?.committed_at) }}</span>
      <UiButton size="small" @click="showCurrent">查看当前配置</UiButton>
    </div>

    <div class="compare">
      <div class="row">
        <UiFormItem label="与旧版本比较" class="compare-field">
          <UiSelect
            :model-value="selectedVersion"
            :options="choices"
            :disabled="loading || choices.length === 0"
            placeholder="没有可比较的旧版本"
            aria-label="选择要比较的旧版本"
            @change="choose"
          />
        </UiFormItem>
        <UiButton size="small" :disabled="!selectedVersion" @click="showSelected">查看该版本</UiButton>
        <UiPopconfirm
          content="仅恢复配置字节，不恢复站点行字段；会生成新版本，继续？"
          @ok="restore"
        >
          <UiButton size="small" status="warning" :loading="restoring" :disabled="!selectedVersion">
            恢复该版本
          </UiButton>
        </UiPopconfirm>
      </div>
      <p v-if="!selectedVersion" class="hint">还没有旧版本可比较。</p>
      <div v-else class="diff">
        <div v-for="(line, index) in diff" :key="index" class="line" :class="line.kind">
          <span class="mark">{{ line.kind === 'add' ? '+' : line.kind === 'del' ? '-' : ' ' }}</span>
          <code>{{ line.text || ' ' }}</code>
        </div>
      </div>
    </div>

    <PreviewDialog v-model:visible="previewOpen" :title="previewTitle" :conf="previewConf" :sha="previewSha" />
  </div>
</template>

<style scoped>
.config {
  display: flex;
  flex-direction: column;
  gap: var(--sp-16);
}

.facts,
.row {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8) var(--sp-16);
  font-size: var(--fs-hint);
}

.compare-field {
  margin-bottom: 0;
}

.compare {
  display: flex;
  flex-direction: column;
  gap: var(--sp-8);
}

.diff {
  max-height: var(--size-420);
  overflow: auto;
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-medium);
  font-family: var(--font-mono);
  font-size: var(--fs-hint);
  animation: diff-in 0.18s ease both;
}

@keyframes diff-in {
  from {
    opacity: 0;
  }

  to {
    opacity: 1;
  }
}

@media (prefers-reduced-motion: reduce) {
  .diff {
    animation: none;
  }
}

.line {
  display: flex;
  gap: var(--sp-8);
  padding: var(--sp-4) var(--sp-8);
  white-space: pre-wrap;
}

.line.add {
  background: rgb(var(--success-1));
}

.line.del {
  background: rgb(var(--danger-1));
}

.mark {
  width: var(--sp-12);
  flex: none;
}

.hint {
  color: var(--color-text-3);
}

</style>

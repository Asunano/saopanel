<script setup lang="ts">
// Import one project bundle. The state machine lives in useBundleImport; this
// file is the dialog: file picker, upload progress with cancel, the password
// prompt for an encrypted archive, the manifest/conflict preview, and the
// restore answer.
import { ref, watch } from 'vue'
import {
  UiAlert,
  UiButton,
  UiInputPassword,
  UiModal,
  UiProgress,
  UiTag,
} from '../../../components/ui'
import { formatBytes } from '../format'
import { type BundleRestoreOptions, useBundleImport } from '../useBundleImport'
import BackupManifestPreview from './BackupManifestPreview.vue'
import BackupRestoreForm from './BackupRestoreForm.vue'
import BackupRestoreResult from './BackupRestoreResult.vue'

const visible = defineModel<boolean>('visible', { required: true })
const emit = defineEmits<{ (e: 'restored'): void }>()

const {
  phase,
  percent,
  error,
  status,
  manifest,
  conflicts,
  password,
  passwordError,
  result,
  outcome,
  file,
  busy,
  pending,
  pickFile,
  submitPassword,
  restore,
  retry,
  cancelUpload,
  reset,
  abandon,
} = useBundleImport({ onRestored: () => emit('restored') })

const fileInput = ref<HTMLInputElement | null>(null)

watch(visible, (open) => {
  if (!open) {
    abandon()
    return
  }
  // A validated session survives a close (looking at the project list must not
  // cost the upload); a finished or failed one starts clean.
  const keep =
    phase.value === 'password' || phase.value === 'ready' || phase.value === 'conflict'
  if (!keep) reset()
})

function pick(event: Event) {
  const input = event.target as HTMLInputElement
  const chosen = input.files?.[0]
  input.value = ''
  if (!chosen || busy.value) return
  void pickFile(chosen)
}

function submitRestore(opts: BundleRestoreOptions) {
  void restore(opts)
}
</script>

<template>
  <UiModal
    :visible="visible"
    title="导入项目包"
    :width="720"
    :footer="false"
    :mask-closable="!busy"
    @cancel="!busy && (visible = false)"
  >
    <UiAlert type="info" title="从项目备份包恢复">
      归档先分片上传到节点暂存目录，由节点校验（格式、SHA256、条目、磁盘余量）后才允许恢复。
      恢复不会拉取镜像，也不会覆盖已存在的项目目录、卷或 bind。
    </UiAlert>

    <UiAlert v-if="error" type="error" title="操作失败">{{ error }}</UiAlert>

    <div class="file-line">
      <span class="hint">
        {{
          file
            ? `${file.name} · ${formatBytes(file.size)}`
            : '支持面板导出的 .tar.gz / .tgz / 加密的 .tar.gz.enc'
        }}
      </span>
      <UiTag v-if="status?.encrypted" size="small" color="orange">加密归档</UiTag>
      <UiTag v-if="phase === 'ready'" size="small" color="green">已校验</UiTag>
    </div>

    <div v-if="phase === 'staging'" class="upload">
      <!-- Arco's percent is a 0–1 ratio; the upload reports 0–100. -->
      <UiProgress
        :percent="Math.min(1, Math.max(0, percent / 100))"
        :show-text="false"
        size="large"
      />
      <div class="upload-line">
        <span aria-live="polite">正在上传归档：{{ percent }}%</span>
        <UiButton size="small" @click="cancelUpload">取消上传</UiButton>
      </div>
    </div>
    <p v-else-if="phase === 'verifying'" class="hint" aria-live="polite">
      归档已上传，节点正在解包校验；大项目需要几分钟。
    </p>
    <p v-else-if="phase === 'restoring'" class="hint" aria-live="polite">
      正在恢复（同步调用，无进度流）；失败会回滚本次新建的目录和卷。
    </p>

    <div v-if="phase === 'password'" class="password">
      <UiAlert type="warning" title="这个备份包已加密">{{ passwordError }}</UiAlert>
      <UiInputPassword
        v-model="password"
        placeholder="归档密码"
        :disabled="busy"
        aria-label="归档密码"
        @keyup.enter="submitPassword"
      />
      <p class="hint">
        密码只在 complete 请求里提交一次，不写入清单、不进日志。密码错误时节点保留已上传的字节，
        重新输入即可，不必重新上传。
      </p>
      <div class="actions">
        <UiButton type="primary" :loading="busy" :disabled="!password" @click="submitPassword">
          校验密码
        </UiButton>
      </div>
    </div>

    <template
      v-if="manifest && (phase === 'ready' || phase === 'restoring' || phase === 'conflict')"
    >
      <BackupManifestPreview :manifest="manifest" />
      <BackupRestoreForm
        :manifest="manifest"
        :conflicts="conflicts"
        :published="result?.published_ports ?? []"
        :applied="pending?.portOverrides ?? []"
        :busy="busy"
        :retry="phase === 'conflict'"
        @restore="submitRestore"
        @retry="retry"
      />
    </template>

    <!-- A refused preflight still records a result; only a finished or rolled
         back attempt may be summarised here. -->
    <BackupRestoreResult v-if="result && outcome !== 'refused'" :result="result" />

    <div class="actions footer">
      <UiButton :disabled="busy" @click="visible = false">关闭</UiButton>
      <input
        ref="fileInput"
        class="visually-hidden"
        type="file"
        tabindex="-1"
        accept=".tar.gz,.tgz,.enc,application/gzip,application/octet-stream"
        :disabled="busy"
        @change="pick"
      />
      <UiButton :disabled="busy" @click="fileInput?.click()">
        {{ phase === 'idle' ? '选择备份包' : '换一个文件' }}
      </UiButton>
    </div>
  </UiModal>
</template>

<style scoped>
.file-line {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-4) var(--sp-8);
  margin-top: var(--sp-12);
}

.upload {
  margin-top: var(--sp-8);
}

.upload-line {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--sp-8);
  margin-top: var(--sp-4);
  color: var(--color-text-2);
  font-size: var(--fs-hint);
}

.password {
  display: flex;
  flex-direction: column;
  gap: var(--sp-8);
  margin-top: var(--sp-12);
}

.actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: flex-end;
  gap: var(--sp-8);
}

.footer {
  margin-top: var(--sp-16);
}

.hint {
  margin: 0;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}
</style>

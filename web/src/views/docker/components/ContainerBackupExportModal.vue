<script setup lang="ts">
// One standalone container's rebuildable bundle (P12 container export). A
// container has no project directory, so the agent inspects it, synthesizes a
// compose project and reuses the project export pipeline; this dialog therefore
// shares the project dialog's body and one-shot semantics and differs only in
// what it names and in the warnings that belong to a running service.
//
// The body is `{password?, stop}`:
//   - an empty password keeps the plain `.tar.gz`; a non-empty one makes the
//     agent wrap it as `.tar.gz.enc` (`result.encrypted`);
//   - `stop` defaults to true: the container is stopped before its volumes and
//     binds are read, then started again once the archive is published. Leaving
//     it running is a warning, not a refusal — the manifest then records
//     `consistent=false`.
// The password is not stored anywhere and cannot be recovered: it protects the
// archive contents, not the download.
import { computed, ref, watch } from 'vue'
import {
  containerBundleDownloadUrl,
  describeDockerError,
  exportContainerBundle,
  type DockerContainer,
  type DockerContainerBackupExportResult,
} from '../../../api/docker'
import {
  UiAlert,
  UiButton,
  UiCheckbox,
  UiInputPassword,
  UiModal,
  UiSpin,
  UiTag,
} from '../../../components/ui'
import { formatBytes, formatDockerTime } from '../format'

const props = defineProps<{ container: DockerContainer | null }>()
const visible = defineModel<boolean>('visible', { required: true })

const busy = ref(false)
const error = ref('')
const password = ref('')
const stopContainer = ref(true)
const result = ref<DockerContainerBackupExportResult | null>(null)

const target = computed(() => props.container?.name || props.container?.id || '')
const manifest = computed(() => result.value?.manifest ?? null)
// The answer's `container` is the resolved name and the archive directory, so
// the download link must not be built from the id this dialog was opened with.
const downloadUrl = computed(() =>
  result.value ? containerBundleDownloadUrl(result.value.container, result.value.name) : '',
)
const encrypted = computed(() => result.value?.encrypted === true)

function reset() {
  error.value = ''
  result.value = null
  busy.value = false
  password.value = ''
  stopContainer.value = true
}

watch(visible, (open) => {
  if (open) reset()
})

// The export is one synchronous call with no progress stream and no cancel, so
// the dialog can only say "running" and never invents a percentage.
async function start() {
  const container = props.container
  if (!container || busy.value) return
  busy.value = true
  error.value = ''
  try {
    result.value = await exportContainerBundle(container.id, {
      password: password.value,
      stop: stopContainer.value,
    })
  } catch (e) {
    error.value = describeDockerError(e)
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <UiModal
    :visible="visible"
    :title="target ? `容器备份（导出） · ${target}` : '容器备份（导出）'"
    :width="660"
    :busy="busy"
    @cancel="!busy && (visible = false)"
  >
    <UiAlert type="info" title="把这个容器打包成可重建的备份">
      归档包含容器镜像（<code>docker save</code>，不 pull）、命名卷与匿名卷、绝对路径 bind
      的数据副本，以及由容器 inspect 生成的 <code>compose.yaml</code>。
      恢复沿用现有 Compose 备份导入，不需要单独的容器导入；
      无法表达的字段只写进清单的 unsupported，不会被自动迁移。
      大镜像需要数分钟，后端没有进度和取消。
    </UiAlert>

    <UiAlert v-if="error" type="error" title="导出失败" role="alert">{{ error }}</UiAlert>

    <div class="field">
      <span class="label">归档密码（可选）</span>
      <UiInputPassword
        v-model="password"
        :disabled="busy || !!result"
        placeholder="留空 = 明文 .tar.gz；填写 = 加密 .tar.gz.enc"
        aria-label="归档密码（可选）"
      />
      <p class="hint">
        生成的 compose 会保留容器的原始环境变量（可能含密码、令牌），所以建议加密。
        密码只随本次请求发送，不写进归档、清单、结果或审计日志，面板也不保存：
        丢失后无法解密，导入时需要输入同一个密码。区分大小写与空格。
      </p>
    </div>

    <div class="field">
      <UiCheckbox v-model="stopContainer" :disabled="busy || !!result">
        导出前停止容器，导出完成后重新启动（默认）
      </UiCheckbox>
      <p class="hint">
        只停止并重新启动这一个容器，不删除容器、镜像、卷或网络；导出期间服务不可用。
        停止失败会在写归档前中止，并尽力把容器拉回。
      </p>
    </div>

    <UiAlert v-if="!stopContainer" type="warning" title="不停容器导出：数据可能不一致">
      容器仍在写入时读取卷和 bind，清单会记 <code>consistent=false</code> 并给出警告。
      仅在数据确实静态（例如服务已自行暂停）时使用。
    </UiAlert>

    <div v-if="busy" class="running" role="status">
      <UiSpin />
      <span>正在{{ stopContainer ? '停止容器、' : '' }}打包镜像与数据并写入节点备份目录…（同步调用，无进度）</span>
    </div>

    <section v-if="result && manifest" class="result" aria-label="导出结果">
      <header class="head">
        <UiTag color="green" size="small">导出完成</UiTag>
        <UiTag v-if="encrypted" color="orange" size="small">已加密</UiTag>
        <code class="mono">{{ result.name }}</code>
        <span class="hint">{{ formatBytes(result.bytes) }}</span>
      </header>
      <p class="facts">
        容器 <code class="mono">{{ result.container }}</code>
        · {{ manifest.images.length }} 个镜像 · {{ manifest.volumes.length }} 个卷 ·
        {{ manifest.binds.length }} 个 bind
      </p>
      <p class="facts">
        生成于 {{ formatDockerTime(manifest.created_at) }} · 来源
        {{ manifest.source.hostname || '未知主机' }}/{{ manifest.source.arch }}
        <template v-if="manifest.consistent"> · 一致快照（导出时容器已停止）</template>
        <template v-else> · 在线导出（未停止容器，数据可能不一致）</template>
      </p>
      <p class="facts mono sha">sha256 {{ result.sha256 }}</p>
      <p v-if="encrypted" class="facts">
        加密归档：文件名以 <code>.tar.gz.enc</code> 结尾，导入时需要用同一个密码解包；
        <code>sha256</code> 与大小描述的是密文文件。
      </p>

      <div v-if="manifest.warnings?.length" class="list-block">
        <p class="label">警告（已跳过，但不影响其余内容）</p>
        <ul class="list">
          <li v-for="item in manifest.warnings" :key="item">{{ item }}</li>
        </ul>
      </div>
      <div v-if="manifest.unsupported?.length" class="list-block">
        <p class="label">未打包内容（恢复时需要手工准备）</p>
        <ul class="list">
          <li v-for="item in manifest.unsupported" :key="item">{{ item }}</li>
        </ul>
      </div>

      <a class="download" :href="downloadUrl" :download="result.name">
        下载 {{ result.name }}
      </a>
    </section>

    <template #footer>
      <div class="actions">
        <UiButton :disabled="busy" @click="visible = false">关闭</UiButton>
        <UiButton
          type="primary"
          :loading="busy"
          :disabled="busy || !!result"
          @click="start"
        >
          {{ busy ? '导出中…' : '开始导出' }}
        </UiButton>
      </div>
    </template>
  </UiModal>
</template>

<style scoped>
.field {
  display: flex;
  flex-direction: column;
  gap: var(--sp-4);
  margin-top: var(--sp-12);
}

.label {
  color: var(--color-text-2);
  font-size: var(--fs-hint);
  font-weight: 600;
}

.running {
  display: flex;
  align-items: center;
  gap: var(--sp-8);
  margin-top: var(--sp-12);
  color: var(--color-text-2);
  font-size: var(--fs-hint);
}

.result {
  display: flex;
  flex-direction: column;
  gap: var(--sp-8);
  margin-top: var(--sp-12);
  padding: var(--sp-12);
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-medium);
  background: var(--color-bg-1);
}

.head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-4) var(--sp-8);
}

.facts {
  margin: 0;
  color: var(--color-text-2);
  font-size: var(--fs-hint);
}

.sha {
  overflow-wrap: anywhere;
}

.list-block {
  min-width: 0;
}

.list {
  margin: var(--sp-4) 0 0;
  padding-left: var(--sp-16);
  color: var(--color-text-2);
  font-size: var(--fs-hint);
}

.download {
  align-self: flex-start;
  color: rgb(var(--primary-6));
  font-size: var(--fs-hint);
}

.actions {
  display: flex;
  justify-content: flex-end;
  gap: var(--sp-8);
  margin-top: var(--sp-16);
}

.mono {
  font-family: var(--font-mono);
  font-size: var(--fs-hint);
}

.hint {
  margin: 0;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}
</style>

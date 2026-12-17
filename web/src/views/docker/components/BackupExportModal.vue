<script setup lang="ts">
// One compose project's bundle export (P12). The agent packs compose files,
// image tars, local named volumes and project-relative binds in one bounded
// call; there is no progress stream and no cancel, so this dialog says
// "running" and never invents a percentage.
//
// The body is `{password?, stop}`:
//   - an empty password keeps the plain `.tar.gz`; a non-empty one makes the
//     agent wrap it as `.tar.gz.enc` (`result.encrypted`);
//   - `stop` defaults to true, because a migration bundle is only consistent
//     when the project is not writing while the volumes and binds are read.
//     The agent stops only this project and starts it again after publishing.
// The password is not stored anywhere and cannot be recovered: it protects the
// archive contents, not the download.
import { computed, ref, watch } from 'vue'
import {
  describeDockerError,
  exportProjectBundle,
  projectBundleDownloadUrl,
  type DockerBackupExportResult,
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

const props = defineProps<{ project: string }>()
const visible = defineModel<boolean>('visible', { required: true })

const busy = ref(false)
const error = ref('')
const password = ref('')
const stopProject = ref(true)
const result = ref<DockerBackupExportResult | null>(null)

const manifest = computed(() => result.value?.manifest ?? null)
const downloadUrl = computed(() =>
  result.value ? projectBundleDownloadUrl(result.value.project, result.value.name) : '',
)
// The checkbox only describes the next call; the answer's manifest says what
// actually happened, so the warning must not outlive the export it described.
const encrypted = computed(() => result.value?.encrypted === true)

function reset() {
  error.value = ''
  result.value = null
  busy.value = false
  password.value = ''
  stopProject.value = true
}

watch(visible, (open) => {
  if (open) reset()
})

async function start() {
  if (busy.value) return
  busy.value = true
  error.value = ''
  try {
    result.value = await exportProjectBundle(props.project, {
      password: password.value,
      stop: stopProject.value,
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
    title="项目备份（导出）"
    :width="640"
    :busy="busy"
    @cancel="!busy && (visible = false)"
  >
    <UiAlert type="info" title="打包整个 Compose 项目">
      归档包含 compose 文件、<code>docker save</code> 镜像、local 驱动命名卷和项目内的相对 bind。
      默认先<span class="strong">停止本项目</span>再读取数据，导出完成后自动重新启动；
      绝对路径 bind、插件卷和纯 build 服务只写进清单的 unsupported，不会被复制。
      大项目需要数分钟，后端没有进度和取消。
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
        密码只随本次请求发送，不写进归档、清单、结果或审计日志，面板也不保存：
        丢失后无法解密，导入时需要输入同一个密码。区分大小写与空格。
      </p>
    </div>

    <div class="field">
      <UiCheckbox v-model="stopProject" :disabled="busy || !!result">
        导出前停止项目，导出完成后重新启动（默认）
      </UiCheckbox>
      <p class="hint">
        停止只作用于本项目（不 <code>down</code>、不删容器/卷），但导出期间服务不可用；
        停止失败会在写归档前中止，并尽力把项目拉回。
      </p>
    </div>

    <UiAlert v-if="!stopProject" type="warning" title="在线导出：数据可能不一致">
      不停止项目时，卷和 bind 会在服务仍在写入的情况下被读取，清单会记
      <code>consistent=false</code> 并给出警告。仅在数据确实静态（例如服务已自行暂停）时使用。
    </UiAlert>

    <div v-if="busy" class="running" role="status">
      <UiSpin />
      <span>正在{{ stopProject ? '停止项目、' : '' }}导出并写入节点备份目录…（同步调用，无进度）</span>
    </div>

    <section v-if="result && manifest" class="result" aria-label="导出结果">
      <header class="head">
        <UiTag color="green" size="small">导出完成</UiTag>
        <UiTag v-if="encrypted" color="orange" size="small">已加密</UiTag>
        <code class="mono">{{ result.name }}</code>
        <span class="hint">{{ formatBytes(result.bytes) }}</span>
      </header>
      <p class="facts">
        项目 <code class="mono">{{ result.project }}</code>
        · {{ manifest.services.length }} 个服务 · {{ manifest.images.length }} 个镜像 ·
        {{ manifest.volumes.length }} 个卷 · {{ manifest.binds.length }} 个 bind ·
        {{ manifest.files.length }} 个 compose 文件
      </p>
      <p class="facts">
        生成于 {{ formatDockerTime(manifest.created_at) }} · 来源
        {{ manifest.source.hostname || '未知主机' }}/{{ manifest.source.arch }}
        <template v-if="manifest.consistent"> · 一致快照（导出时项目已停止）</template>
        <template v-else> · 在线导出（未停止项目，数据可能不一致）</template>
      </p>
      <p class="facts mono sha">sha256 {{ result.sha256 }}</p>
      <p v-if="encrypted" class="facts">
        加密归档：导入包时需要用同一个密码解包；<code>sha256</code> 与大小描述的是密文文件。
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

.strong {
  font-weight: 600;
}

.hint {
  margin: 0;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}
</style>

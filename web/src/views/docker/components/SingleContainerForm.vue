<script setup lang="ts">
// The single-container half of the create dialog (P11). It owns the closed
// field vocabulary and the two conversions an operator never thinks in: MiB ->
// bytes, cores -> NanoCPUs. bind_root is the one P11 addition: it is the host
// root a *relative* bind source resolves under; an absolute source keeps the
// path the operator typed and no bind at all creates no default mount.
import { computed, onMounted, ref, watchEffect } from 'vue'
import {
  describeDockerError,
  listDockerNetworks,
  type DockerCreateRequest,
  type DockerNetwork,
} from '../../../api/docker'
import { UiForm, UiFormItem, UiInput, UiSelect, UiTextarea } from '../../../components/ui'

interface SingleContainerDraft {
  image: string
  name: string
  ports: string
  env: string
  binds: string
  /** Absolute root for relative bind sources; empty means the backend default. */
  bindRoot: string
  restart: string
  cmd: string
  network: string
  memoryMiB: string
  cpuCores: string
}

const draft = defineModel<SingleContainerDraft>({ required: true })
const props = withDefaults(
  defineProps<{
    /** `/opt/saopanel/docker/binds/<name>`; the shell derives it from the name. */
    defaultBindRoot?: string
  }>(),
  { defaultBindRoot: '' },
)
const emit = defineEmits<{ (e: 'valid', value: boolean): void }>()

const networks = ref<DockerNetwork[]>([])
const networkError = ref('')

const networkOptions = computed(() => [
  { label: '默认 bridge（不指定）', value: '' },
  ...networks.value
    .filter((item) => item.name !== 'bridge' && item.name !== 'host' && item.name !== 'none')
    .filter((item) => item.driver === 'bridge' || item.driver === 'overlay')
    .map((item) => ({ label: `${item.name} · ${item.driver}`, value: item.name })),
])

const restartOptions = [
  { label: '不自动重启', value: 'no' },
  { label: '总是重启', value: 'always' },
  { label: '除非手动停止', value: 'unless-stopped' },
  { label: '异常退出时重启', value: 'on-failure' },
]

// MiB and cores are what an operator thinks in; the wire takes bytes and
// NanoCPUs. Empty means unlimited; a half-filled pair is refused before submit.
const memoryBytes = computed(() => Math.round(Number(draft.value.memoryMiB) * 1024 * 1024))
const nanoCPUs = computed(() => Math.round(Number(draft.value.cpuCores) * 1_000_000_000))
const limitsPaired = computed(
  () => (draft.value.memoryMiB.trim() === '') === (draft.value.cpuCores.trim() === ''),
)
// The same bounds the agent enforces (6 MiB–1 TiB, 0.01–64 cores). The submit
// button is disabled when one is out of range, so the reason has to be visible
// next to the field instead of only in a 422 nobody gets to see.
const memoryError = computed(() => {
  if (draft.value.memoryMiB.trim() === '') return ''
  if (!Number.isFinite(memoryBytes.value)) return '内存上限必须是数字'
  if (memoryBytes.value < 6 * 1024 * 1024) return '内存上限至少 6 MiB'
  if (memoryBytes.value > 1024 ** 4) return '内存上限最大 1 TiB'
  return ''
})
const cpuError = computed(() => {
  if (draft.value.cpuCores.trim() === '') return ''
  if (!Number.isFinite(nanoCPUs.value)) return 'CPU 上限必须是数字'
  if (nanoCPUs.value < 10_000_000) return 'CPU 上限至少 0.01 核'
  if (nanoCPUs.value > 64_000_000_000) return 'CPU 上限最大 64 核'
  return ''
})
const limitsValid = computed(
  () => limitsPaired.value && memoryError.value === '' && cpuError.value === '',
)

// The backend rejects these too; doing it here keeps the preview honest and
// stops the round trip before an obvious mistake.
const forbiddenRoots = ['/var/run', '/proc', '/sys', '/dev']
function rootError(raw: string): string {
  const value = raw.trim()
  if (value === '') return ''
  if (!value.startsWith('/')) return '数据根目录必须是绝对路径'
  if (value.split('/').includes('..')) return '数据根目录不能包含 ..'
  if (value.replace(/\/+$/, '') === '') return '数据根目录不能是 /'
  if (forbiddenRoots.some((root) => value === root || value.startsWith(`${root}/`))) {
    return '数据根目录不能指向 /var/run、/proc、/sys 或 /dev'
  }
  return ''
}
const bindRootError = computed(() => rootError(draft.value.bindRoot))
const effectiveBindRoot = computed(
  () => draft.value.bindRoot.trim().replace(/\/+$/, '') || props.defaultBindRoot,
)

// One value per line, which is how the form shows lists. Empty lines are not an
// error: an operator pasting a template should not have to clean it up.
function lines(raw: string): string[] {
  return raw
    .split(/\r?\n/)
    .map((line) => line.trim())
    .filter(Boolean)
}

interface BindPreview {
  raw: string
  source: string
  resolved: string
  absolute: boolean
}

function parseBind(raw: string): BindPreview | null {
  const parts = raw.split(':')
  if (parts.length < 2 || parts.length > 3) return null
  if (parts.length === 3 && parts[2] !== 'ro' && parts[2] !== 'rw') return null
  const source = parts[0].trim()
  if (!source) return null
  if (source.startsWith('/')) return { raw, source, resolved: source, absolute: true }
  const relative = source.replace(/^\.\/+/, '').replace(/\/+$/, '')
  return {
    raw,
    source,
    resolved: `${effectiveBindRoot.value}/${relative}`.replace(/\/{2,}/g, '/'),
    absolute: false,
  }
}

const bindPreviews = computed(() =>
  lines(draft.value.binds).map(parseBind).filter((item): item is BindPreview => !!item),
)
const relativeBindPreviews = computed(() =>
  bindPreviews.value.filter((item) => !item.absolute),
)

const canSubmit = computed(
  () =>
    draft.value.image.trim() !== '' &&
    limitsValid.value &&
    bindRootError.value === '',
)

watchEffect(() => emit('valid', canSubmit.value))

async function loadNetworks() {
  try {
    const result = await listDockerNetworks({ limit: 200 })
    networks.value = result.networks ?? []
    networkError.value = ''
  } catch (e) {
    // A network list failure must not block the default-bridge path.
    networks.value = []
    networkError.value = describeDockerError(e)
  }
}

onMounted(() => void loadNetworks())

function buildRequest(): DockerCreateRequest | null {
  if (!canSubmit.value) return null
  return {
    image: draft.value.image.trim(),
    name: draft.value.name.trim() || undefined,
    ports: lines(draft.value.ports),
    env: lines(draft.value.env),
    binds: lines(draft.value.binds),
    restart: draft.value.restart,
    cmd: lines(draft.value.cmd),
    network: draft.value.network || undefined,
    memory_bytes: draft.value.memoryMiB.trim() ? memoryBytes.value : undefined,
    nano_cpus: draft.value.cpuCores.trim() ? nanoCPUs.value : undefined,
    // Empty means "let the agent compute docker/binds/<resolved name>".
    bind_root: draft.value.bindRoot.trim() || undefined,
  }
}

defineExpose({ canSubmit, buildRequest })
</script>

<template>
  <UiForm :model="draft" layout="vertical">
    <UiFormItem
      label="镜像"
      required
      extra="必须是本机已存在的镜像；先在「镜像」标签页拉取。"
    >
      <UiInput v-model="draft.image" placeholder="nginx:alpine" allow-clear />
    </UiFormItem>

    <UiFormItem
      label="容器名"
      extra="留空自动生成 sp-xxxxxxxxxxxx（12 位小写十六进制）；名字需要命中容器白名单。"
    >
      <UiInput v-model="draft.name" placeholder="web-1（可留空）" allow-clear />
    </UiFormItem>

    <UiFormItem label="端口映射" extra="每行一条：8080:80、127.0.0.1:8080:80 或 80/udp。">
      <UiTextarea
        v-model="draft.ports"
        :auto-size="{ minRows: 2, maxRows: 6 }"
        placeholder="8080:80"
      />
    </UiFormItem>

    <UiFormItem label="环境变量" extra="每行一条 KEY=VALUE。">
      <UiTextarea
        v-model="draft.env"
        :auto-size="{ minRows: 2, maxRows: 6 }"
        placeholder="TZ=Asia/Shanghai"
      />
    </UiFormItem>

    <UiFormItem
      label="挂载"
      extra="每行一条 源:容器内路径[:ro]。绝对源只允许面板 www、data 目录；相对源（./data 或 data）落在数据根目录，不会越出。"
    >
      <UiTextarea
        v-model="draft.binds"
        :auto-size="{ minRows: 2, maxRows: 6 }"
        placeholder="./data:/var/lib/app"
      />
      <ul v-if="relativeBindPreviews.length" class="bind-preview">
        <li v-for="item in relativeBindPreviews" :key="item.raw">
          <code>{{ item.source }}</code>
          <span class="arrow">→</span>
          <code>{{ item.resolved }}</code>
        </li>
      </ul>
      <span class="hint">不填挂载时不会创建任何默认挂载，容器数据留在 Docker 数据目录。</span>
    </UiFormItem>

    <UiFormItem
      label="数据根目录"
      :validate-status="bindRootError ? 'error' : undefined"
      :extra="
        bindRootError ||
        `仅用于相对挂载的宿主目录；留空使用默认根，绝对挂载按你填写的路径校验。默认：${defaultBindRoot || '（未设置）'}`
      "
    >
      <UiInput v-model="draft.bindRoot" :placeholder="defaultBindRoot" allow-clear />
    </UiFormItem>

    <UiFormItem
      label="网络"
      :extra="networkError ? `网络列表读取失败（${networkError}），仍可用默认 bridge。` : '只列出 bridge/overlay 用户网络；host 与 none 不可选。'"
    >
      <UiSelect v-model="draft.network" :options="networkOptions" />
    </UiFormItem>

    <!-- One label per control: a form item with two inputs cannot say which one
         its label names, so neither control gets an accessible name. -->
    <UiFormItem
      label="内存上限"
      :validate-status="memoryError || !limitsPaired ? 'error' : undefined"
      :extra="
        memoryError ||
        (limitsPaired
          ? '留空表示不限制；必须与 CPU 上限同时填写或同时留空（6 MiB–1 TiB）。内存超限会被 OOM kill。'
          : '内存和 CPU 必须同时填写或同时留空。')
      "
    >
      <UiInput v-model="draft.memoryMiB" placeholder="MiB，例如 256" allow-clear />
    </UiFormItem>

    <UiFormItem
      label="CPU 上限"
      :validate-status="cpuError || !limitsPaired ? 'error' : undefined"
      :extra="
        cpuError ||
        (limitsPaired
          ? '留空表示不限制；必须与内存上限同时填写或同时留空（0.01–64 核）。'
          : '内存和 CPU 必须同时填写或同时留空。')
      "
    >
      <UiInput v-model="draft.cpuCores" placeholder="核，例如 0.5" allow-clear />
    </UiFormItem>

    <UiFormItem label="重启策略">
      <UiSelect v-model="draft.restart" :options="restartOptions" />
    </UiFormItem>

    <UiFormItem label="覆盖命令" extra="每行一段 argv；不经过 shell，所以不能写管道和重定向。">
      <UiTextarea
        v-model="draft.cmd"
        :auto-size="{ minRows: 2, maxRows: 4 }"
        placeholder="nginx"
      />
    </UiFormItem>
  </UiForm>
</template>

<style scoped>
.bind-preview {
  margin: var(--sp-8) 0 0;
  padding: 0;
  list-style: none;
  display: flex;
  flex-direction: column;
  gap: var(--sp-4);
  font-size: var(--fs-hint);
}

.bind-preview .arrow {
  margin: 0 var(--sp-4);
  color: var(--color-text-3);
}

.hint {
  display: block;
  margin-top: var(--sp-4);
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}
</style>

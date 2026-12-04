<script setup lang="ts">
// The missing "run" entry: the toolbar button plus the create form live in one
// component, so the containers tab only mounts it. Fields match the backend's
// closed create vocabulary; anything the panel cannot express (privileged, host
// network, arbitrary HostConfig) has no input here on purpose.
import { computed, reactive, ref, watch } from 'vue'
import {
  createContainer,
  describeDockerError,
  isDockerPermissionDenied,
} from '../../../api/docker'
import {
  UiAlert,
  UiButton,
  UiForm,
  UiFormItem,
  UiInput,
  UiModal,
  UiSelect,
  UiTextarea,
  toast,
} from '../../../components/ui'

const emit = defineEmits<{ (e: 'created'): void }>()

const visible = ref(false)
const busy = ref(false)
const error = ref('')
const denied = ref(false)

const form = reactive({
  image: '',
  name: '',
  ports: '',
  env: '',
  binds: '',
  restart: 'unless-stopped',
  cmd: '',
})

const restartOptions = [
  { label: '不自动重启', value: 'no' },
  { label: '总是重启', value: 'always' },
  { label: '除非手动停止', value: 'unless-stopped' },
  { label: '异常退出时重启', value: 'on-failure' },
]

const canSubmit = computed(() => form.image.trim() !== '' && !busy.value)

// One value per line, which is how the form shows lists. Empty lines are not an
// error: an operator pasting a template should not have to clean it up.
function lines(raw: string): string[] {
  return raw
    .split(/\r?\n/)
    .map((line) => line.trim())
    .filter(Boolean)
}

function reset() {
  form.image = ''
  form.name = ''
  form.ports = ''
  form.env = ''
  form.binds = ''
  form.restart = 'unless-stopped'
  form.cmd = ''
  error.value = ''
  denied.value = false
}

function open() {
  reset()
  visible.value = true
}

async function submit() {
  if (!canSubmit.value) return
  busy.value = true
  error.value = ''
  denied.value = false
  try {
    const out = await createContainer({
      image: form.image.trim(),
      name: form.name.trim() || undefined,
      ports: lines(form.ports),
      env: lines(form.env),
      binds: lines(form.binds),
      restart: form.restart,
      cmd: lines(form.cmd),
    })
    toast.success(`已创建并启动容器 ${out.name}`)
    visible.value = false
    emit('created')
  } catch (e) {
    denied.value = isDockerPermissionDenied(e)
    error.value = describeDockerError(e)
    toast.error(`创建容器失败：${error.value}`)
  } finally {
    busy.value = false
  }
}

watch(visible, (open) => {
  if (!open) error.value = ''
})
</script>

<template>
  <UiButton type="primary" @click="open">创建容器</UiButton>

  <UiModal
    v-model:visible="visible"
    title="创建容器"
    :width="640"
    :mask-closable="false"
    :ok-loading="busy"
    ok-text="创建并启动"
    :ok-button-props="{ disabled: !canSubmit }"
    @ok="submit"
  >
    <UiAlert v-if="error" type="error" title="创建失败">
      {{ error }}
    </UiAlert>

    <UiForm :model="form" layout="vertical">
      <UiFormItem
        label="镜像"
        required
        extra="必须是本机已存在的镜像；先在「镜像」标签页拉取。"
      >
        <UiInput v-model="form.image" placeholder="nginx:alpine" allow-clear />
      </UiFormItem>

      <UiFormItem
        label="容器名"
        :extra="
          denied
            ? '留空时面板会生成 sp-xxxx；名字必须命中 docker.allowed_containers 白名单。'
            : '留空时自动生成；名字需要命中容器白名单。'
        "
      >
        <UiInput v-model="form.name" placeholder="web-1（可留空）" allow-clear />
      </UiFormItem>

      <UiFormItem label="端口映射" extra="每行一条：8080:80、127.0.0.1:8080:80 或 80/udp。">
        <UiTextarea
          v-model="form.ports"
          :auto-size="{ minRows: 2, maxRows: 6 }"
          placeholder="8080:80"
        />
      </UiFormItem>

      <UiFormItem label="环境变量" extra="每行一条 KEY=VALUE。">
        <UiTextarea
          v-model="form.env"
          :auto-size="{ minRows: 2, maxRows: 6 }"
          placeholder="TZ=Asia/Shanghai"
        />
      </UiFormItem>

      <UiFormItem
        label="挂载"
        extra="每行一条 源:容器内路径[:ro]。源只能是命名卷，或面板 www、data 目录下的路径。"
      >
        <UiTextarea
          v-model="form.binds"
          :auto-size="{ minRows: 2, maxRows: 6 }"
          placeholder="app-data:/var/lib/app"
        />
      </UiFormItem>

      <UiFormItem label="重启策略">
        <UiSelect v-model="form.restart" :options="restartOptions" />
      </UiFormItem>

      <UiFormItem label="覆盖命令" extra="每行一段 argv；不经过 shell，所以不能写管道和重定向。">
        <UiTextarea
          v-model="form.cmd"
          :auto-size="{ minRows: 2, maxRows: 4 }"
          placeholder="nginx"
        />
      </UiFormItem>
    </UiForm>

    <p class="hint">
      创建成功后容器会立即启动；启动失败时后端会删除刚创建的空容器，不会留下占名的死容器。
    </p>
  </UiModal>
</template>

<style scoped>
.hint {
  margin: var(--sp-8) 0 0;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}
</style>

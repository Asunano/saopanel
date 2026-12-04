<script setup lang="ts">
// Create or edit one compose file. The YAML is a document, not a form: one
// textarea, a save-and-start button and a save-only button. The agent parses it
// and refuses privileged/host-network/docker.sock before anything runs.
import { computed, ref, watch } from 'vue'
import {
  describeDockerError,
  getComposeFile,
  saveCompose,
  type DockerComposeProject,
} from '../../../api/docker'
import { UiAlert, UiButton, UiInput, UiModal, UiTextarea, toast } from '../../../components/ui'

const props = defineProps<{ visible: boolean; project: DockerComposeProject | null }>()
const emit = defineEmits<{
  (e: 'update:visible', value: boolean): void
  (e: 'saved'): void
}>()

const name = ref('')
const yaml = ref('')
const loading = ref(false)
const busy = ref(false)
const error = ref('')

const editing = computed(() => !!props.project)
const title = computed(() => (editing.value ? `编辑 ${props.project?.name}` : '新建 Compose 项目'))
const canSave = computed(() => !!name.value.trim() && !!yaml.value.trim() && !busy.value && !loading.value)

const TEMPLATE = `services:
  web:
    image: nginx:alpine
    ports:
      - "8080:80"
    restart: unless-stopped
`

watch(
  () => props.visible,
  (open) => {
    if (!open) return
    error.value = ''
    void load()
  },
)

async function load() {
  name.value = props.project?.name ?? ''
  yaml.value = TEMPLATE
  if (!props.project) return
  loading.value = true
  try {
    const file = await getComposeFile(props.project.name)
    yaml.value = file.content
  } catch (e) {
    error.value = describeDockerError(e)
  } finally {
    loading.value = false
  }
}

async function submit(start: boolean) {
  if (!canSave.value) return
  busy.value = true
  error.value = ''
  try {
    const result = await saveCompose(name.value.trim(), yaml.value)
    toast.success(
      start
        ? `已保存并启动 ${result.project}（${result.services.length} 个服务）`
        : `已保存 ${result.project}，尚未启动`,
    )
    emit('update:visible', false)
    emit('saved')
  } catch (e) {
    error.value = describeDockerError(e)
    toast.error(`保存 Compose 项目失败：${error.value}`)
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <UiModal
    :visible="visible"
    :title="title"
    :width="760"
    :mask-closable="false"
    :footer="false"
    @cancel="!busy && emit('update:visible', false)"
  >
    <UiAlert type="info" title="面板保存并托管这份 compose 文件">
      文件写到面板目录下（0600），由 agent 运行 <code>docker compose up -d</code>。
      会被拒绝的配置：privileged、network_mode/pid/ipc/userns_mode=host、挂载 docker.sock。
    </UiAlert>

    <UiAlert v-if="error" type="error" title="保存失败">{{ error }}</UiAlert>

    <label class="field">
      <span>项目名（同时是 compose project 名）</span>
      <UiInput
        v-model="name"
        placeholder="例如 shop"
        :disabled="editing || busy"
        autocomplete="off"
      />
    </label>

    <label class="field">
      <span>compose.yaml</span>
      <UiTextarea
        v-model="yaml"
        class="yaml"
        :auto-size="{ minRows: 12, maxRows: 22 }"
        spellcheck="false"
        :disabled="loading || busy"
      />
    </label>

    <p class="hint">
      保存不会删除已有容器；<code>up -d</code> 会按新文件重建有变化的服务。
    </p>

    <div class="actions">
      <UiButton :disabled="busy" @click="emit('update:visible', false)">取消</UiButton>
      <UiButton :disabled="!canSave" @click="submit(false)">仅保存</UiButton>
      <UiButton type="primary" :loading="busy" :disabled="!canSave" @click="submit(true)">
        保存并启动
      </UiButton>
    </div>
  </UiModal>
</template>

<style scoped>
.field {
  display: flex;
  flex-direction: column;
  gap: var(--sp-8);
  margin-top: var(--sp-12);
}

.field span {
  color: var(--color-text-2);
  font-size: var(--fs-hint);
}

.yaml :deep(textarea) {
  font-family: var(--font-mono);
  font-size: var(--fs-hint);
}

.hint {
  margin: var(--sp-8) 0 0;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.actions {
  display: flex;
  justify-content: flex-end;
  gap: var(--sp-8);
  margin-top: var(--sp-16);
}
</style>

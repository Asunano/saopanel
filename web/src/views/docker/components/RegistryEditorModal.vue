<script setup lang="ts">
// Add or edit one private registry. The password is write-only: the form never
// receives the stored value, and leaving it blank keeps the old secret.
import { computed, ref, watch } from 'vue'
import {
  createDockerRegistry,
  describeRegistryError,
  updateDockerRegistry,
  type DockerRegistryView,
} from '../../../api/dockerRegistries'
import { UiAlert, UiButton, UiInput, UiModal, UiTag, toast } from '../../../components/ui'

const props = defineProps<{
  registry?: DockerRegistryView | null
}>()
const visible = defineModel<boolean>('visible', { required: true })
const emit = defineEmits<{ (e: 'saved', registry: DockerRegistryView): void }>()

const url = ref('')
const name = ref('')
const username = ref('')
const password = ref('')
const busy = ref(false)
const error = ref('')

const editing = computed(() => !!props.registry)
const title = computed(() => (editing.value ? `编辑仓库 · ${props.registry?.url}` : '添加私有仓库'))
const builtin = computed(() => !!props.registry?.builtin)

watch(visible, (open) => {
  if (!open) return
  url.value = props.registry?.url ?? ''
  name.value = props.registry?.name ?? ''
  username.value = props.registry?.username ?? ''
  password.value = ''
  error.value = ''
})

async function submit() {
  if (busy.value) return
  if (!url.value.trim()) {
    error.value = '仓库地址不能为空'
    return
  }
  busy.value = true
  error.value = ''
  const input = {
    url: url.value.trim(),
    name: name.value.trim(),
    username: username.value.trim(),
    password: password.value,
  }
  try {
    const saved = props.registry
      ? await updateDockerRegistry(props.registry.id, input)
      : await createDockerRegistry(input)
    toast.success(editing.value ? '仓库已保存' : `已添加仓库 ${saved.url}`)
    visible.value = false
    password.value = ''
    emit('saved', saved)
  } catch (e) {
    error.value = describeRegistryError(e)
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <!-- Esc and the close icon go through Arco's own cancel, which closes a
       v-model:visible dialog by itself; on-before-cancel is what keeps a save
       in flight open (mask-closable only stops the mask). -->
  <UiModal
    v-model:visible="visible"
    :title="title"
    :width="600"
    :footer="false"
    :mask-closable="!busy"
    :on-before-cancel="() => !busy"
  >
    <UiAlert type="info" title="地址只写主机">
      只填 <code>host[:port]</code>，可带 <code>https://</code> 前缀；路径、查询串和空格会被拒绝。
      密码只写不读，保存后不再回显。
    </UiAlert>
    <UiAlert v-if="error" type="error" title="保存失败">{{ error }}</UiAlert>

    <label class="field">
      <span>仓库地址</span>
      <UiInput
        v-model="url"
        :disabled="busy || builtin"
        placeholder="registry.example.com:5000"
        autocomplete="off"
      />
      <span v-if="builtin" class="hint">
        <UiTag size="small">内置</UiTag> Docker Hub 的地址不可修改，但可以保存凭据。
      </span>
    </label>
    <label class="field">
      <span>显示名（可选）</span>
      <UiInput v-model="name" :disabled="busy" placeholder="团队仓库" />
    </label>
    <label class="field">
      <span>用户名</span>
      <UiInput v-model="username" :disabled="busy" autocomplete="off" />
    </label>
    <label class="field">
      <span>密码 / Token</span>
      <UiInput
        v-model="password"
        type="password"
        autocomplete="new-password"
        :disabled="busy"
        :placeholder="editing && registry?.has_password ? '留空表示不修改' : '写入后不再回显'"
      />
    </label>

    <div class="actions">
      <UiButton :disabled="busy" @click="visible = false">取消</UiButton>
      <UiButton type="primary" :loading="busy" :disabled="!url.trim()" @click="submit">
        保存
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

.field > span:first-child {
  color: var(--color-text-2);
  font-size: var(--fs-hint);
}

.hint {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.actions {
  display: flex;
  justify-content: flex-end;
  gap: var(--sp-8);
  margin-top: var(--sp-24);
}
</style>

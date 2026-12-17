<script setup lang="ts">
// Add or edit one private registry. The password is write-only: the form never
// receives the stored value, and leaving it blank keeps the old secret.
import { computed, reactive, ref, watch } from 'vue'
import {
  createDockerRegistry,
  describeRegistryError,
  updateDockerRegistry,
  type DockerRegistryView,
} from '../../../api/dockerRegistries'
import {
  UiAlert,
  UiButton,
  UiForm,
  UiFormItem,
  UiInput,
  UiInputPassword,
  UiModal,
  UiTag,
  toast,
} from '../../../components/ui'

const props = defineProps<{
  registry?: DockerRegistryView | null
}>()
const visible = defineModel<boolean>('visible', { required: true })
const emit = defineEmits<{ (e: 'saved', registry: DockerRegistryView): void }>()

const form = reactive({ url: '', name: '', username: '', password: '' })
const busy = ref(false)
const error = ref('')

const editing = computed(() => !!props.registry)
const title = computed(() => (editing.value ? `编辑仓库 · ${props.registry?.url}` : '添加私有仓库'))
const builtin = computed(() => !!props.registry?.builtin)

watch(visible, (open) => {
  if (!open) return
  form.url = props.registry?.url ?? ''
  form.name = props.registry?.name ?? ''
  form.username = props.registry?.username ?? ''
  form.password = ''
  error.value = ''
})

async function submit() {
  if (busy.value) return
  if (!form.url.trim()) {
    error.value = '仓库地址不能为空'
    return
  }
  busy.value = true
  error.value = ''
  const input = {
    url: form.url.trim(),
    name: form.name.trim(),
    username: form.username.trim(),
    password: form.password,
  }
  try {
    const saved = props.registry
      ? await updateDockerRegistry(props.registry.id, input)
      : await createDockerRegistry(input)
    toast.success(editing.value ? '仓库已保存' : `已添加仓库 ${saved.url}`)
    visible.value = false
    form.password = ''
    emit('saved', saved)
  } catch (e) {
    error.value = describeRegistryError(e)
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <UiModal
    v-model:visible="visible"
    :title="title"
    :width="600"
    :busy="busy"
  >
    <UiForm :model="form" layout="vertical">
      <UiAlert type="info" title="地址只写主机">
        只填 <code>host[:port]</code>，可带 <code>https://</code> 前缀；路径、查询串和空格会被拒绝。
        密码只写不读，保存后不再回显。
      </UiAlert>
      <UiAlert v-if="error" type="error" title="保存失败" role="alert">{{ error }}</UiAlert>

      <UiFormItem
        label="仓库地址"
        :extra="builtin ? '内置 Docker Hub 的地址不可修改，但可以保存凭据。' : ''"
      >
        <UiInput
          v-model="form.url"
          :disabled="busy || builtin"
          placeholder="registry.example.com:5000"
          autocomplete="off"
        />
        <span v-if="builtin" class="hint">
          <UiTag size="small">内置</UiTag>
        </span>
      </UiFormItem>
      <UiFormItem label="显示名（可选）">
        <UiInput v-model="form.name" :disabled="busy" placeholder="团队仓库" />
      </UiFormItem>
      <UiFormItem label="用户名">
        <UiInput v-model="form.username" :disabled="busy" autocomplete="off" />
      </UiFormItem>
      <UiFormItem label="密码 / Token">
        <UiInputPassword
          v-model="form.password"
          autocomplete="new-password"
          :disabled="busy"
          :placeholder="editing && registry?.has_password ? '留空表示不修改' : '写入后不再回显'"
        />
      </UiFormItem>
    </UiForm>

    <template #footer>
      <div class="actions">
        <UiButton :disabled="busy" @click="visible = false">取消</UiButton>
        <UiButton type="primary" :loading="busy" :disabled="!form.url.trim()" @click="submit">
          保存
        </UiButton>
      </div>
    </template>
  </UiModal>
</template>

<style scoped>
.hint {
  margin-top: var(--sp-4);
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.actions {
  display: flex;
  justify-content: flex-end;
  gap: var(--sp-8);
}
</style>

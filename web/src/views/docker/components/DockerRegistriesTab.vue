<script setup lang="ts">
// Private registry catalogue (P10 T3). The list never carries a password; the
// page only shows whether one is saved. Push and pull receive the credential
// panel-side, so this tab is a catalogue, not a login screen.
import { computed, onMounted, ref } from 'vue'
import {
  deleteDockerRegistry,
  describeRegistryError,
  listDockerRegistries,
  type DockerRegistryView,
} from '../../../api/dockerRegistries'
import {
  EmptyState,
  UiAlert,
  UiButton,
  UiTable,
  UiTag,
  UiTypedConfirm,
  toast,
} from '../../../components/ui'
import RegistryEditorModal from './RegistryEditorModal.vue'
import DockerNote from './DockerNote.vue'
import DockerWorkSurface from './DockerWorkSurface.vue'

const emit = defineEmits<{ (e: 'changed'): void }>()

const rows = ref<DockerRegistryView[]>([])
const loading = ref(false)
const error = ref('')
const editorVisible = ref(false)
const editing = ref<DockerRegistryView | null>(null)

const removeVisible = ref(false)
const removeTarget = ref<DockerRegistryView | null>(null)
const removeBusy = ref(false)
const removeError = ref('')

const columns = [
  { title: '仓库', slotName: 'url', width: 260 },
  { title: '用户', slotName: 'user', width: 160 },
  { title: '凭据', slotName: 'credential', width: 200 },
  { title: '操作', slotName: 'actions', width: 200, fixed: 'right' as const },
]

const hasRows = computed(() => rows.value.length > 0)

async function load() {
  if (loading.value) return
  loading.value = true
  error.value = ''
  try {
    rows.value = await listDockerRegistries()
  } catch (e) {
    error.value = describeRegistryError(e)
  } finally {
    loading.value = false
  }
}

function openAdd() {
  editing.value = null
  editorVisible.value = true
}

function openEdit(registry: DockerRegistryView) {
  editing.value = registry
  editorVisible.value = true
}

async function afterSaved() {
  await load()
  emit('changed')
}

function openRemove(registry: DockerRegistryView) {
  removeTarget.value = registry
  removeError.value = ''
  removeVisible.value = true
}

async function submitRemove(_typed: string) {
  const target = removeTarget.value
  if (!target || removeBusy.value) return
  removeBusy.value = true
  removeError.value = ''
  try {
    await deleteDockerRegistry(target.id)
    toast.success(`已删除仓库 ${target.url}`)
    removeVisible.value = false
    removeTarget.value = null
    await load()
    emit('changed')
  } catch (e) {
    removeError.value = describeRegistryError(e)
  } finally {
    removeBusy.value = false
  }
}

onMounted(load)
</script>

<template>
  <DockerWorkSurface>
    <DockerNote title="不配置也能用 Docker Hub">
      <p>
        这里保存的是“这台面板推送/拉取时用哪组凭据”。密码以面板密钥加密存放，
        不会写入 agent，也不会出现在日志里。公开镜像没有匹配仓库时仍可匿名拉取。
      </p>
    </DockerNote>

    <div class="bar">
      <UiTag size="small">{{ rows.length }} 个仓库</UiTag>
      <span class="spacer" />
      <UiButton type="primary" @click="openAdd">添加仓库</UiButton>
      <UiButton :loading="loading" @click="load">刷新</UiButton>
    </div>

    <UiAlert v-if="error" type="error" title="读取仓库失败">
      {{ error }}
      <template #action>
        <UiButton size="small" @click="load">重试</UiButton>
      </template>
    </UiAlert>

    <UiTable
      :columns="columns"
      :data="rows"
      :loading="loading"
      :pagination="false"
      row-key="id"
      stripe
      size="small"
    >
      <template #empty>
        <EmptyState
          kind="empty"
          title="还没有保存私有仓库"
          reason="Docker Hub 是内置行，无需添加。"
          next="添加 registry.example.com:5000 这样的私有仓库后，推送无需再输入密码。"
          cta="添加仓库"
          @action="openAdd"
        />
      </template>
      <template #url="{ record }">
        <div class="stack">
          <span class="mono">{{ record.url }}</span>
          <span class="hint">{{ record.name || '—' }}</span>
        </div>
      </template>
      <template #user="{ record }">
        <span class="mono">{{ record.username || '—' }}</span>
      </template>
      <template #credential="{ record }">
        <div class="credential-tags">
          <UiTag v-if="record.builtin" size="small">内置</UiTag>
          <UiTag v-if="record.has_password" size="small" color="green">已保存密码</UiTag>
          <UiTag v-else size="small" color="gray">无密码</UiTag>
          <UiTag v-if="record.insecure" size="small" color="orange">http</UiTag>
          <span v-if="record.credential_error" class="warn">{{ record.credential_error }}</span>
        </div>
      </template>
      <template #actions="{ record }">
        <div class="actions">
          <UiButton size="mini" @click="openEdit(record)">
            {{ record.builtin ? '保存凭据' : '编辑' }}
          </UiButton>
          <UiButton
            v-if="!record.builtin"
            size="mini"
            status="danger"
            @click="openRemove(record)"
          >
            删除
          </UiButton>
        </div>
      </template>
    </UiTable>

    <p v-if="hasRows" class="hint foot">
      推送时可在镜像操作里选择“已保存仓库”，浏览器请求不再携带密码。
    </p>

    <RegistryEditorModal
      v-model:visible="editorVisible"
      :registry="editing"
      @saved="afterSaved"
    />

    <UiTypedConfirm
      v-model:visible="removeVisible"
      title="删除仓库"
      :expected="removeTarget?.url ?? ''"
      description="删除后，使用这个仓库的推送需要重新输入凭据。已保存的密码会从面板数据库删除。"
      confirm-label="删除仓库"
      danger
      :busy="removeBusy"
      :error="removeError"
      @confirm="submitRemove"
    />
  </DockerWorkSurface>
</template>

<style scoped>
.bar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
}

.spacer {
  flex: 1 1 auto;
}

.stack {
  display: flex;
  min-width: 0;
  flex-direction: column;
  gap: var(--sp-4);
}

/* Credential badges read as one row of tags; a column of grey blocks looked
   like disabled inputs. */
.credential-tags {
  display: flex;
  min-width: 0;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-4);
}

.actions {
  display: flex;
  flex-wrap: wrap;
  gap: var(--sp-4);
}

.mono {
  overflow-wrap: anywhere;
  font-family: var(--font-mono);
  font-size: var(--fs-hint);
}

.hint {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.warn {
  color: rgb(var(--warning-6));
  font-size: var(--fs-hint);
}

.foot {
  margin-top: var(--sp-8);
}
</style>

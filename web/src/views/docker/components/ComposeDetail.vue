<script setup lang="ts">
// The compose detail pane (P10 T10): project header, actions, members with
// ports/health/terminal/log, inline log snapshot, file/.env editor and a
// browser-local note. The parent owns the Docker calls and reloads.
import { computed, ref, watch } from 'vue'
import type { DockerComposeProject } from '../../../api/docker'
import { UiButton, UiCard, UiInput, UiPopconfirm, UiTag } from '../../../components/ui'
import { formatUnix } from '../format'
import { loadComposeNote, saveComposeNote } from '../composeSelection'
import ComposeActions from './ComposeActions.vue'
import ComposeFilePanel from './ComposeFilePanel.vue'
import DockerBackupPanel from './DockerBackupPanel.vue'
import ComposeLogPane from './ComposeLogPane.vue'
import ComposeMemberTable from './ComposeMemberTable.vue'

const props = defineProps<{ project: DockerComposeProject; applyBusy: boolean }>()
const emit = defineEmits<{
  (e: 'changed'): void
  (e: 'back'): void
  (e: 'apply'): void
  (e: 'logs'): void
  (e: 'remove'): void
}>()

const note = ref('')
const noteSaved = ref(false)

const noteKey = computed(() => props.project.name)

watch(
  noteKey,
  (name) => {
    note.value = loadComposeNote(name)
    noteSaved.value = false
  },
  { immediate: true },
)

function persistNote() {
  saveComposeNote(props.project.name, note.value)
  noteSaved.value = true
}
</script>

<template>
  <section class="detail" aria-label="Compose 项目详情">
    <UiCard class="detail-head">
      <div class="detail-head-body">
      <UiButton class="back" size="small" @click="emit('back')">← 项目列表</UiButton>
      <div class="title-block">
        <h2 :title="project.name">{{ project.name }}</h2>
        <p class="meta">
          <span>创建时间: {{ formatUnix(project.created) }}</span>
          <span>服务: {{ project.services.length }}</span>
          <span>{{ project.containers_running }}/{{ project.containers_total }} 运行</span>
        </p>
        <p v-if="project.working_dir" class="hint mono">{{ project.working_dir }}</p>
        <div class="tags">
          <UiTag v-if="project.panel_managed" size="small" color="green">面板托管</UiTag>
          <UiTag v-else size="small" color="gray">仅识别</UiTag>
          <UiTag v-for="file in project.config_files || []" :key="file" size="small" color="arcoblue">
            {{ file }}
          </UiTag>
        </div>
      </div>
      <div class="head-actions">
        <ComposeActions :project="project" :disabled="applyBusy" @changed="emit('changed')" />
        <div class="row">
          <UiPopconfirm
            v-if="project.panel_managed"
            content="按存储的 compose 文件执行 up -d：重建有变化的服务并启动，已有容器数据保留。确认应用？"
            @ok="emit('apply')"
          >
            <UiButton
              size="small"
              :loading="applyBusy"
              :disabled="applyBusy"
            >
              应用文件（启动）
            </UiButton>
          </UiPopconfirm>
          <UiButton v-if="project.panel_managed" size="small" @click="emit('logs')">日志</UiButton>
          <UiButton
            v-if="project.panel_managed"
            size="small"
            status="danger"
            @click="emit('remove')"
          >
            删除项目
          </UiButton>
        </div>
      </div>
      </div>
    </UiCard>

    <UiCard class="card" role="group" aria-labelledby="compose-members-title">
      <div class="card-body">
      <header class="card-head">
        <h3 id="compose-members-title">容器列表</h3>
        <UiTag size="small" color="gray">{{ project.containers.length }} 个成员</UiTag>
      </header>
      <ComposeMemberTable :members="project.containers" />
      </div>
    </UiCard>

    <!-- A discovered project has no panel file: the agent answers 404 for its
         compose logs, so the pane is not mounted and no request is made. -->
    <ComposeLogPane
      v-if="project.panel_managed"
      :project="project.name"
      @open-full="emit('logs')"
    />
    <p v-else class="hint log-hint">
      仅识别项目没有面板管理的 compose 文件，编排日志不可用；成员日志见上方容器列表的「日志」。
    </p>

    <ComposeFilePanel :project="project" @saved="emit('changed')" />

    <DockerBackupPanel @changed="emit('changed')" />

    <UiCard class="card note" role="group" aria-labelledby="compose-note-title">
      <div class="card-body">
      <header class="card-head">
        <h3 id="compose-note-title">备注</h3>
        <UiTag size="small" color="gray">仅保存在此浏览器</UiTag>
        <span v-if="noteSaved" class="hint">已保存</span>
      </header>
      <UiInput
        v-model="note"
        placeholder="例如：升级前先备份、这个栈依赖哪台数据库"
        @blur="persistNote"
      />
      <p class="hint">备注不是 Compose 字段，不会写进 compose 文件，也不会同步到其他浏览器。</p>
      </div>
    </UiCard>
  </section>
</template>

<style scoped>
.detail {
  display: flex;
  min-width: 0;
  min-height: 0;
  flex-direction: column;
  gap: var(--sp-12);
  overflow: auto;
}

.detail-head {
  flex: 0 0 auto;
}

.detail-head-body {
  display: flex;
  min-width: 0;
  flex-wrap: wrap;
  align-items: flex-start;
  gap: var(--sp-8) var(--sp-16);
}

.back {
  display: none;
}

.title-block {
  min-width: 0;
  flex: 1 1 var(--size-360);
}

.title-block h2 {
  margin: 0;
  overflow: hidden;
  font-size: var(--fs-page);
  font-weight: 600;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.meta {
  display: flex;
  flex-wrap: wrap;
  gap: var(--sp-4) var(--sp-12);
  margin: var(--sp-4) 0;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.head-actions {
  display: flex;
  min-width: 0;
  flex-direction: column;
  align-items: flex-end;
  gap: var(--sp-4);
}

.row,
.tags,
.card-head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-4) var(--sp-8);
}

.card {
  flex: 0 0 auto;
}

.card-body {
  display: flex;
  min-width: 0;
  flex-direction: column;
  gap: var(--sp-8);
}

.card-head h3 {
  margin: 0;
  font-size: var(--fs-section);
  font-weight: 600;
}

.note {
  margin-bottom: var(--sp-4);
}

.mono {
  overflow-wrap: anywhere;
  font-family: var(--font-mono);
  font-size: var(--fs-hint);
}

.hint {
  margin: 0;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.log-hint {
  flex: 0 0 auto;
}

@media (max-width: 720px) {
  .back {
    display: inline-flex;
  }

  .head-actions {
    width: 100%;
    align-items: flex-start;
  }
}
</style>

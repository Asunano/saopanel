<script setup lang="ts">
// P9-5 file manager: the full server as a Windows Explorer-shaped page. The
// tree/table/dialogs are components and useExplorerPage owns behavior, so this
// SFC stays a thin binding layer.
import { PageShell, UiAlert, UiButton, UiCard, UiProgress, UiSelect } from '../../components/ui'
import { EmptyState } from '../../components/ui'
import { nodeState } from '../../composables/useNodeContext'
import FileCompressModal from './components/FileCompressModal.vue'
import FileEditorModal from './components/FileEditorModal.vue'
import FileExtractModal from './components/FileExtractModal.vue'
import FilePermissionModal from './components/FilePermissionModal.vue'
import FileSearchResults from './components/FileSearchResults.vue'
import FileTrashModal from './components/FileTrashModal.vue'
import ExplorerConflictDialog from './components/ExplorerConflictDialog.vue'
import ExplorerContextMenu from './components/ExplorerContextMenu.vue'
import ExplorerDeleteDialog from './components/ExplorerDeleteDialog.vue'
import ExplorerList from './components/ExplorerList.vue'
import ExplorerNameDialog from './components/ExplorerNameDialog.vue'
import ExplorerPropertiesDialog from './components/ExplorerPropertiesDialog.vue'
import ExplorerToolbar from './components/ExplorerToolbar.vue'
import ExplorerTree from './components/ExplorerTree.vue'
import { useExplorerPage } from './useExplorerPage'

const {
  browser, trash, isAdmin,
  editorOpen, editing, nameOpen, deleteOpen, deleteTargets, permissionOpen, permissionEntry,
  compressOpen, extractOpen, extractTarget, propertiesOpen, conflictOpen, conflictNames,
  trashOpen, contextOpen, contextX, contextY, contextEntry, contextSheet, uploadInput,
  nameMeta, nodeOptions, statusLine, editWritable,
  onNodeChange, openEntry, startNew, startRename, submitName, requestDelete, submitDelete,
  requestProperties, requestPermissions, submitPermission, requestCompress, submitCompress,
  requestExtract, submitExtract, askPaste, chooseConflict, copySelection, onContext, openRowMenu,
  withContext,
  upload, requestUpload, onUploadChange, onDropPaths, onDropFiles,
} = useExplorerPage()
</script>

<template>
  <PageShell fill>
    <UiAlert v-if="!isAdmin" type="warning" title="仅管理员可用">
      文件管理是完整 root 能力，只对管理员开放；当前账号不会发起任何文件请求。
    </UiAlert>
    <template v-else>
      <div class="nodebar">
        <span id="file-node-label" class="hint node-label">节点</span>
        <span class="node-select" role="group" aria-labelledby="file-node-label">
          <UiSelect
            :model-value="nodeState.nodeId"
            :options="nodeOptions"
            size="small"
            @change="onNodeChange"
          />
        </span>
        <span v-if="browser.rootsError.value" class="hint error">{{ browser.rootsError.value }}</span>
        <span class="hint node-hint">管理员可读写任意路径，敏感文件带红色标记。</span>
      </div>
      <UiCard class="explorer-card" flush fill>
        <section class="explorer">
          <ExplorerTree
            :current-dir="browser.currentDir.value"
            :hidden="browser.hidden.value"
            @navigate="browser.load"
            @trash="trashOpen = true"
            @drop-paths="onDropPaths"
            @drop-files="onDropFiles"
          />
          <div class="main">
            <ExplorerToolbar
              :current-dir="browser.currentDir.value"
              :breadcrumbs="browser.breadcrumbs.value"
              :can-back="browser.canBack.value"
              :can-forward="browser.canForward.value"
              :can-up="browser.canUp.value"
              :loading="browser.loading.value"
              :busy="browser.busy.value"
              :selected-count="browser.selectedCount.value"
              :hidden="browser.hidden.value"
              :view="browser.view.value"
              :can-paste="!!browser.clipboard.value"
              :clipboard-mode="browser.clipboard.value?.mode ?? null"
              :search-loading="browser.searchLoading.value"
              :search-query="browser.searchQuery.value"
              :search-active="browser.searchResult.value !== null || browser.searchLoading.value"
              @back="browser.goBack"
              @forward="browser.goForward"
              @up="browser.goUp"
              @refresh="browser.refresh"
              @navigate="browser.load"
              @new-folder="startNew('folder')"
              @new-file="startNew('file')"
              @upload="requestUpload"
              @download="browser.downloadSelection"
              @copy="copySelection('copy')"
              @cut="copySelection('cut')"
              @paste="askPaste"
              @rename="startRename"
              @delete="requestDelete"
              @properties="requestProperties()"
              @permissions="requestPermissions()"
              @compress="requestCompress"
              @extract="requestExtract()"
              @trash="trashOpen = true"
              @toggle-hidden="browser.toggleHidden"
              @view="browser.view.value = $event"
              @search="browser.search"
              @clear-search="browser.clearSearch"
              @update:search-query="browser.searchQuery.value = $event"
            />
            <div v-if="browser.transfer.value" class="transfer">
              <span class="hint">{{ browser.transfer.value.label }}</span>
              <!-- Arco's percent is a 0–1 ratio; transfer.percent is 0–99. -->
              <UiProgress
                :percent="Math.min(1, Math.max(0, browser.transfer.value.percent / 100))"
                size="small"
              />
              <UiButton size="small" @click="browser.cancelUpload">取消</UiButton>
            </div>
            <UiAlert v-if="browser.error.value && browser.entries.value.length" type="error" title="读取目录失败">
              {{ browser.error.value }}
            </UiAlert>
            <div class="body">
              <div v-if="browser.searchError.value" class="state">
                <UiAlert type="error">{{ browser.searchError.value }}</UiAlert>
              </div>
              <FileSearchResults
                v-else-if="browser.searchResult.value"
                :result="browser.searchResult.value"
                @open="openEntry"
                @clear="browser.clearSearch"
              />
              <EmptyState
                v-else-if="browser.error.value"
                kind="error"
                title="读取目录失败"
                :reason="browser.error.value"
                next="检查路径是否存在以及节点 agent 是否有权限，然后重试。"
              >
                <template #actions>
                  <UiButton type="primary" @click="browser.refresh">重试</UiButton>
                </template>
              </EmptyState>
              <ExplorerList
                v-else
                :entries="browser.sortedEntries.value"
                :selected="browser.selection.value"
                :loading="browser.loading.value"
                :loading-more="browser.loadingMore.value"
                :busy="browser.busy.value"
                :view="browser.view.value"
                :has-more="browser.hasMore.value"
                :total="browser.total.value"
                :current-dir="browser.currentDir.value"
                :sort-key="browser.sortKey.value"
                :sort-dir="browser.sortDir.value"
                :hidden="browser.hidden.value"
                :hidden-count="browser.hiddenCount.value"
                @toggle-hidden="browser.toggleHidden"
                @select="browser.select"
                @toggle="browser.select($event, { ctrlKey: true } as MouseEvent)"
                @open="openEntry"
                @context="onContext"
                @sort="browser.sortBy"
                @menu="openRowMenu"
                @load-more="browser.loadMore"
                @upload-files="upload"
                @move-paths="onDropPaths"
                @select-all="browser.selectAll"
                @clear-selection="browser.clearSelection"
              />
            </div>
            <footer class="status">
              <span>{{ statusLine }}</span>
              <span v-if="browser.selectedCount.value">已选择 {{ browser.selectedCount.value }} 项</span>
              <span v-if="browser.sortedEntries.value.some((entry) => entry.sensitive)" class="sensitive">
                当前目录含敏感文件（仅标记，允许访问）
              </span>
            </footer>
          </div>
        </section>
      </UiCard>

      <input ref="uploadInput" type="file" multiple class="hidden-input" @change="onUploadChange" />
      <ExplorerNameDialog
        v-model:visible="nameOpen"
        :title="nameMeta.title"
        :label="nameMeta.label"
        :hint="nameMeta.hint"
        :initial="nameMeta.initial"
        :busy="browser.busy.value"
        @submit="submitName"
      />
      <ExplorerDeleteDialog
        v-model:visible="deleteOpen"
        :entries="deleteTargets"
        :busy="browser.busy.value"
        @confirm="submitDelete"
      />
      <ExplorerPropertiesDialog
        v-model:visible="propertiesOpen"
        :entry="browser.properties.value"
        @permissions="requestPermissions"
      />
      <ExplorerConflictDialog
        v-model:visible="conflictOpen"
        :names="conflictNames"
        :busy="browser.busy.value"
        @choose="chooseConflict"
      />
      <FileEditorModal
        v-model:visible="editorOpen"
        :entry="editing"
        :busy="browser.busy.value"
        :writable="editWritable"
        @saved="editorOpen = false; browser.refresh()"
        @cancel="editorOpen = false; editing = null"
      />
      <FilePermissionModal
        v-model:visible="permissionOpen"
        :entry="permissionEntry"
        :busy="browser.busy.value"
        @submit="submitPermission"
      />
      <FileCompressModal
        v-model:visible="compressOpen"
        :current-dir="browser.currentDir.value"
        :count="browser.selectedCount.value"
        :busy="browser.busy.value"
        @submit="submitCompress"
      />
      <FileExtractModal
        v-model:visible="extractOpen"
        :entry="extractTarget"
        :current-dir="browser.currentDir.value"
        :busy="browser.busy.value"
        @submit="submitExtract"
      />
      <FileTrashModal
        v-model:visible="trashOpen"
        :entries="trash.entries.value"
        :keep-days="trash.keepDays.value"
        :root="trash.root.value"
        :loading="trash.loading.value"
        :busy="trash.busy.value"
        :error="trash.error.value"
        @refresh="trash.load"
        @restore="trash.restore"
        @purge="trash.purge"
        @clear="trash.clearAll"
      />
      <ExplorerContextMenu
        v-model:visible="contextOpen"
        :sheet="contextSheet"
        :x="contextX"
        :y="contextY"
        :entry="contextEntry"
        :selected-count="browser.selectedCount.value"
        :can-paste="!!browser.clipboard.value"
        :clipboard-mode="browser.clipboard.value?.mode ?? null"
        @open="withContext(openEntry)"
        @edit="withContext(openEntry)"
        @download="withContext(() => browser.downloadSelection())"
        @rename="startRename"
        @copy="copySelection('copy')"
        @cut="copySelection('cut')"
        @paste="askPaste"
        @delete="requestDelete"
        @permanent-delete="requestDelete"
        @properties="requestProperties(contextEntry)"
        @permissions="requestPermissions(contextEntry)"
        @compress="requestCompress"
        @extract="requestExtract(contextEntry)"
        @new-folder="startNew('folder')"
        @new-file="startNew('file')"
        @upload="requestUpload"
        @refresh="browser.refresh"
      />
    </template>
  </PageShell>
</template>

<style scoped>
.nodebar { display: flex; flex-wrap: wrap; align-items: center; gap: var(--sp-8); padding: 0 var(--sp-4) var(--sp-8); }
.node-label { flex: 0 0 auto; white-space: nowrap; }
.node-select { display: inline-flex; width: 240px; max-width: 100%; }
.node-select > * { width: 100%; min-width: 0; }
.error { color: rgb(var(--danger-6)); }

/* Geometry only: the card supplies the surface, its border and its radius, so
   the workbench no longer draws a second one inside the page canvas. */
.explorer-card { display: flex; flex: 1 1 auto; flex-direction: column; min-height: 0; overflow: hidden; }
/* A card body is painted in text-2, which is right for prose and wrong for a
   file listing: a name is the row's primary content, and Arco's own table
   cells render it in text-1. The pane restores that before the table inherits. */
.explorer { display: flex; min-width: 0; min-height: 0; flex: 1 1 auto; overflow: hidden; color: var(--color-text-1); }
.main { display: flex; min-width: 0; min-height: 0; flex: 1; flex-direction: column; }
.body { display: flex; min-height: 0; flex: 1; flex-direction: column; overflow: hidden; }
.state { padding: var(--sp-12); }
.transfer { display: flex; align-items: center; gap: var(--sp-12); padding: var(--sp-8) var(--sp-12); border-bottom: 1px solid var(--color-border-2); }
.status { display: flex; flex-wrap: wrap; align-items: center; gap: var(--sp-4) var(--sp-16); padding: var(--sp-8) var(--sp-12); border-top: 1px solid var(--color-border-2); color: var(--color-text-3); font-size: var(--fs-hint); }
.status .sensitive { color: rgb(var(--danger-6)); }
.hidden-input { display: none; }
@media (max-width: 900px) {
  /* The tree stacks above the listing and owns its own responsive width. */
  .explorer { flex-direction: column; }

  /* The standing explanation gets its own line before the select can be
     squeezed by it. */
  .node-hint { flex: 1 1 100%; }
}

@media (max-width: 720px) {
  /* On a phone the node picker is one row and the standing explanation moves
     to the page description; the long line used to wrap into three rows. */
  /* The topbar already has the node chip; a second selector costs a whole
     row on a phone and the two controls write the same state. */
  .nodebar { display: none; }
}
</style>

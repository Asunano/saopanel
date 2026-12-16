<script setup lang="ts">
// Project bundles on the compose detail pane (P12). Export lives in the action
// row (it is a property of this project); this card is the other direction: any
// panel bundle — including one exported from another node — can be restored
// here, under a new project name if the old one is taken.
import { ref } from 'vue'
import { UiAlert, UiButton, UiCard } from '../../../components/ui'
import BackupImportModal from './BackupImportModal.vue'

const emit = defineEmits<{ (e: 'changed'): void }>()
const importVisible = ref(false)
</script>

<template>
  <UiCard class="card" role="group" aria-labelledby="compose-backup-title">
    <div class="card-body">
      <header class="card-head">
        <h3 id="compose-backup-title">项目备份与迁移</h3>
      </header>

      <UiAlert type="info" title="导入一个项目包">
        备份包包含 compose 文件、镜像、命名卷和项目内的相对 bind。恢复只使用归档里的清单：
        不拉取镜像、不覆盖已存在的目录/卷/bind、不做跨架构转换。端口冲突可以就地改写成新的
        宿主端口，恢复时也可以指定 uid/gid。导出本项目的包在项目操作栏的「项目备份」。
      </UiAlert>

      <div class="row">
        <UiButton size="small" @click="importVisible = true">导入项目包</UiButton>
      </div>
    </div>

    <BackupImportModal v-model:visible="importVisible" @restored="emit('changed')" />
  </UiCard>
</template>

<style scoped>
.card-body {
  display: flex;
  min-width: 0;
  flex-direction: column;
  gap: var(--sp-8);
}

.card-head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-4) var(--sp-8);
}

.card-head h3 {
  margin: 0;
  font-size: var(--fs-section);
  font-weight: 600;
}

.row {
  display: flex;
  flex-wrap: wrap;
  gap: var(--sp-4);
}
</style>

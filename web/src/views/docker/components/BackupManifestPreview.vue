<script setup lang="ts">
// The validated manifest of a staged bundle. It is a preview, not an action:
// the operator sees exactly what the restore would create before it starts, and
// what the bundle could not carry is shown as a gap instead of being dropped.
import { computed } from 'vue'
import type { DockerBackupManifest } from '../../../api/docker'
import { UiAlert, UiTag } from '../../../components/ui'
import { formatBytes, formatDockerTime } from '../format'

const props = defineProps<{ manifest: DockerBackupManifest }>()

const source = computed(() => {
  const parts = [props.manifest.source.hostname || '未知主机', props.manifest.source.arch]
  if (props.manifest.source.docker_version) parts.push(`docker ${props.manifest.source.docker_version}`)
  return parts.join(' · ')
})
</script>

<template>
  <section class="preview" aria-label="备份包清单">
    <header class="head">
      <UiTag size="small" color="arcoblue">{{ manifest.format }}</UiTag>
      <strong class="mono">{{ manifest.project }}</strong>
      <span class="hint">{{ formatDockerTime(manifest.created_at) }}</span>
      <span class="hint">{{ source }}</span>
    </header>

    <UiAlert v-if="!manifest.consistent" type="warning" title="非一致快照">
      导出时项目仍在运行（或导出时选择不停止项目），卷和 bind 的数据可能对应不同时刻。
      恢复前请确认这份数据可用。
    </UiAlert>

    <dl class="facts">
      <div>
        <dt>服务</dt>
        <dd>{{ manifest.services.length ? manifest.services.join('、') : '—' }}</dd>
      </div>
      <div>
        <dt>原项目目录</dt>
        <dd class="mono">{{ manifest.project_dir }}</dd>
      </div>
      <div>
        <dt>compose 文件</dt>
        <dd>
          <span v-for="file in manifest.files" :key="file.path" class="chip mono">
            {{ file.path }} ({{ formatBytes(file.bytes) }})
          </span>
        </dd>
      </div>
      <div>
        <dt>镜像</dt>
        <dd>
          <span v-for="image in manifest.images" :key="image.archive" class="chip mono">
            {{ (image.refs?.length ? image.refs : [image.ref]).join(' / ') }}
            <template v-if="image.platform"> · {{ image.platform }}</template>
            · {{ formatBytes(image.bytes) }}
          </span>
          <span v-if="!manifest.images.length" class="hint">没有镜像</span>
        </dd>
      </div>
      <div>
        <dt>命名卷</dt>
        <dd>
          <span v-for="volume in manifest.volumes" :key="volume.archive" class="chip mono">
            {{ volume.name }} · {{ volume.driver }} · {{ formatBytes(volume.bytes) }}
          </span>
          <span v-if="!manifest.volumes.length" class="hint">没有命名卷</span>
        </dd>
      </div>
      <div>
        <dt>项目内 bind</dt>
        <dd>
          <span v-for="bind in manifest.binds" :key="bind.archive" class="chip mono">
            {{ bind.source }} · {{ bind.files }} 个文件 · {{ bind.mode }} ·
            {{ bind.uid }}:{{ bind.gid }}
          </span>
          <span v-if="!manifest.binds.length" class="hint">没有 bind</span>
        </dd>
      </div>
    </dl>

    <div v-if="manifest.warnings?.length" class="block">
      <p class="label">警告（导出时已跳过）</p>
      <ul class="list">
        <li v-for="item in manifest.warnings" :key="item">{{ item }}</li>
      </ul>
    </div>
    <div v-if="manifest.unsupported?.length" class="block">
      <p class="label">未打包（恢复后需要手工准备）</p>
      <ul class="list">
        <li v-for="item in manifest.unsupported" :key="item">{{ item }}</li>
      </ul>
    </div>
  </section>
</template>

<style scoped>
.preview {
  display: flex;
  min-width: 0;
  flex-direction: column;
  gap: var(--sp-8);
}

.head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-4) var(--sp-8);
}

.facts {
  display: flex;
  flex-direction: column;
  gap: var(--sp-4);
  margin: 0;
}

.facts > div {
  display: flex;
  min-width: 0;
  flex-wrap: wrap;
  gap: var(--sp-4) var(--sp-8);
}

dt {
  flex: 0 0 var(--size-96);
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

dd {
  display: flex;
  min-width: 0;
  flex-wrap: wrap;
  gap: var(--sp-4);
  margin: 0;
  overflow-wrap: anywhere;
  color: var(--color-text-2);
  font-size: var(--fs-hint);
}

.chip {
  padding: 0 var(--sp-4);
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-small);
  background: var(--color-fill-1);
}

.block {
  min-width: 0;
}

.label {
  margin: 0;
  color: var(--color-text-2);
  font-size: var(--fs-hint);
  font-weight: 600;
}

.list {
  margin: var(--sp-4) 0 0;
  padding-left: var(--sp-16);
  color: var(--color-text-2);
  font-size: var(--fs-hint);
}

.mono {
  font-family: var(--font-mono);
  font-size: var(--fs-hint);
}

.hint {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}
</style>

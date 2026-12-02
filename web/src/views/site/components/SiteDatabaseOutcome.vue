<script setup lang="ts">
// The site is already committed when this panel is shown. It never claims the
// database operation succeeded, and it leaves the site and any created database
// in place while the operator retries or closes.
import { computed } from 'vue'
import { UiAlert } from '../../../components/ui'
import type { ManagedDatabase } from '../../../api/database'
import type { Site } from '../../../api/site'

const props = defineProps<{
  site: Site
  database: ManagedDatabase | null
  error: string
}>()

const databaseState = computed(() =>
  props.database
    ? `数据库 ${props.database.name} 已创建，但尚未绑定到站点。`
    : '数据库尚未创建。',
)
</script>

<template>
  <div class="outcome">
    <UiAlert type="error">
      <strong>站点已创建但数据库失败</strong>
      <p>{{ error }}</p>
    </UiAlert>

    <div class="summary">
      <div>
        <span class="label">站点</span>
        <strong>{{ site.name || site.id }}</strong>
        <code v-if="site.name && site.name !== site.id">{{ site.id }}</code>
      </div>
      <div>
        <span class="label">站点目录</span>
        <code>{{ site.root }}</code>
      </div>
      <div>
        <span class="label">数据库状态</span>
        <span>{{ databaseState }}</span>
      </div>
    </div>

    <p class="hint">
      站点配置已经保存。可以重试数据库操作，或关闭后从站点详情继续处理；
      关闭不会删除站点或已经创建的数据库。
    </p>
  </div>
</template>

<style scoped>
.outcome,
.summary {
  display: flex;
  flex-direction: column;
  gap: var(--sp-12);
}

.summary {
  gap: var(--sp-8);
  padding: var(--sp-12);
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-medium);
  background: var(--color-fill-1);
}

.summary > div {
  display: flex;
  min-width: 0;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
}

.label {
  min-width: 72px;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.summary code {
  overflow-wrap: anywhere;
}

.hint {
  margin: 0;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

p {
  margin: var(--sp-4) 0 0;
}
</style>

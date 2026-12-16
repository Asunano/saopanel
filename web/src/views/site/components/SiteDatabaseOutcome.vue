<script setup lang="ts">
// The site is already committed when this panel is shown. It never claims the
// database operation succeeded, and it leaves the site and any created database
// in place while the operator retries or closes.
import { computed } from 'vue'
import { UiAlert, UiDescriptions } from '../../../components/ui'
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

// Three label/value facts: the same shape the overview tab already uses, so the
// row styling is Arco's descriptions rather than a hand-built box.
const facts = computed(() => [
  {
    label: '站点',
    value:
      props.site.name && props.site.name !== props.site.id
        ? `${props.site.name}（${props.site.id}）`
        : props.site.id,
  },
  { label: '站点目录', value: props.site.root },
  { label: '数据库状态', value: databaseState.value },
])
</script>

<template>
  <div class="outcome">
    <UiAlert type="error">
      <strong>站点已创建但数据库失败</strong>
      <p>{{ error }}</p>
    </UiAlert>

    <UiDescriptions :data="facts" :column="1" />

    <p class="hint">
      站点配置已经保存。可以重试数据库操作，或关闭后从站点详情继续处理；
      关闭不会删除站点或已经创建的数据库。
    </p>
  </div>
</template>

<style scoped>
/* The panel replaces the form in the same dialog, so it fades in on its own
   instead of snapping over the fields; reduced motion drops the fade. */
.outcome {
  display: flex;
  flex-direction: column;
  gap: var(--sp-12);
  animation: outcome-in 0.18s ease both;
}

@keyframes outcome-in {
  from {
    opacity: 0;
    transform: translateY(var(--sp-4));
  }

  to {
    opacity: 1;
    transform: none;
  }
}

@media (prefers-reduced-motion: reduce) {
  .outcome {
    animation: none;
  }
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

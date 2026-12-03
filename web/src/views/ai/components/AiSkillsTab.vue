<script setup lang="ts">
// Five scenarios, one switch each. The switches are the operator's tool-noise
// control: a disabled scenario removes the tools no enabled scenario also uses.
import { computed, onMounted, ref } from 'vue'
import { describeApiError } from '../../../errors'
import {
  UiAlert, UiButton, UiCard, UiSkeleton, UiSwitch, UiTag, reportError, toast,
} from '../../../components/ui'
import { listSkills, saveSkills, type Skill } from '../../../api/aiAdmin'

const skills = ref<Skill[]>([])
const loading = ref(true)
const saving = ref('')
const error = ref('')

const enabledCount = computed(() => skills.value.filter((skill) => skill.enabled).length)

async function load() {
  loading.value = true
  try {
    skills.value = await listSkills()
    error.value = ''
  } catch (e) {
    error.value = describeApiError(e, '读取技能配置失败')
  } finally {
    loading.value = false
  }
}

async function toggle(skill: Skill, enabled: boolean) {
  if (saving.value) return
  const before = skill.enabled
  skill.enabled = enabled
  saving.value = skill.id
  try {
    skills.value = await saveSkills([{ id: skill.id, enabled }])
  } catch (e) {
    skill.enabled = before
    toast.error(reportError(e, '保存技能开关失败'))
  } finally {
    saving.value = ''
  }
}

onMounted(load)
</script>

<template>
  <div class="skills-head">
    <div>
      <h2 class="section-title">技能包</h2>
      <p class="hint">
        已启用 {{ enabledCount }} / {{ skills.length }}。技能决定系统提示、检查清单和可见工具；
        关闭“部署上线”等场景后，其独占工具不会再进入模型上下文。
      </p>
    </div>
    <UiButton :loading="loading" @click="load">刷新</UiButton>
  </div>

  <UiAlert v-if="error" type="error" title="技能配置读取失败">
    {{ error }}
    <template #action><UiButton size="small" @click="load">重试</UiButton></template>
  </UiAlert>
  <UiAlert v-else type="info" title="默认只开故障诊断与安全体检">
    部署、性能、备份场景按需开启；开启后才推荐使用对应工具，写操作仍然逐次审批。
  </UiAlert>

  <UiSkeleton v-if="loading && !skills.length" :animation="true" />
  <div v-else class="skills-grid">
    <UiCard v-for="skill in skills" :key="skill.id" :bordered="false" class="skill-card">
      <div class="skill-head">
        <div class="skill-title-row">
          <h3 class="skill-title">{{ skill.title }}</h3>
          <UiTag size="small" :color="skill.enabled ? 'green' : 'gray'">
            {{ skill.enabled ? '已启用' : '已关闭' }}
          </UiTag>
        </div>
        <UiSwitch
          :model-value="skill.enabled"
          :loading="saving === skill.id"
          :disabled="!!saving"
          :aria-label="`${skill.title}开关`"
          @change="toggle(skill, Boolean($event))"
        />
      </div>
      <p class="skill-desc">{{ skill.description }}</p>

      <div class="tool-chips">
        <code v-for="tool in skill.tools" :key="tool" class="tool-chip">{{ tool }}</code>
      </div>

      <details class="skill-detail">
        <summary>检查清单与输出格式</summary>
        <ul class="checklist">
          <li v-for="item in skill.checklist" :key="item">{{ item }}</li>
        </ul>
        <p class="prompt">{{ skill.system_prompt }}</p>
        <pre class="template">{{ skill.output_template }}</pre>
      </details>
    </UiCard>
  </div>
</template>

<style scoped>
.skills-head {
  display: flex;
  flex-wrap: wrap;
  align-items: flex-start;
  justify-content: space-between;
  gap: var(--sp-12);
}

.section-title {
  margin: 0 0 var(--sp-4);
  font-size: var(--fs-section);
  font-weight: 600;
}

.hint {
  margin: 0;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.skills-grid {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(300px, 1fr));
  gap: var(--sp-16);
  align-items: start;
}

.skill-card {
  min-width: 0;
}

.skill-head {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: var(--sp-12);
}

.skill-title-row {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
}

.skill-title {
  margin: 0;
  font-size: var(--fs-section);
  font-weight: 600;
}

.skill-desc {
  margin: var(--sp-8) 0 var(--sp-12);
  color: var(--color-text-2);
  line-height: 1.6;
}

.tool-chips {
  display: flex;
  flex-wrap: wrap;
  gap: var(--sp-4);
}

.tool-chip {
  padding: var(--sp-4) var(--sp-8);
  border-radius: var(--border-radius-small);
  background: var(--color-fill-2);
  color: var(--color-text-2);
  font-size: var(--fs-hint);
}

.skill-detail {
  margin-top: var(--sp-12);
  color: var(--color-text-2);
  font-size: var(--fs-hint);
}

.skill-detail summary {
  cursor: pointer;
  color: var(--color-text-2);
}

.checklist {
  margin: var(--sp-8) 0;
  padding-left: var(--sp-16);
  line-height: 1.7;
}

.prompt {
  margin: var(--sp-8) 0;
  line-height: 1.6;
}

.template {
  margin: 0;
  padding: var(--sp-8);
  border-radius: var(--border-radius-small);
  background: var(--color-fill-1);
  font-family: var(--font-mono);
  font-size: var(--fs-hint);
  overflow-x: auto;
  white-space: pre-wrap;
}
</style>

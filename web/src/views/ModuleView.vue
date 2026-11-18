<script setup lang="ts">
import { computed } from 'vue'
import { useRoute } from 'vue-router'
import { NAlert } from 'naive-ui'
import { menu } from '../state'
import HomeView from './HomeView.vue'
import EntrancePanel from './EntrancePanel.vue'
import AppIcon from '../components/AppIcon.vue'

// One route resolves every registered module. Which view renders is decided by
// the `component` field the registry publishes, not by a name switch in the
// frontend — that is how a disabled module also disappears from routing.
const route = useRoute()

const current = computed(() => menu.modules.find((m) => m.path === route.path))
</script>

<template>
  <HomeView v-if="current?.component === 'home'" />
  <EntrancePanel v-else-if="current?.component === 'entrance'" />

  <div v-else-if="current" class="page">
    <section class="card placeholder">
      <span class="placeholder-icon"><AppIcon :name="current.icon" :size="26" /></span>
      <h2>{{ current.title }}</h2>
      <p class="muted">
        该模块已注册，业务页面会在对应里程碑提供。当前版本只交付骨架：菜单、路由与调用入口都已就位。
      </p>
      <dl class="meta">
        <div><dt>模块</dt><dd>{{ current.name }}</dd></div>
        <div><dt>路由</dt><dd>{{ current.path }}</dd></div>
      </dl>
    </section>
  </div>

  <div v-else class="page">
    <NAlert type="warning" :bordered="false">
      该模块未启用或不存在，可能已在配置中禁用。
    </NAlert>
  </div>
</template>

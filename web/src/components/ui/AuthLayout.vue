<script setup lang="ts">
// The public entry pages share one frame. The left panel explains what the
// product is before a password is typed; the right panel stays narrow enough
// for a single-column form. Below the tablet breakpoint the explanation turns
// into a compact masthead instead of competing with the form for height.
import UiCard from './UiCard.vue'

withDefaults(
  defineProps<{
    title: string
    subtitle?: string
    eyebrow?: string
  }>(),
  { subtitle: '', eyebrow: '' },
)
</script>

<template>
  <div class="auth-layout">
    <aside class="auth-hero">
      <div class="auth-brand">
        <span class="brand-mark">S</span>
        <span class="brand-name">saopanel</span>
      </div>

      <div class="auth-hero-copy">
        <p class="auth-kicker">SERVER CONTROL PLANE</p>
        <h2 class="auth-hero-title">一台服务器，<br />一个清晰的控制面。</h2>
        <p class="auth-lede">
          站点、数据库、安全、文件与容器在同一条操作链里；每一次改动都有预演、确认和审计。
        </p>
        <ul class="auth-features">
          <li>单机接管，不依赖云端控制面</li>
          <li>写操作先预演，危险动作需确认</li>
          <li>AI 可选，关闭时面板仍完整可用</li>
        </ul>
      </div>

      <p class="auth-hero-foot">本地优先 · 可离线 · 操作可追溯</p>
      <span class="auth-orb auth-orb-a" aria-hidden="true" />
      <span class="auth-orb auth-orb-b" aria-hidden="true" />
    </aside>

    <main class="auth-main">
      <UiCard class="auth-card" :bordered="false">
        <div class="auth-brand auth-brand-mobile">
          <span class="brand-mark">S</span>
          <span class="brand-name">saopanel</span>
        </div>
        <header class="auth-head">
          <p v-if="eyebrow" class="auth-eyebrow">{{ eyebrow }}</p>
          <h1 class="auth-title">{{ title }}</h1>
          <p v-if="subtitle" class="auth-sub">{{ subtitle }}</p>
        </header>
        <slot />
        <footer v-if="$slots.footer" class="auth-foot">
          <slot name="footer" />
        </footer>
      </UiCard>
      <p class="auth-note">自托管服务器面板 · 会持续校验你的登录状态</p>
    </main>
  </div>
</template>

<style scoped>
.auth-layout {
  display: grid;
  grid-template-columns: minmax(0, 1.08fr) minmax(420px, 0.92fr);
  min-height: 100%;
  min-height: 100dvh;
  background: var(--color-fill-2);
}

.auth-hero {
  position: relative;
  display: flex;
  min-height: 100%;
  flex-direction: column;
  justify-content: space-between;
  overflow: hidden;
  padding: var(--sp-32);
  background:
    linear-gradient(148deg, rgba(var(--primary-7), 0.98), rgba(var(--primary-6), 0.9)),
    var(--color-bg-1);
  color: var(--color-white);
}

.auth-brand {
  position: relative;
  z-index: 1;
  display: flex;
  align-items: center;
  gap: var(--sp-8);
}

.auth-hero .brand-mark {
  background: rgba(255, 255, 255, 0.18);
  color: var(--color-white);
}

.auth-hero .brand-name {
  color: var(--color-white);
}

.auth-hero-copy {
  position: relative;
  z-index: 1;
  max-width: 640px;
  margin: var(--sp-32) 0;
}

.auth-kicker,
.auth-eyebrow {
  margin: 0 0 var(--sp-8);
  color: rgba(255, 255, 255, 0.72);
  font-size: var(--fs-hint);
  font-weight: 600;
  letter-spacing: 0.1em;
}

.auth-hero-title {
  margin: 0;
  font-size: var(--fs-hero);
  font-weight: 600;
  line-height: 1.25;
}

.auth-lede {
  max-width: 540px;
  margin: var(--sp-16) 0 0;
  color: rgba(255, 255, 255, 0.78);
  font-size: var(--fs-body);
  line-height: 1.7;
}

.auth-features {
  display: flex;
  flex-direction: column;
  gap: var(--sp-8);
  margin: var(--sp-24) 0 0;
  padding: 0;
  color: rgba(255, 255, 255, 0.86);
  font-size: var(--fs-body);
  list-style: none;
}

.auth-features li {
  display: flex;
  align-items: baseline;
  gap: var(--sp-8);
}

.auth-features li::before {
  content: '';
  width: 6px;
  height: 6px;
  flex: 0 0 6px;
  border-radius: var(--border-radius-round);
  background: rgba(255, 255, 255, 0.72);
}

.auth-hero-foot {
  position: relative;
  z-index: 1;
  margin: 0;
  color: rgba(255, 255, 255, 0.6);
  font-size: var(--fs-hint);
}

.auth-orb {
  position: absolute;
  border: 1px solid rgba(255, 255, 255, 0.16);
  border-radius: 50%;
  pointer-events: none;
}

.auth-orb-a {
  right: -80px;
  bottom: -120px;
  width: 320px;
  height: 320px;
}

.auth-orb-b {
  right: 90px;
  bottom: 40px;
  width: 96px;
  height: 96px;
  background: rgba(255, 255, 255, 0.06);
}

.auth-main {
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: var(--sp-16);
  padding: var(--sp-32);
}

.auth-card {
  width: 100%;
  max-width: 460px;
  padding: var(--sp-8);
  border-color: var(--color-border);
  box-shadow: 0 18px 48px rgba(0, 0, 0, 0.08);
}

.auth-brand-mobile {
  display: none;
  margin-bottom: var(--sp-16);
}

.auth-head {
  margin-bottom: var(--sp-16);
}

.auth-title {
  margin: 0;
  font-size: var(--fs-hero);
  font-weight: 600;
  line-height: 1.3;
}

.auth-eyebrow {
  color: rgb(var(--primary-6));
}

.auth-sub {
  margin: var(--sp-8) 0 0;
  color: var(--color-text-3);
  font-size: var(--fs-body);
  line-height: 1.6;
}

.auth-foot {
  margin-top: var(--sp-16);
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.auth-note {
  margin: 0;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
  text-align: center;
}

@media (max-width: 960px) {
  .auth-layout {
    display: block;
  }

  .auth-hero {
    min-height: auto;
    padding: var(--sp-24);
  }

  .auth-hero-copy {
    margin: var(--sp-24) 0 0;
  }

  .auth-lede,
  .auth-features,
  .auth-hero-foot {
    display: none;
  }

  .auth-main {
    gap: var(--sp-12);
    padding: var(--sp-24);
  }

  .auth-brand-mobile {
    display: flex;
  }
}

@media (max-width: 480px) {
  .auth-hero {
    padding: var(--sp-16);
  }

  .auth-hero-copy {
    margin-top: var(--sp-16);
  }

  .auth-hero-title {
    font-size: var(--fs-page);
  }

  .auth-main {
    padding: var(--sp-12) var(--sp-12) var(--sp-24);
  }

  .auth-card {
    padding: 0;
    border: 0;
    box-shadow: none;
  }
}
</style>

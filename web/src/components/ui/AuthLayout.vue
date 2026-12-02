<script setup lang="ts">
// The public entry pages share one frame: a single centred card on the panel's
// own background. There is no marketing panel — whoever opens this page already
// knows what they installed, and the card itself carries the identity, the one
// action and the footnote. Below the tablet breakpoint the card loses its
// border and shadow and uses the page padding instead.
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
    <main class="auth-main">
      <UiCard class="auth-card" :bordered="false">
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
  display: flex;
  min-height: 100%;
  min-height: 100dvh;
  align-items: center;
  justify-content: center;
  padding: var(--sp-32);
  background: var(--color-fill-2);
}

.auth-main {
  display: flex;
  width: 100%;
  max-width: 460px;
  flex-direction: column;
  align-items: stretch;
  gap: var(--sp-16);
}

.auth-card {
  width: 100%;
  padding: var(--sp-8);
  border-color: var(--color-border);
  box-shadow: var(--shadow-overlay-soft);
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
  margin: 0 0 var(--sp-8);
  color: rgb(var(--primary-6));
  font-size: var(--fs-hint);
  font-weight: 600;
  letter-spacing: 0.1em;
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

@media (max-width: 480px) {
  .auth-layout {
    align-items: flex-start;
    padding: var(--sp-16) var(--sp-12) var(--sp-24);
  }

  .auth-main {
    gap: var(--sp-12);
  }

  /* On a phone the card is the page: no border, no shadow, no inner padding
     beyond what the form needs. */
  .auth-card {
    padding: 0;
    border: 0;
    box-shadow: none;
  }
}
</style>

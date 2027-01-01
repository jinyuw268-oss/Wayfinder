<!--
  登录 / 设密页的居中卡片外壳:品牌标记、管理手机入口和面板表单。两种入口相互独立。
  品牌标记与外壳侧栏用同一个组件(components/BrandMark.vue),颜色取自 tokens.css。
-->
<script setup lang="ts">
import BrandMark from '@/components/BrandMark.vue'
import { AdminPhoneBinding } from '@/views/shared'

defineProps<{ description: string }>()
</script>

<template>
  <div class="auth">
    <main class="auth__card wf-card">
      <header class="auth__head">
        <BrandMark :size="44" />
        <h1 class="auth__brand">Wayfinder<span class="auth__brand-sub">（寻路）</span></h1>
      </header>
      <div class="auth__phone">
        <AdminPhoneBinding />
        <p class="wf-secondary">绑定手机无需面板密码。</p>
      </div>
      <div class="auth__panel">
        <p class="auth__desc wf-secondary">{{ description }}</p>
        <slot />
      </div>
    </main>
  </div>
</template>

<style scoped>
.auth {
  min-height: 100vh;
  display: flex;
  align-items: center;
  justify-content: center;
  padding: var(--wf-space-6) var(--wf-space-4);
  background: var(--wf-bg);
}

.auth__card {
  width: 100%;
  max-width: 380px;
  padding: var(--wf-space-6);
  box-shadow: var(--wf-shadow-lg);
}

.auth__head {
  display: flex;
  flex-direction: column;
  align-items: center;
  text-align: center;
  gap: var(--wf-space-2);
  margin-bottom: var(--wf-space-5);
}

/* 品牌文字连写成「Wayfinder（寻路）」,全角括号自带间隔,不再另加间距。 */
.auth__brand {
  font-size: var(--wf-text-xl);
}

.auth__brand-sub {
  font-size: var(--wf-text-sm);
  font-weight: var(--wf-weight-medium);
  color: var(--wf-text-3);
}

.auth__phone {
  display: grid;
  text-align: center;
  gap: var(--wf-space-2);
}

.auth__panel {
  border-top: var(--wf-border-width) solid var(--wf-border);
  padding-top: var(--wf-space-4);
  margin-top: var(--wf-space-4);
}

/* 在同一台手机上截取定位码时，不把已填的表单留在背景中。 */
.auth__phone:has(dialog[open]) + .auth__panel {
  visibility: hidden;
}

.auth__desc {
  font-size: var(--wf-text-sm);
  margin-bottom: var(--wf-space-3);
}
</style>

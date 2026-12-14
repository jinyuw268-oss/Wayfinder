<!--
  登录 / 设密页的居中卡片外壳:品牌标记 +「Wayfinder（寻路）」+ 一句说明 + 内容插槽(整页 bare 布局,无侧栏)。
  品牌标记与外壳侧栏用同一个组件(components/BrandMark.vue),颜色取自 tokens.css。
-->
<script setup lang="ts">
import BrandMark from '@/components/BrandMark.vue'

defineProps<{ description: string }>()
</script>

<template>
  <div class="auth">
    <main class="auth__card wf-card">
      <header class="auth__head">
        <BrandMark :size="44" />
        <h1 class="auth__brand">Wayfinder<span class="auth__brand-sub">（寻路）</span></h1>
        <p class="auth__desc wf-secondary">{{ description }}</p>
      </header>
      <slot />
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

.auth__desc {
  font-size: var(--wf-text-sm);
}
</style>

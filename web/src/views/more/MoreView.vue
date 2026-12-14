<!-- 手机底部收起的入口:日志、规则、指南。桌面侧栏仍直接列出这三项。 -->
<script setup lang="ts">
import { BookOpen, Route, ScrollText } from '@lucide/vue'
import { RouterLink } from 'vue-router'

const items = [
  { name: 'logs', title: '日志', icon: ScrollText },
  { name: 'rules', title: '规则', icon: Route },
  { name: 'guide', title: '指南', icon: BookOpen },
] as const
</script>

<template>
  <section class="more">
    <h1>更多</h1>
    <nav class="more__list" aria-label="更多">
      <RouterLink v-for="item in items" :key="item.name" class="more__link" :to="{ name: item.name }">
        <component :is="item.icon" :size="18" aria-hidden="true" />
        <span>{{ item.title }}</span>
      </RouterLink>
    </nav>
  </section>
</template>

<style scoped>
.more {
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-4);
}

.more__list {
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-2);
}

.more__link {
  display: flex;
  align-items: center;
  gap: var(--wf-space-3);
  min-height: var(--wf-touch-min);
  padding: 0 var(--wf-space-4);
  border-radius: var(--wf-radius-lg);
  background: var(--wf-surface);
  box-shadow: var(--wf-shadow-card);
  color: var(--wf-text);
  font-weight: var(--wf-weight-bold);
  text-decoration: none;
}

.more__link:hover {
  background: var(--wf-surface-hover);
  text-decoration: none;
}
</style>

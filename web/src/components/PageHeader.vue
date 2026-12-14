<!-- 页面标题栏(契约文件:改动需同步 contracts.lock):标题 + 可选说明 + 右侧操作区(默认插槽)。 -->
<script setup lang="ts">
defineProps<{ title: string; description?: string }>()
</script>

<template>
  <header class="page-header">
    <div class="page-header__text">
      <h1>
        {{ title }}
        <slot name="beside" />
      </h1>
      <p v-if="description" class="wf-muted">{{ description }}</p>
    </div>
    <div class="page-header__actions"><slot /></div>
  </header>
</template>

<style scoped>
.page-header {
  display: flex;
  align-items: flex-end;
  gap: var(--wf-space-4);
  flex-wrap: wrap;
  margin-bottom: var(--wf-space-4);
}

.page-header__text {
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-1);
  min-width: 0;
}

.page-header h1 {
  display: flex;
  align-items: center;
  gap: var(--wf-space-1);
}

.page-header__actions {
  margin-left: auto;
  display: flex;
  gap: var(--wf-space-2);
  flex-wrap: wrap;
}
</style>

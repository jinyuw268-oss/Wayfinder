<!--
  品牌标记(契约文件:改动需同步 contracts.lock):圆角方块 + 指北环 + 指针。外壳侧栏与登录 / 设密页共用这一个组件。
  方块用强调色,环与指针用强调色上的前景色(tokens.css 的 --wf-on-accent),不写死颜色。
-->
<script setup lang="ts">
withDefaults(defineProps<{ size?: number }>(), { size: 26 })
</script>

<template>
  <svg :width="size" :height="size" viewBox="0 0 32 32" aria-hidden="true" class="brand-mark">
    <rect x="3" y="3" width="26" height="26" rx="7" fill="var(--wf-accent)" />
    <circle cx="16" cy="16" r="8.5" fill="none" stroke="var(--wf-on-accent)" stroke-width="2" />
    <path d="M20 12 17.3 17.3 12 20l2.7-5.3z" fill="var(--wf-on-accent)" />
  </svg>
</template>

<style scoped>
.brand-mark {
  display: block;
  flex: none;
}
</style>

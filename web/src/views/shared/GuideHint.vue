<!--
  设置项旁的简短提示:一两句说明(默认插槽)加「详见接入指南」,链到指南里对应的坑点条目。
  链接在新标签页打开:设置页的草稿与编辑对话框没有离开确认,同页跳转会丢掉还没保存的修改。
  用法:<GuideHint topic="encrypted-dns">设备或浏览器开了加密 DNS 时……</GuideHint>
-->
<script setup lang="ts">
import { computed } from 'vue'
import { ExternalLink } from '@lucide/vue'
import { guideHref, type GuideTopic } from './guide'

const props = defineProps<{ topic: GuideTopic }>()
const href = computed(() => guideHref(props.topic))
</script>

<template>
  <p class="wf-field__hint guide-hint">
    <slot />
    <a :href="href" target="_blank" rel="noopener" aria-label="详见接入指南（在新标签页打开）">详见接入指南</a>
    <ExternalLink :size="12" aria-hidden="true" class="guide-hint__icon" />
  </p>
</template>

<style scoped>
.guide-hint__icon {
  margin-left: 2px;
  vertical-align: -1px;
  color: var(--wf-accent);
}
</style>

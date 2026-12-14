<!-- 引用的显示:种类标签 + 名字;对象已不存在、列表读取失败时如实说明,不编名字。用法:<MemberRefLabel :value="entry.exit" /> -->
<script setup lang="ts">
import { computed } from 'vue'
import type { MemberRef } from '@/api'
import { useRefCatalog } from './catalog'

const props = defineProps<{
  value?: MemberRef
  /** 未选择时显示的文字,缺省「未选择」。 */
  emptyText?: string
}>()

const catalog = useRefCatalog()
const r = computed(() => catalog.resolve(props.value))
const special = computed(() => r.value.kind === 'direct' || r.value.kind === 'reject')
const displayName = computed(() => (r.value.state === 'empty' && props.emptyText ? props.emptyText : r.value.name))
const nameClass = computed(() => ({
  'wf-muted': r.value.state === 'empty' || r.value.state === 'loading',
  'ref-label__name--bad': r.value.state === 'missing' || r.value.state === 'error',
}))
</script>

<template>
  <span class="ref-label" :title="r.note">
    <span v-if="r.kind" class="wf-tag" :class="{ 'wf-tag--danger': r.kind === 'reject' }">{{ r.kindLabel }}</span>
    <span v-if="!special" class="ref-label__name wf-truncate" :class="nameClass">{{ displayName }}</span>
  </span>
</template>

<style scoped>
.ref-label {
  display: inline-flex;
  align-items: center;
  gap: var(--wf-space-2);
  min-width: 0;
  max-width: 100%;
}

.ref-label__name {
  min-width: 0;
}

.ref-label__name--bad {
  color: var(--wf-danger);
}
</style>

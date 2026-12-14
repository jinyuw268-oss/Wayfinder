<!--
  「规则推算」卡片:依据当前设置推算目标命中的规则与出口,不真实访问;给了来源终端时按终端策略推算,并在结果里写明;
  读取失败显示原因并自动重试。
-->
<script setup lang="ts">
import { computed, useId } from 'vue'
import type { RouteTrace, RuleLookupSource } from '@/api'
import EmptyState from '@/components/EmptyState.vue'
import type { Resource } from '@/composables/useResource'
import { ResourceState } from '@/views/shared'
import { describeLookupSource } from '../lookupSource'
import TraceSteps from './TraceSteps.vue'

const props = defineProps<{
  resource: Resource<RouteTrace>
  /** 已提交推算的内容;为空表示还没有推算过。 */
  query: string
  /** 已提交推算的来源终端;为空表示只按目标分流推算。 */
  source?: RuleLookupSource
}>()

const titleId = useId()
const origin = computed(() => {
  const s = describeLookupSource(props.source)
  return s ? '按当前设置推算。来源是这台终端。没有真实访问。' : '按当前设置推算。不指定来源终端。没有真实访问。'
})
</script>

<template>
  <section class="wf-card rules-card" :aria-labelledby="titleId">
    <header class="rules-card__head">
      <h2 :id="titleId" class="wf-card__title">规则推算</h2>
      <p class="rules-card__desc wf-secondary">依据当前设置推算，不会真实访问目标；设置有变化时自动重新推算。</p>
    </header>
    <EmptyState
      v-if="!query"
      title="还没有推算"
      description="回车看命中的规则和出口。"
      help="可以输入域名、IP 或关键字。"
    />
    <ResourceState v-else :resource="resource" loading-label="正在推算…">
      <template #default="{ data }">
        <TraceSteps :key="data.target" :trace="data" :origin="origin" />
      </template>
    </ResourceState>
  </section>
</template>

<style scoped>
.rules-card {
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-3);
  min-width: 0;
}

.rules-card__head {
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-1);
}

.rules-card__desc {
  font-size: var(--wf-text-sm);
}
</style>

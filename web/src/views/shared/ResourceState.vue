<!--
  读取状态的统一外壳(配合 composables/useResource):首次读取显示「正在读取」,无数据且失败显示错误(含倒计时与立即重试);
  有旧数据但刷新失败时照常渲染默认插槽,并在上方用紧凑错误说明显示的是上次读到的数据;可选空状态。
  两种错误都用 ReadErrorBlock 显示:下方补上后端 message 之外的信息(需先停用的服务、要等的秒数、内核状态码与原文),没有就不显示。
  用法:<ResourceState :resource="dns" empty> <template #default="{ data }">…</template> </ResourceState>
-->
<script setup lang="ts" generic="T">
import { computed } from 'vue'
import LoadingState from '@/components/LoadingState.vue'
import EmptyState from '@/components/EmptyState.vue'
import type { Resource } from '@/composables/useResource'
import ReadErrorBlock from './ReadErrorBlock.vue'

const props = withDefaults(
  defineProps<{
    resource: Resource<T>
    /** 读取中的文案。 */
    loadingLabel?: string
    /** 数组为空时显示空状态;非数组数据不受影响。 */
    empty?: boolean
    emptyTitle?: string
    emptyDescription?: string
    /** 带旧数据刷新失败时的紧凑错误前缀。 */
    staleLabel?: string
  }>(),
  {
    loadingLabel: undefined,
    empty: false,
    emptyTitle: '暂无数据',
    emptyDescription: undefined,
    staleLabel: '显示的是上次读到的数据',
  },
)

defineSlots<{
  /** 读取成功时的内容;data 一定有值。 */
  default: (props: { data: T; stale: boolean }) => unknown
  /** 空状态里的操作按钮(如「新增」)。 */
  'empty-actions': () => unknown
}>()

const data = computed(() => props.resource.data.value)
const error = computed(() => props.resource.error.value)
const hasData = computed(() => data.value !== undefined)
const isEmpty = computed(() => props.empty && Array.isArray(data.value) && data.value.length === 0)
</script>

<template>
  <LoadingState v-if="!hasData && !error && resource.loading.value" :label="loadingLabel" />
  <ReadErrorBlock
    v-else-if="!hasData && error"
    :error="error"
    :retry-in-ms="resource.retryInMs.value"
    @retry="resource.reload"
  />
  <template v-else-if="hasData">
    <div v-if="error" class="resource-state__stale">
      <ReadErrorBlock :error="error" :retry-in-ms="resource.retryInMs.value" compact @retry="resource.reload" />
      <p class="resource-state__stale-note wf-secondary">{{ staleLabel }}</p>
    </div>
    <EmptyState v-if="isEmpty" :title="emptyTitle" :description="emptyDescription">
      <slot name="empty-actions" />
    </EmptyState>
    <slot v-else :data="data as T" :stale="resource.stale.value" />
  </template>
</template>

<style scoped>
.resource-state__stale {
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-1);
  margin-bottom: var(--wf-space-3);
}

.resource-state__stale-note {
  font-size: var(--wf-text-xs);
}
</style>

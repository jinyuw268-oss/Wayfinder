<!-- 故障转移组的页签:按优先级列出名称与选择方式,标出当前生效的页签;读不到组配置时只显示当前页签的序号。 -->
<script setup lang="ts">
import { Check } from '@lucide/vue'
import type { FailoverLane } from '@/api'
import { laneMode } from '@/styles/semantic'

defineProps<{
  /** 组配置里的页签;读不到组配置时为空。 */
  lanes?: FailoverLane[]
  /** 当前生效的页签序号(从 0 起);内核未运行时为空。 */
  activeLane?: number
  configState: 'ok' | 'loading' | 'error' | 'missing'
}>()

const configNote: Record<'loading' | 'error' | 'missing', string> = {
  loading: '正在读取页签名称',
  error: '组配置读取失败，只显示序号',
  missing: '组配置里找不到这个组，只显示序号',
}
</script>

<template>
  <div class="lanes">
    <span class="lanes__label">页签</span>
    <ol v-if="lanes && lanes.length" class="lanes__list">
      <li
        v-for="(lane, i) in lanes"
        :key="i"
        class="lane"
        :class="{ 'lane--active': i === activeLane }"
        :aria-current="i === activeLane ? 'step' : undefined"
      >
        <Check v-if="i === activeLane" :size="14" class="lane__check" aria-hidden="true" />
        <span class="lane__order wf-num">{{ i + 1 }}</span>
        <span class="lane__name">{{ lane.name || `页签 ${i + 1}` }}</span>
        <span class="lane__mode">{{ laneMode[lane.mode] ?? lane.mode }}</span>
        <span v-if="i === activeLane" class="lane__badge">当前生效</span>
      </li>
    </ol>
    <p v-else class="lanes__fallback">
      <template v-if="activeLane !== undefined">当前生效：第 {{ activeLane + 1 }} 个页签</template>
      <template v-else>当前生效的页签未知</template>
      <span v-if="configState !== 'ok'" class="wf-muted">（{{ configNote[configState] }}）</span>
    </p>
  </div>
</template>

<style scoped>
.lanes {
  display: flex;
  align-items: center;
  gap: var(--wf-space-2);
  flex-wrap: wrap;
  font-size: var(--wf-text-sm);
}

.lanes__label {
  color: var(--wf-text-3);
}

.lanes__list {
  display: flex;
  flex-wrap: wrap;
  gap: var(--wf-space-2);
  margin: 0;
  padding: 0;
  list-style: none;
}

.lane {
  display: inline-flex;
  align-items: center;
  gap: var(--wf-space-1);
  padding: var(--wf-space-1) var(--wf-space-2);
  border: var(--wf-border-width) solid var(--wf-border);
  border-radius: var(--wf-radius-sm);
  background: var(--wf-surface-2);
  color: var(--wf-text-2);
}

.lane--active {
  border-color: var(--wf-accent);
  background: var(--wf-accent-soft);
  color: var(--wf-accent-text);
  font-weight: var(--wf-weight-medium);
}

.lane__check {
  flex: none;
}

.lane__order {
  color: var(--wf-text-3);
}

.lane--active .lane__order {
  color: inherit;
}

.lane__mode {
  color: var(--wf-text-3);
  font-size: var(--wf-text-xs);
}

.lane__badge {
  font-size: var(--wf-text-xs);
  font-weight: var(--wf-weight-bold);
}

.lanes__fallback {
  color: var(--wf-text-2);
}
</style>

<!-- 路径里的一步:序号、标题与摘要;有详情时用原生 details 展开(键盘可用),出错的一步序号标红并带文字说明。 -->
<script setup lang="ts">
import { ChevronDown } from '@lucide/vue'

withDefaults(
  defineProps<{
    index: number
    title: string
    /** ok 有结果;error 这一步出错;none 没有这一步的信息。 */
    state?: 'ok' | 'error' | 'none'
    /** 初始是否展开。 */
    open?: boolean
    /** 是否有可展开的详情。 */
    expandable?: boolean
  }>(),
  { state: 'ok', open: false, expandable: true },
)
</script>

<template>
  <li class="trace-step" :class="`trace-step--${state}`">
    <component :is="expandable ? 'details' : 'div'" class="trace-step__box" :open="expandable ? open : undefined">
      <component :is="expandable ? 'summary' : 'div'" class="trace-step__head">
        <span class="trace-step__marker" aria-hidden="true">{{ index }}</span>
        <span class="trace-step__main">
          <span class="trace-step__title">{{ title }}</span>
          <span class="trace-step__brief"><slot name="summary" /></span>
        </span>
        <ChevronDown v-if="expandable" :size="16" class="trace-step__chevron" aria-hidden="true" />
      </component>
      <div v-if="expandable" class="trace-step__body"><slot /></div>
    </component>
  </li>
</template>

<style scoped>
.trace-step {
  position: relative;
  list-style: none;
}

.trace-step:not(:last-child)::before {
  content: '';
  position: absolute;
  left: calc(var(--wf-space-6) / 2 - var(--wf-border-width));
  top: calc(var(--wf-space-2) + var(--wf-space-6) + var(--wf-space-1));
  bottom: calc(var(--wf-space-1) * -1);
  width: calc(var(--wf-border-width) * 2);
  border-radius: var(--wf-radius-pill);
  background: var(--wf-border);
}

.trace-step__head {
  display: flex;
  align-items: flex-start;
  gap: var(--wf-space-3);
  padding: var(--wf-space-2) 0;
  border-radius: var(--wf-radius-sm);
  list-style: none;
}

summary.trace-step__head {
  cursor: pointer;
}

summary.trace-step__head::-webkit-details-marker {
  display: none;
}

summary.trace-step__head:hover .trace-step__title {
  color: var(--wf-accent-text);
}

.trace-step__marker {
  flex: none;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: var(--wf-space-6);
  height: var(--wf-space-6);
  border-radius: var(--wf-radius-pill);
  background: var(--wf-accent-soft);
  color: var(--wf-accent-text);
  font-size: var(--wf-text-xs);
  font-weight: var(--wf-weight-bold);
}

.trace-step--error .trace-step__marker {
  background: var(--wf-danger-soft);
  color: var(--wf-danger);
}

.trace-step--none .trace-step__marker {
  background: var(--wf-neutral-soft);
  color: var(--wf-neutral);
}

.trace-step__main {
  flex: 1;
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-1);
}

.trace-step__title {
  line-height: var(--wf-space-6);
  font-weight: var(--wf-weight-bold);
}

.trace-step__brief {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--wf-space-1) var(--wf-space-2);
  min-width: 0;
  color: var(--wf-text-2);
  font-size: var(--wf-text-sm);
  overflow-wrap: anywhere;
}

.trace-step__chevron {
  flex: none;
  margin-top: var(--wf-space-1);
  color: var(--wf-text-3);
  transition: transform var(--wf-duration-fast) var(--wf-ease);
}

details[open] > summary .trace-step__chevron {
  transform: rotate(180deg);
}

.trace-step__body {
  padding: 0 0 var(--wf-space-3) calc(var(--wf-space-6) + var(--wf-space-3));
}

@media (prefers-reduced-motion: reduce) {
  .trace-step__chevron {
    transition: none;
  }
}
</style>

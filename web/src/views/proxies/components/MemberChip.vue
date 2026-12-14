<!--
  组成员芯片:名字、类型(节点协议 / 组类型 / 链式代理 / 直连 / 拒绝)与测速结果。
  当前选中带勾并有文字说明(不只靠颜色);可点选时主体是按钮,节点在右上角另有单独测速按钮。
-->
<script setup lang="ts">
import { computed } from 'vue'
import { Check, LoaderCircle, Zap } from '@lucide/vue'
import type { GroupMemberView } from '@/api'
import { groupType, refKind } from '@/styles/semantic'
import { ProbeTag } from '@/views/shared'

const props = defineProps<{
  member: GroupMemberView
  /** 显示为当前选中(内核未运行时为 false)。 */
  current: boolean
  /** 可点选切换。 */
  selectable: boolean
  /** 正在切换到这个成员。 */
  selecting: boolean
  /** 本组正在切换,其他成员暂不可点。 */
  locked: boolean
  /** 单独测速的请求进行中。 */
  probing: boolean
}>()

const emit = defineEmits<{ select: []; probe: [] }>()

const groupTypeLabels: Record<string, string | undefined> = groupType

const typeLabel = computed(() => {
  const { ref, type } = props.member
  if (ref.kind === 'direct' || ref.kind === 'reject' || ref.kind === 'chain') return refKind[ref.kind]
  if (ref.kind === 'group') return groupTypeLabels[type] ?? type
  return type
})

const isNode = computed(() => props.member.ref.kind === 'node')

const mainAttrs = computed(() =>
  props.selectable ? { type: 'button', disabled: props.locked, 'aria-pressed': props.current } : {},
)

function onMainClick() {
  if (props.selectable && !props.current && !props.locked) emit('select')
}
</script>

<template>
  <div class="chip" :class="{ 'chip--current': current, 'chip--node': isNode }">
    <component :is="selectable ? 'button' : 'div'" class="chip__main" v-bind="mainAttrs" @click="onMainClick">
      <span class="chip__name">
        <LoaderCircle v-if="selecting" :size="14" class="chip__icon chip__icon--spin" aria-hidden="true" />
        <Check v-else-if="current" :size="14" class="chip__icon chip__icon--check" aria-hidden="true" />
        <span class="wf-truncate" :title="member.name">{{ member.name }}</span>
        <span v-if="current" class="wf-sr-only">（当前选中）</span>
      </span>
      <span class="chip__meta">
        <span class="chip__type wf-truncate" :title="typeLabel">{{ typeLabel }}</span>
        <ProbeTag :probe="member.probe" />
      </span>
    </component>
    <button
      v-if="isNode"
      type="button"
      class="wf-btn wf-btn--ghost wf-btn--sm chip__probe"
      :aria-label="`测速 ${member.name}`"
      :title="`单独测速 ${member.name}`"
      :disabled="probing"
      @click="emit('probe')"
    >
      <LoaderCircle v-if="probing" :size="14" class="chip__icon--spin" aria-hidden="true" />
      <Zap v-else :size="14" aria-hidden="true" />
    </button>
  </div>
</template>

<style scoped>
.chip {
  position: relative;
  display: flex;
  min-width: 0;
  height: 100%;
  border: var(--wf-border-width) solid var(--wf-border);
  border-radius: var(--wf-radius-md);
  background: var(--wf-surface);
}

.chip--current {
  border-color: var(--wf-accent);
  background: var(--wf-accent-soft);
}

.chip__main {
  flex: 1;
  min-width: 0;
  display: flex;
  flex-direction: column;
  justify-content: center;
  gap: var(--wf-space-1);
  padding: var(--wf-space-2) var(--wf-space-2) var(--wf-space-2) var(--wf-space-3);
  border: 0;
  border-radius: var(--wf-radius-md);
  background: transparent;
  color: inherit;
  font: inherit;
  text-align: left;
}

button.chip__main {
  cursor: pointer;
}

button.chip__main:hover:not(:disabled) {
  background: var(--wf-surface-hover);
}

.chip--current button.chip__main:hover:not(:disabled) {
  background: transparent;
}

button.chip__main:disabled {
  cursor: not-allowed;
  opacity: 0.6;
}

.chip__name {
  display: flex;
  align-items: center;
  gap: var(--wf-space-1);
  min-width: 0;
  font-weight: var(--wf-weight-medium);
}

/* 右上角留给单独测速按钮。 */
.chip--node .chip__name {
  padding-right: var(--wf-space-6);
}

.chip--current .chip__name {
  font-weight: var(--wf-weight-bold);
  color: var(--wf-accent-text);
}

.chip__meta {
  display: flex;
  align-items: center;
  gap: var(--wf-space-1);
  min-width: 0;
  font-size: var(--wf-text-xs);
  color: var(--wf-text-3);
}

/* 放不下时先截断类型,测速结果保持完整。 */
.chip__meta > .wf-tag {
  flex: none;
}

.chip__type {
  min-width: 0;
}

.chip__icon {
  flex: none;
}

.chip__icon--check {
  color: var(--wf-accent);
}

.chip__icon--spin {
  flex: none;
  animation: chip-spin 0.9s linear infinite;
}

.chip__probe {
  position: absolute;
  top: var(--wf-space-1);
  right: var(--wf-space-1);
  width: var(--wf-control-height-sm);
  padding: 0;
  color: var(--wf-text-3);
}

.chip__probe:hover:not(:disabled) {
  color: var(--wf-accent);
}

@keyframes chip-spin {
  to {
    transform: rotate(360deg);
  }
}

@media (prefers-reduced-motion: reduce) {
  .chip__icon--spin {
    animation: none;
  }
}
</style>

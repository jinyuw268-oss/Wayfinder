<!-- 组成员一行：手动组前面是圆点；自动组没有操作列。 -->
<script setup lang="ts">
import { computed } from 'vue'
import type { GroupMemberView, NodeType } from '@/api'
import { delayDisplay, nodeProtocol, rateDisplay } from '@/styles/semantic'

const props = defineProps<{
  member: GroupMemberView
  current: boolean
  selectable: boolean
  selecting: boolean
}>()

const emit = defineEmits<{ select: [] }>()

const rate = computed(() =>
  props.member.ref.kind === 'node' ? rateDisplay(props.member.rate) : rateDisplay(undefined),
)
const delay = computed(() =>
  delayDisplay({
    outcome:
      props.member.probe.status === 'ok' || props.member.probe.status === 'slow'
        ? 'ok'
        : props.member.probe.status === 'failed' || props.member.probe.status === 'unexpected'
          ? 'failed'
          : 'none',
    delayMs: props.member.probe.delayMs,
    current: false,
  }),
)
const protocol = computed(() => {
  const type = props.member.type
  if (type in nodeProtocol) return nodeProtocol[type as NodeType]
  if (type === 'direct') return '直连'
  if (type === 'reject') return '拒绝'
  if (type === 'urltest' || type === 'failover') return '自动'
  if (type === 'selector') return '手动'
  return type
})

function onClick() {
  if (props.selectable && !props.selecting) emit('select')
}
</script>

<template>
  <div
    class="row"
    :class="{ 'row--current': current, 'row--pick': selectable }"
    :role="selectable ? 'button' : undefined"
    :tabindex="selectable ? 0 : undefined"
    :aria-current="current ? 'true' : undefined"
    @click="onClick"
    @keydown.enter.prevent="onClick"
    @keydown.space.prevent="onClick"
  >
    <span v-if="selectable" class="row__dot" :class="{ 'row__dot--on': current }" aria-hidden="true" />
    <span class="row__name" :class="{ 'group-card__now-name': current }">{{ member.name }}</span>
    <span class="row__proto">{{ protocol }}</span>
    <span class="wf-num row__rate" :class="rate.tier === 'plain' ? '' : `wf-rate--${rate.tier}`">{{ rate.text }}</span>
    <span class="wf-num row__delay" :class="[`wf-delay--${delay.kind}`, `wf-delay--${delay.size}`]">
      <b>{{ delay.text }}</b>
      <i v-if="delay.unit">{{ delay.unit }}</i>
    </span>
  </div>
</template>

<style scoped>
.row {
  display: grid;
  grid-template-columns: minmax(0, 1.6fr) 96px 80px 120px;
  align-items: center;
  gap: var(--wf-space-2);
  width: 100%;
  min-width: 0;
  min-height: 40px;
  padding: 0 var(--wf-space-2);
  border-radius: var(--wf-radius-sm);
}

.row--current {
  background: var(--wf-accent-soft);
}

.row--pick {
  grid-template-columns: 28px minmax(0, 1.6fr) 96px 80px 120px;
  cursor: pointer;
}

.row__dot {
  width: 14px;
  height: 14px;
  margin-inline: auto;
  border: 2px solid var(--wf-text-3);
  border-radius: var(--wf-radius-pill);
}

.row__dot--on {
  border-color: var(--wf-accent);
  background: var(--wf-accent);
}

.row__lock {
  justify-self: center;
  color: var(--wf-text-3);
}

.row__name {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-size: var(--wf-text-md);
  font-weight: var(--wf-weight-regular, 400);
}

.row__proto,
.row__rate,
.row__delay {
  text-align: right;
}

.row__proto,
.row__rate:not(.wf-rate--high):not(.wf-rate--top) {
  color: var(--wf-text-2);
}

.row__proto,
.row__rate {
  font-size: var(--wf-text-sm);
}

.row__delay {
  text-align: right;
}

.row__delay i {
  margin-left: 2px;
  color: var(--wf-text-3);
  font-size: var(--wf-text-xs);
  font-style: normal;
}

@media (max-width: 699px) {
  .row {
    grid-template-columns: minmax(0, 1fr) 3.5em 4.5em;
  }

  .row--pick {
    grid-template-columns: 28px minmax(0, 1fr) 3.5em 4.5em;
  }

  .row__proto {
    display: none;
  }
}
</style>

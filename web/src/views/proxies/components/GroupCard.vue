<!--
  代理页的节点组卡片:组名、类型、可用 / 总数、当前选中及其测速结果、测速本组;
  成员以芯片网格展示,卡片可收起,成员多时只显示前几个(当前选中的总会显示)。
  组里一个成员都没有时标出来,并说明这时经它的流量走直连。
-->
<script setup lang="ts">
import { computed, ref, useId, watch } from 'vue'
import { useVirtualizer } from '@tanstack/vue-virtual'
import { usePhoneLayout } from '@/views/shared/usePhoneLayout'
import { ChevronDown, ChevronRight, LoaderCircle, Lock, Zap } from '@lucide/vue'
import type { Group, GroupMemberView, GroupView } from '@/api'
import { groupType, lineColorVar } from '@/styles/semantic'
import LineMark from '@/views/shared/LineMark.vue'
import { markFromLine } from '@/views/shared/marks'
import { refKey, SegmentedRadio } from '@/views/shared'
import { capWouldEmpty, exclusionLine, previewMembers, showCapHint, sortMembers, type MemberSort } from '../memberRows'
import FailoverLanes from './FailoverLanes.vue'
import MemberRow from './MemberRow.vue'

const props = defineProps<{
  group: GroupView
  /** 组配置(groupsList),故障转移的页签名称与模式取自这里;读不到时为空。 */
  config?: Group
  configState: 'ok' | 'loading' | 'error' | 'missing'
  kernelRunning: boolean
  /** kernelRunning 为 false 时为什么读不到内核(如「内核未运行」「内核管理接口连不上」),写进卡片的提示。 */
  kernelNote?: string
  collapsed: boolean
  showAllMembers: boolean
  /** 正在切换到的成员(refKey);本组没有在切换时为空。 */
  selectingKey?: string
  /** 某个测速请求(scope:target)是否进行中。 */
  probeBusy: (key: string) => boolean
  capError?: string
}>()

const emit = defineEmits<{
  toggle: []
  toggleMembers: []
  select: [member: GroupMemberView]
  probeGroup: []
  probeNode: [member: GroupMemberView]
  cap: []
  retryConfig: []
}>()

const titleId = useId()
const bodyId = useId()
const membersId = useId()

const typeLabel = computed(() => groupType[props.group.type] ?? props.group.type)

const lanes = computed(() => (props.group.type === 'failover' ? props.config?.lanes : undefined))
const activeLane = computed(() => {
  const i = props.group.activeLane
  return i === undefined ? undefined : lanes.value?.[i]
})

/** 手动选择组可点选;故障转移组在当前页签为手动选择时可点选;内核未运行时都不可点。 */
const selectable = computed(() => {
  if (!props.kernelRunning) return false
  if (props.group.type === 'selector') return true
  if (props.group.type === 'failover') return activeLane.value?.mode === 'manual'
  return false
})

/** 当前页签是静态成员时,只有页签里列出的成员可点;动态页签的成员由后端核对。 */
const laneRefs = computed(() => {
  const members = activeLane.value?.members
  if (props.group.type !== 'failover' || members?.mode !== 'static') return undefined
  return new Set((members.refs ?? []).map(refKey))
})

const canSelect = (m: GroupMemberView) => selectable.value && (!laneRefs.value || laneRefs.value.has(refKey(m.ref)))

const current = computed(() => {
  if (!props.kernelRunning) return undefined
  const g = props.group
  return g.members.find((m) => m.selected) ?? (g.now ? g.members.find((m) => m.name === g.now) : undefined)
})

/** 成员都被倍率排除掉时，和本来就没有成员不是同一种空。 */
const filteredOut = computed(() => (props.group.excludedByRate ?? 0) > 0 && props.group.members.length === 0)
/** 组里一个成员都没有:内核里这个组只放了直连,经它的流量走直连。 */
const empty = computed(() => props.group.total === 0 && !filteredOut.value)

const sortKey = ref<MemberSort>('delay')
const query = ref('')
const membersNow = computed(() => {
  const ms = props.group.members
  if (!props.showAllMembers) return previewMembers(ms, current.value)
  const q = query.value.trim().toLowerCase()
  const filtered = q ? ms.filter((m) => m.name.toLowerCase().includes(q)) : ms
  return sortMembers(filtered, sortKey.value)
})
const autoLane = computed(() => {
  if (props.group.type === 'urltest') return true
  if (props.group.type === 'failover') return activeLane.value?.mode === 'auto'
  return false
})
const rateCap = computed(() =>
  props.group.type === 'failover' ? activeLane.value?.members.maxRate : props.config?.members.maxRate,
)
const excludeUnmarked = computed(() =>
  props.group.type === 'failover' ? activeLane.value?.members.excludeUnmarked : props.config?.members.excludeUnmarked,
)
const summary = computed(() =>
  exclusionLine(props.group.excludedByRate, rateCap.value, excludeUnmarked.value, props.group.type === 'failover'),
)
const modeText = computed(() => {
  if (props.group.type === 'urltest') return '自动 · 按延迟'
  if (props.group.type === 'failover' && autoLane.value) return '自动 · 按延迟'
  if (props.group.type === 'selector') return '手动'
  return typeLabel.value
})
const lockedMode = computed(() => props.group.type === 'urltest' || (props.group.type === 'failover' && autoLane.value))
const spine = computed(() => {
  const mark = markFromLine(props.config?.mark, 'group')
  if (mark.kind === 'line' && mark.color !== undefined) return lineColorVar(mark.color)
  return 'var(--wf-border)'
})
const sortOptions = [
  { value: 'delay' as const, label: '延迟' },
  { value: 'rate' as const, label: '倍率' },
  { value: 'name' as const, label: '名称' },
]
const capHint = computed(() => showCapHint(autoLane.value, rateCap.value, props.group.members))
const capEmpty = computed(() => capWouldEmpty(props.group.members))
const mark = computed(() => markFromLine(props.config?.mark, 'group'))

/** 内核读不到时,卡片说明为什么不能切换。内核在跑时不写这句。 */
const hint = computed(() => (props.kernelRunning ? '' : `${props.kernelNote ?? '内核未运行'}，暂不能切换`))

const aliveClass = computed(() => {
  const { alive, total } = props.group
  if (total > 0 && alive === 0) return 'wf-tag--danger'
  return ''
})

const memberKey = (m: GroupMemberView) => `${refKey(m.ref)}#${m.name}`
const groupProbing = computed(() => props.probeBusy(`group:${props.group.id}`))

/** 展开后成员超过这么多才虚拟滚动；收起时只有几行，整列渲染。 */
const VIRTUAL_FROM = 12
const memberScroll = ref<HTMLElement | null>(null)
const virtualOn = computed(() => props.showAllMembers && membersNow.value.length > VIRTUAL_FROM)
const narrow = usePhoneLayout()
const memberVirtualizer = useVirtualizer(
  computed(() => ({
    count: virtualOn.value ? membersNow.value.length : 0,
    getScrollElement: () => memberScroll.value,
    estimateSize: () => (narrow.value ? 44 : 40),
    overscan: 6,
    getItemKey: (i: number) => {
      const member = membersNow.value[i]
      return member ? memberKey(member) : String(i)
    },
  })),
)
// 方向变化时废弃旧宽度下的行位置，包括滚动区外的成员。
watch(narrow, () => memberVirtualizer.value.measure())
const virtualRows = computed(() =>
  memberVirtualizer.value.getVirtualItems().flatMap((item) => {
    const member = membersNow.value[item.index]
    return member ? [{ item, member }] : []
  }),
)
const virtualHeight = computed(() => memberVirtualizer.value.getTotalSize())
</script>

<template>
  <section class="wf-card group-card" :aria-labelledby="titleId">
    <span class="group-card__spine" :style="{ background: spine }" />
    <div class="group-card__main">
      <header class="group-card__header">
        <h2 class="group-card__title">
          <button
            type="button"
            class="group-card__toggle"
            :aria-expanded="!collapsed"
            :aria-controls="bodyId"
            :title="collapsed ? '展开' : '收起'"
            @click="emit('toggle')"
          >
            <ChevronRight v-if="collapsed" :size="18" class="group-card__chevron" aria-hidden="true" />
            <ChevronDown v-else :size="18" class="group-card__chevron" aria-hidden="true" />
            <LineMark :kind="mark.kind" :color="mark.color" :number="mark.number" />
            <span :id="titleId" class="wf-truncate">{{ group.name }}</span>
          </button>
        </h2>
        <span class="group-card__mode">
          <Lock v-if="lockedMode" :size="14" aria-hidden="true" />
          {{ modeText }}
        </span>
        <span class="wf-tag wf-num" :class="aliveClass">可用 {{ group.alive }} / {{ group.total }}</span>
        <button
          v-if="!filteredOut && !empty"
          type="button"
          class="wf-btn wf-btn--sm group-card__probe"
          :disabled="groupProbing"
          :aria-label="`测速本组 ${group.name}`"
          @click="emit('probeGroup')"
        >
          <LoaderCircle v-if="groupProbing" :size="14" class="group-card__spin" aria-hidden="true" />
          <Zap v-else :size="14" aria-hidden="true" />
          测速本组
        </button>
      </header>

      <p v-if="filteredOut" class="wf-banner wf-banner--warn" role="note">过滤后没有成员。现在走直连。</p>
      <p v-else-if="empty" class="wf-banner wf-banner--warn" role="note">没有成员。现在走直连。</p>

      <div v-show="!collapsed" :id="bodyId" class="group-card__body">
        <FailoverLanes
          v-if="group.type === 'failover'"
          :lanes="lanes"
          :active-lane="kernelRunning ? group.activeLane : undefined"
          :config-state="configState"
        />
        <p v-if="hint" class="group-card__hint">{{ hint }}</p>
        <p v-if="summary" class="group-card__summary">{{ summary }}</p>
        <div v-if="capHint" class="group-card__cap">
          <span>有高于 1 倍的节点</span>
          <button type="button" class="wf-btn wf-btn--sm" :disabled="configState !== 'ok'" @click="emit('cap')">
            排除高于 1 倍
          </button>
          <span v-if="configState === 'loading'" class="group-card__cap-note">正在读取组配置。</span>
          <span v-else-if="configState === 'error'" class="group-card__cap-note">
            组配置没读到。
            <button type="button" class="wf-btn wf-btn--sm" @click="emit('retryConfig')">重试</button>
          </span>
          <span v-else-if="configState === 'missing'" class="group-card__cap-note">配置里没有这个组。</span>
          <span v-if="capEmpty" class="group-card__cap-note">排除后没有节点</span>
          <p v-if="capError" class="wf-field__error">{{ capError }}</p>
        </div>
        <div v-if="showAllMembers" class="group-card__tools">
          <input v-model="query" class="wf-input" type="search" aria-label="搜索名称" placeholder="搜索名称" />
          <SegmentedRadio v-model="sortKey" legend="排序" hide-legend :options="sortOptions" />
        </div>
        <div
          v-if="membersNow.length"
          class="group-card__cols"
          :class="{ 'group-card__cols--pick': group.type === 'selector' }"
          aria-hidden="true"
        >
          <span v-if="group.type === 'selector'"></span>
          <span>节点</span>
          <span class="group-card__cols-proto">协议</span>
          <span>倍率</span>
          <span>延迟</span>
        </div>
        <div
          v-if="virtualOn"
          :id="membersId"
          ref="memberScroll"
          class="group-card__scroll"
          :aria-label="`${group.name} 的成员`"
        >
          <div class="group-card__virtual" :style="{ height: `${virtualHeight}px` }">
            <div
              v-for="{ item, member } in virtualRows"
              :key="String(item.key)"
              class="group-card__virtual-row"
              :style="{ transform: `translateY(${item.start}px)` }"
            >
              <MemberRow
                :member="member"
                :current="
                  member === current || (!!current && member.name === current.name && member.ref.id === current.ref.id)
                "
                :selectable="canSelect(member)"
                :selecting="selectingKey === refKey(member.ref)"
                @select="emit('select', member)"
              />
            </div>
          </div>
        </div>
        <div v-else :id="membersId" class="group-card__members" :aria-label="`${group.name} 的成员`">
          <MemberRow
            v-for="m in membersNow"
            :key="memberKey(m)"
            :member="m"
            :current="m === current || (!!current && m.name === current.name && m.ref.id === current.ref.id)"
            :selectable="canSelect(m)"
            :selecting="selectingKey === refKey(m.ref)"
            @select="emit('select', m)"
          />
        </div>
        <p v-if="showAllMembers && query.trim() && membersNow.length === 0" class="group-card__none">
          没有匹配的节点。
        </p>
        <button
          v-if="group.members.length > 5"
          type="button"
          class="wf-btn wf-btn--ghost wf-btn--sm group-card__more"
          :aria-expanded="showAllMembers"
          :aria-controls="membersId"
          @click="emit('toggleMembers')"
        >
          {{ showAllMembers ? '收起' : '展开' }}
        </button>
      </div>
    </div>
  </section>
</template>

<style scoped>
.group-card {
  display: grid;
  grid-template-columns: 10px minmax(0, 1fr);
  min-width: 0;
  padding: 0;
  overflow: hidden;
}

.group-card__spine {
  display: block;
  min-height: 100%;
}

.group-card__main {
  min-width: 0;
  padding: var(--wf-space-3) var(--wf-space-4);
}

.group-card__header {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: var(--wf-space-2);
}

.group-card__title {
  display: flex;
  min-width: 0;
  font-size: var(--wf-text-name);
  font-weight: var(--wf-weight-bold);
}

.group-card__mode {
  display: inline-flex;
  align-items: center;
  gap: var(--wf-space-1);
  color: var(--wf-text-2);
  font-size: var(--wf-text-sm);
}

.group-card__probe {
  margin-left: auto;
}

.group-card__toggle {
  display: inline-flex;
  align-items: center;
  gap: var(--wf-space-1);
  min-width: 0;
  padding: var(--wf-space-1) var(--wf-space-2) var(--wf-space-1) 0;
  border: 0;
  border-radius: var(--wf-radius-sm);
  background: transparent;
  color: inherit;
  font: inherit;
  cursor: pointer;
}

.group-card__toggle:hover {
  background: var(--wf-surface-hover);
}

.group-card__chevron {
  flex: none;
  color: var(--wf-text-3);
}

.group-card__now {
  display: flex;
  align-items: center;
  gap: var(--wf-space-2);
  min-width: 0;
  margin-left: auto;
  font-size: var(--wf-text-sm);
}

.group-card__now-name {
  min-width: 0;
}

.group-card__probe {
  flex: none;
}

.group-card__spin {
  animation: group-card-spin 0.9s linear infinite;
}

.group-card__body {
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-3);
  margin-top: var(--wf-space-3);
  min-width: 0;
}

.group-card__cap,
.group-card__tools {
  display: flex;
  align-items: center;
  gap: var(--wf-space-3);
  flex-wrap: wrap;
  min-width: 0;
}

.group-card__tools .wf-input {
  flex: 1 1 12em;
  min-width: 0;
}

.group-card__cap .wf-btn {
  flex: none;
}

.group-card__hint {
  font-size: var(--wf-text-sm);
  color: var(--wf-text-3);
}

.group-card__cols {
  display: grid;
  grid-template-columns: minmax(0, 1.6fr) 96px 80px 120px;
  gap: var(--wf-space-2);
  padding: 0 var(--wf-space-2);
  color: var(--wf-text-3);
  font-size: var(--wf-text-xs);
}

.group-card__cols--pick {
  grid-template-columns: 28px minmax(0, 1.6fr) 96px 80px 120px;
}

.group-card__cols span:not(:first-child) {
  text-align: right;
}

.group-card__cols--pick span:nth-child(2) {
  text-align: left;
}

@media (max-width: 699px) {
  .group-card__cols {
    grid-template-columns: minmax(0, 1fr) 3.5em 4.5em;
  }

  .group-card__cols--pick {
    grid-template-columns: 28px minmax(0, 1fr) 3.5em 4.5em;
  }

  .group-card__cols-proto {
    display: none;
  }
}

.group-card__members {
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-1);
  margin: 0;
  padding: 0;
  min-width: 0;
}

.group-card__scroll {
  max-height: 480px;
  overflow: auto;
  min-width: 0;
}

.group-card__virtual {
  position: relative;
  width: 100%;
}

.group-card__virtual-row {
  position: absolute;
  top: 0;
  left: 0;
  width: 100%;
}

.group-card__members > li {
  min-width: 0;
}

.group-card__more {
  align-self: flex-start;
}

@keyframes group-card-spin {
  to {
    transform: rotate(360deg);
  }
}

@media (prefers-reduced-motion: reduce) {
  .group-card__spin {
    animation: none;
  }
}

@media (max-width: 639px) {
  .group-card__probe {
    margin-left: auto;
  }

  .group-card__now {
    flex: 1 1 100%;
    order: 1;
    margin-left: 0;
  }
}
</style>

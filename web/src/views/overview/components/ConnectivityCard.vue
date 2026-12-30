<!--
  概览的网络检测卡片:直连与代理各一行,显示目标主机、出口、是否可达与延迟或原因。打开概览时检测一次
  (后端 60 秒内复用上一次的结果),内核状态变化时再检测,「重新检测」不用复用的结果。
  一项带 unselectedGroup 时(出口组还没有选定节点,出口只展开到组名),不论可达与否都另起一行「说明」。
-->
<script setup lang="ts">
import { computed, ref, useId } from 'vue'
import { CircleHelp, LoaderCircle, RotateCw } from '@lucide/vue'
import { type ConnectivityCheck, type ConnectivityReport } from '@/api'
import EmptyState from '@/components/EmptyState.vue'
import { connectivityFailure, connectivityReachable, type Semantic } from '@/styles/semantic'
import LineMark from '@/views/shared/LineMark.vue'
import { markFromLine, type MarkView } from '@/views/shared/marks'
import { formatDelay, formatTime, ResourceState } from '@/views/shared'
import CopyHelp from '@/views/shared/CopyHelp.vue'
import { useSharedConnectivity, useSharedGroups } from '../overviewReads'

interface Row {
  key: 'direct' | 'proxy'
  label: string
  /** 这一项测的是什么。 */
  what: string
  check: ConnectivityCheck
}

const titleId = useId()
const helpKey = ref<'direct' | 'proxy' | ''>('')
const groups = useSharedGroups()
const { report, recheck } = useSharedConnectivity()
const busy = computed(() => report.loading.value)

function rowsOf(r: ConnectivityReport): Row[] {
  return [
    { key: 'direct', label: '国内直连', what: '国内测速地址', check: r.direct },
    { key: 'proxy', label: '兜底出口', what: exitText(r.proxy), check: r.proxy },
  ]
}

/** 两项都因内核没在运行而没测。 */
function kernelIdle(r: ConnectivityReport): boolean {
  return r.direct.failure === 'kernel_not_running' && r.proxy.failure === 'kernel_not_running'
}

function statusOf(c: ConnectivityCheck): Semantic {
  if (c.ok) return connectivityReachable
  return c.failure ? connectivityFailure[c.failure] : connectivityFailure.error
}

function statusText(c: ConnectivityCheck): string {
  if (c.ok) return `正常 ${formatDelay(c.delayMs)}`
  const base = statusOf(c).label
  if (c.failure === 'unexpected_status' && c.statusCode !== undefined) return `${base} · HTTP ${c.statusCode}`
  return base
}

function exitName(c: ConnectivityCheck): string {
  if (!c.exit || c.exit === 'direct') return '直连'
  if (c.exit === 'reject' || c.exit === 'block') return '拒绝'
  return c.exit
}

function exitMark(c: ConnectivityCheck): MarkView {
  if (!c.exit || c.exit === 'direct') return { kind: 'direct' }
  if (c.exit === 'reject' || c.exit === 'block') return { kind: 'reject' }
  const group = (groups.data.value ?? []).find((item) => item.name === c.exit || item.id === c.exit)
  if (group) return markFromLine(group.mark, 'group')
  return { kind: 'node' }
}

function exitText(c: ConnectivityCheck): string {
  return exitName(c)
}

/** 组还没选定节点。 */
function unselectedText(group: string): string {
  return `未选定 · ${group}`
}

const cacheHelp = '60 秒内不重复检测。点重新检测立刻再测。'

function checkedText(r: ConnectivityReport): string {
  const at = formatTime(r.checkedAt)
  return r.cached ? `沿用 ${at} 的结果。` : `检测于 ${at}。`
}
</script>

<template>
  <section class="wf-card" :aria-labelledby="titleId">
    <header class="wf-card__header">
      <h2 :id="titleId" class="wf-card__title">网络检测</h2>
      <span class="wf-spacer" />
      <button type="button" class="wf-btn wf-btn--sm" :disabled="busy" @click="recheck">
        <LoaderCircle v-if="busy" :size="14" class="conn__spin" aria-hidden="true" />
        <RotateCw v-else :size="14" aria-hidden="true" />
        {{ busy ? '检测中…' : '重新检测' }}
      </button>
    </header>
    <ResourceState :resource="report" loading-label="正在检测网络…" stale-label="显示的是上一次的检测结果">
      <template #default="{ data }">
        <EmptyState
          v-if="kernelIdle(data)"
          :title="data.direct.reason || '内核未运行'"
          description="内核运行后自动检测。"
        />
        <div v-else class="conn">
          <ul class="conn__rows">
            <li v-for="row in rowsOf(data)" :key="row.key" class="conn__row">
              <span :id="`${titleId}-${row.key}`" class="conn__name">{{ row.label }}</span>
              <button
                type="button"
                class="wf-btn wf-btn--ghost wf-btn--icon wf-btn--sm"
                aria-label="说明"
                :aria-expanded="helpKey === row.key"
                @click="helpKey = helpKey === row.key ? '' : row.key"
              >
                <CircleHelp :size="16" aria-hidden="true" />
              </button>
              <LineMark
                :kind="exitMark(row.check).kind"
                :color="exitMark(row.check).color"
                :number="exitMark(row.check).number"
              />
              <span>{{ exitName(row.check) }}</span>
              <span class="wf-tag" :class="`wf-tag--${statusOf(row.check).tone}`">{{ statusText(row.check) }}</span>
              <p v-if="row.check.unselectedGroup" class="conn__extra">
                {{ unselectedText(row.check.unselectedGroup) }}
              </p>
              <p v-if="!row.check.ok && row.check.reason" class="conn__extra">{{ row.check.reason }}</p>
              <p v-if="helpKey === row.key" class="conn__extra">{{ row.check.host || row.check.url }}</p>
            </li>
          </ul>
          <p class="conn__meta wf-secondary" role="status">
            <span>{{ checkedText(data) }}</span>
            <CopyHelp v-if="data.cached" :text="cacheHelp" />
            <span>各组延迟见上方列表。</span>
          </p>
        </div>
      </template>
    </ResourceState>
  </section>
</template>

<style scoped>
.conn {
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-3);
}

.conn__rows {
  display: flex;
  flex-direction: column;
  margin: 0;
  padding: 0;
  list-style: none;
}

.conn__row {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--wf-space-2);
  min-height: var(--wf-control-height);
  padding: var(--wf-space-2) 0;
  border-top: var(--wf-border-width) solid var(--wf-border);
}

.conn__extra {
  flex: 1 0 100%;
  margin: 0;
  color: var(--wf-text-2);
  font-size: var(--wf-text-sm);
}

.conn__row:first-child {
  padding-top: 0;
  border-top: none;
}

.conn__head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--wf-space-1) var(--wf-space-2);
}

.conn__name {
  font-weight: var(--wf-weight-medium);
}

.conn__what {
  font-size: var(--wf-text-xs);
}

.conn__facts {
  display: flex;
  flex-wrap: wrap;
  gap: var(--wf-space-2) var(--wf-space-8);
  margin: 0;
}

.conn__fact {
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-1);
  min-width: 0;
}

.conn__fact--wide {
  flex-basis: 100%;
}

.conn__fact dt {
  font-size: var(--wf-text-xs);
  color: var(--wf-text-3);
}

/* 主机名、出口名与内核原文可能很长:允许在任意位置换行,不撑破卡片。 */
.conn__fact dd {
  margin: 0;
  overflow-wrap: anywhere;
}

.conn__meta {
  font-size: var(--wf-text-xs);
}

.conn__spin {
  animation: conn-spin 0.9s linear infinite;
}

@keyframes conn-spin {
  to {
    transform: rotate(360deg);
  }
}

@media (prefers-reduced-motion: reduce) {
  .conn__spin {
    animation: none;
  }
}
</style>

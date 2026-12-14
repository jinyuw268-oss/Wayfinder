<!--
  连接列表(虚拟滚动,只渲染可见的行):来源、目标、网络、规则、出口链(组 → … → 节点)、上传 / 下载(累计与速率)、开始时间与时长、关闭。
  宽屏是表格,列头可点击排序,放不下时在框内横向滚动(关闭按钮固定在右侧);手机宽度改为卡片式排列。
-->
<script setup lang="ts">
import { computed, onScopeDispose, ref, type ComponentPublicInstance } from 'vue'
import { useVirtualizer } from '@tanstack/vue-virtual'
import { ArrowDown, ArrowUp, LoaderCircle, X } from '@lucide/vue'
import { formatBytes, formatDuration, formatRate } from '@/styles/semantic'
import { formatDate, formatDateTime, formatTime } from '@/views/shared'
import type { ConnRow, SortDir, SortKey } from '../model'

const props = defineProps<{
  rows: ConnRow[]
  sortKey: SortKey
  sortDir: SortDir
  /** 当前时间(毫秒),用来算已持续时长。 */
  now: number
  /** 某条连接是否正在关闭。 */
  closing: (id: string) => boolean
}>()

const emit = defineEmits<{ sort: [key: SortKey]; close: [row: ConnRow] }>()

interface Column {
  label: string
  cls: string
  sort?: SortKey
}

const columns: readonly Column[] = [
  { label: '来源', cls: 'c-src', sort: 'source' },
  { label: '目标', cls: 'c-dst', sort: 'target' },
  { label: '网络', cls: 'c-net', sort: 'network' },
  { label: '规则', cls: 'c-rule', sort: 'rule' },
  { label: '出口链', cls: 'c-chain', sort: 'exit' },
  { label: '上传', cls: 'c-up', sort: 'up' },
  { label: '下载', cls: 'c-down', sort: 'down' },
  { label: '开始 / 时长', cls: 'c-time', sort: 'start' },
  { label: '操作', cls: 'c-act' },
]

const scrollEl = ref<HTMLElement | null>(null)

// 手机宽度是卡片式排列,每条高得多;按排列方式给出预估高度,滚动条不会随测量大幅跳动。
const narrowQuery = window.matchMedia('(max-width: 639px)')
const narrow = ref(narrowQuery.matches)
const onNarrowChange = (ev: MediaQueryListEvent) => {
  narrow.value = ev.matches
}
narrowQuery.addEventListener('change', onNarrowChange)
onScopeDispose(() => narrowQuery.removeEventListener('change', onNarrowChange))

const virtualizer = useVirtualizer(
  computed(() => ({
    count: props.rows.length,
    getScrollElement: () => scrollEl.value,
    estimateSize: () => (narrow.value ? 240 : 56),
    overscan: 10,
    getItemKey: (i: number) => props.rows[i]?.id ?? i,
  })),
)

const visible = computed(() =>
  virtualizer.value.getVirtualItems().flatMap((item) => {
    const row = props.rows[item.index]
    return row ? [{ item, row }] : []
  }),
)
const totalSize = computed(() => virtualizer.value.getTotalSize())

function measure(el: Element | ComponentPublicInstance | null) {
  if (el instanceof HTMLElement) virtualizer.value.measureElement(el)
}

function ariaSort(c: Column): 'ascending' | 'descending' | 'none' | undefined {
  if (!c.sort) return undefined
  if (c.sort !== props.sortKey) return 'none'
  return props.sortDir === 'asc' ? 'ascending' : 'descending'
}

const today = computed(() => formatDate(props.now))

function startText(ms: number): string {
  if (!Number.isFinite(ms)) return '—'
  return formatDate(ms) === today.value ? formatTime(ms) : formatDateTime(ms)
}

function elapsedText(ms: number): string {
  if (!Number.isFinite(ms)) return '—'
  return `已持续 ${formatDuration(Math.max(0, (props.now - ms) / 1000))}`
}

const rateText = (v?: number) => (v === undefined ? '—' : formatRate(v))
</script>

<template>
  <div ref="scrollEl" class="wf-table-wrap conn-scroll">
    <div class="conn-table" role="table" aria-label="活动连接" :aria-rowcount="rows.length + 1">
      <div class="conn-head" role="rowgroup">
        <div class="conn-row conn-row--head" role="row" aria-rowindex="1">
          <div
            v-for="c in columns"
            :key="c.cls"
            class="conn-cell"
            :class="c.cls"
            role="columnheader"
            :aria-sort="ariaSort(c)"
          >
            <button v-if="c.sort" type="button" class="conn-sort" @click="emit('sort', c.sort)">
              {{ c.label }}
              <template v-if="c.sort === sortKey">
                <ArrowUp v-if="sortDir === 'asc'" :size="14" aria-hidden="true" />
                <ArrowDown v-else :size="14" aria-hidden="true" />
              </template>
            </button>
            <span v-else class="wf-sr-only">{{ c.label }}</span>
          </div>
        </div>
      </div>
      <div class="conn-body" role="rowgroup" :style="{ height: `${totalSize}px` }">
        <div
          v-for="{ item, row } in visible"
          :key="item.key.toString()"
          :ref="measure"
          class="conn-row"
          role="row"
          :data-index="item.index"
          :aria-rowindex="item.index + 2"
          :style="{ transform: `translateY(${item.start}px)` }"
        >
          <div class="conn-cell c-src" role="cell">
            <span class="c-label">来源</span>
            <span class="conn-main wf-num wf-truncate" :title="row.source">{{ row.source }}</span>
            <span v-if="row.inbound" class="conn-sub wf-truncate" :title="`入站：${row.inbound}`">{{
              row.inbound
            }}</span>
          </div>
          <div class="conn-cell c-dst" role="cell">
            <span class="conn-main conn-strong wf-truncate" :title="row.target">{{ row.target }}</span>
            <span v-if="row.targetAddr" class="conn-sub wf-num wf-truncate" :title="row.targetAddr">
              {{ row.targetAddr }}
            </span>
          </div>
          <div class="conn-cell c-net" role="cell">
            <span class="wf-tag" :class="{ 'wf-tag--info': row.network === 'udp' }">{{
              row.network.toUpperCase()
            }}</span>
          </div>
          <div class="conn-cell c-rule" role="cell">
            <span class="c-label">规则</span>
            <span class="conn-main wf-mono wf-truncate" :title="row.rule">{{ row.rule || '—' }}</span>
            <span v-if="row.rulePayload" class="conn-sub wf-mono wf-truncate" :title="row.rulePayload">
              {{ row.rulePayload }}
            </span>
          </div>
          <div class="conn-cell c-chain" role="cell">
            <span class="c-label">出口链</span>
            <span class="chain" :title="row.path.join(' → ')">
              <span v-if="row.path.length > 1" class="chain__groups">{{ row.path.slice(0, -1).join(' → ') }}</span>
              <span v-if="row.path.length > 1" class="chain__arrow" aria-hidden="true">→</span>
              <strong class="chain__exit">{{ row.exit }}</strong>
            </span>
          </div>
          <div class="conn-cell c-up" role="cell">
            <span class="c-label">上传</span>
            <span class="conn-main wf-num">{{ formatBytes(row.up) }}</span>
            <span class="conn-sub wf-num">{{ rateText(row.upRate) }}</span>
          </div>
          <div class="conn-cell c-down" role="cell">
            <span class="c-label">下载</span>
            <span class="conn-main wf-num">{{ formatBytes(row.down) }}</span>
            <span class="conn-sub wf-num">{{ rateText(row.downRate) }}</span>
          </div>
          <div class="conn-cell c-time" role="cell">
            <span class="c-label">开始 / 时长</span>
            <span class="conn-main wf-num" :title="formatDateTime(row.startMs)">{{ startText(row.startMs) }}</span>
            <span class="conn-sub wf-num">{{ elapsedText(row.startMs) }}</span>
          </div>
          <div class="conn-cell c-act" role="cell">
            <button
              type="button"
              class="wf-btn wf-btn--ghost wf-btn--sm conn-close"
              :disabled="closing(row.id)"
              :aria-label="`关闭连接 ${row.target}`"
              title="关闭这条连接"
              @click="emit('close', row)"
            >
              <LoaderCircle v-if="closing(row.id)" :size="16" class="conn-spin" aria-hidden="true" />
              <X v-else :size="16" aria-hidden="true" />
            </button>
          </div>
        </div>
      </div>
    </div>
  </div>
</template>

<style scoped>
.conn-scroll {
  max-height: min(70vh, 60em);
  overflow: auto;
  border: var(--wf-border-width) solid var(--wf-border);
  border-radius: var(--wf-radius-md);
}

/* 列宽按表格字号(em)计算;最小宽度容得下全部列的最小宽度,放不下时在外框里横向滚动。 */
.conn-table {
  min-width: 76em;
  font-size: var(--wf-text-sm);
}

.conn-head {
  position: sticky;
  top: 0;
  z-index: var(--wf-z-sticky);
  background: var(--wf-surface);
}

.conn-row {
  display: grid;
  grid-template-columns:
    minmax(10em, 1fr) minmax(10em, 1.4fr) 3.5em minmax(8em, 1fr) minmax(12em, 1.7fr)
    6.5em 6.5em 8em 3em;
  align-items: center;
  column-gap: var(--wf-space-3);
  padding: var(--wf-space-2) 0 var(--wf-space-2) var(--wf-space-3);
  border-bottom: var(--wf-border-width) solid var(--wf-border);
  background: var(--wf-surface);
}

.conn-row--head {
  color: var(--wf-text-3);
  font-weight: var(--wf-weight-medium);
}

.conn-body {
  position: relative;
}

.conn-body > .conn-row {
  position: absolute;
  top: 0;
  left: 0;
  width: 100%;
}

.conn-cell {
  display: flex;
  flex-direction: column;
  min-width: 0;
}

.c-label {
  display: none;
}

.conn-main {
  min-width: 0;
}

.conn-strong {
  font-weight: var(--wf-weight-medium);
}

.conn-sub {
  min-width: 0;
  font-size: var(--wf-text-xs);
  color: var(--wf-text-3);
}

.c-up,
.c-down {
  text-align: right;
}

.c-act {
  position: sticky;
  right: 0;
  align-self: stretch;
  flex-direction: row;
  align-items: center;
  justify-content: center;
  margin: calc(-1 * var(--wf-space-2)) 0;
  background: inherit;
  box-shadow: calc(-1 * var(--wf-border-width)) 0 0 var(--wf-border);
}

.conn-sort {
  display: inline-flex;
  align-items: center;
  gap: var(--wf-space-1);
  padding: 0;
  border: 0;
  background: transparent;
  color: inherit;
  font: inherit;
  cursor: pointer;
  white-space: nowrap;
}

.conn-sort:hover {
  color: var(--wf-text);
}

.c-up .conn-sort,
.c-down .conn-sort {
  align-self: flex-end;
}

.chain {
  display: flex;
  align-items: baseline;
  gap: var(--wf-space-1);
  min-width: 0;
  overflow: hidden;
  white-space: nowrap;
}

/* 放不下时只压缩外层组;最终节点保持完整,本身比整列还长时才截断。 */
.chain__groups {
  flex: 0 1 auto;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  color: var(--wf-text-2);
}

.chain__arrow {
  flex: none;
  color: var(--wf-text-3);
}

.chain__exit {
  flex: none;
  max-width: 100%;
  overflow: hidden;
  text-overflow: ellipsis;
  font-weight: var(--wf-weight-bold);
}

.conn-close {
  width: var(--wf-control-height-sm);
  padding: 0;
}

.conn-close:hover:not(:disabled) {
  color: var(--wf-danger);
}

.conn-spin {
  animation: conn-spin 0.9s linear infinite;
}

@keyframes conn-spin {
  to {
    transform: rotate(360deg);
  }
}

@media (prefers-reduced-motion: reduce) {
  .conn-spin {
    animation: none;
  }
}

@media (max-width: 639px) {
  .conn-table {
    min-width: 0;
  }

  .conn-head {
    display: none;
  }

  .conn-row {
    grid-template-columns: repeat(6, minmax(0, 1fr));
    grid-template-areas:
      'dst dst dst dst net act'
      'chain chain chain chain chain chain'
      'src src src rule rule rule'
      'up up down down time time';
    gap: var(--wf-space-2);
    padding: var(--wf-space-3);
  }

  .c-src {
    grid-area: src;
  }

  .c-dst {
    grid-area: dst;
  }

  .c-net {
    grid-area: net;
    align-items: flex-end;
  }

  .c-rule {
    grid-area: rule;
  }

  .c-chain {
    grid-area: chain;
  }

  .c-up {
    grid-area: up;
  }

  .c-down {
    grid-area: down;
  }

  .c-time {
    grid-area: time;
  }

  .c-act {
    grid-area: act;
    position: static;
    justify-content: flex-end;
    margin: 0;
    box-shadow: none;
  }

  .c-up,
  .c-down {
    text-align: left;
  }

  .c-label {
    display: block;
    font-size: var(--wf-text-xs);
    color: var(--wf-text-3);
  }

  .c-dst .conn-main {
    font-size: var(--wf-text-md);
  }
}
</style>

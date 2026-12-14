<!--
  日志列表(@tanstack/vue-virtual 虚拟滚动,行高按内容测量):在底部时自动跟到最新;用户往上翻就停止跟随,
  显示「回到最新」;回到底部(或点按钮)后继续跟随。级别用颜色加文字,时间用本地时刻,完整时间放 title。
-->
<script setup lang="ts">
import { computed, nextTick, onMounted, ref, watch, type ComponentPublicInstance } from 'vue'
import { useVirtualizer } from '@tanstack/vue-virtual'
import { ArrowDown } from '@lucide/vue'
import { logLevel, logSource } from '@/styles/semantic'
import { formatDateTime, formatTime } from '@/views/shared'
import type { LogRow } from '../feed'

const props = defineProps<{ rows: readonly LogRow[] }>()

/** 单行日志的预估高度(像素),实际高度渲染后测量。 */
const ROW_ESTIMATE = 30
/** 离底部不到这么多像素就算在底部。 */
const END_SLACK = 24

const scroller = ref<HTMLDivElement>()
const following = ref(true)
let lastTop = 0

// 每次换了一份 rows 都生成新的选项(含新的 getItemKey),虚拟列表才会按新 key 重新计算并保持可见位置。
const virtualizer = useVirtualizer(
  computed(() => {
    const rows = props.rows
    return {
      count: rows.length,
      getScrollElement: () => scroller.value ?? null,
      estimateSize: () => ROW_ESTIMATE,
      getItemKey: (i: number) => rows[i]?.seq ?? i,
      overscan: 10,
      // 不跟随时,顶部丢掉旧日志也保持当前看到的那一行不动。
      anchorTo: 'end' as const,
    }
  }),
)

const totalSize = computed(() => virtualizer.value.getTotalSize())
const items = computed(() =>
  virtualizer.value.getVirtualItems().flatMap((item) => {
    const row = props.rows[item.index]
    return row ? [{ item, row }] : []
  }),
)
const offset = computed(() => items.value[0]?.item.start ?? 0)

/** 行渲染后交给虚拟列表测量;卸载时传 null,让它清理已离开页面的行。 */
function measure(el: Element | ComponentPublicInstance | null) {
  virtualizer.value.measureElement(el instanceof HTMLElement ? el : null)
}

const nearEnd = (el: HTMLElement) => el.scrollHeight - el.scrollTop - el.clientHeight <= END_SLACK

function onScroll() {
  const el = scroller.value
  if (!el) return
  if (nearEnd(el)) following.value = true
  else if (el.scrollTop < lastTop - 1) following.value = false
  lastTop = el.scrollTop
}

function toLatest() {
  following.value = true
  virtualizer.value.scrollToEnd()
}

// 虚拟列表在这一轮更新结束后才接上滚动容器,所以等一个 tick 再滚到底。
onMounted(() => void nextTick(toLatest))

watch(
  () => props.rows,
  () => {
    // 筛选后内容变短、已经能看到最后一行时,不再提示「回到最新」。
    if (!following.value && scroller.value && nearEnd(scroller.value)) following.value = true
    if (following.value) virtualizer.value.scrollToEnd()
  },
  { flush: 'post' },
)
</script>

<template>
  <div class="log-list">
    <div
      ref="scroller"
      class="log-list__scroller"
      role="region"
      tabindex="0"
      aria-label="日志列表"
      @scroll.passive="onScroll"
    >
      <div class="log-list__canvas" :style="{ height: `${totalSize}px` }">
        <div class="log-list__window" :style="{ transform: `translateY(${offset}px)` }">
          <div
            v-for="{ item, row } in items"
            :key="String(item.key)"
            :ref="measure"
            :data-index="item.index"
            class="log-row"
          >
            <time class="log-row__time wf-mono wf-num" :datetime="row.time" :title="formatDateTime(row.time)">
              {{ formatTime(row.time) }}
            </time>
            <span class="wf-tag" :class="`wf-tag--${logLevel[row.level].tone}`">{{ logLevel[row.level].label }}</span>
            <span class="log-row__source">{{ logSource[row.source] }}</span>
            <span class="log-row__message wf-mono">{{ row.message }}</span>
          </div>
        </div>
      </div>
    </div>
    <button v-if="!following" type="button" class="wf-btn wf-btn--sm log-list__latest" @click="toLatest">
      <ArrowDown :size="14" aria-hidden="true" />
      回到最新
    </button>
  </div>
</template>

<style scoped>
.log-list {
  position: relative;
  flex: 1;
  min-height: 0;
  display: flex;
  flex-direction: column;
}

.log-list__scroller {
  flex: 1;
  min-height: 0;
  overflow-y: auto;
  overflow-anchor: none;
}

.log-list__canvas {
  position: relative;
  width: 100%;
}

.log-list__window {
  position: absolute;
  top: 0;
  left: 0;
  width: 100%;
}

.log-row {
  display: grid;
  grid-template-columns: max-content max-content max-content minmax(0, 1fr);
  align-items: baseline;
  gap: var(--wf-space-1) var(--wf-space-3);
  padding: var(--wf-space-1) var(--wf-space-4);
  border-bottom: var(--wf-border-width) solid var(--wf-border);
  font-size: var(--wf-text-sm);
}

.log-row__time {
  color: var(--wf-text-3);
}

.log-row__source {
  font-size: var(--wf-text-xs);
  color: var(--wf-text-3);
}

.log-row__message {
  min-width: 0;
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}

.log-list__latest {
  position: absolute;
  right: var(--wf-space-4);
  bottom: var(--wf-space-4);
  box-shadow: var(--wf-shadow-md);
}

@media (max-width: 639px) {
  .log-row {
    grid-template-columns: max-content max-content minmax(0, 1fr);
  }

  .log-row__message {
    grid-column: 1 / -1;
  }
}
</style>

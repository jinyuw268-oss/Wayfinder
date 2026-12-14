<!-- 概览出口线路表。每一行是一个出口的当前节点，桌面是卡片行，手机是一张卡片。 -->
<script setup lang="ts">
import LineMark from '@/views/shared/LineMark.vue'
import { lineColorVar } from '@/styles/semantic'
import type { ExitRow } from '../exitBoard'
import type { MarkView } from '@/views/shared/marks'

defineProps<{ rows: ExitRow[]; empty: boolean; loading: boolean }>()

function spine(mark: MarkView): string {
  if (mark.kind === 'direct') return 'var(--wf-line-direct)'
  if (mark.kind === 'reject') return 'var(--wf-line-reject)'
  if (mark.kind === 'line' && mark.color !== undefined) return lineColorVar(mark.color)
  return 'var(--wf-border)'
}

function numeric(text: string): boolean {
  return /^\d+$/.test(text)
}

function delayKind(text: string): string {
  if (text === '超时' || text === '失败') return 'danger'
  if (!numeric(text)) return 'plain'
  const ms = Number(text)
  if (ms < 100) return 'ok'
  if (ms < 200) return 'mid'
  return 'slow'
}
</script>

<template>
  <div class="board">
    <p v-if="loading && rows.length === 0" class="board__note">…</p>
    <p v-else-if="empty" class="board__note">没有启用的分流</p>
    <template v-else>
      <div class="board__head" aria-hidden="true">
        <span>出口</span>
        <span>类型</span>
        <span>当前节点</span>
        <span>倍率</span>
        <span>延迟</span>
        <span>分流</span>
        <span class="board__end">连接</span>
      </div>
      <article v-for="row in rows" :key="row.key" class="line">
        <span class="line__spine" :style="{ background: spine(row.mark) }" />
        <div class="line__desk">
          <span class="line__name">
            <LineMark :kind="row.mark.kind" :color="row.mark.color" :number="row.mark.number" />
            <span class="line__title">{{ row.name }}</span>
            <span v-if="row.fallback" class="line__pill">兜底</span>
          </span>
          <span class="line__type">{{ row.typeLabel }}</span>
          <span class="line__node">{{ row.node }}</span>
          <span class="wf-num line__rate" :class="row.rate.tier === 'plain' ? '' : `wf-rate--${row.rate.tier}`">{{
            row.rate.text
          }}</span>
          <span class="line__delay wf-num" :class="`line__delay--${delayKind(row.delayText)}`">
            <b>{{ row.delayText }}</b>
            <i v-if="numeric(row.delayText)">ms</i>
          </span>
          <span class="wf-num line__routes">{{ row.routes }}</span>
          <span class="wf-num line__conn">{{ row.connections }}</span>
        </div>
        <div class="line__phone">
          <div class="line__who">
            <LineMark :kind="row.mark.kind" :color="row.mark.color" :number="row.mark.number" />
            <span class="line__title">{{ row.name }}</span>
            <span v-if="row.fallback" class="line__pill">兜底</span>
          </div>
          <p class="line__via">{{ row.node }} · {{ row.rate.text }} · {{ row.connections }} 连接</p>
          <span class="line__delay line__delay--side wf-num" :class="`line__delay--${delayKind(row.delayText)}`">
            <b>{{ row.delayText }}</b>
            <i v-if="numeric(row.delayText)">ms</i>
          </span>
        </div>
      </article>
    </template>
  </div>
</template>

<style scoped>
.board {
  display: flex;
  flex-direction: column;
  min-width: 0;
}

.board__note {
  margin: 0;
  color: var(--wf-text-3);
  font-size: var(--wf-text-sm);
}

.board__head,
.line__desk {
  display: grid;
  grid-template-columns: 168px 72px minmax(0, 1fr) 88px 120px 72px 80px;
  align-items: center;
  gap: var(--wf-space-2);
  min-width: 0;
}

.board__head {
  padding: 0 var(--wf-space-3) var(--wf-space-2) calc(10px + var(--wf-space-3));
  color: var(--wf-text-3);
  font-size: var(--wf-text-xs);
}

.board__end,
.line__conn {
  text-align: right;
}

.line {
  display: grid;
  grid-template-columns: 10px minmax(0, 1fr);
  align-items: stretch;
  min-height: 52px;
  margin-top: var(--wf-space-2);
  overflow: hidden;
  border-radius: var(--wf-radius-lg);
  background: var(--wf-surface);
  box-shadow: var(--wf-shadow-card);
}

.line__spine {
  display: block;
  min-height: 52px;
}

.line__desk {
  padding: 0 var(--wf-space-3);
}

.line__phone {
  display: none;
}

.line__name,
.line__who {
  display: flex;
  align-items: center;
  gap: var(--wf-space-2);
  min-width: 0;
}

.line__title {
  overflow: hidden;
  font-size: var(--wf-text-name);
  font-weight: var(--wf-weight-bold);
  text-overflow: ellipsis;
  white-space: nowrap;
}

.line__pill {
  flex: none;
  padding: 0 var(--wf-space-2);
  border-radius: var(--wf-radius-pill);
  background: var(--wf-surface-2);
  color: var(--wf-text-2);
  font-size: var(--wf-text-xs);
  line-height: 20px;
}

.line__type,
.line__node,
.line__rate,
.line__routes {
  overflow: hidden;
  color: var(--wf-text-2);
  font-size: var(--wf-text-sm);
  text-overflow: ellipsis;
  white-space: nowrap;
}

.line__delay {
  display: flex;
  align-items: baseline;
  gap: 2px;
}

.line__delay b {
  font-size: var(--wf-text-num);
  font-weight: var(--wf-weight-bold);
  line-height: 1;
}

.line__delay i {
  color: var(--wf-text-3);
  font-size: var(--wf-text-xs);
  font-style: normal;
}

.line__delay--short b,
.line__delay--danger b,
.line__delay--plain b {
  font-size: var(--wf-text-name);
}

.line__delay--mid {
  color: var(--wf-delay-mid, var(--wf-text-2));
}

.line__delay--slow {
  color: var(--wf-delay-poor);
}

.line__delay--danger {
  color: var(--wf-danger);
}

.line__conn {
  font-size: var(--wf-text-num);
  font-weight: var(--wf-weight-bold);
  line-height: 1;
}

@media (max-width: 699px) {
  .board__head,
  .line__desk {
    display: none;
  }

  .line__phone {
    display: grid;
    grid-template-columns: minmax(0, 1fr) auto;
    grid-template-rows: auto auto;
    align-items: center;
    gap: 0 var(--wf-space-2);
    padding: var(--wf-space-2) var(--wf-space-3);
  }

  .line__who {
    grid-column: 1;
  }

  .line__via {
    grid-column: 1;
    margin: 0;
    overflow: hidden;
    color: var(--wf-text-2);
    font-size: var(--wf-text-xs);
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .line__delay--side {
    grid-column: 2;
    grid-row: 1 / span 2;
  }
}
</style>

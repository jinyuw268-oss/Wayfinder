<!--
  链式代理列表的一项:名称、启用开关、跳点链路(用箭头串起,窄屏换行)、本次打开面板以来最近一次测速结果;
  右上角测速、编辑、删除,删除失败的原因(如仍被引用)留在这一项下方,仍被引用时逐处列出引用方并链接到要改的设置页。
-->
<script setup lang="ts">
import { computed } from 'vue'
import { RouterLink } from 'vue-router'
import { ArrowRight, Gauge, Pencil, Trash2, X } from '@lucide/vue'
import type { Chain, NodeProbe } from '@/api'
import { MemberRefLabel, ProbeTag, formatDateTime, formatRelative, refKey, useNow } from '@/views/shared'
import CopyHelp from '@/views/shared/CopyHelp.vue'
import LineMark from '@/views/shared/LineMark.vue'
import { markFromLine } from '@/views/shared/marks'
import { DISABLE_DETAIL } from './chainForm'
import { describeReferrer, referrerRoute, type DeleteError } from './references'

const props = defineProps<{
  chain: Chain
  probe?: NodeProbe
  testing?: boolean
  toggling?: boolean
  deleting?: boolean
  deleteError?: DeleteError
}>()
const emit = defineEmits<{ test: []; edit: []; delete: []; toggle: [enabled: boolean]; dismissError: [] }>()

const now = useNow()
const mark = computed(() => markFromLine(props.chain.mark, 'chain'))

/** 开关以列表数据为准:点了先复原,由页面确认(停用要确认)并保存后再随数据变化。 */
function onSwitch(ev: Event) {
  const el = ev.target as HTMLInputElement
  const want = el.checked
  el.checked = props.chain.enabled
  emit('toggle', want)
}
</script>

<template>
  <article class="wf-card chain">
    <header class="chain__head">
      <div class="chain__title">
        <LineMark :kind="mark.kind" :color="mark.color" :number="mark.number" />
        <h3 class="chain__name">{{ chain.name }}</h3>
        <label class="chain__enable">
          <input
            type="checkbox"
            class="wf-switch"
            role="switch"
            :checked="chain.enabled"
            :disabled="toggling"
            :aria-label="`启用「${chain.name}」`"
            @change="onSwitch"
          />
          <span :class="chain.enabled ? undefined : 'wf-muted'" aria-hidden="true">
            {{ chain.enabled ? '已启用' : '已停用' }}
          </span>
        </label>
      </div>
      <span class="wf-spacer" />
      <div class="chain__actions">
        <button
          type="button"
          class="wf-btn wf-btn--sm"
          :disabled="testing"
          :aria-label="`测速「${chain.name}」`"
          @click="$emit('test')"
        >
          <Gauge :size="14" aria-hidden="true" />{{ testing ? '测速中…' : '测速' }}
        </button>
        <button type="button" class="wf-btn wf-btn--sm" :aria-label="`编辑「${chain.name}」`" @click="$emit('edit')">
          <Pencil :size="14" aria-hidden="true" />编辑
        </button>
        <button
          type="button"
          class="wf-btn wf-btn--sm wf-btn--danger"
          :disabled="deleting"
          :aria-label="`删除「${chain.name}」`"
          @click="$emit('delete')"
        >
          <Trash2 :size="14" aria-hidden="true" />{{ deleting ? '删除中…' : '删除' }}
        </button>
      </div>
    </header>
    <p v-if="!chain.enabled" class="wf-banner wf-banner--warn chain__off" role="note">
      已停用。经它的流量被拒绝。
      <CopyHelp :text="DISABLE_DETAIL" />
    </p>
    <dl class="chain__facts">
      <dt>链路</dt>
      <dd>
        <ol class="chain__hops" :aria-label="`「${chain.name}」的跳点，按连接顺序`">
          <li v-for="(hop, i) in chain.hops" :key="`${i}-${refKey(hop)}`" class="chain__hop">
            <ArrowRight v-if="i > 0" :size="14" class="chain__arrow" aria-hidden="true" />
            <MemberRefLabel :value="hop" />
            <span v-if="i === chain.hops.length - 1" class="chain__exit wf-muted">（出口）</span>
          </li>
        </ol>
      </dd>
      <dt>最近测速</dt>
      <dd class="chain__probe">
        <template v-if="probe">
          <ProbeTag :probe="probe" />
          <span v-if="probe.testedAt" class="wf-muted" :title="formatDateTime(probe.testedAt)">
            {{ formatRelative(probe.testedAt, now) }}
          </span>
          <span v-if="probe.reason && probe.status !== 'ok'" class="chain__reason wf-secondary">{{
            probe.reason
          }}</span>
        </template>
        <span v-else class="wf-muted">还没有测速</span>
      </dd>
    </dl>
    <div v-if="deleteError" class="wf-banner wf-banner--danger chain__error" role="alert">
      <div class="chain__error-text">
        <p>删除失败：{{ deleteError.message }}</p>
        <ul v-if="deleteError.referrers.length" class="chain__refs" aria-label="仍在引用这条链的设置">
          <li v-for="(r, i) in deleteError.referrers" :key="i">
            <RouterLink v-if="referrerRoute(r)" :to="{ name: referrerRoute(r) }">{{ describeReferrer(r) }}</RouterLink>
            <template v-else>{{ describeReferrer(r) }}</template>
          </li>
        </ul>
      </div>
      <button
        type="button"
        class="wf-btn wf-btn--ghost wf-btn--icon wf-btn--sm"
        aria-label="关闭这条提示"
        @click="$emit('dismissError')"
      >
        <X :size="14" aria-hidden="true" />
      </button>
    </div>
  </article>
</template>

<style scoped>
.chain {
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-3);
  min-width: 0;
}

.chain__head {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: var(--wf-space-2) var(--wf-space-3);
  min-width: 0;
}

.chain__name {
  min-width: 0;
  font-size: var(--wf-text-md);
  overflow-wrap: anywhere;
}

.chain__title {
  display: flex;
  align-items: center;
  gap: var(--wf-space-2);
  min-width: 0;
}

@media (max-width: 699px) {
  .chain__head {
    align-items: stretch;
  }

  .chain__title {
    flex: 1 1 100%;
    flex-wrap: nowrap;
  }

  .chain__name {
    flex: 1;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .chain__actions {
    width: 100%;
  }
}

.chain__enable {
  display: inline-flex;
  align-items: center;
  gap: var(--wf-space-2);
  font-size: var(--wf-text-sm);
  cursor: pointer;
}

.chain__actions {
  display: flex;
  flex-wrap: wrap;
  gap: var(--wf-space-2);
}

.chain__facts {
  display: grid;
  grid-template-columns: auto minmax(0, 1fr);
  align-items: baseline;
  gap: var(--wf-space-2) var(--wf-space-3);
  margin: 0;
  font-size: var(--wf-text-sm);
}

.chain__facts dt {
  color: var(--wf-text-3);
  white-space: nowrap;
}

.chain__facts dd {
  margin: 0;
  min-width: 0;
}

.chain__hops {
  list-style: none;
  margin: 0;
  padding: 0;
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--wf-space-1) var(--wf-space-2);
}

.chain__hop {
  display: inline-flex;
  align-items: center;
  gap: var(--wf-space-2);
  min-width: 0;
  max-width: 100%;
}

.chain__arrow {
  flex: none;
  color: var(--wf-text-3);
}

.chain__exit {
  flex: none;
  font-size: var(--wf-text-xs);
}

.chain__probe {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--wf-space-1) var(--wf-space-2);
}

.chain__reason {
  min-width: 0;
  overflow-wrap: anywhere;
}

.chain__error {
  align-items: flex-start;
}

.chain__error-text {
  flex: 1;
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-1);
  overflow-wrap: anywhere;
}

.chain__refs {
  margin: 0;
  padding-left: var(--wf-space-5);
}
</style>

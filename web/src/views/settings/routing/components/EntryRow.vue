<!-- 目标分流的一条条目:序号、名称与标签、匹配条件概要;启用开关与出口即时生效,自定义条目可编辑、删除。 -->
<script setup lang="ts">
import { computed } from 'vue'
import { Pencil, Trash2 } from '@lucide/vue'
import type { MemberRef, RoutingEntry, RoutingEntryPatch } from '@/api'
import { MemberRefPicker, sameRef, useRefCatalog } from '@/views/shared'
import LineMark from '@/views/shared/LineMark.vue'
import { markForRef } from '@/views/shared/marks'
import { countedFields } from '../match'

const props = defineProps<{
  entry: RoutingEntry
  index: number
  /** 这一条的开关或出口正在提交。 */
  busy: boolean
  /** 整页在保存或恢复默认,暂不接受修改。 */
  locked: boolean
  /** 提交中先显示的新值。 */
  pending?: RoutingEntryPatch
  /** 与已保存的相比:new 新加的,changed 改过。 */
  change?: 'new' | 'changed'
  /** 保存失败时后端指出这一条有问题的原因(如某个域名写法不对)。 */
  error?: string
}>()

const emit = defineEmits<{ toggle: [enabled: boolean]; exit: [exit: MemberRef]; edit: []; remove: [] }>()

/** 规则集名最多列出几个,其余显示总数。 */
const MAX_SETS = 3

const enabled = computed(() => props.pending?.enabled ?? props.entry.enabled)
const catalog = useRefCatalog()
const exit = computed(() => props.pending?.exit ?? props.entry.exit)
const mark = computed(() => markForRef(exit.value, catalog.groups.data.value ?? [], catalog.chains.data.value ?? []))
const ruleSets = computed(() => props.entry.match.ruleSets ?? [])
const counts = computed(() =>
  countedFields
    .map((f) => ({ key: f.key, label: f.label, n: props.entry.match[f.key]?.length ?? 0 }))
    .filter((c) => c.n > 0),
)
const noCondition = computed(() => ruleSets.value.length === 0 && counts.value.length === 0)
const off = computed(() => props.busy || props.locked)

function onToggle(ev: Event) {
  const el = ev.target as HTMLInputElement
  emit('toggle', el.checked)
  // 页面接手后以它给出的状态为准(提交中显示新值,失败时退回)。
  el.checked = enabled.value
}

function onExit(v: MemberRef | undefined) {
  if (v && !sameRef(v, exit.value)) emit('exit', v)
}
</script>

<template>
  <div class="entry" :class="{ 'entry--off': !enabled }">
    <div class="entry__main">
      <div class="entry__head">
        <span class="entry__order wf-num" :title="`优先级第 ${index + 1} 位`">{{ index + 1 }}</span>
        <span class="entry__name">{{ entry.name }}</span>
        <span v-if="entry.builtin" class="wf-tag" title="内置条目可以改出口和开关，不能删除">内置</span>
        <span v-else class="wf-tag wf-tag--info">自定义</span>
        <span v-if="change === 'new'" class="wf-tag wf-tag--warn">未保存</span>
        <span v-else-if="change === 'changed'" class="wf-tag wf-tag--warn">有未保存的修改</span>
      </div>
      <p class="entry__match">
        <span v-if="ruleSets.length" class="entry__sets">
          <span class="wf-muted">规则集</span>
          <code v-for="name in ruleSets.slice(0, MAX_SETS)" :key="name" class="entry__set">{{ name }}</code>
          <span v-if="ruleSets.length > MAX_SETS" class="wf-muted">等 {{ ruleSets.length }} 个</span>
        </span>
        <span v-for="c in counts" :key="c.key" class="entry__count">{{ c.label }} {{ c.n }} 条</span>
        <span v-if="noCondition" class="entry__none">没有匹配条件</span>
      </p>
      <p v-if="error" class="wf-field__error entry__error" role="alert">这一条保存不了：{{ error }}</p>
    </div>
    <div class="entry__controls">
      <label class="entry__toggle">
        <input
          type="checkbox"
          class="wf-switch"
          role="switch"
          :checked="enabled"
          :disabled="off"
          :aria-label="`启用「${entry.name}」`"
          @change="onToggle"
        />
        <span class="entry__toggle-text wf-secondary" aria-live="polite">
          {{ busy ? '正在应用…' : enabled ? '已启用' : '已停用' }}
        </span>
      </label>
      <div class="entry__exit-row">
        <LineMark :kind="mark.kind" :color="mark.color" :number="mark.number" />
        <MemberRefPicker
          class="entry__exit"
          :model-value="exit"
          :label="`「${entry.name}」的出口`"
          hide-label
          :disabled="off"
          @update:model-value="onExit"
        />
      </div>
      <div class="entry__actions">
        <template v-if="!entry.builtin">
          <button
            type="button"
            class="wf-btn wf-btn--ghost wf-btn--icon wf-btn--sm"
            :disabled="locked"
            :aria-label="`编辑「${entry.name}」`"
            title="编辑"
            @click="emit('edit')"
          >
            <Pencil :size="16" aria-hidden="true" />
          </button>
          <button
            type="button"
            class="wf-btn wf-btn--ghost wf-btn--icon wf-btn--sm entry__delete"
            :disabled="locked"
            :aria-label="`删除「${entry.name}」`"
            title="删除"
            @click="emit('remove')"
          >
            <Trash2 :size="16" aria-hidden="true" />
          </button>
        </template>
      </div>
    </div>
  </div>
</template>

<style scoped>
.entry {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--wf-space-2) var(--wf-space-4);
}

.entry__main {
  flex: 1 1 220px;
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-1);
}

.entry--off .entry__main {
  opacity: 0.6;
}

.entry__head {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: var(--wf-space-2);
  min-width: 0;
}

.entry__order {
  min-width: 1.5em;
  font-size: var(--wf-text-sm);
  color: var(--wf-text-3);
}

.entry__name {
  font-weight: var(--wf-weight-medium);
  word-break: break-word;
}

.entry__match {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--wf-space-1) var(--wf-space-3);
  font-size: var(--wf-text-sm);
  color: var(--wf-text-2);
}

.entry__sets {
  display: inline-flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--wf-space-1);
  min-width: 0;
}

.entry__set {
  padding: 0 var(--wf-space-1);
  border-radius: var(--wf-radius-sm);
  background: var(--wf-surface-2);
  word-break: break-all;
}

.entry__none {
  color: var(--wf-danger);
}

.entry__error {
  overflow-wrap: anywhere;
}

.entry__controls {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: var(--wf-space-2) var(--wf-space-3);
}

.entry__exit-row {
  display: flex;
  align-items: center;
  gap: var(--wf-space-2);
  flex: 1 1 12em;
  min-width: 0;
}

.entry__exit {
  flex: 1;
  min-width: 0;
}

.entry__toggle {
  display: inline-flex;
  align-items: center;
  gap: var(--wf-space-2);
  min-width: 6.5em;
  cursor: pointer;
}

.entry__toggle-text {
  font-size: var(--wf-text-sm);
  white-space: nowrap;
}

.entry__exit {
  width: 200px;
  max-width: 100%;
}

@media (min-width: 1024px) {
  .entry__exit {
    width: 240px;
  }
}

@media (max-width: 699px) {
  .entry,
  .entry__controls,
  .entry__exit-row {
    min-width: 0;
    max-width: 100%;
  }

  .entry__controls,
  .entry__exit-row {
    flex-wrap: wrap;
    width: 100%;
  }

  .entry__exit {
    width: auto;
    flex: 1 1 0;
  }

  .entry__toggle {
    min-width: 0;
  }
}

.entry__actions {
  display: flex;
  gap: var(--wf-space-1);
  width: calc(var(--wf-control-height) * 2 + var(--wf-space-1));
}

@media (max-width: 699px) {
  .entry__actions {
    width: auto;
    flex: 0 0 auto;
  }
}

.entry__delete {
  color: var(--wf-danger);
}
</style>

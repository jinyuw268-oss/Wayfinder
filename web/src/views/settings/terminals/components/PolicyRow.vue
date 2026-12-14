<!-- 终端分流的一条策略:序号、名称、识别条件概要、动作与出口;启用开关即时生效,可编辑、删除。 -->
<script setup lang="ts">
import { computed } from 'vue'
import { Pencil, Trash2 } from '@lucide/vue'
import type { TerminalPolicy } from '@/api'
import { terminalMode } from '@/styles/semantic'
import { MemberRefLabel, useRefCatalog } from '@/views/shared'
import { matchFields, modeTagClass } from '../terminal'

const props = defineProps<{
  policy: TerminalPolicy
  index: number
  /** 这一条的开关正在提交。 */
  busy: boolean
  /** 这一条正在删除。 */
  removing: boolean
  /** 提交中先显示的新开关状态。 */
  pendingEnabled?: boolean
}>()

const emit = defineEmits<{ toggle: [enabled: boolean]; edit: []; remove: [] }>()

/** 每组条件最多列出几个值,其余显示总数。 */
const MAX_VALUES = 3

const catalog = useRefCatalog()
const enabled = computed(() => props.pendingEnabled ?? props.policy.enabled)
/** 动作与出口的完整文字(出口名太长被截断时,悬停可看全)。 */
const actionTitle = computed(() => {
  const label = terminalMode[props.policy.mode].label
  if (props.policy.mode !== 'exit') return label
  const r = catalog.resolve(props.policy.exit)
  return r.state === 'empty' ? `${label}：未指定出口` : `${label}：${r.kindLabel}「${r.name}」`
})
const groups = computed(() =>
  matchFields
    .map((f) => ({ key: f.key, label: f.label, values: props.policy.match[f.key] ?? [] }))
    .filter((g) => g.values.length > 0),
)

function onToggle(ev: Event) {
  const el = ev.target as HTMLInputElement
  emit('toggle', el.checked)
  // 页面接手后以它给出的状态为准(提交中显示新值,失败时退回)。
  el.checked = enabled.value
}
</script>

<template>
  <div class="policy" :class="{ 'policy--off': !enabled }">
    <div class="policy__main">
      <div class="policy__head">
        <span class="policy__order wf-num" :title="`优先级第 ${index + 1} 位`">{{ index + 1 }}</span>
        <span class="policy__name">{{ policy.name }}</span>
      </div>
      <p class="policy__match">
        <span v-for="g in groups" :key="g.key" class="policy__cond">
          <span class="wf-muted">{{ g.label }}</span>
          <code v-for="(v, i) in g.values.slice(0, MAX_VALUES)" :key="i" class="policy__value">{{ v }}</code>
          <span v-if="g.values.length > MAX_VALUES" class="wf-muted">等 {{ g.values.length }} 个</span>
        </span>
        <span v-if="!groups.length" class="policy__none">没有识别条件</span>
      </p>
    </div>
    <div class="policy__side">
      <div class="policy__action" :title="actionTitle">
        <span class="wf-tag" :class="modeTagClass(policy.mode)">{{ terminalMode[policy.mode].label }}</span>
        <MemberRefLabel v-if="policy.mode === 'exit'" :value="policy.exit" empty-text="未指定出口" />
      </div>
      <label class="policy__toggle">
        <input
          type="checkbox"
          class="wf-switch"
          role="switch"
          :checked="enabled"
          :disabled="busy || removing"
          :aria-label="`启用「${policy.name}」`"
          @change="onToggle"
        />
        <span class="policy__toggle-text wf-secondary" aria-live="polite">
          {{ busy ? '正在应用…' : enabled ? '已启用' : '已停用' }}
        </span>
      </label>
      <div class="policy__actions">
        <button
          type="button"
          class="wf-btn wf-btn--ghost wf-btn--icon wf-btn--sm"
          :disabled="removing"
          :aria-label="`编辑「${policy.name}」`"
          title="编辑"
          @click="emit('edit')"
        >
          <Pencil :size="16" aria-hidden="true" />
        </button>
        <button
          type="button"
          class="wf-btn wf-btn--ghost wf-btn--icon wf-btn--sm policy__delete"
          :disabled="removing"
          :aria-label="`删除「${policy.name}」`"
          :title="removing ? '正在删除…' : '删除'"
          @click="emit('remove')"
        >
          <Trash2 :size="16" aria-hidden="true" />
        </button>
      </div>
    </div>
  </div>
</template>

<style scoped>
.policy {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--wf-space-2) var(--wf-space-4);
}

.policy__main {
  flex: 1 1 220px;
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-1);
}

.policy--off .policy__main,
.policy--off .policy__action {
  opacity: 0.6;
}

.policy__head {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: var(--wf-space-2);
  min-width: 0;
}

.policy__order {
  min-width: 1.5em;
  font-size: var(--wf-text-sm);
  color: var(--wf-text-3);
}

.policy__name {
  font-weight: var(--wf-weight-medium);
  word-break: break-word;
}

.policy__match {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--wf-space-1) var(--wf-space-3);
  font-size: var(--wf-text-sm);
  color: var(--wf-text-2);
}

.policy__cond {
  display: inline-flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--wf-space-1);
  min-width: 0;
}

.policy__value {
  padding: 0 var(--wf-space-1);
  border-radius: var(--wf-radius-sm);
  background: var(--wf-surface-2);
  word-break: break-all;
}

.policy__none {
  color: var(--wf-danger);
}

.policy__side {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: var(--wf-space-2) var(--wf-space-3);
  min-width: 0;
}

.policy__action {
  display: flex;
  align-items: center;
  gap: var(--wf-space-2);
  width: 240px;
  max-width: 100%;
  min-width: 0;
}

@media (min-width: 1024px) {
  .policy__action {
    width: 300px;
  }
}

.policy__toggle {
  display: inline-flex;
  align-items: center;
  gap: var(--wf-space-2);
  min-width: 6.5em;
  cursor: pointer;
}

.policy__toggle-text {
  font-size: var(--wf-text-sm);
  white-space: nowrap;
}

.policy__actions {
  display: flex;
  gap: var(--wf-space-1);
}

.policy__delete {
  color: var(--wf-danger);
}
</style>

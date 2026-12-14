<!--
  故障转移页签编辑:至少两个页签,顺序即优先级(可上下移);每个页签有名称、页签内的挑选方式与成员。
  v-model 绑定 LaneForm[]。
-->
<script setup lang="ts">
import { nextTick, ref, useId } from 'vue'
import { ChevronDown, ChevronUp, Plus, Trash2 } from '@lucide/vue'
import { laneModeValues, type LaneMode } from '@/api'
import { laneMode } from '@/styles/semantic'
import { ChoiceCards } from '@/views/shared'
import MembersEditor from './MembersEditor.vue'
import { newLane, nextLaneKey, type LaneForm, type MembersErrors } from './groupForm'

defineProps<{ selfId?: string; error?: string; membersErrors: MembersErrors[] }>()
const lanes = defineModel<LaneForm[]>({ required: true })

const uid = useId()
const root = ref<HTMLElement>()
const MIN_LANES = 2

const laneHelp: Record<LaneMode, string> = {
  auto: '页签内按测速自动使用延迟最低的成员。',
  manual: '页签内在代理页手动选择使用哪个成员。',
}
const modeOptions = laneModeValues.map((v) => ({ value: v, title: laneMode[v], desc: laneHelp[v] }))

const titleOf = (lane: LaneForm, i: number) => lane.name.trim() || `页签 ${i + 1}`

/** 上移 / 下移;到头时不动。被移动的页签在列表里重新插入时焦点会丢,移动后把焦点放回它的同一个按钮上。 */
async function move(i: number, delta: -1 | 1) {
  const j = i + delta
  const list = [...lanes.value]
  const a = list[i]
  const b = list[j]
  if (!a || !b) return
  list[i] = b
  list[j] = a
  lanes.value = list
  await nextTick()
  root.value
    ?.querySelector<HTMLButtonElement>(`[data-lane="${a.key}"] [data-move="${delta < 0 ? 'up' : 'down'}"]`)
    ?.focus()
}

function remove(i: number) {
  if (lanes.value.length <= MIN_LANES) return
  lanes.value = lanes.value.filter((_, k) => k !== i)
}

function add() {
  lanes.value = [...lanes.value, newLane(nextLaneKey(lanes.value), 'manual')]
}
</script>

<template>
  <div ref="root" class="lanes">
    <ol class="lanes__list">
      <li
        v-for="(lane, i) in lanes"
        :key="lane.key"
        class="lanes__item"
        :data-lane="lane.key"
        :aria-labelledby="`${uid}-${lane.key}-title`"
      >
        <header class="lanes__head">
          <span class="wf-tag" :class="i === 0 ? 'wf-tag--info' : undefined">第 {{ i + 1 }} 优先</span>
          <h4 :id="`${uid}-${lane.key}-title`" class="lanes__title wf-truncate">{{ titleOf(lane, i) }}</h4>
          <span class="wf-spacer" />
          <!-- 到顶 / 到底时用 aria-disabled 而不是 disabled,焦点留在按钮上,不掉到页面开头。 -->
          <button
            type="button"
            class="wf-btn wf-btn--ghost wf-btn--icon wf-btn--sm lanes__move"
            :aria-disabled="i === 0 ? 'true' : undefined"
            :aria-label="`把「${titleOf(lane, i)}」上移`"
            data-move="up"
            @click="move(i, -1)"
          >
            <ChevronUp :size="16" aria-hidden="true" />
          </button>
          <button
            type="button"
            class="wf-btn wf-btn--ghost wf-btn--icon wf-btn--sm lanes__move"
            :aria-disabled="i === lanes.length - 1 ? 'true' : undefined"
            :aria-label="`把「${titleOf(lane, i)}」下移`"
            data-move="down"
            @click="move(i, 1)"
          >
            <ChevronDown :size="16" aria-hidden="true" />
          </button>
          <button
            type="button"
            class="wf-btn wf-btn--ghost wf-btn--icon wf-btn--sm lanes__remove"
            :disabled="lanes.length <= MIN_LANES"
            :title="lanes.length <= MIN_LANES ? '故障转移至少需要两个页签。' : undefined"
            :aria-label="`删除「${titleOf(lane, i)}」`"
            @click="remove(i)"
          >
            <Trash2 :size="16" aria-hidden="true" />
          </button>
        </header>
        <div class="wf-field">
          <label :for="`${uid}-${lane.key}-name`" class="wf-field__label">页签名称</label>
          <input
            :id="`${uid}-${lane.key}-name`"
            v-model="lane.name"
            type="text"
            class="wf-input"
            autocomplete="off"
            :aria-describedby="`${uid}-${lane.key}-name-hint`"
          />
          <p :id="`${uid}-${lane.key}-name-hint`" class="wf-field__hint">
            可不填；显示在代理页，不填时显示为「页签 {{ i + 1 }}」。
          </p>
        </div>
        <ChoiceCards v-model="lane.mode" legend="页签内的挑选方式" :options="modeOptions" />
        <MembersEditor v-model="lane.members" :self-id="selfId" :errors="membersErrors[i] ?? {}" />
      </li>
    </ol>
    <p v-if="error" class="wf-field__error" role="alert">{{ error }}</p>
    <div>
      <button type="button" class="wf-btn" @click="add"><Plus :size="16" aria-hidden="true" />添加页签</button>
    </div>
  </div>
</template>

<style scoped>
.lanes {
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-3);
}

.lanes__list {
  list-style: none;
  margin: 0;
  padding: 0;
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-3);
}

.lanes__item {
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-4);
  padding: var(--wf-space-3) var(--wf-space-4) var(--wf-space-4);
  border: var(--wf-border-width) solid var(--wf-border);
  border-radius: var(--wf-radius-md);
  background: var(--wf-surface);
  min-width: 0;
}

.lanes__head {
  display: flex;
  align-items: center;
  gap: var(--wf-space-2);
  min-width: 0;
}

.lanes__title {
  min-width: 0;
  font-size: var(--wf-text-md);
}

.lanes__remove:not(:disabled) {
  color: var(--wf-danger);
}

.lanes__move[aria-disabled='true'] {
  opacity: 0.55;
  cursor: not-allowed;
}

.lanes__move[aria-disabled='true']:hover {
  background: transparent;
}
</style>

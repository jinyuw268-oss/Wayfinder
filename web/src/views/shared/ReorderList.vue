<!--
  可排序列表:每项有上移 / 下移按钮(键盘可用),可选按住左侧把手拖拽;一次移动后发出新的完整 id 顺序。
  用法:<ReorderList :items="subs" v-slot="{ item }" @reorder="saveOrder"> {{ item.name }} </ReorderList>
-->
<script setup lang="ts" generic="T extends { id: string }">
import { nextTick, ref, watch } from 'vue'
import { ChevronDown, ChevronUp, GripVertical } from '@lucide/vue'

const props = withDefaults(
  defineProps<{
    items: readonly T[]
    /** 每项可见名称,用于移动按钮的无障碍标签,如 (s) => s.name。 */
    labelOf?: (item: T) => string
    /** 允许拖拽,缺省开启;键盘用户始终可用上 / 下按钮。 */
    draggable?: boolean
    disabled?: boolean
  }>(),
  { labelOf: undefined, draggable: true, disabled: false },
)

const emit = defineEmits<{ reorder: [ids: string[]] }>()

defineSlots<{ default: (props: { item: T; index: number }) => unknown }>()

const dragFrom = ref<number>()
const dragOver = ref<number>()

const nameAt = (i: number) => props.labelOf?.(props.items[i] as T) ?? `第 ${i + 1} 项`

function emitMoved(from: number, to: number): boolean {
  if (props.disabled || from === to || from < 0 || to < 0 || to >= props.items.length) return false
  const ids = props.items.map((it) => it.id)
  const [moved] = ids.splice(from, 1)
  if (moved === undefined) return false
  ids.splice(to, 0, moved)
  emit('reorder', ids)
  return true
}

// 用按钮移动后,列表按新顺序重排时被移动的那一行会重新插入,焦点随之丢失;这里把焦点放回它的同一个按钮上。
const listEl = ref<HTMLUListElement>()
let refocus: { id: string; dir: 'up' | 'down' } | undefined

function moveBy(i: number, dir: 'up' | 'down') {
  const id = props.items[i]?.id
  if (id !== undefined && emitMoved(i, dir === 'up' ? i - 1 : i + 1)) refocus = { id, dir }
}

watch(
  () => props.items.map((it) => it.id).join('\n'),
  async () => {
    const r = refocus
    refocus = undefined
    if (!r) return
    await nextTick()
    // 焦点还在别处(没丢,或用户已移开)时不抢焦点。
    const active = document.activeElement
    if (active && active !== document.body) return
    const row = Array.from(listEl.value?.children ?? []).find(
      (el) => el instanceof HTMLElement && el.dataset.reorderId === r.id,
    )
    row?.querySelector<HTMLButtonElement>(`[data-move="${r.dir}"]`)?.focus()
  },
  { flush: 'post' },
)

// 只有把手可拖(行内的输入框、按钮照常可选中、可点);拖动时的影像用整行。
function onDragStart(i: number, ev: DragEvent) {
  if (!props.draggable || props.disabled) {
    ev.preventDefault()
    return
  }
  dragFrom.value = i
  const dt = ev.dataTransfer
  if (!dt) return
  dt.effectAllowed = 'move'
  dt.setData('text/plain', String(i))
  const row = ev.currentTarget instanceof Element ? ev.currentTarget.closest('li') : null
  if (row) {
    const r = row.getBoundingClientRect()
    dt.setDragImage(row, ev.clientX - r.left, ev.clientY - r.top)
  }
}

function onDragOver(i: number, ev: DragEvent) {
  if (dragFrom.value === undefined) return
  ev.preventDefault()
  dragOver.value = i
  if (ev.dataTransfer) ev.dataTransfer.dropEffect = 'move'
}

function onListDragLeave(ev: DragEvent) {
  const next = ev.relatedTarget
  if (!(next instanceof Node) || !(ev.currentTarget instanceof Node) || !ev.currentTarget.contains(next)) {
    dragOver.value = undefined
  }
}

function onDrop(i: number) {
  if (dragFrom.value !== undefined) emitMoved(dragFrom.value, i)
  dragFrom.value = undefined
  dragOver.value = undefined
}

function onDragEnd() {
  dragFrom.value = undefined
  dragOver.value = undefined
}
</script>

<template>
  <ul ref="listEl" class="reorder" role="list" @dragleave="onListDragLeave">
    <li
      v-for="(item, i) in items"
      :key="item.id"
      :data-reorder-id="item.id"
      class="reorder__item"
      :class="{ 'reorder__item--over': dragOver === i, 'reorder__item--dragging': dragFrom === i }"
      @dragover="onDragOver(i, $event)"
      @drop.prevent="onDrop(i)"
    >
      <span
        v-if="draggable"
        class="reorder__grip wf-muted"
        :class="{ 'reorder__grip--off': disabled }"
        :draggable="disabled ? undefined : 'true'"
        aria-hidden="true"
        @dragstart="onDragStart(i, $event)"
        @dragend="onDragEnd"
      >
        <GripVertical :size="16" />
      </span>
      <div class="reorder__content"><slot :item="item" :index="i" /></div>
      <div class="reorder__moves">
        <!-- 到顶 / 到底时用 aria-disabled 而不是 disabled,焦点留在按钮上,不掉到页面开头。 -->
        <button
          type="button"
          class="wf-btn wf-btn--ghost wf-btn--icon wf-btn--sm"
          :disabled="disabled"
          :aria-disabled="i === 0 ? 'true' : undefined"
          :aria-label="`把「${nameAt(i)}」上移`"
          data-move="up"
          @click="moveBy(i, 'up')"
        >
          <ChevronUp :size="16" aria-hidden="true" />
        </button>
        <button
          type="button"
          class="wf-btn wf-btn--ghost wf-btn--icon wf-btn--sm"
          :disabled="disabled"
          :aria-disabled="i === items.length - 1 ? 'true' : undefined"
          :aria-label="`把「${nameAt(i)}」下移`"
          data-move="down"
          @click="moveBy(i, 'down')"
        >
          <ChevronDown :size="16" aria-hidden="true" />
        </button>
      </div>
    </li>
  </ul>
</template>

<style scoped>
.reorder {
  list-style: none;
  margin: 0;
  padding: 0;
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-2);
}

.reorder__item {
  display: flex;
  align-items: center;
  gap: var(--wf-space-2);
  padding: var(--wf-space-2) var(--wf-space-3);
  border: var(--wf-border-width) solid var(--wf-border);
  border-radius: var(--wf-radius-md);
  background: var(--wf-surface);
}

.reorder__item--over {
  border-color: var(--wf-accent);
}

.reorder__item--dragging {
  opacity: 0.6;
}

.reorder__grip {
  flex: none;
  display: inline-flex;
  cursor: grab;
}

.reorder__grip--off {
  cursor: not-allowed;
}

.reorder__content {
  flex: 1;
  min-width: 0;
}

.reorder__moves {
  flex: none;
  display: flex;
  gap: var(--wf-space-1);
}

.reorder__moves .wf-btn[aria-disabled='true'] {
  opacity: 0.55;
  cursor: not-allowed;
}

.reorder__moves .wf-btn[aria-disabled='true']:hover {
  background: transparent;
}
</style>

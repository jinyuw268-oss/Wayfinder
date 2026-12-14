<!--
  跳点列表:每一跳一个引用选择器(节点 / 节点组 / 链式代理),至少两跳,可上下移、删除、添加。
  第一跳先连上,之后每一跳经前一跳拨号,最后一跳是出口;不列出正在编辑的链自己,也不列出其他跳已经用到的对象。
  v-model 绑定 HopForm[]。
-->
<script setup lang="ts">
import { nextTick, ref } from 'vue'
import { ChevronDown, ChevronUp, Plus, Trash2 } from '@lucide/vue'
import { GuideHint, MemberRefPicker, useRefCatalog } from '@/views/shared'
import { HOP_KINDS, MIN_HOPS, nextHopKey, type HopForm } from './chainForm'

const props = defineProps<{ selfId?: string; error?: string; hopErrors: readonly (string | undefined)[] }>()
const hops = defineModel<HopForm[]>({ required: true })

const catalog = useRefCatalog()
const root = ref<HTMLElement>()

function excludeFor(i: number): string[] {
  const used = hops.value.flatMap((h, k) => (k !== i && h.ref?.id ? [h.ref.id] : []))
  return props.selfId ? [props.selfId, ...used] : used
}

const nameOf = (i: number) => {
  const r = hops.value[i]?.ref
  return r ? `第 ${i + 1} 跳「${catalog.nameOf(r)}」` : `第 ${i + 1} 跳`
}

/** 上移 / 下移;到头时不动。被移动的那一跳在列表里重新插入时焦点会丢,移动后把焦点放回它的同一个按钮上。 */
async function move(i: number, delta: -1 | 1) {
  const j = i + delta
  const list = [...hops.value]
  const a = list[i]
  const b = list[j]
  if (!a || !b) return
  list[i] = b
  list[j] = a
  hops.value = list
  await nextTick()
  root.value
    ?.querySelector<HTMLButtonElement>(`[data-hop="${a.key}"] [data-move="${delta < 0 ? 'up' : 'down'}"]`)
    ?.focus()
}

function remove(i: number) {
  if (hops.value.length <= MIN_HOPS) return
  hops.value = hops.value.filter((_, k) => k !== i)
}

function add() {
  hops.value = [...hops.value, { key: nextHopKey(hops.value) }]
}
</script>

<template>
  <div ref="root" class="hops">
    <ol class="hops__list">
      <li v-for="(hop, i) in hops" :key="hop.key" class="hops__item" :data-hop="hop.key">
        <div class="hops__head">
          <span class="wf-tag" :class="{ 'wf-tag--info': i === hops.length - 1 }">第 {{ i + 1 }} 跳</span>
          <span class="wf-spacer" />
          <!-- 到顶 / 到底时用 aria-disabled 而不是 disabled,焦点留在按钮上,不掉到页面开头。 -->
          <button
            type="button"
            class="wf-btn wf-btn--ghost wf-btn--icon wf-btn--sm hops__move"
            :aria-disabled="i === 0 ? 'true' : undefined"
            :aria-label="`把${nameOf(i)}上移`"
            data-move="up"
            @click="move(i, -1)"
          >
            <ChevronUp :size="16" aria-hidden="true" />
          </button>
          <button
            type="button"
            class="wf-btn wf-btn--ghost wf-btn--icon wf-btn--sm hops__move"
            :aria-disabled="i === hops.length - 1 ? 'true' : undefined"
            :aria-label="`把${nameOf(i)}下移`"
            data-move="down"
            @click="move(i, 1)"
          >
            <ChevronDown :size="16" aria-hidden="true" />
          </button>
          <button
            type="button"
            class="wf-btn wf-btn--ghost wf-btn--icon wf-btn--sm hops__remove"
            :disabled="hops.length <= MIN_HOPS"
            :title="hops.length <= MIN_HOPS ? '链式代理至少需要两跳。' : undefined"
            :aria-label="`删除${nameOf(i)}`"
            @click="remove(i)"
          >
            <Trash2 :size="16" aria-hidden="true" />
          </button>
        </div>
        <MemberRefPicker
          v-model="hop.ref"
          :label="`第 ${i + 1} 跳`"
          hide-label
          :kinds="HOP_KINDS"
          :exclude-ids="excludeFor(i)"
          :error="hopErrors[i]"
        />
        <p class="hops__role wf-secondary">
          {{ i === 0 ? '先连上' : `经第 ${i} 跳拨号` }}{{ i === hops.length - 1 ? '，是出口' : '' }}
        </p>
        <GuideHint v-if="i === 0" topic="chain-first-hop">
          第一跳可以是节点、组或链。其后各跳须是节点。白名单认证时第一跳选固定节点。换了节点会被拒。
        </GuideHint>
      </li>
    </ol>
    <p v-if="error" class="wf-field__error" role="alert">{{ error }}</p>
    <div>
      <button type="button" class="wf-btn" @click="add"><Plus :size="16" aria-hidden="true" />添加一跳</button>
    </div>
  </div>
</template>

<style scoped>
.hops {
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-3);
}

.hops__list {
  list-style: none;
  margin: 0;
  padding: 0;
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-2);
}

.hops__item {
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-2);
  padding: var(--wf-space-2) var(--wf-space-3) var(--wf-space-3);
  border: var(--wf-border-width) solid var(--wf-border);
  border-radius: var(--wf-radius-md);
  background: var(--wf-surface);
  min-width: 0;
}

.hops__head {
  display: flex;
  align-items: center;
  gap: var(--wf-space-2);
  min-width: 0;
}

.hops__role {
  min-width: 0;
  font-size: var(--wf-text-sm);
}

.hops__remove:not(:disabled) {
  color: var(--wf-danger);
}

.hops__move[aria-disabled='true'] {
  opacity: 0.55;
  cursor: not-allowed;
}

.hops__move[aria-disabled='true']:hover {
  background: transparent;
}
</style>

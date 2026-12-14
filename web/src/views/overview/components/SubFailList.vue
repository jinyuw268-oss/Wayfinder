<!-- 订阅更新失败。一个失败写出名字和次数；多个收成一颗胶囊，点开是不占位的浮层。 -->
<script setup lang="ts">
import { computed, onScopeDispose, ref } from 'vue'
import { TriangleAlert } from '@lucide/vue'
import type { SubscriptionView } from '@/api'

const props = defineProps<{ subscriptions: readonly SubscriptionView[]; unread?: boolean }>()
const emit = defineEmits<{ retry: [] }>()
const open = ref(false)
const root = ref<HTMLElement>()
const button = ref<HTMLButtonElement>()
const popStyle = ref<Record<string, string>>({})
const failed = computed(() => props.subscriptions.filter((s) => !!s.status.lastError || (s.status.failCount ?? 0) > 0))
const label = computed(() => {
  const list = failed.value
  if (list.length === 1) {
    const one = list[0]
    if (!one) return ''
    const times = one.status.failCount ?? 0
    return times > 0 ? `${one.name} 更新失败 ${times} 次` : `${one.name} 更新失败`
  }
  return `${list.length} 个订阅更新失败`
})

function place() {
  const box = button.value?.getBoundingClientRect()
  if (!box || window.innerWidth > 699) {
    popStyle.value = {}
    return
  }
  popStyle.value = { top: `${Math.round(box.bottom + 4)}px` }
}

function toggle() {
  if (failed.value.length < 2) return
  open.value = !open.value
  if (open.value) place()
}

function close() {
  if (!open.value) return
  open.value = false
  button.value?.focus()
}

function onDoc(ev: MouseEvent) {
  if (!open.value) return
  const target = ev.target
  if (target instanceof Node && root.value?.contains(target)) return
  open.value = false
}

function onKey(ev: KeyboardEvent) {
  if (ev.key === 'Escape') close()
}

if (typeof document !== 'undefined') {
  document.addEventListener('mousedown', onDoc)
  document.addEventListener('keydown', onKey)
  onScopeDispose(() => {
    document.removeEventListener('mousedown', onDoc)
    document.removeEventListener('keydown', onKey)
  })
}
</script>

<template>
  <div v-if="unread" class="fail">
    <button type="button" class="pill pill--muted" @click="emit('retry')">订阅状态未读到</button>
  </div>
  <div v-else-if="failed.length" ref="root" class="fail">
    <button
      ref="button"
      type="button"
      class="pill"
      :aria-expanded="failed.length > 1 ? open : undefined"
      :aria-haspopup="failed.length > 1 ? 'dialog' : undefined"
      @click="toggle"
    >
      <TriangleAlert :size="16" aria-hidden="true" />
      <span>{{ label }}</span>
    </button>
    <div v-if="open && failed.length > 1" class="fail__pop" role="dialog" aria-label="更新失败的订阅" :style="popStyle">
      <ul>
        <li v-for="s in failed" :key="s.id" tabindex="0">{{ s.name }} 连续失败 {{ s.status.failCount ?? 0 }} 次</li>
      </ul>
    </div>
  </div>
</template>

<style scoped>
.fail {
  position: relative;
  display: flex;
  flex-direction: column;
  align-items: flex-start;
}

.pill {
  display: inline-flex;
  align-items: center;
  gap: var(--wf-space-1);
  max-width: 100%;
  padding: 0 var(--wf-space-3);
  border: 0;
  border-radius: var(--wf-radius-pill);
  background: var(--wf-danger-soft);
  color: var(--wf-danger);
  font: inherit;
  font-size: var(--wf-text-sm);
  font-weight: var(--wf-weight-bold);
  line-height: 32px;
  white-space: nowrap;
  cursor: pointer;
}

.pill--muted {
  background: var(--wf-surface-2);
  color: var(--wf-text-2);
}

.fail__pop {
  position: absolute;
  z-index: var(--wf-z-dropdown);
  top: calc(100% + var(--wf-space-1));
  right: 0;
  min-width: 220px;
  max-width: min(360px, calc(100vw - 24px));
  padding: var(--wf-space-2) var(--wf-space-3);
  border-radius: var(--wf-radius-md);
  background: var(--wf-surface);
  box-shadow: var(--wf-shadow-card);
}

.fail__pop ul {
  margin: 0;
  padding: 0;
  list-style: none;
}

.fail__pop li {
  padding: var(--wf-space-1) 0;
  outline: none;
}

.fail__pop li:focus-visible {
  box-shadow: var(--wf-focus-ring);
}

@media (max-width: 699px) {
  .fail__pop {
    position: fixed;
    left: 12px;
    right: 12px;
    width: auto;
    max-width: none;
  }
}
</style>

<!--
  对话框(契约文件:改动需同步 contracts.lock):基于原生 <dialog>,Esc 与点遮罩关闭。
  用法:<WfDialog v-model:open="show" title="新增订阅"> 内容 <template #footer>按钮</template></WfDialog>
-->
<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref, useId, watch } from 'vue'
import { X } from '@lucide/vue'

const titleId = useId()
const props = defineProps<{ title: string; width?: string }>()
const open = defineModel<boolean>('open', { required: true })
const el = ref<HTMLDialogElement>()

let observer: MutationObserver | undefined
let openedAt: Element | null = null
let userActed = false

function stopWaiting() {
  observer?.disconnect()
  observer = undefined
  el.value?.removeEventListener('keydown', onUser)
  el.value?.removeEventListener('pointerdown', onUser)
}

function onUser() {
  userActed = true
  stopWaiting()
}

function firstField(d: HTMLDialogElement): HTMLElement | null {
  return d.querySelector<HTMLElement>('input:not([type="hidden"]), select, textarea')
}

/** 三个条件都成立才移：焦点还在对话框里、还停在打开时的位置、用户还没按过键或点过。触屏不移。 */
function tryFocus() {
  const d = el.value
  if (!d?.open) return
  const fine = typeof window.matchMedia === 'function' && window.matchMedia('(pointer: fine)').matches
  if (!fine || userActed) return
  const active = document.activeElement
  const inside = !!active && d.contains(active)
  const atOpen = active === openedAt
  const stillOutside = !inside && (active === document.body || active === document.documentElement || active == null)
  if (inside && !atOpen) return
  if (!atOpen && !stillOutside) return
  const field = firstField(d)
  if (!field) return
  field.focus()
  stopWaiting()
}

function arm() {
  const d = el.value
  if (!d) return
  stopWaiting()
  userActed = false
  openedAt = document.activeElement
  d.addEventListener('keydown', onUser)
  d.addEventListener('pointerdown', onUser)
  observer = new MutationObserver(() => tryFocus())
  observer.observe(d, { childList: true, subtree: true })
  requestAnimationFrame(() => tryFocus())
}

function sync(v: boolean) {
  const d = el.value
  if (!d) return
  if (v && !d.open) {
    d.showModal()
    arm()
  }
  if (!v && d.open) {
    stopWaiting()
    d.close()
  }
}

watch(open, sync)
onMounted(() => sync(open.value))
onBeforeUnmount(stopWaiting)

function onBackdrop(ev: MouseEvent) {
  if (ev.target === el.value) open.value = false
}

// Esc 让浏览器先关掉对话框再发 close。那时 open 已经是 false，sync 不会再摘监听，所以这里先摘。
function onDialogClose() {
  stopWaiting()
  open.value = false
}
</script>

<template>
  <dialog
    ref="el"
    class="wf-dialog"
    :aria-labelledby="titleId"
    :style="{ width: props.width ?? 'min(560px, calc(100vw - 32px))' }"
    @close="onDialogClose"
    @click="onBackdrop"
  >
    <div class="wf-dialog__inner">
      <header class="wf-dialog__header">
        <h2 :id="titleId">{{ title }}</h2>
        <button type="button" class="wf-btn wf-btn--ghost wf-btn--icon" aria-label="关闭" @click="open = false">
          <X :size="18" aria-hidden="true" />
        </button>
      </header>
      <div class="wf-dialog__body"><slot /></div>
      <footer v-if="$slots.footer" class="wf-dialog__footer"><slot name="footer" /></footer>
    </div>
  </dialog>
</template>

<style scoped>
.wf-dialog {
  padding: 0;
  border: 0;
  border-radius: var(--wf-radius-lg);
  background: var(--wf-surface);
  color: var(--wf-text);
  box-shadow: var(--wf-shadow-lg);
  max-height: calc(100vh - 48px);
}

.wf-dialog::backdrop {
  background: var(--wf-overlay);
}

.wf-dialog__inner {
  display: flex;
  flex-direction: column;
  max-height: calc(100vh - 48px);
}

.wf-dialog__header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: var(--wf-space-4) var(--wf-space-4) var(--wf-space-2);
}

.wf-dialog__body {
  padding: var(--wf-space-2) var(--wf-space-4) var(--wf-space-4);
  overflow: auto;
}

.wf-dialog__footer {
  display: flex;
  justify-content: flex-end;
  gap: var(--wf-space-2);
  padding: var(--wf-space-3) var(--wf-space-4);
  border-top: var(--wf-border-width) solid var(--wf-border);
}
</style>

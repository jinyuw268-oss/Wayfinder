<!-- 确认框(基于 WfDialog,配合 useConfirm):在页面里放一个,承接 confirm() 的显示。无自有属性。 -->
<script setup lang="ts">
import { computed, nextTick, watch } from 'vue'
import WfDialog from '@/components/WfDialog.vue'
import { settleConfirm, useConfirmHost, type ConfirmRequest } from './useConfirm'

const host = useConfirmHost()
/** 本宿主要显示的请求;同时挂着多个宿主时只有最后挂上的那个有值。 */
const req = computed(() => (host.active.value ? host.pending.value : undefined))
const busy = computed(() => req.value !== undefined && host.busyId.value === req.value.id)
const open = computed({
  get: () => req.value !== undefined,
  set: (v) => {
    if (!v) cancel()
  },
})

/** 执行 onConfirm 期间被浏览器关掉的请求(Chrome 连按 Esc 时不理会 preventDefault):执行失败时按取消处理。 */
let closedWhileBusy: ConfirmRequest | undefined
/** 打开前的焦点(通常是触发按钮),关闭后交还。 */
let returnFocus: HTMLElement | undefined

watch(req, (r, old) => {
  if (r && !old) {
    returnFocus = document.activeElement instanceof HTMLElement ? document.activeElement : undefined
  } else if (!r && old) {
    const el = returnFocus
    returnFocus = undefined
    void nextTick(() => {
      if (el?.isConnected) el.focus()
    })
  }
})

function cancel() {
  const r = req.value
  if (!r || busy.value) return
  settleConfirm(r, false)
}

function onNativeCancel(ev: Event) {
  if (busy.value) ev.preventDefault()
}

function onNativeClose() {
  if (busy.value && req.value) closedWhileBusy = req.value
}

async function confirm() {
  const r = req.value
  if (!r || busy.value) return
  if (!r.onConfirm) {
    settleConfirm(r, true)
    return
  }
  host.busyId.value = r.id
  closedWhileBusy = undefined
  try {
    await r.onConfirm()
    settleConfirm(r, true)
  } catch {
    // 失败时保持打开,由调用方(onConfirm 内)用 toast 说明原因;用户可重试或取消。
    // 执行期间对话框已被浏览器关掉的,按取消处理,不留下看不见的确认框。
    if (closedWhileBusy === r) settleConfirm(r, false)
  } finally {
    if (host.busyId.value === r.id) host.busyId.value = undefined
    if (closedWhileBusy === r) closedWhileBusy = undefined
  }
}
</script>

<template>
  <WfDialog
    v-if="req"
    :key="req.id"
    v-model:open="open"
    :title="req.title"
    width="min(440px, calc(100vw - 32px))"
    @cancel="onNativeCancel"
    @close="onNativeClose"
  >
    <p v-if="req.message" class="confirm__message">{{ req.message }}</p>
    <template #footer>
      <button type="button" class="wf-btn" :disabled="busy" @click="cancel">{{ req.cancelText ?? '取消' }}</button>
      <button
        type="button"
        class="wf-btn"
        :class="req.danger ? 'wf-btn--danger' : 'wf-btn--primary'"
        :disabled="busy"
        @click="confirm"
      >
        {{ busy ? '处理中…' : (req.confirmText ?? '确定') }}
      </button>
    </template>
  </WfDialog>
</template>

<style scoped>
.confirm__message {
  color: var(--wf-text-2);
  word-break: break-word;
}
</style>

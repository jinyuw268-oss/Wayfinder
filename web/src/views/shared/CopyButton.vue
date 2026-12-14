<!--
  复制按钮:把 text 复制到剪贴板(navigator.clipboard,不可用时退回文档选区 execCommand),复制后短暂显示「已复制」。
  用法:<CopyButton :text="shareUrl" label="复制链接" />
-->
<script setup lang="ts">
import { onScopeDispose, ref } from 'vue'
import { Check, Copy } from '@lucide/vue'
import { showToast } from '@/composables/useToast'

const props = withDefaults(
  defineProps<{
    text: string
    /** 按钮文字;不给则只显示图标(此时请确保 title 足够说明)。 */
    label?: string
    title?: string
    disabled?: boolean
  }>(),
  { label: undefined, title: '复制', disabled: false },
)

const btn = ref<HTMLButtonElement>()
const copied = ref(false)
let timer: ReturnType<typeof setTimeout> | undefined

function flash() {
  copied.value = true
  if (timer) clearTimeout(timer)
  timer = setTimeout(() => (copied.value = false), 1500)
}

// 退路:选中一个看不见的文本框再 execCommand('copy')。用 http 访问面板(非安全上下文)时没有 navigator.clipboard,走这里。
function fallback(text: string): boolean {
  const anchor = btn.value
  // 模态对话框打开时,对话框以外的内容不可聚焦;文本框放进按钮所在的对话框里才能选中。
  const host: HTMLElement = anchor?.closest('dialog') ?? document.body
  const ta = document.createElement('textarea')
  ta.value = text
  ta.readOnly = true
  ta.tabIndex = -1
  ta.style.position = 'fixed'
  ta.style.top = '0'
  ta.style.left = '0'
  ta.style.opacity = '0'
  ta.style.pointerEvents = 'none'
  host.appendChild(ta)
  let ok = false
  try {
    ta.focus({ preventScroll: true })
    ta.select()
    // 文本框没拿到焦点或没有全选时,复制到的不是这段文字,按失败处理。
    ok =
      document.activeElement === ta &&
      ta.selectionEnd - ta.selectionStart === ta.value.length &&
      document.execCommand('copy')
  } catch {
    // 退路也不可用时,下面按失败处理。
  }
  host.removeChild(ta)
  anchor?.focus({ preventScroll: true })
  return ok
}

async function copy() {
  if (props.disabled) return
  try {
    if (navigator.clipboard?.writeText) {
      await navigator.clipboard.writeText(props.text)
      flash()
      return
    }
  } catch {
    // 继续走选区退路。
  }
  if (fallback(props.text)) flash()
  else showToast('浏览器不允许自动复制，请手动选中后复制。', 'warn')
}

onScopeDispose(() => timer && clearTimeout(timer))
</script>

<template>
  <button
    ref="btn"
    type="button"
    class="wf-btn wf-btn--sm"
    :class="{ 'wf-btn--icon': !label }"
    :disabled="disabled"
    :title="label ? undefined : title"
    :aria-label="label ? undefined : copied ? '已复制' : title"
    @click="copy"
  >
    <component :is="copied ? Check : Copy" :size="14" aria-hidden="true" />
    <span v-if="label">{{ copied ? '已复制' : label }}</span>
  </button>
</template>

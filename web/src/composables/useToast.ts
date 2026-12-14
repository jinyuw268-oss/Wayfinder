// 轻提示(契约文件:改动需同步 contracts.lock):操作结果的短消息,由 components/ToastHost.vue 统一显示。
import { shallowRef } from 'vue'
import type { Tone } from '@/styles/semantic'

export interface Toast {
  id: number
  tone: Tone
  message: string
  /** 毫秒;0 表示不自动消失。 */
  timeoutMs: number
}

const toasts = shallowRef<Toast[]>([])
let nextId = 1

export function dismissToast(id: number) {
  toasts.value = toasts.value.filter((t) => t.id !== id)
}

export function showToast(message: string, tone: Tone = 'info', timeoutMs = 4000): number {
  const id = nextId++
  toasts.value = [...toasts.value, { id, tone, message, timeoutMs }]
  if (timeoutMs > 0) setTimeout(() => dismissToast(id), timeoutMs)
  return id
}

export function useToasts() {
  return { toasts, show: showToast, dismiss: dismissToast }
}

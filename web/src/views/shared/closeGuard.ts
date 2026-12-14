// 编辑对话框的关闭确认(配合 WfDialog;对话框由父组件用 v-if 挂载,挂载期间一直打开):
// 有未保存的修改时,按 Esc、点遮罩、点右上角关闭或「取消」都先确认放弃;保存等操作进行中不关闭。
// 对话框卸载后焦点丢失时,焦点交还给打开对话框之前的元素(通常是打开它的按钮)。
// 用法:const { open, onCancel, onClose, request } = useCloseGuard({ dirty, busy: save.busy, close: () => emit('close') })
//   <WfDialog v-model:open="open" title="…" @cancel="onCancel" @close="onClose">(@cancel 与 @close 都要绑定)
//   「取消」按钮 :disabled="save.busy.value" @click="request()";保存成功后直接 emit('close')(或由父组件卸载),不经确认。
//   放弃修改的确认框由页面里的 <ConfirmDialog /> 显示;页面上没有它时按「继续编辑」处理,对话框保持打开。
import {
  computed,
  getCurrentScope,
  nextTick,
  onScopeDispose,
  toValue,
  type MaybeRefOrGetter,
  type WritableComputedRef,
} from 'vue'
import { useConfirm } from './useConfirm'

export interface CloseGuardOptions {
  /** 有未保存的修改:关闭前先确认放弃。 */
  dirty: MaybeRefOrGetter<boolean>
  /** 正在保存等:期间不关闭。 */
  busy?: MaybeRefOrGetter<boolean>
  /** 可以关闭时调用,通常是 emit('close'),由父组件卸载对话框。 */
  close: () => void
}

export interface CloseGuard {
  /** 给 WfDialog 的 v-model:open:挂载期间始终为 true;关闭请求(点遮罩、右上角关闭)交给 request()。 */
  open: WritableComputedRef<boolean>
  /** 给 WfDialog 的 @cancel(按 Esc):先拦下,交给 request()。 */
  onCancel: (ev: Event) => void
  /** 给 WfDialog 的 @close:浏览器不理会拦截、直接关掉了对话框(连按 Esc)而还不该关时,重新打开它。 */
  onClose: (ev: Event) => void
  /** 请求关闭(「取消」按钮等):忙碌时不关;有未保存的修改先确认放弃。返回最终是否关闭。 */
  request: () => Promise<boolean>
}

/** 在对话框组件的 setup 里调用。 */
export function useCloseGuard(opts: CloseGuardOptions): CloseGuard {
  const confirm = useConfirm()
  let closed = false
  let asking: Promise<boolean> | undefined

  // 对话框卸载时没有经过原生 close(),浏览器不会交还焦点;焦点丢失时交还给打开前的元素。
  const before = document.activeElement
  const opener = before instanceof HTMLElement && before !== document.body ? before : undefined
  if (getCurrentScope()) {
    onScopeDispose(() => {
      void nextTick(() => {
        const now = document.activeElement
        if (opener?.isConnected && (!now || now === document.body)) opener.focus()
      })
    })
  }

  function close(): boolean {
    closed = true
    opts.close()
    return true
  }

  function request(): Promise<boolean> {
    if (closed) return Promise.resolve(true)
    if (asking) return asking
    if (toValue(opts.busy)) return Promise.resolve(false)
    if (!toValue(opts.dirty)) return Promise.resolve(close())
    const p = confirm({
      title: '放弃修改',
      message: '有未保存的修改，关闭后这些修改不会保存。',
      confirmText: '放弃修改',
      cancelText: '继续编辑',
      danger: true,
    }).then((discard) => {
      asking = undefined
      return discard ? close() : false
    })
    asking = p
    return p
  }

  const open = computed({
    get: () => true,
    set: (v: boolean) => {
      if (!v) void request()
    },
  })

  function onCancel(ev: Event) {
    ev.preventDefault()
    void request()
  }

  // 连按 Esc 时浏览器可能不理会 preventDefault,直接关掉原生对话框。还不该关(忙碌、正在确认、选了继续编辑)就
  // 重新打开同一个 <dialog>:不重新挂载,表单里各组件的状态都还在。同步打开,它会排在随后弹出的确认框下面。
  function onClose(ev: Event) {
    const el = ev.currentTarget
    if (closed || !(el instanceof HTMLDialogElement) || el.open || !el.isConnected) return
    el.showModal()
  }

  return { open, onCancel, onClose, request }
}

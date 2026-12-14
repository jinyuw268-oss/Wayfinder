// 危险操作前的确认:useConfirm() 返回一个 confirm(),await 它得到用户是否确认(Promise<boolean>)。
// 需要在页面里放一个 <ConfirmDialog />(本层组件,通常每页一个)来承接显示;同时挂着多个时只由最后挂上的那个显示。
// 以下情况按取消处理(resolve(false)):发起确认的组件已卸载;页面上没有 <ConfirmDialog />;上一个确认正在执行 onConfirm。
// 用法:const confirm = useConfirm();if (await confirm({ title: '删除订阅', message: `确定删除“${name}”?`, danger: true, confirmText: '删除' })) { … }
import { computed, getCurrentScope, onScopeDispose, shallowRef, type ShallowRef } from 'vue'

export interface ConfirmOptions {
  title: string
  /** 正文说明;可留空只用标题。 */
  message?: string
  /** 确认按钮文字,缺省「确定」。 */
  confirmText?: string
  /** 取消按钮文字,缺省「取消」。 */
  cancelText?: string
  /** 危险样式(红色确认按钮),用于删除、清空、恢复默认、关闭全部等不可撤销操作。 */
  danger?: boolean
  /**
   * 点确认后要做的异步操作:执行期间确认按钮显示忙碌态,成功后关闭并 resolve(true);
   * 抛错时对话框保持打开(由调用方自行用 toast 说明原因),可再次确认或取消。不给则点确认立即 resolve(true)。
   */
  onConfirm?: () => void | Promise<void>
}

export interface ConfirmRequest extends ConfirmOptions {
  /** 每次 confirm() 递增;宿主据此为每个请求重新挂载对话框。 */
  id: number
  resolve: (ok: boolean) => void
}

/** 当前待确认的请求;确认框打开时有值。 */
const pending: ShallowRef<ConfirmRequest | undefined> = shallowRef()
/** 正在执行 onConfirm 的请求 id。 */
const busyId = shallowRef<number>()
/** 已挂载的 <ConfirmDialog />,按挂载先后排列;只有最后一个显示。 */
const hosts = shallowRef<readonly symbol[]>([])
let nextId = 1

/** 结束一个请求:仍是当前请求时清空;对已结束的请求再调用没有效果。 */
export function settleConfirm(req: ConfirmRequest, ok: boolean) {
  if (pending.value === req) pending.value = undefined
  if (busyId.value === req.id) busyId.value = undefined
  req.resolve(ok)
}

/** 供 ConfirmDialog 使用:登记为宿主,卸载时退出;最后一个宿主卸载时,未决的确认按取消处理。 */
export function useConfirmHost() {
  const token = Symbol('confirm-host')
  hosts.value = [...hosts.value, token]
  onScopeDispose(() => {
    hosts.value = hosts.value.filter((t) => t !== token)
    const req = pending.value
    if (hosts.value.length === 0 && req) settleConfirm(req, false)
  })
  return { pending, busyId, active: computed(() => hosts.value.at(-1) === token) }
}

export function useConfirm() {
  const mine = new Set<ConfirmRequest>()
  // 在组件里调用时,组件卸载(如确认框开着时离开页面)即取消它发起、还没结束的确认。
  if (getCurrentScope()) {
    onScopeDispose(() => {
      for (const req of [...mine]) settleConfirm(req, false)
    })
  }
  return (options: ConfirmOptions): Promise<boolean> =>
    new Promise<boolean>((resolve) => {
      const cur = pending.value
      if (hosts.value.length === 0 || (cur !== undefined && busyId.value === cur.id)) {
        resolve(false)
        return
      }
      const req: ConfirmRequest = {
        ...options,
        id: nextId++,
        resolve: (ok) => {
          mine.delete(req)
          resolve(ok)
        },
      }
      mine.add(req)
      if (cur) settleConfirm(cur, false)
      pending.value = req
    })
}

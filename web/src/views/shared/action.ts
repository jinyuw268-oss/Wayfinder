// 写操作的统一封装与结果文案:useAction / runAction 管忙碌态与成功 / 失败提示;describe* 把错误与下发结果讲成中文。
// 用法:const save = useAction((body: DNSSettings) => api.dnsPut(body), { success: '已保存 DNS 设置', failure: '保存失败' })
//       const r = await save.run(form);if (r.ok) draft.commit(r.value)
import { computed, reactive, shallowRef, type ComputedRef, type ShallowRef } from 'vue'
import {
  ApiError,
  type ApplyMode,
  type ApplyResult,
  type ConflictService,
  type KernelAction,
  type KernelOperation,
} from '@/api'
import { toApiError } from '@/composables/useResource'
import { showToast } from '@/composables/useToast'
import { errorCode, type Tone } from '@/styles/semantic'
import { errorReason } from './fieldErrors'
import { formatElapsed } from './format'

/** 一次操作结果的文案:标题 + 若干补充,text 是拼好的一句(用于 toast)。 */
export interface Outcome {
  tone: Tone
  title: string
  lines: string[]
  text: string
}

function outcome(tone: Tone, title: string, lines: string[]): Outcome {
  return { tone, title, lines, text: lines.length ? `${title}：${lines.join('，')}` : title }
}

interface ErrorLike {
  code: string
  message: string
  detail?: unknown
}

function asErrorLike(err: unknown): ErrorLike {
  if (typeof err === 'object' && err !== null && 'code' in err && 'message' in err) {
    const e = err as { code: unknown; message: unknown; detail?: unknown }
    if (typeof e.code === 'string' && typeof e.message === 'string') {
      return { code: e.code, message: e.message, detail: e.detail }
    }
  }
  const a = toApiError(err)
  return { code: a.code, message: a.message, detail: a.detail }
}

const isObject = (v: unknown): v is Record<string, unknown> => typeof v === 'object' && v !== null
const stripEnd = (s: string) => s.trim().replace(/[\u3002.!\uFF01;\uFF1B,\uFF0C]+$/, '')
const clip = (s: string, n: number) => (s.length > n ? `${s.slice(0, n)}…` : s)

function servicesOf(detail: unknown): ConflictService[] | undefined {
  if (!isObject(detail) || !Array.isArray(detail.services)) return undefined
  return detail.services.filter((s): s is ConflictService => isObject(s) && typeof s.name === 'string')
}

function retryOf(detail: unknown): number | undefined {
  if (!isObject(detail) || typeof detail.retryAfterSec !== 'number' || !Number.isFinite(detail.retryAfterSec)) {
    return undefined
  }
  return Math.max(0, Math.ceil(detail.retryAfterSec))
}

/** 409 conflicting_service 时需要先停用的服务;别的错误返回 undefined。 */
export function conflictServices(err: unknown): ConflictService[] | undefined {
  const e = asErrorLike(err)
  return e.code === 'conflicting_service' ? servicesOf(e.detail) : undefined
}

/** 429 too_many_requests 时还要等多少秒;别的错误返回 undefined。 */
export function retryAfterSec(err: unknown): number | undefined {
  const e = asErrorLike(err)
  return e.code === 'too_many_requests' ? retryOf(e.detail) : undefined
}

/** 一个冲突服务的状态说明:「名称(运行中,已设开机自启)」。 */
export function describeService(s: ConflictService): string {
  const state = [s.running ? '运行中' : '未运行', s.enabled ? '已设开机自启' : ''].filter(Boolean).join('，')
  return `${s.name}（${state}）`
}

/**
 * 把错误(ApiError、接口里的 ErrorInfo 或任意异常)讲成一句中文:以后端 message 为准,并补上结构化信息——
 * conflicting_service 列出需要先停用的服务,too_many_requests 说明几秒后可重试,
 * kernel_rejected 带内核状态码与原文摘要。其余错误码(含 not_implemented)只用 message,不把 detail 里的字段
 * (如接口 id)拼进说明。
 */
export function describeError(err: unknown): string {
  const e = asErrorLike(err)
  // 带字段的 bad_request:message 开头的 JSON 路径对用户没有意义,去掉;字段由页面标在对应位置(fieldErrors.ts)。
  // 路径被包在别的说明后面时照原样留着，它后面的冒号写成全角（errorReason）。
  const message = errorReason(e)
  const base = message || (errorCode[e.code as keyof typeof errorCode] ?? '操作失败')
  switch (e.code) {
    case 'conflicting_service': {
      const list = servicesOf(e.detail)
      return list?.length ? `${stripEnd(base)}。需要先停用：${list.map(describeService).join('、')}` : base
    }
    case 'too_many_requests': {
      const sec = retryOf(e.detail)
      return sec === undefined ? base : `${stripEnd(base)}。请 ${sec} 秒后再试。`
    }
    case 'kernel_rejected': {
      const d = e.detail
      if (!isObject(d) || typeof d.status !== 'number') return base
      const body = typeof d.body === 'string' ? d.body.trim() : ''
      return `${stripEnd(base)}（内核返回 HTTP ${d.status}${body ? `：${clip(body, 160)}` : ''}）`
    }
    default:
      return base
  }
}

/**
 * describeError 在后端 message 之外补上的信息,一条一行;没有可补的时为空数组。
 * 包括 conflicting_service 需要先停用的服务、too_many_requests 要等的秒数、kernel_rejected 的内核状态码与原文摘要。
 * 错误码与 HTTP 状态 ErrorState 已经显示,不在其中。
 */
export function describeErrorDetail(err: unknown): string[] {
  const e = asErrorLike(err)
  switch (e.code) {
    case 'conflicting_service': {
      const list = servicesOf(e.detail)
      return list?.length ? [`需要先停用：${list.map(describeService).join('、')}`] : []
    }
    case 'too_many_requests': {
      const sec = retryOf(e.detail)
      return sec === undefined ? [] : [`服务器要求 ${sec} 秒后再试`]
    }
    case 'kernel_rejected': {
      const d = e.detail
      if (!isObject(d) || typeof d.status !== 'number') return []
      const body = typeof d.body === 'string' ? d.body.trim() : ''
      return [`内核返回 HTTP ${d.status}${body ? `：${clip(body, 160)}` : ''}`]
    }
    default:
      return []
  }
}

/** 设置下发方式的名称。 */
export const applyModeLabel: Record<ApplyMode, string> = {
  none: '无需下发',
  hot_replace: '热替换出站',
  redeploy: '重新部署内核',
}

/** 讲清一次下发:方式(无需下发 / 热替换 / 重新部署)、成败、耗时与错误。 */
export function describeApply(r: ApplyResult): Outcome {
  const took = `用时 ${formatElapsed(r.durationMs)}`
  if (!r.ok) {
    const title = r.mode === 'none' ? '下发失败' : `${applyModeLabel[r.mode]}失败`
    return outcome('danger', title, [r.error ? describeError(r.error) : '没有给出原因', took])
  }
  if (r.mode === 'none') return outcome('info', '无需下发', ['内核未运行或配置没有变化'])
  if (r.mode === 'hot_replace') {
    const parts = [
      ['新增', r.created?.length ?? 0],
      ['替换', r.replaced?.length ?? 0],
      ['删除', r.removed?.length ?? 0],
    ] as const
    const changed = parts.filter(([, n]) => n > 0)
    const total = changed.reduce((sum, [, n]) => sum + n, 0)
    const lines = ['未重启内核']
    if (total > 0) lines.push(`变动出站 ${total} 个（${changed.map(([w, n]) => `${w} ${n}`).join('、')}）`)
    lines.push(took)
    return outcome('ok', '已热替换出站', lines)
  }
  return outcome('ok', '已重新部署内核', ['已按新配置重启内核', took])
}

/** 内核操作的名称。 */
export const kernelActionLabel: Record<KernelAction, string> = {
  start: '启动内核',
  stop: '停止内核',
  restart: '重启内核',
  deploy: '部署配置',
}

const kernelActionDone: Record<KernelAction, string> = {
  start: '内核已启动',
  stop: '内核已停止',
  restart: '内核已重启',
  deploy: '配置已部署',
}

/** 讲清一次内核操作:动作、成败、耗时、错误,以及是否已自动回退直连。 */
export function describeKernelOperation(op: KernelOperation): Outcome {
  const took = `用时 ${formatElapsed(op.durationMs)}`
  const fallback = op.fallbackToDirect ? ['已自动回退直连，流量暂时不经代理'] : []
  if (op.ok) return outcome(op.fallbackToDirect ? 'warn' : 'ok', kernelActionDone[op.action], [took, ...fallback])
  const reason = op.error ? describeError(op.error) : '没有给出原因'
  return outcome('danger', `${kernelActionLabel[op.action]}失败`, [reason, took, ...fallback])
}

/** 写操作的结果:ok 表示请求成功(KernelOperation / ApplyResult 自身的成败另看 value.ok)。 */
export type ActionResult<R> = { ok: true; value: R } | { ok: false; error: ApiError }

export interface ActionOptions<A extends unknown[], R> {
  /**
   * 成功提示:固定文案;或按返回值给出文案 / Outcome(带色调,如 describeKernelOperation);
   * false 或返回 undefined 不提示。缺省「操作已完成」。
   */
  success?: string | false | ((value: R, ...args: A) => string | Outcome | undefined)
  /** 失败提示的前缀,如「保存失败」,后接 describeError 的原因;false 不提示(页面自己在原地显示)。缺省「操作失败」。 */
  failure?: string | false
  /** 按参数区分并发:同一 key 同时只跑一次,不同 key 可并行(如每行一个删除按钮);缺省整个操作只跑一次。 */
  key?: (...args: A) => string
}

export interface Action<A extends unknown[], R> {
  /** 有操作在进行。 */
  busy: ComputedRef<boolean>
  /** 某个 key 的操作是否在进行;不给 key 时同 busy。 */
  isBusy: (key?: string) => boolean
  /** 最近一次失败的错误;下一次开始时清空。 */
  error: Readonly<ShallowRef<ApiError | undefined>>
  /** 执行;不会抛错。同一 key 正在进行时直接返回 { ok: false, error: aborted },不提示。 */
  run: (...args: A) => Promise<ActionResult<R>>
}

function report<A extends unknown[], R>(opts: ActionOptions<A, R>, result: ActionResult<R>, args: A) {
  if (result.ok) {
    if (opts.success === false) return
    const s = typeof opts.success === 'function' ? opts.success(result.value, ...args) : (opts.success ?? '操作已完成')
    if (!s) return
    if (typeof s === 'string') showToast(s, 'ok')
    else showToast(s.text, s.tone, s.tone === 'danger' || s.tone === 'warn' ? 8000 : 4000)
    return
  }
  if (opts.failure === false || result.error.code === 'aborted') return
  showToast(`${opts.failure ?? '操作失败'}：${describeError(result.error)}`, 'danger', 8000)
}

async function execute<A extends unknown[], R>(
  fn: (...args: A) => Promise<R>,
  args: A,
  opts: ActionOptions<A, R>,
): Promise<ActionResult<R>> {
  let result: ActionResult<R>
  try {
    result = { ok: true, value: await fn(...args) }
  } catch (err) {
    result = { ok: false, error: toApiError(err) }
  }
  report(opts, result, args)
  return result
}

/** 带忙碌态的写操作。在组件 setup 里调用;按钮用 :disabled="x.busy.value"(或 x.isBusy(id))防止重复提交。 */
export function useAction<A extends unknown[], R>(
  fn: (...args: A) => Promise<R>,
  opts: ActionOptions<A, R> = {},
): Action<A, R> {
  const running = reactive(new Set<string>())
  const error = shallowRef<ApiError>()
  const busy = computed(() => running.size > 0)

  async function run(...args: A): Promise<ActionResult<R>> {
    const key = opts.key ? opts.key(...args) : ''
    if (running.has(key)) return { ok: false, error: new ApiError(0, 'aborted', '上一次操作还没有完成') }
    running.add(key)
    error.value = undefined
    try {
      const result = await execute(fn, args, opts)
      if (!result.ok) error.value = result.error
      return result
    } finally {
      running.delete(key)
    }
  }

  return { busy, isBusy: (key) => (key === undefined ? running.size > 0 : running.has(key)), error, run }
}

/** 不需要忙碌态的一次性写操作,提示规则同 useAction。 */
export function runAction<R>(fn: () => Promise<R>, opts: ActionOptions<[], R> = {}): Promise<ActionResult<R>> {
  return execute(fn, [], opts)
}

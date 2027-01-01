// 面板接口的底层客户端(契约文件:改动需同步 contracts.lock)。
// 生成的 endpoints.ts 只经这里的 request / openStream 发请求;视图不直接用 fetch / WebSocket。
//
// 约定:
//   - 所有请求带 X-Wayfinder-Client: web 与同源 Cookie(会话 Cookie 由后端签发,前端不读写);
//   - 失败一律抛 ApiError(带后端错误码与原因),绝不返回替代数据;
//   - 401 时触发 onSessionExpired 回调(路由据此回登录页);
//   - 实时流自动重连(1 秒起指数退避,封顶 30 秒),未登录(4401)时停止重连并触发 onSessionExpired;
//     其他断开一律以 network 错误告知(断开前数据源报过错且还没恢复时,把那条原因附在后面)。
import type { ErrorCode } from './generated/types'
import { onSessionChanged, reportExpired, sessionGeneration, sessionRequest } from './panelSession'
export { onSessionExpired } from './panelSession'

export const API_BASE = '/api/wayfinder/v1'
const CLIENT_HEADER = 'X-Wayfinder-Client'
const CLIENT_VALUE = 'web'

/** 前端自己产生的错误码(请求没有拿到后端的统一错误时)。 */
export type ClientErrorCode = 'network' | 'timeout' | 'aborted' | 'invalid_response'

// 浏览器一次性定时器的上限。超大的秒数不能溢出为立即重试。
export const MAX_RETRY_AFTER_MS = 2_147_483_647

function httpDate(value: string | null): number | undefined {
  if (!value || value.length !== 29) return undefined
  const at = Date.parse(value)
  return Number.isFinite(at) && new Date(at).toUTCString() === value ? at : undefined
}

function retryAfter(headers: Headers): number | undefined {
  const value = headers.get('Retry-After')?.trim()
  if (!value) return undefined
  if (/^\d+$/.test(value)) return Math.min(MAX_RETRY_AFTER_MS, Number(value) * 1000)
  const until = httpDate(value)
  if (until === undefined) return undefined
  const from = httpDate(headers.get('Date')) ?? Date.now()
  return Math.min(MAX_RETRY_AFTER_MS, Math.max(0, until - from))
}

export class ApiError extends Error {
  readonly status: number
  readonly code: ErrorCode | ClientErrorCode
  readonly detail?: unknown
  /** 服务要求的等待时间，仅提供给调用方，不在此处重试。 */
  readonly retryAfterMs?: number

  constructor(
    status: number,
    code: ErrorCode | ClientErrorCode,
    message: string,
    detail?: unknown,
    retryAfterMs?: number,
  ) {
    super(message)
    this.name = 'ApiError'
    this.status = status
    this.code = code
    this.detail = detail
    this.retryAfterMs = retryAfterMs
  }
}

export interface RequestOptions {
  body?: unknown
  query?: Record<string, string | number | boolean | undefined>
  /** Single-use scope review, sent only to the protected start endpoint. */
  review?: string
  signal?: AbortSignal
  /** 超时毫秒;缺省读 15 秒、写 60 秒。 */
  timeoutMs?: number
  redirect?: 'error'
  expectedStatuses?: readonly number[]
}

export function validStrictReview(value: unknown): value is string {
  return typeof value === 'string' && /^[a-f0-9]{64}$/.test(value)
}

function buildQuery(query?: RequestOptions['query']): string {
  if (!query) return ''
  const p = new URLSearchParams()
  for (const [k, v] of Object.entries(query)) {
    if (v !== undefined && v !== '') p.set(k, String(v))
  }
  const s = p.toString()
  return s ? `?${s}` : ''
}

function isErrorBody(v: unknown): v is { error: { code: ErrorCode; message: string; detail?: unknown } } {
  if (typeof v !== 'object' || v === null || !('error' in v)) return false
  const e = (v as { error: unknown }).error
  return typeof e === 'object' && e !== null && 'code' in e && 'message' in e
}

export function request<T>(method: string, path: string, opts: RequestOptions = {}): Promise<T> {
  const send = () => sendRequest<T>(method, path, opts)
  if (method === 'GET' && path === '/auth/state') return sessionRequest(undefined, send)
  if (method === 'POST' && path === '/auth/logout') return sessionRequest('logout', send)
  if (
    (method === 'POST' && (path === '/auth/login' || path === '/auth/setup')) ||
    (method === 'PUT' && path === '/auth/password')
  )
    return sessionRequest('replace', send)
  return send()
}

async function sendRequest<T>(method: string, path: string, opts: RequestOptions): Promise<T> {
  const started = sessionGeneration()
  const timeoutMs = opts.timeoutMs ?? (method === 'GET' ? 15_000 : 60_000)
  const timeout = AbortSignal.timeout(timeoutMs)
  const signal = opts.signal ? AbortSignal.any([opts.signal, timeout]) : timeout
  const headers: Record<string, string> = { Accept: 'application/json', [CLIENT_HEADER]: CLIENT_VALUE }
  const startCheck = method === 'POST' && /^\/strict-devices\/[a-f0-9]{16}\/checks$/.test(path)
  if (startCheck || opts.review !== undefined) {
    if (
      !startCheck ||
      !validStrictReview(opts.review) ||
      opts.body !== undefined ||
      opts.query !== undefined ||
      opts.redirect !== 'error'
    )
      throw new ApiError(0, 'invalid_response', '请重新核对本轮检测范围。')
    headers['X-Wayfinder-Review'] = opts.review
  }
  let body: string | undefined
  if (opts.body !== undefined) {
    headers['Content-Type'] = 'application/json'
    body = JSON.stringify(opts.body)
  }
  function transportError() {
    if (opts.signal?.aborted) return new ApiError(0, 'aborted', '请求已取消')
    if (timeout.aborted) return new ApiError(0, 'timeout', `请求超时（${Math.round(timeoutMs / 1000)} 秒）`)
    return new ApiError(0, 'network', '无法连接面板服务')
  }
  let res: Response
  try {
    res = await fetch(API_BASE + path + buildQuery(opts.query), {
      method,
      headers,
      body,
      signal,
      credentials: 'same-origin',
      cache: 'no-store',
      ...(opts.redirect ? { redirect: opts.redirect } : {}),
    })
  } catch {
    throw transportError()
  }
  if (res.status === 401) reportExpired(started)
  if (opts.expectedStatuses && res.ok && !opts.expectedStatuses.includes(res.status))
    throw new ApiError(res.status, 'invalid_response', '请求成功状态不符合预期。')
  if (res.status === 204) return undefined as T
  let data: unknown
  const wait = res.ok ? undefined : retryAfter(res.headers)
  let text: string
  try {
    text = await res.text()
  } catch {
    // 收到响应头后，连接仍可能中断。已明确的错误状态和限流要求继续生效。
    if (res.ok || opts.signal?.aborted) throw transportError()
    throw new ApiError(res.status, 'invalid_response', `请求失败（HTTP ${res.status}）`, undefined, wait)
  }
  if (method === 'GET' && res.ok && started !== sessionGeneration())
    throw new ApiError(0, 'aborted', '登录已更新，请重新读取')
  try {
    data = text ? JSON.parse(text) : undefined
  } catch {
    throw new ApiError(res.status, 'invalid_response', `响应不是合法 JSON（HTTP ${res.status}）`, undefined, wait)
  }
  if (res.ok) return data as T
  if (isErrorBody(data)) throw new ApiError(res.status, data.error.code, data.error.message, data.error.detail, wait)
  throw new ApiError(res.status, 'invalid_response', `请求失败（HTTP ${res.status}）`, undefined, wait)
}

export interface StreamHandlers<T> {
  onData: (data: T) => void
  /**
   * 数据源报错(错误码为后端给的,连接保持)或连接断开(错误码 network,随后自动重连);UI 应显示原因。
   * 未登录(4401)断开时不调用它,改为触发 onSessionExpired 并停止重连。
   */
  onError?: (err: ApiError) => void
  onOpen?: () => void
}

export interface StreamHandle {
  close: () => void
}

interface StreamMessage {
  type: 'data' | 'error'
  data?: unknown
  error?: { code: ErrorCode; message: string; detail?: unknown }
}

/** 打开实时流并自动重连;返回的 close() 停止重连并断开。 */
export function openStream<T>(
  path: string,
  handlers: StreamHandlers<T>,
  query?: RequestOptions['query'],
): StreamHandle {
  let ws: WebSocket | undefined
  let closed = false
  let attempt = 0
  let timer: ReturnType<typeof setTimeout> | undefined
  let lastError: ApiError | undefined

  const url = () => {
    const proto = location.protocol === 'https:' ? 'wss:' : 'ws:'
    return `${proto}//${location.host}${API_BASE}${path}${buildQuery(query)}`
  }

  const schedule = () => {
    if (closed) return
    const delay = Math.min(30_000, 1000 * 2 ** Math.min(attempt, 5))
    attempt++
    timer = setTimeout(connect, delay)
  }

  function connect() {
    if (closed) return
    const started = sessionGeneration()
    lastError = undefined
    let sock: WebSocket
    try {
      sock = new WebSocket(url())
    } catch {
      // 浏览器可能已阻止建连。重订失败不能改变改密请求已成功的结果。
      handlers.onError?.(new ApiError(0, 'network', '实时连接不可用，正在重连'))
      schedule()
      return
    }
    ws = sock
    sock.onopen = () => {
      if (closed || ws !== sock) return
      attempt = 0
      handlers.onOpen?.()
    }
    sock.onmessage = (ev) => {
      if (closed || ws !== sock) return
      let msg: StreamMessage
      try {
        msg = JSON.parse(String(ev.data)) as StreamMessage
      } catch {
        handlers.onError?.(new ApiError(0, 'invalid_response', '实时数据格式不合法'))
        return
      }
      if (msg.type === 'data') {
        // 数据源已恢复:之后断开时不再附上旧的原因。
        lastError = undefined
        handlers.onData(msg.data as T)
      } else if (msg.error) {
        lastError = new ApiError(0, msg.error.code, msg.error.message, msg.error.detail)
        handlers.onError?.(lastError)
      }
    }
    sock.onclose = (ev) => {
      if (closed || ws !== sock) return
      ws = undefined
      if (ev.code === 4401) {
        reportExpired(started)
        return
      }
      // 断开一律报 network,使用方据此显示「重连中」;断开前数据源报过错且还没恢复时,把原因附在后面,不丢。
      const before = lastError ? `；断开前数据源报错：${lastError.message}` : ''
      handlers.onError?.(new ApiError(0, 'network', `实时连接已断开（${ev.code}），正在重连${before}`))
      schedule()
    }
  }

  function disconnect() {
    if (timer !== undefined) clearTimeout(timer)
    const previous = ws
    ws = undefined
    previous?.close(1000)
  }
  function close() {
    closed = true
    unsubscribe()
    disconnect()
  }

  connect()
  const unsubscribe = onSessionChanged((change) => {
    if (change === 'logout') return close()
    disconnect()
    attempt = 0
    connect()
  })
  return { close }
}

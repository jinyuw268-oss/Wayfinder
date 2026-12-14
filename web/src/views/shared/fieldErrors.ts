// 保存失败时后端指出的出错字段。bad_request 能指出字段时 detail 为 FieldDetail(请求体里的 JSON 路径,
// 如 "entries[2].match.domains[0]"),message 写成「<路径>:<原因>」。这里把它换成「哪个字段、什么原因」,
// 各设置页按路径把原因标到对应字段下方(加 aria-invalid);提示里的原因去掉路径前缀(describeError 已处理)。
// 后端 routing(目标分流、终端策略、链式代理)、dns、tproxy 与 diagnose 的 bad_request 都是这个形状。
import { shallowRef, type ShallowRef } from 'vue'

export interface FieldError {
  /** 出错字段的 JSON 路径。 */
  path: string
  /** 原因(去掉了开头的路径)。 */
  message: string
}

const isObject = (v: unknown): v is Record<string, unknown> => typeof v === 'object' && v !== null

/** 去掉 message 开头的「<路径>:」(半角或全角冒号);没有这个前缀时原样返回。 */
export function stripFieldPrefix(message: string, path: string): string {
  const m = message.trim()
  for (const sep of [':', '\uFF1A']) {
    if (m.startsWith(path + sep)) return m.slice(path.length + sep.length).trim() || m
  }
  return m
}

/** 带字段的 bad_request(ApiError 或接口里的 ErrorInfo):字段路径与去掉路径前缀的原因;其他错误为 undefined。 */
export function fieldErrorOf(err: unknown): FieldError | undefined {
  if (!isObject(err) || err.code !== 'bad_request' || typeof err.message !== 'string') return undefined
  const d = err.detail
  const path = isObject(d) && typeof d.field === 'string' ? d.field.trim() : ''
  return path ? { path, message: stripFieldPrefix(err.message, path) } : undefined
}

/**
 * 报错给人看的原因：带字段的 bad_request 去掉开头的「<路径>:」（见 fieldErrorOf）；路径被包在别的说明后面时
 * （如「生成内核配置失败：配置分段 tproxy 出错：tun.mtu:须在…」）路径是代码，照原样留着，它后面的冒号写成全角。
 * 不带字段的报错原样（去掉首尾空白）。describeError 与读取失败的错误块都用它，同一个报错在哪里显示都是同一句。
 */
export function errorReason(err: unknown): string {
  const f = fieldErrorOf(err)
  if (f) return widenPathColon(f.message, f.path)
  return isObject(err) && typeof err.message === 'string' ? err.message.trim() : ''
}

/** message 里紧跟在整段路径后面的半角冒号换成全角；路径前面紧挨着路径字符（字母、数字、_、.、[、]）时是别的路径，不算。 */
function widenPathColon(message: string, path: string): string {
  const key = `${path}:`
  for (let i = message.indexOf(key); i >= 0; i = message.indexOf(key, i + 1)) {
    if (i > 0 && /[\w.[\]]/.test(message.charAt(i - 1))) continue
    const at = i + path.length
    return `${message.slice(0, at)}\uFF1A${message.slice(at + 1)}`
  }
  return message
}

/** path 是否就是 prefix,或在 prefix 之下(prefix 后面接「.」或「[」)。 */
export function pathWithin(path: string, prefix: string): boolean {
  if (path === prefix) return true
  if (!path.startsWith(prefix)) return false
  const next = path.charAt(prefix.length)
  return next === '.' || next === '['
}

export interface FieldErrors {
  /** 最近一次保存失败时后端指出的字段与原因;没有、或已清掉时为空。 */
  current: Readonly<ShallowRef<FieldError | undefined>>
  /** 记下一次保存失败:是带字段的 bad_request 就记下并返回 true,否则清空并返回 false。 */
  take: (err: unknown) => boolean
  /** 出错字段就是 path 或在 path 之下(列表的某一项、对象的某个字段)时给出原因。 */
  at: (path: string) => string | undefined
  /** 出错字段恰好是 path 时给出原因(如列表本身的「至少要有一个」,不含它的各项)。 */
  exact: (path: string) => string | undefined
  /** 清掉记下的错误(表单改了、或保存成功后)。 */
  clear: () => void
}

/**
 * 记住保存失败时后端指出的字段。用法:
 *   const fields = useFieldErrors()
 *   watch(form, () => fields.clear(), { deep: true })   // 改了就不再标旧的错误
 *   const r = await save.run(body); if (!r.ok) fields.take(r.error)
 *   模板里 :error="localError ?? fields.at('fakeip.inet4Range')"
 */
export function useFieldErrors(): FieldErrors {
  const current = shallowRef<FieldError>()
  return {
    current,
    take(err) {
      current.value = fieldErrorOf(err)
      return current.value !== undefined
    },
    at(path) {
      const c = current.value
      return c && pathWithin(c.path, path) ? c.message : undefined
    },
    exact(path) {
      const c = current.value
      return c && c.path === path ? c.message : undefined
    },
    clear() {
      current.value = undefined
    },
  }
}

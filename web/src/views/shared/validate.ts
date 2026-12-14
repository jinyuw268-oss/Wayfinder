// 表单的基本校验:每个函数收一个值(validateCidrOf 另收地址族),合法返回 undefined,不合法返回写在字段下方的中文原因。
// 可直接交给 LinesInput 的 validate,或在保存前逐项检查;后端仍会做最终校验,失败时显示后端 message。
// 另有 isLoopbackHost:判断主机是不是本机回环地址,返回布尔值。
export type Validator = (value: string) => string | undefined

const DIGITS = /^\d+$/

function toPort(s: string): number | undefined {
  if (!DIGITS.test(s) || (s.length > 1 && s.startsWith('0'))) return undefined
  const n = Number(s)
  return n >= 1 && n <= 65535 ? n : undefined
}

/** 端口:1–65535 的整数。 */
export function validatePort(v: string | number): string | undefined {
  const s = String(v).trim()
  if (s === '') return '请填写端口。'
  return toPort(s) === undefined ? '端口应为 1–65535 的整数。' : undefined
}

/** 单个端口或端口段:443、8000-8100(起点不大于终点)。 */
export function validatePortRange(v: string): string | undefined {
  const s = v.trim()
  if (s === '') return '请填写端口。'
  const parts = s.split('-').map((p) => p.trim())
  if (parts.length === 1) return validatePort(s)
  if (parts.length !== 2) return '端口段写成「起点-终点」。例如 8000-8100。'
  const a = toPort(parts[0] ?? '')
  const b = toPort(parts[1] ?? '')
  if (a === undefined || b === undefined) return '端口应为 1–65535 的整数。'
  return a > b ? '端口段的起点不能大于终点' : undefined
}

/** 逗号分隔的端口与端口段:80,443,8000-8100。 */
export function validatePortList(v: string): string | undefined {
  const s = v.trim()
  if (s === '') return '请填写端口。'
  for (const item of s.split(/[,\uFF0C]/)) {
    const t = item.trim()
    if (t === '') return '逗号之间缺少端口。'
    const err = validatePortRange(t)
    if (err) return `「${t}」：${err}`
  }
  return undefined
}

function isIPv4(s: string): boolean {
  const parts = s.split('.')
  if (parts.length !== 4) return false
  return parts.every((p) => DIGITS.test(p) && (p.length === 1 || !p.startsWith('0')) && Number(p) <= 255)
}

function isIPv6(s: string): boolean {
  if (!s.includes(':') || !/^[0-9a-fA-F:.]+$/.test(s)) return false
  try {
    new URL(`http://[${s}]/`)
    return true
  } catch {
    return false
  }
}

/** IPv4 或 IPv6 地址。 */
export function validateIp(v: string): string | undefined {
  const s = v.trim()
  if (s === '') return '请填写 IP 地址。'
  return isIPv4(s) || isIPv6(s) ? undefined : '不是有效的 IPv4 或 IPv6 地址'
}

/** 网段:IPv4 前缀 0–32,IPv6 前缀 0–128,如 192.0.2.0/24、fd00::/8。 */
export function validateCidr(v: string): string | undefined {
  const s = v.trim()
  if (s === '') return '请填写网段。'
  const slash = s.indexOf('/')
  if (slash < 0) return '网段需要带前缀长度，例如 192.0.2.0/24。'
  const addr = s.slice(0, slash)
  const prefix = s.slice(slash + 1)
  const v4 = isIPv4(addr)
  if (!v4 && !isIPv6(addr)) return '「/」前面不是有效的 IP 地址。'
  const max = v4 ? 32 : 128
  if (!DIGITS.test(prefix) || (prefix.length > 1 && prefix.startsWith('0')) || Number(prefix) > max) {
    return `前缀长度应为 0–${max} 的整数。`
  }
  return undefined
}

/** IP 地址或网段。 */
export function validateIpOrCidr(v: string): string | undefined {
  const s = v.trim()
  if (s === '') return '请填写 IP 地址或网段。'
  return s.includes('/') ? validateCidr(s) : validateIp(s)
}

/** MAC 地址:六组两位十六进制数,用 : 或 - 分隔。 */
export function validateMac(v: string): string | undefined {
  const s = v.trim()
  if (s === '') return '请填写 MAC 地址。'
  return /^[0-9a-fA-F]{2}([:-])(?:[0-9a-fA-F]{2}\1){4}[0-9a-fA-F]{2}$/.test(s)
    ? undefined
    : 'MAC 为六组十六进制。例如 aa:bb:cc:dd:ee:ff。'
}

/** 域名(可含中文);不带协议、路径与端口,不以「.」开头。需要接受前导点的字段先去掉它再校验。 */
export function validateDomain(v: string): string | undefined {
  const s = v.trim()
  if (s === '') return '请填写域名。'
  if (/[\s/:?#@]/.test(s)) return '只填域名，不要带协议、路径、端口或空格。'
  if (s.length > 253) return '域名太长（最多 253 个字符）。'
  const labels = s.replace(/\.$/, '').split('.')
  if (labels.some((l) => l === '')) return '域名里有连续的点或以点开头。'
  if (labels.some((l) => l.length > 63)) return '域名的每一段最多 63 个字符。'
  if (labels.some((l) => l.startsWith('-') || l.endsWith('-'))) return '域名的每一段不能以「-」开头或结尾。'
  return undefined
}

// 正则里要看的记号:转义序列(反斜杠加一个字符,整体跳过)、前后断言、行内标志 (?i) / (?i:、(?P<。
const RE2_TOKEN = /\\[\s\S]|\(\?<?[=!]|\(\?(?:[imsU]+(?:-[imsU]+)?|-[imsU]+)[:)]|\(\?P</g

/** RE2 不支持的写法(前后断言、反向引用)的原因;反斜杠转义的字符按普通字符看。 */
function unsupportedRe2(s: string): string | undefined {
  const tokens = s.match(RE2_TOKEN) ?? []
  const look = tokens.find((t) => /^\(\?<?[=!]$/.test(t))
  if (look) return `RE2 语法不支持 ${look} 这种断言。`
  if (tokens.some((t) => /^\\[1-9]$/.test(t))) return '不支持反向引用。'
  return undefined
}

/**
 * RE2 写法换成浏览器能执行的写法:开头的 (?i) / (?m) / (?s) 换成正则标志;其余位置的行内标志 JavaScript 不认,
 * 去掉((?i:…) 换成 (?:…));(?P<名字>…) 换成 (?<名字>…)。
 */
function re2ToJs(s: string): { source: string; flags: string } {
  const lead = /^\(\?([imsU]+)\)/.exec(s)
  const flags = lead ? ['i', 'm', 's'].filter((f) => lead[1]?.includes(f)).join('') : ''
  const source = (lead ? s.slice(lead[0].length) : s).replace(RE2_TOKEN, (t) => {
    if (t === '(?P<') return '(?<'
    if (t.startsWith('(?') && t.endsWith(':')) return '(?:'
    if (t.startsWith('(?') && t.endsWith(')')) return ''
    return t
  })
  return { source, flags }
}

/**
 * 正则表达式(内核与面板按 RE2 语法执行)。浏览器按 JavaScript 语法试编译(换法见 re2ToJs),
 * 并指出 RE2 不支持的写法。反斜杠转义的字符按普通字符看:\(?= 不算断言,\\1 不算反向引用。最终以后端校验为准。
 */
export function validateRegex(v: string): string | undefined {
  const s = v.trim()
  if (s === '') return undefined
  const bad = unsupportedRe2(s)
  if (bad) return bad
  const { source, flags } = re2ToJs(s)
  try {
    new RegExp(source, flags)
    return undefined
  } catch (e) {
    return `正则写法有误：${e instanceof Error ? e.message : String(e)}`
  }
}

/**
 * 按 RE2 写法得到浏览器里的正则,只用于在浏览器里预览匹配结果(实际匹配以后端为准):换法与 validateRegex 相同,
 * 不在开头的行内标志在预览里没有效果。空串、写法有误或用了 RE2 不支持的写法时返回 undefined。
 */
export function toBrowserRegex(v: string): RegExp | undefined {
  const s = v.trim()
  if (s === '' || unsupportedRe2(s)) return undefined
  const { source, flags } = re2ToJs(s)
  try {
    return new RegExp(source, flags)
  } catch {
    return undefined
  }
}

/** http:// 或 https:// 开头的完整地址。 */
export function validateHttpUrl(v: string): string | undefined {
  const s = v.trim()
  if (s === '') return '请填写地址。'
  let u: URL
  try {
    u = new URL(s)
  } catch {
    return '要用 http 或 https。'
  }
  if (u.protocol !== 'http:' && u.protocol !== 'https:') return '要用 http 或 https。'
  return u.hostname ? undefined : '地址缺少主机名'
}

/**
 * 指定地址族的网段:family 为 4 只收 IPv4 网段,为 6 只收 IPv6 网段;地址部分可以不是网络号(如网卡地址)。
 * 有两个参数,不能直接当 Validator 用;给 LinesInput 时写成 (v) => validateCidrOf(v, 4)。
 */
export function validateCidrOf(v: string, family: 4 | 6): string | undefined {
  const err = validateCidr(v)
  if (err) return err
  const v6 = v.includes(':')
  if (family === 4 && v6) return '这里要填 IPv4 网段。'
  if (family === 6 && !v6) return '这里要填 IPv6 网段。'
  return undefined
}

/** 把「地址:端口」拆成两段(忽略首尾空白);IPv6 地址写在方括号里,如 [::1]:9090。拆不开时返回 undefined。 */
export function splitHostPort(value: string): { host: string; port: string } | undefined {
  const s = value.trim()
  if (s.startsWith('[')) {
    const end = s.indexOf(']')
    if (end < 0 || s.charAt(end + 1) !== ':') return undefined
    return { host: s.slice(1, end), port: s.slice(end + 2) }
  }
  const i = s.indexOf(':')
  if (i <= 0 || s.indexOf(':', i + 1) >= 0) return undefined
  return { host: s.slice(0, i), port: s.slice(i + 1) }
}

/**
 * 主机是不是本机回环地址:localhost、127.0.0.0/8 的 IPv4 地址、::1(可带方括号,0:0:0:0:0:0:0:1 等写法也算)。
 * 不分大小写,忽略首尾空白。用法:isLoopbackHost(location.hostname) 判断是不是经本机地址打开的面板。
 */
export function isLoopbackHost(host: string): boolean {
  const s = host.trim().toLowerCase()
  if (s === 'localhost') return true
  if (isIPv4(s)) return s.split('.')[0] === '127'
  const v6 = s.startsWith('[') && s.endsWith(']') ? s.slice(1, -1) : s
  return isIPv6(v6) && new URL(`http://[${v6}]/`).hostname === '[::1]'
}

/** 只对本机开放的监听地址:回环地址(127.0.0.0/8 或 ::1)加端口,IPv6 地址加方括号,如 127.0.0.1:9090、[::1]:9090。 */
export function validateLoopbackListen(v: string): string | undefined {
  const s = v.trim()
  if (s === '') return '请填写监听地址。'
  const hp = splitHostPort(s)
  if (!hp) return '写成「地址:端口」。IPv6 要加方括号。'
  if (validateIp(hp.host)) return '地址部分不是有效的 IP 地址。'
  if (!isLoopbackHost(hp.host)) return '只能监听本机地址。不要对局域网开放。'
  return validatePort(hp.port)
}

/**
 * HTTP 状态码列表:单个状态码或状态码段(起点-终点),多段用「/」分隔,如 204、200-299/301。
 * 留空返回 undefined(视为通过,留空的含义由使用方说明)。
 */
export function validateStatusList(v: string): string | undefined {
  const s = v.trim()
  if (s === '') return undefined
  for (const part of s.split('/')) {
    const t = part.trim()
    const m = /^(\d{3})(?:-(\d{3}))?$/.exec(t)
    if (!m) return `「${t || '空白'}」不是状态码或状态码段。`
    const from = Number(m[1])
    const to = m[2] === undefined ? from : Number(m[2])
    if (from < 100 || to > 599) return '状态码应在 100–599 之间。'
    if (from > to) return `「${t}」的起点不能大于终点。`
  }
  return undefined
}

/** 访问密码的长度下限与上限,按字符计(一个汉字或表情算一个字符),与后端一致。 */
export const PASSWORD_MIN_CHARS = 8
export const PASSWORD_MAX_CHARS = 128

/**
 * 访问密码的规则,与后端一致:8–128 个字符(按字符计,不按编码单元),不能全是空白;不要求字符种类。
 * 留空也按长度不够报,「请填写」一类的提示由页面自己给。
 */
export function validatePasswordRule(v: string): string | undefined {
  const n = Array.from(v).length
  if (n < PASSWORD_MIN_CHARS || n > PASSWORD_MAX_CHARS) {
    return `密码要 ${PASSWORD_MIN_CHARS}–${PASSWORD_MAX_CHARS} 个字符。`
  }
  return v.trim() === '' ? '密码不能全是空白。' : undefined
}

/** 主机名(如终端上报的 DHCP 主机名,可用 * 通配):只检查非空、不含空白。 */
export function validateHostname(v: string): string | undefined {
  const s = v.trim()
  if (s === '') return '请填写主机名。'
  return /\s/.test(s) ? '主机名里不能有空格。' : undefined
}

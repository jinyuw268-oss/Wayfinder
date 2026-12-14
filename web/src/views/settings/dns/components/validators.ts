// DNS 设置页的字段校验:DNS 服务器地址的基本写法,以及按列表区分的限制;DNS 改写的域名与地址(都与后端保存
// DNS 设置时的检查一致)。合法返回 undefined,否则返回写在字段下方的原因。
import type { DNSRewrite } from '@/api'
import { validateDomain, validateIp, validatePort } from '@/views/shared'

/** 三个服务器列表:直连 DNS、代理 DNS、节点专用 DNS。 */
export type DnsListKind = 'direct' | 'proxy' | 'node'

/** 每个列表最多几个服务器。 */
export const MAX_SERVERS = 8

const SCHEMES = ['udp', 'tcp', 'tls', 'https', 'quic', 'h3', 'dhcp'] as const
/** 不带路径的写法。 */
const NO_PATH = new Set(['udp', 'tcp', 'tls', 'quic'])

function validateHost(host: string): string | undefined {
  if (host === '') return '缺少服务器地址。'
  if (host.includes(':') || /^[\d.]+$/.test(host)) return validateIp(host) ? '服务器地址不是有效的 IP 地址' : undefined
  return validateDomain(host) ? '服务器地址不是有效的域名或 IP 地址' : undefined
}

/** 「主机」「主机:端口」「[IPv6]:端口」或不带端口的 IPv6 地址;合法时返回主机部分。 */
function splitHost(s: string): { host: string; error?: string } {
  if (s.startsWith('[')) {
    const end = s.indexOf(']')
    if (end < 0) return { host: '', error: 'IPv6 地址的方括号没有闭合' }
    const host = s.slice(1, end)
    const rest = s.slice(end + 1)
    if (rest !== '' && !rest.startsWith(':')) return { host, error: '方括号后面只能接「:端口」' }
    return { host, error: validateHost(host) ?? (rest === '' ? undefined : validatePort(rest.slice(1))) }
  }
  const colons = s.split(':').length - 1
  if (colons === 1) {
    const [host = '', port = ''] = s.split(':')
    return { host, error: validateHost(host) ?? validatePort(port) }
  }
  return { host: s, error: validateHost(s) }
}

/** 本机或局域网地址:回环、私有网段、链路本地(IPv4 与 IPv6)。 */
function isLocalAddress(ip: string): boolean {
  if (!ip.includes(':')) {
    const [a = 0, b = 0] = ip.split('.').map(Number)
    return (
      a === 127 || a === 10 || (a === 172 && b >= 16 && b <= 31) || (a === 192 && b === 168) || (a === 169 && b === 254)
    )
  }
  if (new URL(`http://[${ip}]/`).hostname === '[::1]') return true
  const first = ip.startsWith('::') ? 0 : parseInt(ip.split(':')[0] ?? '', 16)
  return (first & 0xfe00) === 0xfc00 || (first & 0xffc0) === 0xfe80
}

/**
 * DNS 服务器地址的基本写法:223.5.5.5(UDP)、tcp://、tls://、https://…/dns-query、quic://、h3://…/dns-query、
 * dhcp://auto(或网卡名)、local。dhcp:// 与 local 只能用于直连 DNS;代理 DNS 经出口在远端查询,不能用本机或局域网地址。
 * 只查格式,服务器能否连通以保存后的实际查询为准。
 */
export function validateDnsAddress(value: string, list: DnsListKind): string | undefined {
  const s = value.trim()
  if (s === '') return '请填写地址。'
  if (s === 'local') return list === 'direct' ? undefined : 'local 只能用于直连 DNS。'
  if (/\s/.test(s)) return '地址里不能有空格。'
  const m = /^([A-Za-z][A-Za-z0-9+.-]*):\/\/(.*)$/.exec(s)
  let hostPort = s
  if (m) {
    const scheme = (m[1] ?? '').toLowerCase()
    const rest = m[2] ?? ''
    if (!(SCHEMES as readonly string[]).includes(scheme)) {
      return `不支持 ${scheme}。可写 tcp、tls 或 https。也可以直接写 IP。`
    }
    if (scheme === 'dhcp') {
      if (list !== 'direct') return 'dhcp:// 只能用于直连 DNS。'
      return /^[A-Za-z0-9_.-]+$/.test(rest) ? undefined : '后面写 auto 或网卡名。'
    }
    const slash = rest.indexOf('/')
    const path = slash < 0 ? '' : rest.slice(slash)
    if (NO_PATH.has(scheme) && path !== '' && path !== '/') return `${scheme}:// 地址不带路径。`
    hostPort = slash < 0 ? rest : rest.slice(0, slash)
  } else if (s.includes('/')) {
    return '只写地址，或用 tcp 开头。'
  }
  const { host, error } = splitHost(hostPort)
  if (error) return error
  if (list === 'proxy' && !validateIp(host) && isLocalAddress(host)) {
    return '不能用本机或局域网地址。'
  }
  return undefined
}

/** DNS 改写最多几条、每条最多几个地址。 */
export const MAX_REWRITES = 256
export const MAX_REWRITE_ADDRESSES = 8

/** 把地址输入框里的文字拆成地址:逗号、空格、分号(含全角的逗号与分号)都可以分隔。 */
export function splitAddresses(text: string): string[] {
  return text.split(/[\s,，;；]+/).filter((s) => s !== '')
}

/** 地址的规范写法,用来判重复:IPv6 按浏览器的写法压缩、转小写。只给已经校验过的地址用。 */
function canonicalIp(a: string): string {
  return a.includes(':') ? new URL(`http://[${a}]/`).hostname.slice(1, -1) : a
}

/** 改写的域名:不带通配符、不是 IP,其余同一般的域名写法。 */
export function validateRewriteDomain(value: string): string | undefined {
  const s = value.trim()
  if (s.includes('*')) return '不要写通配符。改子域名时选「连同子域名」。'
  if (s !== '' && validateIp(s.replace(/^\[(.*)\]$/, '$1')) === undefined) return '这里填域名，不是 IP 地址。'
  return validateDomain(s)
}

/** 改写的地址:1–8 个 IPv4 / IPv6 地址,不带网卡区域,IPv4 映射的 IPv6 地址要写成 IPv4,同一条里不重复。 */
export function validateRewriteAddresses(list: readonly string[]): string | undefined {
  if (list.length === 0) return '至少填一个地址。'
  if (list.length > MAX_REWRITE_ADDRESSES) return `最多 ${MAX_REWRITE_ADDRESSES} 个地址。`
  const seen = new Map<string, number>()
  for (const [i, a] of list.entries()) {
    if (a.includes('%')) return `${a} 带了网卡区域，改写只能回答不带区域的地址。`
    if (validateIp(a) !== undefined) return `${a} 不是有效的 IPv4 或 IPv6 地址。`
    const c = canonicalIp(a)
    if (/^::ffff:[0-9a-f]{1,4}:[0-9a-f]{1,4}$/.test(c)) return `${a} 是映射地址。请直接写 IPv4。`
    const j = seen.get(c)
    if (j !== undefined) return `第 ${i + 1} 个地址与第 ${j + 1} 个重复。`
    seen.set(c, i)
  }
  return undefined
}

/** 一条改写的本地校验结果。 */
export interface RewriteErrors {
  domain?: string
  addresses?: string
}

/** 逐条校验改写(停用的也校验);域名与匹配方式都和前面某条相同时,原因标在后面那条的域名上。 */
export function rewriteErrors(list: readonly DNSRewrite[]): RewriteErrors[] {
  const seen = new Map<string, number>()
  return list.map((r, i) => {
    let domain = validateRewriteDomain(r.domain)
    if (!domain) {
      const key = `${r.domain.trim().toLowerCase().replace(/\.$/, '')}|${r.match}`
      const j = seen.get(key)
      if (j !== undefined) domain = `与第 ${j + 1} 条重复，不会生效。`
      else seen.set(key, i)
    }
    return { domain, addresses: validateRewriteAddresses(r.addresses) }
  })
}

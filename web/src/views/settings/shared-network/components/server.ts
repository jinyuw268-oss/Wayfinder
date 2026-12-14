// 共享网络页的换算与文案:服务类型与加密方式、表单 ↔ 请求体、保存前校验、给其他设备的连接地址、
// Shadowsocks 2022 密钥长度提示。
import type { ExitRef, SharedServer, SharedServerType } from '@/api'
import { isLoopbackHost, validateIp, validatePort } from '@/views/shared'

export const typeMeta: Record<SharedServerType, { label: string; hint: string }> = {
  shadowsocks: { label: 'Shadowsocks', hint: '加密传输，需要加密方式与密码。' },
  socks: { label: 'SOCKS5', hint: '不加密；适合局域网内的设备与软件。' },
  http: { label: 'HTTP 代理', hint: '不加密；浏览器与大多数软件都能直接使用。' },
  mixed: { label: '混合（HTTP + SOCKS5）', hint: '同一端口接受 HTTP 与 SOCKS5。不加密。' },
}

/** Shadowsocks 可选的加密方式,与后端保存共享网络时接受的列表一致(不含不加密的 none)。 */
export const ssMethods = [
  '2022-blake3-aes-128-gcm',
  '2022-blake3-aes-256-gcm',
  '2022-blake3-chacha20-poly1305',
  'aes-128-gcm',
  'aes-192-gcm',
  'aes-256-gcm',
  'chacha20-ietf-poly1305',
  'xchacha20-ietf-poly1305',
] as const

export interface UserForm {
  name: string
  /** 新填写的密码;已保存的用户留空表示保留原密码。 */
  password: string
  /** 接口返回的用户名与密码(密码为空或占位值);新加的用户没有。 */
  savedName?: string
  savedPassword?: string
}

export interface ServerForm {
  name: string
  enabled: boolean
  type: SharedServerType
  listen: string
  /** 端口;留空或写的不是整数时为 NaN(IntField 的约定),保存前按 1–65535 校验。 */
  port: number
  method: string
  users: UserForm[]
  exit?: ExitRef
}

export function newForm(): ServerForm {
  return {
    name: '',
    enabled: true,
    type: 'shadowsocks',
    listen: '0.0.0.0',
    port: Number.NaN,
    method: ssMethods[0],
    users: [{ name: '', password: '' }],
    exit: undefined,
  }
}

/** 由接口数据得到编辑表单;密码输入框留空,原值(空或占位)记在 savedPassword 里。 */
export function formOf(s: SharedServer): ServerForm {
  return {
    name: s.name,
    enabled: s.enabled,
    type: s.type,
    listen: s.listen,
    port: s.port,
    method: s.method || ssMethods[0],
    users: (s.users ?? []).map((u) => ({
      name: u.name,
      password: '',
      savedName: u.name,
      savedPassword: u.password,
    })),
    exit: s.exit ? { ...s.exit } : undefined,
  }
}

/** 已保存的用户、没改名、密码留空:提交接口返回的原值,即保留原密码。 */
export const keepsPassword = (u: UserForm) =>
  u.savedName !== undefined && u.password === '' && u.name.trim() === u.savedName

export interface UserErrors {
  name?: string
  password?: string
}

export interface ServerErrors {
  name?: string
  listen?: string
  port?: string
  users: UserErrors[]
  /** 用户个数不对:Shadowsocks 恰好要一个用户(它的密码就是连接密码)。 */
  usersCount?: string
}

/**
 * 保存前的校验,与后端一致:Shadowsocks 恰好一个用户,用户名可以不填,只要连接密码;
 * 其他类型可以不加用户(无需认证),加了的每个用户都要有不重复的用户名与密码。已保存且没改名的用户留空密码即保留原密码。
 */
export function serverErrors(f: ServerForm): ServerErrors {
  const ss = f.type === 'shadowsocks'
  const seen = new Set<string>()
  const users = f.users.map((u): UserErrors => {
    const e: UserErrors = {}
    const name = u.name.trim()
    if (!ss) {
      if (!name) e.name = '请填写用户名。'
      else if (seen.has(name)) e.name = '用户名重复。'
      seen.add(name)
    }
    if (!keepsPassword(u) && u.password === '') {
      e.password =
        u.savedName !== undefined && u.name.trim() !== u.savedName ? '改了用户名，请重新填写密码。' : '请填写密码。'
    }
    return e
  })
  let usersCount: string | undefined
  if (ss && f.users.length === 0) usersCount = '需要一个连接密码。请添加。'
  else if (ss && f.users.length > 1) usersCount = '只能有一个用户。请删掉多余的。'
  return {
    name: f.name.trim() ? undefined : '请填写名称。',
    listen: validateIp(f.listen),
    port: validatePort(f.port),
    users,
    usersCount,
  }
}

/** 还能再添加用户:Shadowsocks 只有一个用户。 */
export const canAddUser = (f: ServerForm) => f.type !== 'shadowsocks' || f.users.length === 0

/** 由表单生成请求体;新增时 id 为空,由后端生成。 */
export function formBody(f: ServerForm, id = ''): SharedServer {
  return {
    id,
    name: f.name.trim(),
    enabled: f.enabled,
    type: f.type,
    listen: f.listen.trim(),
    port: f.port,
    method: f.type === 'shadowsocks' ? f.method : undefined,
    users: f.users.map((u) => ({
      name: u.name.trim(),
      password: keepsPassword(u) ? (u.savedPassword ?? '') : u.password,
    })),
    exit: f.exit,
  }
}

const WILDCARD = new Set(['', '0.0.0.0', '::', '[::]'])

export interface ConnectInfo {
  /** 显示的连接地址;主机名无法确定时是说明文字加端口。 */
  text: string
  /** 地址是确定的,可以复制给其他设备。 */
  exact: boolean
}

/**
 * 其他设备连接用的地址:监听全部地址时用当前访问面板的主机名(浏览器给出的 IPv6 已带方括号);
 * 经本机回环访问面板时不知道路由器的局域网地址,只给说明。监听某个地址时用该地址;
 * 只监听本机回环时其他设备连不上,返回 undefined。
 */
export function connectAddress(s: Pick<SharedServer, 'listen' | 'port'>, pageHost: string): ConnectInfo | undefined {
  const listen = s.listen.trim()
  if (isLoopbackHost(listen)) return undefined
  if (WILDCARD.has(listen)) {
    return !pageHost || isLoopbackHost(pageHost)
      ? { text: `路由器的局域网地址：${s.port}`, exact: false }
      : { text: `${pageHost}:${s.port}`, exact: true }
  }
  const host = listen.includes(':') && !listen.startsWith('[') ? `[${listen}]` : listen
  return { text: `${host}:${s.port}`, exact: true }
}

/** Shadowsocks 2022 系列要求的密钥字节数;其他加密方式为 undefined。 */
export function ss2022KeyBytes(method: string): number | undefined {
  if (!method.startsWith('2022-')) return undefined
  return method === '2022-blake3-aes-128-gcm' ? 16 : 32
}

/** 密码按 Base64 解出的字节数;不是合法 Base64 时为 undefined。 */
export function base64Bytes(s: string): number | undefined {
  const t = s.trim()
  if (!/^[A-Za-z0-9+/]+={0,2}$/.test(t) || t.length % 4 !== 0) return undefined
  try {
    return atob(t).length
  } catch {
    return undefined
  }
}

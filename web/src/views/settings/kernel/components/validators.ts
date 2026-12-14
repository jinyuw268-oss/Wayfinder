// 内核设置页自己的校验:整数范围、TUN 网卡名与地址,以及从监听地址里取端口(其余校验用 @/views/shared)。
// 校验函数合法返回 undefined,否则返回写在字段下方的原因;范围与写法与后端保存透明代理设置时的检查一致。
import { splitHostPort, validateCidrOf, validatePort } from '@/views/shared'

/** 监听地址里的端口;写法不对时返回 undefined。 */
export function listenPort(value: string): number | undefined {
  const hp = splitHostPort(value)
  return hp && !validatePort(hp.port) ? Number(hp.port) : undefined
}

/** 整数范围:undefined 表示留空(可选字段);NaN 表示没填或写的不是整数。 */
export function validateInt(value: number | undefined, min: number, max: number): string | undefined {
  if (value === undefined) return undefined
  if (!Number.isInteger(value)) return '请填写整数。'
  if (value < min || value > max) return `应在 ${min}–${max} 之间。`
  return undefined
}

/** 可留空或填 0 的整数范围:留空与 0 都表示用内核默认值。 */
export function validateIntOrDefault(value: number | undefined, min: number, max: number): string | undefined {
  return value === 0 ? undefined : validateInt(value, min, max)
}

/** 系统与 OpenWrt 常见组件用的网卡名:回环、以太网、无线、网桥、拨号、隧道、容器等。 */
const RESERVED_IF_NAMES =
  /^(?:lo|loopback|lan|wan6?|eth\d+(?:\..+)?|wlan\d+.*|phy\d+.*|br-.+|bond\d+|pppoe-.+|ppp\d+|tun\d+|tap\d+|wg\d+|veth.+|docker\d+|ifb\d+|sit\d+|ip6tnl\d+|gre\d+|gretap\d+|erspan\d+|usb\d+|wwan\d+|bat\d+|tailscale\d+|zt.+)$/i

/** TUN 网卡名:字母、数字、点、下划线与短横线,最多 15 个字符,不能与系统常见网卡名相同。 */
export function validateIfName(value: string): string | undefined {
  const s = value.trim()
  if (s === '') return '请填写网卡名。'
  if (!/^[A-Za-z0-9_.-]+$/.test(s)) return '网卡名含有不允许的字符。'
  if (s === '.' || s === '..') return '网卡名不能是「.」或「..」。'
  if (s.length > 15) return '网卡名最多 15 个字符。'
  return RESERVED_IF_NAMES.test(s) ? `「${s}」与系统常见网卡名冲突，请换一个名字。` : undefined
}

/** TUN 网卡地址:指定地址族的地址前缀;段内还要留出下一个地址给 TUN 上的 DNS,所以前缀长度 IPv4 不超过 30、IPv6 不超过 126。 */
export function validateTunAddress(value: string, family: 4 | 6): string | undefined {
  const err = validateCidrOf(value, family)
  if (err) return err
  const max = family === 4 ? 30 : 126
  return Number(value.trim().split('/')[1]) > max ? `前缀不能超过 /${max}。还要留出 DNS 地址。` : undefined
}

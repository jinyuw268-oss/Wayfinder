// 地址、时间与延迟的显示格式。时间按显示时区(timeZone.ts:面板实际生效的时区,面板没给出时按这台设备的时区),
// datetime-local 输入框的值也按它换算。字节、速率、时长(秒)用 styles/semantic.ts 的 formatBytes / formatRate / formatDuration。
import { onScopeDispose, readonly, ref, type Ref } from 'vue'
import { formatDuration } from '@/styles/semantic'
import { displayTimeZone } from './timeZone'

/** 连接快照和设备明细分别返回数字和文本端口。IPv6 地址与端口间用方括号区分。 */
export function formatHostPort(host: string | undefined, port: number | string): string {
  if (port === '') return host || '—'
  if (!host) return `端口 ${port}`
  const bracket = host.includes(':') && !(host.startsWith('[') && host.endsWith(']'))
  return `${bracket ? '[' + host + ']' : host}:${port}`
}

type TimeInput = string | number | Date | undefined | null

function toDate(v: TimeInput): Date | undefined {
  if (v === undefined || v === null || v === '') return undefined
  const d = v instanceof Date ? v : new Date(v)
  return Number.isNaN(d.getTime()) ? undefined : d
}

const pad = (n: number) => String(n).padStart(2, '0')

interface Clock {
  year: number
  month: number
  day: number
  hour: number
  minute: number
  second: number
}

const zoneFormats = new Map<string, Intl.DateTimeFormat>()

/** d 在显示时区里的年月日时分秒。 */
function clockOf(d: Date): Clock {
  const tz = displayTimeZone.value
  if (!tz) {
    return {
      year: d.getFullYear(),
      month: d.getMonth() + 1,
      day: d.getDate(),
      hour: d.getHours(),
      minute: d.getMinutes(),
      second: d.getSeconds(),
    }
  }
  let f = zoneFormats.get(tz)
  if (!f) {
    f = new Intl.DateTimeFormat('en-US', {
      timeZone: tz,
      hourCycle: 'h23',
      year: 'numeric',
      month: 'numeric',
      day: 'numeric',
      hour: 'numeric',
      minute: 'numeric',
      second: 'numeric',
    })
    zoneFormats.set(tz, f)
  }
  const parts = f.formatToParts(d)
  const get = (type: Intl.DateTimeFormatPartTypes) => Number(parts.find((p) => p.type === type)?.value ?? 0)
  return {
    year: get('year'),
    month: get('month'),
    day: get('day'),
    hour: get('hour'),
    minute: get('minute'),
    second: get('second'),
  }
}

const dateText = (c: Clock) => `${c.year}-${pad(c.month)}-${pad(c.day)}`
const timeText = (c: Clock) => `${pad(c.hour)}:${pad(c.minute)}:${pad(c.second)}`

/** 日期:2026-01-31;无效或缺省为「—」。 */
export function formatDate(v: TimeInput): string {
  const d = toDate(v)
  return d ? dateText(clockOf(d)) : '—'
}

/** 时刻:08:05:09;无效或缺省为「—」。 */
export function formatTime(v: TimeInput): string {
  const d = toDate(v)
  return d ? timeText(clockOf(d)) : '—'
}

/** 日期与时刻:2026-01-31 08:05:09;无效或缺省为「—」。 */
export function formatDateTime(v: TimeInput): string {
  const d = toDate(v)
  if (!d) return '—'
  const c = clockOf(d)
  return `${dateText(c)} ${timeText(c)}`
}

/** datetime-local 输入框的值:显示时区里的 2026-01-31T08:05(精确到分钟);无效或缺省为空串。 */
export function toInputDateTime(v: TimeInput): string {
  const d = toDate(v)
  if (!d) return ''
  const c = clockOf(d)
  return `${dateText(c)}T${pad(c.hour)}:${pad(c.minute)}`
}

/** 时刻 t(毫秒)在显示时区里比 UTC 快多少毫秒。 */
function zoneOffset(t: number): number {
  const c = clockOf(new Date(t))
  return Date.UTC(c.year, c.month - 1, c.day, c.hour, c.minute, c.second) - Math.floor(t / 1000) * 1000
}

/**
 * datetime-local 输入框的值(显示时区里的「年-月-日T时:分」,可带秒)换算成时刻;写法不对或日期不存在时为 undefined。
 * 夏令时切换造成的不存在或重复的钟点,按换算两次后的偏移取其中一个时刻。
 */
export function fromInputDateTime(v: string): Date | undefined {
  const m = /^(\d{4})-(\d{2})-(\d{2})T(\d{2}):(\d{2})(?::(\d{2}))?$/.exec(v.trim())
  if (!m) return undefined
  const n = (i: number) => Number(m[i] ?? 0)
  const [year, month, day, hour, minute, second] = [n(1), n(2), n(3), n(4), n(5), n(6)]
  const wall = Date.UTC(year, month - 1, day, hour, minute, second)
  const check = new Date(wall)
  if (check.getUTCMonth() !== month - 1 || check.getUTCDate() !== day || hour > 23 || minute > 59 || second > 59) {
    return undefined
  }
  // 求时刻 t,使它在显示时区里的钟点等于 wall:先当作 UTC 按那一刻的偏移修正,再按修正后那一刻的偏移修正一次。
  let t = wall - zoneOffset(wall)
  t = wall - zoneOffset(t)
  return new Date(t)
}

/**
 * 相对时间:刚刚 / 3 分钟前 / 2 小时前 / 5 天前;将来的时间为 1 分钟内 / 3 分钟后 / 2 小时后。
 * 超过 30 天显示日期。显示时在 title 里给出 formatDateTime 的绝对时间。
 */
export function formatRelative(v: TimeInput, now: number = Date.now()): string {
  const d = toDate(v)
  if (!d) return '—'
  const diff = d.getTime() - now
  const abs = Math.abs(diff)
  const future = diff > 0
  if (abs < 60_000) return future ? '1 分钟内' : '刚刚'
  const min = Math.floor(abs / 60_000)
  const hour = Math.floor(abs / 3_600_000)
  const day = Math.floor(abs / 86_400_000)
  const suffix = future ? '后' : '前'
  if (min < 60) return `${min} 分钟${suffix}`
  if (hour < 24) return `${hour} 小时${suffix}`
  if (day <= 30) return `${day} 天${suffix}`
  return formatDate(d)
}

/** 网络延迟(测速结果):123 ms;缺省为「—」。 */
export function formatDelay(ms: number | undefined | null): string {
  if (ms === undefined || ms === null || !Number.isFinite(ms) || ms < 0) return '—'
  return `${Math.round(ms)} ms`
}

/** 操作耗时(毫秒):85 毫秒 / 1.2 秒;一分钟以上按 formatDuration 显示。 */
export function formatElapsed(ms: number | undefined | null): string {
  if (ms === undefined || ms === null || !Number.isFinite(ms) || ms < 0) return '—'
  if (ms < 1000) return `${Math.round(ms)} 毫秒`
  if (ms < 60_000) return `${(ms / 1000).toFixed(1)} 秒`
  return formatDuration(ms / 1000)
}

interface Ticker {
  now: Ref<number>
  users: number
  timer: ReturnType<typeof setInterval> | undefined
}

const tickers = new Map<number, Ticker>()

/**
 * 按固定间隔刷新的当前时间(毫秒),同一间隔的调用方共用一个计时器,组件卸载时自动退订。
 * 相对时间用缺省的 15 秒;倒计时用 useNow(1000)。
 */
export function useNow(intervalMs = 15_000): Readonly<Ref<number>> {
  let t = tickers.get(intervalMs)
  if (!t) {
    t = { now: ref(Date.now()), users: 0, timer: undefined }
    tickers.set(intervalMs, t)
  }
  const ticker = t
  ticker.users++
  if (!ticker.timer) {
    ticker.now.value = Date.now()
    ticker.timer = setInterval(() => {
      ticker.now.value = Date.now()
    }, intervalMs)
  }
  onScopeDispose(() => {
    ticker.users--
    if (ticker.users <= 0 && ticker.timer) {
      clearInterval(ticker.timer)
      ticker.timer = undefined
    }
  })
  return readonly(ticker.now)
}

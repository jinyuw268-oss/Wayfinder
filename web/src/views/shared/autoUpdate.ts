// 定时自动更新(订阅、规则集共用)的文案与校验。时间按面板时区理解。
import type { AutoUpdate } from '@/api'

/** HH:MM(00:00–23:59)。 */
export function validateDailyAt(at: string | undefined): string | undefined {
  if (!at || !/^\d{2}:\d{2}$/.test(at)) return '请按 HH:MM 填写。例如 03:30。'
  const [h, m] = at.split(':').map(Number)
  return (h ?? 0) <= 23 && (m ?? 0) <= 59 ? undefined : '时刻超出范围（00:00–23:59）。'
}

/**
 * 定时自动更新的校验(没开启时不查):每天定时要写对时刻;按间隔时不少于 minIntervalMin 分钟
 * (后端的下限:订阅 10 分钟、规则集 60 分钟)。
 */
export function validateAutoUpdate(a: AutoUpdate, minIntervalMin = 1): string | undefined {
  if (!a.enabled) return undefined
  if (a.mode === 'daily') return validateDailyAt(a.at)
  const min = a.intervalMin ?? 0
  return Number.isInteger(min) && min >= minIntervalMin ? undefined : `间隔不能少于 ${minIntervalMin} 分钟。`
}

/** 把分钟数讲成「30 分钟 / 2 小时 / 1 天 12 小时」。 */
export function describeInterval(min: number): string {
  if (!Number.isFinite(min) || min <= 0) return '—'
  if (min < 60) return `${min} 分钟`
  const h = Math.floor(min / 60)
  const m = min % 60
  if (h < 24) return m ? `${h} 小时 ${m} 分钟` : `${h} 小时`
  const d = Math.floor(h / 24)
  const rh = h % 24
  return rh ? `${d} 天 ${rh} 小时` : `${d} 天`
}

/** 一句话说明自动更新设置:「已关闭自动更新」「每天 03:30 自动更新(面板时区)」「每隔 2 小时自动更新」。 */
export function describeAutoUpdate(a: AutoUpdate): string {
  if (!a.enabled) return '已关闭自动更新'
  if (a.mode === 'daily') return a.at ? `每天 ${a.at} 自动更新（面板时区）` : '每天定时自动更新（时刻未设置）'
  const min = a.intervalMin ?? 0
  return Number.isFinite(min) && min > 0 ? `每隔 ${describeInterval(min)}自动更新` : '按间隔自动更新（间隔未设置）'
}

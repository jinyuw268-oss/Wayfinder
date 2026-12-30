// 订阅页的换算与文案:表单 ↔ 请求体、刷新结果的说明、提供方流量与到期的提醒。
import type {
  AutoUpdate,
  RefreshResult,
  SubscriptionInput,
  SubscriptionSource,
  SubscriptionStatus,
  SubscriptionView,
} from '@/api'
import type { Tone } from '@/styles/semantic'
import { formatDate, formatRelative, type Outcome } from '@/views/shared'

/** 日期加相对时间:「2026-11-06(5 天后)」;超过 30 天时相对时间本身就是日期,只显示一次。 */
export function dateWithRelative(v: string, now: number): string {
  const date = formatDate(v)
  const rel = formatRelative(v, now)
  return rel === date ? date : `${date}（${rel}）`
}

/** 新增 / 编辑对话框的表单。订阅链接与本地内容接口不返回,编辑时为空,留空提交即保留原值。 */
export interface SubscriptionForm {
  name: string
  source: SubscriptionSource
  urls: string[]
  inline: string
  autoUpdate: AutoUpdate
  namePrefix: boolean
  nodeDns: boolean
  verifyTls: boolean
  userAgent: string
  include: string
  exclude: string
  recognizeRate: boolean
}

/** 新增订阅的初始值(证书校验缺省关闭)。 */
export function newForm(): SubscriptionForm {
  return {
    name: '',
    source: 'remote',
    urls: [],
    inline: '',
    autoUpdate: { enabled: true, mode: 'daily', at: '04:00', intervalMin: 720 },
    namePrefix: false,
    nodeDns: false,
    verifyTls: false,
    userAgent: '',
    include: '',
    exclude: '',
    recognizeRate: true,
  }
}

/** 由接口视图得到编辑表单;链接与内容不在视图里,留空。 */
export function formOf(v: SubscriptionView): SubscriptionForm {
  return {
    name: v.name,
    source: v.source,
    urls: [],
    inline: '',
    autoUpdate: { ...v.autoUpdate },
    namePrefix: v.namePrefix,
    nodeDns: v.nodeDns,
    verifyTls: v.verifyTls,
    userAgent: v.userAgent ?? '',
    include: v.include ?? '',
    exclude: v.exclude ?? '',
    recognizeRate: v.recognizeRate !== false,
  }
}

/**
 * 按现有订阅生成修改请求,只覆盖 patch 里的字段。
 * 不带 urls / inline:接口约定它们为 null 或缺省时保留原来的链接与内容。
 */
export function keepInput(v: SubscriptionView, patch: Partial<SubscriptionInput> = {}): SubscriptionInput {
  return {
    name: v.name,
    source: v.source,
    enabled: v.enabled,
    autoUpdate: v.autoUpdate,
    namePrefix: v.namePrefix,
    nodeDns: v.nodeDns,
    verifyTls: v.verifyTls,
    userAgent: v.userAgent,
    include: v.include,
    exclude: v.exclude,
    recognizeRate: v.recognizeRate,
    disabledNodes: v.disabledNodes,
    ...patch,
  }
}

/**
 * 由表单生成新增 / 修改请求;链接或内容留空时不带(修改时即保留原值)。
 * 本地内容没有地址可更新,表单不显示自动更新:已有的订阅原样提交读到的设置,新增的本地内容订阅不开自动更新。
 */
export function formInput(f: SubscriptionForm, original?: SubscriptionView): SubscriptionInput {
  const remote = f.source === 'remote'
  return {
    name: f.name.trim(),
    source: f.source,
    urls: remote && f.urls.length > 0 ? f.urls : undefined,
    inline: !remote && f.inline.trim() !== '' ? f.inline : undefined,
    enabled: original?.enabled ?? true,
    autoUpdate: remote || original ? f.autoUpdate : { ...f.autoUpdate, enabled: false },
    namePrefix: f.namePrefix,
    nodeDns: f.nodeDns,
    verifyTls: f.verifyTls,
    userAgent: f.userAgent.trim(),
    include: f.include.trim(),
    exclude: f.exclude.trim(),
    recognizeRate: f.recognizeRate,
    disabledNodes: original?.disabledNodes ?? [],
  }
}

/** 订阅按间隔自动更新的最短间隔(分钟),与后端一致。 */
export const MIN_UPDATE_INTERVAL_MIN = 10

/** 一次刷新结果的要点:节点数与增减、识别失败条数。 */
export function refreshLines(r: RefreshResult): string[] {
  const lines: string[] = []
  if (r.ok) {
    lines.push(`共 ${r.nodeCount} 个节点`)
    lines.push(r.added || r.removed ? `新增 ${r.added} 个、移除 ${r.removed} 个` : '节点没有增减')
  } else {
    lines.push(`当前仍有 ${r.nodeCount} 个节点`)
  }
  if (r.failed > 0) lines.push(`${r.failed} 条识别失败`)
  return lines
}

/** 刷新结果的完整说明(失败时原因在前);用于行内显示。 */
export function refreshDetail(r: RefreshResult): string {
  const reasons = r.errors ?? []
  const parts = r.ok
    ? [...refreshLines(r), ...reasons]
    : [...(reasons.length ? reasons : ['没有给出原因']), ...refreshLines(r)]
  return parts.join('，')
}

/** 刷新结果的色调:失败为 danger,成功但有识别失败的条目为 warn。 */
export function refreshTone(r: RefreshResult): Tone {
  if (!r.ok) return 'danger'
  return r.failed > 0 ? 'warn' : 'ok'
}

/** 单条刷新的提示文案。 */
export function describeRefresh(r: RefreshResult, name: string): Outcome {
  const title = r.ok ? `已刷新「${name}」` : `刷新「${name}」失败`
  const lines = [refreshDetail(r)]
  return { tone: refreshTone(r), title, lines, text: `${title}：${lines.join('，')}` }
}

/** 全部刷新的汇总:成功与失败各几条,失败的列出名字。 */
export function describeRefreshAll(list: RefreshResult[], nameOf: (id: string) => string): Outcome {
  if (list.length === 0) {
    const title = '没有需要刷新的订阅'
    return { tone: 'info', title, lines: ['只刷新已启用的订阅'], text: `${title}（只刷新已启用的订阅）` }
  }
  const failed = list.filter((r) => !r.ok)
  const partial = list.filter((r) => r.ok && r.failed > 0)
  const title = `已刷新 ${list.length} 条订阅`
  const lines = [`成功 ${list.length - failed.length} 条`]
  if (failed.length) lines.push(`失败 ${failed.length} 条（${failed.map((r) => nameOf(r.subscriptionId)).join('、')}）`)
  if (partial.length) lines.push(`${partial.length} 条有识别失败的节点`)
  const tone: Tone = failed.length || partial.length ? 'warn' : 'ok'
  return { tone, title, lines, text: `${title}：${lines.join('，')}` }
}

export interface TrafficInfo {
  /** 提供方最近一次没有给出上传与下载用量时为空。 */
  usedBytes?: number
  totalBytes: number
  /** 已用比例(0–100),总量或用量未知时为空。 */
  percent?: number
  expireAt?: string
}

/** 订阅的提供方流量与到期;从没给出过任何信息、也不是缺用量时为空。 */
export function trafficInfo(status: Pick<SubscriptionStatus, 'traffic' | 'usageMissing'>): TrafficInfo | undefined {
  const t = status.traffic
  if (!t && !status.usageMissing) return undefined
  const usedBytes = t && !status.usageMissing ? t.uploadBytes + t.downloadBytes : undefined
  const totalBytes = t?.totalBytes ?? 0
  const percent = usedBytes !== undefined && totalBytes > 0 ? Math.min(100, (usedBytes / totalBytes) * 100) : undefined
  return { usedBytes, totalBytes, percent, expireAt: t?.expireAt }
}

export interface Notice {
  label: string
  tone: Tone
}

const DAY_MS = 86_400_000
/** 到期前多少天开始提醒。 */
const EXPIRE_SOON_DAYS = 7
/** 用量达到多少百分比开始提醒。 */
const USAGE_HIGH_PERCENT = 90

/** 用量条的色调:接近用完为 warn,用完为 danger。 */
export function usageTone(percent: number | undefined): Tone | undefined {
  if (percent === undefined) return undefined
  if (percent >= 100) return 'danger'
  return percent >= USAGE_HIGH_PERCENT ? 'warn' : undefined
}

/** 提供方流量与到期的提醒:快到期 / 已到期、流量快用完 / 已用完。 */
export function trafficNotices(info: TrafficInfo | undefined, now: number): Notice[] {
  if (!info) return []
  const out: Notice[] = []
  const tone = usageTone(info.percent)
  if (tone === 'danger') out.push({ label: '流量已用完', tone })
  else if (tone === 'warn') out.push({ label: '流量快用完', tone })
  if (info.expireAt) {
    const left = new Date(info.expireAt).getTime() - now
    if (!Number.isNaN(left)) {
      if (left <= 0) out.push({ label: '已到期', tone: 'danger' })
      else if (left <= EXPIRE_SOON_DAYS * DAY_MS) out.push({ label: '快到期', tone: 'warn' })
    }
  }
  return out
}

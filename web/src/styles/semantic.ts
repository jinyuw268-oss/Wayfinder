// 语义值 → 文案 / 色调的映射(契约文件:改动需同步 contracts.lock)。
// 后端只下发语义值(见 api/generated/types.ts),界面上的文字与颜色一律从这里取,视图不各写一套。
import type {
  ConnectivityFailure,
  DNSResolverKind,
  EntryDecision,
  EntryMode,
  ErrorCode,
  GroupType,
  KernelCapability,
  KernelState,
  LanClientSource,
  LaneMode,
  LogLevel,
  LogSource,
  MemSource,
  NodeStatus,
  NodeType,
  ProbePriority,
  RefKind,
  RuleSetKind,
  RuleSource,
  TerminalMode,
  TProxyMode,
} from '@/api/generated/types'
import type { ClientErrorCode } from '@/api/http'

/** 色调,对应 base.css 的 wf-tag--* 与 tokens.css 的 --wf-* 语义色。 */
export type Tone = 'ok' | 'warn' | 'info' | 'alert' | 'danger' | 'neutral'

export interface Semantic {
  label: string
  tone: Tone
}

export const nodeStatus: Record<NodeStatus, Semantic> = {
  ok: { label: '良好', tone: 'ok' },
  slow: { label: '延迟偏高', tone: 'warn' },
  testing: { label: '测速中', tone: 'info' },
  unexpected: { label: '状态码不符', tone: 'alert' },
  failed: { label: '失败', tone: 'danger' },
  untested: { label: '未测', tone: 'neutral' },
}

export const kernelState: Record<KernelState, Semantic> = {
  running: { label: '运行中', tone: 'ok' },
  starting: { label: '启动中', tone: 'info' },
  stopping: { label: '停止中', tone: 'info' },
  stopped: { label: '已停止', tone: 'neutral' },
  failed: { label: '异常', tone: 'danger' },
}

/** 透明代理的接管方式;自动重定向后面括注内核里的名称,方便对照日志与文档。 */
export const tproxyMode: Record<TProxyMode, Semantic> = {
  auto_redirect: { label: '自动重定向（auto_redirect）', tone: 'ok' },
  tun: { label: '纯 TUN', tone: 'warn' },
  off: { label: '不接管', tone: 'neutral' },
}

export const groupType: Record<GroupType, string> = {
  urltest: '自动择优',
  selector: '手动选择',
  failover: '故障转移',
}

export const laneMode: Record<LaneMode, string> = {
  auto: '自动择优',
  manual: '手动选择',
}

export const refKind: Record<RefKind, string> = {
  node: '节点',
  group: '节点组',
  chain: '链式代理',
  direct: '直连',
  reject: '拒绝',
}

export const dnsResolver: Record<DNSResolverKind, string> = {
  direct: '直连 DNS',
  proxy: '代理 DNS',
  fakeip: 'FakeIP',
  cache: '命中缓存',
  system: '路由器 DNS',
  none: '无需查询',
  rewrite: 'DNS 改写',
}

export const entryDecision: Record<EntryDecision, Semantic> = {
  kernel: { label: '进内核', tone: 'info' },
  bypass: { label: '入口放行', tone: 'neutral' },
}

export const ruleSource: Record<RuleSource, string> = {
  terminal: '终端策略',
  target: '目标分流',
  fallback: '兜底',
}

/** 带一句说明的文案:说明用在单选项下方、悬停提示等处。 */
export interface Described {
  label: string
  hint: string
}

export const entryMode: Record<EntryMode, Described> = {
  whitelist: {
    label: '白名单入口',
    hint: '只把名单里的目标交给内核。名单外的在入口放行。',
  },
  blacklist: {
    label: '黑名单入口',
    hint: '旁路名单以外都交给内核。再按分流决定出口。',
  },
}

export const ruleSetKind: Record<RuleSetKind, string> = {
  geosite: 'GeoSite 域名',
  geoip: 'GeoIP 地址',
  local: '本地生成',
}

/** 终端策略的动作:名称、色调与一句说明。 */
export const terminalMode: Record<TerminalMode, Semantic & Pick<Described, 'hint'>> = {
  direct: {
    label: '全部直连',
    tone: 'neutral',
    hint: '不走代理。FakeIP 开着时经内核直连。关着时按 MAC 在入口放行。',
  },
  exit: { label: '经指定出口', tone: 'info', hint: '全部流量经下面选择的出口。' },
  reject: { label: '全部拒绝', tone: 'danger', hint: '拒绝这台终端的全部流量。' },
}

/** 局域网终端信息的来源。 */
export const lanClientSource: Record<LanClientSource, string> = {
  dhcp: 'DHCP',
  arp: 'ARP',
}

export const logLevel: Record<LogLevel, Semantic> = {
  debug: { label: '调试', tone: 'neutral' },
  info: { label: '信息', tone: 'info' },
  warning: { label: '警告', tone: 'warn' },
  error: { label: '错误', tone: 'danger' },
}

export const logSource: Record<LogSource, string> = {
  kernel: '内核',
  panel: '面板',
}

/** 内存读数的口径。 */
export const memSource: Record<MemSource, string> = {
  rss: '常驻内存（RSS）',
  inuse: 'Go 在用内存（inuse）',
}

/** 网络检测一项可达时的文案。 */
export const connectivityReachable: Semantic = { label: '可达', tone: 'ok' }

/** 网络检测一项不可达的原因类别。 */
export const connectivityFailure: Record<ConnectivityFailure, Semantic> = {
  kernel_not_running: { label: '内核未运行', tone: 'neutral' },
  not_supported: { label: '内核不支持', tone: 'warn' },
  timeout: { label: '超时', tone: 'danger' },
  unexpected_status: { label: '状态码不符', tone: 'alert' },
  failed: { label: '不可达', tone: 'danger' },
  error: { label: '检测出错', tone: 'warn' },
}

/** 测速排队的三档。 */
export const probePriority: Record<ProbePriority, Described> = {
  critical: { label: '优先复查', hint: '故障转移复查与正在使用的节点复查' },
  interactive: { label: '手动发起', hint: '在界面上发起的测速' },
  background: { label: '后台定时', hint: '定时进行的后台测速' },
}

/** 内核能力的文案。 */
export interface CapabilityText {
  label: string
  /** 具备时的作用。 */
  provides: string
  /** 不具备时页面上的短句。 */
  degraded: string
  /** 具备时问号里的细节。 */
  detail: string
  /** 不具备时问号里的细节。不写就和具备时同一句。 */
  detailDegraded?: string
}

export const kernelCapability: Record<KernelCapability, CapabilityText> = {
  hot_replace_outbounds: {
    label: '运行中替换出站',
    provides: '改节点时直接替换出站。',
    degraded: '已降级。改节点要重新部署，连接会断一下。',
    detail: '具备时改节点不用重新部署。',
    detailDegraded: '缺少此能力。改节点、节点组或链式代理后要重新部署。',
  },
  probe_queue: {
    label: '测速排队',
    provides: '能读到内核的测速排队。',
    degraded: '只显示面板的排队数。',
    detail: '排队情况来自内核。',
    detailDegraded: '读不到内核自己的测速排队。',
  },
  memory_rss: {
    label: '常驻内存统计',
    provides: '按进程常驻内存统计。',
    degraded: '改按运行时在用内存。',
    detail: '统计的是进程常驻内存。',
    detailDegraded: '通常低于进程实际占用。',
  },
  expected_status: {
    label: '可接受状态码',
    provides: '按可接受状态码判断。',
    degraded: '不检查应答状态码。',
    detail: '测速按设置里的可接受状态码判断。',
    detailDegraded: '测速设置里的可接受状态码不生效。',
  },
  http_probe: {
    label: 'http 测速地址',
    provides: '可以测 http 地址。',
    degraded: '请改用 https 地址。',
    detail: 'http 开头的测速地址可以原样使用。',
    detailDegraded: 'http 开头的测速地址不能原样使用。',
  },
  direct_answer: {
    label: '直连应答放行',
    provides: '直连应答写入放行集。',
    degraded: '直连应答不写入放行。',
    detail: 'DNS 设置里的直连应答放行会生效。',
    detailDegraded: 'DNS 设置里的直连应答放行不生效。',
  },
  pass_mark: {
    label: '放行位',
    provides: '带放行位的流量不进内核。',
    degraded: '带放行位的流量仍进内核。',
    detail: '透明代理规则识别放行位。',
    detailDegraded: '透明代理规则不识别放行位。',
  },
  force_source: {
    label: '强制进入',
    provides: '走代理或拒绝的终端都进内核。',
    degraded: '走代理或拒绝的终端可能直连。',
    detail: '直连不进内核时，这些终端仍进内核。按 IP 或网卡地址写都一样。',
    detailDegraded: '直连不进内核时，入口会放行直连目标。按 IP 或网卡地址写都一样。',
  },
  exact_uid: {
    label: '管理直连',
    provides: '支持两个管理账户分别直连。',
    degraded: '自动重定向不提供管理直连。',
    detail: '启用配套管理服务后生效。连接器和身份验证服务可独立联网。',
    detailDegraded: '使用自动重定向时，请先更新内核。再启用配套管理服务。',
  },
}

/** 错误码的通用说明;具体原因以后端 message 为准,这里只在需要概括时使用。 */
export const errorCode: Record<ErrorCode | ClientErrorCode, string> = {
  bad_request: '请求不合法',
  unauthorized: '需要登录',
  forbidden: '请求被拒绝',
  not_found: '对象不存在',
  conflict: '与现有设置冲突',
  conflicting_service: '有其他代理工具在运行',
  payload_too_large: '内容过大',
  too_many_requests: '操作过于频繁',
  internal: '面板内部错误',
  not_implemented: '该功能尚未实现',
  not_supported: '当前内核不支持',
  kernel_unreachable: '内核没有响应',
  kernel_rejected: '内核拒绝了请求',
  unavailable: '模块未就绪',
  timeout: '等待超时',
  network: '连不上面板服务',
  aborted: '已取消',
  invalid_response: '响应格式不对',
}

/** 字节数的展示:1023 B、1.5 KB、20.3 MB…… */
export function formatBytes(n: number): string {
  if (!Number.isFinite(n) || n < 0) return '—'
  const units = ['B', 'KB', 'MB', 'GB', 'TB']
  let v = n
  let i = 0
  while (v >= 1024 && i < units.length - 1) {
    v /= 1024
    i++
  }
  return `${i === 0 ? v : v.toFixed(v >= 100 ? 0 : 1)} ${units[i]}`
}

/** 速率的展示:字节 / 秒。 */
export function formatRate(bps: number): string {
  return `${formatBytes(bps)}/s`
}

/** 时长的展示:秒 → 「3 天 4 小时」「12 分 5 秒」。 */
export function formatDuration(sec: number): string {
  if (!Number.isFinite(sec) || sec < 0) return '—'
  const d = Math.floor(sec / 86400)
  const h = Math.floor((sec % 86400) / 3600)
  const m = Math.floor((sec % 3600) / 60)
  const s = Math.floor(sec % 60)
  if (d > 0) return `${d} 天 ${h} 小时`
  if (h > 0) return `${h} 小时 ${m} 分`
  if (m > 0) return `${m} 分 ${s} 秒`
  return `${s} 秒`
}

/** 协议在界面上的专名。视图不直接显示协议原文。 */
export const nodeProtocol: Record<NodeType, string> = {
  vless: 'VLESS',
  vmess: 'VMess',
  trojan: 'Trojan',
  shadowsocks: 'Shadowsocks',
  hysteria: 'Hysteria',
  hysteria2: 'Hysteria 2',
  tuic: 'TUIC',
  anytls: 'AnyTLS',
  shadowtls: 'ShadowTLS',
  wireguard: 'WireGuard',
  socks: 'SOCKS',
  http: 'HTTP',
  ssh: 'SSH',
}

/** 节点上的倍率。非节点没有这一段。 */
export interface NodeRate {
  status: 'marked' | 'unmarked'
  value?: number
}

export type RateTier = 'plain' | 'high' | 'top'

export interface RateDisplay {
  text: string
  tier: RateTier
}

function formatRateNumber(n: number): string {
  const rounded = Math.round(n * 1000) / 1000
  return String(rounded)
}

/** 按接口给出的倍率分档。界面不从节点名里认倍率。 */
export function rateDisplay(rate: NodeRate | undefined): RateDisplay {
  if (!rate) return { text: '—', tier: 'plain' }
  if (rate.status !== 'marked' || typeof rate.value !== 'number' || !Number.isFinite(rate.value)) {
    return { text: '未标明', tier: 'plain' }
  }
  const tier: RateTier = rate.value >= 3 ? 'top' : rate.value > 1 ? 'high' : 'plain'
  return { text: `${formatRateNumber(rate.value)}×`, tier }
}

export type DelayOutcome = 'ok' | 'timeout' | 'failed' | 'none'
export type DelayKind = 'body' | 'mid' | 'poor' | 'dead'
export type DelaySize = 'member' | 'current' | 'current-short'

export interface DelayDisplay {
  text: string
  unit: string
  kind: DelayKind
  size: DelaySize
}

/** 延迟的显示档。和测速状态「延迟偏高」不是同一件事。 */
export function delayDisplay(input: { outcome: DelayOutcome; delayMs?: number; current?: boolean }): DelayDisplay {
  const current = input.current === true
  if (input.outcome !== 'ok') {
    const text = input.outcome === 'timeout' ? '超时' : input.outcome === 'failed' ? '失败' : '未测'
    const kind: DelayKind = input.outcome === 'none' ? 'body' : 'dead'
    return { text, unit: '', kind, size: current ? 'current-short' : 'member' }
  }
  const ms = Number.isFinite(input.delayMs) ? Math.round(input.delayMs ?? 0) : 0
  const kind: DelayKind = ms >= 200 ? 'poor' : ms >= 100 ? 'mid' : 'body'
  return { text: String(ms), unit: 'ms', kind, size: current ? 'current' : 'member' }
}

/** 线路色变量。序号超出 0–11 时收到两端。 */
export function lineColorVar(color: number): string {
  const index = Math.min(11, Math.max(0, Math.trunc(color)))
  return `var(--wf-line-${index})`
}

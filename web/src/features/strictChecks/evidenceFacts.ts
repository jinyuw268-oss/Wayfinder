import type { RoundDetailFact } from './roundFacts'
import {
  exportRedacted,
  sourceText,
  statusText,
  type DisplayObservation,
  type Projection,
  type Source,
} from './viewModel'
import { observationNames, observationReason } from './protectedPresentation'

type Section = 'terminal' | 'protection' | 'system'
type Kind =
  | 'signal'
  | 'baseline'
  | 'counter'
  | 'flag'
  | 'manual'
  | 'record'
  | 'mode'
  | 'protocol'
  | 'port'
  | 'lease'
  | 'duration'
  | 'text'
  | 'utc'
  | 'clock'
type Field = { id: string; source: Source; kind: Kind }
const fields = (prefix: string, source: Source, kind: Kind, suffixes: string): Field[] =>
  suffixes.split(' ').map((suffix) => ({ id: prefix + suffix, source, kind }))
const cfg = 'configuration',
  gw = 'gateway_measured',
  tm = 'terminal_measured'
const tp = 'terminal.proxy.',
  gp = 'gateway.protection.',
  ts = 'terminal.system.',
  tel = 'gateway.telemetry.'
const schema: Record<Section, Field[]> = {
  terminal: [
    ...fields(
      tp,
      cfg,
      'signal',
      'system_enabled pac_configured winhttp_configured clash_running mihomo_running wintun_installed wintun_enabled wintun_in_use meta_tun_installed meta_tun_enabled meta_tun_in_use',
    ),
    ...fields('terminal.network.', cfg, 'baseline', 'gateway_matches dns_matches'),
  ],
  protection: [
    ...fields(gp, cfg, 'flag', 'firewall_active boot_block'),
    ...fields(gp, cfg, 'manual', 'router_manually_confirmed'),
    ...fields(gp, gw, 'record', 'router_fallback_blocked'),
    ...fields(gp, cfg, 'lease', 'lease_remaining_ms'),
    ...fields(gp, cfg, 'mode', 'mode'),
    ...fields(gp, cfg, 'protocol', 'active_protocol'),
    ...fields(gp, cfg, 'port', 'active_port'),
    ...fields(gp, gw, 'record', 'backup_verified dual_path_blocked'),
    ...fields(gp, gw, 'duration', 'outage_ms'),
  ],
  system: [
    ...fields(tel, cfg, 'counter', 'configured_count active_count'),
    ...fields(tel, gw, 'counter', 'verified_denied_count'),
    ...fields(tel, cfg, 'counter', 'exception_count'),
    ...fields(ts, cfg, 'text', 'timezone'),
    ...fields(ts, cfg, 'utc', 'utc_offset_minutes'),
    ...fields(ts, cfg, 'text', 'region language'),
    ...fields(ts, cfg, 'flag', 'location_enabled'),
    ...fields(ts, cfg, 'clock', 'clock_reference'),
    ...fields(ts, tm, 'duration', 'clock_offset_ms clock_uncertainty_ms'),
  ],
}
const modes: Record<string, string> = {
  single: '单出口',
  primary: '主用',
  backup: '备用',
  switching: '切换中',
  blocked: '阻断',
}
const protocols: Record<string, string> = { reality: 'Reality', hysteria2: 'Hysteria2', other: '其他' }
const clocks: Record<string, string> = {
  system_clock: '系统时钟',
  windows_time: 'Windows 时间服务',
  local_fallback: '本机回退时钟',
  ntp_unspecified: 'NTP（未指明）',
}

export function isEvidenceSection(value: string): value is Section {
  return value === 'terminal' || value === 'protection' || value === 'system'
}

function describe(field: Field, row: DisplayObservation): string | undefined {
  const n = row.observed
  switch (field.kind) {
    case 'signal':
      return typeof n === 'boolean' ? (n ? '是' : '否') : undefined
    case 'baseline':
      return typeof n === 'boolean' ? (n ? '相符' : '不符') : undefined
    case 'flag':
      return typeof n === 'boolean' ? (n ? '开启' : '关闭') : undefined
    case 'manual':
      return typeof n === 'boolean' ? (n ? '已人工确认（非阻断实测）' : '未人工确认') : undefined
    case 'record':
      return typeof n === 'boolean' ? (n ? '有本项验证记录' : '本项记录为否') : undefined
    case 'counter':
      return typeof n === 'number' ? String(n) : undefined
    case 'mode':
      return typeof n === 'string' && Object.hasOwn(modes, n) ? modes[n] + '（配置）' : undefined
    case 'protocol':
      return typeof n === 'string' && Object.hasOwn(protocols, n) ? protocols[n] : undefined
    case 'port':
      return n !== undefined ? '已记录（端口已遮盖）' : undefined
    case 'lease':
      return typeof n === 'number' ? String(n) + ' ms（采样快照）' : undefined
    case 'duration':
      return typeof n === 'number' ? String(n) + ' ms' : undefined
    case 'text':
      return typeof n === 'string' ? n : undefined
    case 'utc': {
      if (typeof n !== 'number' || !Number.isInteger(n) || Math.abs(n) > 840) return
      const two = (v: number) => String(v).padStart(2, '0')
      return 'UTC' + (n < 0 ? '−' : '+') + two(Math.floor(Math.abs(n) / 60)) + ':' + two(Math.abs(n) % 60)
    }
    case 'clock':
      return typeof n === 'string' && Object.hasOwn(clocks, n) ? clocks[n] : undefined
  }
}

// Only the checked projection enters here. Missing values do not change the
// verdict, and a measured value in an offline projection stays unverified.
function current(field: Field, rows: readonly DisplayObservation[]) {
  const candidates = rows.filter((row) => row.id === field.id)
  const row = candidates.length === 1 && candidates[0]?.source === field.source ? candidates[0] : undefined
  const usable =
    row &&
    (['observed', 'passed', 'failed'].includes(row.status) ||
      (row.status === 'unverified' && row.reason === 'probe_observed'))
  const value = usable ? describe(field, row) : undefined
  return { field, row, value }
}

// A device without a domain policy reports every rule count as not applicable.
export function domainUnconfigured(entries: readonly DisplayObservation[]): boolean {
  const counts = entries.filter((row) => row.id.startsWith(tel))
  return counts.length > 0 && counts.every((row) => row.status === 'not_applicable' && row.reason === 'policy_absent')
}

export function domainPolicySummary(entries: readonly DisplayObservation[]): string {
  if (domainUnconfigured(entries)) return '域名规则：未配置'
  const counts = entries.filter((row) => row.id.startsWith(tel))
  return counts.length === 4 &&
    counts.every((row) => row.status === 'not_applicable' && row.reason === 'policy_not_applicable')
    ? '域名规则：主备模式不适用'
    : ''
}

export function evidenceFacts(id: Section, entries: readonly DisplayObservation[]): RoundDetailFact[] {
  return schema[id].map((field) => {
    const { row, value } = current(field, entries)
    const label = observationNames[field.id] ?? field.id
    if (!row) return { label, text: '未知，缺本项证据', tone: 'missing' }
    const trace =
      ' · ' +
      sourceText[row.source] +
      ' · ' +
      statusText[row.status] +
      ' · ' +
      observationReason(row) +
      ' · ' +
      row.observedAt
    if (value === undefined) {
      const absent =
        row.status !== 'not_applicable'
          ? '未知'
          : field.kind === 'counter' && row.reason === 'policy_absent'
            ? '未配置'
            : '不适用'
      return { label, text: absent + trace, tone: 'missing' }
    }
    const warning = row.status === 'failed' || (field.kind === 'baseline' && row.observed === false)
    return { label, text: value + trace, tone: warning ? 'warning' : 'neutral' }
  })
}

export function compactEvidence(id: Section, entries: readonly DisplayObservation[], missing: string): string {
  if (!entries.length) return missing
  const items = schema[id].map((field) => current(field, entries))
  const get = (key: string) => items.find((i) => i.field.id === key)?.value
  if (id === 'terminal') {
    const signs = items.filter((item) => item.field.kind === 'signal')
    const hits = signs.filter((x) => x.row?.observed === true && x.value !== undefined)
    const signals = hits.length
      ? hits.map((x) => observationNames[x.field.id]).join('、') + '：是'
      : signs.every((x) => x.row?.observed === false && x.value !== undefined)
        ? '本次范围内未发现代理或网卡信号'
        : '代理或网卡证据不全，未核项未知'
    return [
      signals,
      '网关对照' + (get('terminal.network.gateway_matches') ?? '未知'),
      'DNS 对照' + (get('terminal.network.dns_matches') ?? '未知'),
    ].join('；')
  }
  if (id === 'protection') {
    const present = items.filter((x) => x.value !== undefined)
    const short = [
      ...present.filter((x) => x.row?.status === 'failed'),
      ...present.filter((x) => x.field.kind === 'mode' || x.field.kind === 'manual'),
      ...present.filter((x) => x.field.kind === 'record'),
      ...present,
    ]
    const selected = [...new Set(short)].slice(0, 4)
    const proof = items.filter((x) => x.field.kind === 'record' && x.value !== undefined)
    return [
      ...selected.map((x) => observationNames[x.field.id] + '：' + x.value),
      ...(proof.length ? [] : ['缺独立网关验证，不由配置或人工确认推断']),
    ].join('；')
  }
  const counts = ['configured_count', 'active_count', 'verified_denied_count', 'exception_count'].map(
    (key) => get(tel + key) ?? '未知',
  )
  const rules =
    domainPolicySummary(entries) ||
    '规则：配置 ' + counts[0] + '，生效 ' + counts[1] + '，实测拒绝 ' + counts[2] + '，例外 ' + counts[3]
  return (
    rules +
    '；时区：' +
    [get(ts + 'timezone'), get(ts + 'utc_offset_minutes')].filter(Boolean).join(' ').replace(/^$/, '未知')
  )
}

export function exportEvidenceRedacted(projection: Projection): string {
  const expired = ['invalid_time', 'expired'].includes(projection.alignment)
  const unrelated = ['different_target_or_run', 'different_window', 'different_environment'].includes(
    projection.alignment,
  )
  return exportRedacted({
    ...projection,
    rows: projection.rows.map((row) => ({
      ...row,
      entries: row.entries
        .filter((entry) => (!expired || row.id === 'external') && !(unrelated && entry.id.startsWith('terminal.')))
        .map((entry) => {
          if (entry.id !== gp + 'active_port') return entry
          const safe = { ...entry }
          delete safe.observed
          delete safe.expected
          return safe
        }),
    })),
  })
}

import {
  compactEvidence,
  evidenceFacts,
  domainPolicySummary,
  exportEvidenceRedacted,
  isEvidenceSection,
} from './evidenceFacts'
import { type ProtectedView } from './protectedView'
import { roundWindowActive } from './roundHandoff'
import { ipv6RoundFacts, protectedExitFacts, protectedTerminalDNSAFact, type RoundDetailFact } from './roundFacts'
import { observationNames, observationReason, presentationValue, protectedProjection } from './protectedPresentation'
import {
  dimensions,
  evidenceUtc,
  projectReport,
  sourceText,
  statusText,
  validManualValue,
  type CheckReport,
  type DisplayDimension,
  type DisplayObservation,
  type Observation,
  type Projection,
  type State,
} from './viewModel'

export type RoundSummaryInput =
  | { mode: 'protected'; now: number; view?: ProtectedView; manual?: readonly Observation[] }
  | { mode: 'offline'; now: number; projection: Projection; manual?: readonly Observation[] }

type RoundObservation = DisplayObservation

export function roundObservationSource(entry: RoundObservation): string {
  if (entry.source === 'manual_record') {
    if (entry.recordOrigin === 'server') return '服务端手工录入'
    if (entry.recordOrigin === 'page') return '人工记录（本页）'
  }
  return sourceText[entry.source]
}

export interface RoundSummaryRow {
  id: DisplayDimension['id']
  label: string
  status: State
  primary: string
  compact?: string
  facts?: RoundDetailFact[]
  sources: string[]
  validity: 'current' | 'offline' | 'record_only' | 'missing'
  reason: string
  next: string
  entries: RoundObservation[]
}

export interface RoundSummaryModel {
  mode: RoundSummaryInput['mode']
  network: { status: ProtectedView['networkVerdict']; label: string }
  terminal: { associated: boolean; label: string }
  external: { label: string }
  rows: RoundSummaryRow[]
}

const groups = {
  terminal: [
    'terminal.proxy.system_enabled',
    'terminal.proxy.clash_running',
    'terminal.proxy.mihomo_running',
    'terminal.proxy.wintun_installed',
    'terminal.proxy.wintun_enabled',
    'terminal.proxy.wintun_in_use',
    'terminal.proxy.meta_tun_installed',
    'terminal.proxy.meta_tun_enabled',
    'terminal.proxy.meta_tun_in_use',
    'terminal.network.gateway_matches',
    'terminal.network.dns_matches',
  ],
  dns: [
    'terminal.dns.a_ipv4',
    'gateway.dns.a_ipv4',
    'gateway.dns.tcp53',
    'gateway.dns.udp53',
    'terminal.dns.fakeip',
    'gateway.dns.fakeip',
    'gateway.dns.doh_via_expected_path',
    'gateway.dns.first_hop_approved',
    'gateway.dns.cache_interference',
  ],
  egress: [
    'gateway.egress.expected_ipv4',
    'gateway.egress.https_ipv4',
    'gateway.egress.udp_ipv4',
    'terminal.network.ipv6_reachable',
    'terminal.network.ipv6_block_observed',
  ],
  protection: [
    'gateway.protection.firewall_active',
    'gateway.protection.mode',
    'gateway.protection.backup_verified',
    'gateway.protection.dual_path_blocked',
    'gateway.protection.outage_ms',
  ],
  system: [
    'gateway.telemetry.configured_count',
    'gateway.telemetry.active_count',
    'gateway.telemetry.verified_denied_count',
    'gateway.telemetry.exception_count',
    'terminal.system.region',
    'terminal.system.timezone',
    'terminal.system.language',
    'terminal.system.location_enabled',
    'terminal.system.clock_reference',
    'terminal.system.utc_offset_minutes',
    'terminal.system.clock_offset_ms',
    'terminal.system.clock_uncertainty_ms',
  ],
} as const

const fallback: Record<DisplayDimension['id'], string> = {
  terminal: '缺少代理、网卡与基线对照。',
  dns: '缺少 DNS 证据；各协议不能互相替代。',
  egress: '当前缺少可核实的出口或 IPv6 证据。',
  protection: '未核实断线防护；不能由配置推断主备可用。',
  system: '缺少域名规则或系统记录。',
  external: '无外部记录，平台反馈未知。',
}

const manualIds = new Set([
  'tool',
  'mode',
  'version',
  'score',
  'max_score',
  'warnings',
  'anomalies',
  'platform_feedback',
  'manual_dns',
  'manual_https',
  'manual_udp',
  'manual_ipv6',
  'manual_timezone',
  'manual_language',
  'manual_location',
  'manual_clock',
  'platform_source',
  'platform_date',
])

function sameRound(report: CheckReport | undefined, view: ProtectedView): report is CheckReport {
  return (
    !!report &&
    report.runId === view.run.runId &&
    report.targetId === view.run.targetId &&
    report.startedAt === view.run.startedAt &&
    report.environment === view.run.environment
  )
}

function sanitize(entries: readonly RoundObservation[]): RoundObservation[] {
  return entries.map((entry) => {
    if (entry.id === 'gateway.protection.active_port') {
      const safe = { ...entry }
      if (safe.observed !== undefined) safe.observed = '端口已遮盖'
      if (safe.expected !== undefined) safe.expected = '端口已遮盖'
      return safe
    }
    if (!/(?:ipv4|ip_address)$/.test(entry.id)) return { ...entry }
    const { observed, expected, ...safe } = entry
    return {
      ...safe,
      ...(observed === undefined ? {} : { observed: '地址已遮盖' }),
      ...(expected === undefined ? {} : { expected: '地址已遮盖' }),
    }
  })
}

const comparisonIds = ['terminal.network.gateway_matches', 'terminal.network.dns_matches'] as const

function comparisonFact(entries: readonly DisplayObservation[], index: 0 | 1): string {
  const value = entries.find((o) => o.id === comparisonIds[index])?.observed
  return (index === 0 ? '网关对照' : 'DNS 对照') + (value === true ? '相符' : value === false ? '不符' : '未知')
}

function incomplete(o: DisplayObservation): boolean {
  return o.status === 'unknown' || o.status === 'not_tested' || o.status === 'unverified'
}

function contradiction(o: DisplayObservation): boolean {
  return o.status === 'failed' || (o.id.endsWith('_matches') && o.observed === false)
}

function selectedFact(o: DisplayObservation): string {
  const label = observationNames[o.id] ?? '规则或扩展观察'
  if (o.observed === undefined) return label + '：' + statusText[o.status]
  if (o.id.endsWith('_matches')) return label + '：' + (o.observed === true ? '相符' : '不符')
  if (o.status === 'failed') return label + '：异常'
  if (/(?:ipv4|ip_address)$/.test(o.id)) return label + '：已记录（地址已遮盖）'
  return label + '：' + presentationValue(o)
}

function summarize(row: DisplayDimension, entries: RoundObservation[], showComparisons: boolean): string {
  const comparisons = showComparisons ? [comparisonFact(entries, 0), comparisonFact(entries, 1)] : []
  if (!entries.length) return comparisons.length ? comparisons.join('；') : fallback[row.id]
  if (row.id === 'external') {
    const collected = new Map<string, RoundObservation[]>()
    for (const entry of entries) {
      if (entry.source !== 'manual_record' && entry.source !== 'external_import') continue
      const kind = entry.id.startsWith('external.manual_')
        ? 'terminal'
        : entry.id.startsWith('external.platform_')
          ? 'platform'
          : 'tool'
      const key = (entry.recordOrigin ?? '') + ':' + entry.source + ':' + kind
      const facts = collected.get(key)
      if (facts) facts.push(entry)
      else collected.set(key, [entry])
    }
    const details = [...collected.values()].map((facts) => {
      const first = facts[0]!
      const get = (id: string) => facts.find((x) => x.id === 'external.' + id)?.observed
      const score = get('score'),
        max = get('max_score'),
        tool = get('tool'),
        feedback = get('platform_feedback')
      const label = tool === 'hgrguard' ? 'HgrGuard' : '外部工具'
      const prefix = first.source === 'manual_record' && first.recordOrigin !== 'server' ? '人工记录' : '独立来源'
      const original =
        typeof score === 'number' && typeof max === 'number' && max > 0 && score <= max
          ? '，原始得分 ' + String(score) + '/' + String(max)
          : ''
      const location =
        first.recordOrigin === 'page'
          ? '（本页）'
          : first.recordOrigin === 'server' || first.source === 'external_import'
            ? '（' + roundObservationSource(first) + '）'
            : ''
      const signals =
        feedback === 'notice'
          ? '有提示'
          : feedback === 'restriction'
            ? '有限制'
            : feedback === 'none_reported'
              ? '未见提示'
              : '未知'
      if (first.id.startsWith('external.manual_')) return '本页终端手填 ' + facts.length + ' 项，不参与判定'
      if (first.id.startsWith('external.platform_'))
        return (
          prefix +
          ' · 平台反馈' +
          signals +
          ' · ' +
          String(get('platform_source') ?? '来源未知') +
          ' ' +
          String(get('platform_date') ?? first.observedAt.slice(0, 10))
        )
      return prefix + '：' + label + original + location
    })
    if (details.length && !entries.some((entry) => entry.id === 'external.platform_feedback'))
      details.push('平台反馈未知')
    return details.join('；') || fallback.external
  }
  const priority: readonly string[] = groups[row.id]
  const policy = row.id === 'system' ? domainPolicySummary(entries) : ''
  const available = priority
    .map((id) => entries.find((x) => x.id === id))
    .filter((x) => x !== undefined)
    .filter((x) => !policy || !x.id.startsWith('gateway.telemetry.'))
  const nonComparisons = comparisons.length
    ? available.filter((x) => !comparisonIds.some((id) => id === x.id))
    : available
  const pinned = entries.filter(
    (x) => contradiction(x) && (!comparisons.length || !comparisonIds.some((id) => id === x.id)),
  )
  const protocols =
    row.id === 'dns'
      ? nonComparisons.filter(
          (x) =>
            x.id === 'terminal.dns.a_ipv4' ||
            x.id === 'gateway.dns.a_ipv4' ||
            x.id === 'gateway.dns.tcp53' ||
            x.id === 'gateway.dns.udp53' ||
            x.id.endsWith('.fakeip'),
        )
      : []
  const ordinary = [...nonComparisons.filter((x) => x.observed !== undefined), ...nonComparisons]
  const selected = [...new Set([...pinned, ...protocols, ...ordinary.slice(0, row.id === 'terminal' ? 2 : 4)])]
  const facts = [...comparisons, ...(policy ? [policy] : []), ...selected.map(selectedFact)]
  if (facts.length) return facts.join('；')
  return '已有' + row.owner + '记录，展开查看其来源和时间。'
}

function detailsFor(
  id: RoundSummaryRow['id'],
  entries: readonly RoundObservation[],
  mode: RoundSummaryInput['mode'],
  gateway: CheckReport | undefined,
  terminal: CheckReport | undefined,
  now: number,
  synthetic: boolean,
): RoundDetailFact[] {
  if (isEvidenceSection(id)) return evidenceFacts(id, entries)
  if (id === 'egress')
    return [
      ...(mode === 'protected' ? protectedExitFacts(gateway, terminal, now, synthetic) : []),
      ...ipv6RoundFacts(entries),
    ]
  if (id !== 'dns') return []
  const fact = (label: string, key: string, missing: string): RoundDetailFact => {
    const hit = entries.find((e) => e.id === key)
    if (!hit || incomplete(hit) || hit.observed === undefined) {
      return { label, text: hit?.reason === 'timeout' ? '超时，未核实' : missing, tone: 'missing' }
    }
    if (key.endsWith('_ipv4'))
      return hit.status === 'failed'
        ? { label, text: '证据异常', tone: 'warning' }
        : { label, text: '已记录，地址已遮盖', tone: 'neutral' }
    if (key.endsWith('.fakeip') && hit.observed === true) return { label, text: '记录到 Fake-IP', tone: 'warning' }
    if (key.endsWith('.fakeip') && hit.observed === false) return { label, text: '本轮未观察到', tone: 'neutral' }
    return {
      label,
      text: hit.status === 'failed' ? '与预期不符' : hit.observed === true ? '已记录' : presentationValue(hit),
      tone: hit.status === 'failed' ? 'warning' : 'neutral',
    }
  }
  return [
    (mode === 'protected' && !synthetic ? protectedTerminalDNSAFact(terminal, now) : undefined) ??
      fact('终端 A', 'terminal.dns.a_ipv4', '缺终端应答'),
    fact('网关 A', 'gateway.dns.a_ipv4', '缺网关应答'),
    fact('网关 TCP DNS', 'gateway.dns.tcp53', '缺本轮证据'),
    fact('网关 UDP DNS', 'gateway.dns.udp53', '缺本轮证据'),
    fact('终端 Fake-IP', 'terminal.dns.fakeip', '未核实'),
    fact('网关 Fake-IP', 'gateway.dns.fakeip', '未核实'),
    fact('网关 DoH', 'gateway.dns.doh_via_expected_path', '缺独立见证'),
    fact('网关首跳', 'gateway.dns.first_hop_approved', '缺独立见证'),
    fact('网关缓存干扰', 'gateway.dns.cache_interference', '缺独立见证'),
  ]
}

function compactPrimary(
  id: RoundSummaryRow['id'],
  primary: string,
  facts: RoundDetailFact[],
  mode: RoundSummaryInput['mode'],
): string {
  if (id === 'egress' && mode === 'protected' && facts.length) {
    const protocols = facts.slice(0, 4)
    const first = [...protocols.filter((f) => f.tone === 'warning'), ...protocols.filter((f) => f.tone !== 'warning')]
    const ipv6 = facts.find((f) => f.tone === 'warning' && f.label.endsWith('IPv6'))
    return [...(ipv6 ? [ipv6] : []), ...first].map((f) => f.label + '：' + f.text).join('；')
  }
  if (id === 'dns' && facts.length) {
    const selected = [...new Set([...facts.filter((f) => f.tone === 'warning'), ...facts.slice(0, 4)])]
    return selected.map((f) => f.label + '：' + f.text).join('；')
  }
  return primary
}

// Preserve server and page entries with identical IDs as distinct records.
// Neither can add evidence to another dimension or change the verdict.
export function exportProtectedRound(view: ProtectedView, now: number, page: readonly Observation[]): string {
  if (view.state !== 'completed' || !roundWindowActive(view.run, now) || !sameRound(view.gateway, view)) return ''
  const projection = protectedProjection(
    {
      ...view,
      external: sameRound(view.external, view) ? view.external : undefined,
    },
    now,
  )
  if (projection.alignment === 'expired' || projection.alignment === 'invalid_time') return ''
  const row = projection.rows.find((item) => item.id === 'external')
  const manual = page.filter((o) => evidenceUtc(o.observedAt) <= now && validManualValue(o))
  if (row && manual.length) {
    row.entries = [
      ...row.entries.map((o): RoundObservation => ({ ...o, recordOrigin: 'server' })),
      ...manual.map(({ id, observed, observedAt }): RoundObservation => ({
        id,
        observed,
        observedAt,
        source: 'manual_record',
        status: 'observed',
        reason: 'manual_entry',
        recordOrigin: 'page',
      })),
    ]
    row.status = 'observed'
  }
  return exportEvidenceRedacted(projection)
}

export function roundSummary(input: RoundSummaryInput): RoundSummaryModel {
  const view = input.mode === 'protected' ? input.view : undefined
  const inWindow = !!view && view.state !== 'cancelled' && roundWindowActive(view.run, input.now)
  const current = !!view && inWindow && view.state === 'completed'
  const gateway = current && sameRound(view.gateway, view) ? view.gateway : undefined
  const terminal = current && view.terminalCorrelated && sameRound(view.terminal, view) ? view.terminal : undefined
  const external = current && sameRound(view.external, view) ? view.external : undefined
  const manual = (input.mode === 'offline' || current ? (input.manual ?? []) : []).filter(
    (o) =>
      o.source === 'manual_record' &&
      o.id.startsWith('external.') &&
      manualIds.has(o.id.slice(9)) &&
      Number.isFinite(evidenceUtc(o.observedAt)),
  )
  const p =
    input.mode === 'offline'
      ? input.projection
      : current
        ? protectedProjection({ ...view, gateway, terminal, external }, input.now)
        : projectReport()
  const stale = p.alignment === 'expired' || p.alignment === 'invalid_time'
  const status = current && gateway && !stale ? view.networkVerdict : 'unverified'
  const aligned = current && !!terminal && !stale
  const rows = dimensions.map((d): RoundSummaryRow => {
    const row = p.rows.find((i) => i.id === d.id) ?? { ...d, status: 'unknown', entries: [] }
    // The record location distinguishes equal IDs without changing the parsed source.
    const observations: RoundObservation[] =
      d.id === 'external'
        ? [
            ...row.entries.map((o): RoundObservation => (external ? { ...o, recordOrigin: 'server' } : o)),
            ...manual.map((o): RoundObservation => ({ ...o, recordOrigin: 'page' })),
          ]
        : row.entries
    // A passive import may contain unrelated reports. Do not mix their
    // terminal and gateway values in the new three-row presentation.
    const unrelated =
      input.mode === 'offline' &&
      ['different_target_or_run', 'different_window', 'different_environment'].includes(p.alignment)
    const scoped =
      unrelated && isEvidenceSection(d.id) ? observations.filter((o) => !o.id.startsWith('terminal.')) : observations
    const entries = stale && d.id !== 'external' ? [] : sanitize(scoped)
    const flags = d.id === 'external' ? (entries.length ? 'observed' : 'unknown') : stale ? 'unverified' : row.status
    const validity = !entries.length
      ? 'missing'
      : d.id === 'external'
        ? 'record_only'
        : input.mode === 'offline'
          ? 'offline'
          : 'current'
    const showComparisons =
      !stale && d.id === 'terminal' && (!!terminal || entries.some((o) => comparisonIds.some((id) => id === o.id)))
    const issues: string[] = []
    let next = ''
    if (d.id === 'external') {
      issues.push(entries.length ? '独立记录，不影响网络判定。' : '未提供记录。')
    } else if (stale) {
      issues.push('证据时间无效或已过期。')
    } else {
      if (showComparisons) {
        const comparisonEntries = comparisonIds.map((id) => entries.find((o) => o.id === id))
        const unknown = comparisonEntries.filter((item) => item?.observed !== true && item?.observed !== false).length
        if (unknown === 2) issues.push('未获得有效对照。')
        if (unknown) next = '核对本机受信基线、目标与读取权限。'
        comparisonEntries.forEach((item) => {
          if (item && (item.observed === false || item.observed === undefined)) issues.push(observationReason(item))
        })
      }
      for (const item of entries) {
        if (showComparisons && comparisonIds.some((id) => id === item.id)) continue
        if (contradiction(item)) issues.push(observationReason(item))
        else if (
          incomplete(item) &&
          (d.id === 'dns' || d.id === 'system') &&
          (item.id.startsWith('gateway.dns.') ||
            item.id.startsWith('gateway.telemetry.') ||
            item.id === 'terminal.dns.a_ipv4')
        ) {
          const reason = observationReason(item)
          issues.push(
            item.reason === 'uncorrelated' && item.id.startsWith('gateway.')
              ? reason
              : (observationNames[item.id] ?? '此项观察') + '：' + reason,
          )
        }
      }
      if (!entries.length && !showComparisons) {
        issues.push(d.id === 'terminal' && input.mode === 'protected' ? '当前缺少有效终端关联。' : '没有当前可用证据。')
        if (d.id === 'terminal' && input.mode === 'offline') next = d.missing
      }
    }
    if (isEvidenceSection(d.id) && entries.length === 0 && input.mode === 'protected' && view) {
      if (view.state === 'cancelled') issues.push('本轮已撤回。')
      else if (!inWindow) issues.push('本轮已过期或不在有效时间窗口。')
      else if (d.id === 'terminal' && view.terminal && !sameRound(view.terminal, view))
        issues.push('终端记录不属于当前设备或轮次。')
      else if (d.id === 'terminal' && !view.terminalCorrelated) issues.push('终端关联未确认或已撤回。')
    }
    if (unrelated && isEvidenceSection(d.id)) issues.push('设备、环境或时段不同，未合并终端证据。')
    const primary = summarize(row, entries, showComparisons)
    const facts = detailsFor(
      d.id,
      entries,
      input.mode,
      stale ? undefined : gateway,
      stale ? undefined : terminal,
      input.now,
      view?.run.environment === 'synthetic',
    )
    return {
      id: d.id,
      label: d.label,
      status: flags,
      primary,
      compact: isEvidenceSection(d.id)
        ? compactEvidence(d.id, entries, primary)
        : compactPrimary(d.id, primary, facts, input.mode),
      facts,
      sources: [...new Set(entries.map(roundObservationSource))],
      validity,
      reason: [...new Set(issues)].join('；'),
      next,
      entries,
    }
  })
  return {
    mode: input.mode,
    network: { status, label: statusText[status] },
    terminal: { associated: aligned, label: aligned ? '服务端已确认同轮关联' : '未核实终端关联' },
    external: {
      label: rows.find((r) => r.id === 'external')?.entries.length ? '有独立记录，不参与网络结论' : '无外部记录',
    },
    rows,
  }
}

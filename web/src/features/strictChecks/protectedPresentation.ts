import { pairedID, type ProtectedView } from './protectedView'
import { projectReport, type Observation, type Projection } from './viewModel'

export const domainCounters = [
  ['configured_count', '已配置规则数'],
  ['active_count', '已生效规则数'],
  ['verified_denied_count', '本轮实测拒绝数'],
  ['exception_count', '规则例外数'],
] as const

export const observationNames: Record<string, string> = {
  'terminal.proxy.wintun_installed': 'Wintun 安装',
  'terminal.proxy.wintun_enabled': 'Wintun 启用',
  'terminal.proxy.wintun_in_use': 'Wintun 正在使用',
  'terminal.proxy.meta_tun_installed': 'Meta TUN 安装',
  'terminal.proxy.meta_tun_enabled': 'Meta TUN 启用',
  'terminal.proxy.meta_tun_in_use': 'Meta TUN 正在使用',
  'terminal.network.gateway_matches': '默认网关比对',
  'terminal.network.dns_matches': 'DNS 基线比对',
  'terminal.dns.a_ipv4': '终端 DNS 应答',
  'gateway.dns.a_ipv4': '网关 DNS 应答',
  'terminal.dns.fakeip': '终端 Fake-IP',
  'gateway.dns.fakeip': '网关 Fake-IP',
  'terminal.network.ipv6_reachable': '终端 IPv6 可达',
  'terminal.network.ipv6_block_observed': '终端 IPv6 阻断观察',
  'terminal.network.ipv6_no_route': '终端 IPv6 无路由',
  'gateway.egress.ipv6_reachable': '网关 IPv6 可达',
  'gateway.egress.ipv6_no_route': '网关 IPv6 无路由',
  'gateway.egress.ipv6_unexpected': '网关 IPv6 偏离预期',
  'gateway.egress.ipv6_block_observed': '网关 IPv6 阻断观察',
  'terminal.egress.https_ipv4': '终端 HTTPS/TCP 出口',
  'terminal.egress.udp_ipv4': '终端 STUN/UDP 出口',
  'gateway.protection.boot_block': '开机阻断配置',
  'gateway.protection.router_manually_confirmed': '主路由人工确认',
  'gateway.protection.router_fallback_blocked': '直连回退阻断',
  'gateway.protection.lease_remaining_ms': '采样时许可剩余',
  'gateway.protection.active_protocol': '活动协议配置',
  'gateway.protection.drill_age_ms': '距最近一次独立演练（毫秒）',
  'gateway.protection.active_port': '活动端口配置',
  'gateway.telemetry.active_count': '已生效规则数',
  'gateway.protection.mode': '单出口或主备状态',
  'gateway.protection.backup_verified': '备用路径验真',
  'gateway.protection.dual_path_blocked': '双路故障后阻断',
  'gateway.protection.outage_ms': '中断时长（毫秒）',
  'gateway.telemetry.configured_count': '已配置规则数',
  'gateway.telemetry.verified_denied_count': '已实测拒绝数',
  'gateway.telemetry.exception_count': '例外规则数',
  'external.manual_dns': '手填 DNS',
  'external.manual_https': '手填 HTTPS 出口',
  'external.manual_udp': '手填 UDP 出口',
  'external.manual_ipv6': '手填 IPv6',
  'external.manual_timezone': '手填时区',
  'external.manual_language': '手填语言',
  'external.manual_location': '手填定位',
  'external.manual_clock': '手填系统时钟',
  'external.platform_source': '反馈来源',
  'external.platform_date': '反馈日期（UTC）',
  'external.platform_feedback': '平台反馈',
  'terminal.proxy.system_enabled': 'Windows 系统代理',
  'terminal.proxy.clash_running': 'Clash 进程',
  'terminal.proxy.mihomo_running': 'Mihomo 进程',
  'terminal.proxy.pac_configured': 'PAC 配置',
  'terminal.proxy.winhttp_configured': 'WinHTTP 代理配置',
  'terminal.system.location_enabled': '定位开关状态',
  'terminal.system.timezone': '时区',
  'terminal.system.region': '系统地区',
  'terminal.system.language': '系统语言',
  'terminal.system.clock_reference': '时钟参考源',
  'terminal.system.utc_offset_minutes': 'UTC 偏移（分钟）',
  'terminal.system.clock_offset_ms': '钟差估计（毫秒）',
  'terminal.system.clock_uncertainty_ms': '钟差不确定度（毫秒）',
  'gateway.dns.tcp53': 'TCP DNS（53）',
  'gateway.dns.udp53': 'UDP DNS（53）',
  'gateway.dns.doh_via_expected_path': 'DoH 预期路径',
  'gateway.dns.cache_interference': '缓存干扰见证',
  'gateway.dns.first_hop_approved': '首跳路径见证',
  'gateway.egress.expected_ipv4': '预期 IPv4 出口',
  'gateway.egress.https_ipv4': '网关 HTTPS/TCP 出口',
  'gateway.egress.udp_ipv4': '网关 STUN/UDP 出口',
  'gateway.protection.firewall_active': '网关防火墙状态',
  'external.tool': '工具',
  'external.version': '工具版本',
  'external.mode': '记录模式',
  'external.score': '原始得分',
  'external.max_score': '原始满分',
  'external.warnings': '警告数',
  'external.anomalies': '异常数',
}

function observedBoth(rule?: Observation, control?: Observation): boolean {
  return (
    rule?.status === 'passed' && rule.observed === true && control?.status === 'passed' && control.observed === true
  )
}

export function domainPresentation(entries: Observation[]) {
  const found = new Map(entries.map((o) => [o.id, o]))
  const pairs = new Map<string, { id: string; rule?: Observation; control?: Observation }>()
  for (const item of entries) {
    const match = pairedID.exec(item.id)
    const index = match?.[2]
    if (!index) continue
    const pair = pairs.get(index) ?? { id: index }
    if (match?.[1] === 'rule_match') pair.rule = item
    else pair.control = item
    pairs.set(index, pair)
  }
  const counts = domainCounters.map(([key, label]) => ({ key, label, item: found.get('gateway.telemetry.' + key) }))
  const verified = found.get('gateway.telemetry.verified_denied_count')
  const configured = found.get('gateway.telemetry.configured_count')
  const map = [...pairs.values()]
    .sort((a, b) => a.id.localeCompare(b.id))
    .map((pair) => ({
      ...pair,
      conclusion:
        pair.rule?.status === 'failed' || pair.control?.status === 'failed'
          ? '观测冲突或与预期不符'
          : observedBoth(pair.rule, pair.control)
            ? '拒绝与相邻对照均有记录'
            : '缺少成对证据',
    }))
  return {
    counts,
    pairs: map,
    total:
      configured?.status === 'observed' && typeof configured.observed === 'number'
        ? Math.max(configured.observed, map.length)
        : map.length,
    sampled: map.filter(({ rule, control }) =>
      [rule, control].every((o) => o?.status === 'passed' || o?.status === 'failed'),
    ).length,
    hits: map.filter(({ rule }) => rule?.status === 'passed' && rule.observed === true).length,
    limited: verified?.status === 'unknown' && verified.reason === 'unsupported',
    // Export and screen always use the same parsed observation rows. No one
    // rule, external score, or synthetic result promotes the network verdict.
    isDomain: (o: Observation) => /^gateway\.telemetry\./.test(o.id),
  }
}

export function protectedProjection(view: ProtectedView, now: number): Projection {
  const external = view.external?.observations ?? []
  const terminal =
    view.terminalCorrelated &&
    view.terminal?.runId === view.run.runId &&
    view.terminal.targetId === view.run.targetId &&
    view.terminal.environment === view.run.environment
      ? view.terminal
      : undefined
  const p = projectReport(view.gateway, terminal, now, external)
  if (view.terminalCorrelated && p.alignment === 'different_window') p.alignment = 'unverified'
  // projectReport is deliberately cautious for unprotected imported/passive inputs;
  // this separate projection may show the server's actual per-row verdict, never
  // compute an overall pass from those rows. Synthetic labeling is independent.
  if (p.alignment !== 'expired' && p.alignment !== 'invalid_time') {
    for (const row of p.rows) {
      for (const entry of row.entries) {
        const verified = view.gateway?.observations.find((o) => o.id === entry.id)
        if (verified) entry.status = verified.status
      }
      if (row.entries.some((o) => o.status === 'failed')) row.status = 'failed'
      else if (row.entries.length && row.entries.every((o) => o.status === 'passed')) row.status = 'passed'
    }
  }
  return p
}

const reasons: Record<string, string> = {
  value_read: '读取了配置',
  probe_observed: '有一次观测',
  blocking_observed: '记录到阻断',
  not_run: '尚未运行',
  access_denied: '无法读取',
  unsupported: '当前环境不支持',
  timeout: '请求超时',
  uncorrelated: '缺少同设备同轮证据',
  mismatch: '观测与预期不符',
  expired: '证据已过期',
  policy_absent: '未配置规则',
  rule_counters: '当前绑定的规则计数',
  prior_confirmed: '此前批次已核实',
  prior_mismatch: '此前批次不符',
  no_receipt: '尝试过但未收到完整回执',
  policy_not_applicable: '主备模式不适用域名保护',
  manual_entry: '人工记录',
  check_confirmed: '已核对该项',
}
export function observationReason(item: Observation): string {
  const comparison =
    item.id === 'terminal.network.gateway_matches'
      ? '网关对照'
      : item.id === 'terminal.network.dns_matches'
        ? 'DNS 对照'
        : ''
  if (comparison) {
    if (item.observed === false) return comparison + '不符'
    if (item.observed === true) return comparison + '相符'
    if (item.reason === 'access_denied') return comparison + '：无法读取本机受信资料'
    return comparison + '：' + (reasons[item.reason] ?? '没有更多证据')
  }
  if (item.reason === 'not_run' && pairedID.test(item.id)) return '本轮未抽到'
  if (item.reason === 'not_run' && item.id === 'gateway.dns.udp53') return '未启用 UDP 53 检测'
  if (item.reason === 'access_denied' && ['gateway.dns.udp53', 'gateway.dns.tcp53'].includes(item.id))
    return '未授权固定 DNS 目标'
  if (item.reason === 'uncorrelated' && item.id.startsWith('gateway.')) {
    const scope =
      item.id === 'gateway.dns.doh_via_expected_path'
        ? '网关 DoH 路径'
        : item.id === 'gateway.dns.first_hop_approved'
          ? '网关 DNS 首跳'
          : item.id.startsWith('gateway.telemetry.')
            ? '网关域名规则计数'
            : (observationNames[item.id] ?? '此项网关观察')
    const counter = item.id.startsWith('gateway.telemetry.') && observationNames[item.id]
    return scope + '未核实' + (counter ? '（' + counter + '）' : '') + '：缺少该项独立证据'
  }
  return reasons[item.reason] ?? '没有更多证据'
}

export function presentationValue(o: Observation): string {
  if (o.observed === undefined) return '未知'
  if (o.id === 'gateway.protection.active_port') return '已记录（端口已遮盖）'
  if (/(?:ipv4|ip_address)$/.test(o.id)) return '地址已遮盖'
  if (typeof o.observed === 'boolean') return o.observed ? '是' : '否'
  return String(o.observed)
}

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import SwitchRow from '@/views/shared/SwitchRow.vue'
import { transportSummary } from './transportSummary'
import ExternalRecordForm from './ExternalRecordForm.vue'
import RoundSummary from './RoundSummary.vue'
import { roundSummary } from './roundSummary'
import { readTerminalReport } from './readTerminalReport'
import { exportEvidenceRedacted } from './evidenceFacts'
import { projectReport, sourceText, statusText } from './viewModel'
import type { CheckReport, Observation } from './viewModel'

const props = defineProps<{ gateway?: CheckReport }>()
const terminal = ref<CheckReport>()
const error = ref('')
const filters = ref(false)
const busy = ref(false)
let generation = 0
const manual = ref<Observation[]>([])
const formContext = ref(0)
const now = ref(Date.now())
let clock: ReturnType<typeof setInterval> | undefined
onMounted(() => {
  clock = setInterval(() => {
    now.value = Date.now()
  }, 1_000)
})
const report = computed(() => projectReport(props.gateway, terminal.value, now.value, manual.value))
const shown = computed(() =>
  filters.value ? report.value.rows.filter((row) => row.status === 'failed') : report.value.rows,
)
const downloaded = ref(false)
watch(manual, () => {
  downloaded.value = false
})
const summary = computed(() => roundSummary({ mode: 'offline', now: now.value, projection: report.value }))
const alignmentMessage = computed(() => {
  switch (report.value.alignment) {
    case 'different_target_or_run':
      return '设备或轮次不一致。不合并结论。'
    case 'different_window':
      return '终端记录不在本轮时间内。不合并结论。'
    case 'different_environment':
      return '合成与现场记录不能合并。'
    case 'invalid_time':
      return '检测时间异常，无法核实。'
    case 'expired':
      return '检测证据已过期。不用于本轮判断。'
    case 'no_evidence':
      return '未导入目标 Windows 记录。没有同轮网关记录。'
    case 'no_gateway':
      return '没有同轮网关记录。终端出口和设备身份均未核实。'
    case 'no_terminal':
      return '未导入目标 Windows 记录。终端状态未知。'
    default:
      return '编号相同不等于已核实。仍需网关探测记录和设备路由来源验证。'
  }
})
onBeforeUnmount(() => {
  ++generation
  clearInterval(clock)
})

function reset() {
  ++generation
  terminal.value = undefined
  busy.value = false
  error.value = ''
  downloaded.value = false
}
watch(
  () => [props.gateway?.runId, props.gateway?.targetId, props.gateway?.environment, props.gateway?.startedAt],
  () => {
    reset()
    manual.value = []
    formContext.value++
  },
  { flush: 'sync' },
)
async function pick(event: Event) {
  const input = event.currentTarget as HTMLInputElement
  const file = input.files?.[0]
  input.value = ''
  if (!file) return
  reset()
  const current = generation
  busy.value = true
  try {
    const parsed = await readTerminalReport(file)
    if (current === generation) {
      now.value = Date.now()
      terminal.value = parsed
    }
  } catch (err) {
    if (current === generation) error.value = err instanceof Error ? err.message : '无法读取报告。'
  } finally {
    if (current === generation) busy.value = false
  }
}
function download() {
  now.value = Date.now()
  const blob = new Blob([exportEvidenceRedacted(report.value)], { type: 'application/json' })
  const url = URL.createObjectURL(blob)
  const anchor = document.createElement('a')
  anchor.href = url
  anchor.download = 'wayfinder-strict-check-redacted.json'
  anchor.click()
  setTimeout(() => URL.revokeObjectURL(url), 1_000)
  downloaded.value = true
}

const names: Record<string, string> = {
  'terminal.proxy.system_enabled': 'Windows 系统代理已启用',
  'terminal.proxy.pac_configured': '配置了 PAC',
  'terminal.proxy.winhttp_configured': '配置了 WinHTTP 代理',
  'terminal.proxy.clash_running': 'Clash 运行中',
  'terminal.proxy.mihomo_running': 'Mihomo 运行中',
  'terminal.proxy.wintun_installed': '已安装 Wintun',
  'terminal.proxy.wintun_enabled': '已启用 Wintun',
  'terminal.proxy.wintun_in_use': '正在使用 Wintun',
  'terminal.proxy.meta_tun_installed': '已安装 Meta TUN',
  'terminal.proxy.meta_tun_enabled': '已启用 Meta TUN',
  'terminal.proxy.meta_tun_in_use': '正在使用 Meta TUN',
  'terminal.network.gateway_matches': '目标网关匹配',
  'terminal.network.dns_matches': '目标 DNS 匹配',
  'terminal.network.ipv6_address_present': '存在 IPv6 地址',
  'terminal.network.ipv6_default_route_present': '存在 IPv6 默认路由',
  'terminal.network.ipv6_no_route': '终端 IPv6 路由不可用（不是已阻断）',
  'terminal.network.ipv6_block_observed': '终端记录到明确 IPv6 阻断。设备仍待独立核实。',
  'terminal.network.ipv6_reachable': '目标终端 IPv6 可达',
  'terminal.dns.fakeip': '终端发现 Fake-IP',
  'terminal.dns.a_ipv4': '终端 A 记录',
  'terminal.egress.https_ipv4': '终端 HTTPS/TCP 出口',
  'terminal.egress.udp_ipv4': '终端 STUN/UDP 出口',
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
  'gateway.dns.fakeip': '网关发现 Fake-IP',
  'gateway.dns.aaaa_observed': '网关固定出站收到了 AAAA 记录',
  'gateway.dns.first_hop_approved': '独立受控见证：首跳路径符合预期',
  'gateway.dns.cache_interference': '独立受控见证：观察到缓存干扰',
  'gateway.dns.doh_via_expected_path': 'DoH 使用预期路径',
  'gateway.dns.a_ipv4': '网关 A 记录',
  'terminal.dns.aaaa_observed': '终端收到受控 AAAA 应答。未验证 IPv6 连通。',
  'gateway.egress.ipv6_no_route': '已确认：该实例没有 IPv6 路由',
  'gateway.egress.ipv6_block_observed': '已确认：网关观察到阻断',
  'gateway.egress.ipv6_unexpected': 'IPv6 地址与预期不符',
  'gateway.egress.expected_ipv4': '预期出口地址',
  'gateway.egress.https_ipv4': '网关 HTTPS/TCP 出口',
  'gateway.egress.udp_ipv4': '网关 STUN/UDP 出口',
  'gateway.egress.ipv6_reachable': '网关 IPv6 可达',
  'gateway.protection.firewall_active': '防火墙已生效',
  'gateway.protection.boot_block': '开机阻断',
  'gateway.protection.router_manually_confirmed': '主路由已人工确认',
  'gateway.protection.router_fallback_blocked': '直连回退已阻断',
  'gateway.protection.backup_verified': '备用路径验真',
  'gateway.protection.dual_path_blocked': '双路故障后阻断',
  'gateway.protection.lease_remaining_ms': '许可剩余（毫秒）',
  'gateway.protection.outage_ms': '中断时长（毫秒）',
  'gateway.protection.drill_age_ms': '距最近一次独立演练（毫秒）',
  'gateway.protection.active_port': '活动端口',
  'gateway.protection.mode': '主备状态',
  'gateway.protection.active_protocol': '活动协议',
  'gateway.telemetry.configured_count': '已配置规则数',
  'gateway.telemetry.active_count': '已生效规则数',
  'gateway.telemetry.verified_denied_count': '实测拒绝数',
  'gateway.telemetry.exception_count': '例外数',
  'external.tool': '工具',
  'external.version': '工具版本',
  'external.mode': '原始模式',
  'external.score': '原始得分',
  'external.max_score': '原始满分',
  'external.warnings': '警告数',
  'external.anomalies': '异常数',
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
  'external.platform_feedback': '平台反馈记录',
}
const reasons: Record<string, string> = {
  value_read: '读取到配置值',
  probe_observed: '记录了一次探测',
  not_run: '尚未运行',
  access_denied: '权限不足，无法读取',
  unsupported: '环境不支持',
  timeout: '请求超时',
  uncorrelated: '不属于可核实的同设备、同轮证据',
  mismatch: '观测与预期不符',
  expired: '证据已过期',
  policy_absent: '未配置规则',
  rule_counters: '规则计数',
  manual_entry: '人工记录，不参与判定',
  external_report: '外部记录，不参与判定',
  check_confirmed: '已记录检查',
  blocking_observed: '已记录阻断现象',
}
function value(entry: Observation, key: 'observed' | 'expected') {
  const item = entry[key]
  if (entry.id === 'gateway.protection.active_port' && item !== undefined) return '端口已遮盖'
  if (item === undefined) return '无记录'
  if (typeof item === 'boolean') return item ? '是' : '否'
  if (typeof item === 'number') return String(item)
  // Mask addresses even on-screen; no report leaks if printed or screenshotted.
  if (/(?:ipv4|ip_address)$/.test(entry.id)) return '地址已遮盖'
  if (entry.id === 'external.platform_feedback') {
    const feedback: Record<string, string> = { notice: '有提示', restriction: '有限制', none_reported: '未见提示' }
    return feedback[item] ?? '未知'
  }
  return item
}
</script>

<template>
  <section class="strict-check wf-card" aria-label="严格设备统一检测">
    <header>
      <h2>本机离线记录（未关联）</h2>
      <p>只读报告。此页面不启动探测、不改设置，也不切换线路。</p>
      <p>同轮编号不代表关联。文件不会填入受保护结果。</p>
    </header>

    <details class="offline-help">
      <summary>Windows 本机离线报告说明</summary>
      <p>从可信发布来源获取同版本脚本。放在本机可写目录。</p>
      <p>在该目录打开 PowerShell。手动运行：</p>
      <code>{{
        ".\\strict-device-check.ps1 -OfflineReport -ReportPath (Join-Path $PWD.Path 'wayfinder-windows.json')"
      }}</code>
      <p>如有同名报告。请在命令中另用新文件名。不要覆盖原文件。</p>
      <p>选择生成的 JSON。仅在本地读取，不自动执行或上传。</p>
      <p>执行受限时请核对权限，不绕过系统执行策略。</p>
      <p>离线记录未关联设备。不能证实实际经网关或防泄漏。</p>
      <p>系统设置和第三方成绩只作记录。受保护模式仍需原受信文件接收及手动补读。</p>
    </details>

    <section aria-label="检测记录和操作" class="strict-actions">
      <label class="strict-file">
        导入 Windows 检测 JSON
        <input type="file" accept=".json,application/json" :disabled="busy" @change="pick" />
      </label>
      <button v-if="terminal" type="button" class="wf-btn" @click="reset">移除本地记录</button>
      <button type="button" class="wf-btn" @click="download">导出脱敏报告</button>
      <SwitchRow v-model="filters" title="只看异常" />
    </section>
    <p v-if="error" role="alert">{{ error }}</p>
    <p v-if="downloaded" role="status">已请求保存脱敏报告。</p>
    <p role="status">{{ alignmentMessage }}</p>
    <p v-if="terminal && !terminal.observations.length">导入记录没有检测项。</p>
    <p v-if="report.disagreements.length">
      网关与终端的出口观测不一致。请核对
      {{
        report.disagreements.map((transport) => (transport === 'https' ? 'HTTPS/TCP' : 'STUN/UDP')).join('、')
      }}。两份记录的来源尚未核实。
    </p>
    <p v-if="gateway?.environment === 'synthetic' || terminal?.environment === 'synthetic'">
      包含合成证据，仅供隔离测试，不是实机验收。
    </p>
    <p v-if="filters && !shown.length">没有已确认的异常。不代表已通过。</p>

    <RoundSummary :model="summary" :only-failed="filters" :redacted-text="() => exportEvidenceRedacted(report)">
      <template #detail="{ row }">
        <details v-if="row.id === 'egress' && gateway">
          <summary>离线网关出口对照</summary>
          <p>{{ transportSummary(gateway, now) }}</p>
        </details>
        <ExternalRecordForm v-if="row.id === 'external'" :key="formContext" v-model="manual" />
        <details v-if="row.entries.length">
          <summary>查看证据（{{ row.entries.length }}）</summary>
          <dl v-for="(entry, i) in row.entries" :key="entry.id + ':' + i">
            <dt>{{ names[entry.id] ?? '规则或扩展观察' }}</dt>
            <dd>观测：{{ value(entry, 'observed') }}；预期：{{ value(entry, 'expected') }}</dd>
            <dd>{{ sourceText[entry.source] }} · {{ entry.observedAt }} · {{ statusText[entry.status] }}</dd>
            <dd>{{ reasons[entry.reason] ?? '无已识别的原因' }}。</dd>
          </dl>
        </details>
      </template>
    </RoundSummary>
  </section>
</template>

<style scoped>
.strict-check {
  display: grid;
  grid-template-columns: minmax(0, 1fr);
  gap: var(--wf-space-4);
}
.offline-help summary {
  cursor: pointer;
}
.offline-help code {
  display: block;
  white-space: pre-wrap;
  overflow-wrap: anywhere;
  margin-block: 0 0.45rem;
}
.strict-actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--wf-space-3);
}
.strict-file {
  display: grid;
  grid-template-columns: minmax(0, 1fr);
  gap: 0.25rem;
  min-width: 0;
  max-width: 100%;
}
.strict-file input {
  width: 100%;
  min-width: 0;
}
.strict-check {
  overflow-wrap: anywhere;
}
.strict-check h3,
.strict-check p {
  margin-block: 0 0.45rem;
}
.strict-check dl {
  padding-block: 0.4rem;
  margin: 0;
}
.strict-check dt {
  font-weight: 600;
}
.strict-check dd {
  margin: 0.2rem 0 0;
}
@media (max-width: 639px) {
  .offline-help summary,
  .strict-file input::file-selector-button {
    min-height: var(--wf-touch-min);
    padding-block: var(--wf-space-3);
  }
}
</style>

<script setup lang="ts">
import { computed, nextTick, ref, useId, watch } from 'vue'
import WfDialog from '@/components/WfDialog.vue'
import StrictChecksReport from '@/features/strictChecks/StrictChecksReport.vue'
import PassiveGatewaySnapshot from '@/features/strictChecks/PassiveGatewaySnapshot.vue'
import ProtectedChecksPanel from '@/features/strictChecks/ProtectedChecksPanel.vue'
import {
  api,
  type StrictDeviceAction,
  type StrictDeviceState,
  type StrictDeviceStatus,
  type StrictPairProposal,
} from '@/api'
import StrictConnections from './StrictConnections.vue'
import StrictDeviceDialog from './StrictDeviceDialog.vue'
import StrictPairDialog from './StrictPairDialog.vue'
import { useResource } from '@/composables/useResource'
import { formatDateTime, ResourceState, SettingsSection, useAction } from '@/views/shared'
import { showToast } from '@/composables/useToast'
import { pairReason } from '../pairReason'

const devices = useResource((s) => api.strictDevicesList(s), { pollMs: 4000 })
const uid = useId()
const labels: Record<StrictDeviceState, string> = {
  ready: '网关已放行（非终端实测）',
  blocked: '禁止放行',
  paused: '已暂停',
  guardOnly: '仅保留防火墙阻断',
}

const reportOpen = ref(false)
const reportDevice = ref<{ id: string }>()
const reportedRow = computed(() => devices.data.value?.devices.find((row) => row.device.id === reportDevice.value?.id))
function validPairVersion(row: StrictDeviceStatus) {
  const plan = row.device.failover
  return !plan || (plan.version === 1 && Number.isSafeInteger(plan.generation) && plan.generation > 0)
}
function activeRole(row: StrictDeviceStatus) {
  const plan = row.device.failover
  const status = row.failover
  if (
    !plan ||
    !validPairVersion(row) ||
    row.state !== 'ready' ||
    row.device.paused ||
    !row.residentGuard ||
    !status?.active ||
    status.blocked !== false ||
    plan.primary.node === plan.standby.node
  )
    return
  if (status.active === plan.primary.node) return 'primary'
  if (status.active === plan.standby.node) return 'standby'
}
const reportedNode = computed(() => {
  const row = reportedRow.value
  if (!row) return
  if (row.device.failover) return activeRole(row) ? 'pair:' + row.failover?.active : undefined
  return row.device.config.exit.kind + ':' + row.device.config.exit.id
})
const reportedReady = computed(() => {
  const row = reportedRow.value
  return Boolean(
    devices.data.value?.supported &&
    !devices.stale.value &&
    row?.state === 'ready' &&
    reportedNode.value &&
    !row.device.paused &&
    !action.isBusy(row.device.id),
  )
})
// Ignore polling replacement objects when the selected configuration is unchanged.
// Visible settings changes retire the local request context without starting a new one.
const reportContext = computed(() =>
  JSON.stringify([
    reportedRow.value?.device ?? null,
    reportedRow.value?.failover?.active,
    reportedRow.value?.failover?.events?.[0]?.at,
  ]),
)
let reportTrigger: HTMLButtonElement | null = null
watch(reportOpen, async (open) => {
  if (open) return
  await nextTick()
  if (!reportOpen.value && reportTrigger?.isConnected) reportTrigger.focus({ preventScroll: true })
})
function viewReport(row: StrictDeviceStatus, event: MouseEvent) {
  reportTrigger = event.currentTarget instanceof HTMLButtonElement ? event.currentTarget : null
  reportDevice.value = { id: row.device.id }
  reportOpen.value = true
}

const editing = ref<StrictDeviceStatus>()
const editOpen = ref(false)
function edit(row?: StrictDeviceStatus) {
  editing.value = row
  editOpen.value = true
}

const releaseOpen = ref(false)
const removing = ref<StrictDeviceStatus>()
const mac = ref('')
const macMatches = computed(() => mac.value.trim() === removing.value?.device.config.mac)

function confirmRelease(row: StrictDeviceStatus) {
  removing.value = row
  mac.value = ''
  releaseOpen.value = true
}

const pairRow = ref<StrictDeviceStatus>()
function currentPair(row: StrictDeviceStatus) {
  const list = devices.data.value
  const latest = list?.devices.find((item) => item.device.id === row.device.id)
  return list?.supported &&
    list.pairReview &&
    !devices.stale.value &&
    latest &&
    latest.state !== 'guardOnly' &&
    validPairVersion(row) &&
    JSON.stringify(latest.device) === JSON.stringify(row.device)
    ? latest
    : undefined
}
const pairCurrent = computed(() => pairRow.value && currentPair(pairRow.value))

const action = useAction(
  async (row: StrictDeviceStatus, verb: StrictDeviceAction, confirm?: string, proposal?: StrictPairProposal) => {
    const paired = verb.startsWith('pair')
    try {
      return await api.strictDevicesAction(row.device.id, {
        action: verb,
        confirm,
        pair: proposal,
        generation: paired ? row.device.failover?.generation : undefined,
      })
    } finally {
      // A timed-out local approval may still have changed the generation.
      // Keep actions locked until the current list has been read again.
      if (paired) await devices.reload()
    }
  },
  { key: (row) => row.device.id, failure: '操作失败' },
)

async function perform(
  row: StrictDeviceStatus,
  verb: StrictDeviceAction,
  confirmation?: string,
  proposal?: StrictPairProposal,
) {
  if (verb.startsWith('pair')) {
    const latest = currentPair(row)
    if (!latest || action.isBusy(row.device.id)) return
    if (verb === 'pairReview' && latest.device.paused) return
    if (verb === 'pairReturn' && activeRole(latest) !== 'standby') return
  }
  const result = await action.run(row, verb, confirmation, proposal)
  if (result.ok) {
    if (verb.startsWith('pair') && pairRow.value?.device.id === row.device.id) pairRow.value = undefined
    if (verb === 'release') releaseOpen.value = false
    const reply = result.value
    if (verb === 'check' && reply.exitIP) showToast('检测到出口 IP：' + reply.exitIP)
    else showToast(reply.message)
  }
  if (!verb.startsWith('pair')) void devices.reload()
}

function applyPair(verb: 'pairReview' | 'pairWithdraw' | 'pairLeave', proposal?: StrictPairProposal) {
  if (pairRow.value) void perform(pairRow.value, verb, undefined, proposal)
}

function release() {
  if (!removing.value || !macMatches.value) return
  void perform(removing.value, 'release', mac.value.trim())
}

const inspected = ref<StrictDeviceStatus>()
const connectionsOpen = ref(false)
function inspect(row: StrictDeviceStatus) {
  inspected.value = row
  connectionsOpen.value = true
}
</script>

<template>
  <SettingsSection
    title="严格代理设备"
    description="只走指定出口。故障时阻断，不直连。"
    help="普通终端分流不变。先从测试设备开始。"
  >
    <template #actions>
      <button type="button" class="wf-btn wf-btn--primary" :disabled="!devices.data.value?.supported" @click="edit()">
        新增严格设备
      </button>
    </template>
    <details class="wf-card strict-guide">
      <summary>爱快配置与待验证条件</summary>
      <ol>
        <li>在爱快绑定固定 IPv4 和 MAC。为设备分配专用网关和 DNS。</li>
        <li>封锁设备的直接出网。禁用爱快 DNS。阻断替代网关和 IPv6 旁路。</li>
        <li>用备用设备验证旁路被阻断。验证通过后再确认。面板不能读取爱快，也不保存爱快凭据。</li>
      </ol>
      <p>尚未验证：不经过 OpenWrt 的流量。没有爱快和接入层保护时，不能保证防泄漏。</p>
    </details>

    <ResourceState
      :resource="devices"
      loading-label="正在读取严格设备…"
      stale-label="显示的是旧状态，不能视为当前已保护"
    >
      <template #default="{ data, stale }">
        <p v-if="data.message" class="wf-banner wf-banner--warn" role="status">{{ data.message }}</p>
        <p v-if="!data.devices.length" class="wf-secondary">没有配置严格代理设备。</p>
        <div v-else class="wf-table-wrap">
          <table class="wf-table wf-table--cards">
            <thead>
              <tr>
                <th scope="col">设备</th>
                <th scope="col">固定 IP 和网关</th>
                <th scope="col">指定出口</th>
                <th scope="col">防泄漏与在线状态</th>
                <th scope="col">操作</th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="row in data.devices" :key="row.device.id">
                <td data-card="title" data-label="设备">
                  {{ row.device.config.name }}<br /><code>{{ row.device.config.mac }}</code>
                </td>
                <td data-card="meta" data-label="固定 IP 和网关">
                  {{ row.device.config.ip }}<br />{{ row.device.config.gatewayCIDR || '未配置' }}
                </td>
                <td data-label="指定出口">
                  <template v-if="!row.device.failover">
                    {{ row.exitName || row.device.config.exit.id || '未配置' }}
                  </template>
                  <template v-else-if="!stale && activeRole(row)">{{ row.failover?.active }}</template>
                  <template v-if="row.exitIP && !stale && (!row.device.failover || activeRole(row))">
                    <br />{{ row.exitIP }}
                  </template>
                  <div v-if="row.device.failover">
                    {{
                      stale || !activeRole(row)
                        ? '活动线路未核实'
                        : activeRole(row) === 'primary'
                          ? '主线路 · Reality'
                          : '备用线路 · Hysteria2'
                    }}
                    <p v-if="row.failover?.priorConnectionsMayBreak">切换前的连接可能需要重新建立。</p>
                    <details v-if="row.failover?.events?.length">
                      <summary>最近切换与复测</summary>
                      <p v-for="ev in row.failover.events" :key="ev.at">
                        {{ formatDateTime(ev.at) }} · {{ ev.before || '阻断' }} → {{ ev.after || '阻断' }}<br />
                        {{ pairReason(ev.reason) }} · 阻断 {{ ev.blockedMillis }} 毫秒 · 复测{{
                          ev.retest === 'passed' ? '通过' : ev.retest === 'denied' ? '未通过' : '未完成'
                        }}
                        <span v-if="ev.reconnect"> · 请重连</span>
                      </p>
                    </details>
                  </div>
                </td>
                <td data-label="防泄漏与在线状态">
                  <strong>{{ stale ? '状态未核实' : labels[row.state] }}</strong>
                  <div>
                    {{ row.residentGuard && !stale ? '本地防火墙已核验' : '本地防火墙未核验' }}
                  </div>
                  {{ row.online && !stale ? '邻居可达' : '未确认在线' }}<br />
                  <span class="wf-secondary">{{ row.device.failover ? pairReason(row.message) : row.message }}</span>
                  <details v-if="!stale && row.state === 'ready' && row.domainStats">
                    <summary>本次内核运行期间已观察 {{ row.domainStats.total }} 次域名拦截</summary>
                    <p v-if="!row.domainStats.hits.length">尚未收到真实设备的拦截事件。</p>
                    <p v-for="hit in row.domainStats.hits" :key="hit.ruleId">
                      规则 #{{ hit.ruleId }} · {{ hit.count }} 次 · 最近 {{ formatDateTime(hit.lastHit) }}
                    </p>
                    <p class="wf-secondary">仅计入内核送达的真实拦截。重启后清零，不含规则试测。</p>
                  </details>
                </td>
                <td data-label="操作">
                  <div class="strict-actions">
                    <button type="button" class="wf-btn" aria-haspopup="dialog" @click="viewReport(row, $event)">
                      统一检测
                    </button>
                    <template v-if="row.state !== 'guardOnly'">
                      <button
                        v-if="data.pairReview"
                        type="button"
                        class="wf-btn"
                        :disabled="stale || !data.supported || !validPairVersion(row) || action.isBusy(row.device.id)"
                        @click="pairRow = row"
                      >
                        同出口主备
                      </button>
                      <button
                        v-if="data.pairReview && activeRole(row) === 'standby'"
                        type="button"
                        class="wf-btn"
                        :disabled="stale || !data.supported || action.isBusy(row.device.id)"
                        @click="perform(row, 'pairReturn')"
                      >
                        申请本机确认回切
                      </button>
                      <button
                        type="button"
                        class="wf-btn"
                        :disabled="!data.supported || action.isBusy(row.device.id)"
                        @click="edit(row)"
                      >
                        切换出口 / 设置
                      </button>
                      <button
                        type="button"
                        class="wf-btn"
                        :disabled="!data.supported || action.isBusy(row.device.id)"
                        @click="perform(row, row.device.paused ? 'resume' : 'pause')"
                      >
                        {{ row.device.paused ? '恢复联网' : '暂停联网' }}
                      </button>
                      <button
                        v-if="!row.device.failover"
                        type="button"
                        class="wf-btn"
                        :disabled="row.state !== 'ready' || stale || action.isBusy(row.device.id)"
                        @click="perform(row, 'check')"
                      >
                        检测出口
                      </button>
                      <button type="button" class="wf-btn" @click="inspect(row)">查看连接</button>
                    </template>
                    <button
                      type="button"
                      class="wf-btn wf-btn--danger"
                      :disabled="!data.supported || action.isBusy(row.device.id)"
                      @click="confirmRelease(row)"
                    >
                      解除保护
                    </button>
                  </div>
                </td>
              </tr>
            </tbody>
          </table>
        </div>
      </template>
    </ResourceState>

    <StrictPairDialog
      v-if="pairRow"
      :row="pairRow"
      :current="!!pairCurrent"
      :busy="action.isBusy(pairRow.device.id)"
      @apply="applyPair"
      @close="pairRow = undefined"
    />
    <WfDialog
      v-if="reportOpen && reportDevice"
      v-model:open="reportOpen"
      title="统一检测"
      width="min(56rem, calc(100vw - 24px))"
    >
      <ProtectedChecksPanel
        :key="'protected-' + reportDevice.id"
        :device-id="reportDevice.id"
        :context="reportContext"
        :expected-node="reportedNode"
        :ready="reportedReady"
      />
      <PassiveGatewaySnapshot
        :key="'gateway-' + reportDevice.id"
        :device-id="reportDevice.id"
        :context="JSON.stringify([reportContext, reportedRow?.state, reportedRow?.residentGuard, devices.stale.value])"
      />
      <details class="wf-card wf-stack">
        <summary><h3>离线报告查看器（未关联设备）</h3></summary>
        <p class="wf-secondary">只在本机查看文件。导入不会绑定所选设备。</p>
        <StrictChecksReport :key="'offline-' + reportDevice.id" />
      </details>
      <template #footer>
        <button type="button" class="wf-btn" @click="reportOpen = false">关闭报告</button>
      </template>
    </WfDialog>

    <StrictDeviceDialog v-if="editOpen" :editing="editing" @close="editOpen = false" @reload="devices.reload()" />
    <WfDialog v-if="releaseOpen" v-model:open="releaseOpen" title="解除严格代理保护">
      <p>设备可能恢复直连。爱快设置不变。如要解除保护，请输入设备 MAC：</p>
      <code>{{ removing?.device.config.mac }}</code>
      <div class="wf-field">
        <label :for="uid + '-mac-check'">确认设备 MAC</label>
        <input :id="uid + '-mac-check'" v-model="mac" class="wf-input" autocomplete="off" />
      </div>
      <template #footer>
        <button type="button" class="wf-btn" @click="releaseOpen = false">取消</button>
        <button
          type="button"
          class="wf-btn wf-btn--danger"
          :disabled="!macMatches || action.busy.value"
          @click="release"
        >
          确认解除保护
        </button>
      </template>
    </WfDialog>

    <WfDialog
      v-if="connectionsOpen"
      v-model:open="connectionsOpen"
      :title="'独立连接：' + (inspected?.device.config.name ?? '')"
    >
      <StrictConnections v-if="inspected" :key="inspected.device.id" :device-id="inspected.device.id" />
    </WfDialog>
  </SettingsSection>
</template>

<style scoped>
.strict-guide {
  padding: var(--wf-space-3);
  margin-bottom: var(--wf-space-3);
}
summary {
  cursor: pointer;
}
.strict-actions {
  display: flex;
  flex-wrap: wrap;
  gap: var(--wf-space-1);
}
@media (max-width: 639px) {
  summary {
    min-height: var(--wf-touch-min);
    padding-block: var(--wf-space-3);
  }
}
</style>

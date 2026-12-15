<script setup lang="ts">
import { computed, ref, useId } from 'vue'
import WfDialog from '@/components/WfDialog.vue'
import {
  api,
  type MemberRef,
  type StrictDeviceAction,
  type StrictDeviceChange,
  type StrictDeviceConnection,
  type StrictDeviceInput,
  type StrictDeviceState,
  type StrictDeviceStatus,
  type StrictKeyCheck,
} from '@/api'
import { useResource } from '@/composables/useResource'
import { describeError, MemberRefPicker, ResourceState, SettingsSection, useAction } from '@/views/shared'
import { showToast } from '@/composables/useToast'

const devices = useResource((s) => api.strictDevicesList(s), { pollMs: 4000 })
const uid = useId()
const labels: Record<StrictDeviceState, string> = {
  ready: '出口已验证',
  blocked: '禁止放行',
  paused: '已暂停',
  guardOnly: '仅保留防火墙阻断',
}

const editing = ref<StrictDeviceStatus>()
const editOpen = ref(false)
const editError = ref('')
const fields = ref({
  name: '',
  ip: '',
  mac: '',
  interface: 'br-lan',
  gatewayCIDR: '',
  upstream: '',
  keyCheck: 'verify' as StrictKeyCheck,
  upstreamConfirmed: false,
})
const exit = ref<MemberRef>()
const formId = uid + '-form'

function edit(row?: StrictDeviceStatus) {
  editing.value = row
  const cfg = row?.device.config
  fields.value = {
    name: cfg?.name ?? '',
    ip: cfg?.ip ?? '',
    mac: cfg?.mac ?? '',
    interface: cfg?.interface ?? 'br-lan',
    gatewayCIDR: cfg?.gatewayCIDR ?? '',
    upstream: cfg?.upstream ?? '',
    keyCheck: cfg?.keyCheck ?? 'verify',
    upstreamConfirmed: cfg?.upstreamConfirmed ?? false,
  }
  exit.value = cfg?.exit
  editError.value = ''
  editOpen.value = true
}

const save = useAction(
  (body: StrictDeviceInput) => {
    if (!editing.value) return api.strictDevicesCreate(body)
    const change: StrictDeviceChange = {
      name: body.name,
      exit: body.exit,
      keyCheck: body.keyCheck,
      upstreamConfirmed: body.upstreamConfirmed,
    }
    return api.strictDevicesUpdate(editing.value.device.id, change)
  },
  { failure: false },
)

async function submit() {
  if (!exit.value) {
    editError.value = '请选择固定节点或固定链式代理。'
    return
  }
  editError.value = ''
  const result = await save.run({ ...fields.value, exit: exit.value })
  void devices.reload()
  if (result.ok) {
    editOpen.value = false
    showToast('已保存。通过指定出口检查前保持阻断。')
  } else if (result.error.code !== 'aborted') {
    editError.value = describeError(result.error)
  }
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

const action = useAction(
  (row: StrictDeviceStatus, verb: StrictDeviceAction, confirm?: string) =>
    api.strictDevicesAction(row.device.id, { action: verb, confirm }),
  { key: (row) => row.device.id, failure: '操作失败' },
)

async function perform(row: StrictDeviceStatus, verb: StrictDeviceAction, confirmation?: string) {
  const result = await action.run(row, verb, confirmation)
  if (result.ok) {
    if (verb === 'release') releaseOpen.value = false
    const reply = result.value
    if (verb === 'check' && reply.exitIP) showToast('检测到出口 IP：' + reply.exitIP)
    else showToast(reply.message)
  }
  void devices.reload()
}

function release() {
  if (!removing.value || !macMatches.value) return
  void perform(removing.value, 'release', mac.value.trim())
}

const inspected = ref<StrictDeviceStatus>()
const connectionsOpen = ref(false)
const records = ref<StrictDeviceConnection[]>()
const connectionsError = ref('')
let inspectorRequest = 0

async function inspect(row: StrictDeviceStatus) {
  const request = ++inspectorRequest
  inspected.value = row
  connectionsOpen.value = true
  records.value = undefined
  connectionsError.value = ''
  try {
    const data = await api.strictDevicesConnections(row.device.id)
    if (request === inspectorRequest) records.value = data
  } catch (err) {
    if (request === inspectorRequest) connectionsError.value = describeError(err)
  }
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
                  {{ row.exitName || row.device.config.exit.id || '未配置' }}
                  <template v-if="row.exitIP"><br />{{ row.exitIP }}</template>
                </td>
                <td data-label="防泄漏与在线状态">
                  <strong>{{ stale ? '状态未核实' : labels[row.state] }}</strong>
                  <div>
                    {{ row.residentGuard && !stale ? '本地防火墙已核验' : '本地防火墙未核验' }}
                  </div>
                  {{ row.online && !stale ? '邻居可达' : '未确认在线' }}<br />
                  <span class="wf-secondary">{{ row.message }}</span>
                </td>
                <td data-label="操作">
                  <div class="strict-actions">
                    <template v-if="row.state !== 'guardOnly'">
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

    <WfDialog v-if="editOpen" v-model:open="editOpen" :title="editing ? '修改严格代理设置' : '新增严格设备'">
      <form :id="formId" class="wf-stack" @submit.prevent="submit">
        <div class="wf-field">
          <label :for="uid + '-name'">设备名称</label>
          <input :id="uid + '-name'" v-model="fields.name" class="wf-input" maxlength="64" required />
        </div>
        <div class="wf-field">
          <label :for="uid + '-ip'">固定 IPv4</label>
          <input
            :id="uid + '-ip'"
            v-model="fields.ip"
            class="wf-input"
            placeholder="10.23.45.20"
            :disabled="Boolean(editing)"
            required
          />
        </div>
        <div class="wf-field">
          <label :for="uid + '-mac'">固定 MAC</label>
          <input
            :id="uid + '-mac'"
            v-model="fields.mac"
            class="wf-input"
            placeholder="02:00:00:00:00:20"
            :disabled="Boolean(editing)"
            required
          />
        </div>
        <div class="wf-field">
          <label :for="uid + '-interface'">OpenWrt LAN 接口</label>
          <input
            :id="uid + '-interface'"
            v-model="fields.interface"
            class="wf-input"
            :disabled="Boolean(editing)"
            required
          />
        </div>
        <div class="wf-field">
          <label :for="uid + '-gatewayCIDR'">设备专用网关与前缀</label>
          <input
            :id="uid + '-gatewayCIDR'"
            v-model="fields.gatewayCIDR"
            class="wf-input"
            placeholder="10.23.45.253/24"
            :disabled="Boolean(editing)"
            required
          />
        </div>
        <div class="wf-field">
          <label :for="uid + '-upstream'">爱快网关 IPv4</label>
          <input
            :id="uid + '-upstream'"
            v-model="fields.upstream"
            class="wf-input"
            placeholder="10.23.45.1"
            :disabled="Boolean(editing)"
            required
          />
        </div>
        <MemberRefPicker
          v-model="exit"
          label="严格出口"
          :kinds="['node', 'chain']"
          hint="不允许直连或可回退的节点组。"
        />
        <div class="wf-field">
          <label :for="uid + '-keyCheck'">公钥校验方式</label>
          <select :id="uid + '-keyCheck'" v-model="fields.keyCheck" class="wf-input">
            <option value="verify">标准加密与身份校验</option>
            <option value="pinned">要求每一跳有固定公钥</option>
          </select>
        </div>
        <label><input v-model="fields.upstreamConfirmed" type="checkbox" />我已手动验证爱快和接入层的防绕行。</label>
        <p v-if="editError" class="wf-banner wf-banner--danger" role="alert">{{ editError }}</p>
      </form>
      <template #footer>
        <button type="button" class="wf-btn" @click="editOpen = false">取消</button>
        <button type="submit" :form="formId" class="wf-btn wf-btn--primary" :disabled="save.busy.value">保存</button>
      </template>
    </WfDialog>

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
      <p v-if="connectionsError" class="wf-banner wf-banner--danger" role="alert">{{ connectionsError }}</p>
      <p v-else-if="!records">正在读取连接…</p>
      <p v-else-if="!records.length">没有读到活跃连接。</p>
      <ul v-else>
        <li v-for="(c, i) in records" :key="i">
          {{ c.network.toUpperCase() }} {{ c.host || c.ip }}:{{ c.port }} · 上传 {{ c.upload }} B / 下载
          {{ c.download }} B
        </li>
      </ul>
    </WfDialog>
  </SettingsSection>
</template>

<style scoped>
.strict-guide {
  padding: var(--wf-space-3);
  margin-bottom: var(--wf-space-3);
}
.strict-guide > summary {
  cursor: pointer;
}
.strict-actions {
  display: flex;
  flex-wrap: wrap;
  gap: var(--wf-space-1);
}
</style>

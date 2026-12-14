<!--
  内核设置(/settings/kernel):运行状态、启停与部署、冲突检测、内核运行参数、透明代理、测速设置与配置预览。
  kernel.state / tproxy.degraded 事件到达时重新读取运行状态;settings.changed 时重新读取各项设置与配置预览。
  跨页读取 DNS 设置(dnsGet)与目标分流设置(routingGet),交给透明代理表单做事先核对。
-->
<script setup lang="ts">
import { ref } from 'vue'
import { api, type KernelStatus } from '@/api'
import { useResource } from '@/composables/useResource'
import { ConfirmDialog, useApplyToasts, useEvents } from '@/views/shared'
import KernelConfigPreview from './components/KernelConfigPreview.vue'
import KernelConflicts from './components/KernelConflicts.vue'
import KernelOperations from './components/KernelOperations.vue'
import KernelSettingsForm from './components/KernelSettingsForm.vue'
import KernelStatusPanel from './components/KernelStatusPanel.vue'
import ProbeSettingsForm from './components/ProbeSettingsForm.vue'
import TproxyForm from './components/TproxyForm.vue'

useApplyToasts()

const status = useResource((s) => api.kernelStatus(s))
const conflicts = useResource((s) => api.kernelConflicts(s))
const settings = useResource((s) => api.kernelSettingsGet(s))
const tproxy = useResource((s) => api.tproxyGet(s))
const probe = useResource((s) => api.probeSettingsGet(s))
const config = useResource((s) => api.kernelConfig(s))
// 跨页读取:DNS 设置(FakeIP、DNS 劫持)与目标分流的入口模式,透明代理表单据此事先核对并拦下保存
// (TUN 地址与 FakeIP 段重叠;白名单入口时开启透明代理要 FakeIP 与 DNS 劫持)。
const dns = useResource((s) => api.dnsGet(s))
const routing = useResource((s) => api.routingGet(s))

const reloadStatus = () => void status.reload()
const reloadSettings = () => {
  void settings.reload()
  void tproxy.reload()
  void probe.reload()
  void config.reload()
  void dns.reload()
  void routing.reload()
}

const events = useEvents(['kernel.state', 'tproxy.degraded'], reloadStatus, { onReconnect: reloadStatus })
useEvents('settings.changed', reloadSettings, { onReconnect: reloadSettings })

/** 启停操作进行中(暂停开机自启开关)。 */
const operating = ref(false)

function afterOperation() {
  void status.reload()
  void conflicts.reload()
  void settings.reload()
  void config.reload()
}

function afterAutostart(next: KernelStatus) {
  status.data.value = next
  void settings.reload()
}

function afterSave() {
  void status.reload()
  void config.reload()
}
</script>

<template>
  <div class="wf-stack">
    <KernelStatusPanel
      :resource="status"
      :events-error="events.error.value"
      :operating="operating"
      @autostart-changed="afterAutostart"
    />
    <KernelOperations v-model:busy="operating" :state="status.data.value?.state" @done="afterOperation" />
    <KernelConflicts :resource="conflicts" />
    <KernelSettingsForm :resource="settings" :autostart="status.data.value?.autostart" @saved="afterSave" />
    <TproxyForm
      :resource="tproxy"
      :fakeip="dns.data.value?.fakeip"
      :hijack="dns.data.value?.hijack"
      :entry-mode="routing.data.value?.entryMode"
      @saved="afterSave"
    />
    <ProbeSettingsForm :resource="probe" :capabilities="status.data.value?.capabilities" @saved="afterSave" />
    <KernelConfigPreview :resource="config" />
    <ConfirmDialog />
  </div>
</template>

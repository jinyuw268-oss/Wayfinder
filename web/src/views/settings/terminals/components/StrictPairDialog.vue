<script setup lang="ts">
import { computed } from 'vue'
import WfDialog from '@/components/WfDialog.vue'
import type { MemberRef, StrictDeviceStatus, StrictPairProposal } from '@/api'
import { MemberRefPicker, SwitchRow, useCloseGuard, useDraft } from '@/views/shared'

const props = defineProps<{ row: StrictDeviceStatus; current: boolean; busy: boolean }>()
const emit = defineEmits<{
  close: []
  apply: [verb: 'pairReview' | 'pairWithdraw' | 'pairLeave', proposal?: StrictPairProposal]
}>()

type Draft = Omit<StrictPairProposal, 'primary' | 'standby'> & { primary?: MemberRef; standby?: MemberRef }
const { failover: plan, config } = props.row.device
const initial: Draft = {
  primary: plan ? { kind: 'node', id: plan.primary.node } : config.exit.kind === 'node' ? config.exit : undefined,
  standby: plan ? { kind: 'node', id: plan.standby.node } : undefined,
  approvedIPv4: plan?.approvedIPv4 ?? '',
  primaryPort: plan?.primary.port ?? 443,
  standbyPort: plan?.standby.port ?? 443,
  failures: plan?.failures || 2,
  recoveries: plan?.recoveries || 3,
  stableSeconds: plan?.stableSeconds || 60,
  autoReturn: plan?.autoReturn ?? false,
}
const { form: pairDraft, dirty } = useDraft(() => initial)
const { open, onCancel, onClose, request } = useCloseGuard({
  dirty,
  busy: () => props.busy,
  close: () => emit('close'),
})
const pairReviewReady = computed(() => {
  const d = pairDraft.value
  return (
    props.current &&
    !props.row.device.paused &&
    !props.busy &&
    !!d?.primary?.id &&
    !!d.standby?.id &&
    d.primary.id !== d.standby.id
  )
})
function requestPair() {
  const d = pairDraft.value
  if (!pairReviewReady.value || !d?.primary?.id || !d.standby?.id) return
  emit('apply', 'pairReview', { ...d, primary: d.primary.id, standby: d.standby.id })
}
</script>

<template>
  <WfDialog v-model:open="open" :title="'同出口主备 · ' + row.device.config.name" @cancel="onCancel" @close="onClose">
    <form v-if="pairDraft" class="wf-stack" @submit.prevent="requestPair">
      <p>
        两条线路须使用同一公网服务器。端口必须与节点定义一致。提交后，请使用路由器的受信终端。核对完整配置后再确认。
      </p>
      <div class="wf-stack" :inert="busy">
        <MemberRefPicker v-model="pairDraft.primary" label="主线路 · VLESS Reality" :kinds="['node']" />
        <label>
          主线路 TCP 端口
          <input v-model.number="pairDraft.primaryPort" type="number" min="1" max="65535" required class="wf-input" />
        </label>
        <MemberRefPicker v-model="pairDraft.standby" label="备用线路 · Hysteria2" :kinds="['node']" />
        <label>
          备用线路 UDP 端口
          <input v-model.number="pairDraft.standbyPort" type="number" min="1" max="65535" required class="wf-input" />
        </label>
        <label>
          预期出口 IPv4
          <input v-model.trim="pairDraft.approvedIPv4" class="wf-input" maxlength="15" required />
        </label>
        <label>
          连续失败次数
          <input v-model.number="pairDraft.failures" type="number" min="2" max="10" required class="wf-input" />
        </label>
        <SwitchRow v-model="pairDraft.autoReturn" title="主线路恢复稳定后自动回切" />
        <label>
          连续恢复次数
          <input v-model.number="pairDraft.recoveries" type="number" min="3" max="20" required class="wf-input" />
        </label>
        <label>
          稳定时长（秒）
          <input v-model.number="pairDraft.stableSeconds" type="number" min="60" max="3600" required class="wf-input" />
        </label>
      </div>
      <p>撤回将暂停联网并保留方案。退出主备会清除方案并保持暂停。主备暂停、修改或服务重启后需重新批准。</p>
      <p v-if="row.device.paused">请先恢复设备，再申请主备批准。</p>
      <p v-if="busy" role="status">等待本机确认与保护状态复核…</p>
      <p v-else-if="!current" role="alert">主备配置已变更或无法核实。请关闭后重新核对。</p>
      <div class="wf-row">
        <button type="submit" class="wf-btn wf-btn--primary" :disabled="!pairReviewReady">申请本机批准</button>
        <template v-if="row.device.failover">
          <button type="button" class="wf-btn" :disabled="!current || busy" @click="emit('apply', 'pairWithdraw')">
            撤回批准
          </button>
          <button type="button" class="wf-btn" :disabled="!current || busy" @click="emit('apply', 'pairLeave')">
            退出主备
          </button>
        </template>
        <button type="button" class="wf-btn" :disabled="busy" @click="request()">关闭</button>
      </div>
    </form>
  </WfDialog>
</template>

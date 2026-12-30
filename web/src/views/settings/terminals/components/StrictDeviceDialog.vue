<script setup lang="ts">
import { ref, useId } from 'vue'
import WfDialog from '@/components/WfDialog.vue'
import { api, type StrictDeviceInput, type StrictDeviceStatus } from '@/api'
import { showToast } from '@/composables/useToast'
import { describeError, MemberRefPicker, SwitchRow, useAction, useCloseGuard, useDraft } from '@/views/shared'

const props = defineProps<{ editing?: StrictDeviceStatus }>()
const emit = defineEmits<{ close: []; reload: [] }>()
const uid = useId()
const formId = uid + '-form'
const editError = ref('')
type Draft = Omit<StrictDeviceInput, 'exit'> & Partial<Pick<StrictDeviceInput, 'exit'>>
const initial: Draft = props.editing?.device.config ?? {
  name: '',
  ip: '',
  mac: '',
  interface: 'br-lan',
  gatewayCIDR: '',
  upstream: '',
  keyCheck: 'verify',
  upstreamConfirmed: false,
}
const { form: fields, dirty } = useDraft(() => initial)
const save = useAction(
  (body: StrictDeviceInput) => {
    if (!props.editing) return api.strictDevicesCreate(body)
    const { name, exit, keyCheck, upstreamConfirmed } = body
    return api.strictDevicesUpdate(props.editing.device.id, { name, exit, keyCheck, upstreamConfirmed })
  },
  { failure: false },
)
const { open, onCancel, onClose, request } = useCloseGuard({ dirty, busy: save.busy, close: () => emit('close') })

async function submit() {
  if (save.busy.value) return
  const draft = fields.value
  if (!draft?.exit) {
    editError.value = '请选择固定节点或固定链式代理。'
    return
  }
  editError.value = ''
  const result = await save.run({ ...draft, exit: draft.exit })
  emit('reload')
  if (result.ok) {
    emit('close')
    showToast('已保存。通过指定出口检查前保持阻断。')
  } else if (result.error.code !== 'aborted') {
    editError.value = describeError(result.error)
  }
}
</script>

<template>
  <WfDialog
    v-model:open="open"
    :title="editing ? '修改严格代理设置' : '新增严格设备'"
    @cancel="onCancel"
    @close="onClose"
  >
    <form v-if="fields" :id="formId" :inert="save.busy.value" class="wf-stack" @submit.prevent="submit">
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
        v-model="fields.exit"
        label="严格出口"
        :kinds="['node', 'chain']"
        hint="不允许直连或可回退的节点组。"
      />
      <div class="wf-field">
        <label :for="uid + '-keyCheck'">公钥校验方式</label>
        <select :id="uid + '-keyCheck'" v-model="fields.keyCheck" class="wf-select">
          <option value="verify">标准加密与身份校验</option>
          <option value="pinned">要求每一跳有固定公钥</option>
        </select>
      </div>
      <SwitchRow v-model="fields.upstreamConfirmed" title="我已手动验证爱快和接入层的防绕行。" />
      <p v-if="editError" class="wf-banner wf-banner--danger" role="alert">{{ editError }}</p>
    </form>
    <template #footer>
      <button type="button" class="wf-btn" :disabled="save.busy.value" @click="request()">取消</button>
      <button type="submit" :form="formId" class="wf-btn wf-btn--primary" :disabled="save.busy.value">保存</button>
    </template>
  </WfDialog>
</template>

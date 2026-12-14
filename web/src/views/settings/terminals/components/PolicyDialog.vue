<!-- 新增 / 编辑终端策略:名称、启用、识别条件(IP / 网段、MAC、主机名)、动作与出口;提交交给页面执行,失败原因显示在对话框里;有未保存的修改时关闭前先确认,保存中不关闭。 -->
<script setup lang="ts">
import { computed, onMounted, reactive, ref, useId, watch } from 'vue'
import WfDialog from '@/components/WfDialog.vue'
import { api, terminalModeValues, type LanClient, type MemberRef, type TerminalMode, type TerminalPolicy } from '@/api'
import { terminalMode } from '@/styles/semantic'
import {
  ChoiceCards,
  GuideHint,
  LinesInput,
  MemberRefPicker,
  SwitchRow,
  refKey,
  useCloseGuard,
  validateHostname,
  validateIpOrCidr,
  validateMac,
  type FieldErrors,
} from '@/views/shared'
import { normalizeTerminalMatch, type PolicyPrefill } from '../terminal'
import { ipv4OnlyHint, replaceableMac } from '../policyHint'

const props = defineProps<{
  /** 要编辑的策略;不给表示新增。 */
  policy?: TerminalPolicy
  /** 新增时预填的内容(从局域网终端表发起)。 */
  prefill?: PolicyPrefill
  saving: boolean
  /** 上一次提交失败的原因。 */
  error?: string
  /** 上一次提交失败时后端指出的出错字段(页面的 useFieldErrors);标到对应的字段下方,表单一改就不再标。 */
  fields?: FieldErrors
}>()
const emit = defineEmits<{ submit: [policy: TerminalPolicy]; close: [] }>()

const uid = useId()
const formId = `${uid}-form`
const nameId = `${uid}-name`
const src = props.policy
const pre = props.prefill
const form = reactive({
  name: src?.name ?? pre?.name ?? '',
  enabled: src?.enabled ?? true,
  ips: [...(src?.match.ips ?? pre?.ips ?? [])],
  macs: [...(src?.match.macs ?? pre?.macs ?? [])],
  names: [...(src?.match.names ?? [])],
  mode: src?.mode ?? ('exit' as TerminalMode),
  exit: src?.exit ? { ...src.exit } : (undefined as MemberRef | undefined),
})
const modeDesc: Record<TerminalMode, string> = {
  direct: '不走代理。',
  exit: '全部流量经所选出口。',
  reject: '拒绝这台终端的流量。',
}
const modeOptions = terminalModeValues.map((m) => ({
  value: m,
  title: terminalMode[m].label,
  desc: modeDesc[m],
}))
/** 点过提交后才显示必填类错误;逐行格式错误由 LinesInput 随输入显示。 */
const tried = ref(false)
const clients = ref<Pick<LanClient, 'ip' | 'mac'>[]>([])
const showIpv4 = computed(() => ipv4OnlyHint(form.ips, form.macs))
const swapMac = computed(() => replaceableMac(form.ips, form.macs, clients.value))
onMounted(() => {
  void api.lanClients().then(
    (page) => {
      clients.value = page
    },
    () => {
      clients.value = []
    },
  )
})

function useMac() {
  const mac = swapMac.value
  if (!mac) return
  const exact = form.ips.map((s) => s.trim()).filter((s) => s !== '' && !s.includes('/'))
  const ip = exact.length === 1 ? exact[0] : undefined
  if (!ip) return
  form.ips = form.ips.filter((s) => s.trim() !== ip)
  if (!form.macs.some((s) => s.trim().toLowerCase() === mac.toLowerCase())) form.macs.push(mac)
}

watch(form, () => props.fields?.clear())

const nameError = computed(
  () => (tried.value && !form.name.trim() ? '请填写名称。' : undefined) ?? props.fields?.at('name'),
)
const noCondition = computed(() => form.ips.length + form.macs.length + form.names.length === 0)
const badLines = computed(
  () =>
    form.ips.some((v) => validateIpOrCidr(v)) ||
    form.macs.some((v) => validateMac(v)) ||
    form.names.some((v) => validateHostname(v)),
)
const exitError = computed(
  () => (tried.value && form.mode === 'exit' && !form.exit ? '请选择出口。' : undefined) ?? props.fields?.at('exit'),
)

/** 后端指出某组识别条件有问题(如 match.macs[1]):带上那一行的内容,便于在文本框里找到;指不出行时只给原因。 */
function matchError(key: 'ips' | 'macs' | 'names'): string | undefined {
  const f = props.fields
  const reason = f?.at(`match.${key}`)
  if (!f || !reason) return undefined
  const line = form[key].find((_, i) => f.at(`match.${key}[${i}]`))
  return line ? `「${line}」：${reason}` : reason
}

/** 表单按提交内容的规范写法(出口只在「经指定出口」时计入),与打开时比较,判断有没有未保存的修改。 */
function formKey(): string {
  const match = normalizeTerminalMatch({ ips: form.ips, macs: form.macs, names: form.names })
  const exit = form.mode === 'exit' ? refKey(form.exit) : ''
  return JSON.stringify([form.name.trim(), form.enabled, match, form.mode, exit])
}
const initialKey = formKey()
const dirty = computed(() => formKey() !== initialKey)
const { open, onCancel, onClose, request } = useCloseGuard({
  dirty,
  busy: () => props.saving,
  close: () => emit('close'),
})

function submit() {
  tried.value = true
  const name = form.name.trim()
  if (props.saving || !name || noCondition.value || badLines.value) return
  if (form.mode === 'exit' && !form.exit) return
  const body: TerminalPolicy = {
    // 新增时 id 留空,由后端分配。
    id: src?.id ?? '',
    name,
    enabled: form.enabled,
    match: normalizeTerminalMatch({ ips: form.ips, macs: form.macs, names: form.names }),
    mode: form.mode,
  }
  if (form.mode === 'exit' && form.exit) body.exit = { ...form.exit }
  emit('submit', body)
}
</script>

<template>
  <WfDialog
    v-model:open="open"
    :title="policy ? '编辑终端策略' : '新增终端策略'"
    width="min(720px, calc(100vw - 32px))"
    @cancel="onCancel"
    @close="onClose"
  >
    <form :id="formId" class="policy-form" novalidate @submit.prevent="submit">
      <p v-if="prefill?.note" class="wf-banner">{{ prefill.note }}</p>

      <div class="wf-field">
        <label :for="nameId" class="wf-field__label">名称</label>
        <input
          :id="nameId"
          v-model="form.name"
          type="text"
          class="wf-input"
          autocomplete="off"
          autofocus
          :aria-invalid="nameError ? 'true' : undefined"
          :aria-describedby="nameError ? `${nameId}-error` : undefined"
        />
        <p v-if="nameError" :id="`${nameId}-error`" class="wf-field__error">{{ nameError }}</p>
      </div>
      <SwitchRow v-model="form.enabled" title="启用" description="停用的策略保留在列表里，但不参与匹配。" />

      <fieldset class="policy-form__group">
        <legend class="policy-form__legend">识别条件</legend>
        <p class="wf-field__hint">任一条命中即可。一行一个。</p>
        <div class="wf-grid">
          <LinesInput
            v-model="form.ips"
            label="IP / 网段"
            hint="终端的 IP 地址或所在网段"
            placeholder="IP 或网段"
            :validate="validateIpOrCidr"
            :rows="3"
            :error="matchError('ips')"
          />
          <LinesInput
            v-model="form.macs"
            label="MAC 地址"
            hint="六组两位十六进制数，用 : 或 - 分隔。"
            placeholder="例如 aa:bb:cc:dd:ee:ff"
            :validate="validateMac"
            :rows="3"
            :error="matchError('macs')"
          />
          <LinesInput
            v-model="form.names"
            label="主机名"
            hint="可用 * 通配。"
            placeholder="例如 laptop-*"
            :validate="validateHostname"
            :rows="3"
            :error="matchError('names')"
          />
        </div>
        <p v-if="showIpv4" class="wf-banner wf-banner--warn policy-ipv4" role="note">
          <span>只匹配 IPv4。IPv6 流量不走这条。</span>
          <button v-if="swapMac" type="button" class="wf-btn wf-btn--sm" @click="useMac">改为网卡地址</button>
        </p>
        <GuideHint topic="terminal-hostname"> 按 IP 或网卡地址写。 </GuideHint>
        <p v-if="tried && noCondition" class="wf-field__error" role="alert">至少填一条识别条件。</p>
        <p v-else-if="tried && badLines" class="wf-field__error" role="alert">有格式不对的行，请按上面的提示修改。</p>
        <p v-else-if="fields?.exact('match')" class="wf-field__error" role="alert">{{ fields.exact('match') }}</p>
      </fieldset>

      <fieldset class="policy-form__group">
        <legend class="policy-form__legend">动作</legend>
        <ChoiceCards v-model="form.mode" legend="选择动作" hide-legend :options="modeOptions" />
        <p v-if="fields?.at('mode')" class="wf-field__error" role="alert">{{ fields.at('mode') }}</p>
        <MemberRefPicker
          v-if="form.mode === 'exit'"
          v-model="form.exit"
          class="policy-form__exit"
          label="出口"
          :kinds="['group', 'node', 'chain']"
          hint="这台终端的全部流量都从这里出去。"
          :error="exitError"
        />
      </fieldset>

      <div v-if="error" class="wf-banner wf-banner--danger" role="alert">保存失败：{{ error }}</div>
    </form>
    <template #footer>
      <button type="button" class="wf-btn" :disabled="saving" @click="request()">取消</button>
      <button type="submit" :form="formId" class="wf-btn wf-btn--primary" :disabled="saving">
        {{ saving ? '保存中…' : policy ? '保存' : '新增' }}
      </button>
    </template>
  </WfDialog>
</template>

<style scoped>
.policy-form {
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-4);
}

.policy-ipv4 {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--wf-space-3);
}

.policy-form__group {
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-3);
  min-width: 0;
  margin: 0;
  padding: var(--wf-space-3) 0 0;
  border: none;
  border-top: var(--wf-border-width) solid var(--wf-border);
}

/* 浮动的 legend 不再画在边框线上,按普通标题排在内容最前面。 */
.policy-form__legend {
  float: left;
  width: 100%;
  padding: 0;
  font-weight: var(--wf-weight-bold);
}

.policy-form__exit {
  max-width: 420px;
}
</style>

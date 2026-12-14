<!--
  内核设置 · 内核运行参数(kernelSettingsGet / Put):日志级别、管理接口监听地址与密钥、本机混合入站端口、DNS 入站端口。
  开机自启由「运行状态」里的开关单独修改;保存时开机自启取最近读到的值,不会被这里的旧副本改回去。
-->
<script setup lang="ts">
import { computed, useId } from 'vue'
import { api, type KernelSettings } from '@/api'
import type { Resource } from '@/composables/useResource'
import {
  IntField,
  ResourceState,
  SaveBar,
  SecretField,
  SettingsSection,
  useAction,
  useDraft,
  validateLoopbackListen,
  validatePort,
} from '@/views/shared'
import { listenPort } from './validators'

type Editable = Omit<KernelSettings, 'autostart'>
type Errors = Partial<Record<keyof Editable, string>>

const props = defineProps<{
  resource: Resource<KernelSettings>
  /** 内核状态里最新的开机自启值;保存时优先用它,避免把刚切换的开关改回去。 */
  autostart?: boolean
}>()
const emit = defineEmits<{ saved: [value: KernelSettings] }>()

const LOG_LEVELS = [
  { value: 'debug', label: 'debug · 调试（最详细）' },
  { value: 'info', label: 'info · 信息' },
  { value: 'warn', label: 'warn · 警告' },
  { value: 'error', label: 'error · 只记错误' },
]

function editable(s: KernelSettings): Editable {
  const copy: Partial<KernelSettings> = { ...s }
  delete copy.autostart
  return copy as Editable
}

const draft = useDraft(() => (props.resource.data.value ? editable(props.resource.data.value) : undefined))
const { form } = draft
const uid = useId()

const levels = computed(() => {
  const current = form.value?.logLevel
  if (!current || LOG_LEVELS.some((l) => l.value === current)) return LOG_LEVELS
  return [...LOG_LEVELS, { value: current, label: `${current}（当前值）` }]
})

const savedSecret = computed(() => props.resource.data.value?.clashApiSecret ?? '')

const errors = computed<Errors>(() => {
  const f = form.value
  if (!f) return {}
  const e: Errors = {
    clashApiListen: validateLoopbackListen(f.clashApiListen),
    localInboundPort: validatePort(f.localInboundPort),
    dnsInboundPort: validatePort(f.dnsInboundPort),
  }
  if (f.clashApiSecret.trim() === '' && savedSecret.value !== '') {
    e.clashApiSecret = '不能留空。要保留原密钥，请恢复成原来的占位值；要更换，请填写新密钥。'
  }
  const apiPort = listenPort(f.clashApiListen)
  if (!e.localInboundPort && apiPort === f.localInboundPort) e.localInboundPort = '不能与管理接口的端口相同。'
  if (!e.dnsInboundPort && apiPort === f.dnsInboundPort) e.dnsInboundPort = '不能与管理接口的端口相同。'
  if (!e.localInboundPort && !e.dnsInboundPort && f.localInboundPort === f.dnsInboundPort) {
    e.dnsInboundPort = '不能与本机混合入站端口相同。'
  }
  return e
})
const valid = computed(() => !Object.values(errors.value).some(Boolean))

const save = useAction((body: KernelSettings) => api.kernelSettingsPut(body), {
  success: '已保存内核运行参数',
  failure: '保存内核运行参数失败',
})

async function onSave() {
  const f = form.value
  if (!f || !valid.value) return
  const body: KernelSettings = {
    ...f,
    clashApiListen: f.clashApiListen.trim(),
    autostart: props.autostart ?? props.resource.data.value?.autostart ?? false,
  }
  const r = await save.run(body)
  if (!r.ok) return
  draft.commit(editable(r.value))
  emit('saved', r.value)
}
</script>

<template>
  <SettingsSection
    title="内核运行参数"
    description="日志、管理接口和入站端口。"
    help="保存后怎样下发到内核，会在提示里说明。"
  >
    <template #actions>
      <span v-if="draft.dirty.value" class="wf-tag wf-tag--warn">有未保存的修改</span>
    </template>
    <ResourceState :resource="resource" loading-label="正在读取内核运行参数…">
      <template #default>
        <form v-if="form" class="wf-card ks" novalidate @submit.prevent="onSave">
          <div class="ks__grid">
            <div class="wf-field">
              <label :for="`${uid}-level`" class="wf-field__label">日志级别</label>
              <select
                :id="`${uid}-level`"
                v-model="form.logLevel"
                class="wf-select"
                :aria-describedby="`${uid}-level-hint`"
              >
                <option v-for="l in levels" :key="l.value" :value="l.value">{{ l.label }}</option>
              </select>
              <p :id="`${uid}-level-hint`" class="wf-field__hint">排查时用 debug。平时用 info 或 warn。</p>
            </div>

            <div class="wf-field">
              <label :for="`${uid}-listen`" class="wf-field__label">管理接口监听地址</label>
              <input
                :id="`${uid}-listen`"
                v-model="form.clashApiListen"
                type="text"
                class="wf-input wf-mono"
                autocomplete="off"
                spellcheck="false"
                placeholder="例如 127.0.0.1:9090"
                :aria-invalid="errors.clashApiListen ? 'true' : undefined"
                :aria-describedby="`${uid}-listen-hint${errors.clashApiListen ? ` ${uid}-listen-error` : ''}`"
              />
              <p :id="`${uid}-listen-hint`" class="wf-field__hint">只给面板自己用。只能监听本机地址。</p>
              <p v-if="errors.clashApiListen" :id="`${uid}-listen-error`" class="wf-field__error">
                {{ errors.clashApiListen }}
              </p>
            </div>

            <SecretField
              v-model="form.clashApiSecret"
              label="管理接口密钥"
              hint="这里显示的是占位值，不是真实密钥。不改动直接保存会保留原来的密钥；填入新的内容则改用新密钥。"
              :error="errors.clashApiSecret"
            />

            <IntField
              v-model="form.localInboundPort"
              label="本机混合入站端口"
              hint="诊断和下载用它。只监听本机。"
              :error="errors.localInboundPort"
            />

            <IntField
              v-model="form.dnsInboundPort"
              label="DNS 入站端口"
              hint="系统 DNS 把查询转到这里。"
              :error="errors.dnsInboundPort"
            />
          </div>
        </form>
        <SaveBar
          :dirty="draft.dirty.value"
          :saving="save.busy.value"
          :outdated="draft.outdated.value"
          :can-save="valid"
          @save="onSave"
          @reset="draft.reset"
        />
      </template>
    </ResourceState>
  </SettingsSection>
</template>

<style scoped>
.ks__grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(min(100%, 300px), 1fr));
  gap: var(--wf-space-4) var(--wf-space-5);
  align-items: start;
}
</style>

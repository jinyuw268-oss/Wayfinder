<!--
  内核设置 · 测速设置(probeSettingsGet / Put):测速地址、可接受状态码、超时、并发额度与保留名额、最小间隔、
  延迟偏高阈值、复查延迟与后台测速间隔。内核缺少相关能力时在字段下方说明哪一项不生效。
-->
<script setup lang="ts">
import { computed, useId } from 'vue'
import { api, type KernelCapability, type ProbeSettings } from '@/api'
import type { Resource } from '@/composables/useResource'
import { kernelCapability } from '@/styles/semantic'
import {
  IntField,
  ResourceState,
  SaveBar,
  SettingsSection,
  useAction,
  useDraft,
  validateHttpUrl,
  validateStatusList,
} from '@/views/shared'
import { validateInt } from './validators'

type Errors = Partial<Record<keyof ProbeSettings, string>>

const props = defineProps<{
  resource: Resource<ProbeSettings>
  /** 内核能力;读不到内核状态时为空,此时不提示能力缺失。 */
  capabilities?: readonly KernelCapability[]
}>()
const emit = defineEmits<{ saved: [value: ProbeSettings] }>()

const draft = useDraft(() => props.resource.data.value)
const { form } = draft
const uid = useId()

const lacks = (c: KernelCapability) => props.capabilities !== undefined && !props.capabilities.includes(c)
const httpWarning = (url: string) =>
  lacks('http_probe') && url.trim().toLowerCase().startsWith('http://')
    ? `不具备「${kernelCapability.http_probe.label}」。${kernelCapability.http_probe.degraded}`
    : undefined

// 取值范围与后端保存测速设置时的校验一致(超时的上限来自内核单节点测速接口)。
function validateBackground(v: number): string | undefined {
  if (v === 0) return undefined
  if (!Number.isInteger(v)) return '请填写整数。'
  return v < 60 || v > 86400 ? '填 0，或 60–86400 的整数。' : undefined
}

const errors = computed<Errors>(() => {
  const f = form.value
  if (!f) return {}
  const e: Errors = {
    url: validateHttpUrl(f.url),
    domesticUrl: validateHttpUrl(f.domesticUrl),
    acceptStatus: validateStatusList(f.acceptStatus ?? ''),
    timeoutMs: validateInt(f.timeoutMs, 500, 30000),
    concurrency: validateInt(f.concurrency, 1, 32),
    reservedCritical: validateInt(f.reservedCritical, 0, 31),
    reservedInteractive: validateInt(f.reservedInteractive, 0, 31),
    minIntervalMs: validateInt(f.minIntervalMs, 0, 10000),
    slowThresholdMs: validateInt(f.slowThresholdMs, 1, 60000),
    recheckDelaySec: validateInt(f.recheckDelaySec, 1, 3600),
    backgroundIntervalSec: validateBackground(f.backgroundIntervalSec),
  }
  if (!e.concurrency && !e.reservedCritical && !e.reservedInteractive) {
    const sum = f.reservedCritical + f.reservedInteractive
    if (sum > f.concurrency - 1) {
      e.reservedInteractive = `两项保留名额合计 ${f.reservedCritical} + ${f.reservedInteractive} = ${sum}。不能超过并发额度减 1（${f.concurrency - 1}）。后台测速至少要留 1 个名额`
    }
  }
  return e
})
const valid = computed(() => !Object.values(errors.value).some(Boolean))

/** 阈值不小于超时时不会有节点被判为延迟偏高;不合常理但不拦保存。 */
const slowWarning = computed(() => {
  const f = form.value
  const e = errors.value
  if (!f || e.slowThresholdMs || e.timeoutMs || f.slowThresholdMs < f.timeoutMs) return undefined
  return '阈值不小于超时，不会标成偏高。'
})

/** 留给后台测速的名额;数值不合法时不显示。 */
const backgroundSlots = computed(() => {
  const f = form.value
  const e = errors.value
  if (!f || e.concurrency || e.reservedCritical || e.reservedInteractive) return undefined
  return f.concurrency - f.reservedCritical - f.reservedInteractive
})

const save = useAction((body: ProbeSettings) => api.probeSettingsPut(body), {
  success: '已保存测速设置',
  failure: '保存测速设置失败',
})

async function onSave() {
  const f = form.value
  if (!f || !valid.value) return
  const status = f.acceptStatus?.trim()
  const r = await save.run({
    ...f,
    url: f.url.trim(),
    domesticUrl: f.domesticUrl.trim(),
    acceptStatus: status || undefined,
  })
  if (!r.ok) return
  draft.commit(r.value)
  emit('saved', r.value)
}
</script>

<template>
  <SettingsSection
    title="测速设置"
    description="测速与调度的全局参数。"
    help="节点组可以单独设置测速地址与超时。没有单独设置的沿用这里。"
  >
    <template #actions>
      <span v-if="draft.dirty.value" class="wf-tag wf-tag--warn">有未保存的修改</span>
    </template>
    <ResourceState :resource="resource" loading-label="正在读取测速设置…">
      <template #default>
        <form v-if="form" class="wf-card ps" novalidate @submit.prevent="onSave">
          <section class="ps__group" :aria-labelledby="`${uid}-g1`">
            <h3 :id="`${uid}-g1`" class="ps__title">测速地址</h3>
            <div class="ps__grid ps__grid--wide">
              <div class="wf-field">
                <label :for="`${uid}-url`" class="wf-field__label">测速地址</label>
                <input
                  :id="`${uid}-url`"
                  v-model="form.url"
                  type="url"
                  class="wf-input wf-mono"
                  autocomplete="off"
                  spellcheck="false"
                  placeholder="例如 https://…/generate_204"
                  :aria-invalid="errors.url ? 'true' : undefined"
                  :aria-describedby="`${uid}-url-hint${errors.url ? ` ${uid}-url-error` : ''}`"
                />
                <p :id="`${uid}-url-hint`" class="wf-field__hint">测连通和延迟的地址。概览的代理项也访问它。</p>
                <p v-if="httpWarning(form.url)" class="wf-field__hint ps__warn">{{ httpWarning(form.url) }}</p>
                <p v-if="errors.url" :id="`${uid}-url-error`" class="wf-field__error">{{ errors.url }}</p>
              </div>
              <div class="wf-field">
                <label :for="`${uid}-durl`" class="wf-field__label">国内测速地址</label>
                <input
                  :id="`${uid}-durl`"
                  v-model="form.domesticUrl"
                  type="url"
                  class="wf-input wf-mono"
                  autocomplete="off"
                  spellcheck="false"
                  placeholder="例如 https://…/generate_204"
                  :aria-invalid="errors.domesticUrl ? 'true' : undefined"
                  :aria-describedby="`${uid}-durl-hint${errors.domesticUrl ? ` ${uid}-durl-error` : ''}`"
                />
                <p :id="`${uid}-durl-hint`" class="wf-field__hint">
                  直连项访问这个地址。用来看不经代理能否上网。选国内站点。
                </p>
                <p v-if="httpWarning(form.domesticUrl)" class="wf-field__hint ps__warn">
                  {{ httpWarning(form.domesticUrl) }}
                </p>
                <p v-if="errors.domesticUrl" :id="`${uid}-durl-error`" class="wf-field__error">
                  {{ errors.domesticUrl }}
                </p>
              </div>
            </div>
            <div class="ps__grid">
              <div class="wf-field">
                <label :for="`${uid}-status`" class="wf-field__label">可接受状态码</label>
                <input
                  :id="`${uid}-status`"
                  v-model="form.acceptStatus"
                  type="text"
                  class="wf-input wf-mono"
                  autocomplete="off"
                  spellcheck="false"
                  placeholder="例如 204 或 200-299/302"
                  :aria-invalid="errors.acceptStatus ? 'true' : undefined"
                  :aria-describedby="`${uid}-status-hint${errors.acceptStatus ? ` ${uid}-status-error` : ''}`"
                />
                <p :id="`${uid}-status-hint`" class="wf-field__hint">
                  状态码在范围内才算通。多段用 / 分隔。留空则都算通。
                </p>
                <p v-if="lacks('expected_status')" class="wf-field__hint ps__warn">
                  不具备「{{ kernelCapability.expected_status.label }}」。{{
                    kernelCapability.expected_status.degraded
                  }}
                </p>
                <p v-if="errors.acceptStatus" :id="`${uid}-status-error`" class="wf-field__error">
                  {{ errors.acceptStatus }}
                </p>
              </div>
              <IntField
                v-model="form.timeoutMs"
                label="测速超时"
                unit="毫秒"
                hint="超过这个时间就算失败。500–30000。"
                :error="errors.timeoutMs"
              />
            </div>
          </section>

          <section class="ps__group" :aria-labelledby="`${uid}-g2`">
            <h3 :id="`${uid}-g2`" class="ps__title">并发与排队</h3>
            <div class="ps__grid">
              <IntField
                v-model="form.concurrency"
                label="并发额度"
                hint="全部测速共用。最多这么多个。1–32。"
                :error="errors.concurrency"
              />
              <IntField
                v-model="form.reservedCritical"
                label="优先复查保留名额"
                hint="留给复查和在用节点。0–31。"
                :error="errors.reservedCritical"
              />
              <IntField
                v-model="form.reservedInteractive"
                label="手动发起保留名额"
                hint="留给界面上的测速。0–31。两项之和要留 1 个。"
                :error="errors.reservedInteractive"
              />
              <IntField
                v-model="form.minIntervalMs"
                label="最小间隔"
                unit="毫秒"
                hint="相邻两次至少隔这么久。0–10000。"
                :error="errors.minIntervalMs"
              />
            </div>
            <p v-if="backgroundSlots !== undefined" class="ps__note wf-secondary" role="status">
              后台测速最多同时使用 {{ backgroundSlots }} 个名额。
            </p>
          </section>

          <section class="ps__group" :aria-labelledby="`${uid}-g3`">
            <h3 :id="`${uid}-g3`" class="ps__title">判定与复查</h3>
            <div class="ps__grid">
              <IntField
                v-model="form.slowThresholdMs"
                label="延迟偏高阈值"
                unit="毫秒"
                hint="延迟达到这个值时标为「延迟偏高」。"
                :warning="slowWarning"
                :error="errors.slowThresholdMs"
              />
              <IntField
                v-model="form.recheckDelaySec"
                label="复查延迟"
                unit="秒"
                hint="失败后隔多久再测。1–3600。"
                :error="errors.recheckDelaySec"
              />
              <IntField
                v-model="form.backgroundIntervalSec"
                label="后台测速间隔"
                unit="秒"
                hint="后台测全部节点。60–86400。填 0 则不做。"
                :error="errors.backgroundIntervalSec"
              />
            </div>
          </section>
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
.ps {
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-5);
}

.ps__group {
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-3);
}

.ps__group + .ps__group {
  border-top: var(--wf-border-width) solid var(--wf-border);
  padding-top: var(--wf-space-4);
}

.ps__title {
  font-size: var(--wf-text-sm);
  color: var(--wf-text-2);
}

.ps__grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(min(100%, 220px), 1fr));
  gap: var(--wf-space-4) var(--wf-space-5);
  align-items: start;
}

.ps__grid--wide {
  grid-template-columns: repeat(auto-fit, minmax(min(100%, 300px), 1fr));
}

.ps__warn {
  color: var(--wf-warn);
}

.ps__note {
  font-size: var(--wf-text-sm);
}
</style>

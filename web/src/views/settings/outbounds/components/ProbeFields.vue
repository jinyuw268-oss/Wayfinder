<!--
  节点组的测速参数:测速地址、可接受状态码、超时、检查间隔、切换容差,每项留空都沿用全局测速设置。
  手动选择组不显示检查间隔与切换容差:只是隐藏,输入框里的内容原样保留,换回其他类型时照常显示;
  保存时其中有效的数值照常提交,写得不对的按沿用全局设置处理。v-model 绑定 ProbeForm。
-->
<script setup lang="ts">
import { computed, useId } from 'vue'
import type { GroupType } from '@/api'
import { IntField } from '@/views/shared'
import { GROUP_PROBE_RANGES, usesSwitchParams, type ProbeErrors, type ProbeForm } from './groupForm'

const props = defineProps<{ type: GroupType; errors: ProbeErrors }>()
const probe = defineModel<ProbeForm>({ required: true })
const uid = useId()

const switching = computed(() => usesSwitchParams(props.type))
const range = (key: keyof typeof GROUP_PROBE_RANGES) => `${GROUP_PROBE_RANGES[key].min}–${GROUP_PROBE_RANGES[key].max}`

interface Field {
  key: 'url' | 'acceptStatus'
  label: string
  hint: string
  placeholder?: string
  wide?: boolean
}

const fields: readonly Field[] = [
  { key: 'url', label: '测速地址', hint: '以 http 或 https 开头。留空沿用全局设置。', wide: true },
  {
    key: 'acceptStatus',
    label: '可接受状态码',
    hint: '例如 204 或 200-299。留空沿用全局设置。',
    placeholder: '例如 204 或 200-299/302',
  },
]
</script>

<template>
  <div class="probe-fields">
    <div v-for="f in fields" :key="f.key" class="wf-field" :class="{ 'probe-fields__wide': f.wide }">
      <label :for="`${uid}-${f.key}`" class="wf-field__label">{{ f.label }}</label>
      <input
        :id="`${uid}-${f.key}`"
        v-model="probe[f.key]"
        type="text"
        class="wf-input wf-mono"
        :inputmode="f.key === 'url' ? 'url' : undefined"
        autocomplete="off"
        spellcheck="false"
        :placeholder="f.placeholder"
        :aria-invalid="errors[f.key] ? 'true' : undefined"
        :aria-describedby="`${uid}-${f.key}-hint${errors[f.key] ? ` ${uid}-${f.key}-error` : ''}`"
      />
      <p :id="`${uid}-${f.key}-hint`" class="wf-field__hint">{{ f.hint }}</p>
      <p v-if="errors[f.key]" :id="`${uid}-${f.key}-error`" class="wf-field__error">{{ errors[f.key] }}</p>
    </div>
    <IntField
      v-model="probe.timeoutMs"
      label="超时"
      unit="毫秒"
      optional
      :hint="`等多久算失败，${range('timeoutMs')}。留空沿用全局。只用于面板测速。内核自动择优不受这里影响。`"
      :error="errors.timeoutMs"
    />
    <!-- 用 v-show 而不是 v-if:隐藏期间输入框里的原文(包括还没改对的)都还在。 -->
    <IntField
      v-show="switching"
      v-model="probe.intervalSec"
      label="检查间隔"
      unit="秒"
      optional
      :hint="`多久测速检查一次，${range('intervalSec')}；留空沿用全局设置。`"
      :error="errors.intervalSec"
    />
    <IntField
      v-show="switching"
      v-model="probe.toleranceMs"
      label="切换容差"
      unit="毫秒"
      optional
      :hint="`新成员要比当前的快出这么多才切换，免得来回跳，${range('toleranceMs')}；留空沿用全局设置。`"
      :error="errors.toleranceMs"
    />
    <p v-if="!switching" class="wf-field__hint probe-fields__wide">
      手动选择不按测速切换。间隔和容差不显示。有效数值会保留。写错的测速项保存时沿用全局。
    </p>
  </div>
</template>

<style scoped>
.probe-fields {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: var(--wf-space-3);
}

.probe-fields__wide {
  grid-column: 1 / -1;
}
</style>

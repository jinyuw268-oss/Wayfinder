<!-- 新增 / 编辑自定义分流条目:名称、出口、规则集与域名 / 后缀 / 关键字 / 正则 / IP 段 / 端口;确定后写进页面草稿,随整页保存生效;有未确定的修改时关闭前先确认。 -->
<script setup lang="ts">
import { computed, reactive, ref, useId } from 'vue'
import WfDialog from '@/components/WfDialog.vue'
import type { MemberRef, RoutingEntry, RuleSetInfo } from '@/api'
import type { Resource } from '@/composables/useResource'
import {
  LinesInput,
  MemberRefPicker,
  refKey,
  useCloseGuard,
  validateDomain,
  validateIpOrCidr,
  validatePortRange,
  validateRegex,
  type Validator,
} from '@/views/shared'
import { conditionCount, newEntryId, normalizeMatch, type CountedField } from '../match'
import RuleSetPicker from './RuleSetPicker.vue'

const props = defineProps<{
  /** 要编辑的条目;不给表示新增。 */
  entry?: RoutingEntry
  ruleSets: Resource<RuleSetInfo[]>
}>()
const emit = defineEmits<{ save: [entry: RoutingEntry]; close: [] }>()

interface LinesField {
  key: CountedField
  label: string
  hint: string
  placeholder: string
  validate?: Validator
}

const fields: LinesField[] = [
  {
    key: 'domains',
    label: '域名',
    hint: '与整个域名完全相同才命中',
    placeholder: '例如 www.example.com',
    validate: validateDomain,
  },
  {
    key: 'domainSuffixes',
    label: '域名后缀',
    hint: '命中该域名及其所有子域名',
    placeholder: '例如 example.com',
    validate: (v) => validateDomain(v.replace(/^\./, '')),
  },
  { key: 'domainKeywords', label: '域名关键字', hint: '域名里含有这段文字即命中', placeholder: '例如 example' },
  {
    key: 'domainRegexes',
    label: '域名正则',
    hint: '按 RE2 语法匹配域名',
    placeholder: '^api\\.example\\.com$',
    validate: validateRegex,
  },
  {
    key: 'ipCidrs',
    label: 'IP 段',
    hint: '目标 IP 或网段',
    placeholder: '例如 192.0.2.0/24',
    validate: validateIpOrCidr,
  },
  {
    key: 'ports',
    label: '端口',
    hint: '目标端口或端口段',
    placeholder: '例如 443 或 8000-8100',
    validate: validatePortRange,
  },
]

const uid = useId()
const formId = `${uid}-form`
const nameId = `${uid}-name`
const src = props.entry
const m = src?.match ?? {}
const form = reactive({
  name: src?.name ?? '',
  exit: (src ? { ...src.exit } : undefined) as MemberRef | undefined,
  ruleSets: [...(m.ruleSets ?? [])],
  domains: [...(m.domains ?? [])],
  domainSuffixes: [...(m.domainSuffixes ?? [])],
  domainKeywords: [...(m.domainKeywords ?? [])],
  domainRegexes: [...(m.domainRegexes ?? [])],
  ipCidrs: [...(m.ipCidrs ?? [])],
  ports: [...(m.ports ?? [])],
})
/** 点过「确定」后才显示必填类错误;逐行格式错误由 LinesInput 随输入显示。 */
const tried = ref(false)

const match = computed(() =>
  normalizeMatch({
    ruleSets: form.ruleSets,
    domains: form.domains,
    domainSuffixes: form.domainSuffixes,
    domainKeywords: form.domainKeywords,
    domainRegexes: form.domainRegexes,
    ipCidrs: form.ipCidrs,
    ports: form.ports,
  }),
)
const nameError = computed(() => (tried.value && !form.name.trim() ? '请填写名称。' : undefined))
const exitError = computed(() => (tried.value && !form.exit ? '请选择出口。' : undefined))
const noCondition = computed(() => conditionCount(match.value) === 0)
const badLines = computed(() =>
  fields.some((f) => {
    const check = f.validate
    return check ? form[f.key].some((v) => check(v) !== undefined) : false
  }),
)

/** 表单按确定后的规范写法与打开时比较,判断有没有还没确定的修改(出口按种类与 id 比较)。 */
const formKey = () => JSON.stringify([form.name.trim(), refKey(form.exit), match.value])
const initialKey = formKey()
const dirty = computed(() => formKey() !== initialKey)
const { open, onCancel, onClose, request } = useCloseGuard({ dirty, close: () => emit('close') })

function submit() {
  tried.value = true
  const name = form.name.trim()
  if (!name || !form.exit || noCondition.value || badLines.value) return
  emit('save', {
    id: src?.id ?? newEntryId(),
    name,
    builtin: false,
    enabled: src?.enabled ?? true,
    exit: { ...form.exit },
    match: match.value,
  })
}
</script>

<template>
  <WfDialog
    v-model:open="open"
    :title="entry ? '编辑分流条目' : '新增分流条目'"
    width="min(760px, calc(100vw - 32px))"
    @cancel="onCancel"
    @close="onClose"
  >
    <form :id="formId" class="entry-form" novalidate @submit.prevent="submit">
      <div class="wf-grid">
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
        <MemberRefPicker
          v-model="form.exit"
          label="出口"
          :kinds="['direct', 'reject', 'group', 'node', 'chain']"
          hint="命中这一条的流量从这里出去。"
          :error="exitError"
        />
      </div>

      <fieldset class="entry-form__conds">
        <legend class="entry-form__legend">匹配条件</legend>
        <p class="wf-field__hint">任一命中即命中。一行一个。</p>
        <RuleSetPicker v-model="form.ruleSets" :resource="ruleSets" />
        <div class="wf-grid">
          <LinesInput
            v-for="f in fields"
            :key="f.key"
            v-model="form[f.key]"
            :label="f.label"
            :hint="f.hint"
            :placeholder="f.placeholder"
            :validate="f.validate"
            :rows="3"
          />
        </div>
        <p v-if="tried && noCondition" class="wf-field__error" role="alert">至少填一条匹配条件。</p>
        <p v-else-if="tried && badLines" class="wf-field__error" role="alert">有格式不对的行，请按上面的提示修改。</p>
      </fieldset>

      <p v-if="!entry" class="wf-field__hint">新条目在最前。可拖动调整。</p>
      <p class="wf-field__hint">先记在页面上。点保存才生效。</p>
    </form>
    <template #footer>
      <button type="button" class="wf-btn" @click="request()">取消</button>
      <button type="submit" :form="formId" class="wf-btn wf-btn--primary">{{ entry ? '确定' : '加入列表' }}</button>
    </template>
  </WfDialog>
</template>

<style scoped>
.entry-form {
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-4);
}

.entry-form__conds {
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
.entry-form__legend {
  float: left;
  width: 100%;
  padding: 0;
  font-weight: var(--wf-weight-bold);
}
</style>

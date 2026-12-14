<!--
  新增 / 编辑订阅的对话框。编辑时先读取该订阅的最新设置;接口不返回订阅链接与本地内容,这两项留空提交即保留原值。
  用法:<SubscriptionDialog v-if="editing" :sub="editing === 'new' ? undefined : editing" @close="…" @saved="…" />
-->
<script setup lang="ts">
import { computed, ref, shallowRef, useId, watch } from 'vue'
import { api, type SubscriptionSource, type SubscriptionView } from '@/api'
import ErrorState from '@/components/ErrorState.vue'
import LoadingState from '@/components/LoadingState.vue'
import WfDialog from '@/components/WfDialog.vue'
import { useResource } from '@/composables/useResource'
import {
  AutoUpdateField,
  LinesInput,
  SegmentedRadio,
  SwitchRow,
  describeError,
  useAction,
  useCloseGuard,
  validateAutoUpdate,
  validateHttpUrl,
  validateRegex,
} from '@/views/shared'
import ContentField from './ContentField.vue'
import { MIN_UPDATE_INTERVAL_MIN, formInput, formOf, newForm, type SubscriptionForm } from './subscription'

const props = defineProps<{ sub?: SubscriptionView }>()
const emit = defineEmits<{ close: []; saved: [view: SubscriptionView] }>()

const uid = useId()
const editing = computed(() => props.sub !== undefined)

// 编辑:读取最新设置(列表里的数据可能已经过时);新增:直接用初始值。
const current = props.sub ? useResource((s) => api.subscriptionsGet(props.sub?.id ?? '', s)) : undefined
const original = computed(() => current?.data.value)

// 表单始终有值;编辑时读到最新设置之前 ready 为 false,只显示读取状态。
const form = ref<SubscriptionForm>(newForm())
const baseline = ref(JSON.stringify(form.value))
const ready = ref(!props.sub)
const submitted = ref(false)

watch(
  () => current?.data.value,
  (v) => {
    if (!v || ready.value) return
    form.value = formOf(v)
    baseline.value = JSON.stringify(form.value)
    ready.value = true
  },
  { immediate: true },
)

const loadError = computed(() => current?.error.value)
const loadRetryIn = computed(() => current?.retryInMs.value)
const retryLoad = () => void current?.reload()

const dirty = computed(() => ready.value && JSON.stringify(form.value) !== baseline.value)

const save = useAction(
  (body: ReturnType<typeof formInput>) =>
    original.value ? api.subscriptionsUpdate(original.value.id, body) : api.subscriptionsCreate(body),
  {
    success: (v) => (editing.value ? `已保存订阅「${v.name}」` : `已添加订阅「${v.name}」，正在获取节点`),
    failure: false,
  },
)

const saving = save.busy
const { open, onCancel, onClose, request } = useCloseGuard({ dirty, busy: saving, close: () => emit('close') })

/** 原来的来源;改成另一种来源时必须填写新的链接或内容(没有可保留的原值)。 */
const sourceChanged = computed(() => !!original.value && form.value.source !== original.value.source)
const needContent = computed(() => !original.value || sourceChanged.value)

type FieldErrors = Partial<Record<'name' | 'urls' | 'inline' | 'autoUpdate' | 'include' | 'exclude', string>>

const errors = computed<FieldErrors>(() => {
  const f = form.value
  const out: FieldErrors = {}
  if (!f.name.trim()) out.name = '请填写名称。'
  if (f.source === 'remote') {
    const bad = f.urls.find((u) => validateHttpUrl(u))
    if (bad) out.urls = '有链接写法不对，见下方各行的说明。'
    else if (needContent.value && f.urls.length === 0) out.urls = '请至少填写一条订阅链接。'
    const au = validateAutoUpdate(f.autoUpdate, MIN_UPDATE_INTERVAL_MIN)
    if (au) out.autoUpdate = au
  } else if (needContent.value && !f.inline.trim()) {
    out.inline = '请填写节点链接或配置文本。'
  }
  const inc = validateRegex(f.include)
  if (inc) out.include = inc
  const exc = validateRegex(f.exclude)
  if (exc) out.exclude = exc
  return out
})
const shown = computed<FieldErrors>(() => (submitted.value ? errors.value : {}))
// 链接逐行错误由 LinesInput 自己列出;这里只在提交后补一句整体说明。
const urlsError = computed(() => shown.value.urls)

const saveError = shallowRef<string>()

async function onSubmit() {
  if (!ready.value || saving.value) return
  const f = form.value
  submitted.value = true
  saveError.value = undefined
  if (Object.keys(errors.value).length > 0) return
  const r = await save.run(formInput(f, original.value))
  if (r.ok) emit('saved', r.value)
  else saveError.value = describeError(r.error)
}

const sources: SubscriptionSource[] = ['remote', 'inline']
const sourceLabel: Record<SubscriptionSource, string> = { remote: '订阅链接', inline: '本地内容' }
const sourceOptions = sources.map((value) => ({ value, label: sourceLabel[value] }))
const sourceHintId = `${uid}-source-hint`

const urlsHint = computed(() => {
  const keep = original.value?.source === 'remote' && !sourceChanged.value
  if (!keep) return '一行一个。'
  const hosts = (original.value?.urlHosts ?? []).join('、')
  const host = hosts ? `主机 ${hosts}。` : ''
  return `已保存 ${original.value?.urlCount ?? 0} 条。${host}留空即保留。`
})
const inlineHint = computed(() =>
  original.value?.source === 'inline' && !sourceChanged.value
    ? '已保存的内容不会显示在这里；留空即保留原内容，填写后整体替换。'
    : '粘贴节点链接或配置。也可以从文件读入。',
)
</script>

<template>
  <WfDialog
    v-model:open="open"
    :title="editing ? `编辑订阅「${sub?.name}」` : '新增订阅'"
    width="min(640px, calc(100vw - 32px))"
    @cancel="onCancel"
    @close="onClose"
  >
    <template v-if="!ready">
      <ErrorState v-if="loadError" :error="loadError" :retry-in-ms="loadRetryIn" @retry="retryLoad" />
      <LoadingState v-else label="正在读取订阅设置…" />
    </template>

    <form v-else :id="`${uid}-form`" class="sub-form" novalidate @submit.prevent="onSubmit">
      <p v-if="dirty" class="sub-form__dirty wf-secondary" role="status">有未保存的修改</p>

      <div class="wf-field">
        <label :for="`${uid}-name`" class="wf-field__label">名称</label>
        <input
          :id="`${uid}-name`"
          v-model="form.name"
          class="wf-input"
          autocomplete="off"
          :aria-invalid="shown.name ? 'true' : undefined"
          :aria-describedby="shown.name ? `${uid}-name-error` : undefined"
        />
        <p v-if="shown.name" :id="`${uid}-name-error`" class="wf-field__error">{{ shown.name }}</p>
      </div>

      <div class="sub-form__group">
        <SegmentedRadio
          v-model="form.source"
          legend="来源"
          :options="sourceOptions"
          :aria-describedby="sourceChanged ? sourceHintId : undefined"
        />
        <p v-if="sourceChanged" :id="sourceHintId" class="wf-field__hint">
          来源改为「{{ sourceLabel[form.source] }}」。原来的不再使用。需要填写新的。
        </p>
      </div>

      <LinesInput
        v-if="form.source === 'remote'"
        v-model="form.urls"
        label="订阅链接"
        :validate="validateHttpUrl"
        :hint="urlsHint"
        :error="urlsError"
        placeholder="例如 https://sub.example.com/path"
        :rows="3"
      />
      <ContentField
        v-else
        v-model="form.inline"
        label="本地内容"
        :hint="inlineHint"
        :error="shown.inline"
        placeholder="例如 vless://… 或配置文件内容"
      />

      <AutoUpdateField
        v-if="form.source === 'remote'"
        v-model="form.autoUpdate"
        label="自动更新"
        :min-interval-min="MIN_UPDATE_INTERVAL_MIN"
      />

      <div class="sub-form__switches">
        <SwitchRow v-model="form.recognizeRate" title="从节点名识别倍率" description="关掉后都显示未标明。" />
        <SwitchRow
          v-model="form.namePrefix"
          title="节点名加订阅名前缀"
          description="节点名前加上订阅名。"
          help="用来区分不同订阅的同名节点。"
        />
        <SwitchRow
          v-model="form.nodeDns"
          title="节点专用 DNS"
          description="只查节点服务器域名。"
          help="改用 DNS 设置里的节点专用 DNS。不影响其他查询。"
        />
        <SwitchRow
          v-if="form.source === 'remote'"
          v-model="form.verifyTls"
          title="校验 HTTPS 证书"
          description="缺省不校验证书。"
          help="关闭时自签证书也能用。开启后证书无效会更新失败。"
        />
      </div>

      <div v-if="form.source === 'remote'" class="wf-field">
        <label :for="`${uid}-ua`" class="wf-field__label">User-Agent</label>
        <input :id="`${uid}-ua`" v-model="form.userAgent" class="wf-input" autocomplete="off" spellcheck="false" />
        <p class="wf-field__hint">发送时带上此值。留空用缺省。有的服务按它选格式。</p>
      </div>

      <div class="sub-form__row">
        <div class="wf-field">
          <label :for="`${uid}-include`" class="wf-field__label">包含（正则）</label>
          <input
            :id="`${uid}-include`"
            v-model="form.include"
            class="wf-input wf-mono"
            autocomplete="off"
            spellcheck="false"
            placeholder="例如 HK|JP"
            :aria-invalid="shown.include ? 'true' : undefined"
          />
          <p v-if="shown.include" class="wf-field__error">{{ shown.include }}</p>
          <p v-else class="wf-field__hint">只保留名称匹配的节点；留空不筛选。</p>
        </div>
        <div class="wf-field">
          <label :for="`${uid}-exclude`" class="wf-field__label">排除（正则）</label>
          <input
            :id="`${uid}-exclude`"
            v-model="form.exclude"
            class="wf-input wf-mono"
            autocomplete="off"
            spellcheck="false"
            placeholder="例如 剩余|到期"
            :aria-invalid="shown.exclude ? 'true' : undefined"
          />
          <p v-if="shown.exclude" class="wf-field__error">{{ shown.exclude }}</p>
          <p v-else class="wf-field__hint">去掉名称匹配的节点；按 RE2 语法。</p>
        </div>
      </div>

      <p v-if="saveError" class="wf-banner wf-banner--danger" role="alert">保存失败：{{ saveError }}</p>
    </form>

    <template #footer>
      <button type="button" class="wf-btn" :disabled="saving" @click="request()">取消</button>
      <button type="submit" class="wf-btn wf-btn--primary" :form="`${uid}-form`" :disabled="!ready || saving">
        {{ saving ? '保存中…' : editing ? '保存' : '添加' }}
      </button>
    </template>
  </WfDialog>
</template>

<style scoped>
.sub-form {
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-4);
}

.sub-form__dirty {
  font-size: var(--wf-text-xs);
}

.sub-form__group {
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-2);
}

.sub-form__switches {
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-3);
  padding: var(--wf-space-3);
  border-radius: var(--wf-radius-md);
  background: var(--wf-surface-2);
}

.sub-form__row {
  display: grid;
  gap: var(--wf-space-3);
  grid-template-columns: repeat(auto-fit, minmax(calc(var(--wf-space-10) * 5.5), 1fr));
}
</style>

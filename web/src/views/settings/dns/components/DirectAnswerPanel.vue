<!--
  DNS 设置 · 直连应答放行:开关(属于页面草稿,随页面一起保存)、内核 direct_answer 能力的说明(读 kernelStatus),
  以及「清空直连应答放行集」(先确认,再调用 directAnswerClear,显示清空了哪些集合、通知了哪些进程与失败原因)。
-->
<script setup lang="ts">
import { computed, ref } from 'vue'
import { Eraser, X } from '@lucide/vue'
import { api, type DirectAnswerClearResult, type KernelStatus } from '@/api'
import ErrorState from '@/components/ErrorState.vue'
import type { Resource } from '@/composables/useResource'
import { showToast } from '@/composables/useToast'
import { SwitchRow, useAction, useConfirm } from '@/views/shared'
import { endSentence } from '@/views/shared/sentence'

const props = defineProps<{
  /** 内核状态(跨页读取,用来判断 direct_answer 能力)。 */
  kernel: Resource<KernelStatus>
  /** 已保存的开关值;未开启时没有放行集可清空。 */
  savedEnabled?: boolean
}>()
const model = defineModel<boolean>({ required: true })

type Support = 'ok' | 'missing' | 'stopped' | 'error' | 'loading'

const support = computed<Support>(() => {
  const k = props.kernel.data.value
  if (!k) return props.kernel.error.value ? 'error' : 'loading'
  if (k.capabilities.includes('direct_answer')) return 'ok'
  return k.state !== 'running' && k.capabilities.length === 0 ? 'stopped' : 'missing'
})

const confirm = useConfirm()
const result = ref<DirectAnswerClearResult>()
const clear = useAction(() => api.directAnswerClear(), { success: false, failure: '清空直连应答放行集失败' })

async function onClear() {
  const ok = await confirm({
    title: '清空直连应答放行集',
    message: '直连地址会全部清空。相关进程会重新读缓存。之后的查询会重新写入。确定清空吗？',
    danger: true,
    confirmText: '清空',
  })
  if (!ok) return
  const r = await clear.run()
  if (!r.ok) return
  result.value = r.value
  if (!r.value.enabled) showToast('直连应答放行没有开启，没有需要清空的内容。', 'info')
  else if (r.value.errors?.length) showToast('已清空。有步骤失败。详见页面说明。', 'warn', 8000)
  else showToast('已清空直连应答放行集', 'ok')
}

const statusNote = computed(() => {
  const err = props.kernel.error.value
  if (!props.kernel.data.value || !err) return ''
  const reason = err.message.replace(/。$/, '')
  return `${endSentence(`内核状态刷新失败（${reason}）`)}上面用的是上次的结果。稍后会重试。`
})

const resultClass = computed(() => {
  const r = result.value
  if (!r || !r.enabled) return ''
  return r.errors?.length ? 'wf-banner--warn' : 'da__result--ok'
})
</script>

<template>
  <div class="da">
    <SwitchRow
      v-model="model"
      title="启用直连应答放行"
      description="直连 DNS 查到的地址写入放行集。代理应答不写入。"
      help="设备再访问这些地址时在入口放行。不进内核。节点专用 DNS 的应答也不写入。"
    />

    <p v-if="support === 'ok'" class="da__cap wf-secondary">
      <span class="wf-tag wf-tag--ok">内核具备该能力</span>
    </p>
    <div v-else-if="support === 'missing'" class="wf-banner wf-banner--warn" role="status">
      内核不具备这个能力。开关暂时不起作用。具备后才会生效。
    </div>
    <div v-else-if="support === 'stopped'" class="wf-banner" role="status">内核未运行。启动后再看有没有这个能力。</div>
    <div v-else-if="support === 'error' && kernel.error.value" class="da__error">
      <p class="wf-secondary da__error-note">读不到内核状态。确认不了这项能力。</p>
      <ErrorState :error="kernel.error.value" :retry-in-ms="kernel.retryInMs.value" compact @retry="kernel.reload()" />
    </div>
    <p v-else class="da__cap wf-muted">正在读取内核能力…</p>
    <p v-if="statusNote" class="da__cap wf-secondary" role="status">{{ statusNote }}</p>

    <div class="da__divider" />

    <div class="da__clear">
      <div class="da__clear-text">
        <span class="da__clear-title">清空放行集</span>
        <span class="wf-secondary da__clear-desc">
          <template v-if="savedEnabled === false">开启并保存后才能清空。</template>
          <template v-else>地址过时或怀疑误放行时用。</template>
        </span>
      </div>
      <button
        type="button"
        class="wf-btn wf-btn--danger"
        :disabled="clear.busy.value || savedEnabled === false"
        @click="onClear"
      >
        <Eraser :size="16" aria-hidden="true" />
        {{ clear.busy.value ? '清空中…' : '清空直连应答放行集' }}
      </button>
    </div>

    <div v-if="result" class="wf-banner da__result" :class="resultClass" role="status">
      <div class="da__result-body">
        <template v-if="!result.enabled">
          <p class="da__result-title">直连应答放行没有开启</p>
          <p>没有做任何操作。</p>
        </template>
        <template v-else>
          <p class="da__result-title">
            {{ result.errors?.length ? '已清空直连应答放行集，部分步骤失败' : '已清空直连应答放行集' }}
          </p>
          <p class="da__break">
            已清空的集合：<span class="wf-mono">{{ result.flushed?.length ? result.flushed.join('、') : '无' }}</span>
          </p>
          <p class="da__break">
            已通知重读缓存的进程：<span class="wf-mono">{{
              result.signaled?.length ? result.signaled.join('、') : '无'
            }}</span>
          </p>
          <template v-if="result.errors?.length">
            <p>失败的步骤：</p>
            <ul class="da__errors">
              <li v-for="(e, i) in result.errors" :key="i" class="da__break">{{ e }}</li>
            </ul>
          </template>
        </template>
      </div>
      <button
        type="button"
        class="wf-btn wf-btn--ghost wf-btn--icon wf-btn--sm"
        aria-label="关闭清空结果"
        @click="result = undefined"
      >
        <X :size="16" aria-hidden="true" />
      </button>
    </div>
  </div>
</template>

<style scoped>
.da {
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-3);
}

.da__cap {
  font-size: var(--wf-text-sm);
}

.da__error {
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-2);
}

.da__error-note {
  font-size: var(--wf-text-sm);
}

.da__divider {
  border-top: var(--wf-border-width) solid var(--wf-border);
}

.da__clear {
  display: flex;
  align-items: center;
  gap: var(--wf-space-4);
  flex-wrap: wrap;
}

.da__clear-text {
  flex: 1;
  min-width: 220px;
  display: flex;
  flex-direction: column;
  gap: calc(var(--wf-space-1) / 2);
}

.da__clear-title {
  font-weight: var(--wf-weight-medium);
}

.da__clear-desc {
  font-size: var(--wf-text-sm);
}

.da__result--ok {
  background: var(--wf-ok-soft);
}

.da__result-body {
  flex: 1;
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-1);
}

.da__result-title {
  font-weight: var(--wf-weight-bold);
}

.da__break {
  word-break: break-word;
}

.da__errors {
  margin: 0;
  padding-left: var(--wf-space-5);
}
</style>

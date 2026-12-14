<!--
  规则(/rules):输入域名 / IP / 关键字,回车按当前设置推算命中的规则与出口;可选填来源终端(IP 或 MAC),
  这时按终端策略推算(命中的终端策略覆盖目标分流)。真实路由诊断要真实访问,由用户点按钮发起,不用来源终端。
-->
<script setup lang="ts">
import { ref, useId } from 'vue'
import { useRoute } from 'vue-router'
import { Search } from '@lucide/vue'
import { api, type RuleLookupSource } from '@/api'
import PageHeader from '@/components/PageHeader.vue'
import CopyHelp from '@/views/shared/CopyHelp.vue'
import { useResource } from '@/composables/useResource'
import { useEvents } from '@/views/shared'
import DiagnoseCard from './components/DiagnoseCard.vue'
import LookupCard from './components/LookupCard.vue'
import { parseLookupSource, sameLookupSource } from './lookupSource'
import { affectsRoute } from './routeChange'

const route = useRoute()

const input = ref('')
const inputError = ref('')
const sourceInput = ref('')
const sourceError = ref('')
/** 已提交推算的内容与来源终端。 */
const query = ref('')
const source = ref<RuleLookupSource>()
const inputId = useId()
const hintId = useId()
const sourceId = useId()
const inputEl = ref<HTMLInputElement>()
const sourceEl = ref<HTMLInputElement>()

const lookup = useResource((signal) => api.rulesLookup({ query: query.value, source: source.value }, signal), {
  immediate: false,
})

function runLookup(q: string, src: RuleLookupSource | undefined) {
  if (q !== query.value || !sameLookupSource(src, source.value)) {
    // 换了目标或来源:不把上一次的结果当成「上次读到的数据」显示。
    lookup.data.value = undefined
    lookup.error.value = undefined
    lookup.stale.value = false
    query.value = q
    source.value = src
  }
  void lookup.reload()
}

function showInputError(message: string) {
  inputError.value = message
  inputEl.value?.focus()
}

function onSubmit() {
  const q = input.value.trim()
  if (!q) {
    showInputError('请输入域名、IP 或关键字。')
    return
  }
  inputError.value = ''
  const src = parseLookupSource(sourceInput.value)
  if (!src.ok) {
    sourceError.value = src.error
    sourceEl.value?.focus()
    return
  }
  sourceError.value = ''
  runLookup(q, src.source)
}

function onDiagnoseStarted(target: string) {
  inputError.value = ''
  // 诊断不用来源终端;推算卡片跟着换成这个目标,来源照用当前已提交的。
  if (target !== query.value) runLookup(target, source.value)
}

const reloadLookup = () => {
  if (query.value) void lookup.reload()
}
useEvents(
  'settings.changed',
  (ev) => {
    if (affectsRoute(ev)) reloadLookup()
  },
  { onReconnect: reloadLookup },
)
</script>

<template>
  <div class="wf-stack">
    <PageHeader :title="route.meta.title" description="看目标会从哪出去。">
      <template #beside>
        <CopyHelp text="也可以真实访问一次。看实际走的路径。" />
      </template>
    </PageHeader>

    <form class="rules-search" role="search" novalidate @submit.prevent="onSubmit">
      <label :for="inputId" class="wf-sr-only">要推算或诊断的目标</label>
      <div class="rules-search__box">
        <Search :size="16" class="rules-search__icon" aria-hidden="true" />
        <input
          :id="inputId"
          ref="inputEl"
          v-model="input"
          type="search"
          class="wf-input rules-search__input"
          placeholder="搜索 域名 / IP / 关键字"
          autocomplete="off"
          spellcheck="false"
          enterkeyhint="search"
          :aria-invalid="inputError ? 'true' : undefined"
          :aria-describedby="hintId"
          @input="inputError = ''"
        />
      </div>
      <button type="submit" class="wf-btn wf-btn--primary">推算</button>
      <p v-if="inputError" :id="hintId" class="wf-field__error rules-search__note">{{ inputError }}</p>
      <p v-else :id="hintId" class="wf-field__hint rules-search__note">
        回车按当前设置推算。真实访问在「真实路由」里发起。
      </p>
      <div class="wf-field rules-search__source">
        <label :for="sourceId" class="wf-field__label">来源终端（可选）</label>
        <input
          :id="sourceId"
          ref="sourceEl"
          v-model="sourceInput"
          type="text"
          class="wf-input wf-mono"
          placeholder="例如 192.0.2.20 或 aa:bb:cc:dd:ee:ff"
          autocomplete="off"
          spellcheck="false"
          :aria-invalid="sourceError ? 'true' : undefined"
          :aria-describedby="`${sourceId}-hint`"
          @input="sourceError = ''"
        />
        <p v-if="sourceError" :id="`${sourceId}-hint`" class="wf-field__error">{{ sourceError }}</p>
        <p v-else :id="`${sourceId}-hint`" class="wf-field__hint">
          填了地址就按该终端推算。地址命中则盖过目标分流。留空只按目标分流。只用于推算。
        </p>
      </div>
    </form>

    <div class="rules-cards">
      <LookupCard :resource="lookup" :query="query" :source="source" />
      <DiagnoseCard
        :target="input"
        @invalid="showInputError('请先输入要诊断的域名或 IP。')"
        @started="onDiagnoseStarted"
      />
    </div>
  </div>
</template>

<style scoped>
.rules-search {
  display: grid;
  grid-template-columns: minmax(0, 1fr) auto;
  gap: var(--wf-space-1) var(--wf-space-2);
  align-items: center;
}

.rules-search__box {
  position: relative;
  display: flex;
  align-items: center;
}

.rules-search__icon {
  position: absolute;
  left: var(--wf-space-3);
  color: var(--wf-text-3);
  pointer-events: none;
}

.rules-search__input {
  padding-left: calc(var(--wf-space-3) + var(--wf-space-6));
}

.rules-search__note {
  grid-column: 1 / -1;
}

.rules-search__source {
  grid-column: 1 / -1;
  max-width: 28em;
  margin-top: var(--wf-space-2);
}

.rules-cards {
  display: grid;
  grid-template-columns: minmax(0, 1fr);
  gap: var(--wf-space-4);
  align-items: start;
}

@media (min-width: 1024px) {
  .rules-cards {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
}
</style>

<!-- 常用网站：名称、出口（带标记）、延迟。 -->
<script setup lang="ts">
import { computed, ref } from 'vue'
import { CircleHelp } from '@lucide/vue'
import { api, type ApiError, type SiteCheck, type SitesReport, type WatchSite } from '@/api'
import ErrorState from '@/components/ErrorState.vue'
import { delayDisplay } from '@/styles/semantic'
import LineMark from '@/views/shared/LineMark.vue'
import { markFromSite } from '@/views/shared/marks'
import { withReason } from '@/views/shared/sentence'

const props = defineProps<{
  sites: SiteCheck[]
  names: readonly WatchSite[]
  loading: boolean
  error?: ApiError
  hasReport: boolean
}>()
const emit = defineEmits<{ checked: [report: SitesReport]; retry: [] }>()

const help = ref(false)
const checking = ref(false)
const fresh = ref<SiteCheck[]>()
const recheckFailed = ref(false)
const recheckReason = ref('')
const busy = computed(() => props.loading || checking.value)
const shown = computed(() => fresh.value ?? (props.hasReport ? props.sites : []))
const prior = computed(() => fresh.value ?? (props.hasReport ? props.sites : []))
const kernelDown = computed(
  () => shown.value.length > 0 && shown.value.every((site) => site.failure === 'kernel_not_running'),
)
const hasList = computed(() => props.names.length > 0 || shown.value.length > 0)
const firstFailed = computed(() => !!props.error && !props.hasReport && !fresh.value)
const listEmpty = computed(() => !busy.value && !firstFailed.value && !kernelDown.value && !hasList.value)

async function recheck() {
  checking.value = true
  recheckFailed.value = false
  try {
    const report = await api.sitesCheck({ force: true })
    fresh.value = report.sites
    emit('checked', report)
  } catch (err) {
    recheckFailed.value = true
    recheckReason.value = err instanceof Error && err.message ? err.message : ''
  } finally {
    checking.value = false
  }
}

function hostOf(url: string): string {
  try {
    return new URL(url).host
  } catch {
    return url
  }
}

const rows = computed(() => {
  const known = prior.value.length > 0
  const source: SiteCheck[] = known
    ? prior.value
    : props.names.map((site) => ({
        url: site.url,
        host: hostOf(site.url),
        ok: false,
        exitKind: 'direct' as const,
      }))
  return source.map((site) => {
    const name = props.names.find((n) => n.url === site.url)?.name ?? site.host
    const rejected = !busy.value && (site.blocked || site.exitKind === 'reject')
    const showExit = known && !!site.exitKind
    const delay = busy.value
      ? '检测中'
      : rejected
        ? '拒绝'
        : site.unselectedGroup
          ? '未选定'
          : site.ok
            ? `${delayDisplay({ outcome: 'ok', delayMs: site.delayMs }).text} ms`
            : site.failure === 'timeout'
              ? '超时'
              : '失败'
    const delayKind = busy.value
      ? 'mid'
      : rejected
        ? 'reject'
        : !site.ok
          ? 'danger'
          : delayDisplay({ outcome: 'ok', delayMs: site.delayMs }).kind
    return {
      site,
      name,
      delay,
      delayKind,
      showExit,
      exitName: showExit ? site.exitName || '—' : '—',
      mark: showExit && site.exitKind ? markFromSite(site.mark, site.exitKind) : undefined,
    }
  })
})
</script>

<template>
  <section class="wf-card sites">
    <header class="wf-card__header">
      <h2 class="wf-card__title">常用网站</h2>
      <button
        type="button"
        class="wf-btn wf-btn--ghost wf-btn--icon wf-btn--sm"
        aria-label="说明"
        :aria-expanded="help"
        @click="help = !help"
      >
        <CircleHelp :size="16" aria-hidden="true" />
      </button>
      <span class="wf-spacer" />
      <button v-if="hasList && !kernelDown" type="button" class="wf-btn wf-btn--sm" :disabled="busy" @click="recheck">
        重新检测
      </button>
    </header>
    <p v-if="help" class="sites__help">这里测的是内核出站</p>
    <ErrorState v-if="firstFailed && error" compact :error="error" @retry="emit('retry')" />
    <p v-else-if="kernelDown" class="sites__note">内核未运行，无法检测。</p>
    <p v-else-if="listEmpty" class="sites__note">
      还没有常用网站
      <a href="/settings/panel">去添加</a>
    </p>
    <template v-else>
      <p v-if="recheckFailed" class="wf-banner wf-banner--warn" role="alert">
        {{ recheckReason ? withReason('重新检测失败', recheckReason) : '重新检测失败。' }}
      </p>
      <div v-if="rows.length" class="sites__table" role="table">
        <div class="sites__head" role="row">
          <span role="columnheader">名称</span>
          <span role="columnheader">出口</span>
          <span role="columnheader" class="sites__delay">延迟</span>
        </div>
        <div v-for="row in rows" :key="row.site.url" class="sites__row" role="row">
          <span role="cell">{{ row.name }}</span>
          <span class="sites__exit" role="cell">
            <LineMark v-if="row.mark" :kind="row.mark.kind" :color="row.mark.color" :number="row.mark.number" />
            <span class="sites__exit-name">{{ row.exitName }}</span>
          </span>
          <span class="wf-num sites__delay" :class="`sites__delay--${row.delayKind}`" role="cell">{{ row.delay }}</span>
        </div>
      </div>
    </template>
  </section>
</template>

<style scoped>
.sites__help,
.sites__note {
  margin: var(--wf-space-2) 0 0;
  color: var(--wf-text-3);
  font-size: var(--wf-text-xs);
}

.sites__table {
  min-width: 0;
}

.sites__head,
.sites__row {
  display: grid;
  grid-template-columns: minmax(0, 140px) minmax(0, 1fr) auto;
  gap: var(--wf-space-2);
  align-items: center;
  min-height: max(40px, var(--wf-control-height));
}

.sites__head > span:not(.sites__delay),
.sites__row > span:not(.sites__delay) {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
}

.sites__head {
  color: var(--wf-text-3);
  font-size: var(--wf-text-xs);
}

.sites__exit {
  display: flex;
  align-items: center;
  gap: var(--wf-space-2);
  min-width: 0;
}

.sites__exit-name {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.sites__delay {
  text-align: right;
  white-space: nowrap;
}

.sites__delay--mid {
  color: var(--wf-delay-mid);
}

.sites__delay--poor {
  color: var(--wf-delay-poor);
}

.sites__delay--danger,
.sites__delay--dead {
  color: var(--wf-danger);
}

.sites__delay--reject {
  color: var(--wf-line-reject);
}
</style>

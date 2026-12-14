<!-- 时区选择:跟随系统,或从可搜索的 IANA 时区列表(浏览器 Intl.supportedValuesOf)里选一个;v-model 为时区名,空串表示跟随系统。
     知道路由器的系统时区(systemZone)时,选了「跟随系统」的提示里写出它。 -->
<script setup lang="ts">
import { computed, nextTick, onMounted, ref, useId } from 'vue'
import { Search } from '@lucide/vue'

const props = withDefaults(defineProps<{ disabled?: boolean; systemZone?: string }>(), {
  disabled: false,
  systemZone: undefined,
})
const model = defineModel<string>({ required: true })

const searchId = useId()
const name = useId()
const listEl = ref<HTMLElement>()
const search = ref('')

const zones: readonly string[] = typeof Intl.supportedValuesOf === 'function' ? Intl.supportedValuesOf('timeZone') : []

/** 「UTC+8」「UTC-3:30」「UTC」;浏览器不认识的时区为空。 */
function shortOffset(zone: string): string {
  try {
    const part = new Intl.DateTimeFormat('en-US', { timeZone: zone, timeZoneName: 'shortOffset' })
      .formatToParts(new Date())
      .find((p) => p.type === 'timeZoneName')
    // 零偏移有的引擎写成 GMT,有的写成 GMT+0,统一成 UTC。
    return part
      ? part.value
          .replace('GMT', 'UTC')
          .replace('\u2212', '-')
          .replace(/^UTC[+-]0$/, 'UTC')
      : ''
  } catch {
    return ''
  }
}

/** 搜索用的「+08:00」写法。 */
function longOffset(short: string): string {
  if (short === 'UTC') return '+00:00'
  const m = /^UTC([+-])(\d{1,2})(?::(\d{2}))?$/.exec(short)
  return m ? `${m[1] ?? ''}${(m[2] ?? '').padStart(2, '0')}:${m[3] ?? '00'}` : ''
}

interface ZoneItem {
  zone: string
  offset: string
  /** 不在浏览器时区列表里的当前设置。 */
  extra: boolean
  haystack: string
}

const normalize = (s: string) => s.trim().toLowerCase().replace(/_/g, ' ').replace(/\s+/g, ' ')

function toItem(zone: string, extra = false): ZoneItem {
  const offset = shortOffset(zone)
  return { zone, offset, extra, haystack: `${normalize(zone)} ${offset.toLowerCase()} ${longOffset(offset)}` }
}

const baseItems = zones.map((z) => toItem(z))

const items = computed<ZoneItem[]>(() => {
  const current = model.value
  return current && !zones.includes(current) ? [toItem(current, true), ...baseItems] : baseItems
})

const filtered = computed(() => {
  const q = normalize(search.value)
  return q ? items.value.filter((i) => i.haystack.includes(q)) : items.value
})

/** 「Asia/Shanghai(UTC+8)」;浏览器不认识的时区与 UTC 本身只写名字。 */
function zoneText(zone: string): string {
  const offset = shortOffset(zone)
  return offset && offset !== zone ? `${zone}（${offset}）` : zone
}

const selectedText = computed(() => {
  if (!model.value) return props.systemZone ? `跟随系统，当前为 ${zoneText(props.systemZone)}` : '跟随系统'
  return zoneText(model.value)
})

// 把已选的时区滚到列表中间(只滚列表,不动页面)。
onMounted(async () => {
  await nextTick()
  const list = listEl.value
  const on = list?.querySelector<HTMLElement>('.tz__item--on')
  if (list && on) list.scrollTop = on.offsetTop - (list.clientHeight - on.offsetHeight) / 2
})
</script>

<template>
  <div class="tz">
    <div class="wf-field">
      <label :for="searchId" class="wf-field__label">搜索时区</label>
      <div class="tz__search">
        <Search :size="16" class="tz__search-icon" aria-hidden="true" />
        <input
          :id="searchId"
          v-model="search"
          type="search"
          class="wf-input tz__search-input"
          placeholder="例如 Shanghai 或 +08:00"
          autocomplete="off"
          spellcheck="false"
          :disabled="disabled"
        />
      </div>
    </div>
    <fieldset class="tz__group" :disabled="disabled">
      <legend class="wf-sr-only">时区</legend>
      <div ref="listEl" class="tz__list">
        <label class="tz__item" :class="{ 'tz__item--on': model === '' }">
          <input v-model="model" type="radio" class="tz__radio" :name="name" value="" />
          <span class="tz__zone">跟随系统</span>
          <span class="tz__offset">路由器的系统时区</span>
        </label>
        <label v-for="i in filtered" :key="i.zone" class="tz__item" :class="{ 'tz__item--on': model === i.zone }">
          <input v-model="model" type="radio" class="tz__radio" :name="name" :value="i.zone" />
          <span class="tz__zone">{{ i.zone }}<template v-if="i.extra">（当前设置）</template></span>
          <span class="tz__offset wf-num">{{ i.offset }}</span>
        </label>
        <p v-if="!zones.length" class="tz__empty wf-muted">列不出时区。只能跟随系统或保留当前。</p>
        <p v-else-if="!filtered.length" class="tz__empty wf-muted">没有和「{{ search.trim() }}」匹配的时区。</p>
      </div>
    </fieldset>
    <p class="wf-field__hint">已选：{{ selectedText }}</p>
  </div>
</template>

<style scoped>
.tz {
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-2);
}

.tz__search {
  position: relative;
  display: flex;
  align-items: center;
}

.tz__search-icon {
  position: absolute;
  left: var(--wf-space-3);
  color: var(--wf-text-3);
  pointer-events: none;
}

.tz__search-input {
  padding-left: calc(var(--wf-space-3) + var(--wf-space-6));
}

.tz__group {
  min-width: 0;
  margin: 0;
  padding: 0;
  border: 0;
}

.tz__list {
  position: relative;
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-1);
  max-height: calc(var(--wf-control-height) * 8);
  overflow-y: auto;
  padding: var(--wf-space-1);
  border: var(--wf-border-width) solid var(--wf-border-strong);
  border-radius: var(--wf-radius-md);
  background: var(--wf-surface);
}

.tz__item {
  display: flex;
  align-items: center;
  gap: var(--wf-space-2);
  min-height: var(--wf-control-height-sm);
  padding: 0 var(--wf-space-2);
  border-radius: var(--wf-radius-sm);
  cursor: pointer;
}

.tz__item:hover {
  background: var(--wf-surface-hover);
}

.tz__item--on,
.tz__item--on:hover {
  background: var(--wf-accent-soft);
  color: var(--wf-accent-text);
}

.tz__radio {
  flex: none;
  margin: 0;
  accent-color: var(--wf-accent);
}

.tz__zone {
  min-width: 0;
  overflow-wrap: anywhere;
}

.tz__offset {
  flex: none;
  margin-left: auto;
  color: var(--wf-text-3);
  font-size: var(--wf-text-xs);
}

.tz__empty {
  padding: var(--wf-space-2);
  font-size: var(--wf-text-sm);
}

.tz__group:disabled .tz__item {
  opacity: 0.55;
  cursor: not-allowed;
}
</style>

<!-- 面板设置表单:「外观」(配色、字体)与「时区」两节共用一份草稿和底部保存栏;保存成功后由页面立即应用外观。 -->
<script setup lang="ts">
import { computed, ref } from 'vue'
import { Trash2 } from '@lucide/vue'
import { api, panelFontValues, panelThemeValues, type PanelFont, type PanelSettings, type PanelTheme } from '@/api'
import LoadingState from '@/components/LoadingState.vue'
import type { Resource } from '@/composables/useResource'
import {
  ResourceState,
  SaveBar,
  SegmentedRadio,
  SettingsSection,
  displayTimeZone,
  useAction,
  useDraft,
} from '@/views/shared'
import { MAX_SITES, siteFieldError, siteHost } from '../sitesForm'
import TimeZoneField from './TimeZoneField.vue'

const props = defineProps<{ resource: Resource<PanelSettings> }>()
const emit = defineEmits<{ saved: [value: PanelSettings] }>()

const { form, dirty, outdated, reset, commit } = useDraft(() => props.resource.data.value)
const save = useAction((body: PanelSettings) => api.panelSettingsPut(body), {
  success: '已保存面板设置',
  failure: '保存面板设置失败',
})
const saving = computed(() => save.busy.value)

// 选项按契约里的取值顺序列出;契约加了取值而这里没配文字时 typecheck 会失败。
const THEME_LABEL: Record<PanelTheme, string> = {
  system: '跟随系统',
  light: '浅色',
  dark: '深色',
}
const FONT_LABEL: Record<PanelFont, string> = {
  system: '系统无衬线',
  serif: '系统衬线',
  mono: '系统等宽',
}
const themes = panelThemeValues.map((value) => ({ value, label: THEME_LABEL[value] }))
const fonts = panelFontValues.map((value) => ({ value, label: FONT_LABEL[value] }))

// 时区:空串表示跟随系统;读到的设置本来就不带该字段时,选「跟随系统」也不带,免得误判为有修改。
const timeZone = computed({
  get: () => form.value?.timeZone ?? '',
  set: (v: string) => {
    if (!form.value) return
    form.value.timeZone = v || (props.resource.data.value?.timeZone === undefined ? undefined : '')
  },
})

/** 「跟随系统」现在对应的时区:已保存的设置就是跟随系统时,生效时区即系统时区;否则不知道。 */
const systemZone = computed(() => (props.resource.data.value?.timeZone ? undefined : displayTimeZone.value))

const siteName = ref('')
const siteUrl = ref('')
const siteError = ref<string>()

function addSite() {
  const body = form.value
  if (!body) return
  const current = body.sites ?? []
  if (current.length >= MAX_SITES) {
    siteError.value = '最多 8 个'
    return
  }
  const error = siteFieldError({ name: siteName.value, url: siteUrl.value }, current)
  if (error) {
    siteError.value = error
    return
  }
  body.sites = [...current, { name: siteName.value.trim(), url: siteUrl.value.trim() }]
  siteName.value = ''
  siteUrl.value = ''
  siteError.value = undefined
}

function removeSite(index: number) {
  const body = form.value
  if (!body) return
  body.sites = (body.sites ?? []).filter((_, i) => i !== index)
}

async function onSave() {
  const body = form.value
  if (!body || saving.value) return
  const draftError = siteFieldError({ name: siteName.value, url: siteUrl.value }, body.sites ?? [])
  if (draftError) {
    siteError.value = draftError
    return
  }
  const r = await save.run(body)
  if (!r.ok) return
  commit(r.value)
  emit('saved', r.value)
}
</script>

<template>
  <div class="wf-stack">
    <SettingsSection title="外观" description="保存后立即生效。">
      <ResourceState :resource="resource">
        <div v-if="form" class="wf-card panel-form__card">
          <SegmentedRadio v-model="form.theme" legend="配色" :options="themes" :disabled="saving" />
          <SegmentedRadio v-model="form.font" legend="字体" :options="fonts" :disabled="saving" />
          <p class="wf-field__hint">只用设备自带的字体，不下载字体文件。</p>
        </div>
      </ResourceState>
    </SettingsSection>

    <SettingsSection title="时区" description="更新时刻按此时区。">
      <!-- 两节共用一次读取:读取失败的原因、过期提示与重试只在「外观」里显示一次。 -->
      <div v-if="form" class="wf-card">
        <TimeZoneField v-model="timeZone" :disabled="saving" :system-zone="systemZone" />
      </div>
      <p v-else-if="resource.error.value" class="wf-muted panel-form__wait">面板设置没读到。原因见上方「外观」。</p>
      <LoadingState v-else />
    </SettingsSection>

    <SettingsSection title="常用网站" description="概览上检测这些网站，最多 8 个。">
      <div v-if="form" class="wf-card panel-form__card">
        <ul class="panel-form__sites">
          <li v-for="(site, i) in form.sites ?? []" :key="`${site.url}-${i}`">
            <span>{{ site.name }}</span>
            <span class="wf-muted">{{ siteHost(site.url) }}</span>
            <button
              type="button"
              class="wf-btn wf-btn--sm wf-btn--danger"
              :aria-label="`删除「${site.name}」`"
              @click="removeSite(i)"
            >
              <Trash2 :size="14" aria-hidden="true" />
              删除
            </button>
          </li>
        </ul>
        <p v-if="(form.sites?.length ?? 0) >= MAX_SITES" class="wf-secondary">已满 8 个。</p>
        <div v-else class="panel-form__add">
          <label class="wf-field">
            <span class="wf-field__label">名字</span>
            <input v-model="siteName" class="wf-input" maxlength="20" />
          </label>
          <label class="wf-field">
            <span class="wf-field__label">网址</span>
            <input v-model="siteUrl" class="wf-input" placeholder="https://example.com" />
          </label>
          <button type="button" class="wf-btn panel-form__add-btn" @click="addSite">添加</button>
        </div>
        <p v-if="siteError && (form.sites?.length ?? 0) < MAX_SITES" class="wf-field__error" role="alert">
          {{ siteError }}
        </p>
      </div>
    </SettingsSection>

    <SaveBar :dirty="dirty" :saving="saving" :outdated="outdated" @save="onSave" @reset="reset" />
  </div>
</template>

<style scoped>
.panel-form__card {
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-4);
}

.panel-form__wait {
  font-size: var(--wf-text-sm);
}

.panel-form__sites {
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-2);
  margin: 0;
  padding: 0;
  list-style: none;
}

.panel-form__sites li {
  display: flex;
  align-items: center;
  gap: var(--wf-space-3);
  min-height: 40px;
  padding: 0 var(--wf-space-3);
  border-radius: var(--wf-radius-sm);
  background: var(--wf-surface-2);
}

.panel-form__sites li .wf-btn {
  margin-left: auto;
}

.panel-form__add {
  display: grid;
  grid-template-columns: minmax(0, 0.8fr) minmax(0, 1.2fr) auto;
  gap: var(--wf-space-3);
  align-items: end;
}

.panel-form__add-btn {
  width: auto;
  justify-self: start;
}

@media (max-width: 699px) {
  .panel-form__add {
    grid-template-columns: 1fr;
  }
}

.choice {
  min-width: 0;
  margin: 0;
  padding: 0;
  border: 0;
}

.choice__legend {
  margin-bottom: var(--wf-space-2);
  padding: 0;
  font-size: var(--wf-text-sm);
  font-weight: var(--wf-weight-medium);
  color: var(--wf-text-2);
}

.choice__options {
  display: flex;
  flex-wrap: wrap;
  gap: var(--wf-space-2);
}

.choice__option {
  position: relative;
  display: inline-flex;
  align-items: center;
  gap: var(--wf-space-2);
  min-height: var(--wf-control-height);
  padding: 0 var(--wf-space-4);
  border: var(--wf-border-width) solid var(--wf-border-strong);
  border-radius: var(--wf-radius-md);
  background: var(--wf-surface);
  color: var(--wf-text-2);
  cursor: pointer;
  transition:
    background var(--wf-duration-fast) var(--wf-ease),
    border-color var(--wf-duration-fast) var(--wf-ease);
}

.choice__option:hover {
  background: var(--wf-surface-hover);
}

.choice__option--on,
.choice__option--on:hover {
  border-color: var(--wf-accent);
  background: var(--wf-accent-soft);
  color: var(--wf-accent-text);
}

.choice__option:has(.choice__input:focus-visible) {
  box-shadow: var(--wf-focus-ring);
}

.choice__option--font-system {
  font-family: var(--wf-font-system);
}

.choice__option--font-serif {
  font-family: var(--wf-font-serif);
}

.choice__option--font-mono {
  font-family: var(--wf-font-mono);
}

.choice__input {
  position: absolute;
  inset: 0;
  margin: 0;
  opacity: 0;
  cursor: inherit;
}

.choice:disabled .choice__option {
  opacity: 0.55;
  cursor: not-allowed;
}

.choice .wf-field__hint {
  margin-top: var(--wf-space-2);
}
</style>

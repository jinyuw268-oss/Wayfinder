<!-- 面板设置「关于」:面板版本、提交、构建时间、Go 版本与面板启动时间(meta);读取失败显示原因并自动重试。 -->
<script setup lang="ts">
import { api } from '@/api'
import { useResource } from '@/composables/useResource'
import { formatDuration } from '@/styles/semantic'
import { formatDateTime, ResourceState, SettingsSection, useNow } from '@/views/shared'

const meta = useResource((signal) => api.meta(signal))
const now = useNow()

/** 构建时间:能识别成时间的按本地时间显示,否则原样显示。 */
function buildTime(v: string | undefined): string {
  if (!v) return '—'
  const shown = formatDateTime(v)
  return shown === '—' ? v : shown
}

function uptime(startedAt: string, nowMs: number): string {
  const t = new Date(startedAt).getTime()
  if (Number.isNaN(t)) return ''
  return `已运行 ${formatDuration(Math.max(0, (nowMs - t) / 1000))}`
}
</script>

<template>
  <SettingsSection title="关于">
    <ResourceState :resource="meta">
      <template #default="{ data }">
        <dl class="wf-card about">
          <div class="about__item">
            <dt>版本</dt>
            <dd class="wf-mono">{{ data.version || '—' }}</dd>
          </div>
          <div class="about__item">
            <dt>提交</dt>
            <dd class="wf-mono">{{ data.commit || '—' }}</dd>
          </div>
          <div class="about__item">
            <dt>构建时间</dt>
            <dd class="wf-num">{{ buildTime(data.buildTime) }}</dd>
          </div>
          <div class="about__item">
            <dt>Go 版本</dt>
            <dd class="wf-mono">{{ data.goVersion || '—' }}</dd>
          </div>
          <div class="about__item">
            <dt>面板启动时间</dt>
            <dd>
              <span class="wf-num">{{ formatDateTime(data.startedAt) }}</span>
              <span v-if="uptime(data.startedAt, now)" class="wf-secondary about__uptime">
                {{ uptime(data.startedAt, now) }}
              </span>
            </dd>
          </div>
        </dl>
      </template>
    </ResourceState>
  </SettingsSection>
</template>

<style scoped>
.about {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(min(100%, 12rem), 1fr));
  gap: var(--wf-space-3) var(--wf-space-4);
  margin: 0;
}

.about__item {
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-1);
}

.about__item dt {
  color: var(--wf-text-3);
  font-size: var(--wf-text-sm);
}

.about__item dd {
  margin: 0;
  overflow-wrap: anywhere;
}

.about__uptime {
  display: block;
  font-size: var(--wf-text-sm);
}
</style>

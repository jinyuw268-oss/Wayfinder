<!-- 内核设置 · 配置预览(kernelConfig):按当前设置生成的内核配置 JSON,敏感值已抹去;默认折叠,等宽显示,可复制。 -->
<script setup lang="ts">
import { computed } from 'vue'
import { RefreshCw } from '@lucide/vue'
import type { KernelConfigPreview } from '@/api'
import type { Resource } from '@/composables/useResource'
import { CopyButton, ResourceState, SettingsSection, formatDateTime, formatRelative, useNow } from '@/views/shared'

const props = defineProps<{ resource: Resource<KernelConfigPreview> }>()
const now = useNow()

const text = computed(() => {
  const d = props.resource.data.value
  if (!d || d.config === undefined || d.config === null) return ''
  return JSON.stringify(d.config, null, 2) ?? ''
})
const lineCount = computed(() => (text.value ? text.value.split('\n').length : 0))
</script>

<template>
  <SettingsSection
    title="配置预览"
    description="按当前设置生成的配置。"
    help="密钥、密码和订阅地址已抹去。可以复制给别人排查。"
  >
    <template #actions>
      <CopyButton :text="text" label="复制配置" :disabled="!text" />
      <button type="button" class="wf-btn wf-btn--sm" :disabled="resource.loading.value" @click="resource.reload()">
        <RefreshCw :size="14" aria-hidden="true" />
        重新生成
      </button>
    </template>
    <div class="wf-card">
      <ResourceState :resource="resource" loading-label="正在生成配置预览…">
        <template #default="{ data }">
          <div class="cfg">
            <p class="cfg__meta wf-secondary">
              生成于
              <time :datetime="data.generatedAt" :title="formatDateTime(data.generatedAt)">
                {{ formatRelative(data.generatedAt, now) }}
              </time>
              <template v-if="lineCount"> · 共 {{ lineCount }} 行</template>
            </p>
            <details v-if="text" class="cfg__details">
              <summary class="cfg__summary">查看配置 JSON</summary>
              <pre class="cfg__pre wf-mono" tabindex="0" aria-label="内核配置 JSON">{{ text }}</pre>
            </details>
            <p v-else class="wf-secondary">生成的配置为空。</p>
          </div>
        </template>
      </ResourceState>
    </div>
  </SettingsSection>
</template>

<style scoped>
.cfg {
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-3);
}

.cfg__meta {
  font-size: var(--wf-text-sm);
}

.cfg__summary {
  cursor: pointer;
  width: fit-content;
  font-weight: var(--wf-weight-medium);
  color: var(--wf-accent-text);
  border-radius: var(--wf-radius-sm);
}

.cfg__pre {
  margin: var(--wf-space-3) 0 0;
  padding: var(--wf-space-3) var(--wf-space-4);
  max-height: 480px;
  overflow: auto;
  border: var(--wf-border-width) solid var(--wf-border);
  border-radius: var(--wf-radius-md);
  background: var(--wf-surface-2);
  font-size: var(--wf-text-xs);
  line-height: var(--wf-leading);
  white-space: pre;
  tab-size: 2;
}
</style>

<!-- 内核设置 · 冲突检测:列出会与内核争抢透明代理的其他代理工具(服务名、是否运行中、是否开机自启),没有时说明可以直接启动。 -->
<script setup lang="ts">
import { computed } from 'vue'
import { RefreshCw } from '@lucide/vue'
import type { ConflictService } from '@/api'
import type { Resource } from '@/composables/useResource'
import { ResourceState, SettingsSection } from '@/views/shared'

const props = defineProps<{ resource: Resource<ConflictService[]> }>()

const running = computed(() => (props.resource.data.value ?? []).filter((s) => s.running).length)
const autostarting = computed(() => (props.resource.data.value ?? []).filter((s) => s.enabled).length)
</script>

<template>
  <SettingsSection
    title="冲突检测"
    description="其他代理会和内核冲突。"
    help="启动前先停用它们。开机自启也要关掉。免得重启后又运行。"
  >
    <template #actions>
      <button type="button" class="wf-btn wf-btn--sm" :disabled="resource.loading.value" @click="resource.reload()">
        <RefreshCw :size="14" aria-hidden="true" />
        重新检测
      </button>
    </template>
    <div class="wf-card">
      <ResourceState
        :resource="resource"
        empty
        loading-label="正在检测…"
        empty-title="没有检测到冲突的代理工具"
        empty-description="可以直接启动内核。"
      >
        <template #default="{ data }">
          <div class="conflicts">
            <p class="conflicts__summary" :class="running ? 'conflicts__summary--bad' : 'wf-secondary'">
              <template v-if="running">有 {{ running }} 个正在运行。启动前请先停用。</template>
              <template v-else-if="autostarting">
                这些服务现在没在运行。有 {{ autostarting }} 个会开机自启。重启后会再运行。建议关掉自启。
              </template>
              <template v-else>这些服务都没在运行。也没有开机自启。</template>
            </p>
            <div class="wf-table-wrap">
              <table class="wf-table wf-table--cards">
                <thead>
                  <tr>
                    <th scope="col">服务名</th>
                    <th scope="col">运行状态</th>
                    <th scope="col">开机自启</th>
                  </tr>
                </thead>
                <tbody>
                  <tr v-for="s in data" :key="s.name">
                    <td class="wf-mono" data-label="服务名">{{ s.name }}</td>
                    <td data-label="运行状态">
                      <span class="wf-tag" :class="{ 'wf-tag--danger': s.running }">
                        {{ s.running ? '运行中' : '未运行' }}
                      </span>
                    </td>
                    <td data-label="开机自启">
                      <span class="wf-tag" :class="{ 'wf-tag--warn': s.enabled }">
                        {{ s.enabled ? '已开启' : '未开启' }}
                      </span>
                    </td>
                  </tr>
                </tbody>
              </table>
            </div>
          </div>
        </template>
      </ResourceState>
    </div>
  </SettingsSection>
</template>

<style scoped>
.conflicts {
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-3);
}

.conflicts__summary {
  font-size: var(--wf-text-sm);
}

.conflicts__summary--bad {
  color: var(--wf-danger);
  font-weight: var(--wf-weight-medium);
}
</style>

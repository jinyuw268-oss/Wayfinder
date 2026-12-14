<!-- 面板设置「诊断导出」:把面板与内核的运行状态、去敏后的设置与日志下载成一个 JSON 文件,用于排查问题。 -->
<script setup lang="ts">
import { computed } from 'vue'
import { Download, LoaderCircle } from '@lucide/vue'
import { api } from '@/api'
import { showToast } from '@/composables/useToast'
import { downloadJson, SettingsSection, stampedFileName, useAction } from '@/views/shared'

const exporter = useAction(() => api.diagnosticsExport(), { success: false, failure: '导出诊断信息失败' })
const exporting = computed(() => exporter.busy.value)

async function onExport() {
  const r = await exporter.run()
  if (!r.ok) return
  const name = stampedFileName('wayfinder-diagnostics', r.value.generatedAt)
  downloadJson(name, r.value)
  showToast(`已导出诊断信息：${name}`, 'ok')
}
</script>

<template>
  <SettingsSection title="诊断导出" description="导出一份运行情况。" help="文件是 JSON。用来排查问题。">
    <div class="wf-card diag-export">
      <div class="diag-export__text">
        <p>含运行状态、设置、日志和系统信息。</p>
        <p class="wf-secondary diag-export__note">导出前已去掉密码、密钥、节点与订阅地址。</p>
      </div>
      <button type="button" class="wf-btn wf-btn--primary" :disabled="exporting" @click="onExport">
        <LoaderCircle v-if="exporting" :size="16" class="diag-export__spin" aria-hidden="true" />
        <Download v-else :size="16" aria-hidden="true" />
        {{ exporting ? '导出中…' : '导出诊断信息' }}
      </button>
    </div>
  </SettingsSection>
</template>

<style scoped>
.diag-export {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--wf-space-3) var(--wf-space-4);
}

.diag-export__text {
  flex: 1;
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-1);
}

.diag-export__note {
  font-size: var(--wf-text-sm);
}

.diag-export__spin {
  animation: diag-export-spin 0.9s linear infinite;
}

@keyframes diag-export-spin {
  to {
    transform: rotate(360deg);
  }
}

@media (prefers-reduced-motion: reduce) {
  .diag-export__spin {
    animation: none;
  }
}
</style>

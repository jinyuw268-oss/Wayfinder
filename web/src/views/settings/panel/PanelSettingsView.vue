<!-- 面板设置(/settings/panel):外观与时区、访问密码与退出登录、备份与恢复、诊断导出、关于。 -->
<script setup lang="ts">
import { watch } from 'vue'
import { api, type PanelSettings } from '@/api'
import { applyAppearance } from '@/composables/useAppearance'
import { useResource } from '@/composables/useResource'
import { ConfirmDialog, refreshDisplayTimeZone, useApplyToasts, useEvents } from '@/views/shared'
import AboutSection from './components/AboutSection.vue'
import BackupSection from './components/BackupSection.vue'
import DiagnosticsSection from './components/DiagnosticsSection.vue'
import PanelForm from './components/PanelForm.vue'
import PasswordSection from './components/PasswordSection.vue'

useApplyToasts()

const panel = useResource((signal) => api.panelSettingsGet(signal))
useEvents('settings.changed', () => void panel.reload(), { onReconnect: () => void panel.reload() })

// 读到面板设置(含保存与恢复备份之后)时重新读生效时区,界面上的时间立即按它显示。
watch(
  () => panel.data.value,
  (p) => {
    if (p) void refreshDisplayTimeZone()
  },
)

/** 保存成功:以返回值为准,并立即应用外观。 */
function onSaved(saved: PanelSettings) {
  panel.data.value = saved
  applyAppearance(saved)
}

/** 恢复备份后面板设置可能变了:重新读取并应用外观。 */
async function onRestored() {
  await panel.reload()
  if (panel.data.value) applyAppearance(panel.data.value)
}
</script>

<template>
  <div class="wf-stack">
    <PanelForm :resource="panel" @saved="onSaved" />
    <PasswordSection />
    <BackupSection @restored="onRestored" />
    <DiagnosticsSection />
    <AboutSection />
    <ConfirmDialog />
  </div>
</template>

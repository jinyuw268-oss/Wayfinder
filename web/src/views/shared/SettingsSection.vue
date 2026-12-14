<!--
  设置子页的分节:h2(可设 level='h3' 做子节)+ 可选说明 + 右侧操作槽 + 内容。设置子页已在 SettingsLayout 的「设置」h1 下,只用 h2 / h3。
  用法:<SettingsSection title="FakeIP" description="为域名分配虚拟 IP"> … </SettingsSection>
-->
<script setup lang="ts">
import { useId } from 'vue'
import CopyHelp from './CopyHelp.vue'

withDefaults(defineProps<{ title: string; description?: string; help?: string; level?: 'h2' | 'h3' }>(), {
  description: undefined,
  help: undefined,
  level: 'h2',
})
const headingId = useId()
</script>

<template>
  <section class="settings-section" :aria-labelledby="headingId">
    <header class="settings-section__head">
      <div class="settings-section__text">
        <div class="settings-section__title-row">
          <component :is="level" :id="headingId" class="settings-section__title">{{ title }}</component>
          <CopyHelp v-if="help" :text="help" />
        </div>
        <p v-if="description" class="wf-secondary settings-section__desc">{{ description }}</p>
      </div>
      <div v-if="$slots.actions" class="settings-section__actions"><slot name="actions" /></div>
    </header>
    <div class="settings-section__body"><slot /></div>
  </section>
</template>

<style scoped>
.settings-section {
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-4);
}

.settings-section__head {
  display: flex;
  align-items: flex-end;
  gap: var(--wf-space-4);
  flex-wrap: wrap;
}

.settings-section__text {
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-1);
  min-width: 0;
}

.settings-section__title-row {
  display: flex;
  align-items: center;
  gap: var(--wf-space-1);
}

.settings-section__desc {
  font-size: var(--wf-text-sm);
}

.settings-section__actions {
  margin-left: auto;
  display: flex;
  gap: var(--wf-space-2);
  flex-wrap: wrap;
}

.settings-section__body {
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-4);
}
</style>

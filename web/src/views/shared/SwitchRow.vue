<!--
  带说明的开关行:左侧标题(label,点击即可切换)与说明,右侧 wf-switch 开关(role=switch)。v-model 绑定布尔。
  用法:<SwitchRow v-model="form.hijack" title="劫持局域网 DNS" description="在防火墙层把局域网 DNS 查询引入内核" />
-->
<script setup lang="ts">
import { useId } from 'vue'
import CopyHelp from './CopyHelp.vue'

withDefaults(defineProps<{ title: string; description?: string; help?: string; disabled?: boolean }>(), {
  description: undefined,
  help: undefined,
  disabled: false,
})
const model = defineModel<boolean>({ required: true })
const inputId = useId()
const descId = `${inputId}-desc`
</script>

<template>
  <div class="switch-row" :class="{ 'switch-row--disabled': disabled }">
    <div class="switch-row__text">
      <span class="switch-row__title">
        <label :for="inputId">{{ title }}</label>
        <CopyHelp v-if="help" :text="help" />
      </span>
      <span v-if="description" :id="descId" class="wf-secondary switch-row__desc">{{ description }}</span>
    </div>
    <input
      :id="inputId"
      v-model="model"
      type="checkbox"
      class="wf-switch"
      role="switch"
      :disabled="disabled"
      :aria-describedby="description ? descId : undefined"
    />
  </div>
</template>

<style scoped>
.switch-row {
  display: flex;
  align-items: center;
  gap: var(--wf-space-4);
}

.switch-row__text {
  flex: 1;
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: calc(var(--wf-space-1) / 2);
}

.switch-row__title {
  display: inline-flex;
  align-items: center;
  gap: var(--wf-space-1);
  font-weight: var(--wf-weight-medium);
}

.switch-row__title label {
  cursor: pointer;
}

.switch-row--disabled .switch-row__title label {
  cursor: not-allowed;
}

.switch-row__desc {
  font-size: var(--wf-text-sm);
}
@media (max-width: 639px) {
  .switch-row__title label {
    display: flex;
    align-items: center;
    min-height: var(--wf-touch-min);
  }
}
</style>

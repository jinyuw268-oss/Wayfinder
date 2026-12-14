<!--
  表单保存栏:有未保存修改时出现(可设 always 常显),显示提示文字,右侧「放弃修改」与「保存」;保存中按钮忙碌。
  用法:<SaveBar :dirty="draft.dirty.value" :saving="save.busy.value" :outdated="draft.outdated.value" @save="onSave" @reset="draft.reset" />
-->
<script setup lang="ts">
withDefaults(
  defineProps<{
    dirty: boolean
    saving?: boolean
    /** 编辑期间源数据已更新的提示。 */
    outdated?: boolean
    /** 即使没有改动也保持显示(内容不随输入变化的页面)。 */
    always?: boolean
    saveText?: string
    /** 保存按钮是否可按(如存在校验错误时传 false)。 */
    canSave?: boolean
  }>(),
  { saving: false, outdated: false, always: false, saveText: '保存', canSave: true },
)
defineEmits<{ save: []; reset: [] }>()
</script>

<template>
  <div v-if="dirty || always" class="save-bar" role="region" aria-label="保存设置">
    <span class="save-bar__note wf-secondary">
      <template v-if="outdated">编辑期间设置有过更新。保存以当前内容为准。</template>
      <template v-else-if="dirty">有未保存的修改。</template>
      <template v-else>没有未保存的修改。</template>
    </span>
    <span class="wf-spacer" />
    <button type="button" class="wf-btn" :disabled="saving || !dirty" @click="$emit('reset')">放弃修改</button>
    <button
      type="button"
      class="wf-btn wf-btn--primary"
      :disabled="saving || !dirty || !canSave"
      @click="$emit('save')"
    >
      {{ saving ? '保存中…' : saveText }}
    </button>
  </div>
</template>

<style scoped>
.save-bar {
  position: sticky;
  bottom: var(--wf-space-3);
  z-index: var(--wf-z-sticky);
  display: flex;
  align-items: center;
  gap: var(--wf-space-3);
  flex-wrap: wrap;
  padding: var(--wf-space-3) var(--wf-space-4);
  border: var(--wf-border-width) solid var(--wf-border);
  border-radius: var(--wf-radius-md);
  background: var(--wf-surface);
  box-shadow: var(--wf-shadow-md);
}

.save-bar__note {
  font-size: var(--wf-text-sm);
}

/* 手机宽度下外壳在底部有固定导航,保存栏停在它上方。 */
@media (max-width: 639px) {
  .save-bar {
    bottom: calc(var(--wf-bottom-nav-height) + var(--wf-space-2));
  }
}
</style>
